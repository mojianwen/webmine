// import_service.go 主线2（导入）的业务编排层。
//
// 覆盖 F-B07（Excel 导入四步向导）、F-B15（CAD 导入）、F-B16（CASS 点位导入）。
//
// 分层：解析/转换/校验是纯函数（import_excel.go / import_value.go / validate.go），
// 本文件只负责「文件 → 映射 → 逐行转换 → 事务内落库 → 写批次」的顺序与事务边界。
//
// 关键设计（都是踩过或预测过的坑）：
//   - 错误必须带 Excel 行号与字段名：用户对着表格数行，不数「第几个数据行」；
//   - 测斜/岩性按孔聚合后一次写入：逐行写会让同一孔只剩最后一行（旧实现的真实缺陷）；
//   - 格式错误在开事务前就拦下：脏数据不该占用数据库事务；
//   - 逐行型（孔口/样品/体重/内外检）遇到区间重叠靠数据库排他约束兜底，
//     分组型（测斜/岩性）先做内存校验，把错误定位到具体行；
//   - 组合样（composite）明确拒绝导入，因为它是组合计算的产物（表 35 DDL 注释）。
package geo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/geom"
)

// ===== 导入请求 / 响应 DTO =====

// ImportSource 导入来源类型。
type ImportSource string

const (
	SourceExcel ImportSource = "excel" // F-B07
	SourceCad   ImportSource = "cad"   // F-B15
	SourceCass  ImportSource = "cass"  // F-B16
)

// ImportRequest 统一导入请求（三步后的提交）。
type ImportRequest struct {
	DatasetID int64        `json:"datasetId"`
	MappingID *int64       `json:"mappingId"`
	TableType string       `json:"tableType"` // collar/survey/sample/lithology/density/check
	Source    ImportSource `json:"source"`    // excel/cad/cass
	AllowSkip bool         `json:"allowSkip"` // 允许跳过错误行（false 则整批回滚）
	// SheetName 多页签时指定要导的页签；空表示第一个。
	SheetName string `json:"sheetName"`
	// Excel：原始 xlsx 字节；CAD/CASS：文本字节。
	FileName    string `json:"fileName"`
	Content     []byte `json:"-"`
	ContentText string `json:"contentText"`
	// Mapping 源列名 -> 标准字段名（Excel 用；空则由内置模板自动匹配）。
	Mapping map[string]string `json:"mapping"`
}

// ImportResult 导入结果（成功/部分成功后返回批次统计）。
type ImportResult struct {
	BatchID              int64             `json:"batchId"`
	Status               string            `json:"status"`
	SheetName            string            `json:"sheetName,omitempty"`
	TotalRows            int               `json:"totalRows"`
	OkRows               int               `json:"okRows"`
	FailRows             int               `json:"failRows"`
	SkipRows             int               `json:"skipRows"`
	RowErrors            []ImportRowError  `json:"rowErrors"`
	NeedConfirmTransform bool              `json:"needConfirmTransform"`
	TransformSamples     []TransformSample `json:"transformSamples,omitempty"`
	// UsedMapping 实际生效的映射（表头 -> 标准字段），前端据此提示「哪些列没被用上」。
	UsedMapping map[string]string `json:"usedMapping,omitempty"`
}

// ImportRowError 逐行错误（行号 + 字段 + 原因）。
type ImportRowError struct {
	RowNo  int    `json:"rowNo"`
	Field  string `json:"field,omitempty"`
	Reason string `json:"reason"`
}

// TransformSample 坐标转换抽样（BR-06：≥5 点前后坐标，供用户确认）。
type TransformSample struct {
	HoleNo string  `json:"holeNo"`
	E      float64 `json:"e"`
	N      float64 `json:"n"`
	Z      float64 `json:"z"`
}

// ===== 中间表示 =====

// preparedGrade 一行里的一个品位值（对应 geo_sample_grade 的一行）。
type preparedGrade struct {
	Element string
	Unit    string
	Value   float64
}

// preparedRow 一行解析后的强类型数据。
//
// 用一个结构体承载所有表的字段（而不是 map）：字段多，但每个字段的类型、默认值、
// 校验时机都在编译期确定，落库时不会出现「取错类型静默为 0」。
type preparedRow struct {
	No int // Excel 原始行号

	HoleNo string

	// collar
	E, N, Z    float64
	DepthMax   float64
	Azimuth    float64
	Dip        float64
	TrajMethod string
	DrilledAt  *time.Time

	// survey
	Depth float64

	// sample / lithology
	DepthFrom float64
	DepthTo   float64
	SampleNo  string
	LithCode  string
	AssayNo   string
	LithDesc  string

	// density
	DensityValue float64
	Moisture     *float64
	ValueMode    string
	Method       string

	// check
	CheckType  string
	OrigGrade  float64
	CheckGrade float64
	AbsError   *float64
	RelError   *float64
	CheckLab   string
	CheckedAt  *time.Time

	// sample 的品位列（多元素 → 多行 geo_sample_grade）
	Grades []preparedGrade
}

// importPlan 一次导入的执行计划：待写入行 + 转换阶段就失败的行。
type importPlan struct {
	TableType   string
	SheetName   string
	Total       int
	Rows        []*preparedRow
	Errors      []ImportRowError
	UsedMapping map[string]string
}

// ===== 导入入口（单表）=====

// Import 执行一次单表导入（Excel/CAD/CASS 统一入口）。
func (s *Service) Import(ctx context.Context, mineID, userID int64, in ImportRequest) (*ImportResult, error) {
	// 0. 数据集与目标表校验
	if _, err := s.repo.DatasetGet(ctx, mineID, in.DatasetID); err != nil {
		return nil, err
	}
	if !mappingTableTypes[in.TableType] {
		return nil, errBadParam("导入目标表类型必须是 collar/survey/sample/density/check/composite/lithology 之一")
	}
	if in.TableType == "composite" {
		return nil, errBadParam("组合样表由组合计算生成（F-B13），不支持直接导入；请先导入样品，再到组合方案里运行组合")
	}

	// 1. 非 Excel 来源：解析成标准字段行，走同一套落库逻辑
	//
	// 这类来源的列含义由文件格式本身决定（DXF 点号/编码/CASS 行序），
	// 不经过字段映射，所以批次上的 mapping_id 记 nil——记了就是假证据。
	if in.Source != SourceExcel {
		rows, err := s.parseTextRows(in)
		if err != nil {
			return nil, errs.New(errs.CodeImportUnsup, err.Error())
		}
		return s.runPlan(ctx, mineID, userID, in.DatasetID, buildTextPlan(in.TableType, rows), in.AllowSkip, nil)
	}

	// 2. Excel：解析全部页签，按名字取（空则第一页）
	parsed, err := ParseExcel(in.Content)
	if err != nil {
		return nil, errs.New(errs.CodeImportUnsup, err.Error())
	}
	sheet, err := SheetByName(parsed, in.SheetName)
	if err != nil {
		return nil, errs.New(errs.CodeImportUnsup, err.Error())
	}

	// 3. 映射：显式映射 > 映射方案 > 内置模板。
	//
	// 中间这一档是补的窟窿：旧实现把 mappingId 原样写进批次就完事，导入时
	// 从不读方案内容——前端「套用」按钮实际是本地把 JSON 回填进表单，
	// 于是 API 直调、脚本化导入只要传 mappingId 就会静默退化成内置模板，
	// 批次上的 mapping_id 还照样记着，审计记录与真实映射对不上。
	mapping := in.Mapping
	// schemeID 只在「确实用了方案内容」时才落批次：显式映射已经把方案覆盖掉了，
	// 这时候还记着 mapping_id，审计就会把一次手改说成一次套用。
	var schemeID *int64
	if len(mapping) == 0 && in.MappingID != nil {
		var merr error
		mapping, merr = s.resolveSchemeMapping(ctx, mineID, *in.MappingID, in.TableType)
		if merr != nil {
			return nil, merr
		}
		schemeID = in.MappingID
	}
	if len(mapping) == 0 {
		mapping = AutoMapping(in.TableType, sheet.Headers)
	}

	plan, err := s.buildExcelPlan(ctx, mineID, in.DatasetID, in.TableType, sheet, mapping)
	if err != nil {
		return nil, errs.New(errs.CodeMapNoCol, err.Error())
	}
	return s.runPlan(ctx, mineID, userID, in.DatasetID, plan, in.AllowSkip, schemeID)
}

