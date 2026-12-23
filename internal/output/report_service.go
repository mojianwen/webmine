// report_service.go 报表服务：模板维护、预览（同步）、导出（异步）。
//
// 与出图（service.go）的三处刻意不同：
//  1. **预览同步返回**。设计 7.3.34 把预览定为同步（S2），而且只读不落库——
//     客户改一列映射就想立刻看到表，走任务中心要等两秒轮询，体验差一个量级。
//  2. **导出每次都算新任务**（幂等键带 nonce）。设计 7.3.35 明确这是唯一允许绕开
//     幂等复用的类型："导出无副作用、用户预期每次都能拿到文件"。连点两次得到两份文件，
//     是有意为之，不是没做防重。
//  3. **未审批不是错误**（BR-14 / EX-38）。成果版本没发布照样能导，只是打"草稿"水印。
//     拦住会产生一个更糟的现实：现场绕过系统，用截图的表去开会。
package output

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/kernel/units"
	"github.com/daoyuntech/webmine/internal/platform/task"
)

// SoftwareVersion 写进导出记录的软件版本。
//
// 设计 7.3.35 要求 version_snapshot 带 softwareVersion（"这张表是哪个版本的软件出的"）。
// 本仓库没有统一的版本变量，先固定；发版流程引入 ldflags 注入时改这一处即可。
const SoftwareVersion = "1.0.0"

// 水印文案。非空即表示"未审批"。
const (
	watermarkDraft = "草稿 · 未经审批"
	// WatermarkHint 给前端的一句话（PG-71 的黄条）。
	WatermarkHint = "该成果版本尚未发布，导出的报表会带「" + watermarkDraft + "」水印"
)

// ===== 模板（API-152 / API-153）=====

