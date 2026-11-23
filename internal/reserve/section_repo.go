// section_repo.go 断面法（M3 主线3）的数据访问层。
//
// 约定与 repo.go / block_repo.go 一致：
//   - 所有方法必须显式带 mine_id，禁止裸查业务表；
//   - 软删除表统一加 deleted_at IS NULL（不依赖 gorm 软删插件）；
//   - 需要与业务数据同事务的方法额外收 tx 参数（nil 走默认连接）。
//
// 几何只在这一层出现：
//
//	写 —— ST_GeomFromText(?, 0)，SRID 固定 0（设计 4.4.1：平面坐标不带投影）。
//	读 —— ST_AsText 起别名，用 `->` 只读字段承接。
//	算 —— ST_Area / ST_Distance / ST_IsValid / ST_NPoints / ST_Extent 全在 SQL 里，
//	     不把几何拉到 Go 里重算（GEOS 比手写射线法可靠得多）。
//
// 一条踩过的坑（写在最前面，省得下一个人再踩）：
//
//	闭合判据必须用 ST_NPoints(geom) >= 4，不能用 ST_IsClosed。
//	ST_IsClosed 只对 LineString 有意义，对 Polygon 恒返回 false——
//	用它做判据会让所有轮廓都被判成"未闭合"，断面法永远算不了。
package reserve

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// ===== 断面系列 =====

// SeriesInsert 新建系列。
func (r *Repo) SeriesInsert(ctx context.Context, tx *gorm.DB, s *SectionSeries) error {
	return r.pick(tx).WithContext(ctx).Create(s).Error
}

// SeriesGet 按 ID 取系列。
func (r *Repo) SeriesGet(ctx context.Context, mineID, id int64) (*SectionSeries, error) {
	var out SectionSeries
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ? AND deleted_at IS NULL", id, mineID).
		First(&out).Error
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &out, nil
}

