// repo.go 地下测量模块的数据访问层。
//
// 约定（与 geo/reserve/surface 一致）：
//   - 每个方法显式带 mine_id 条件，禁止裸查业务表；
//   - 软删除表统一加 deleted_at IS NULL；
//   - 需要与业务数据同事务的方法收 tx 参数（nil 表示用默认连接）。
//
// 几何读写走显式 ST_GeomFromText / ST_AsText（见 model.go 顶部说明），
// 本层不做坐标运算——需要定位断面时由 service 用 pkg/calc 在 Go 里算。
package survey

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// ErrNotFound 记录不存在（或不属于该矿山——不区分，避免探测其他矿山的 ID）。
var ErrNotFound = errors.New("survey: 记录不存在")

// ErrConflict 乐观锁冲突（版本号不匹配）或并发状态冲突。
//
// service 层翻成 10005（409）而不是 10999：用户看到"记录已被他人修改，请刷新后重试"
// 才会去刷新；看到"服务器内部错误"只会反复点保存。
var ErrConflict = errors.New("survey: 记录已被他人修改")

// isUniqueViolation 判定唯一索引冲突（23505）。
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "23505") || strings.Contains(s, "duplicate key value")
}

// 数值精度：sur_* 表的尺寸列是 numeric(10,3)，面积是 numeric(14,4)。
// 插入前统一舍到对应精度，避免 PG 侧静默四舍五入导致"页面显示 3.456、库里 3.456"对不上。
const (
	dimScale  = 3
	areaScale = 4
)

// Repo 数据访问层。
type Repo struct {
	db *gorm.DB
}

// NewRepo 构造仓储。
func NewRepo(db *gorm.DB) *Repo { return &Repo{db: db} }

// DB 返回底层连接（service 需要开事务时用）。
func (r *Repo) DB() *gorm.DB { return r.db }

// conn 返回 tx，nil 时用默认连接。
func (r *Repo) conn(tx *gorm.DB) *gorm.DB {
	if tx != nil {
		return tx
	}
	return r.db
}

// ===== 导线 =====

// InsertTraverse 插入导线并回填自增 id。geomWKT 为 LINESTRING Z(...) 文本。
func (r *Repo) InsertTraverse(ctx context.Context, tx *gorm.DB, t *Traverse, geomWKT string) (int64, error) {
	const q = `INSERT INTO sur_traverse
		(mine_id, project_id, code, tunnel_name, level_id, traverse_type,
		 from_point, to_point, total_length, geom, created_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ST_GeomFromText(?, 0), ?)
		RETURNING id`
	var id int64
	err := r.conn(tx).WithContext(ctx).Raw(q,
		t.MineID, t.ProjectID, t.Code, t.TunnelName, t.LevelID, t.TraverseType,
		t.FromPoint, t.ToPoint, t.TotalLength, geomWKT, t.CreatedBy,
	).Scan(&id).Error
	if err != nil {
		if isUniqueViolation(err) {
			return 0, fmt.Errorf("导线编号 %q 已存在：同一矿山内导线编号必须唯一", t.Code)
		}
		return 0, err
	}
	return id, nil
}

// GetTraverse 取单条导线（含 ST_AsText 的折线）。
func (r *Repo) GetTraverse(ctx context.Context, mineID, id int64) (*Traverse, error) {
	const q = `SELECT id, mine_id, project_id, code, tunnel_name, level_id, traverse_type,
		from_point, to_point, total_length, COALESCE(ST_AsText(geom), '') AS geom_text,
		created_at, updated_at, created_by, version
		FROM sur_traverse WHERE id = ? AND mine_id = ? AND deleted_at IS NULL`
	var t Traverse
	err := r.db.WithContext(ctx).Raw(q, id, mineID).Scan(&t).Error
	if err != nil {
		return nil, err
	}
	if t.ID == 0 {
		return nil, ErrNotFound
	}
	return &t, nil
}

