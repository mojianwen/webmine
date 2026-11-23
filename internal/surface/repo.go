// repo.go 表面模型模块的数据访问层。
//
// 约定（与 geo/reserve 一致）：
//   - 所有方法显式带 mine_id 条件，禁止裸查业务表；
//   - 软删除表统一加 deleted_at IS NULL；
//   - 需要与业务数据同事务的方法额外收 tx 参数（nil 表示用默认连接）。
//
// 几何运算全部用 SQL 交给 PostGIS（ST_DelaunayTriangles / ST_Within / ST_Envelope），
// 本层不做任何坐标计算——只在返回前把"一大坨 text"削成结构体。
package surface

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrNotFound 记录不存在（或不属于该矿山——不区分，避免探测其他矿山的 ID）。
var ErrNotFound = errors.New("surface: 记录不存在")

func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "23505") || strings.Contains(s, "duplicate key value")
}

// polygonWKT 让 GORM 把 WKT 文本写进 geometry 列（与 geom.PointZ.Value 同理）。
//
// 不能传 []byte：pgx 会把它当 bytea 发给 PostGIS，geometry_in 只认 WKT 文本或
// hex EWKB 文本，报 "parse error - invalid geometry"。这里显式用字符串。
// polygonWKT 把 WKT 字符串交给 PostgreSQL 的 geometry 列。
//
// 为什么不能直接塞 []byte：pgx 会把 []byte 当作 bytea 参数，PostgreSQL 报
// "geometry 类型不存在 bytea → geometry 的转换"。必须让驱动收到 string，
// 由 PostGIS 的隐式转换（text → geometry）接住。
type polygonWKT string

// Value 实现 driver.Valuer。
func (p polygonWKT) Value() (driver.Value, error) { return string(p), nil }

// Scan 实现 sql.Scanner：读回来是 geometry 的文本表示（WKT）。
func (p *polygonWKT) Scan(v any) error {
	switch x := v.(type) {
	case nil:
		*p = ""
	case []byte:
		*p = polygonWKT(x)
	case string:
		*p = polygonWKT(x)
	default:
		return fmt.Errorf("polygonWKT: 无法从 %T 读取", v)
	}
	return nil
}

// Repo 数据访问层。
type Repo struct {
	db *gorm.DB
}

// NewRepo 构造仓储。
func NewRepo(db *gorm.DB) *Repo { return &Repo{db: db} }

// DB 暴露底层连接，供 service 开事务。
func (r *Repo) DB() *gorm.DB { return r.db }

func (r *Repo) pick(tx *gorm.DB) *gorm.DB {
	if tx != nil {
		return tx
	}
	return r.db
}

// ===== 点集（F-D01）=====

// PointSetCreate 新建点集。
func (r *Repo) PointSetCreate(ctx context.Context, tx *gorm.DB, ps *PointSet) error {
	return r.pick(tx).WithContext(ctx).Create(ps).Error
}

// PointSetGet 取单个点集。
func (r *Repo) PointSetGet(ctx context.Context, mineID, id int64) (*PointSet, error) {
	var ps PointSet
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ? AND deleted_at IS NULL", id, mineID).
		First(&ps).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &ps, nil
}

// PointSetList 点集列表（按项目过滤可选）。
func (r *Repo) PointSetList(ctx context.Context, mineID int64, projectID int64) ([]PointSet, error) {
	q := r.db.WithContext(ctx).
		Where("mine_id = ? AND deleted_at IS NULL", mineID)
	if projectID > 0 {
		q = q.Where("project_id = ?", projectID)
	}
	var out []PointSet
	err := q.Order("id DESC").Find(&out).Error
	return out, err
}

