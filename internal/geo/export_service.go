// export_service.go 数据导出与反向导出（F-B18 / API-096）。
//
// 一期形态：**同步生成 xlsx 直接回传**（不落 sys_file、不进异步任务）。
// 理由：M2 里单数据集导出规模在万行级，同步 1~3 秒完；真正需要异步的是 M3 的储量报表
// 与 M6 的大批量出图，那时再统一接入任务框架（geo.export 的 202 契约已经在设计里预留）。
//
// 反向导出（reverseExport）：表头不是标准字段名，而是**数据集字段映射里的源列名**，
// 让导出的文件能原样再导回本系统或对方系统——这是"反向"的全部含义，不是另存一份。
package geo

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/xuri/excelize/v2"
)

// 导出表标识（与前端下拉一致）。
const (
	ExportTableCollar  = "collar"
	ExportTableSurvey  = "survey"
	ExportTableSample  = "sample"
	ExportTableGrade   = "grade"
	ExportTableDensity = "density"
)

// exportCol 一列：标准字段名 + 中文标题 + SQL 取值表达式。
type exportCol struct {
	Field string // 标准字段名（反向导出时用来查源列名）
	Title string // 默认中文标题
	Expr  string // SELECT 里的表达式
}

// exportTable 一张表的导出定义。
type exportTable struct {
	Key    string
	Title  string
	From   string // FROM ... JOIN ...（不含 WHERE）
	Where  string // 追加条件（版本过滤等）
	Cols   []exportCol
	OrderB string
}

// exportTables 导出白名单。表名/列名全是代码内常量，无用户输入拼接面。
var exportTables = map[string]exportTable{
	ExportTableCollar: {
		Key: ExportTableCollar, Title: "孔口",
		From: `geo_hole h`,
		Cols: []exportCol{
			{"hole_no", "钻孔号", "h.hole_no"},
			{"hole_type", "孔别", "h.hole_type"},
			{"collar_e", "东坐标", "ST_X(h.collar::geometry)"},
			{"collar_n", "北坐标", "ST_Y(h.collar::geometry)"},
			{"collar_z", "高程", "ST_Z(h.collar::geometry)"},
			{"depth_max", "孔深", "h.depth_max"},
			{"azimuth", "方位角", "h.azimuth"},
			{"dip", "倾角", "h.dip"},
			{"trajectory_method", "轨迹算法", "h.trajectory_method"},
			{"drilled_at", "施工日期", "h.drilled_at"},
			{"final_lith_code", "终孔岩性", "h.final_lith_code"},
			{"level_id", "中段", "h.level_id"},
		},
		OrderB: "h.hole_no",
	},
	ExportTableSurvey: {
		Key: ExportTableSurvey, Title: "测斜",
		From: `geo_hole_survey sv JOIN geo_hole h ON h.id = sv.hole_id`,
		Cols: []exportCol{
			{"hole_no", "钻孔号", "h.hole_no"},
			{"depth", "测点深度", "sv.depth"},
			{"azimuth", "方位角", "sv.azimuth"},
			{"dip", "倾角", "sv.dip"},
		},
		OrderB: "h.hole_no, sv.depth",
	},
	ExportTableSample: {
		Key: ExportTableSample, Title: "样品",
		From: `geo_sample s JOIN geo_hole h ON h.id = s.hole_id`,
		Cols: []exportCol{
			{"hole_no", "钻孔号", "h.hole_no"},
			{"sample_no", "样品号", "s.sample_no"},
			{"depth_from", "自深", "s.depth_from"},
			{"depth_to", "至深", "s.depth_to"},
			{"lith_code", "岩性", "s.lith_code"},
			{"assay_no", "化验编号", "s.assay_no"},
			{"sample_method", "采样方式", "s.sample_method"},
		},
		OrderB: "h.hole_no, s.depth_from",
	},
	ExportTableGrade: {
		Key: ExportTableGrade, Title: "品位",
		From: `geo_sample_grade g JOIN geo_sample s ON s.id = g.sample_id JOIN geo_hole h ON h.id = s.hole_id`,
		Cols: []exportCol{
			{"hole_no", "钻孔号", "h.hole_no"},
			{"sample_no", "样品号", "s.sample_no"},
			{"element_code", "元素", "g.element_code"},
			{"grade_raw", "原品位", "g.grade_raw"},
			{"grade_value", "生效品位", "g.grade_value"},
			{"grade_unit", "单位", "g.grade_unit"},
			{"topgrade_mode", "特高处理", "g.topgrade_mode"},
		},
		OrderB: "h.hole_no, s.depth_from, g.element_code",
	},
	ExportTableDensity: {
		Key: ExportTableDensity, Title: "体重",
		From: `geo_sample_density d
		       LEFT JOIN geo_sample s ON s.id = d.sample_id
		       LEFT JOIN geo_hole h ON h.id = COALESCE(d.hole_id, s.hole_id)`,
		Cols: []exportCol{
			{"hole_no", "钻孔号", "h.hole_no"},
			{"sample_no", "样品号", "s.sample_no"},
			{"lith_code", "岩性", "d.lith_code"},
			{"density_value", "体重", "d.density_value"},
			{"moisture", "湿度", "d.moisture"},
			{"value_mode", "取值方式", "d.value_mode"},
		},
		OrderB: "h.hole_no, s.depth_from",
	},
}