// ListTraverses 导线列表（含测站/支距/断面的计数，供列表页直接显示"录了几组"）。
//
// 计数用相关子查询而不是三次 JOIN + GROUP BY：三条子表都能对一条导线产生多行，
// JOIN 之后 count 会互相放大（3 个测站 × 5 组支距 = 15 行），得到 15/15/15 的假数字。
func (r *Repo) ListTraverses(ctx context.Context, mineID int64, keyword string) ([]TraverseView, error) {
	q := `SELECT t.id, t.project_id, t.code, t.tunnel_name, t.level_id, t.traverse_type,
		COALESCE(t.from_point, '') AS from_point, COALESCE(t.to_point, '') AS to_point,
		t.total_length, t.created_at,
		(SELECT count(*) FROM sur_station s WHERE s.traverse_id = t.id) AS station_count,
		(SELECT count(*) FROM sur_offset_record o WHERE o.traverse_id = t.id) AS offset_count,
		(SELECT count(*) FROM sur_tunnel_section c
		   WHERE c.traverse_id = t.id AND c.deleted_at IS NULL) AS section_count
		FROM sur_traverse t
		WHERE t.mine_id = ? AND t.deleted_at IS NULL`
	args := []any{mineID}
	if kw := strings.TrimSpace(keyword); kw != "" {
		q += ` AND (t.code ILIKE ? OR t.tunnel_name ILIKE ?)`
		like := "%" + kw + "%"
		args = append(args, like, like)
	}
	q += ` ORDER BY t.created_at DESC, t.id DESC`

	var rows []TraverseView
	if err := r.db.WithContext(ctx).Raw(q, args...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []TraverseView{}
	}
	return rows, nil
}

// DeleteTraverse 作废一条导线及其测站、支距、断面（同事务）。
//
// 顺序不能反：先动子表再动父表。反过来时父表的 deleted_at 已置位，
// 若中途失败，子表会留下一堆挂在"已删导线"上的孤儿行——列表看不到，
// 但占用唯一索引，用户重建同编号导线时会被 23505 挡住且找不到原因。
func (r *Repo) DeleteTraverse(ctx context.Context, mineID, id int64) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 断面有 deleted_at，走软删（已经参与过实体生成的断面要留痕）。
		if err := tx.Exec(`UPDATE sur_tunnel_section
			SET deleted_at = now(), updated_at = now(), version = version + 1
			WHERE traverse_id = ? AND mine_id = ? AND deleted_at IS NULL`, id, mineID).Error; err != nil {
			return err
		}
		// 支距与测站没有软删列，只能物理删。
		if err := tx.Exec(`DELETE FROM sur_offset_record WHERE traverse_id = ? AND mine_id = ?`, id, mineID).Error; err != nil {
			return err
		}
		if err := tx.Exec(`DELETE FROM sur_station WHERE traverse_id = ? AND mine_id = ?`, id, mineID).Error; err != nil {
			return err
		}
		res := tx.Exec(`UPDATE sur_traverse
			SET deleted_at = now(), updated_at = now(), version = version + 1
			WHERE id = ? AND mine_id = ? AND deleted_at IS NULL`, id, mineID)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// ===== 测站 =====

// InsertStations 批量插入测站。**必须一条 INSERT 多行**：
// 表里没有顺序列，导线走向只能靠自增 id 的先后还原；拆成多次 INSERT
// 一旦并发（或连接池重排）就得不到用户录入的顺序，导线立刻打结。
func (r *Repo) InsertStations(ctx context.Context, tx *gorm.DB, sts []Station) error {
	if len(sts) == 0 {
		return nil
	}
	var (
		ph   []string
		args []any
	)
	for _, s := range sts {
		ph = append(ph, `(?, ?, ?, ?, ST_GeomFromText(?, 0), ?, ?, ?)`)
		args = append(args,
			s.MineID, s.TraverseID, s.StationNo, s.StationName,
			fmt.Sprintf("POINT Z(%v %v %v)", s.Geom.E, s.Geom.N, s.Geom.Z),
			s.RoofElev, s.FloorElev, s.MeasuredAt,
		)
	}
	q := `INSERT INTO sur_station
		(mine_id, traverse_id, station_no, station_name, geom, roof_elev, floor_elev, measured_at)
		VALUES ` + strings.Join(ph, ",")
	if err := r.conn(tx).WithContext(ctx).Exec(q, args...).Error; err != nil {
		if isUniqueViolation(err) {
			return fmt.Errorf("测点号重复：同一导线内测点号必须唯一")
		}
		return err
	}
	return nil
}

// ListStations 按 id 升序取测站（即录入顺序，也是导线走向）。
func (r *Repo) ListStations(ctx context.Context, mineID, traverseID int64) ([]Station, error) {
	const q = `SELECT id, mine_id, traverse_id, station_no, station_name,
		geom, roof_elev, floor_elev, measured_at, created_at
		FROM sur_station WHERE traverse_id = ? AND mine_id = ? ORDER BY id ASC`
	var rows []Station
	if err := r.db.WithContext(ctx).Raw(q, traverseID, mineID).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []Station{}
	}
	return rows, nil
}

