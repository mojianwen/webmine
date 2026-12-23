// report_fetch.go 报表取数：五个数据源 → 行集合（字段键 → 字符串）。
//
// 三条约定：
//  1. **跨模块只读走原生 SQL，不 import reserve/geo/survey**（架构约束见 internal/arch）。
//     取数只用 SELECT，不碰别的模块的写路径。
//  2. **数值在这里就格式化成定长字符串**。渲染层只管"往哪个格子写什么"，
//     不再关心小数位——否则模板回填与内置版式两套代码各格式一遍，同一张表两个数。
//  3. **非数字原样保留并记问题（80002）**。品位里出现 "<0.05"、"12.3t" 是现场常态，
//     静默当 0 写进表里是最坏的结果：表能打开，数是错的。宁可拦住并指出第几行。
package output

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// FetchQuery 一次取数的条件。
//
// 预览与导出共用同一份：不一致的取数条件会让"预览 41 行、导出 43 行"，
// 而这在客户眼里就是"系统在编数"。
type FetchQuery struct {
	DataSource string
	ProjectID  *int64
	// ReserveVersionID block/section 必填：没有成果版本，"这张表算的是哪一版"无法回答。
	ReserveVersionID *int64
	CalcChainID      *int64
	DatasetID        *int64
	// Element 从 grades/metal_mass 这两个 jsonb 里取哪个元素（多元素矿山必填）。
	Element string
	Filters map[string]any
	MaxRows int
}

// DataRow 一行数据：字段键 → 已格式化的字符串。
//
// 用 map 而不是定长切片：mapping 的列集合随客户表样变化，
// 按字段键取值才不需要"渲染层知道取数层的列顺序"。
type DataRow map[string]string

// CellIssue 一处"数值列被识别为文本"（EX-43 / 80002）。
type CellIssue struct {
	Field string `json:"field"`
	Label string `json:"label"`
	Value string `json:"value"`
	Row   int    `json:"row"`
}

// FetchResult 取数结果。
type FetchResult struct {
	Rows      []DataRow
	Total     int
	Truncated bool
	// Element 实际使用的元素代号（多元素时由服务层填，回填表头用）。
	Element string
	// Issues 非数字值（最多保留 3 条，超出的只计数）。
	Issues    []CellIssue
	IssueMore int
}

// fetchRepo 取数用的只读查询集合。
type fetchRepo struct{ repo *Repo }

// ===== 版本 / 数据源前置解析 =====

// resolveChain 把 reserveVersionId / calcChainId 解析成计算链 id。
//
// 设计 7.3.34：dataSource=block/section 时 reserveVersionId 必填。理由不是"接口洁癖"，
// 而是储量类报表必须绑定一个成果版本，否则同一份表今天出和明天出是不一样的数，
// 而表上写着"2026 年度储量"。
func (r *Repo) resolveChain(ctx context.Context, mineID int64, method string, versionID, chainID *int64) (int64, *int64, error) {
	if chainID != nil && *chainID > 0 {
		var ok int64
		if err := r.db.WithContext(ctx).Raw(
			`SELECT id FROM res_calc_chain WHERE id = ? AND mine_id = ?`, *chainID, mineID).Scan(&ok).Error; err != nil {
			return 0, nil, err
		}
		if ok == 0 {
			return 0, nil, errs.New(errs.CodeBadParam,
				fmt.Sprintf("计算批次 #%d 不存在或不属于该矿山", *chainID))
		}
		return ok, chainID, nil
	}
	if versionID == nil || *versionID <= 0 {
		return 0, nil, errs.New(errs.CodeBadParam,
			"块段法与断面法报表必须指定储量成果版本（reserveVersionId）：报表要回答「这是哪一版的数」")
	}
	var row struct {
		BlockChain   *int64 `gorm:"column:block_chain_id"`
		SectionChain *int64 `gorm:"column:section_chain_id"`
	}
	if err := r.db.WithContext(ctx).Raw(
		`SELECT block_chain_id, section_chain_id FROM res_reserve_version
		 WHERE id = ? AND mine_id = ?`, *versionID, mineID).Scan(&row).Error; err != nil {
		return 0, nil, err
	}
	chain := row.BlockChain
	if method == srcSection {
		chain = row.SectionChain
	}
	if chain == nil || *chain == 0 {
		return 0, nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
			"储量版本 #%d 没有对应的%s计算批次，无法出表（该版本可能只做了另一种方法）",
			*versionID, map[string]string{srcBlock: "块段法", srcSection: "断面法"}[method]))
	}
	return *chain, versionID, nil
}