// ListTemplates 模板列表。
func (s *Service) ListTemplates(ctx context.Context, mineID int64) ([]TemplateView, error) {
	if err := s.repo.EnsureDefaultTemplates(ctx, mineID); err != nil {
		return nil, err
	}
	rows, err := s.repo.ListTemplates(ctx, mineID)
	if err != nil {
		return nil, err
	}
	out := make([]TemplateView, 0, len(rows))
	for i := range rows {
		v, err := templateView(&rows[i])
		if err != nil {
			// 单个模板的映射坏了不该让整页失败：降级成"没有列映射"的条目，用户能改。
			v = TemplateView{ID: rows[i].ID, Code: rows[i].Code, Name: rows[i].Name,
				DataSource: rows[i].DataSource, Version: rows[i].Version,
				Mapping: map[string]string{}, HeaderFields: map[string]string{},
				MissingFields: []string{}, ColumnOrder: []ColumnV{}, SummaryDims: []SummaryDimView{}}
			v.IsDefault = rows[i].IsDefault
			v.Builtin = isBuiltinCode(rows[i].Code)
			if ds := dataSourceByCode(rows[i].DataSource); ds != nil {
				v.DataSourceLbl = ds.Label
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// SaveTemplate 保存模板（API-153）。
//
// **保存即校验必需列**（EX-42 / 80001）：设计原文是"缺列在保存时就报错，不要等到导出才报"。
// 理由很实际——模板配好到真出表之间隔着一整个储量周期，等出表才发现缺列，
// 那时候已经来不及补数据了。
func (s *Service) SaveTemplate(ctx context.Context, mineID, userID int64, in TemplateInput) (*TemplateView, error) {
	in.Code = strings.TrimSpace(in.Code)
	in.Name = strings.TrimSpace(in.Name)
	ds := dataSourceByCode(in.DataSource)
	if ds == nil {
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
			"数据源「%s」不存在，可选：%s", in.DataSource, strings.Join(dataSourceCodes(), "、")))
	}
	if in.ID > 0 {
		// 更新必须带版本号：不带就没有乐观锁，两个人同时改同一条模板时后提交的静默覆盖前一个，
		// 字段全合法、表也能导，只是那次修改凭据消失了。
		if in.Version <= 0 {
			return nil, errs.New(errs.CodeBadParam,
				"更新模板必须带上当前版本号 version（乐观锁）：请刷新列表后重试")
		}
		// 编码一经创建不再改动（它是客户对账时的稳定标识，改了对历史出表记录就断了），
		// UPDATE 语句里本来也没写 code，但静默忽略等于骗人——用户以为改了，实际没改。
		cur, err := s.repo.GetTemplate(ctx, mineID, in.ID)
		if err != nil {
			return nil, err
		}
		if in.Code != "" && in.Code != cur.Code {
			return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
				"模板编码「%s」不可修改（当前为「%s」）：编码是对外稳定标识，改了对历史报表就对不上号",
				in.Code, cur.Code))
		}
	} else {
		if in.Code == "" {
			return nil, errs.New(errs.CodeBadParam,
				"模板编码不能为空（矿内唯一，建议用 BLOCK-2026 这种）")
		}
		if len([]rune(in.Code)) > 32 {
			return nil, errs.New(errs.CodeBadParam, "模板编码不能超过 32 个字符")
		}
	}
	if in.Name == "" {
		return nil, errs.New(errs.CodeBadParam, "模板名称不能为空")
	}
	// 数据源决定 mapping 的字段语义，改数据源必须重配映射——这里不拦，交给下面的必需列校验自然报错。
	if in.Mapping == nil {
		in.Mapping = map[string]string{}
	}
	spec, err := parseMapping(ds, in.Mapping)
	if err != nil {
		return nil, errs.New(errs.CodeBadParam, err.Error())
	}
	if miss := ds.missingRequired(spec); len(miss) > 0 {
		return nil, errs.New(errs.CodeTplMissingCol, fmt.Sprintf(
			"模板缺少必需列「%s」，请补齐映射后再保存", missingRequiredLabels(miss)))
	}
	// 汇总维度只认得出字段的：写错一个 by 会让整块小计静默消失。
	for _, d := range in.SummaryDims {
		if dimFieldKey(d.By) == "" {
			return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
				"汇总维度「%s」无法识别，可选：level（中段）、category（储量类别）、checkType（检查类型）、period（期间）", d.By))
		}
		if ds.field(dimFieldKey(d.By)) == nil {
			return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
				"数据源「%s」里没有「%s」这个字段，不能按它汇总", ds.Label, d.Label))
		}
	}
	// 表头字段的单元格地址要能解析，否则导出时静默跳过，用户以为填了没生效。
	for k, addr := range in.HeaderFields {
		if strings.TrimSpace(addr) == "" {
			continue
		}
		if _, _, err := splitCell(addr); err != nil {
			return nil, errs.New(errs.CodeBadParam, fmt.Sprintf("表头字段「%s」的单元格地址不合法：%v", k, err))
		}
	}

	row, err := s.repo.SaveTemplate(ctx, mineID, userID, in, templateIDOf(in))
	if err != nil {
		return nil, err
	}
	v, err := templateView(row)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// templateIDOf 更新时返回 id，新建返回 0。
//
// 判据是 **id 有没有值**，不是 version。设计 7.2.8 的 API-153 只有 POST 一个入口
// （没有 PUT /{id}），id 走请求体，但"我是谁"和"我改的是第几版"是两个问题：
// 早先按 version>0 判断，前端漏传 version（或传 0）时一条更新会被当成新建执行，
// 撞上编码唯一索引后报"模板编码已被占用"——用户手里明明就是那一套模板，
// 报错却说编码重复，只会去改编码，改完变成两套同名模板。
// 现在 id>0 一律走更新；version<=0 由下面的校验挡掉，报"更新必须带版本号"。
func templateIDOf(in TemplateInput) int64 {
	return in.ID
}

// DeleteTemplate 停用模板。
func (s *Service) DeleteTemplate(ctx context.Context, mineID, id int64) error {
	return s.repo.DeleteTemplate(ctx, mineID, id)
}