// tableTypeLabels 目标表类型的中文名（错误提示里要说人话）。
var tableTypeLabels = map[string]string{
	"collar":    "孔口表",
	"survey":    "测斜表",
	"sample":    "样品表",
	"lithology": "岩性表",
	"density":   "体重表",
	"check":     "内外检表",
	"composite": "组合样表",
}

// tableTypeLabel 取目标表中文名，未知类型原样返回。
func tableTypeLabel(t string) string {
	if l, ok := tableTypeLabels[t]; ok {
		return l
	}
	return t
}

// resolveSchemeMapping 按方案 ID 取出「源列名 -> 标准字段」映射。
//
// 三类失败都翻译成 40007（映射问题），并给可照做的提示：
// 方案不存在、方案与目标表不匹配、方案内容为空/非法 JSON。
// 尤其第二类：拿孔口表方案导样品表，映射一个字段都对不上，
// 只报「缺少必填字段 depth_from」会让人以为是文件问题。
func (s *Service) resolveSchemeMapping(ctx context.Context, mineID, mappingID int64, tableType string) (map[string]string, error) {
	fm, err := s.repo.MappingGet(ctx, mineID, mappingID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, errs.New(errs.CodeMapNoCol,
				fmt.Sprintf("字段映射方案 #%d 不存在或已删除，请重新选择（或改用自动映射）", mappingID))
		}
		return nil, err
	}
	if fm.TableType != tableType {
		return nil, errs.New(errs.CodeMapNoCol, fmt.Sprintf(
			"映射方案「%s」是为%s准备的，与本次目标表%s不一致；请改选对应方案，或清空方案改用自动映射",
			fm.Name, tableTypeLabel(fm.TableType), tableTypeLabel(tableType)))
	}
	if len(fm.Mapping) == 0 {
		return nil, errs.New(errs.CodeMapNoCol,
			fmt.Sprintf("映射方案「%s」内容是空的，请先在「建库与字段映射」页补齐", fm.Name))
	}
	var m map[string]string
	if err := json.Unmarshal(fm.Mapping, &m); err != nil {
		return nil, errs.New(errs.CodeMapNoCol,
			fmt.Sprintf("映射方案「%s」内容不是合法的 {源列名:标准字段} JSON：%v", fm.Name, err))
	}
	if len(m) == 0 {
		return nil, errs.New(errs.CodeMapNoCol,
			fmt.Sprintf("映射方案「%s」里没有任何字段对应关系，请先补齐再导入", fm.Name))
	}
	if tableType == "sample" && len(fm.UnitMap) > 0 {
		var units map[string]string
		if err := json.Unmarshal(fm.UnitMap, &units); err != nil {
			return nil, errs.New(errs.CodeMapNoCol, "品位单位映射应为列名与单位的对应表")
		}
		for header, field := range m {
			if !strings.HasPrefix(strings.ToLower(field), gradeFieldPrefix) || strings.Contains(field, "@") {
				continue
			}
			unit := units[header]
			if unit == "" {
				unit = units[field]
			}
			if unit == "" {
				unit = units[field[len(gradeFieldPrefix):]]
			}
			if unit != "" {
				m[header] = field + "@" + unit
			}
		}
	}
	return m, nil
}

// ===== 工作簿一键导入（多页签）=====

// InspectImportFile 解析上传的 Excel，返回每个页签的表头、行数与推荐目标表。
//
// 导入向导第一步用它：用户先看到「这个文件里有哪些页签、各自像哪张表」，
// 再决定导哪个页签，而不是传完靠猜（旧实现固定取第一页）。
func (s *Service) InspectImportFile(data []byte) (*ExcelInspectResult, error) {
	return InspectExcel(data)
}

// WorkbookImportRequest 一次导入整个工作簿（按页签分别落到不同目标表）。
type WorkbookImportRequest struct {
	DatasetID   int64  `json:"datasetId"`
	AllowSkip   bool   `json:"allowSkip"`
	FileName    string `json:"fileName"`
	Content     []byte `json:"-"`
	ContentText string `json:"contentText"`
	// SheetTypes 页签名 -> 目标表类型（覆盖自动识别）。
	SheetTypes map[string]string `json:"sheetTypes"`
	// Mappings 目标表类型 -> 映射（覆盖内置模板）。
	Mappings map[string]map[string]string `json:"mappings"`
}

// WorkbookSheetResult 单个页签的导入结果。
type WorkbookSheetResult struct {
	SheetName   string            `json:"sheetName"`
	TableType   string            `json:"tableType"`
	BatchID     int64             `json:"batchId"`
	Status      string            `json:"status"`
	TotalRows   int               `json:"totalRows"`
	OkRows      int               `json:"okRows"`
	FailRows    int               `json:"failRows"`
	RowErrors   []ImportRowError  `json:"rowErrors"`
	Skipped     bool              `json:"skipped"`
	SkipReason  string            `json:"skipReason,omitempty"`
	UsedMapping map[string]string `json:"usedMapping,omitempty"`
}

// WorkbookImportResult 工作簿导入汇总。
type WorkbookImportResult struct {
	Sheets    []WorkbookSheetResult `json:"sheets"`
	TotalOk   int                   `json:"totalOk"`
	TotalFail int                   `json:"totalFail"`

	// LithBackfill 导入末尾自动补全岩性代号的结果（段 + 样品）。
	//
	// 为什么放在导入里做：岩性页签在依赖序里排在样品之后，导完才能按区间回填；
	// 让用户导完再去点一次按钮，等于把"数据该是完整的"这件事交给运气。
	// 数据集没有岩性分层时该字段为 nil（正常情况，不是失败）。
	LithBackfill *LithBackfillResult `json:"lithBackfill,omitempty"`
	// LithBackfillError 补全自身出错的原因。数据已落库，导入不该因此判失败，
	// 但要如实告诉用户「岩性没补上，别以为补过了」。
	LithBackfillError string `json:"lithBackfillError,omitempty"`
}