// ===== 主入口 =====

// Fetch 按数据源取数。
func (r *Repo) Fetch(ctx context.Context, mineID int64, q FetchQuery) (*FetchResult, error) {
	ds := dataSourceByCode(q.DataSource)
	if ds == nil {
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
			"报表数据源「%s」不存在，可选：%s", q.DataSource, strings.Join(dataSourceCodes(), "、")))
	}
	if q.MaxRows <= 0 {
		q.MaxRows = 200
	}
	if q.MaxRows > 2000 {
		q.MaxRows = 2000
	}

	switch q.DataSource {
	case srcBlock:
		return r.fetchBlocks(ctx, mineID, ds, q)
	case srcSection:
		return r.fetchSections(ctx, mineID, ds, q)
	case srcSegment:
		return r.fetchSegments(ctx, mineID, ds, q)
	case srcQuality:
		return r.fetchQuality(ctx, mineID, ds, q)
	case srcQuantity:
		return r.fetchQuantity(ctx, mineID, ds, q)
	}
	return nil, errs.New(errs.CodeBadParam, "不支持的数据源："+q.DataSource)
}

// fetchBlocks 块段法块段表。
//
// grades / metal_mass 是 jsonb（多元素），报表只能显示一个元素：
// 元素代号由 q.Element 指定，缺省取"最先出现的键"（ORDER BY key 保证确定，
// 不取 jsonb 的物理顺序——那是插入顺序，换个库就变）。
func (r *Repo) fetchBlocks(ctx context.Context, mineID int64, ds *dataSourceDef, q FetchQuery) (*FetchResult, error) {
	chainID, _, err := r.resolveChain(ctx, mineID, srcBlock, q.ReserveVersionID, q.CalcChainID)
	if err != nil {
		return nil, err
	}
	levelID := filterInt(q.Filters, "levelId")
	category := filterStr(q.Filters, "reserveCategory")

	sql := `SELECT b.block_no,
	               COALESCE(b.block_name, '')              AS block_name,
	               COALESCE(s.segment_no, '')              AS segment_no,
	               COALESCE(lv.name, '')                   AS level_name,
	               c.reserve_category, c.area_type, c.area_value,
	               c.thickness_source, c.thickness_used,
	               c.volume, c.density, c.tonnage,
	               c.grades::text                          AS grades,
	               c.metal_mass::text                      AS metal_mass,
	               b.hole_count, c.is_extrapolated
	        FROM res_block_calc c
	        JOIN res_block b ON b.id = c.block_id AND b.deleted_at IS NULL
	        LEFT JOIN res_segment s ON s.id = b.segment_id AND s.deleted_at IS NULL
	        LEFT JOIN prj_level lv ON lv.id = b.level_id
	        WHERE c.mine_id = ? AND c.chain_id = ?`
	args := []any{mineID, chainID}
	if levelID != nil {
		sql += ` AND b.level_id = ?`
		args = append(args, *levelID)
	}
	if category != "" {
		sql += ` AND c.reserve_category = ?`
		args = append(args, category)
	}
	sql += ` ORDER BY lv.sort_no NULLS LAST, b.block_no`

	var raw []struct {
		BlockNo        string  `gorm:"column:block_no"`
		BlockName      string  `gorm:"column:block_name"`
		SegmentNo      string  `gorm:"column:segment_no"`
		LevelName      string  `gorm:"column:level_name"`
		Category       string  `gorm:"column:reserve_category"`
		AreaType       string  `gorm:"column:area_type"`
		Area           string  `gorm:"column:area_value"`
		ThicknessSrc   string  `gorm:"column:thickness_source"`
		ThicknessUsed  string  `gorm:"column:thickness_used"`
		Volume         string  `gorm:"column:volume"`
		Density        string  `gorm:"column:density"`
		Tonnage        *string `gorm:"column:tonnage"`
		Grades         string  `gorm:"column:grades"`
		MetalMass      string  `gorm:"column:metal_mass"`
		HoleCount      int     `gorm:"column:hole_count"`
		IsExtrapolated bool    `gorm:"column:is_extrapolated"`
	}
	if err := r.db.WithContext(ctx).Raw(sql, args...).Scan(&raw).Error; err != nil {
		return nil, err
	}

	// 元素从 grades 里认（metal_mass 的键与它同源，但 grades 一定有）。
	elem := pickElement(q.Element, sampleJSON(len(raw), func(i int) string { return raw[i].Grades }))

	out := &FetchResult{Total: len(raw), Element: elem}
	rows := make([]DataRow, 0, len(raw))
	for i := range raw {
		grades := decodeJSONMap(raw[i].Grades)
		metal := decodeJSONMap(raw[i].MetalMass)
		row := DataRow{
			"blockNo":         raw[i].BlockNo,
			"blockName":       raw[i].BlockName,
			"segmentNo":       raw[i].SegmentNo,
			"levelName":       raw[i].LevelName,
			"reserveCategory": textOf(categoryText, raw[i].Category),
			"areaType":        textOf(areaTypeText, raw[i].AreaType),
			"area":            fmtNum(raw[i].Area, 2),
			"thicknessType":   textOf(thicknessSourceText, raw[i].ThicknessSrc),
			"thickness":       fmtNum(raw[i].ThicknessUsed, 3),
			"volume":          fmtNum(raw[i].Volume, 2),
			"density":         fmtNum(raw[i].Density, 4),
			"tonnage":         fmtNum(deref(raw[i].Tonnage), 2),
			"grade":           fmtNum(grades[elem], 2),
			"metal":           fmtNum(metal[elem], 4),
			"holeCount":       strconv.Itoa(raw[i].HoleCount),
			"isExtrapolated":  yesNo(raw[i].IsExtrapolated),
		}
		rows = append(rows, row)
	}
	return clipRows(ds, out, rows, q.MaxRows), nil
}