// exportTableOrder 稳定输出顺序（也是文档里推荐的导出顺序）。
var exportTableOrder = []string{
	ExportTableCollar, ExportTableSurvey, ExportTableSample,
	ExportTableGrade, ExportTableDensity,
}

// ExportRequest 导出入参（字段名对齐设计 API-096）。
type ExportRequest struct {
	DatasetID     int64    `json:"datasetId"`
	VersionID     *int64   `json:"datasetVersionId"`
	TemplateID    *int64   `json:"templateId"` // 一期保留字段，未使用
	Tables        []string `json:"tables"`
	ReverseExport bool     `json:"reverseExport"`
}

// ExportResult 导出结果（同步返回文件内容）。
type ExportResult struct {
	FileName string
	Content  []byte
	Rows     map[string]int
	Tables   []string
}

// ExportDataset 生成导出文件。
//
// 版本语义：数据集是"当前态"表结构，没有逐版本快照表，所以一期导出的是**当前数据**，
func (s *Service) ExportDataset(ctx context.Context, mineID, userID int64, in ExportRequest) (*ExportResult, error) {
	ds, err := s.repo.DatasetGet(ctx, mineID, in.DatasetID)
	if err != nil {
		return nil, err
	}

	tables := in.Tables
	if len(tables) == 0 {
		tables = exportTableOrder
	}
	for _, t := range tables {
		if _, ok := exportTables[t]; !ok {
			return nil, errs.New(errs.CodeBadParam,
				fmt.Sprintf("不支持的导出表 %q（可选：%s）", t, strings.Join(exportTableOrder, "/")))
		}
	}

	// 反向导出：把字段映射反解成「标准字段 → 源列名」
	reverse := map[string]map[string]string{}
	if in.ReverseExport {
		m, err := s.reverseColumnNames(ctx, mineID, in.DatasetID)
		if err != nil {
			return nil, err
		}
		reverse = m
	}

	f := excelize.NewFile()
	defer f.Close()
	f.SetSheetName("Sheet1", "导出说明")

	rows := map[string]int{}
	versionLabel := "未提交"
	if in.VersionID != nil && *in.VersionID > 0 && (ds.CurrentVersionID == nil || *in.VersionID != *ds.CurrentVersionID) {
		return nil, errs.New(errs.CodeStateConflict, "当前导出仅支持当前版本，请刷新版本列表后重试")
	}
	if ds.CurrentVersionID != nil && *ds.CurrentVersionID > 0 {
		version, err := s.versionOfDataset(ctx, mineID, in.DatasetID, *ds.CurrentVersionID)
		if err != nil {
			return nil, err
		}
		versionLabel = fmt.Sprintf("v%d", version.VersionNo)
	}

	// 导出说明页：任何一份导出的文件都要能自证来源（否则拿到文件的人无从判断新旧）
	notes := [][]any{
		{"数据集", ds.Name},
		{"数据集编码", ds.Code},
		{"矿山", mineID},
		{"对应版本", versionLabel},
		{"导出人", userID},
		{"导出时间", time.Now().Format("2006-01-02 15:04:05")},
		{"反向导出", boolYesNo(in.ReverseExport)},
		{"表清单", strings.Join(tables, ", ")},
	}
	for i, row := range notes {
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		if err := f.SetSheetRow("导出说明", cell, &row); err != nil {
			return nil, err
		}
	}

	for _, t := range tables {
		def := exportTables[t]
		header := make([]any, 0, len(def.Cols))
		for _, c := range def.Cols {
			name := c.Title
			if src, ok := reverse[t][c.Field]; ok && src != "" {
				name = src // 反向导出用源列名做表头
			}
			header = append(header, name)
		}

		vals, err := s.queryExportRows(ctx, mineID, in.DatasetID, def)
		if err != nil {
			return nil, err
		}
		rows[t] = len(vals)

		sheet := def.Title
		if _, err := f.NewSheet(sheet); err != nil {
			return nil, err
		}
		if err := writeSheet(f, sheet, header, vals); err != nil {
			return nil, err
		}
	}

	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, err
	}
	name := fmt.Sprintf("%s_数据导出_%s_%s.xlsx", ds.Code, versionLabel, time.Now().Format("20060102"))
	return &ExportResult{FileName: name, Content: buf.Bytes(), Rows: rows, Tables: tables}, nil
}