// workbookDependencyOrder 页签执行顺序：主表在前，依赖它的表在后。
//
// 孔口表必须最先落库，测斜/样品/岩性都要靠孔号反查 hole_id；
// 内外检要按样品号反查 sample_id，所以排在样品之后。
var workbookDependencyOrder = map[string]int{
	"collar": 0, "survey": 1, "sample": 2, "lithology": 3, "density": 4, "check": 5,
}

// ImportWorkbook 一次导入整个工作簿：自动识别每个页签的目标表，按依赖顺序逐表落库。
//
// 每张表独立一个导入批次（可追溯、可单独重试）；某表失败不影响已成功的表，
// 但会中止后续依赖它的表——继续导只会得到一堆「孔号不存在」。
func (s *Service) ImportWorkbook(ctx context.Context, mineID, userID int64, in WorkbookImportRequest) (*WorkbookImportResult, error) {
	if _, err := s.repo.DatasetGet(ctx, mineID, in.DatasetID); err != nil {
		return nil, err
	}
	if in.ContentText != "" && len(in.Content) == 0 {
		in.Content = []byte(in.ContentText)
	}
	parsed, err := ParseExcel(in.Content)
	if err != nil {
		return nil, errs.New(errs.CodeImportUnsup, err.Error())
	}

	type job struct {
		idx       int
		sheet     *ExcelSheet
		tableType string
		mapping   map[string]string
		skip      string // 非空表示跳过该页签
	}
	jobs := make([]job, 0, len(parsed.Sheets))
	for i := range parsed.Sheets {
		sh := &parsed.Sheets[i]
		tt := strings.TrimSpace(in.SheetTypes[sh.Name])
		if tt == "" {
			tt = SuggestTableType(sh.Headers)
		}
		j := job{idx: i, sheet: sh, tableType: tt}
		switch {
		case tt == "":
			j.skip = "无法从表头识别目标表类型，请改用单表导入并手动指定目标表"
		case tt == "composite":
			j.skip = "组合样表由组合计算生成，不支持直接导入"
		case !mappingTableTypes[tt]:
			j.skip = fmt.Sprintf("未知目标表类型 %q", tt)
		default:
			j.mapping = in.Mappings[tt]
			if len(j.mapping) == 0 {
				j.mapping = AutoMapping(tt, sh.Headers)
			}
		}
		jobs = append(jobs, j)
	}
	sort.SliceStable(jobs, func(a, b int) bool {
		oa, ob := workbookDependencyOrder[jobs[a].tableType], workbookDependencyOrder[jobs[b].tableType]
		if jobs[a].skip != "" {
			oa = 99
		}
		if jobs[b].skip != "" {
			ob = 99
		}
		if oa != ob {
			return oa < ob
		}
		return jobs[a].idx < jobs[b].idx
	})

	out := &WorkbookImportResult{}
	// slots 按工作簿原始页签索引摆位，最后摊平——用户看到的是文件里的顺序，
	// 而不是「先跑孔口、再跑测斜」的执行顺序。
	slots := make([]*WorkbookSheetResult, len(parsed.Sheets))
	for _, j := range jobs {
		if j.skip != "" {
			slots[j.idx] = &WorkbookSheetResult{
				SheetName: j.sheet.Name, TableType: j.tableType,
				Skipped: true, SkipReason: j.skip,
			}
			continue
		}
		plan, perr := s.buildExcelPlan(ctx, mineID, in.DatasetID, j.tableType, j.sheet, j.mapping)
		if perr != nil {
			slots[j.idx] = &WorkbookSheetResult{
				SheetName: j.sheet.Name, TableType: j.tableType,
				Skipped: true, SkipReason: perr.Error(),
			}
			continue
		}
		res, rerr := s.runPlan(ctx, mineID, userID, in.DatasetID, plan, in.AllowSkip, nil)
		if rerr != nil {
			// 整表回滚（未勾选跳过错误行，或数据库故障）：把已完成的结果摊平再返回，
			// 让前端能看清「哪几张表成功了、卡在哪一张」。
			out.Sheets = compactSheets(slots)
			return out, rerr
		}
		slots[j.idx] = &WorkbookSheetResult{
			SheetName: res.SheetName, TableType: j.tableType,
			BatchID: res.BatchID, Status: res.Status,
			TotalRows: res.TotalRows, OkRows: res.OkRows, FailRows: res.FailRows,
			RowErrors: res.RowErrors, UsedMapping: res.UsedMapping,
		}
		out.TotalOk += res.OkRows
		out.TotalFail += res.FailRows
	}
	out.Sheets = compactSheets(slots)

	// ④ 收尾：补全岩性代号。
	//
	// 依赖序把 lithology 排在 sample 之后，所以整簿导完才能回填样品岩性；
	// 放在这里也顺带覆盖「只重导了样品页签、岩性沿用上次导入」的情形。
	// 参数固定 dryRun=false / overwrite=false：只填空值，人工已录的代号一律不动。
	bf, bfErr := s.applyLithBackfill(ctx, mineID, in.DatasetID, lithBackfillOpts{})
	switch {
	case bfErr != nil:
		out.LithBackfillError = bfErr.Error()
	case bf != nil && !bf.Skipped:
		out.LithBackfill = bf
	}
	return out, nil
}

// compactSheets 按工作簿原始页签顺序摊平结果（跳过没有结果的槽位）。
func compactSheets(slots []*WorkbookSheetResult) []WorkbookSheetResult {
	out := make([]WorkbookSheetResult, 0, len(slots))
	for _, s := range slots {
		if s != nil {
			out = append(out, *s)
		}
	}
	return out
}

// ===== 计划构建 =====