// templateView 表模型 → 视图。
func includeQuantityTrace(template *RptTemplate, source *dataSourceDef, mapping map[string]string) {
	if source.Code != srcQuantity || !isBuiltinCode(template.Code) || template.FileID != nil || len(mapping) != 9 {
		return
	}
	for index, field := range source.Fields[:9] {
		if mapping[cellName(index+1, 5)] != field.Key {
			return
		}
	}
	for index, field := range source.Fields[9:] {
		mapping[cellName(index+10, 5)] = field.Key
	}
}

func templateView(t *RptTemplate) (TemplateView, error) {
	ds := dataSourceByCode(t.DataSource)
	if ds == nil {
		return TemplateView{}, fmt.Errorf("模板 #%d 的数据源「%s」不合法", t.ID, t.DataSource)
	}
	mapping := map[string]string{}
	if len(t.Mapping) > 0 {
		if err := json.Unmarshal(t.Mapping, &mapping); err != nil {
			return TemplateView{}, err
		}
	}
	includeQuantityTrace(t, ds, mapping)
	spec, err := parseMapping(ds, mapping)
	if err != nil {
		return TemplateView{}, err
	}
	dims := []SummaryDimView{}
	if len(t.SummaryDims) > 0 {
		_ = json.Unmarshal(t.SummaryDims, &dims)
	}
	headers := map[string]string{}
	if len(t.HeaderFields) > 0 {
		_ = json.Unmarshal(t.HeaderFields, &headers)
	}
	cols := make([]ColumnV, 0, len(spec.Cells))
	for _, c := range spec.Cells {
		cols = append(cols, ColumnV{
			Cell: c.Cell, Col: c.Col, Field: c.Field.Key,
			Label: c.Field.Label, Kind: c.Field.Kind,
		})
	}
	missing := make([]string, 0, 4)
	for _, f := range ds.missingRequired(spec) {
		missing = append(missing, f.Key)
	}
	sheet := ""
	if t.SheetName != nil {
		sheet = *t.SheetName
	}
	return TemplateView{
		ID: t.ID, Code: t.Code, Name: t.Name, DataSource: t.DataSource,
		DataSourceLbl: ds.Label, FileID: t.FileID, SheetName: sheet,
		Mapping: mapping, SummaryDims: dims, HeaderFields: headers,
		IsDefault: t.IsDefault, Version: t.Version, Builtin: isBuiltinCode(t.Code),
		MissingFields: missing, RowStart: spec.RowStart, ColumnCount: len(spec.Cells),
		ColumnOrder: cols, UpdatedAt: t.UpdatedAt.Format("2006-01-02 15:04"),
	}, nil
}

// isBuiltinCode 内置模板编码前缀。
func isBuiltinCode(code string) bool { return strings.HasPrefix(code, "STD-") }

// ===== 预览（API-154）=====