// queryExportRows 取一张表的全部行（值转成 Excel 可写的标量）。
func (s *Service) queryExportRows(ctx context.Context, mineID, datasetID int64, def exportTable) ([][]any, error) {
	exprs := make([]string, 0, len(def.Cols))
	for _, c := range def.Cols {
		exprs = append(exprs, c.Expr)
	}
	// dataset_id 条件对不同表的别名不一致（体重表用 d），按表分别拼条件，
	// 避免"某张表没有 h 别名"时 SQL 直接报错。
	sql := fmt.Sprintf(`SELECT %s FROM %s WHERE %s ORDER BY %s`,
		strings.Join(exprs, ", "), def.From, exportWhere(def.Key), def.OrderB)

	rows, err := s.repo.DB().WithContext(ctx).Raw(sql, mineID, datasetID).Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([][]any, 0, 256)
	for rows.Next() {
		cells := make([]any, len(def.Cols))
		ptrs := make([]any, len(def.Cols))
		for i := range cells {
			ptrs[i] = &cells[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		out = append(out, normalizeCells(cells))
	}
	return out, rows.Err()
}

// exportWhere 每张表的 mine/dataset 过滤条件（别名各不相同）。
func exportWhere(key string) string {
	switch key {
	case ExportTableDensity:
		return `d.mine_id = ? AND d.dataset_id = ?`
	default:
		return `h.mine_id = ? AND h.dataset_id = ?`
	}
}

// normalizeCells 把 []byte / time.Time / nil 转成单元格可写值。
func normalizeCells(cells []any) []any {
	out := make([]any, len(cells))
	for i, v := range cells {
		switch x := v.(type) {
		case []byte:
			out[i] = string(x)
		case time.Time:
			out[i] = x.Format("2006-01-02")
		default:
			out[i] = v
		}
	}
	return out
}

// writeSheet 写表头 + 数据行（表头加粗冻结，长表可读性靠这个）。
func writeSheet(f *excelize.File, sheet string, header []any, rows [][]any) error {
	cell, _ := excelize.CoordinatesToCellName(1, 1)
	if err := f.SetSheetRow(sheet, cell, &header); err != nil {
		return err
	}
	style, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
	if err == nil {
		if last, e := excelize.CoordinatesToCellName(len(header), 1); e == nil {
			_ = f.SetCellStyle(sheet, "A1", last, style)
		}
	}
	for i, row := range rows {
		c, _ := excelize.CoordinatesToCellName(1, i+2)
		r := row
		if err := f.SetSheetRow(sheet, c, &r); err != nil {
			return err
		}
	}
	if err := f.SetPanes(sheet, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}); err != nil {
		return err
	}
	return nil
}

// reverseColumnNames 反解字段映射：表 → 标准字段 → 源列名。
//
// geo_field_mapping.mapping 的形态是 {源列名: 标准字段}（与 PG-21 映射页一致），
// 反向导出要的是它的逆映射；同一标准字段被多列映射时取第一个（先出现的视为准）。
func (s *Service) reverseColumnNames(ctx context.Context, mineID, datasetID int64) (map[string]map[string]string, error) {
	list, err := s.repo.MappingList(ctx, mineID)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]string{}
	for _, m := range list {
		if m.DatasetID != nil && *m.DatasetID != datasetID {
			continue
		}
		if len(m.Mapping) == 0 {
			continue
		}
		var src2std map[string]string
		if err := json.Unmarshal(m.Mapping, &src2std); err != nil {
			continue
		}
		table := mappingTableOf(m.TableType)
		if table == "" {
			continue
		}
		if out[table] == nil {
			out[table] = map[string]string{}
		}
		for src, std := range src2std {
			if _, exists := out[table][std]; !exists {
				out[table][std] = src
			}
		}
	}
	return out, nil
}

// mappingTableOf 映射表类型 → 导出表标识。
func mappingTableOf(tableType string) string {
	switch tableType {
	case "collar", "hole":
		return ExportTableCollar
	case "survey":
		return ExportTableSurvey
	case "sample":
		return ExportTableSample
	case "grade":
		return ExportTableGrade
	case "density":
		return ExportTableDensity
	}
	return ""
}

func boolYesNo(b bool) string {
	if b {
		return "是"
	}
	return "否"
}