// buildExcelPlan 把页签 + 映射转成执行计划。
//
// 这里做三件「早失败」的事：源列是否存在、映射是否合法、必填字段是否齐全。
// 全部在开事务前完成——脏映射不该占用数据库连接。
func (service *Service) buildExcelPlan(ctx context.Context, mineID, datasetID int64, tableType string, sheet *ExcelSheet, mapping map[string]string) (*importPlan, error) {
	if len(mapping) == 0 {
		return nil, fmt.Errorf("没有可用的字段映射：请手动指定源列，或确认表头能被自动识别")
	}
	resolved, unmatched := ResolveMapping(sheet.Headers, mapping)
	if len(unmatched) > 0 {
		return nil, fmt.Errorf("映射里的源列在表头中不存在：%s（实际表头：%s）",
			strings.Join(unmatched, "、"), strings.Join(sheet.Headers, "、"))
	}
	if tableType == "sample" {
		var settings struct{ PrimaryElement, GradeUnit string }
		loaded := false
		for header, field := range resolved {
			if !strings.HasPrefix(strings.ToLower(field), gradeFieldPrefix) {
				continue
			}
			_, declared := gradeHeaderParts(header)
			element, unit, explicit := strings.Cut(field[len(gradeFieldPrefix):], "@")
			unit = strings.TrimSpace(unit)
			if explicit && (unit == "" || (declared != "" && unit != declared)) {
				return nil, fmt.Errorf("品位列 %s 的单位为空或与映射冲突，请核对源表", header)
			}
			if !explicit {
				unit = declared
			}
			if unit == "" {
				if !loaded {
					err := service.repo.DB().WithContext(ctx).Raw(`SELECT dataset.primary_element, scheme.grade_unit
						FROM geo_dataset dataset JOIN prj_project project ON project.id=dataset.project_id AND project.mine_id=dataset.mine_id AND project.deleted_at IS NULL
						JOIN prj_unit_scheme scheme ON scheme.id=project.unit_scheme_id AND scheme.mine_id=dataset.mine_id AND scheme.deleted_at IS NULL
						WHERE dataset.mine_id=? AND dataset.id=? AND dataset.deleted_at IS NULL`, mineID, datasetID).Scan(&settings).Error
					if err != nil {
						return nil, err
					}
					loaded = true
				}
				if settings.GradeUnit == "" || !strings.EqualFold(element, settings.PrimaryElement) {
					return nil, fmt.Errorf("品位列 %s 缺少单位，请在表头或 grade:%s@单位 中明确指定", header, element)
				}
				unit = settings.GradeUnit
			}
			resolved[header] = gradeFieldPrefix + element + "@" + unit
		}
	}
	mp, err := BuildMappingPlan(resolved)
	if err != nil {
		return nil, err
	}
	if missing := MissingRequiredFields(mp.Fields, RequiredFieldsForTable(tableType)); len(missing) > 0 {
		return nil, fmt.Errorf("映射缺少必填字段：%s", strings.Join(missing, "、"))
	}

	plan := &importPlan{
		TableType:   tableType,
		SheetName:   sheet.Name,
		Total:       len(sheet.Rows),
		Rows:        make([]*preparedRow, 0, len(sheet.Rows)),
		UsedMapping: resolved,
	}
	for _, row := range sheet.Rows {
		pr, perr := prepareRow(tableType, row, mp)
		if perr != nil {
			plan.Errors = append(plan.Errors, ImportRowError{
				RowNo: row.No, Field: errField(perr), Reason: errReason(perr),
			})
			continue
		}
		plan.Rows = append(plan.Rows, pr)
	}
	return plan, nil
}

// buildTextPlan CAD/CASS：行已是标准字段，构造恒等映射复用同一套 prepare。
func buildTextPlan(tableType string, rows []map[string]string) *importPlan {
	plan := &importPlan{
		TableType: tableType,
		Total:     len(rows),
		Rows:      make([]*preparedRow, 0, len(rows)),
	}
	for i, cells := range rows {
		mp := MappingPlan{
			Fields:        map[string]string{},
			Grades:        map[string]GradeSpec{},
			FieldByHeader: make(map[string]string, len(cells)),
		}
		for k := range cells {
			mp.FieldByHeader[k] = k
		}
		pr, err := prepareRow(tableType, ExcelRow{No: i + 1, Cells: cells}, mp)
		if err != nil {
			plan.Errors = append(plan.Errors, ImportRowError{RowNo: i + 1, Field: errField(err), Reason: errReason(err)})
			continue
		}
		plan.Rows = append(plan.Rows, pr)
	}
	return plan
}

// ===== 单行转换（按表类型）=====

// prepareRow 把一行原始文本转成强类型行；失败返回 *RowError（带字段名）。
func prepareRow(tableType string, row ExcelRow, plan MappingPlan) (*preparedRow, error) {
	cells := ApplyMapping(row.Cells, plan.FieldByHeader)
	pr := &preparedRow{No: row.No}

	var err error
	switch tableType {
	case "collar":
		err = prepareCollar(pr, cells)
	case "survey":
		err = prepareSurvey(pr, cells)
	case "sample":
		err = prepareSample(pr, cells)
	case "lithology":
		err = prepareLithology(pr, cells)
	case "density":
		err = prepareDensity(pr, cells)
	case "check":
		err = prepareCheck(pr, cells)
	default:
		return nil, rowErr("", "表类型 %s 暂不支持导入", tableType)
	}
	if err != nil {
		return nil, err
	}

	// 品位列：只对样品表有意义（一元素一行）
	if tableType == "sample" {
		for header, spec := range plan.Grades {
			raw := row.Cells[header]
			if HeaderKey(raw) == "" {
				continue // 空品位 = 未检，允许
			}
			v, gerr := parseNumberText(raw)
			if gerr == errEmpty {
				continue
			}
			if gerr != nil {
				return nil, rowErr("grade:"+spec.Element, "元素 %s 品位 %v", spec.Element, gerr)
			}
			pr.Grades = append(pr.Grades, preparedGrade{Element: spec.Element, Unit: spec.Unit, Value: v})
		}
		sort.Slice(pr.Grades, func(i, j int) bool { return pr.Grades[i].Element < pr.Grades[j].Element })
	}
	return pr, nil
}

func prepareCollar(pr *preparedRow, cells map[string]string) error {
	pr.HoleNo = cleanCell(cells["hole_no"])
	if pr.HoleNo == "" {
		return rowErr("hole_no", "孔号不能为空")
	}
	var err error
	if pr.E, err = numberField(cells, "collar_e", "东坐标 E"); err != nil {
		return err
	}
	if pr.N, err = numberField(cells, "collar_n", "北坐标 N"); err != nil {
		return err
	}
	if pr.Z, err = numberField(cells, "collar_z", "孔口高程 Z"); err != nil {
		return err
	}
	if pr.DepthMax, err = numberField(cells, "depth_max", "孔深"); err != nil {
		return err
	}
	if pr.Azimuth, err = numberFieldDefault(cells, "azimuth", "开孔方位角", 0); err != nil {
		return err
	}
	if pr.Dip, err = numberFieldDefault(cells, "dip", "开孔倾角", -90); err != nil {
		return err
	}
	if pr.TrajMethod, err = normalizeTrajectory(cells["trajectory_method"]); err != nil {
		return err
	}
	if pr.DrilledAt, err = dateField(cells, "drilled_at", "开孔日期"); err != nil {
		return err
	}
	// 业务校验：孔别按倾角推断（直孔必须 −90°，见 ck_hole_vertical_dip）
	if e := ValidateCollar(inferHoleType(pr.Dip), pr.DepthMax, pr.Azimuth, pr.Dip, pr.HoleNo); e != nil {
		return rowErr("hole_no", "%s", e.Msg)
	}
	return nil
}

func prepareSurvey(pr *preparedRow, cells map[string]string) error {
	pr.HoleNo = cleanCell(cells["hole_no"])
	if pr.HoleNo == "" {
		return rowErr("hole_no", "孔号不能为空")
	}
	var err error
	if pr.Depth, err = numberField(cells, "depth", "测点深度"); err != nil {
		return err
	}
	if pr.Azimuth, err = numberField(cells, "azimuth", "方位角"); err != nil {
		return err
	}
	if pr.Dip, err = numberField(cells, "dip", "倾角"); err != nil {
		return err
	}
	// 单点范围校验；深度递增与超孔深要等分组拿到孔深后再做
	if pr.Depth < 0 {
		return rowErr("depth", "测点深度不能为负（%g）", pr.Depth)
	}
	if pr.Azimuth < 0 || pr.Azimuth >= 360 {
		return rowErr("azimuth", "方位角 %g 必须在 [0, 360) 内", pr.Azimuth)
	}
	if pr.Dip < -90 || pr.Dip > 90 {
		return rowErr("dip", "倾角 %g 必须在 [-90, 90] 内", pr.Dip)
	}
	return nil
}