// PreviewReport 报表预览：同步、只读、不落库、不打水印。
//
// 80002（数值列含非数字）在预览里**不报错**，而是作为 checks 返回并照常给数据。
// 理由：预览的用途是"让我看看哪不对"，报错就看不到那些行了；
// 导出时才真正拦住（那时用户已经确认过数据，静默写坏值是最坏的结果）。
func (s *Service) PreviewReport(ctx context.Context, mineID int64, in PreviewRequest) (*ReportPreview, error) {
	tpl, ds, spec, err := s.resolveTemplate(ctx, mineID, in)
	if err != nil {
		return nil, err
	}
	fr, err := s.repo.Fetch(ctx, mineID, FetchQuery{
		DataSource:       ds.Code,
		ProjectID:        in.ProjectID,
		ReserveVersionID: in.ReserveVersionID,
		CalcChainID:      in.CalcChainID,
		DatasetID:        in.DatasetID,
		Element:          in.Element,
		Filters:          in.Filters,
		MaxRows:          in.MaxRows,
	})
	if err != nil {
		return nil, err
	}
	footer, err := s.footerText(ctx, mineID)
	if err != nil {
		return nil, err
	}
	mark, rv, err := s.watermarkOf(ctx, mineID, in.ReserveVersionID)
	if err != nil {
		return nil, err
	}

	res := &ReportPreview{
		TemplateID: tpl.ID, TemplateName: tpl.Name, DataSource: ds.Code,
		Headers: headersOf(spec), Rows: rowsOf(spec, fr.Rows),
		TotalRows: fr.Total, Truncated: fr.Truncated,
		FooterText: footer, Watermark: mark, Element: fr.Element,
		RowStart: spec.RowStart, TemplateFile: tpl.FileID,
		MissingFields: []string{}, Checks: []CheckView{},
		VersionInfo: map[string]any{}, Extra: map[string]any{},
	}
	if rv != nil {
		res.ReserveTitle = fmt.Sprintf("%s（%s，%s）", rv.Name, rv.Code, rv.Status)
		res.VersionInfo = map[string]any{
			"id": rv.ID, "code": rv.Code, "versionNo": rv.VersionNo,
			"status": rv.Status, "calcMethod": rv.CalcMethod,
		}
	}
	// 缺列只在"字段字典升级后老模板没跟着改"时出现；预览照给数据，但必须提示。
	if miss := ds.missingRequired(spec); len(miss) > 0 {
		for _, f := range miss {
			res.MissingFields = append(res.MissingFields, f.Key)
		}
		res.Checks = append(res.Checks, CheckView{
			Code: 80001, Level: "error", Blocking: true,
			Message: fmt.Sprintf("模板缺少必需列「%s」，导出会被拒绝，请先在 PG-70 补齐映射", missingRequiredLabels(miss)),
		})
	}
	if len(fr.Issues) > 0 {
		res.Checks = append(res.Checks, CheckView{
			Code: 80002, Level: "warning", Blocking: false,
			Message: fmt.Sprintf("有 %d 处数值列不是数字（如第 %d 行「%s」= %q），导出会被拒绝",
				len(fr.Issues)+fr.IssueMore, fr.Issues[0].Row, fr.Issues[0].Label, fr.Issues[0].Value),
		})
	}
	if fr.Total == 0 {
		res.Checks = append(res.Checks, CheckView{
			Code: 10001, Level: "warning",
			Message: "当前条件下没有任何数据：请检查储量版本、中段或期间筛选",
		})
	}
	if fr.Truncated {
		res.Checks = append(res.Checks, CheckView{
			Code: 10001, Level: "warning",
			Message: fmt.Sprintf("预览只显示前 %d 行（共 %d 行），导出会包含全部数据", len(fr.Rows), fr.Total),
		})
	}
	if mark != "" {
		res.Checks = append(res.Checks, CheckView{
			Code: 50006, Level: "warning",
			Message: WatermarkHint,
		})
	}
	return res, nil
}