// fetchSections 断面法逐段计算表。
func (r *Repo) fetchSections(ctx context.Context, mineID int64, ds *dataSourceDef, q FetchQuery) (*FetchResult, error) {
	chainID, _, err := r.resolveChain(ctx, mineID, srcSection, q.ReserveVersionID, q.CalcChainID)
	if err != nil {
		return nil, err
	}
	var raw []struct {
		SeriesName string  `gorm:"column:series_name"`
		Seq        int     `gorm:"column:seq"`
		FromNo     string  `gorm:"column:from_section_no"`
		ToNo       string  `gorm:"column:to_section_no"`
		Area1      string  `gorm:"column:area1"`
		Area2      string  `gorm:"column:area2"`
		AreaRatio  *string `gorm:"column:area_ratio"`
		Distance   string  `gorm:"column:distance"`
		Formula    string  `gorm:"column:formula"`
		Volume     string  `gorm:"column:item_volume"`
		CumVolume  string  `gorm:"column:cum_volume"`
		Category   *string `gorm:"column:reserve_category"`
		Extrap     bool    `gorm:"column:is_extrapolated"`
	}
	err = r.db.WithContext(ctx).Raw(`
		SELECT se.name AS series_name, i.seq, i.from_section_no, i.to_section_no,
		       i.area1, i.area2, i.area_ratio, i.distance, i.formula,
		       i.item_volume, i.cum_volume, i.reserve_category, i.is_extrapolated
		FROM res_section_calc_item i
		JOIN res_section_calc c ON c.id = i.section_calc_id
		JOIN res_section_series se ON se.id = c.series_id AND se.deleted_at IS NULL
		WHERE i.mine_id = ? AND c.chain_id = ?
		ORDER BY se.id, i.seq`, mineID, chainID).Scan(&raw).Error
	if err != nil {
		return nil, err
	}

	out := &FetchResult{Total: len(raw)}
	rows := make([]DataRow, 0, len(raw))
	for i := range raw {
		rows = append(rows, DataRow{
			"seriesName":      raw[i].SeriesName,
			"seq":             strconv.Itoa(raw[i].Seq),
			"fromSection":     raw[i].FromNo,
			"toSection":       raw[i].ToNo,
			"area1":           fmtNum(raw[i].Area1, 2),
			"area2":           fmtNum(raw[i].Area2, 2),
			"areaRatio":       fmtNum(deref(raw[i].AreaRatio), 4),
			"distance":        fmtNum(raw[i].Distance, 3),
			"formula":         textOf(sectionFormulaText, raw[i].Formula),
			"volume":          fmtNum(raw[i].Volume, 2),
			"cumVolume":       fmtNum(raw[i].CumVolume, 2),
			"reserveCategory": textOf(categoryText, deref(raw[i].Category)),
			"isExtrapolated":  yesNo(raw[i].Extrap),
		})
	}
	return clipRows(ds, out, rows, q.MaxRows), nil
}