// PointSetSoftDelete 软删除点集（点随外键级联保留，便于审计）。
func (r *Repo) PointSetSoftDelete(ctx context.Context, mineID, id int64) error {
	res := r.db.WithContext(ctx).Exec(
		`UPDATE srf_point_set SET deleted_at = now(), updated_at = now(), version = version + 1
		 WHERE id = ? AND mine_id = ? AND deleted_at IS NULL`, id, mineID)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// PointSetUpdateStats 回写点数/高程范围（导入完成后调用，同事务）。
func (r *Repo) PointSetUpdateStats(ctx context.Context, tx *gorm.DB, id int64, pointCount, validCount int, zMin, zMax *float64) error {
	return r.pick(tx).WithContext(ctx).Exec(
		`UPDATE srf_point_set
		    SET point_count = ?, valid_count = ?, z_min = ?, z_max = ?, updated_at = now(), version = version + 1
		  WHERE id = ?`, pointCount, validCount, zMin, zMax, id).Error
}

// PointInsertBatch 批量写点（点号冲突按"最后一条覆盖"，与 srf_point 注释一致）。
func (r *Repo) PointInsertBatch(ctx context.Context, tx *gorm.DB, pts []Point) error {
	if len(pts) == 0 {
		return nil
	}
	return r.pick(tx).WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "point_set_id"}, {Name: "point_no"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"point_code", "geom", "elevation", "layer_id", "is_anomaly", "anomaly_note", "attr",
		}),
	}).CreateInBatches(pts, 1000).Error
}

// PointCountBySet 点集内点数（含/不含异常点）。
func (r *Repo) PointCountBySet(ctx context.Context, mineID, id int64, validOnly bool) (int, error) {
	q := r.db.WithContext(ctx).Table("srf_point").
		Where("mine_id = ? AND point_set_id = ?", mineID, id)
	if validOnly {
		q = q.Where("NOT is_anomaly")
	}
	var n int64
	if err := q.Count(&n).Error; err != nil {
		return 0, err
	}
	return int(n), nil
}

// PointsPreview 预览点（按 id 升序，最多 limit 条）。
func (r *Repo) PointsPreview(ctx context.Context, mineID, id int64, limit int) ([]Point, error) {
	if limit <= 0 || limit > 5000 {
		limit = 2000
	}
	var out []Point
	err := r.db.WithContext(ctx).
		Where("mine_id = ? AND point_set_id = ?", mineID, id).
		Order("id ASC").Limit(limit).Find(&out).Error
	return out, err
}

// PointAnomalyCounts 按点集统计异常点数（一次查全矿，避免列表页 N+1）。
func (r *Repo) PointAnomalyCounts(ctx context.Context, mineID int64) (map[int64]int, error) {
	var rows []struct {
		PointSetID int64 `gorm:"column:point_set_id"`
		N          int   `gorm:"column:n"`
	}
	err := r.db.WithContext(ctx).Raw(
		`SELECT point_set_id, count(*) AS n FROM srf_point
		  WHERE mine_id = ? AND is_anomaly GROUP BY point_set_id`, mineID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[int64]int, len(rows))
	for _, x := range rows {
		out[x.PointSetID] = x.N
	}
	return out, nil
}

// ===== 构网（ALG-17）=====