// resolveTemplate 确定这次报表用哪个模板，并做数据源一致性校验。
func (s *Service) resolveTemplate(ctx context.Context, mineID int64, in PreviewRequest) (*RptTemplate, *dataSourceDef, *mappingSpec, error) {
	var tpl *RptTemplate
	if in.TemplateID > 0 {
		t, err := s.repo.GetTemplate(ctx, mineID, in.TemplateID)
		if err != nil {
			return nil, nil, nil, err
		}
		tpl = t
	} else {
		if strings.TrimSpace(in.DataSource) == "" {
			return nil, nil, nil, errs.New(errs.CodeBadParam,
				"请指定报表模板（templateId）或数据源（dataSource）")
		}
		if err := s.repo.EnsureDefaultTemplates(ctx, mineID); err != nil {
			return nil, nil, nil, err
		}
		t, err := s.repo.GetDefaultTemplate(ctx, mineID, in.DataSource)
		if err != nil {
			return nil, nil, nil, err
		}
		if t == nil {
			return nil, nil, nil, errs.New(errs.CodeTplMissingCol, fmt.Sprintf(
				"数据源「%s」还没有报表模板：请先到 PG-70 配一套", in.DataSource))
		}
		tpl = t
	}
	ds := dataSourceByCode(tpl.DataSource)
	if ds == nil {
		return nil, nil, nil, errs.New(errs.CodeTplMissingCol, fmt.Sprintf(
			"模板 #%d 的数据源「%s」不合法（可能经过旧版本软件创建）", tpl.ID, tpl.DataSource))
	}
	if in.DataSource != "" && in.DataSource != ds.Code {
		return nil, nil, nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
			"模板「%s」是「%s」的模板，不能用来出「%s」的报表：列映射的字段含义会全部错位",
			tpl.Name, ds.Label, in.DataSource))
	}
	mapping := map[string]string{}
	if len(tpl.Mapping) > 0 {
		if err := json.Unmarshal(tpl.Mapping, &mapping); err != nil {
			return nil, nil, nil, errs.New(errs.CodeTplMissingCol,
				"模板的列映射已损坏（不是合法 JSON 对象），请在 PG-70 重新保存一次")
		}
	}
	includeQuantityTrace(tpl, ds, mapping)
	spec, err := parseMapping(ds, mapping)
	if err != nil {
		return nil, nil, nil, errs.New(errs.CodeBadParam, "模板列映射有问题："+err.Error())
	}
	return tpl, ds, spec, nil
}

// headersOf 表头（按映射的列顺序取字段中文名）。
func headersOf(spec *mappingSpec) []string {
	out := make([]string, 0, len(spec.Cells))
	for _, c := range spec.Cells {
		out = append(out, c.Field.Label)
	}
	return out
}

// rowsOf 按映射的列顺序摊平数据行。
func rowsOf(spec *mappingSpec, rows []DataRow) [][]string {
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		line := make([]string, 0, len(spec.Cells))
		for _, c := range spec.Cells {
			line = append(line, r[c.Field.Key])
		}
		out = append(out, line)
	}
	return out
}

// footerText 页脚口径（BR-23：统一由 units.FooterText 生成）。
func (s *Service) footerText(ctx context.Context, mineID int64) (string, error) {
	uf, err := s.repo.GetUnitFooter(ctx, mineID)
	if err != nil {
		return "", err
	}
	if uf == nil || uf.GradeUnit == "" {
		// 没配单位方案：不能编一个"品位单位 g/t"出来——那是替客户决定口径。
		return "该矿山未配置单位换算方案，页脚口径缺失（请先在项目设置里补齐）", nil
	}
	f := units.Factor{
		GradeUnit: uf.GradeUnit, OreUnit: uf.OreUnit, MetalUnit: uf.MetalUnit,
		Factor: uf.Factor, IsOverride: uf.IsOverride, OverrideNote: uf.OverrideNote,
		TableVersion: uf.TableVersion,
	}
	return units.FooterText(uf.GradeUnit, uf.OreUnit, uf.MetalUnit, f, uf.TableVersion), nil
}

// watermarkOf 判断是否要打草稿水印（BR-14）。
//
// 判据是 res_reserve_version.status != published（设计 7.3.34 原文）。
// approved 也打：审批通过≠可以对外发，只有发布才是。
func (s *Service) watermarkOf(ctx context.Context, mineID int64, rvID *int64) (string, *ReserveVersionBrief, error) {
	if rvID == nil || *rvID <= 0 {
		return "", nil, nil
	}
	rv, err := s.repo.GetReserveVersion(ctx, mineID, *rvID)
	if err != nil {
		return "", nil, err
	}
	if rv.Status != "published" {
		return watermarkDraft, rv, nil
	}
	return "", rv, nil
}

// ===== 导出（API-155）=====