func prepareSample(pr *preparedRow, cells map[string]string) error {
	pr.HoleNo = cleanCell(cells["hole_no"])
	if pr.HoleNo == "" {
		return rowErr("hole_no", "孔号不能为空")
	}
	var err error
	if pr.DepthFrom, err = numberField(cells, "depth_from", "起始深度"); err != nil {
		return err
	}
	if pr.DepthTo, err = numberField(cells, "depth_to", "终止深度"); err != nil {
		return err
	}
	if pr.DepthTo <= pr.DepthFrom {
		return rowErr("depth_to", "终止深度 %g 必须大于起始深度 %g", pr.DepthTo, pr.DepthFrom)
	}
	pr.SampleNo = cleanCell(cells["sample_no"])
	if pr.SampleNo == "" {
		// 现场化验表普遍没有样品号：按「孔号_自深_至深」生成，保证矿内可追溯且可重现
		pr.SampleNo = autoSampleNo(pr.HoleNo, pr.DepthFrom, pr.DepthTo)
	}
	pr.LithCode = cleanCell(cells["lith_code"])
	pr.AssayNo = cleanCell(cells["assay_no"])
	return nil
}

func prepareLithology(pr *preparedRow, cells map[string]string) error {
	pr.HoleNo = cleanCell(cells["hole_no"])
	if pr.HoleNo == "" {
		return rowErr("hole_no", "孔号不能为空")
	}
	var err error
	if pr.DepthFrom, err = numberField(cells, "depth_from", "起始深度"); err != nil {
		return err
	}
	if pr.DepthTo, err = numberField(cells, "depth_to", "终止深度"); err != nil {
		return err
	}
	if pr.DepthTo <= pr.DepthFrom {
		return rowErr("depth_to", "终止深度 %g 必须大于起始深度 %g", pr.DepthTo, pr.DepthFrom)
	}
	pr.LithDesc = cleanCell(cells["lith_desc"])
	pr.LithCode = cleanCell(cells["lith_code"])
	if pr.LithDesc == "" && pr.LithCode == "" {
		return rowErr("lith_desc", "岩性描述与岩性代号至少填一个")
	}
	return nil
}

func prepareDensity(pr *preparedRow, cells map[string]string) error {
	pr.HoleNo = cleanCell(cells["hole_no"])
	pr.SampleNo = cleanCell(cells["sample_no"])
	pr.LithCode = cleanCell(cells["lith_code"])
	pr.Method = cleanCell(cells["method"])
	var err error
	if pr.DensityValue, err = numberField(cells, "density_value", "体重"); err != nil {
		return err
	}
	if pr.Moisture, err = optionalNumber(cells, "moisture", "湿度"); err != nil {
		return err
	}
	if pr.ValueMode, err = normalizeDensityMode(cells["value_mode"]); err != nil {
		return err
	}
	if e := ValidateDensity(pr.DensityValue, pr.Moisture); e != nil {
		return rowErr("density_value", "%s", e.Msg)
	}
	return nil
}

func prepareCheck(pr *preparedRow, cells map[string]string) error {
	pr.SampleNo = cleanCell(cells["sample_no"])
	if pr.SampleNo == "" {
		return rowErr("sample_no", "内外检必须给出样品号（用来关联样品表）")
	}
	var err error
	if pr.CheckType, err = normalizeCheckType(cells["check_type"]); err != nil {
		return err
	}
	if pr.OrigGrade, err = numberField(cells, "orig_grade", "原分析结果"); err != nil {
		return err
	}
	if pr.CheckGrade, err = numberField(cells, "check_grade", "检查结果"); err != nil {
		return err
	}
	if pr.AbsError, err = optionalNumber(cells, "abs_error", "绝对误差"); err != nil {
		return err
	}
	if pr.RelError, err = optionalNumber(cells, "rel_error", "相对误差"); err != nil {
		return err
	}
	pr.CheckLab = cleanCell(cells["check_lab"])
	if pr.CheckedAt, err = dateField(cells, "checked_at", "检查日期"); err != nil {
		return err
	}
	if e := ValidateCheck(pr.CheckType, "abs_over_orig"); e != nil {
		return rowErr("check_type", "%s", e.Msg)
	}
	return nil
}

// autoSampleNo 生成样品号：孔号_自深_至深（三位小数，稳定可重现）。
func autoSampleNo(holeNo string, from, to float64) string {
	return fmt.Sprintf("%s_%.3f_%.3f", holeNo, from, to)
}

// ===== 执行计划（事务 + 批次）=====

// runPlan 建批次、开事务、分发落库、结算批次。
func (s *Service) runPlan(ctx context.Context, mineID, userID, datasetID int64, plan *importPlan, allowSkip bool, mappingID *int64) (*ImportResult, error) {
	batch := &ImportBatch{
		MineID:    mineID,
		DatasetID: datasetID,
		MappingID: mappingID,
		TableType: plan.TableType,
		AllowSkip: allowSkip,
		Status:    "running",
		CreatedBy: userID,
	}
	if err := s.repo.ImportBatchInsert(ctx, batch); err != nil {
		return nil, err
	}

	res := &ImportResult{
		BatchID:     batch.ID,
		SheetName:   plan.SheetName,
		TotalRows:   plan.Total,
		RowErrors:   append([]ImportRowError(nil), plan.Errors...),
		FailRows:    len(plan.Errors),
		UsedMapping: plan.UsedMapping,
	}

	// 格式类错误：全部在写入前拦下。不允许跳过时直接失败，连事务都不开。
	if !allowSkip && len(plan.Errors) > 0 {
		s.finishBatch(ctx, batch, "failed", plan.Total, 0, len(plan.Errors), 0, plan.Errors)
		first := plan.Errors[0]
		return nil, errs.New(errs.CodeImportUnsup, fmt.Sprintf(
			"第 %d 行数据格式错误：%s。未勾选「跳过错误行」，本次未写入任何数据（共 %d 行有问题）",
			first.RowNo, first.Reason, len(plan.Errors)))
	}

	// 逐行落库：同一事务，allowSkip 决定「跳过坏行」还是「遇错整批回滚」
	txErr := s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return s.applyRows(ctx, tx, mineID, datasetID, plan.TableType, plan.Rows, allowSkip, res)
	})
	if txErr != nil {
		s.finishBatch(ctx, batch, "failed", plan.Total, 0, res.FailRows, 0, res.RowErrors)
		return nil, txErr
	}

	// 刷新数据集冗余计数（失败不阻断：冗余列，下次刷新会纠正）
	if err := s.repo.RefreshDatasetStats(ctx, nil, datasetID); err != nil {
		_ = err
	}

	status := "succeeded"
	switch {
	case res.FailRows > 0 && res.OkRows > 0:
		status = "partial"
	case res.FailRows > 0:
		status = "failed"
	}
	s.finishBatch(ctx, batch, status, res.TotalRows, res.OkRows, res.FailRows, res.SkipRows, res.RowErrors)
	res.Status = status
	return res, nil
}