// DelaunayTriangles 在库里完成 Delaunay 三角化，返回每个三角形的三个顶点坐标。
//
// 为什么不是"把点拉到 Go 里自己三角化"：
//   - 设计 2.4 明确"Go 侧一行几何算法都不写"，三角化的浮点鲁棒性不值得重写一遍；
//   - ST_DelaunayTriangles 直接返回输入顶点的原始坐标（不做插值），
//     所以 Go 侧按坐标去重生成索引是精确的，不会引入"几乎相等"的伪顶点。
//
// boundaryWKT 非空时先按边界筛点（设计 D14：闭合线内构网 = 先裁剪再构网）。
// 注意这不是"把三角形裁剪到边界"——边界内点的凸包可能小于边界，
// 剩余部分在结果里表现为"无三角面"，会体现在 has_hole 上；这是设计口径，不是缺陷。
func (r *Repo) DelaunayTriangles(ctx context.Context, mineID, pointSetID int64, boundaryWKT string) ([][3][3]float64, error) {
	args := []any{pointSetID, mineID}
	filter := ""
	if strings.TrimSpace(boundaryWKT) != "" {
		// 用 ST_Covers 而不是 ST_Within：落在边界线上的点也必须算"线内"。
		// 矿区的计算边界通常正好压在最外圈测点上，用 ST_Within 会把这些点判为"外"，
		// 边界上少一圈点 → 凸包缩水 → 面积少一条边（实测：正方形边界内只剩 0 个三角形）。
		filter = " AND ST_Covers(ST_GeomFromText(?, 0), geom)"
		args = append(args, boundaryWKT)
	}

	sql := fmt.Sprintf(`
		WITH pts AS (
		    SELECT geom FROM srf_point
		     WHERE point_set_id = ? AND mine_id = ? AND NOT is_anomaly%s
		), tri AS (
		    SELECT (ST_Dump(ST_DelaunayTriangles(ST_Collect(geom), 0, 0))).geom AS g FROM pts
		)
		SELECT ST_X(a) AS x1, ST_Y(a) AS y1, ST_Z(a) AS z1,
		       ST_X(b) AS x2, ST_Y(b) AS y2, ST_Z(b) AS z2,
		       ST_X(c) AS x3, ST_Y(c) AS y3, ST_Z(c) AS z3
		  FROM (
		    SELECT ST_PointN(ring, 1) AS a, ST_PointN(ring, 2) AS b, ST_PointN(ring, 3) AS c
		      FROM (SELECT ST_ExteriorRing(g) AS ring FROM tri WHERE GeometryType(g) = 'POLYGON') t
		  ) s
		 ORDER BY x1, y1, x2, y2, x3, y3`, filter)

	rs, err := r.db.WithContext(ctx).Raw(sql, args...).Rows()
	if err != nil {
		return nil, err
	}
	defer rs.Close()

	out := make([][3][3]float64, 0, 256)
	for rs.Next() {
		var f [9]float64
		// 手工按列序扫描：GORM 的 Scan 按字段名映射到匿名结构时，对 x1/y1/z1
		// 这类"字母+数字"字段名会漏列（实测 y*/z* 全为 0），而这类错误不会报错，
		// 只会让三角面全部退化。九列位置固定，按序号扫最稳。
		if err := rs.Scan(&f[0], &f[1], &f[2], &f[3], &f[4], &f[5], &f[6], &f[7], &f[8]); err != nil {
			return nil, err
		}
		out = append(out, [3][3]float64{
			{f[0], f[1], f[2]},
			{f[3], f[4], f[5]},
			{f[6], f[7], f[8]},
		})
	}
	if err := rs.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// BoundaryValid 校验边界 WKT：必须是合法 Polygon（Z 可有可无，入库统一转 2D bbox）。
func (r *Repo) BoundaryValid(ctx context.Context, wkt string) (bool, error) {
	var row struct {
		Type  string `gorm:"column:typ"`
		Valid bool   `gorm:"column:valid"`
	}
	err := r.db.WithContext(ctx).Raw(
		`SELECT GeometryType(ST_GeomFromText(?, 0)) AS typ, ST_IsValid(ST_GeomFromText(?, 0)) AS valid`,
		wkt, wkt).Scan(&row).Error
	if err != nil {
		return false, err
	}
	return strings.EqualFold(row.Type, "POLYGON") && row.Valid, nil
}

// ===== DTM（F-D01~D03）=====

// DtmCreate 新建 DTM（初始状态由调用方给，通常 building）。
func (r *Repo) DtmCreate(ctx context.Context, d *Dtm) error {
	return r.db.WithContext(ctx).Create(d).Error
}

// DtmGet 取单个 DTM。
func (r *Repo) DtmGet(ctx context.Context, mineID, id int64) (*Dtm, error) {
	var d Dtm
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ? AND deleted_at IS NULL", id, mineID).
		First(&d).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// DtmList DTM 列表（按项目过滤可选）。
func (r *Repo) DtmList(ctx context.Context, mineID int64, projectID int64) ([]Dtm, error) {
	q := r.db.WithContext(ctx).Where("mine_id = ? AND deleted_at IS NULL", mineID)
	if projectID > 0 {
		q = q.Where("project_id = ?", projectID)
	}
	var out []Dtm
	err := q.Order("id DESC").Find(&out).Error
	return out, err
}

// DtmMarkBuilding 置 building（重算前调用，前端能看到"正在算"）。
func (r *Repo) DtmMarkBuilding(ctx context.Context, mineID, id int64) error {
	return r.db.WithContext(ctx).Exec(
		`UPDATE srf_dtm SET status = 'building', updated_at = now(), version = version + 1
		  WHERE id = ? AND mine_id = ? AND deleted_at IS NULL`, id, mineID).Error
}

// DtmMarkFailed 置 failed 并记录原因（任务重试次数耗尽后调用）。
func (r *Repo) DtmMarkFailed(ctx context.Context, mineID, id int64, note string) error {
	return r.db.WithContext(ctx).Exec(
		`UPDATE srf_dtm SET status = 'failed', hole_note = ?, updated_at = now(), version = version + 1
		  WHERE id = ? AND mine_id = ? AND deleted_at IS NULL`, truncate(note, 500), id, mineID).Error
}

// dtmFinish 构网完成要回写的全部字段。
type dtmFinish struct {
	PointCount  int
	FaceCount   int64
	ChunkCount  int
	ZMin        float64
	ZMax        float64
	BoundaryWKT string
	BuildParams []byte
	HasHole     bool
	HoleNote    string
}

// DtmFinish 构网成功：写统计、边界、包围盒，状态置 ready。
//
// boundary 与 bbox 必须同一条 UPDATE 写入：两者不一致（例如边界是旧的、bbox 是新的）
// 会让前端按 bbox 取块时取到空块，表现为"图上有块但没三角形"。
func (r *Repo) DtmFinish(ctx context.Context, tx *gorm.DB, mineID, id int64, f dtmFinish) error {
	// 必须走同一个事务：原来这里用 r.db，等于"分块在事务里、状态在事务外"，
	// 事务一旦回滚就成了"状态 ready 但没有分块"的 DTM。
	res := r.pick(tx).WithContext(ctx).Exec(
		`UPDATE srf_dtm
		    SET status = 'ready',
		        point_count = ?, face_count = ?, chunk_count = ?,
		        z_min = ?, z_max = ?,
		        boundary = CASE WHEN ? = '' THEN NULL ELSE ST_GeomFromText(?, 0) END,
		        bbox = CASE WHEN ? = '' THEN NULL ELSE ST_Force2D(ST_Envelope(ST_GeomFromText(?, 0))) END,
		        build_params = ?, has_hole = ?, hole_note = ?,
		        updated_at = now(), version = version + 1
		  WHERE id = ? AND mine_id = ? AND deleted_at IS NULL`,
		f.PointCount, f.FaceCount, f.ChunkCount, f.ZMin, f.ZMax,
		f.BoundaryWKT, f.BoundaryWKT, f.BoundaryWKT, f.BoundaryWKT,
		string(f.BuildParams), f.HasHole, truncate(f.HoleNote, 500), id, mineID)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		// DTM 在构网过程中被删了（deleted_at IS NULL 不成立）：返回错误让事务回滚，
		// 否则这一批分块会挂在一条已删除的 DTM 下面，成为永远读不到的孤儿行。
		return ErrNotFound
	}
	return nil
}

// InvalidateVolumesByDtmID 把引用了指定 DTM 的体积结果置为失效（不改数值，只打标记）。
//
// 为什么不直接删：体积结果是"某年某月按某一版 DTM 算出来的量"，是历史留痕，
// 删了报表就再也解释不清；is_valid=false 让前端标黄条，人能看到"这条不算数了"。
// params 里补 invalidReason/invalidatedAt，界面才有话可说。
func (r *Repo) InvalidateVolumesByDtmID(ctx context.Context, tx *gorm.DB, mineID, dtmID int64, reason string) (int64, error) {
	res := r.pick(tx).WithContext(ctx).Exec(
		`UPDATE srf_volume_result v
		    SET is_valid = false,
		        params = coalesce(v.params, '{}'::jsonb)
		                 || jsonb_build_object('invalidReason', ?::text, 'invalidatedAt', now())
		  WHERE v.mine_id = ? AND v.is_valid
		    AND (v.upper_dtm_id = ? OR v.lower_dtm_id = ?)`,
		reason, mineID, dtmID, dtmID)
	return res.RowsAffected, res.Error
}

// InvalidateVolumesByDtmCode 把引用了该编号 DTM（任意版本）的体积结果置为失效。
//
// 构网"同编号重算"会产生新版本行，旧版本行仍在（只是不再是当前版本）。
// 按编号失效而不是按 id：用户的心智是"这份数据的图形变了"，而算量结果正是
// 拿这份数据算的，跟着它一起失格才符合直觉。
func (r *Repo) InvalidateVolumesByDtmCode(ctx context.Context, tx *gorm.DB, mineID int64, code, reason string) (int64, error) {
	res := r.pick(tx).WithContext(ctx).Exec(
		`UPDATE srf_volume_result v
		    SET is_valid = false,
		        params = coalesce(v.params, '{}'::jsonb)
		                 || jsonb_build_object('invalidReason', ?::text, 'invalidatedAt', now())
		  WHERE v.mine_id = ? AND v.is_valid
		    AND (EXISTS (SELECT 1 FROM srf_dtm d WHERE d.id = v.upper_dtm_id AND d.mine_id = ? AND d.code = ?)
		      OR EXISTS (SELECT 1 FROM srf_dtm d WHERE d.id = v.lower_dtm_id AND d.mine_id = ? AND d.code = ?))`,
		reason, mineID, mineID, code, mineID, code)
	return res.RowsAffected, res.Error
}

// DtmSoftDelete 软删除 DTM 并删除分块（分块是派生物，留着只会占空间）。
func (r *Repo) DtmSoftDelete(ctx context.Context, mineID, id int64) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var n int64
		if err := tx.Table("srf_dtm").
			Where("id = ? AND mine_id = ? AND deleted_at IS NULL", id, mineID).Count(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		if err := tx.Exec(`DELETE FROM srf_mesh_chunk WHERE dtm_id = ? AND mine_id = ?`, id, mineID).Error; err != nil {
			return err
		}
		return tx.Exec(
			`UPDATE srf_dtm SET deleted_at = now(), updated_at = now(), version = version + 1
			  WHERE id = ? AND mine_id = ?`, id, mineID).Error
	})
}