// ExportReport 提交导出任务（202）。
func (s *Service) ExportReport(ctx context.Context, mineID, userID int64, in ExportRequest) (*ExportAccepted, error) {
	if s.task == nil {
		return nil, errs.New(errs.CodeInternal, "任务服务未注入：导出必须异步执行")
	}
	tpl, ds, spec, err := s.resolveTemplate(ctx, mineID, in.PreviewRequest)
	if err != nil {
		return nil, err
	}
	// 缺列必须在提交阶段就拦：等任务跑完再报，用户白等一轮，还会怀疑是"导到一半失败"。
	if miss := ds.missingRequired(spec); len(miss) > 0 {
		return nil, errs.New(errs.CodeTplMissingCol, fmt.Sprintf(
			"模板缺少必需列「%s」，请补齐映射后再导出", missingRequiredLabels(miss)))
	}
	footer, err := s.footerText(ctx, mineID)
	if err != nil {
		return nil, err
	}
	mark, rv, err := s.watermarkOf(ctx, mineID, in.ReserveVersionID)
	if err != nil {
		return nil, err
	}

	// 版本快照：导出时锁定"这份文件是依据哪一版数据、哪个计算批次、哪个软件版本"。
	snap := map[string]any{
		"templateId": tpl.ID, "templateCode": tpl.Code, "templateVersion": tpl.Version,
		"dataSource": ds.Code, "softwareVersion": SoftwareVersion,
		"element": strings.TrimSpace(in.Element),
	}
	if rv != nil {
		snap["reserveVersion"] = rv.ID
		snap["reserveVersionCode"] = rv.Code
		snap["reserveVersionNo"] = rv.VersionNo
		snap["reserveVersionStatus"] = rv.Status
		snap["chainId"] = in.CalcChainID
	}
	snapJSON, _ := json.Marshal(snap)
	exportID, err := s.repo.CreateExport(ctx, mineID, userID, RptExport{
		ProjectID:        in.ProjectID,
		TemplateID:       tpl.ID,
		ReserveVersionID: in.ReserveVersionID,
		DataSource:       ds.Code,
		WithWatermark:    mark != "",
		FooterText:       &footer,
		VersionSnapshot:  snapJSON,
	})
	if err != nil {
		return nil, err
	}

	// nonce：前端每次导出传新值；缺省服务端生成。
	// 于是"连点两次导出"必然产生两个任务——设计 7.3.35 就是这么定的。
	nonce := strings.TrimSpace(in.Nonce)
	if nonce == "" {
		nonce = uuid.NewString()
	}
	params := map[string]any{
		"exportId":  exportID,
		"request":   in.PreviewRequest,
		"fileName":  in.FileName,
		"watermark": mark,
		"footer":    footer,
	}
	taskID, _, err := s.task.Submit(ctx, task.Submit{
		Type:      TypeOutputReport,
		Title:     fmt.Sprintf("出报表 %s", tpl.Name),
		Params:    params,
		ProjectID: in.ProjectID,
		// 见上：导出允许同参重复，nonce 让每次都是新任务。
		IdemExtra: fmt.Sprintf("report:%d:%s", tpl.ID, nonce),
	})
	if err != nil {
		return nil, err
	}
	return &ExportAccepted{TaskID: taskID, ExportID: exportID}, nil
}

// 报表导出任务的参数结构（提交与执行两处共用）。
type reportTaskParams struct {
	ExportID  int64          `json:"exportId"`
	Request   PreviewRequest `json:"request"`
	FileName  string         `json:"fileName"`
	Watermark string         `json:"watermark"`
	Footer    string         `json:"footer"`
}