// fetchSegments 矿段圈定结果表。
func (r *Repo) fetchSegments(ctx context.Context, mineID int64, ds *dataSourceDef, q FetchQuery) (*FetchResult, error) {
	category := filterStr(q.Filters, "reserveCategory")
	datasetID := q.DatasetID

	// 注意：res_segment 没有 level_id 列（中段只在块段上有），所以这里不认 levelId 过滤。
	// 假装支持比不支持更糟——用户选了"500 中段"却拿到全矿矿段，而表头还写着"500 中段"。
	sql := `SELECT h.hole_no, s.segment_no, s.depth_from, s.depth_to, s.seg_length,
	               s.grades::text AS grades, s.waste_length,
	               COALESCE(s.lith_code, '') AS lith_code,
	               s.reserve_category, s.delineate_mode, s.is_below_cutoff
	        FROM res_segment s
	        JOIN geo_hole h ON h.id = s.hole_id AND h.deleted_at IS NULL
	        WHERE s.mine_id = ? AND s.deleted_at IS NULL AND s.status = 'valid'`
	args := []any{mineID}
	if q.ProjectID != nil {
		sql += ` AND s.project_id = ?`
		args = append(args, *q.ProjectID)
	}
	if datasetID != nil {
		sql += ` AND s.dataset_version_id IN (SELECT id FROM geo_dataset_version WHERE dataset_id = ?)`
		args = append(args, *datasetID)
	}
	if category != "" {
		sql += ` AND s.reserve_category = ?`
		args = append(args, category)
	}
	sql += ` ORDER BY h.hole_no, s.depth_from`

	var raw []struct {
		HoleNo     string `gorm:"column:hole_no"`
		SegmentNo  string `gorm:"column:segment_no"`
		DepthFrom  string `gorm:"column:depth_from"`
		DepthTo    string `gorm:"column:depth_to"`
		SegLength  string `gorm:"column:seg_length"`
		Grades     string `gorm:"column:grades"`
		WasteLen   string `gorm:"column:waste_length"`
		LithCode   string `gorm:"column:lith_code"`
		Category   string `gorm:"column:reserve_category"`
		Mode       string `gorm:"column:delineate_mode"`
		BelowCutof bool   `gorm:"column:is_below_cutoff"`
	}
	if err := r.db.WithContext(ctx).Raw(sql, args...).Scan(&raw).Error; err != nil {
		return nil, err
	}

	elem := pickElement(q.Element, sampleJSON(len(raw), func(i int) string { return raw[i].Grades }))
	out := &FetchResult{Total: len(raw), Element: elem}
	rows := make([]DataRow, 0, len(raw))
	for i := range raw {
		grades := decodeJSONMap(raw[i].Grades)
		rows = append(rows, DataRow{
			"holeNo":          raw[i].HoleNo,
			"segmentNo":       raw[i].SegmentNo,
			"depthFrom":       fmtNum(raw[i].DepthFrom, 3),
			"depthTo":         fmtNum(raw[i].DepthTo, 3),
			"length":          fmtNum(raw[i].SegLength, 3),
			"grade":           fmtNum(grades[elem], 3),
			"wasteLength":     fmtNum(raw[i].WasteLen, 3),
			"lithCode":        raw[i].LithCode,
			"reserveCategory": textOf(categoryText, raw[i].Category),
			"delineateMode":   textOf(delineateModeText, raw[i].Mode),
			"isBelowCutoff":   yesNo(raw[i].BelowCutof),
		})
	}
	return clipRows(ds, out, rows, q.MaxRows), nil
}