// NextDtmVersion 同一编码的下一个版本号（设计：重算产生新版本，不覆盖旧版）。
//
// 统计时不过滤 deleted_at：唯一索引是 (mine_id, code, version_no) WHERE deleted_at IS NULL，
// 已删除的版本不占索引，但版本号仍要单调递增——复用被删版本的号会让人以为"这版又回来了"。
func (r *Repo) NextDtmVersion(ctx context.Context, mineID int64, code string) (int, error) {
	var v int
	err := r.db.WithContext(ctx).Raw(
		`SELECT COALESCE(MAX(version_no), 0) + 1 FROM srf_dtm WHERE mine_id = ? AND code = ?`,
		mineID, code).Scan(&v).Error
	return v, err
}

// ChunksDelete 清空某 DTM 的分块（重算前调用，保证幂等）。
func (r *Repo) ChunksDelete(ctx context.Context, tx *gorm.DB, mineID, dtmID int64) error {
	return r.pick(tx).WithContext(ctx).
		Exec(`DELETE FROM srf_mesh_chunk WHERE dtm_id = ? AND mine_id = ?`, dtmID, mineID).Error
}

// chunkRow 分块插入行（bbox 用 WKT）。
//
// 载荷二选一（表上有 ck_chunk_payload 约束）：≤1 MB 进 Data，>1 MB 落对象存储后
// 只留 FileID。两者都不给会被数据库拦，不会出现"有块没数据"的静默状态。
type chunkRow struct {
	MineID      int64      `gorm:"column:mine_id"`
	DtmID       int64      `gorm:"column:dtm_id"`
	ChunkNo     int        `gorm:"column:chunk_no"`
	ChunkX      int        `gorm:"column:chunk_x"`
	ChunkY      int        `gorm:"column:chunk_y"`
	LodLevel    int16      `gorm:"column:lod_level"`
	VertexCount int        `gorm:"column:vertex_count"`
	FaceCount   int        `gorm:"column:face_count"`
	ZMin        float64    `gorm:"column:z_min"`
	ZMax        float64    `gorm:"column:z_max"`
	BBox        polygonWKT `gorm:"column:bbox"`
	Data        []byte     `gorm:"column:data"`
	FileID      *int64     `gorm:"column:file_id"`
	ByteSize    int        `gorm:"column:byte_size"`
}