// ExecuteExportReport 导出任务的实际执行（任务层调，与集成测试同一条路径）。
//
// 阶段文案按设计 7.3.35：取数 → 回填 → 汇总公式 → 水印 → 写 xlsx。
// 注意这里**重新取数**：从提交到执行之间数据可能变了，用提交时的快照反而会
// 让"我明明刚改过"变成一场无法解释的争论。版本快照记的是提交时的版本号，
// 万一版本被换掉，用户从 rpt_export 里能看到差异。
func (s *Service) ExecuteExportReport(ctx context.Context, mineID, userID int64, p reportTaskParams,
	progress func(percent int, stage string)) error {
	step := func(n int, stage string) {
		if progress != nil {
			progress(n, stage)
		}
	}
	step(10, "取数")
	tpl, ds, spec, err := s.resolveTemplate(ctx, mineID, p.Request)
	if err != nil {
		return err
	}
	if miss := ds.missingRequired(spec); len(miss) > 0 {
		return errs.New(errs.CodeTplMissingCol, fmt.Sprintf(
			"模板缺少必需列「%s」，请补齐映射后再导出", missingRequiredLabels(miss)))
	}
	fr, err := s.repo.Fetch(ctx, mineID, FetchQuery{
		DataSource:       ds.Code,
		ProjectID:        p.Request.ProjectID,
		ReserveVersionID: p.Request.ReserveVersionID,
		CalcChainID:      p.Request.CalcChainID,
		DatasetID:        p.Request.DatasetID,
		Element:          p.Request.Element,
		Filters:          p.Request.Filters,
		// 导出不截断：预览的 200 行上限是"看一眼"的需要，导出一张缺了后 19 行的表
		// 就是把事故写进文件。上限 2000 属预览；导出给 int 上限（fetch 内部再兜一次）。
		MaxRows: 1 << 20,
	})
	if err != nil {
		return err
	}

	step(40, "回填")
	headerVals, headerCells, err := s.headerValues(ctx, mineID, tpl, ds, fr)
	if err != nil {
		return err
	}
	var tplBytes []byte
	if tpl.FileID != nil && *tpl.FileID > 0 {
		tplBytes, err = s.readTemplateFile(ctx, mineID, *tpl.FileID)
		if err != nil {
			return err
		}
	}
	dims := []SummaryDimView{}
	if len(tpl.SummaryDims) > 0 {
		_ = json.Unmarshal(tpl.SummaryDims, &dims)
	}

	step(65, "汇总公式")
	raw, err := Render(RenderInput{
		Template: tpl, DataSource: ds, Mapping: spec, Rows: fr.Rows, Dims: dims,
		HeaderVals: headerVals, HeaderCells: headerCells,
		FooterText: p.Footer, Watermark: p.Watermark,
		TemplateXLSX: tplBytes, Issues: fr.Issues, IssueMore: fr.IssueMore,
	})
	if err != nil {
		return err
	}

	step(85, "写 xlsx")
	if s.files == nil {
		return errs.New(errs.CodeStorageUnavail, "文件服务未注入：无法保存报表产物")
	}
	name := strings.TrimSpace(p.FileName)
	if name == "" {
		name = fmt.Sprintf("%s_%s", tpl.Name, today())
	}
	name = strings.TrimSuffix(safeFileName(name), ".xlsx")
	f, err := s.files.SaveGenerated(ctx, mineID, userID, name, "xlsx",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		raw, "rpt_export", &p.ExportID)
	if err != nil {
		return errs.New(errs.CodeStorageUnavail, "保存报表文件失败："+err.Error()).Wrap(err)
	}
	if err := s.repo.SetExportFile(ctx, p.ExportID, f.ID); err != nil {
		return err
	}
	step(100, "完成")
	return nil
}

// headerValues 组装表头字段的落位值。
func (s *Service) headerValues(ctx context.Context, mineID int64, tpl *RptTemplate,
	ds *dataSourceDef, fr *FetchResult) (map[string]string, map[string]string, error) {
	cells := map[string]string{}
	if len(tpl.HeaderFields) > 0 {
		_ = json.Unmarshal(tpl.HeaderFields, &cells)
	}
	vals := map[string]string{
		"reportName": tpl.Name,
		"date":       today(),
		"footer":     "",
		"element":    fr.Element,
	}
	if f, err := s.footerText(ctx, mineID); err == nil {
		vals["footer"] = f
	}
	// 矿山名与坐标系：报表头部必须写清"谁的表、什么坐标"，这是现场对账的第一句话。
	var head struct {
		MineName string `gorm:"column:mine_name"`
		CrsName  string `gorm:"column:crs_name"`
	}
	err := s.repo.DB().WithContext(ctx).Raw(`
		SELECT m.name AS mine_name, COALESCE(c.name, '') AS crs_name
		FROM sys_mine m LEFT JOIN prj_crs c ON c.id = m.current_crs_id
		WHERE m.id = ?`, mineID).Scan(&head).Error
	if err != nil {
		return nil, nil, err
	}
	vals["mineName"] = head.MineName
	vals["crsName"] = head.CrsName
	// 版本标记：块段法/断面法报表带版本号，工程量与质量报表没有版本概念。
	vals["versionTag"] = ""
	_ = ds
	return vals, cells, nil
}