// applyRows 按表类型分发落库。
func (s *Service) applyRows(ctx context.Context, tx *gorm.DB, mineID, datasetID int64, tableType string, rows []*preparedRow, allowSkip bool, res *ImportResult) error {
	switch tableType {
	case "collar":
		return s.applyCollarRows(ctx, tx, mineID, datasetID, rows, allowSkip, res)
	case "survey":
		return s.applySurveyRows(ctx, tx, mineID, rows, allowSkip, res)
	case "sample":
		return s.applySampleRows(ctx, tx, mineID, datasetID, rows, allowSkip, res)
	case "lithology":
		return s.applyLithologyRows(ctx, tx, mineID, datasetID, rows, allowSkip, res)
	case "density":
		return s.applyDensityRows(ctx, tx, mineID, datasetID, rows, allowSkip, res)
	case "check":
		return s.applyCheckRows(ctx, tx, mineID, datasetID, rows, allowSkip, res)
	default:
		return errBadParam("表类型 %s 暂不支持导入", tableType)
	}
}

// recordRowError 记一条行级错误；不允许跳过时返回「整批回滚」错误。
func recordRowError(res *ImportResult, rowNo int, field, reason string, allowSkip bool) error {
	res.RowErrors = append(res.RowErrors, ImportRowError{RowNo: rowNo, Field: field, Reason: reason})
	res.FailRows++
	if !allowSkip {
		return errs.New(errs.CodeImportUnsup, fmt.Sprintf(
			"第 %d 行导入失败：%s。未勾选「跳过错误行」，已整批回滚", rowNo, reason))
	}
	return nil
}

// failGroup 分组型（测斜/岩性）整组失败：组内每行都记一条同样的原因。
func failGroup(res *ImportResult, grp []*preparedRow, field, reason string, allowSkip bool) error {
	for _, r := range grp {
		if err := recordRowError(res, r.No, field, reason, allowSkip); err != nil {
			return err
		}
	}
	return nil
}

// ===== 各表落库 =====

// applyCollarRows 孔口表：逐行建孔，批内与矿内都查重。
func (s *Service) applyCollarRows(ctx context.Context, tx *gorm.DB, mineID, datasetID int64, rows []*preparedRow, allowSkip bool, res *ImportResult) error {
	seen := make(map[string]int, len(rows))
	for _, r := range rows {
		if prev, ok := seen[r.HoleNo]; ok {
			if err := recordRowError(res, r.No, "hole_no",
				fmt.Sprintf("孔号 %s 与第 %d 行重复", r.HoleNo, prev), allowSkip); err != nil {
				return err
			}
			continue
		}
		seen[r.HoleNo] = r.No

		existing, err := s.repo.HoleByNo(ctx, mineID, r.HoleNo)
		if err != nil {
			return err
		}
		if existing != nil {
			if err := recordRowError(res, r.No, "hole_no",
				fmt.Sprintf("孔号 %s 在矿内已存在（孔口表不允许重复建孔，如需改数据请走单孔编辑）", r.HoleNo), allowSkip); err != nil {
				return err
			}
			continue
		}

		hole := &Hole{
			MineID:           mineID,
			DatasetID:        datasetID,
			HoleNo:           r.HoleNo,
			HoleType:         inferHoleType(r.Dip),
			Collar:           geom.PointZ{E: r.E, N: r.N, Z: r.Z},
			DepthMax:         r.DepthMax,
			Azimuth:          r.Azimuth,
			Dip:              r.Dip,
			TrajectoryMethod: r.TrajMethod,
			DrilledAt:        r.DrilledAt,
			DataVer:          1,
			Version:          1,
		}
		if err := s.repo.HoleInsert(ctx, tx, hole); err != nil {
			if isUniqueViolation(err) {
				if e := recordRowError(res, r.No, "hole_no",
					fmt.Sprintf("孔号 %s 已存在（并发写入或索引冲突）", r.HoleNo), allowSkip); e != nil {
					return e
				}
				continue
			}
			return err
		}
		res.OkRows++
	}
	return nil
}

// applySurveyRows 测斜表：先按孔聚合，再整组校验、一次覆盖写入。
//
// 逐行调用 SurveysReplace 会把「先删该孔全部、再插一条」重复 N 次，
// 最终每个孔只剩最后一条——这是旧实现最隐蔽的数据丢失点。
func (s *Service) applySurveyRows(ctx context.Context, tx *gorm.DB, mineID int64, rows []*preparedRow, allowSkip bool, res *ImportResult) error {
	order, groups := groupByHole(rows)
	for _, holeNo := range order {
		grp := groups[holeNo]
		hole, err := s.repo.HoleByNo(ctx, mineID, holeNo)
		if err != nil {
			return err
		}
		if hole == nil {
			if e := failGroup(res, grp, "hole_no",
				fmt.Sprintf("孔号 %s 不存在，请先导入孔口表", holeNo), allowSkip); e != nil {
				return e
			}
			continue
		}

		sort.SliceStable(grp, func(i, j int) bool { return grp[i].Depth < grp[j].Depth })
		points := make([]SurveyPointIn, len(grp))
		for i, r := range grp {
			points[i] = SurveyPointIn{Depth: r.Depth, Azimuth: r.Azimuth, Dip: r.Dip}
		}
		// 深度严格递增 + 不超孔深，一次性对整组校验
		if e := ValidateSurveys(points, hole.DepthMax); e != nil {
			if err := failGroup(res, grp, "", e.Msg, allowSkip); err != nil {
				return err
			}
			continue
		}

		models := make([]HoleSurvey, len(grp))
		for i, r := range grp {
			models[i] = HoleSurvey{
				MineID: mineID, HoleID: hole.ID,
				Depth: r.Depth, Azimuth: r.Azimuth, Dip: r.Dip,
				// 原始测斜表导入的都是实测点；source 有 CHECK 约束，不能留零值
				Source: SurveySourceMeasured,
			}
		}
		if err := s.repo.SurveysReplace(ctx, tx, hole.ID, models); err != nil {
			return err
		}
		// 孔口还停在默认值（方位 0 / 倾角 −90）说明定位表没给开孔角度——
		// 用最小深度的测斜点回填，否则孔别会一直是直孔，孔迹与样品定位都会偏。
		if hole.Azimuth == 0 && hole.Dip == -90 && hole.HoleType == "vertical" {
			first := grp[0]
			if err := s.repo.HoleSetOpeningAngles(ctx, tx, hole.ID, first.Azimuth, first.Dip, inferHoleType(first.Dip)); err != nil {
				return err
			}
		}
		res.OkRows += len(grp)
	}
	return nil
}

