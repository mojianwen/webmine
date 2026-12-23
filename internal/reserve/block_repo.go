// block_repo.go 块段（M3 主线2）的数据访问层。
//
// 沿用 repo.go 的约定：所有方法必须带 mine_id、软删表带 deleted_at IS NULL。
// 本文件额外承担一件事：**PostGIS 几何只在这里出现**。
// 服务层拿到的 Block.Boundary 是 WKT 文本，写入统一走 ST_GeomFromText(?, 0)，
// 面积统一由 ST_Area 算（鞋带公式的 GEOS 实现，含孔洞扣除），
// 这样"面积是谁算的"只有一个答案，不会出现 Go 侧与 SQL 侧算出两个数的情况。
package reserve

import (
	"context"
	"database/sql/driver"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// ===== 块段读写 =====

// BlockInsert 插入一个块段，回填自增 ID 与 PG 算出的水平投影面积。
//
// area_horizontal 由 ST_Area 现算而不是信任调用方传入：块段边界的面积是几何属性，
// 手算容易与边界对不上（尤其含孔洞时）。area_vertical / area_true 需要倾角，
// 由服务层按 ALG-10 换算后传入。
func (r *Repo) BlockInsert(ctx context.Context, tx *gorm.DB, b *Block) error {
	return r.pick(tx).WithContext(ctx).Raw(`
		INSERT INTO res_block (
			mine_id, project_id, segment_id, block_no, block_name,
			boundary, area_horizontal, area_vertical, area_true,
			reserve_category, source_mode, level_id, explore_line, hole_count,
			is_extrapolated, calc_status, created_by, updated_by, remark
		) VALUES (
			?, ?, ?, ?, ?,
			ST_GeomFromText(?, 0), ST_Area(ST_GeomFromText(?, 0)), ?, ?,
			?, ?, ?, ?, ?,
			?, ?, ?, ?, ?
		)
		RETURNING id, area_horizontal`,
		b.MineID, b.ProjectID, b.SegmentID, b.BlockNo, b.BlockName,
		b.Boundary, b.Boundary, b.AreaVertical, b.AreaTrue,
		b.ReserveCategory, b.SourceMode, b.LevelID, b.ExploreLine, b.HoleCount,
		b.IsExtrapolated, b.CalcStatus, b.CreatedBy, b.UpdatedBy, b.Remark,
	).Row().Scan(&b.ID, &b.AreaHorizontal)
}

// BlockGet 取单个块段（带边界 WKT）。
func (r *Repo) BlockGet(ctx context.Context, mineID, id int64) (*Block, error) {
	var out []Block
	err := r.db.WithContext(ctx).Raw(`
		SELECT b.id, b.mine_id, b.project_id, b.segment_id, b.block_no, b.block_name,
		       ST_AsText(b.boundary) AS boundary_wkt,
		       b.area_horizontal, b.area_vertical, b.area_true,
		       b.reserve_category, b.source_mode, b.level_id, b.explore_line,
		       b.hole_count, b.is_extrapolated, b.calc_status,
		       b.created_at, b.updated_at, b.version, b.remark
		FROM res_block b
		WHERE b.id = ? AND b.mine_id = ? AND b.deleted_at IS NULL`, id, mineID).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, ErrNotFound
	}
	return &out[0], nil
}

// BlockQuery 块段列表查询条件（API-107）。
type BlockQuery struct {
	ProjectID       int64
	SegmentID       int64
	ReserveCategory string
	CalcStatus      string
	OnlyPending     bool
	Page            int
	Size            int
}

// BlockView 列表行：块段 + 矿段号 + 中段号（前端表格直接渲染）。
type BlockView struct {
	Block
	SegmentNo string `gorm:"column:segment_no" json:"segmentNo"`
	LevelCode string `gorm:"column:level_code" json:"levelCode"`
}