// fetchQuality 内外检质量统计。
//
// 统计口径：按 (检查类型, 元素) 分组。内外检**分别统计不合并**（geo_sample_check
// 表注释的硬要求）——合并会把外检的低合格率藏进内检的高合格率里。
func (r *Repo) fetchQuality(ctx context.Context, mineID int64, ds *dataSourceDef, q FetchQuery) (*FetchResult, error) {
	datasetID := q.DatasetID
	if datasetID == nil {
		var id int64
		if err := r.db.WithContext(ctx).Raw(
			`SELECT id FROM geo_dataset WHERE mine_id = ? AND deleted_at IS NULL
			 ORDER BY id DESC LIMIT 1`, mineID).Scan(&id).Error; err != nil {
			return nil, err
		}
		if id == 0 {
			return nil, errs.New(errs.CodeBadParam, "该矿山还没有数据集，无法出质量报表")
		}
		datasetID = &id
	}

	var raw []struct {
		CheckType   string  `gorm:"column:check_type"`
		Element     string  `gorm:"column:element_code"`
		SampleCount int     `gorm:"column:sample_count"`
		PassCount   int     `gorm:"column:pass_count"`
		PassRate    float64 `gorm:"column:pass_rate"`
		AvgErr      float64 `gorm:"column:avg_err"`
		MaxErr      float64 `gorm:"column:max_err"`
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT chk.check_type, g.element_code,
		       count(*)::int                                        AS sample_count,
		       count(*) FILTER (WHERE chk.is_qualified)::int         AS pass_count,
		       COALESCE(round(100.0 * count(*) FILTER (WHERE chk.is_qualified)
		                      / NULLIF(count(*), 0), 2), 0)          AS pass_rate,
		       COALESCE(round(avg(abs(chk.rel_error)) * 100, 2), 0)  AS avg_err,
		       COALESCE(round(max(abs(chk.rel_error)) * 100, 2), 0)  AS max_err
		FROM geo_sample_check chk
		JOIN geo_sample s ON s.id = chk.sample_id AND s.deleted_at IS NULL
		JOIN geo_sample_grade g ON g.sample_id = s.id AND g.dataset_id = chk.dataset_id
		WHERE chk.mine_id = ? AND chk.dataset_id = ?
		GROUP BY chk.check_type, g.element_code
		ORDER BY chk.check_type, g.element_code`, mineID, *datasetID).Scan(&raw).Error
	if err != nil {
		return nil, err
	}

	out := &FetchResult{Total: len(raw)}
	rows := make([]DataRow, 0, len(raw))
	for i := range raw {
		rows = append(rows, DataRow{
			"checkType":   textOf(checkTypeText, raw[i].CheckType),
			"element":     raw[i].Element,
			"sampleCount": strconv.Itoa(raw[i].SampleCount),
			"passCount":   strconv.Itoa(raw[i].PassCount),
			"passRate":    strconv.FormatFloat(raw[i].PassRate, 'f', 2, 64),
			"avgRelError": strconv.FormatFloat(raw[i].AvgErr, 'f', 2, 64),
			"maxRelError": strconv.FormatFloat(raw[i].MaxErr, 'f', 2, 64),
		})
	}
	return clipRows(ds, out, rows, q.MaxRows), nil
}

// fetchQuantity 验收工程量表。
func (r *Repo) fetchQuantity(ctx context.Context, mineID int64, ds *dataSourceDef, q FetchQuery) (*FetchResult, error) {
	levelID := filterInt(q.Filters, "levelId")
	from := filterStr(q.Filters, "periodFrom")
	to := filterStr(q.Filters, "periodTo")

	sql := `SELECT q.period, COALESCE(lv.name, '') AS level_name,
	               COALESCE(t.tunnel_no, tr.code, '') AS tunnel_no, COALESCE(t.name, tr.tunnel_name, '') AS tunnel_name,
	               q.id::text AS quantity_id, COALESCE(s.code, '') AS solid_code, COALESCE(s.id::text, '') AS solid_id,
	               q.section_area, q.length, q.volume, COALESCE(q.support_type, '') AS support_type,
	               q.is_clipped
	        FROM sur_quantity q
	        LEFT JOIN sur_solid s ON s.id = q.solid_id AND s.mine_id = q.mine_id AND s.deleted_at IS NULL
	        LEFT JOIN sur_tunnel t ON t.id = COALESCE(q.tunnel_id, s.tunnel_id) AND t.mine_id = q.mine_id AND t.deleted_at IS NULL
	            AND (q.project_id IS NULL OR t.project_id IS NULL OR t.project_id = q.project_id)
	        LEFT JOIN sur_traverse tr ON tr.mine_id = q.mine_id AND tr.deleted_at IS NULL
	            AND tr.id = COALESCE(t.source_traverse_id, CASE WHEN cardinality(s.merged_tunnel_ids) = 1 THEN s.merged_tunnel_ids[1] END)
	            AND (q.project_id IS NULL OR tr.project_id IS NULL OR tr.project_id = q.project_id)
	        LEFT JOIN prj_level lv ON lv.id = COALESCE(q.level_id, t.level_id, tr.level_id) AND lv.mine_id = q.mine_id AND lv.deleted_at IS NULL
	        WHERE q.mine_id = ? AND (q.solid_id IS NULL OR s.id IS NOT NULL)`
	args := []any{mineID}
	if q.ProjectID != nil {
		sql += ` AND q.project_id = ?`
		args = append(args, *q.ProjectID)
	}
	if levelID != nil {
		sql += ` AND lv.id = ?`
		args = append(args, *levelID)
	}
	if from != "" {
		sql += ` AND q.period >= ?`
		args = append(args, from)
	}
	if to != "" {
		sql += ` AND q.period <= ?`
		args = append(args, to)
	}
	sql += ` ORDER BY q.period DESC, tunnel_no, q.support_type, q.id`

	var raw []struct {
		Period      string  `gorm:"column:period"`
		LevelName   string  `gorm:"column:level_name"`
		TunnelNo    string  `gorm:"column:tunnel_no"`
		TunnelName  string  `gorm:"column:tunnel_name"`
		SolidCode   string  `gorm:"column:solid_code"`
		SolidID     string  `gorm:"column:solid_id"`
		QuantityID  string  `gorm:"column:quantity_id"`
		SectionArea *string `gorm:"column:section_area"`
		Length      *string `gorm:"column:length"`
		Volume      *string `gorm:"column:volume"`
		SupportType string  `gorm:"column:support_type"`
		IsClipped   bool    `gorm:"column:is_clipped"`
	}
	if err := r.db.WithContext(ctx).Raw(sql, args...).Scan(&raw).Error; err != nil {
		return nil, err
	}

	out := &FetchResult{Total: len(raw)}
	rows := make([]DataRow, 0, len(raw))
	for i := range raw {
		rows = append(rows, DataRow{
			"period":      raw[i].Period,
			"levelName":   raw[i].LevelName,
			"tunnelNo":    raw[i].TunnelNo,
			"tunnelName":  raw[i].TunnelName,
			"solidCode":   raw[i].SolidCode,
			"solidId":     raw[i].SolidID,
			"quantityId":  raw[i].QuantityID,
			"sectionArea": fmtNum(deref(raw[i].SectionArea), 2),
			"length":      fmtNum(deref(raw[i].Length), 3),
			"volume":      fmtNum(deref(raw[i].Volume), 2),
			"supportType": raw[i].SupportType,
			"isClipped":   yesNo(raw[i].IsClipped),
		})
	}
	return clipRows(ds, out, rows, q.MaxRows), nil
}

// ===== 工具 =====

// clipRows 截断并把"数值列含非数字"的问题收集出来（EX-43 / 80002）。
//
// 为什么在截断之后才检查：用户看到的 200 行里如果第 3 行就有问题，报第 3 行；
// 没显示的行报了也只是噪音，反而让人以为哪里都要改。
func clipRows(ds *dataSourceDef, out *FetchResult, rows []DataRow, maxRows int) *FetchResult {
	if len(rows) > maxRows {
		rows = rows[:maxRows]
		out.Truncated = true
	}
	out.Rows = rows
	// 数值列原值里带非数字字符的行（fmtNum 会原样返回）逐行找一遍。
	for i, row := range rows {
		for _, f := range ds.Fields {
			if f.Kind == kindText || f.Kind == kindInt {
				continue
			}
			v := row[f.Key]
			if v == "" {
				continue
			}
			if _, err := strconv.ParseFloat(v, 64); err != nil {
				if len(out.Issues) < 3 {
					out.Issues = append(out.Issues, CellIssue{
						Field: f.Key, Label: f.Label, Value: v, Row: i + 1,
					})
				} else {
					out.IssueMore++
				}
			}
		}
	}
	return out
}

// fmtNum 把数据库里的 numeric 字符串格式化成 dec 位小数。
//
// 解析失败时**原值返回**（不是返回 "0"）：值会进 80002 的报错文案，
// 用户要看到 "12.3t" 才知道该去清哪一格。静默写 0 是最坏的结果。
func fmtNum(s string, dec int) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return s
	}
	return strconv.FormatFloat(v, 'f', dec, 64)
}

// decodeJSONMap 解析 jsonb 数值对象。值可能是数字或字符串（"<0.05"），统一转字符串。
func decodeJSONMap(raw string) map[string]string {
	out := map[string]string{}
	if raw == "" {
		return out
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return out
	}
	for k, v := range m {
		switch t := v.(type) {
		case nil:
			out[k] = ""
		case float64:
			out[k] = strconv.FormatFloat(t, 'f', -1, 64)
		case string:
			out[k] = t
		default:
			out[k] = fmt.Sprint(t)
		}
	}
	return out
}

// pickElement 决定用哪个元素。
//
// 顺序：显式指定 → 样本行里字典序最小的键 → 空。
// 不取 jsonb 物理顺序：那是插入顺序，同一份数据换个库导出就换元素名，
// 报表上"品位"那一列的含意会无声地变。
func pickElement(want string, samples []string) string {
	if want != "" {
		return want
	}
	best := ""
	for _, s := range samples {
		if s == "" {
			continue
		}
		m := decodeJSONMap(s)
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		if len(keys) == 0 {
			continue
		}
		sort.Strings(keys)
		if best == "" || keys[0] < best {
			best = keys[0]
		}
	}
	return best
}

// sampleJSON 取前几行的 jsonb 文本，用于推断元素代号。
//
// 只看 5 行：多元素矿山每行都一样，看全部是把几百次 JSON 解析白花在推断上。
func sampleJSON(n int, get func(int) string) []string {
	const limit = 5
	out := make([]string, 0, limit)
	for i := 0; i < n && i < limit; i++ {
		if s := get(i); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// filterInt 从 filters 里取整数（JSON 解出来的数字是 float64）。
func filterInt(f map[string]any, key string) *int64 {
	if f == nil {
		return nil
	}
	switch v := f[key].(type) {
	case float64:
		if v > 0 {
			n := int64(v)
			return &n
		}
	case int64:
		if v > 0 {
			return &v
		}
	case int:
		if v > 0 {
			n := int64(v)
			return &n
		}
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && n > 0 {
			return &n
		}
	}
	return nil
}

// filterStr 从 filters 里取字符串。
func filterStr(f map[string]any, key string) string {
	if f == nil {
		return ""
	}
	if s, ok := f[key].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

// deref 解 *string。
func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