// SeriesList 项目下的系列列表。
func (r *Repo) SeriesList(ctx context.Context, mineID, projectID int64) ([]SectionSeriesView, error) {
	var rows []SectionSeriesView
	err := r.db.WithContext(ctx).Raw(`
		SELECT s.id, s.code, s.name, s.direction_mode, s.azimuth, s.spacing,
		       COALESCE(s.start_station, 0) AS start_station,
		       COALESCE(s.end_station, 0)   AS end_station,
		       s.cut_thickness, s.level_id, s.section_count, s.created_at,
		       COALESCE(x.closed_count, 0) AS closed_count,
		       COALESCE(x.area_total, 0)   AS area_total
		FROM res_section_series s
		LEFT JOIN LATERAL (
		    SELECT count(*) FILTER (WHERE sec.is_closed) AS closed_count,
		           COALESCE(sum(sec.area_total), 0)      AS area_total
		    FROM res_section sec
		    WHERE sec.series_id = s.id AND sec.deleted_at IS NULL
		) x ON true
		WHERE s.mine_id = ? AND s.project_id = ? AND s.deleted_at IS NULL
		ORDER BY s.created_at DESC, s.id DESC`,
		mineID, projectID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// SeriesCodeTaken 系列编码是否已占用（唯一索引只约束未软删的行）。
func (r *Repo) SeriesCodeTaken(ctx context.Context, tx *gorm.DB, mineID, projectID int64, code string, excludeID int64) (bool, error) {
	var n int64
	q := r.pick(tx).WithContext(ctx).Raw(`
		SELECT count(*) FROM res_section_series
		WHERE mine_id = ? AND project_id = ? AND code = ? AND deleted_at IS NULL AND id <> ?`,
		mineID, projectID, code, excludeID)
	if err := q.Scan(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

// SeriesNextCode 生成下一个系列编码（SS1、SS2……）。
func (r *Repo) SeriesNextCode(ctx context.Context, tx *gorm.DB, mineID, projectID int64) (string, error) {
	var n int64
	err := r.pick(tx).WithContext(ctx).Raw(`
		SELECT COALESCE(max(NULLIF(regexp_replace(code, '\D', '', 'g'), '')::bigint), 0)
		FROM res_section_series
		WHERE mine_id = ? AND project_id = ? AND code ~ '^SS[0-9]+$'`,
		mineID, projectID).Scan(&n).Error
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("SS%d", n+1), nil
}

// SeriesSetCount 回写断面条数。
func (r *Repo) SeriesSetCount(ctx context.Context, tx *gorm.DB, id int64, n int) error {
	return r.pick(tx).WithContext(ctx).Exec(`
		UPDATE res_section_series SET section_count = ?, updated_at = now() WHERE id = ?`, n, id).Error
}

// ===== 断面 =====

// SectionRow 批量插入断面用的最小字段（几何用 WKT 传）。
type SectionRow struct {
	SectionNo    string
	Station      float64
	TraceWKT     string
	Azimuth      float64
	CutThickness float64
}

// SectionInsertBatch 批量插入断面（ST_GeomFromText 写位置线）。
//
// 用一条多值 INSERT 而不是逐条：50~500 条断面逐条往返会把请求拖到秒级，
// 而且中间失败会留下半套断面——而半套断面看起来跟"切制成功"没区别。
func (r *Repo) SectionInsertBatch(ctx context.Context, tx *gorm.DB, mineID, seriesID int64, rows []SectionRow) ([]int64, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	var sb strings.Builder
	sb.WriteString(`INSERT INTO res_section
		(mine_id, series_id, section_no, station, trace, azimuth, cut_thickness)
		VALUES `)
	args := make([]any, 0, len(rows)*6)
	for i, x := range rows {
		if i > 0 {
			sb.WriteString(",")
		}
		sb.WriteString("(?,?,?,?,ST_GeomFromText(?,0),?,?)")
		args = append(args, mineID, seriesID, x.SectionNo, x.Station, x.TraceWKT, x.Azimuth, x.CutThickness)
	}
	sb.WriteString(" RETURNING id")

	var ids []int64
	if err := r.pick(tx).WithContext(ctx).Raw(sb.String(), args...).Scan(&ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

// SectionGet 按 ID 取断面（带 WKT）。
func (r *Repo) SectionGet(ctx context.Context, mineID, id int64) (*Section, error) {
	var out Section
	err := r.db.WithContext(ctx).Raw(`
		SELECT id, mine_id, series_id, section_no, station, azimuth, cut_thickness,
		       area_total, polygon_count, is_closed, is_merged, is_extrapolated,
		       created_at, updated_at, created_by, deleted_at, version,
		       ST_AsText(trace) AS trace_wkt
		FROM res_section
		WHERE id = ? AND mine_id = ? AND deleted_at IS NULL`, id, mineID).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	if out.ID == 0 {
		return nil, ErrNotFound
	}
	return &out, nil
}

// SectionListBySeries 系列下的断面（按桩号升序）。
//
// 排序用 station 而不是 section_no：断面号是给人看的（"100线"、"50线"），
// 字符串序会把 100 排到 50 前面，而 ALG-12 第 1 步要求"沿走向升序"。
// 桩号是数值，才是真正可排序的那个量；断面号仅在报告里展示。
func (r *Repo) SectionListBySeries(ctx context.Context, mineID, seriesID int64) ([]Section, error) {
	var rows []Section
	err := r.db.WithContext(ctx).Raw(`
		SELECT id, mine_id, series_id, section_no, station, azimuth, cut_thickness,
		       area_total, polygon_count, is_closed, is_merged, is_extrapolated,
		       created_at, updated_at, created_by, deleted_at, version,
		       ST_AsText(trace) AS trace_wkt
		FROM res_section
		WHERE mine_id = ? AND series_id = ? AND deleted_at IS NULL
		ORDER BY station ASC, id ASC`, mineID, seriesID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// SectionSummaries 系列下断面的"面积/闭合"摘要（供断面法计算整批校验）。
type SectionSummary struct {
	ID           int64    `gorm:"column:id"`
	SectionNo    string   `gorm:"column:section_no"`
	Station      float64  `gorm:"column:station"`
	Azimuth      float64  `gorm:"column:azimuth"`
	AreaTotal    *float64 `gorm:"column:area_total"`
	PolygonCount int      `gorm:"column:polygon_count"`
	IsClosed     bool     `gorm:"column:is_closed"`
	IsExtrap     bool     `gorm:"column:is_extrapolated"`
	// MeasuredTrace 断面真实存在且有实测轮廓（derive_pinchout_type 的判据）。
	MeasuredTrace bool `gorm:"column:measured_trace"`
}

// SectionSummariesBySeries 取系列下断面摘要（面积直接从轮廓实时汇总）。
//
// 为什么不直接读 res_section.area_total：那个列是"上次保存轮廓时的快照"，
// 一旦有人绕过 API 改了几何，它就跟实际不符。储量计算宁可多算一次
// ST_Area，也不能用一个可能过期的缓存值。
func (r *Repo) SectionSummariesBySeries(ctx context.Context, mineID, seriesID int64) ([]SectionSummary, error) {
	var rows []SectionSummary
	err := r.db.WithContext(ctx).Raw(`
		SELECT sec.id, sec.section_no, sec.station, sec.azimuth,
		       COALESCE(p.area_net, 0)      AS area_total,
		       COALESCE(p.polygon_count, 0) AS polygon_count,
		       COALESCE(p.closed_count, 0) > 0
		         AND COALESCE(p.closed_count, 0) = COALESCE(p.polygon_count, 0) AS is_closed,
		       sec.is_extrapolated,
		       COALESCE(p.closed_count, 0) > 0 AS measured_trace
		FROM res_section sec
		LEFT JOIN LATERAL (
		    SELECT count(*) FILTER (WHERE pos.deleted_at IS NULL)                          AS polygon_count,
		           count(*) FILTER (WHERE pos.deleted_at IS NULL AND pos.is_closed)        AS closed_count,
		           -- 矿体面积减去夹石面积；outline 是辅助轮廓不参与
		           COALESCE(sum(CASE WHEN pos.polygon_kind = 'ore'   THEN pos.area_value END), 0)
		         - COALESCE(sum(CASE WHEN pos.polygon_kind = 'waste' THEN pos.area_value END), 0) AS area_net
		    FROM res_section_polygon pos
		    WHERE pos.section_id = sec.id
		) p ON true
		WHERE sec.mine_id = ? AND sec.series_id = ? AND sec.deleted_at IS NULL
		ORDER BY sec.station ASC, sec.id ASC`, mineID, seriesID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// SectionUpdateSummary 回写断面的面积/轮廓数/闭合标记。
//
// expectVersion > 0 时带乐观锁：并发保存两份轮廓时，后到的会被 version 条件
// 挡下并返回 errVersionConflict，而不是把前一份悄悄覆盖掉——
// 轮廓是计算输入，覆盖等于篡改计算书。
func (r *Repo) SectionUpdateSummary(ctx context.Context, tx *gorm.DB, id int64,
	areaTotal float64, polygonCount int, isClosed, isExtrap bool, expectVersion int) error {
	res := r.pick(tx).WithContext(ctx).Exec(`
		UPDATE res_section
		   SET area_total = ?, polygon_count = ?, is_closed = ?, is_extrapolated = ?,
		       updated_at = now(), version = version + 1
		 WHERE id = ? AND deleted_at IS NULL AND (? = 0 OR version = ?)`,
		round6(areaTotal), polygonCount, isClosed, isExtrap, id, expectVersion, expectVersion)
	if res.Error != nil {
		return res.Error
	}
	if expectVersion > 0 && res.RowsAffected == 0 {
		return errVersionConflict
	}
	return nil
}

// SectionTraceDistance 两断面位置线的垂直距离（ST_Distance）。
//
// 断面平行时即为走向方向间距；不平行时是"最近点距离"，不能代表走向间距——
// 那种情况必须走 ALG-12 的分段梯形（γ > 5°）。所以这里只给距离，
// 是否可用由服务层按夹角判定。
func (r *Repo) SectionTraceDistance(ctx context.Context, id1, id2 int64) (float64, error) {
	var d float64
	err := r.db.WithContext(ctx).Raw(`
		SELECT ST_Distance(a.trace, b.trace)
		FROM res_section a, res_section b
		WHERE a.id = ? AND b.id = ?`, id1, id2).Scan(&d).Error
	if err != nil {
		return 0, err
	}
	return d, nil
}

// ProjectExtent 项目范围（用于自动切制断面线）。
type ProjectExtent struct {
	MinE, MinN, MaxE, MaxN float64
	Source                 string // blocks / holes
}

// ExtentFromBlocks 由块段边界求项目范围。
func (r *Repo) ExtentFromBlocks(ctx context.Context, mineID, projectID int64) (*ProjectExtent, error) {
	var row struct {
		MinE, MinN, MaxE, MaxN *float64
		N                      int64
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT ST_XMin(e) AS min_e, ST_YMin(e) AS min_n,
		       ST_XMax(e) AS max_e, ST_YMax(e) AS max_n, cnt AS n
		FROM (
		    SELECT ST_Extent(boundary) AS e, count(*) AS cnt
		    FROM res_block
		    WHERE mine_id = ? AND project_id = ? AND deleted_at IS NULL AND boundary IS NOT NULL
		) t`, mineID, projectID).Scan(&row).Error
	if err != nil {
		return nil, err
	}
	if row.N == 0 || row.MinE == nil {
		return nil, nil
	}
	return &ProjectExtent{*row.MinE, *row.MinN, *row.MaxE, *row.MaxN, "blocks"}, nil
}

// ExtentFromHoles 由矿段关联的钻孔孔口求项目范围（块段还没划时的兜底）。
func (r *Repo) ExtentFromHoles(ctx context.Context, mineID, projectID int64) (*ProjectExtent, error) {
	var row struct {
		MinE, MinN, MaxE, MaxN *float64
		N                      int64
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT ST_XMin(e) AS min_e, ST_YMin(e) AS min_n,
		       ST_XMax(e) AS max_e, ST_YMax(e) AS max_n, cnt AS n
		FROM (
		    SELECT ST_Extent(h.collar) AS e, count(DISTINCT h.id) AS cnt
		    FROM res_segment s
		    JOIN geo_hole h ON h.id = s.hole_id AND h.deleted_at IS NULL
		    WHERE s.mine_id = ? AND s.project_id = ? AND s.deleted_at IS NULL
		) t`, mineID, projectID).Scan(&row).Error
	if err != nil {
		return nil, err
	}
	if row.N == 0 || row.MinE == nil {
		return nil, nil
	}
	return &ProjectExtent{*row.MinE, *row.MinN, *row.MaxE, *row.MaxN, "holes"}, nil
}

// ===== 断面轮廓 =====

// WKTPolygonStat WKT 多边形的几何体检结果。
//
// 有向面积不在这里算：ST_Area 恒返回正值，拿不到绕向；绕向由 Go 侧鞋带公式
// （calc.ShoelaceSignedArea）判定，两边各自算完再做交叉校验——这正是 ALG-11
// 约束 C1「ST_Area 与 Shoelace 必须一致（≤ 1e-4 m²）」的落地方式。
type WKTPolygonStat struct {
	VertexCount   int     `gorm:"column:vertex_count"`
	IsValid       bool    `gorm:"column:is_valid"`
	InvalidReason string  `gorm:"column:invalid_reason"`
	Area          float64 `gorm:"column:area"`
}

// WKTPolygonCheck 几何体检（顶点数 / 自交 / 面积）。
func (r *Repo) WKTPolygonCheck(ctx context.Context, wkt string) (*WKTPolygonStat, error) {
	var out WKTPolygonStat
	err := r.db.WithContext(ctx).Raw(`
		SELECT ST_NPoints(g) AS vertex_count,
		       ST_IsValid(g) AS is_valid,
		       CASE WHEN ST_IsValid(g) THEN '' ELSE ST_IsValidReason(g) END AS invalid_reason,
		       ST_Area(g) AS area
		FROM (SELECT ST_GeomFromText(?, 0) AS g) t`, trimWKT(wkt)).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// PolygonSoftDeleteBySection 全量覆盖前先把旧轮廓软删。
//
// 用软删而不是物理删：轮廓是"计算输入的证据"，改一次就该留一次版本痕迹。
// 唯一索引 uq_res_section_polygon 是 partial（deleted_at IS NULL），
// 所以软删之后同名 polygon_no 可以重新插入。
func (r *Repo) PolygonSoftDeleteBySection(ctx context.Context, tx *gorm.DB, mineID, sectionID, by int64) error {
	return r.pick(tx).WithContext(ctx).Exec(`
		UPDATE res_section_polygon
		   SET deleted_at = now(), updated_at = now(), version = version + 1
		 WHERE mine_id = ? AND section_id = ? AND deleted_at IS NULL`, mineID, sectionID).Error
}

// PolygonInsertRow 插入轮廓的字段。
type PolygonInsertRow struct {
	PolygonNo       string
	Kind            string
	WKT             string
	AreaValue       float64
	VertexCount     int
	IsClosed        bool
	IsExtrapolated  bool
	SourceSegmentID *int64
}

// PolygonInsertBatch 批量插入轮廓。
func (r *Repo) PolygonInsertBatch(ctx context.Context, tx *gorm.DB, mineID, sectionID, by int64, rows []PolygonInsertRow) ([]int64, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	var sb strings.Builder
	sb.WriteString(`INSERT INTO res_section_polygon
		(mine_id, section_id, polygon_no, polygon_kind, geom, area_value, vertex_count,
		 is_closed, is_self_intersect, is_extrapolated, source_segment_id, created_by)
		VALUES `)
	args := make([]any, 0, len(rows)*11)
	for i, x := range rows {
		if i > 0 {
			sb.WriteString(",")
		}
		sb.WriteString("(?,?,?,?,ST_GeomFromText(?,0),?,?,?,false,?,?,?)")
		args = append(args, mineID, sectionID, x.PolygonNo, x.Kind, x.WKT,
			round6(x.AreaValue), x.VertexCount, x.IsClosed, x.IsExtrapolated, x.SourceSegmentID, by)
	}
	sb.WriteString(" RETURNING id")
	var ids []int64
	if err := r.pick(tx).WithContext(ctx).Raw(sb.String(), args...).Scan(&ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

// PolygonListBySection 断面下的轮廓。
func (r *Repo) PolygonListBySection(ctx context.Context, mineID, sectionID int64) ([]SectionPolygon, error) {
	var rows []SectionPolygon
	err := r.db.WithContext(ctx).Raw(`
		SELECT id, mine_id, section_id, polygon_no, polygon_kind, area_value, vertex_count,
		       is_closed, is_self_intersect, is_extrapolated, source_segment_id,
		       created_at, updated_at, created_by, deleted_at, version,
		       ST_AsText(geom) AS geom_wkt
		FROM res_section_polygon
		WHERE mine_id = ? AND section_id = ? AND deleted_at IS NULL
		ORDER BY polygon_kind DESC, polygon_no ASC`, mineID, sectionID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// PolygonGet 取单条轮廓（尖灭要挂到轮廓上）。
func (r *Repo) PolygonGet(ctx context.Context, mineID, sectionID, id int64) (*SectionPolygon, error) {
	var out SectionPolygon
	err := r.db.WithContext(ctx).Raw(`
		SELECT id, mine_id, section_id, polygon_no, polygon_kind, area_value, vertex_count,
		       is_closed, is_self_intersect, is_extrapolated, source_segment_id,
		       created_at, updated_at, created_by, deleted_at, version,
		       ST_AsText(geom) AS geom_wkt
		FROM res_section_polygon
		WHERE id = ? AND mine_id = ? AND section_id = ? AND deleted_at IS NULL`,
		id, mineID, sectionID).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	if out.ID == 0 {
		return nil, ErrNotFound
	}
	return &out, nil
}

// PolygonAreaNet 断面的净面积（矿体 − 夹石）。
func (r *Repo) PolygonAreaNet(ctx context.Context, mineID, sectionID int64) (float64, int, error) {
	var row struct {
		Area  *float64
		Count int
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT COALESCE(sum(CASE WHEN polygon_kind = 'ore'   THEN area_value END), 0)
		     - COALESCE(sum(CASE WHEN polygon_kind = 'waste' THEN area_value END), 0) AS area,
		       count(*) AS count
		FROM res_section_polygon
		WHERE mine_id = ? AND section_id = ? AND deleted_at IS NULL AND polygon_kind <> 'outline'`,
		mineID, sectionID).Scan(&row).Error
	if err != nil {
		return 0, 0, err
	}
	if row.Area == nil {
		return 0, row.Count, nil
	}
	return *row.Area, row.Count, nil
}

// ===== 尖灭 / 外推 =====

// TaperInsert 记一条尖灭。
func (r *Repo) TaperInsert(ctx context.Context, tx *gorm.DB, t *SectionTaper) (int64, error) {
	var id int64
	q := `INSERT INTO res_section_taper
		(mine_id, section_polygon_id, taper_type, taper_object_id, basis_type,
		 area_before, area_after, created_by)
		VALUES (?,?,?,?,?,?,?,?)`
	args := []any{t.MineID, t.SectionPolygonID, t.TaperType, t.TaperObjectID, t.BasisType,
		round6(deref(t.AreaBefore)), round6(deref(t.AreaAfter)), t.CreatedBy}
	if strings.TrimSpace(t.TaperPointWKT) != "" {
		q = `INSERT INTO res_section_taper
			(mine_id, section_polygon_id, taper_type, taper_point, taper_object_id, basis_type,
			 area_before, area_after, created_by)
			VALUES (?,?,?,ST_GeomFromText(?,0),?,?,?,?,?)`
		args = []any{t.MineID, t.SectionPolygonID, t.TaperType, t.TaperPointWKT, t.TaperObjectID,
			t.BasisType, round6(deref(t.AreaBefore)), round6(deref(t.AreaAfter)), t.CreatedBy}
	}
	err := r.pick(tx).WithContext(ctx).Raw(q+" RETURNING id", args...).Scan(&id).Error
	return id, err
}

// TaperListBySection 断面下所有轮廓的尖灭记录。
func (r *Repo) TaperListBySection(ctx context.Context, mineID, sectionID int64) ([]SectionTaper, error) {
	var rows []SectionTaper
	err := r.db.WithContext(ctx).Raw(`
		SELECT t.id, t.mine_id, t.section_polygon_id, t.taper_type, t.taper_object_id,
		       t.basis_type, t.area_before, t.area_after, t.created_at, t.created_by,
		       COALESCE(ST_AsText(t.taper_point), '') AS taper_point_wkt
		FROM res_section_taper t
		JOIN res_section_polygon p ON p.id = t.section_polygon_id AND p.deleted_at IS NULL
		WHERE t.mine_id = ? AND p.section_id = ?
		ORDER BY t.created_at ASC, t.id ASC`, mineID, sectionID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// ExtrapInsert 记一条外推。
func (r *Repo) ExtrapInsert(ctx context.Context, tx *gorm.DB, e *SectionExtrap) (int64, error) {
	var id int64
	err := r.pick(tx).WithContext(ctx).Raw(`
		INSERT INTO res_section_extrap
		(mine_id, section_id, extrap_type, distance, scale_ratio, azimuth, dip,
		 params, volume_added, volume_ratio, basis_type, created_by)
		VALUES (?,?,?,?,?,?,?,?::jsonb,?,?,?,?) RETURNING id`,
		e.MineID, e.SectionID, e.ExtrapType, e.Distance, e.ScaleRatio, e.Azimuth, e.Dip,
		nullJSON(e.Params), e.VolumeAdded, e.VolumeRatio, e.BasisType, e.CreatedBy).Scan(&id).Error
	return id, err
}

// ExtrapListBySection 断面的外推记录。
func (r *Repo) ExtrapListBySection(ctx context.Context, mineID, sectionID int64) ([]SectionExtrap, error) {
	var rows []SectionExtrap
	err := r.db.WithContext(ctx).Raw(`
		SELECT id, mine_id, section_id, extrap_type, distance, scale_ratio, azimuth, dip,
		       params, volume_added, volume_ratio, basis_type, created_at, created_by
		FROM res_section_extrap
		WHERE mine_id = ? AND section_id = ?
		ORDER BY created_at ASC, id ASC`, mineID, sectionID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// SectionSetExtrapolated 标记断面含外推。
func (r *Repo) SectionSetExtrapolated(ctx context.Context, tx *gorm.DB, id int64) error {
	return r.pick(tx).WithContext(ctx).Exec(`
		UPDATE res_section SET is_extrapolated = true, updated_at = now(), version = version + 1
		 WHERE id = ?`, id).Error
}

// ===== 断面法计算 =====

// SectionCalcInsert 写一条断面法计算汇总。
func (r *Repo) SectionCalcInsert(ctx context.Context, tx *gorm.DB, c *SectionCalc) (int64, error) {
	var id int64
	err := r.pick(tx).WithContext(ctx).Raw(`
		INSERT INTO res_section_calc
		(mine_id, project_id, series_id, chain_id, formula_policy, total_volume, total_tonnage,
		 avg_grades, metal_mass, segment_count, category_summary, extrap_volume, is_valid)
		VALUES (?,?,?,?,?,?,?,?::jsonb,?::jsonb,?,?::jsonb,?,?) RETURNING id`,
		c.MineID, c.ProjectID, c.SeriesID, c.ChainID, c.FormulaPolicy,
		round6(c.TotalVolume), f64OrNil(c.TotalTonnage),
		jsonOrEmpty(c.AvgGrades), jsonOrEmpty(c.MetalMass), c.SegmentCount,
		nullJSON(c.CategorySummary), round6(c.ExtrapVolume), c.IsValid).Scan(&id).Error
	return id, err
}

// SectionCalcGet 按 ID 取汇总。
func (r *Repo) SectionCalcGet(ctx context.Context, mineID, id int64) (*SectionCalc, error) {
	var out SectionCalc
	err := r.db.WithContext(ctx).Raw(`
		SELECT id, mine_id, project_id, series_id, chain_id, formula_policy, total_volume,
		       total_tonnage, avg_grades, metal_mass, segment_count, category_summary,
		       extrap_volume, is_valid, created_at
		FROM res_section_calc
		WHERE id = ? AND mine_id = ?`, id, mineID).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	if out.ID == 0 {
		return nil, ErrNotFound
	}
	return &out, nil
}

// SectionCalcByChain 取某条链上的断面法结果（两法对比要用）。
func (r *Repo) SectionCalcByChain(ctx context.Context, mineID, chainID int64) (*SectionCalc, error) {
	var out SectionCalc
	err := r.db.WithContext(ctx).Raw(`
		SELECT id, mine_id, project_id, series_id, chain_id, formula_policy, total_volume,
		       total_tonnage, avg_grades, metal_mass, segment_count, category_summary,
		       extrap_volume, is_valid, created_at
		FROM res_section_calc
		WHERE mine_id = ? AND chain_id = ?
		ORDER BY id DESC LIMIT 1`, mineID, chainID).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	if out.ID == 0 {
		return nil, ErrNotFound
	}
	return &out, nil
}

// SectionCalcItemInsertBatch 批量写逐段明细。
func (r *Repo) SectionCalcItemInsertBatch(ctx context.Context, tx *gorm.DB, rows []*SectionCalcItem) error {
	if len(rows) == 0 {
		return nil
	}
	var sb strings.Builder
	sb.WriteString(`INSERT INTO res_section_calc_item
		(mine_id, section_calc_id, seq, from_section_no, to_section_no, area1, area2,
		 area_ratio, distance, formula, item_volume, cum_volume, is_extrapolated, reserve_category)
		VALUES `)
	args := make([]any, 0, len(rows)*14)
	for i, x := range rows {
		if i > 0 {
			sb.WriteString(",")
		}
		sb.WriteString("(?,?,?,?,?,?,?,?,?,?,?,?,?,?)")
		args = append(args, x.MineID, x.SectionCalcID, x.Seq, x.FromSectionNo, x.ToSectionNo,
			round6(x.Area1), round6(x.Area2), f64OrNil(x.AreaRatio), round3(x.Distance),
			x.Formula, round6(x.ItemVolume), round6(x.CumVolume), x.IsExtrapolated, x.ReserveCategory)
	}
	return r.pick(tx).WithContext(ctx).Exec(sb.String(), args...).Error
}

// SectionCalcItemList 逐段明细（计算书附录）。
func (r *Repo) SectionCalcItemList(ctx context.Context, calcID int64) ([]SectionCalcItem, error) {
	var rows []SectionCalcItem
	err := r.db.WithContext(ctx).Raw(`
		SELECT id, mine_id, section_calc_id, seq, from_section_no, to_section_no,
		       area1, area2, area_ratio, distance, formula, item_volume, cum_volume,
		       is_extrapolated, reserve_category, created_at
		FROM res_section_calc_item
		WHERE section_calc_id = ?
		ORDER BY seq ASC`, calcID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// SectionCalcDeleteByChain 复用同一条链重算前清旧结果。
func (r *Repo) SectionCalcDeleteByChain(ctx context.Context, tx *gorm.DB, mineID, chainID int64) error {
	return r.pick(tx).WithContext(ctx).Exec(`
		DELETE FROM res_section_calc WHERE mine_id = ? AND chain_id = ?`, mineID, chainID).Error
}

// SectionCalcListBySeries 系列的历史计算（PG-48 选历史结果）。
func (r *Repo) SectionCalcListBySeries(ctx context.Context, mineID, seriesID int64, limit int) ([]SectionCalc, error) {
	var rows []SectionCalc
	err := r.db.WithContext(ctx).Raw(`
		SELECT id, mine_id, project_id, series_id, chain_id, formula_policy, total_volume,
		       total_tonnage, avg_grades, metal_mass, segment_count, category_summary,
		       extrap_volume, is_valid, created_at
		FROM res_section_calc
		WHERE mine_id = ? AND series_id = ?
		ORDER BY created_at DESC, id DESC
		LIMIT ?`, mineID, seriesID, limit).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// ===== 两法对比 =====

// CompareGet 按 ID 取对比。
func (r *Repo) CompareGet(ctx context.Context, mineID, id int64) (*Compare, error) {
	var out Compare
	err := r.db.WithContext(ctx).Raw(`
		SELECT id, mine_id, project_id, reserve_version_id, block_tonnage, section_tonnage,
		       tonnage_diff_rate, block_metal, section_metal, metal_diff_rate,
		       diff_note, is_explained, created_at, created_by, version
		FROM res_compare
		WHERE id = ? AND mine_id = ?`, id, mineID).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	if out.ID == 0 {
		return nil, ErrNotFound
	}
	return &out, nil
}

// CompareByVersion 取某成果版本的对比（uq_res_compare 保证最多一条）。
func (r *Repo) CompareByVersion(ctx context.Context, mineID, versionID int64) (*Compare, error) {
	var out Compare
	err := r.db.WithContext(ctx).Raw(`
		SELECT id, mine_id, project_id, reserve_version_id, block_tonnage, section_tonnage,
		       tonnage_diff_rate, block_metal, section_metal, metal_diff_rate,
		       diff_note, is_explained, created_at, created_by, version
		FROM res_compare
		WHERE mine_id = ? AND reserve_version_id = ?`, mineID, versionID).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	if out.ID == 0 {
		return nil, ErrNotFound
	}
	return &out, nil
}

// CompareUpsert 写对比（同一成果版本只有一行，重复提交就覆盖）。
//
// 为什么不是"插入新行、取最新"：uq_res_compare 唯一索引建在 reserve_version_id 上，
// 一个版本只允许一条对比记录。设计 ALG-14 步骤 5 写的是"同一版本可有多次对比，
// 取最新"，与 DDL 冲突——这里按 DDL 走（唯一索引是硬约束），
// 重复提交表现为**覆盖同一条**并返回同一个 compareId，正好也满足 API-117 的幂等要求。
//
// 返回 (id, version)：覆盖时版本 +1，供 API-117 的响应带回给前端，
// 之后 API-118 补说明就带着这个 version 做并发条件。
func (r *Repo) CompareUpsert(ctx context.Context, tx *gorm.DB, c *Compare) (int64, int, error) {
	var id int64
	var version int
	err := r.pick(tx).WithContext(ctx).Raw(`
		INSERT INTO res_compare
		(mine_id, project_id, reserve_version_id, block_tonnage, section_tonnage,
		 tonnage_diff_rate, block_metal, section_metal, metal_diff_rate,
		 diff_note, is_explained, created_by)
		VALUES (?,?,?,?,?,?,?::jsonb,?::jsonb,?,?,?,?)
		ON CONFLICT (reserve_version_id) DO UPDATE SET
		    block_tonnage     = EXCLUDED.block_tonnage,
		    section_tonnage   = EXCLUDED.section_tonnage,
		    tonnage_diff_rate = EXCLUDED.tonnage_diff_rate,
		    block_metal       = EXCLUDED.block_metal,
		    section_metal     = EXCLUDED.section_metal,
		    metal_diff_rate   = EXCLUDED.metal_diff_rate,
		    -- 说明与"是否已解释"保留原值：重算对比不该把用户写过的说明冲掉
		    diff_note         = COALESCE(res_compare.diff_note, EXCLUDED.diff_note),
		    is_explained      = res_compare.is_explained,
		    version           = res_compare.version + 1
		RETURNING id, version`,
		c.MineID, c.ProjectID, c.ReserveVersionID, f64OrNil(c.BlockTonnage), f64OrNil(c.SectionTonnage),
		f64OrNil(c.TonnageDiffRate), jsonOrEmpty(c.BlockMetal), jsonOrEmpty(c.SectionMetal),
		// metal_diff_rate 是 numeric(8,4)（只存"最坏那个元素"的差异率），
		// 不是 jsonb：这里必须先解出数值再写。给它套 ::jsonb 会得
		// 42804（字段 numeric 收到 jsonb 表达式）——就是把"数值列当 jsonb 列用"。
		decodeFirstFloat(c.MetalDiffRate), c.DiffNote, c.IsExplained, c.CreatedBy).
		Row().Scan(&id, &version)
	return id, version, err
}

// CompareSetNote 保存差异说明（API-118）。
//
// expectVersion > 0 时带乐观锁：两个人同时改同一条对比的说明，
// 后到的会被挡住并返回 errVersionConflict（→ 40005），而不是把对方刚写的
// "为什么差 68%" 悄悄覆盖成自己那句更短的。差异说明是审计材料，
// 覆盖等于篡改依据。
func (r *Repo) CompareSetNote(ctx context.Context, tx *gorm.DB, mineID, id int64,
	note string, explained bool, expectVersion int) error {
	res := r.pick(tx).WithContext(ctx).Exec(`
		UPDATE res_compare
		   SET diff_note = ?, is_explained = ?, version = version + 1
		 WHERE id = ? AND mine_id = ? AND (? = 0 OR version = ?)`,
		note, explained, id, mineID, expectVersion, expectVersion)
	if res.Error != nil {
		return res.Error
	}
	if expectVersion > 0 && res.RowsAffected == 0 {
		return errVersionConflict
	}
	return nil
}

// ===== 断面法计算所需的跨表只读 =====

// SectionCategoryBySection 逐断面的储量类别（由轮廓的来源矿段反推）。
//
// 为什么需要它：res_section 没有 reserve_category 列，类别信息只在
// res_section_polygon.source_segment_id → res_segment.reserve_category 里。
// 一个断面可能压着多个矿段（不同类别），取**最保守**的那一类
// （measured < indicated < inferred 的"保守"方向是 inferred），
// 因为把推断量标成探明量是最危险的方向。
func (r *Repo) SectionCategoryBySection(ctx context.Context, mineID, seriesID int64) (map[int64]string, error) {
	var rows []struct {
		SectionID int64  `gorm:"column:section_id"`
		Category  string `gorm:"column:category"`
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT p.section_id,
		       CASE max(CASE s.reserve_category
		                     WHEN 'inferred' THEN 3 WHEN 'indicated' THEN 2 WHEN 'measured' THEN 1
		                     ELSE 0 END)
		            WHEN 3 THEN 'inferred'
		            WHEN 2 THEN 'indicated'
		            WHEN 1 THEN 'measured'
		            ELSE '' END AS category
		FROM res_section_polygon p
		JOIN res_section sec ON sec.id = p.section_id AND sec.deleted_at IS NULL
		LEFT JOIN res_segment s ON s.id = p.source_segment_id AND s.deleted_at IS NULL
		WHERE p.mine_id = ? AND sec.series_id = ? AND p.deleted_at IS NULL
		GROUP BY p.section_id`, mineID, seriesID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[int64]string, len(rows))
	for _, x := range rows {
		if x.Category != "" {
			out[x.SectionID] = x.Category
		}
	}
	return out, nil
}

// SegGradeWeighted 项目内的长度加权平均品位（断面法的品位来源）。
//
// 加权用 seg_length 而不是简单平均：一个 0.5 m 的富矿段和一个 20 m 的
// 贫矿段等权，算出来的品位会高得离谱。设计给了三种品位口径
// （section_avg / block_avg / hole_weighted），当前断面没有逐面品位存储，
// 所以统一落到"矿段长度加权"，并在计算链 manifest 里记 gradeFallback，
// 报告上也会打一行说明——不能让人以为这是逐面算出来的。
func (r *Repo) SegGradeWeighted(ctx context.Context, mineID, projectID, versionID, schemeID int64, element string) (float64, int, error) {
	var row struct {
		Grade *float64 `gorm:"column:grade"`
		N     int      `gorm:"column:n"`
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT CASE WHEN COALESCE(sum(seg_length), 0) = 0 THEN NULL
		            ELSE sum(seg_length * COALESCE((grades ->> ?)::numeric, 0)) / sum(seg_length)
		       END AS grade,
		       count(*) AS n
		FROM res_segment
		WHERE mine_id = ? AND project_id = ? AND dataset_version_id = ? AND cutoff_scheme_id = ?
		  AND deleted_at IS NULL AND status = 'valid'`,
		element, mineID, projectID, versionID, schemeID).Scan(&row).Error
	if err != nil {
		return 0, 0, err
	}
	if row.Grade == nil {
		return 0, row.N, nil
	}
	return *row.Grade, row.N, nil
}

// BlockTotals 块段法汇总（两法对比用）。
type BlockTotals struct {
	Tonnage    float64            `gorm:"column:tonnage"`
	Count      int                `gorm:"column:n"`
	Metal      map[string]float64 // 由 jsonb 汇总后解码
	Categories map[string]float64
}

// BlockTotalsByChain 按计算链汇总块段法的吨位/金属量/分类别吨位。
//
// metal_mass 是 jsonb（{元素: 金属量}），这里用 jsonb_each_text 展开后
// 按元素求和——直接 sum(jsonb) 在 PG 里没有定义。
func (r *Repo) BlockTotalsByChain(ctx context.Context, mineID, chainID int64) (*BlockTotals, error) {
	var head struct {
		Tonnage *float64 `gorm:"column:tonnage"`
		N       int      `gorm:"column:n"`
	}
	if err := r.db.WithContext(ctx).Raw(`
		SELECT COALESCE(sum(tonnage), 0) AS tonnage, count(*) AS n
		FROM res_block_calc
		WHERE mine_id = ? AND chain_id = ? AND is_valid = true`, mineID, chainID).Scan(&head).Error; err != nil {
		return nil, err
	}
	out := &BlockTotals{
		Metal:      map[string]float64{},
		Categories: map[string]float64{},
		Count:      head.N,
	}
	if head.Tonnage != nil {
		out.Tonnage = *head.Tonnage
	}

	var metals []struct {
		El string  `gorm:"column:el"`
		V  float64 `gorm:"column:v"`
	}
	if err := r.db.WithContext(ctx).Raw(`
		SELECT kv.key AS el, sum(kv.value::numeric)::float8 AS v
		FROM res_block_calc c
		CROSS JOIN LATERAL jsonb_each_text(c.metal_mass) AS kv(key, value)
		WHERE c.mine_id = ? AND c.chain_id = ? AND c.is_valid = true
		GROUP BY kv.key`, mineID, chainID).Scan(&metals).Error; err != nil {
		return nil, err
	}
	for _, m := range metals {
		out.Metal[m.El] = m.V
	}

	var cats []struct {
		Category string  `gorm:"column:category"`
		V        float64 `gorm:"column:v"`
	}
	if err := r.db.WithContext(ctx).Raw(`
		SELECT COALESCE(reserve_category, 'unclassified') AS category,
		       COALESCE(sum(tonnage), 0) AS v
		FROM res_block_calc
		WHERE mine_id = ? AND chain_id = ? AND is_valid = true
		GROUP BY COALESCE(reserve_category, 'unclassified')`, mineID, chainID).Scan(&cats).Error; err != nil {
		return nil, err
	}
	for _, c := range cats {
		out.Categories[c.Category] = c.V
	}
	return out, nil
}

// ===== 跨模块只读：储量成果版本 =====

// ReserveVersionInfo 成果版本的最小信息。
type ReserveVersionInfo struct {
	ID             int64  `gorm:"column:id"`
	Code           string `gorm:"column:code"`
	Name           string `gorm:"column:name"`
	CalcMethod     string `gorm:"column:calc_method"`
	BlockChainID   *int64 `gorm:"column:block_chain_id"`
	SectionChainID *int64 `gorm:"column:section_chain_id"`
	Status         string `gorm:"column:status"`
	IsReadonly     bool   `gorm:"column:is_readonly"`
}

// ReserveVersionGet 取成果版本。
func (r *Repo) ReserveVersionGet(ctx context.Context, mineID, id int64) (*ReserveVersionInfo, error) {
	var out ReserveVersionInfo
	err := r.db.WithContext(ctx).Raw(`
		SELECT id, code, name, calc_method, block_chain_id, section_chain_id, status, is_readonly
		FROM res_reserve_version
		WHERE id = ? AND mine_id = ? AND deleted_at IS NULL`, id, mineID).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	if out.ID == 0 {
		return nil, ErrNotFound
	}
	return &out, nil
}

// ReserveVersionDraft 找同项目的草稿版本；没有就建一个。
//
// API-117 的 reserveVersionId 可选（"缺省先建草稿"）。草稿的编号用
// RV+序号，避免和用户手工建的版本撞 code（uq 是 project_id+code+version_no）。
func (r *Repo) ReserveVersionDraft(ctx context.Context, tx *gorm.DB, mineID, projectID, userID int64) (int64, error) {
	var id int64
	err := r.pick(tx).WithContext(ctx).Raw(`
		SELECT id FROM res_reserve_version
		WHERE mine_id = ? AND project_id = ? AND status = 'draft' AND deleted_at IS NULL
		ORDER BY id DESC LIMIT 1`, mineID, projectID).Scan(&id).Error
	if err != nil {
		return 0, err
	}
	if id > 0 {
		return id, nil
	}

	var seq int64
	if err := r.pick(tx).WithContext(ctx).Raw(`
		SELECT COALESCE(max(NULLIF(regexp_replace(code, '\D', '', 'g'), '')::bigint), 0)
		FROM res_reserve_version
		WHERE mine_id = ? AND project_id = ? AND code ~ '^RV[0-9]+$'`,
		mineID, projectID).Scan(&seq).Error; err != nil {
		return 0, err
	}
	code := fmt.Sprintf("RV%d", seq+1)
	err = r.pick(tx).WithContext(ctx).Raw(`
		INSERT INTO res_reserve_version
		(mine_id, project_id, code, name, version_no, calc_method, status, created_by, updated_by)
		VALUES (?,?,?,?,1,'both','draft',?,?) RETURNING id`,
		mineID, projectID, code, "断面法/块段法对比（自动草稿）", userID, userID).Scan(&id).Error
	return id, err
}

// ===== 小工具 =====

// SettingFloat 读系统参数（数值型）。
//
// 取值优先级：矿山级（mine_id = 本矿）> 全局（mine_id IS NULL）> 默认值。
// 表里 value 是 text/jsonb 不确定，所以用 value::text 再转 numeric——
// 直接 value::numeric 在 jsonb 列上会报 42846（无法把 jsonb 转 numeric）。
func (r *Repo) SettingFloat(ctx context.Context, mineID int64, key string, def float64) float64 {
	var row struct {
		V *float64 `gorm:"column:v"`
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT (value #>> '{}')::numeric::float8 AS v
		FROM sys_setting
		WHERE key = ? AND (mine_id = ? OR mine_id IS NULL)
		ORDER BY mine_id ASC NULLS LAST
		LIMIT 1`, key, mineID).Scan(&row).Error
	if err != nil || row.V == nil || *row.V <= 0 {
		return def
	}
	return *row.V
}

// f64OrNil 指针为 nil 或值无效时写 NULL。
func f64OrNil(p *float64) any {
	if p == nil {
		return nil
	}
	return round6(*p)
}

// nullJSON 空字节切片写 NULL 而不是空串（jsonb 列不接受空串）。
func nullJSON(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return string(b)
}

// jsonOrEmpty 空字节切片写空对象，供 NOT NULL 的 jsonb 列使用。
func jsonOrEmpty(b []byte) any {
	if len(b) == 0 {
		return "{}"
	}
	return string(b)
}