// BlockList 块段列表（API-107，含 calcStatus 供前端标"需重算"）。
func (r *Repo) BlockList(ctx context.Context, mineID int64, q BlockQuery) ([]BlockView, int64, error) {
	where := `b.mine_id = ? AND b.deleted_at IS NULL`
	args := []any{mineID}
	if q.ProjectID > 0 {
		where += ` AND b.project_id = ?`
		args = append(args, q.ProjectID)
	}
	if q.SegmentID > 0 {
		where += ` AND b.segment_id = ?`
		args = append(args, q.SegmentID)
	}
	if q.ReserveCategory != "" {
		where += ` AND b.reserve_category = ?`
		args = append(args, q.ReserveCategory)
	}
	if q.CalcStatus != "" {
		where += ` AND b.calc_status = ?`
		args = append(args, q.CalcStatus)
	}
	if q.OnlyPending {
		where += ` AND b.calc_status IN ('pending','stale')`
	}

	var total int64
	if err := r.db.WithContext(ctx).Raw(
		`SELECT count(*) FROM res_block b WHERE `+where, args...).Scan(&total).Error; err != nil {
		return nil, 0, err
	}

	if q.Page <= 0 {
		q.Page = 1
	}
	if q.Size <= 0 || q.Size > 500 {
		q.Size = 50
	}
	rows := make([]BlockView, 0, q.Size)
	err := r.db.WithContext(ctx).Raw(`
		SELECT b.id, b.mine_id, b.project_id, b.segment_id, b.block_no, b.block_name,
		       ST_AsText(b.boundary) AS boundary_wkt,
		       b.area_horizontal, b.area_vertical, b.area_true,
		       b.reserve_category, b.source_mode, b.level_id, b.explore_line,
		       b.hole_count, b.is_extrapolated, b.calc_status,
		       b.created_at, b.updated_at, b.version, b.remark,
		       COALESCE(sg.segment_no, '') AS segment_no,
		       COALESCE(lv.code, '')       AS level_code
		FROM res_block b
		LEFT JOIN res_segment sg ON sg.id = b.segment_id
		LEFT JOIN prj_level lv   ON lv.id = b.level_id
		WHERE `+where+`
		ORDER BY b.block_no
		LIMIT ? OFFSET ?`, append(args, q.Size, (q.Page-1)*q.Size)...).Scan(&rows).Error
	return nonNil(rows), total, err
}

// BlocksByIDs 按 ID 批量取块段（计算入口用；空切片由 service 层拦）。
func (r *Repo) BlocksByIDs(ctx context.Context, mineID int64, ids []int64) ([]BlockView, error) {
	if len(ids) == 0 {
		return []BlockView{}, nil
	}
	rows := make([]BlockView, 0, len(ids))
	err := r.db.WithContext(ctx).Raw(`
		SELECT b.id, b.mine_id, b.project_id, b.segment_id, b.block_no, b.block_name,
		       ST_AsText(b.boundary) AS boundary_wkt,
		       b.area_horizontal, b.area_vertical, b.area_true,
		       b.reserve_category, b.source_mode, b.level_id, b.explore_line,
		       b.hole_count, b.is_extrapolated, b.calc_status,
		       b.created_at, b.updated_at, b.version, b.remark,
		       COALESCE(sg.segment_no, '') AS segment_no,
		       COALESCE(lv.code, '')       AS level_code
		FROM res_block b
		LEFT JOIN res_segment sg ON sg.id = b.segment_id
		LEFT JOIN prj_level lv   ON lv.id = b.level_id
		WHERE b.mine_id = ? AND b.deleted_at IS NULL AND b.id = ANY(?::bigint[])
		ORDER BY b.block_no`, mineID, Int64Slice(ids)).Scan(&rows).Error
	return nonNil(rows), err
}