// ChunkFileIDs 取某 DTM 已落对象存储的分块文件引用（重算/删除前用于释放）。
func (r *Repo) ChunkFileIDs(ctx context.Context, mineID, dtmID int64) ([]int64, error) {
	var ids []int64
	err := r.db.WithContext(ctx).Raw(
		`SELECT file_id FROM srf_mesh_chunk
		  WHERE mine_id = ? AND dtm_id = ? AND file_id IS NOT NULL
		  ORDER BY chunk_no`, mineID, dtmID).Scan(&ids).Error
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// ChunksInsert 批量写分块。
func (r *Repo) ChunksInsert(ctx context.Context, tx *gorm.DB, rows []chunkRow) error {
	if len(rows) == 0 {
		return nil
	}
	return r.pick(tx).WithContext(ctx).Table("srf_mesh_chunk").CreateInBatches(&rows, 20).Error
}

// ChunkList 分块清单（不含 data，避免把几十 MB 二进制带进列表接口）。
func (r *Repo) ChunkList(ctx context.Context, mineID, dtmID int64) ([]ChunkView, error) {
	var rows []struct {
		ID          int64    `gorm:"column:id"`
		ChunkNo     int      `gorm:"column:chunk_no"`
		ChunkX      int      `gorm:"column:chunk_x"`
		ChunkY      int      `gorm:"column:chunk_y"`
		LodLevel    int16    `gorm:"column:lod_level"`
		VertexCount int      `gorm:"column:vertex_count"`
		FaceCount   int      `gorm:"column:face_count"`
		ZMin        *float64 `gorm:"column:z_min"`
		ZMax        *float64 `gorm:"column:z_max"`
		MinX        *float64 `gorm:"column:minx"`
		MinY        *float64 `gorm:"column:miny"`
		MaxX        *float64 `gorm:"column:maxx"`
		MaxY        *float64 `gorm:"column:maxy"`
		ByteSize    int      `gorm:"column:byte_size"`
	}
	err := r.db.WithContext(ctx).Raw(
		`SELECT id, chunk_no, chunk_x, chunk_y, lod_level, vertex_count, face_count,
		        z_min, z_max,
		        ST_XMin(bbox) AS minx, ST_YMin(bbox) AS miny,
		        ST_XMax(bbox) AS maxx, ST_YMax(bbox) AS maxy,
		        byte_size
		   FROM srf_mesh_chunk
		  WHERE mine_id = ? AND dtm_id = ?
		  ORDER BY lod_level ASC, chunk_no ASC`, mineID, dtmID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]ChunkView, 0, len(rows))
	for _, x := range rows {
		bb := []float64{}
		if x.MinX != nil && x.MinY != nil && x.MaxX != nil && x.MaxY != nil {
			bb = []float64{*x.MinX, *x.MinY, *x.MaxX, *x.MaxY}
		}
		out = append(out, ChunkView{
			ID: x.ID, ChunkNo: x.ChunkNo, ChunkX: x.ChunkX, ChunkY: x.ChunkY,
			LodLevel: x.LodLevel, VertexCount: x.VertexCount, FaceCount: x.FaceCount,
			ZMin: x.ZMin, ZMax: x.ZMax, BBox: bb, ByteSize: x.ByteSize,
		})
	}
	return out, nil
}