// ===== 支距 =====

// InsertOffset 插入一组支距。
func (r *Repo) InsertOffset(ctx context.Context, tx *gorm.DB, o *OffsetRecord) (int64, error) {
	const q = `INSERT INTO sur_offset_record
		(mine_id, traverse_id, station_seq, step_dist, left_dist, right_dist,
		 up_height, down_height, advance_mode, group_key)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`
	var id int64
	err := r.conn(tx).WithContext(ctx).Raw(q,
		o.MineID, o.TraverseID, o.StationSeq, o.StepDist, o.LeftDist, o.RightDist,
		o.UpHeight, o.DownHeight, o.AdvanceMode, o.GroupKey,
	).Scan(&id).Error
	if err != nil {
		if isUniqueViolation(err) {
			return 0, fmt.Errorf("站序 %d 已存在：同一导线内站序必须唯一", o.StationSeq)
		}
		return 0, err
	}
	return id, nil
}

// ListOffsets 按站序升序取支距。
func (r *Repo) ListOffsets(ctx context.Context, mineID, traverseID int64) ([]OffsetRecord, error) {
	const q = `SELECT id, mine_id, traverse_id, station_seq, step_dist, left_dist, right_dist,
		up_height, down_height, advance_mode, group_key, created_at
		FROM sur_offset_record WHERE traverse_id = ? AND mine_id = ? ORDER BY station_seq ASC`
	var rows []OffsetRecord
	if err := r.db.WithContext(ctx).Raw(q, traverseID, mineID).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []OffsetRecord{}
	}
	return rows, nil
}

// ===== 断面 =====

// InsertSection 插入断面（geom 用世界坐标 WKT 一次性写入）。
func (r *Repo) InsertSection(ctx context.Context, tx *gorm.DB, s *TunnelSection, geomWKT string) (int64, error) {
	const q = `INSERT INTO sur_tunnel_section
		(mine_id, tunnel_id, traverse_id, section_no, station, section_type, params,
		 geom, area, perimeter, center_offset, source_mode, is_closed,
		 is_interpolated, is_actual, created_by)
		VALUES (?, ?, ?, ?, ?, ?, ?::jsonb, ST_GeomFromText(?, 0), ?, ?, ?, ?, ?, ?, ?, ?)
		RETURNING id`
	var id int64
	params := s.Params
	if len(params) == 0 {
		params = []byte("{}")
	}
	err := r.conn(tx).WithContext(ctx).Raw(q,
		s.MineID, s.TunnelID, s.TraverseID, s.SectionNo, s.Station, s.SectionType, string(params),
		geomWKT, s.Area, s.Perimeter, s.CenterOffset, s.SourceMode, s.IsClosed,
		s.IsInterpolated, s.IsActual, s.CreatedBy,
	).Scan(&id).Error
	if err != nil {
		if isUniqueViolation(err) {
			return 0, fmt.Errorf("断面编号 %q 已存在（同一巷道内唯一）", s.SectionNo)
		}
		return 0, err
	}
	return id, nil
}

// ListSections 按桩号升序取断面。
func (r *Repo) ListSections(ctx context.Context, mineID, traverseID int64) ([]TunnelSection, error) {
	const q = `SELECT id, mine_id, tunnel_id, traverse_id, section_no, station, section_type,
		params, area, perimeter, center_offset, source_mode, is_closed,
		is_interpolated, is_actual, created_at, updated_at, created_by, version
		FROM sur_tunnel_section
		WHERE traverse_id = ? AND mine_id = ? AND deleted_at IS NULL
		ORDER BY station ASC NULLS LAST, id ASC`
	var rows []TunnelSection
	if err := r.db.WithContext(ctx).Raw(q, traverseID, mineID).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []TunnelSection{}
	}
	return rows, nil
}

// GetSection 取单条断面（带导线侧信息，界面要显示"哪条巷道第几段"）。
func (r *Repo) GetSection(ctx context.Context, mineID, id int64) (*SectionRow, error) {
	const q = `SELECT c.id, c.tunnel_id, c.traverse_id, c.section_no, c.station, c.section_type,
		c.params, c.area, c.perimeter, c.center_offset, c.source_mode, c.is_closed,
		c.is_interpolated, c.is_actual, c.created_at, c.version,
		COALESCE(t.code, '') AS traverse_code, COALESCE(t.tunnel_name, '') AS tunnel_name
		FROM sur_tunnel_section c
		LEFT JOIN sur_traverse t ON t.id = c.traverse_id AND t.deleted_at IS NULL
		WHERE c.id = ? AND c.mine_id = ? AND c.deleted_at IS NULL`
	var row SectionRow
	if err := r.db.WithContext(ctx).Raw(q, id, mineID).Scan(&row).Error; err != nil {
		return nil, err
	}
	if row.ID == 0 {
		return nil, ErrNotFound
	}
	return &row, nil
}