// BlockAreaSum 项目内块段面积合计与条数（EX-30 覆盖校验的分母/分子之一）。
func (r *Repo) BlockAreaSum(ctx context.Context, mineID, projectID int64) (float64, int, error) {
	var row struct {
		Sum   float64 `gorm:"column:sum_area"`
		Count int     `gorm:"column:cnt"`
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT COALESCE(SUM(COALESCE(area_horizontal, 0)), 0) AS sum_area, count(*) AS cnt
		FROM res_block WHERE mine_id = ? AND project_id = ? AND deleted_at IS NULL`,
		mineID, projectID).Scan(&row).Error
	return row.Sum, row.Count, err
}

// BlockOverlapWith 找出与给定多边形真正相交（交集面积 > 容差）的已有块段号。
//
// 为什么不用 bbox 相交（&&）：相邻块段的包围盒天然相交，用 && 会把所有邻居都报成重叠。
// 容差 1e-6 m² 是为了放过"共用一条边界"的情形——那是正常划块，不是重叠。
//
// 必须收 tx：这个检查在划分事务里跑，查的是"本批次刚插入的行"。
// 用 r.db 会走另一条连接，看不到未提交的行，等于什么都没检查
// （线上表现：重叠块段顺利入库，储量被算两遍而报表毫无异常）。
func (r *Repo) BlockOverlapWith(ctx context.Context, tx *gorm.DB, mineID, projectID int64, excludeID int64, wkt string) ([]string, error) {
	var nos []string
	err := tx.WithContext(ctx).Raw(`
		SELECT b.block_no
		FROM res_block b
		WHERE b.mine_id = ? AND b.project_id = ? AND b.deleted_at IS NULL
		  AND b.id <> ?
		  AND ST_Intersects(b.boundary, ST_GeomFromText(?, 0))
		  AND ST_Area(ST_Intersection(b.boundary, ST_GeomFromText(?, 0))) > 1e-6
		ORDER BY b.block_no`, mineID, projectID, excludeID, wkt, wkt).Scan(&nos).Error
	return nonNil(nos), err
}

// BlockOverlapWithin 检查一批块段内部是否两两重叠（划分提交后的自检）。
//
// 返回重叠的成对块段号。空结果表示这批块段互不重叠。
// 与 BlockOverlapWith 同理必须走 tx——批内重叠查的就是刚插入的那几行。
func (r *Repo) BlockOverlapWithin(ctx context.Context, tx *gorm.DB, ids []int64) ([][2]string, error) {
	out := make([][2]string, 0)
	if len(ids) < 2 {
		return out, nil
	}
	var rows []struct {
		A string `gorm:"column:a_no"`
		B string `gorm:"column:b_no"`
	}
	err := tx.WithContext(ctx).Raw(`
		SELECT a.block_no AS a_no, b.block_no AS b_no
		FROM res_block a
		JOIN res_block b ON a.id < b.id
		WHERE a.deleted_at IS NULL AND b.deleted_at IS NULL
		  AND a.id = ANY(?::bigint[]) AND b.id = ANY(?::bigint[])
		  AND ST_Intersects(a.boundary, b.boundary)
		  AND ST_Area(ST_Intersection(a.boundary, b.boundary)) > 1e-6
		ORDER BY a.block_no, b.block_no`, Int64Slice(ids), Int64Slice(ids)).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, x := range rows {
		out = append(out, [2]string{x.A, x.B})
	}
	return out, nil
}

// BlockGeomValid 校验 WKT 多边形是否可用于划块（闭合、无自交、至少 4 个点含闭合点）。
//
// 交给 PostGIS 判而不是在 Go 里写一遍：ST_IsValid 用的是 GEOS 的完整规则集，
// 自己实现的自交判定永远会漏掉某类退化情形（重合边、尖刺、孔洞穿越）。
func (r *Repo) BlockGeomValid(ctx context.Context, wkt string) (valid bool, points int, err error) {
	var row struct {
		Valid  bool `gorm:"column:is_valid"`
		Points int  `gorm:"column:npoints"`
		IsPoly bool `gorm:"column:is_poly"`
	}
	err = r.db.WithContext(ctx).Raw(`
		SELECT ST_IsValid(g) AS is_valid,
		       ST_NPoints(g) AS npoints,
		       GeometryType(g) = 'POLYGON' AS is_poly
		FROM (SELECT ST_GeomFromText(?, 0) AS g) t`, wkt).Scan(&row).Error
	if err != nil {
		// WKT 本身解析不了（语法错）也归到"几何非法"，由服务层给 50001。
		return false, 0, nil
	}
	return row.Valid && row.IsPoly, row.Points, nil
}

// BlockSetCalcStatus 批量改计算状态（pending / calculated / stale）。
func (r *Repo) BlockSetCalcStatus(ctx context.Context, tx *gorm.DB, ids []int64, status string, by int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	res := r.pick(tx).WithContext(ctx).Exec(`
		UPDATE res_block SET calc_status = ?, updated_at = now(), updated_by = ?, version = version + 1
		WHERE id = ANY(?::bigint[]) AND deleted_at IS NULL`, status, by, Int64Slice(ids))
	return res.RowsAffected, res.Error
}

// BlockSoftDelete 软删块段（合并/分解后旧块段不再作为独立块段存在）。
func (r *Repo) BlockSoftDelete(ctx context.Context, tx *gorm.DB, id int64, by int64) error {
	return r.pick(tx).WithContext(ctx).Exec(`
		UPDATE res_block SET deleted_at = now(), updated_at = now(), updated_by = ?, version = version + 1
		WHERE id = ? AND deleted_at IS NULL`, by, id).Error
}

// BlockSaveBoundary 改边界并重算水平投影面积（合并/分解的落点）。
func (r *Repo) BlockSaveBoundary(ctx context.Context, tx *gorm.DB, id int64, wkt string, areaVertical, areaTrue *float64, by int64, remark *string) error {
	return r.pick(tx).WithContext(ctx).Exec(`
		UPDATE res_block SET
			boundary = ST_GeomFromText(?, 0),
			area_horizontal = ST_Area(ST_GeomFromText(?, 0)),
			area_vertical = ?, area_true = ?, remark = ?,
			calc_status = 'pending', updated_at = now(), updated_by = ?, version = version + 1
		WHERE id = ? AND deleted_at IS NULL`,
		wkt, wkt, areaVertical, areaTrue, remark, by, id).Error
}

// BlockSplitGeom 用一条切割线把块段切成两块，返回两个 WKT。
//
// ST_Split 要求切割线是 LineString 且与多边形边界相交两次；切不动（线完全在内部、
// 或与边界相切）时返回 1 个面或空集合，此时服务层按"切割线不合法"报错。
func (r *Repo) BlockSplitGeom(ctx context.Context, wkt, bladeWKT string) ([]string, error) {
	var rows []struct {
		WKT string `gorm:"column:wkt"`
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT ST_AsText(g) AS wkt
		FROM (SELECT ST_GeomFromText(?, 0) AS poly, ST_GeomFromText(?, 0) AS blade) p,
		     LATERAL (SELECT (ST_Dump(ST_Split(p.poly, p.blade))).geom AS g) d
		WHERE GeometryType(g) = 'POLYGON'`, wkt, bladeWKT).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, x := range rows {
		out = append(out, x.WKT)
	}
	return out, nil
}