// readTemplateFile 读客户模板的 xlsx 字节。
func (s *Service) readTemplateFile(ctx context.Context, mineID, fileID int64) ([]byte, error) {
	if s.files == nil {
		return nil, errs.New(errs.CodeStorageUnavail, "文件服务未注入：无法读取报表模板")
	}
	f, err := s.files.Get(ctx, mineID, fileID)
	if err != nil {
		return nil, errs.New(errs.CodeTplMissingCol,
			fmt.Sprintf("模板文件 #%d 读不到（可能已被清理），请重新上传模板", fileID)).Wrap(err)
	}
	rc, err := s.files.Open(ctx, f)
	if err != nil {
		return nil, errs.New(errs.CodeStorageUnavail, "打开模板文件失败："+err.Error()).Wrap(err)
	}
	defer func() { _ = rc.Close() }()
	raw, err := io.ReadAll(rc)
	if err != nil {
		return nil, errs.New(errs.CodeStorageUnavail, "读取模板文件失败："+err.Error()).Wrap(err)
	}
	return raw, nil
}

// ===== 导出记录（API-156）=====

// GetExport 导出记录详情。
func (s *Service) GetExport(ctx context.Context, mineID, id int64) (*ExportView, error) {
	e, err := s.repo.GetExport(ctx, mineID, id)
	if err != nil {
		return nil, err
	}
	return s.exportView(ctx, mineID, e)
}

// ListExports 最近导出记录。
func (s *Service) ListExports(ctx context.Context, mineID int64, limit int) ([]ExportView, error) {
	rows, err := s.repo.ListExports(ctx, mineID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]ExportView, 0, len(rows))
	for i := range rows {
		v, err := s.exportView(ctx, mineID, &rows[i])
		if err != nil {
			continue
		}
		out = append(out, *v)
	}
	return out, nil
}

func (s *Service) exportView(ctx context.Context, mineID int64, e *RptExport) (*ExportView, error) {
	name := ""
	if t, err := s.repo.GetTemplate(ctx, mineID, e.TemplateID); err == nil {
		name = t.Name
	}
	snap := map[string]any{}
	if len(e.VersionSnapshot) > 0 {
		_ = json.Unmarshal(e.VersionSnapshot, &snap)
	}
	footer := ""
	if e.FooterText != nil {
		footer = *e.FooterText
	}
	view := &ExportView{
		ID: e.ID, TemplateID: e.TemplateID, TemplateName: name, DataSource: e.DataSource,
		FileID: e.FileID, WithWatermark: e.WithWatermark, FooterText: footer,
		VersionSnap: snap, ReserveVersion: e.ReserveVersionID,
		CreatedAt: e.CreatedAt.Format("2006-01-02 15:04"), CreatedBy: e.CreatedBy,
	}
	if e.FileID != nil {
		view.FileName = fmt.Sprintf("%s_%d.xlsx", name, e.ID)
	}
	return view, nil
}

// ReportFileName 给前端一个默认文件名（不含扩展名）。
func ReportFileName(tplName string) string {
	if strings.TrimSpace(tplName) == "" {
		return "报表_" + today()
	}
	return safeFileName(tplName + "_" + today())
}

// atoiOr 便捷解析（给 handler 用）。
func atoiOr(s string, def int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && n > 0 {
		return n
	}
	return def
}