// applySampleRows 样品表：一行样品 + 该行的 N 个品位行（多元素 → 多行）。
func (s *Service) applySampleRows(ctx context.Context, tx *gorm.DB, mineID, datasetID int64, rows []*preparedRow, allowSkip bool, res *ImportResult) error {
	for _, r := range rows {
		hole, err := s.repo.HoleByNo(ctx, mineID, r.HoleNo)
		if err != nil {
			return err
		}
		if hole == nil {
			if e := recordRowError(res, r.No, "hole_no",
				fmt.Sprintf("孔号 %s 不存在，请先导入孔口表", r.HoleNo), allowSkip); e != nil {
				return e
			}
			continue
		}
		if e := ValidateSample(SampleIn{
			SampleNo: r.SampleNo, DepthFrom: r.DepthFrom, DepthTo: r.DepthTo,
			LithCode: r.LithCode, AssayNo: r.AssayNo,
		}, hole.DepthMax); e != nil {
			if err := recordRowError(res, r.No, "", e.Msg, allowSkip); err != nil {
				return err
			}
			continue
		}
		// 品位先校验：避免样品插进去、品位失败留下半条记录
		gradeBad := false
		for _, g := range r.Grades {
			v := g.Value
			if e := ValidateGrade(&v, g.Unit); e != nil {
				if err := recordRowError(res, r.No, "grade:"+g.Element,
					fmt.Sprintf("元素 %s：%s", g.Element, e.Msg), allowSkip); err != nil {
					return err
				}
				gradeBad = true
				break
			}
		}
		if gradeBad {
			continue
		}

		sm := &Sample{
			MineID: mineID, DatasetID: datasetID, HoleID: hole.ID,
			SampleNo:  r.SampleNo,
			DepthFrom: r.DepthFrom,
			DepthTo:   r.DepthTo,
			LithCode:  strPtr(r.LithCode),
			AssayNo:   strPtr(r.AssayNo),
			DataVer:   1,
			Version:   1,
		}
		if err := s.repo.SampleInsert(ctx, tx, sm); err != nil {
			switch {
			case isExclusionViolation(err):
				if e := recordRowError(res, r.No, "depth_from",
					fmt.Sprintf("样品区间 %.3f~%.3f 与同孔已有样品重叠", r.DepthFrom, r.DepthTo), allowSkip); e != nil {
					return e
				}
				continue
			case isUniqueViolation(err):
				if e := recordRowError(res, r.No, "sample_no",
					fmt.Sprintf("样品号 %s 已存在（矿内唯一）", r.SampleNo), allowSkip); e != nil {
					return e
				}
				continue
			}
			return err
		}
		for _, g := range r.Grades {
			v := g.Value
			gr := &SampleGrade{
				MineID: mineID, DatasetID: datasetID, SampleID: sm.ID,
				ElementCode: g.Element,
				GradeRaw:    &v,
				GradeValue:  &v,
				GradeUnit:   g.Unit,
				DataVer:     1,
			}
			if err := s.repo.GradeInsert(ctx, tx, gr); err != nil {
				return err
			}
		}
		res.OkRows++
	}
	return nil
}

// applyLithologyRows 岩性表：按孔聚合 → 内存查重叠 → 整孔覆盖写。
func (s *Service) applyLithologyRows(ctx context.Context, tx *gorm.DB, mineID, datasetID int64, rows []*preparedRow, allowSkip bool, res *ImportResult) error {
	order, groups := groupByHole(rows)
	for _, holeNo := range order {
		grp := groups[holeNo]
		hole, err := s.repo.HoleByNo(ctx, mineID, holeNo)
		if err != nil {
			return err
		}
		if hole == nil {
			if e := failGroup(res, grp, "hole_no",
				fmt.Sprintf("孔号 %s 不存在，请先导入孔口表", holeNo), allowSkip); e != nil {
				return e
			}
			continue
		}

		sort.SliceStable(grp, func(i, j int) bool { return grp[i].DepthFrom < grp[j].DepthFrom })
		var problem string
		for i, r := range grp {
			if r.DepthTo > hole.DepthMax {
				problem = fmt.Sprintf("第 %d 行分层 %.3f~%.3f 的终止深度超过孔深 %.3f",
					r.No, r.DepthFrom, r.DepthTo, hole.DepthMax)
				break
			}
			if i > 0 && r.DepthFrom < grp[i-1].DepthTo {
				problem = fmt.Sprintf("第 %d 行分层 %.3f~%.3f 与第 %d 行（%.3f~%.3f）重叠",
					r.No, r.DepthFrom, r.DepthTo, grp[i-1].No, grp[i-1].DepthFrom, grp[i-1].DepthTo)
				break
			}
		}
		if problem != "" {
			if e := failGroup(res, grp, "depth_from", problem+"，该孔岩性分层未写入", allowSkip); e != nil {
				return e
			}
			continue
		}

		models := make([]LithologyInterval, len(grp))
		for i, r := range grp {
			models[i] = LithologyInterval{
				MineID: mineID, DatasetID: datasetID, HoleID: hole.ID,
				DepthFrom: r.DepthFrom,
				DepthTo:   r.DepthTo,
				LithCode:  strPtr(r.LithCode),
				LithDesc:  strPtr(r.LithDesc),
				DataVer:   1,
			}
		}
		if err := s.repo.LithologyReplace(ctx, tx, hole.ID, models); err != nil {
			return err
		}
		res.OkRows += len(grp)
	}
	return nil
}

// applyDensityRows 体重表：按孔/按样品/按岩性三种挂法；引用不存在时报错而不是丢关联。
func (s *Service) applyDensityRows(ctx context.Context, tx *gorm.DB, mineID, datasetID int64, rows []*preparedRow, allowSkip bool, res *ImportResult) error {
	for _, r := range rows {
		var holeID *int64
		if r.HoleNo != "" {
			hole, err := s.repo.HoleByNo(ctx, mineID, r.HoleNo)
			if err != nil {
				return err
			}
			if hole == nil {
				if e := recordRowError(res, r.No, "hole_no",
					fmt.Sprintf("孔号 %s 不存在，请先导入孔口表", r.HoleNo), allowSkip); e != nil {
					return e
				}
				continue
			}
			id := hole.ID
			holeID = &id
		}
		var sampleID *int64
		if r.SampleNo != "" {
			sm, err := s.repo.SampleByNo(ctx, mineID, r.SampleNo)
			if err != nil {
				return err
			}
			if sm == nil {
				if e := recordRowError(res, r.No, "sample_no",
					fmt.Sprintf("样品号 %s 不存在，请先导入样品表", r.SampleNo), allowSkip); e != nil {
					return e
				}
				continue
			}
			id := sm.ID
			sampleID = &id
		}
		if holeID == nil && sampleID == nil && r.LithCode == "" {
			if e := recordRowError(res, r.No, "lith_code",
				"体重记录至少要挂到孔号、样品号或岩性代号之一", allowSkip); e != nil {
				return e
			}
			continue
		}

		d := &SampleDensity{
			MineID: mineID, DatasetID: datasetID,
			HoleID: holeID, SampleID: sampleID,
			LithCode:     strPtr(r.LithCode),
			DensityValue: r.DensityValue,
			Moisture:     r.Moisture,
			ValueMode:    r.ValueMode,
			Method:       strPtr(r.Method),
		}
		if err := s.repo.DensityInsert(ctx, tx, d); err != nil {
			return err
		}
		res.OkRows++
	}
	return nil
}