// BlockUnionGeom 合并两个块段边界，返回 union 后的 WKT 与是否仍为单一多边形。
//
// 不相邻的两块 union 出来是 MultiPolygon——那说明用户选错了块段，
// 不能"照样合并"，否则新块段的面积等于两块之和但中间是空的，储量直接虚高。
func (r *Repo) BlockUnionGeom(ctx context.Context, wktA, wktB string) (string, bool, error) {
	var row struct {
		WKT   string `gorm:"column:wkt"`
		IsOne bool   `gorm:"column:is_one"`
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT ST_AsText(u) AS wkt, GeometryType(u) = 'POLYGON' AS is_one
		FROM (SELECT ST_Union(ST_GeomFromText(?, 0), ST_GeomFromText(?, 0)) AS u) t`,
		wktA, wktB).Scan(&row).Error
	return row.WKT, row.IsOne, err
}

// ===== 计算链 res_calc_chain =====

// ChainNextCode 生成项目内下一个计算链编号 CH-{projectID}-{序号}。
//
// 用 MAX(序号)+1 而不是 count(*)+1：删过链之后 count 会回退，撞上唯一索引
// uq_res_calc_chain_code。并发提交时仍可能撞号，由调用方按 23505 重试一次。
func (r *Repo) ChainNextCode(ctx context.Context, projectID int64) (string, error) {
	prefix := fmt.Sprintf("%s-%d-", calcChainCodePrefix, projectID)
	var next int
	err := r.db.WithContext(ctx).Raw(`
		SELECT COALESCE(MAX(NULLIF(regexp_replace(code, '^.*-', ''), '')::int), 0) + 1
		FROM res_calc_chain
		WHERE project_id = ? AND code LIKE ?`, projectID, prefix+"%").Scan(&next).Error
	if err != nil {
		return "", err
	}
	if next <= 0 {
		next = 1
	}
	return fmt.Sprintf("%s%03d", prefix, next), nil
}

// ChainInsert 插入计算链快照。
func (r *Repo) ChainInsert(ctx context.Context, tx *gorm.DB, c *CalcChain) error {
	return r.pick(tx).WithContext(ctx).Create(c).Error
}

// ChainGet 取计算链（API-109，BR-01 全字段）。
func (r *Repo) ChainGet(ctx context.Context, mineID, id int64) (*CalcChain, error) {
	var out []CalcChain
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ?", id, mineID).Limit(1).Find(&out).Error
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, ErrNotFound
	}
	return &out[0], nil
}

// ChainListByProject 项目内的计算链（PG-44/PG-45 选历史结果）。
//
// calcType 为空表示**不限类型**。这里原来是硬编码 calc_type='block'，
// 结果断面法算出来的链（calcType=section）永远不出现在列表里：
// 储量成果页要同时挑「块段链」和「断面链」，拿不到断面链就只能建块段法成果，
// 「两法（both）」与「断面法」两个选项在界面上等于不可用。
func (r *Repo) ChainListByProject(ctx context.Context, mineID, projectID int64, calcType string, limit int) ([]CalcChain, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := r.db.WithContext(ctx).Where("mine_id = ? AND project_id = ?", mineID, projectID)
	if calcType != "" {
		q = q.Where("calc_type = ?", calcType)
	}
	out := make([]CalcChain, 0, limit)
	err := q.Order("id DESC").Limit(limit).Find(&out).Error
	return nonNil(out), err
}

// ===== 块段计算结果 res_block_calc =====

// BlockCalcDeleteByChain 重算前清掉同一 chain 的旧结果（设计 8.4 的"先清后插"）。
//
// 不做行级 UPDATE：同一条链重算如果改了口径，旧行的 area_type 与新口径对不上，
// UPDATE 一半不如整批换掉——反正 chain 是"同口径"的标识。
func (r *Repo) BlockCalcDeleteByChain(ctx context.Context, tx *gorm.DB, chainID int64) error {
	return r.pick(tx).WithContext(ctx).
		Exec(`DELETE FROM res_block_calc WHERE chain_id = ?`, chainID).Error
}

// BlockCalcInsertBatch 批量写入计算结果。
func (r *Repo) BlockCalcInsertBatch(ctx context.Context, tx *gorm.DB, rows []*BlockCalc) error {
	if len(rows) == 0 {
		return nil
	}
	return r.pick(tx).WithContext(ctx).CreateInBatches(&rows, 200).Error
}

// BlockCalcView 计算结果行（带块段号，报告直接渲染）。
type BlockCalcView struct {
	BlockCalc
	BlockNo   string `gorm:"column:block_no" json:"blockNo"`
	BlockName string `gorm:"column:block_name" json:"blockName"`
	SegmentNo string `gorm:"column:segment_no" json:"segmentNo"`
	LevelCode string `gorm:"column:level_code" json:"levelCode"`
}

// BlockCalcListByChain 取某条链的全部计算结果（API-108）。
func (r *Repo) BlockCalcListByChain(ctx context.Context, chainID int64) ([]BlockCalcView, error) {
	rows := make([]BlockCalcView, 0, 128)
	err := r.db.WithContext(ctx).Raw(`
		SELECT bc.*, b.block_no, COALESCE(b.block_name, '') AS block_name,
		       COALESCE(sg.segment_no, '') AS segment_no,
		       COALESCE(lv.code, '')       AS level_code
		FROM res_block_calc bc
		JOIN res_block b       ON b.id = bc.block_id
		LEFT JOIN res_segment sg ON sg.id = b.segment_id
		LEFT JOIN prj_level lv   ON lv.id = b.level_id
		WHERE bc.chain_id = ?
		ORDER BY b.block_no`, chainID).Scan(&rows).Error
	return nonNil(rows), err
}

// ===== 跨模块只读：单位方案 / 换算系数 / 体重 / 矿段厚度 =====

// UnitScheme 单位方案（prj_unit_scheme 的最小投影）。
type UnitScheme struct {
	ID        int64  `gorm:"column:id"`
	Code      string `gorm:"column:code"`
	Name      string `gorm:"column:name"`
	GradeUnit string `gorm:"column:grade_unit"`
	OreUnit   string `gorm:"column:ore_unit"`
	MetalUnit string `gorm:"column:metal_unit"`
}

// UnitSchemeCurrent 取矿山当前生效的单位方案。
func (r *Repo) UnitSchemeCurrent(ctx context.Context, mineID int64) (*UnitScheme, error) {
	var out []UnitScheme
	err := r.db.WithContext(ctx).Raw(`
		SELECT id, code, name, grade_unit, ore_unit, metal_unit
		FROM prj_unit_scheme
		WHERE mine_id = ? AND deleted_at IS NULL AND is_current
		LIMIT 1`, mineID).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, ErrNotFound
	}
	return &out[0], nil
}

// UnitFactor 换算系数行（金属量换算的唯一依据）。
type UnitFactor struct {
	ID          int64   `gorm:"column:id"`
	Factor      float64 `gorm:"column:factor"`
	FormulaText string  `gorm:"column:formula_text"`
}

// UnitFactorByUnits 按单位组合取换算系数（同一矿山同一组合唯一）。
func (r *Repo) UnitFactorByUnits(ctx context.Context, mineID int64, gradeUnit, oreUnit, metalUnit string) (*UnitFactor, error) {
	var out []UnitFactor
	err := r.db.WithContext(ctx).Raw(`
		SELECT id, factor, formula_text
		FROM prj_unit_factor
		WHERE mine_id = ? AND grade_unit = ? AND ore_unit = ? AND metal_unit = ?
		LIMIT 1`, mineID, gradeUnit, oreUnit, metalUnit).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, ErrNotFound
	}
	return &out[0], nil
}

// DensityAvg 体重平均值与参与样本数。
//
// 有样品关联的行按样品长度加权（ALG-09 的核心口径：3.5/5.0/1.5 m 三条体重样，
// 不能简单算术平均）；没有关联样品的行等权计入——这类行通常是"岩性平均"或
// "全矿统一"的历史值，本身已是代表值。
//
// lithCodes 为空表示全矿平均（density_mode=mine_avg）。
func (r *Repo) DensityAvg(ctx context.Context, mineID int64, lithCodes []string) (float64, int, error) {
	q := `
		SELECT COALESCE(SUM(d.density_value * COALESCE(w.len, 1)) / NULLIF(SUM(COALESCE(w.len, 1)), 0), 0) AS avg_density,
		       count(*) AS n
		FROM geo_sample_density d
		LEFT JOIN LATERAL (
			SELECT (s.depth_to - s.depth_from) AS len FROM geo_sample s WHERE s.id = d.sample_id
		) w ON true
		WHERE d.mine_id = ?`
	args := []any{mineID}
	if len(lithCodes) > 0 {
		q += ` AND d.lith_code = ANY(?::varchar[])`
		args = append(args, StringSlice(lithCodes))
	}
	var row struct {
		Avg float64 `gorm:"column:avg_density"`
		N   int     `gorm:"column:n"`
	}
	err := r.db.WithContext(ctx).Raw(q, args...).Scan(&row).Error
	return row.Avg, row.N, err
}

type SegmentThick struct {
	SegmentID           int64    `gorm:"column:id"`
	SegLength           float64  `gorm:"column:seg_length"`
	LithCode            string   `gorm:"column:lith_code"`
	Grades              []byte   `gorm:"column:grades"`
	HoleDip             *float64 `gorm:"column:hole_dip"`
	HoleAzimuth         *float64 `gorm:"column:hole_azimuth"`
	VariableOrientation bool     `gorm:"column:variable_orientation"`
}

func (r *Repo) SegmentsThickByIDs(ctx context.Context, mineID int64, ids []int64) (map[int64]SegmentThick, error) {
	out := make(map[int64]SegmentThick, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var rows []SegmentThick
	err := r.db.WithContext(ctx).Raw(`
		SELECT s.id, s.seg_length, COALESCE(s.lith_code, '') AS lith_code, s.grades,
		       h.dip AS hole_dip, h.azimuth AS hole_azimuth,
		       EXISTS (SELECT 1 FROM geo_hole_survey sv
		               WHERE sv.mine_id = h.mine_id AND sv.hole_id = h.id
		                 AND (sv.dip <> h.dip OR (abs(h.dip) <> 90 AND sv.azimuth <> h.azimuth))) AS variable_orientation
		FROM res_segment s
		LEFT JOIN geo_hole h ON h.id = s.hole_id AND h.mine_id = s.mine_id AND h.deleted_at IS NULL
		WHERE s.mine_id = ? AND s.deleted_at IS NULL AND s.id = ANY(?::bigint[])`,
		mineID, Int64Slice(ids)).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, x := range rows {
		out[x.SegmentID] = x
	}
	return out, nil
}

// BlockNoSet 取项目内已占用的块段号集合（只含未软删——唯一索引就是按这个口径建的）。
func (r *Repo) BlockNoSet(ctx context.Context, mineID, projectID int64) (map[string]bool, error) {
	var nos []string
	err := r.db.WithContext(ctx).Raw(`
		SELECT block_no FROM res_block
		WHERE mine_id = ? AND project_id = ? AND deleted_at IS NULL`,
		mineID, projectID).Scan(&nos).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(nos))
	for _, n := range nos {
		out[n] = true
	}
	return out, nil
}

// ProjectExistsInMine 校验项目归属（复用 repo.go 的 ProjectExists 语义，这里给 block 层一个别名）。
func (r *Repo) ProjectExistsInMine(ctx context.Context, mineID, projectID int64) (bool, error) {
	return r.ProjectExists(ctx, mineID, projectID)
}

// trimWKT 去掉 WKT 前后的空白（前端复制来的坐标常带换行）。
func trimWKT(s string) string { return strings.TrimSpace(s) }

// StringSlice 映射 PG 的 varchar[] 参数（只写不读，与 repo.go 的 Int64Slice 同构）。
//
// 用法固定为 `= ANY(?::varchar[])`：直接把 []string 传给 ANY 会让 PG 收到
// 无法解析的数组常量（22P02），必须转成数组文本 {MAG,SKARN}。
type StringSlice []string

// Value 序列化为 PG 数组文本格式 {a,b,c}。
func (s StringSlice) Value() (driver.Value, error) {
	if len(s) == 0 {
		return "{}", nil
	}
	// 元素代号限定字母数字与下划线，无需转义。
	return "{" + strings.Join(s, ",") + "}", nil
}