// SearchSections 跨导线检索断面（PG-61 的数据源）。
//
// 分页参数**不静默回落**：size 越界直接报错。geo 模块那边 size 非法时悄悄改 20，
// 结果"请求 500 条、拿回 20 条、页面上没有任何提示"——排查过一次，不想再来一次。
func (r *Repo) SearchSections(ctx context.Context, mineID int64, f SectionFilter) ([]SectionRow, int, error) {
	where := ` WHERE c.mine_id = ? AND c.deleted_at IS NULL`
	args := []any{mineID}
	if f.TraverseID > 0 {
		where += ` AND c.traverse_id = ?`
		args = append(args, f.TraverseID)
	}
	if kw := strings.TrimSpace(f.Keyword); kw != "" {
		where += ` AND (c.section_no ILIKE ? OR t.tunnel_name ILIKE ? OR t.code ILIKE ?)`
		like := "%" + kw + "%"
		args = append(args, like, like, like)
	}
	if f.SectionType != "" {
		where += ` AND c.section_type = ?`
		args = append(args, f.SectionType)
	}
	if f.IsClosed != nil {
		where += ` AND c.is_closed = ?`
		args = append(args, *f.IsClosed)
	}
	if f.IsInterpolated != nil {
		where += ` AND c.is_interpolated = ?`
		args = append(args, *f.IsInterpolated)
	}

	var total int
	countQ := `SELECT count(*) FROM sur_tunnel_section c
		LEFT JOIN sur_traverse t ON t.id = c.traverse_id AND t.deleted_at IS NULL` + where
	if err := r.db.WithContext(ctx).Raw(countQ, args...).Scan(&total).Error; err != nil {
		return nil, 0, err
	}

	q := `SELECT c.id, c.tunnel_id, c.traverse_id, c.section_no, c.station, c.section_type,
		c.params, c.area, c.perimeter, c.center_offset, c.source_mode, c.is_closed,
		c.is_interpolated, c.is_actual, c.created_at, c.version,
		COALESCE(t.code, '') AS traverse_code, COALESCE(t.tunnel_name, '') AS tunnel_name
		FROM sur_tunnel_section c
		LEFT JOIN sur_traverse t ON t.id = c.traverse_id AND t.deleted_at IS NULL` +
		where + ` ORDER BY COALESCE(t.tunnel_name, ''), c.station ASC NULLS LAST, c.id ASC
		LIMIT ? OFFSET ?`
	args = append(args, f.Limit, f.Offset)

	var rows []SectionRow
	if err := r.db.WithContext(ctx).Raw(q, args...).Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	if rows == nil {
		rows = []SectionRow{}
	}
	return rows, total, nil
}

// UpdateSection 改写断面几何与派生量（API-139）。
//
// version 用乐观锁：`AND version = ?` 影响 0 行即并发冲突。断面被两个人同时改时，
// 后提交的如果直接覆盖，前一个人的中心偏移会无声消失——而图纸上完全看不出来。
func (r *Repo) UpdateSection(ctx context.Context, tx *gorm.DB, s *TunnelSection, geomWKT string) error {
	const q = `UPDATE sur_tunnel_section SET
		section_type = ?, params = ?::jsonb, geom = ST_GeomFromText(?, 0),
		area = ?, perimeter = ?, center_offset = ?, source_mode = ?,
		is_closed = ?, is_interpolated = ?, is_actual = ?,
		updated_at = now(), version = version + 1
		WHERE id = ? AND mine_id = ? AND deleted_at IS NULL AND version = ?`
	params := s.Params
	if len(params) == 0 {
		params = []byte("{}")
	}
	res := r.conn(tx).WithContext(ctx).Exec(q,
		s.SectionType, string(params), geomWKT,
		s.Area, s.Perimeter, s.CenterOffset, s.SourceMode,
		s.IsClosed, s.IsInterpolated, s.IsActual,
		s.ID, s.MineID, s.Version)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrConflict
	}
	return nil
}