// applyCheckRows 内外检表：按样品号反查样品，绝对误差可缺省（由前后值算）。
func (s *Service) applyCheckRows(ctx context.Context, tx *gorm.DB, mineID, datasetID int64, rows []*preparedRow, allowSkip bool, res *ImportResult) error {
	const formula = "abs_over_orig"
	for _, r := range rows {
		sm, err := s.repo.SampleByNo(ctx, mineID, r.SampleNo)
		if err != nil {
			return err
		}
		if sm == nil {
			if e := recordRowError(res, r.No, "sample_no",
				fmt.Sprintf("样品号 %s 不存在，请先导入样品表", r.SampleNo), allowSkip); e != nil {
				return e
			}
			continue
		}
		abs := r.CheckGrade - r.OrigGrade
		if r.AbsError != nil {
			abs = *r.AbsError
		}
		var rel *float64
		if r.RelError != nil {
			rel = r.RelError
		} else if r.OrigGrade != 0 {
			v := abs / r.OrigGrade
			rel = &v
		}
		c := &SampleCheck{
			MineID: mineID, DatasetID: datasetID, SampleID: sm.ID,
			CheckType:  r.CheckType,
			OrigGrade:  r.OrigGrade,
			CheckGrade: r.CheckGrade,
			AbsError:   &abs,
			RelError:   rel,
			ErrFormula: formula,
			CheckLab:   strPtr(r.CheckLab),
			CheckedAt:  r.CheckedAt,
		}
		if err := s.repo.CheckInsert(ctx, tx, c); err != nil {
			return err
		}
		res.OkRows++
	}
	return nil
}

// ===== 文本源（CAD/CASS）=====

// parseTextRows 按 source 分发文本解析，统一返回「标准字段名 → 值」。
func (s *Service) parseTextRows(in ImportRequest) ([]map[string]string, error) {
	switch in.Source {
	case SourceCad:
		parsed, err := ParseDXF([]byte(in.ContentText))
		if err != nil {
			return nil, err
		}
		return cadToRows(parsed), nil
	case SourceCass:
		parsed, err := ParseCass([]byte(in.ContentText))
		if err != nil {
			return nil, err
		}
		return cassToRows(parsed), nil
	default:
		return nil, fmt.Errorf("不支持的导入来源：%s", in.Source)
	}
}

// cadToRows CAD 点 → collar 标准字段行（点号用图层+序号生成，坐标取点）。
func cadToRows(parsed *CadExtractResult) []map[string]string {
	out := make([]map[string]string, 0, len(parsed.Points))
	for i, p := range parsed.Points {
		out = append(out, map[string]string{
			"hole_no":  fmt.Sprintf("%s_%d", orDefault(p.Layer, "CAD"), i+1),
			"collar_e": ftoa(p.X),
			"collar_n": ftoa(p.Y),
			"collar_z": ftoa(p.Z),
		})
	}
	return out
}

// cassToRows CASS 点位 → collar 标准字段行。
func cassToRows(parsed *CassExtractResult) []map[string]string {
	out := make([]map[string]string, 0, len(parsed.Points))
	for _, p := range parsed.Points {
		out = append(out, map[string]string{
			"hole_no":  p.Code,
			"collar_e": ftoa(p.E),
			"collar_n": ftoa(p.N),
			"collar_z": ftoa(p.Z),
		})
	}
	return out
}

// ===== 批次结算与查询 =====

// finishBatch 更新批次统计、状态与逐行错误明细。
func (s *Service) finishBatch(ctx context.Context, batch *ImportBatch, status string, total, ok, fail, skip int, rowErrors []ImportRowError) {
	now := time.Now()
	// 空明细也要写 "[]"，不能让 jsonb 列回 null（前端要直接遍历）。
	// 注意 json.Marshal(nil slice) 返回的是 "null"，必须显式拦住。
	errSummary, err := json.Marshal(rowErrors)
	if err != nil || len(errSummary) == 0 || string(errSummary) == "null" {
		errSummary = []byte("[]")
	}
	if err := s.repo.ImportBatchUpdate(ctx, batch.ID, ImportBatchUpdate{
		Stats:        true,
		TotalRows:    total,
		OkRows:       ok,
		FailRows:     fail,
		SkipRows:     skip,
		Status:       status,
		FinishedAt:   &now,
		ErrorSummary: errSummary,
	}); err != nil {
		_ = err // 批次统计失败不影响已落库的数据
	}
}

// ImportBatchUpdate 批次更新字段。
type ImportBatchUpdate struct {
	TotalRows    int
	OkRows       int
	FailRows     int
	SkipRows     int
	Status       string
	FinishedAt   *time.Time
	ErrorSummary []byte // jsonb；nil 表示本次不更新，空明细写 "[]"（不许回 null）
	// Stats 为真时连 0 值一起写统计（导入 0 行也要把 total_rows 落成 0）。
	Stats bool
}

// ListImportBatches 导入批次列表。
func (s *Service) ListImportBatches(ctx context.Context, mineID, datasetID int64) ([]ImportBatch, error) {
	return s.repo.ImportBatchList(ctx, mineID, datasetID)
}

// ===== 坐标转换确认（BR-06，留桩）=====

// TransformConfirm 坐标转换确认入参。
type TransformConfirm struct {
	BatchID   int64 `json:"batchId"`
	Confirmed bool  `json:"confirmed"`
}

// ConfirmTransform 确认坐标转换（BR-06）。
//
// 简化：不做真实投影计算，只记录用户的确认动作；拒绝则把批次标记为失败。
func (s *Service) ConfirmTransform(ctx context.Context, mineID, userID int64, in TransformConfirm) error {
	batch, err := s.repo.ImportBatchGet(ctx, mineID, in.BatchID)
	if err != nil {
		return err
	}
	if !in.Confirmed {
		return s.repo.ImportBatchUpdate(ctx, batch.ID, ImportBatchUpdate{Status: "failed"})
	}
	now := time.Now()
	return s.repo.ImportBatchUpdateTransform(ctx, batch.ID, userID, &now)
}

// ===== 内部小工具 =====

// groupByHole 按孔号分组，并保留首次出现顺序（便于错误报告按文件顺序阅读）。
func groupByHole(rows []*preparedRow) ([]string, map[string][]*preparedRow) {
	order := make([]string, 0, 8)
	groups := make(map[string][]*preparedRow, 8)
	for _, r := range rows {
		if _, ok := groups[r.HoleNo]; !ok {
			order = append(order, r.HoleNo)
		}
		groups[r.HoleNo] = append(groups[r.HoleNo], r)
	}
	return order, groups
}

// errField / errReason 从错误里取字段名与原因（非 RowError 时字段为空、原因原文）。
func errField(err error) string {
	var re *RowError
	if errors.As(err, &re) {
		return re.Field
	}
	return ""
}

func errReason(err error) string {
	var re *RowError
	if errors.As(err, &re) {
		return re.Reason
	}
	return err.Error()
}

// ftoa 三位小数（CAD/CASS 生成的坐标文本）。
func ftoa(v float64) string {
	return strconv.FormatFloat(v, 'f', 3, 64)
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func strOr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// strPtr 见 service.go（空串转 nil）。导入层各字段在 prepare 阶段已 cleanCell，
// 不需要在这里再 trim 一次。