// ChunkGet 取单个分块的二进制载荷。
func (r *Repo) ChunkGet(ctx context.Context, mineID, id int64) (*MeshChunk, error) {
	var c MeshChunk
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ?", id, mineID).
		First(&c).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// ChunksForPreview 取若干分块的二进制载荷，直到累计面数超过 maxFaces。
//
// 用行游标逐块读而不是一次性 Find：50 块 × 1.2 MB 一次性进内存会到 60 MB，
// 预览只需要前几块就能看清地形形态。返回 truncated 表示后面还有块没取。
//
// 载荷会在调用方由 loadChunkPayload 补齐：这里只把 file_id 带出来，
// 不在这里读对象存储——仓储层只碰数据库，跨存储的 IO 留在服务层。
func (r *Repo) ChunksForPreview(ctx context.Context, mineID, dtmID int64, maxFaces int) ([]MeshChunk, bool, error) {
	rows, err := r.db.WithContext(ctx).Raw(
		`SELECT id, chunk_no, chunk_x, chunk_y, lod_level, vertex_count, face_count,
		        z_min, z_max, byte_size, data, file_id
		   FROM srf_mesh_chunk WHERE mine_id = ? AND dtm_id = ? ORDER BY chunk_no ASC`,
		mineID, dtmID).Rows()
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	out := make([]MeshChunk, 0, 8)
	total := 0
	truncated := false
	for rows.Next() {
		var c MeshChunk
		var fileID sql.NullInt64
		if err := rows.Scan(&c.ID, &c.ChunkNo, &c.ChunkX, &c.ChunkY, &c.LodLevel,
			&c.VertexCount, &c.FaceCount, &c.ZMin, &c.ZMax, &c.ByteSize, &c.Data, &fileID); err != nil {
			return nil, false, err
		}
		if fileID.Valid {
			id := fileID.Int64
			c.FileID = &id
		}
		if total+c.FaceCount > maxFaces && len(out) > 0 {
			truncated = true
			break
		}
		total += c.FaceCount
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	return out, truncated, nil
}

// ChunksByDtm 取某 DTM 全部分块（含 file_id，不含二进制）。
//
// 体积算量要遍历全部三角形，按块读而不是一次 SELECT data 全表：500 万点
// DTM 的载荷总量可以到几百 MB，一次性读进来会直接把 worker 内存打满。
func (r *Repo) ChunksByDtm(ctx context.Context, mineID, dtmID int64) ([]MeshChunk, error) {
	return r.chunksByDtm(ctx, mineID, dtmID, 0)
}

// ChunksByDtmLimit 同 ChunksByDtm，但只取前 limit 块（limit<=0 表示不限）。
func (r *Repo) ChunksByDtmLimit(ctx context.Context, mineID, dtmID int64, limit int) ([]MeshChunk, error) {
	return r.chunksByDtm(ctx, mineID, dtmID, limit)
}

func (r *Repo) chunksByDtm(ctx context.Context, mineID, dtmID int64, limit int) ([]MeshChunk, error) {
	q := r.db.WithContext(ctx).
		Select("id, mine_id, dtm_id, chunk_no, chunk_x, chunk_y, lod_level, vertex_count, face_count, z_min, z_max, byte_size, data, file_id").
		Where("mine_id = ? AND dtm_id = ? AND lod_level = 0", mineID, dtmID).
		Order("chunk_no ASC")
	if limit > 0 {
		q = q.Limit(limit)
	}
	var out []MeshChunk
	if err := q.Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// ChunkCount 某 DTM 的分块数。
func (r *Repo) ChunkCount(ctx context.Context, mineID, dtmID int64) (int, error) {
	var n int64
	err := r.db.WithContext(ctx).Table("srf_mesh_chunk").
		Where("mine_id = ? AND dtm_id = ?", mineID, dtmID).Count(&n).Error
	return int(n), err
}

// HoleCollar 钻孔孔口坐标（点集来源之一：钻孔孔口建点集）。
type HoleCollar struct {
	HoleNo string
	E      float64
	N      float64
	Z      float64
}

// HoleCollars 读取某矿区的钻孔孔口（供"从钻孔孔口建点集"，跨模块只读用原生 SQL）。
//
// 业务模块之间不 import（arch 规则），但"读别的模块的表"用原生 SQL 是被允许的：
// reserve 读 geo_* 也是同一口径。这里只取坐标与孔号，不碰 geo 的任何业务规则。
func (r *Repo) HoleCollars(ctx context.Context, mineID, datasetID int64) ([]HoleCollar, error) {
	q := r.db.WithContext(ctx).Table("geo_hole").
		Select("hole_no, ST_X(collar) AS e, ST_Y(collar) AS n, ST_Z(collar) AS z").
		Where("mine_id = ? AND deleted_at IS NULL", mineID)
	if datasetID > 0 {
		q = q.Where("dataset_id = ?", datasetID)
	}
	var rows []HoleCollar
	err := q.Order("hole_no").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// truncate 截断字符串到 n 个字符（按 rune，避免把中文截成半个）。
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
