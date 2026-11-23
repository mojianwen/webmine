// import_service.go 批量支距导入（API-137，202 异步任务 survey.offset.batch）。
//
// 依据 SF-23：上传支距表 → 按分组切组 → 逐组成断面 → 闭合校验 → 汇总报告
// （成功 N / 失败 M，失败项可下载错误清单）。
//
// 为什么是异步：一条 2000 m 的巷道按 5 m 一组就是 400 组，每组都要沿导线插值 +
// 生成点列 + 落库。同步接口会在 200 组左右开始超时，前端还会以为"没提交成功"
// 而重复点，最后得到两套断面。
//
// 为什么"坏行跳过、好行入库"：现场一张表里混着几条巷道的数据很正常，
// 因为一行单位填错（左距写成负）就整批退回 400 行，用户只能一行行找。
// 但**校验必须整批先干跑完再落库**——边校验边写的话，后半个文件的系统性错误
// （比如整段左右距反了）会留下半批错误断面，比全批失败更难收拾。
package survey

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/platform/task"
)

// TypeOffsetBatch 批量支距导入的任务类型（设计 7.2.x 的幂等键同名）。
const TypeOffsetBatch = "survey.offset.batch"

// maxOffsetFileBytes 导入文件读取上限。5 万行 × 每行 60 字节 ≈ 3 MB，留 20 倍余量。
const maxOffsetFileBytes = 64 << 20

// ImportRequest 批量支距导入请求。
type ImportRequest struct {
	TraverseID  int64  `json:"traverseId"`
	FileID      int64  `json:"fileId"`
	SectionType string `json:"sectionType"` // 整批统一的断面类型；行内给了以行内为准
	GroupKey    string `json:"groupKey"`    // 覆盖分组键；空则用行内值
}

// ImportStart 导入受理结果。
type ImportStart struct {
	TaskID     int64 `json:"taskId"`
	TraverseID int64 `json:"traverseId"`
}

// ImportRowError 单行错误（前端可导出成"错误清单.csv"，用户照着改）。
type ImportRowError struct {
	Line    int    `json:"line"`    // 文件行号（含表头，1 起）
	Seq     int    `json:"seq"`     // 该行的站序（解析不出时为 0）
	Message string `json:"message"` // 用户可见原因
}

// ImportResult 批量导入结果。
type ImportResult struct {
	TraverseID int64            `json:"traverseId"`
	TotalRows  int              `json:"totalRows"`
	Success    int              `json:"success"`
	Failed     int              `json:"failed"`
	Errors     []ImportRowError `json:"errors"`
	Warnings   []string         `json:"warnings"`
}

// StartImport 受理批量导入（202）。
func (s *Service) StartImport(ctx context.Context, mineID, userID int64, in ImportRequest) (*ImportStart, error) {
	if in.TraverseID <= 0 {
		return nil, errs.New(errs.CodeBadParam, "traverseId 必填：支距必须挂在一条导线上")
	}
	if in.FileID <= 0 {
		return nil, errs.New(errs.CodeBadParam, "fileId 必填：请先上传支距表")
	}
	tv, err := s.repo.GetTraverse(ctx, mineID, in.TraverseID)
	if err != nil {
		return nil, notFound("导线")
	}
	if len(tv.GeomText) == 0 {
		return nil, errs.New(errs.CodeBadParam,
			"该导线还没有折线：请先补录测站，否则支距无法定位到三维空间")
	}
	if s.tasks == nil {
		return nil, errs.New(errs.CodeInternal, "任务服务未注入，无法受理批量导入")
	}
	// 断面类型在受理阶段就校验：跑了 400 行才发现"类型写错"是最气人的失败方式。
	if _, err := NormalizeSectionType(in.SectionType); err != nil {
		return nil, err
	}

	params := map[string]any{
		"traverseId":  in.TraverseID,
		"fileId":      in.FileID,
		"sectionType": in.SectionType,
		"groupKey":    in.GroupKey,
	}
	// 幂等键带文件 id：同一份文件重复提交不会产生第二套断面；
	// 用户改完文件重传会得到新 fileId，自然算新任务。
	id, _, err := s.tasks.Submit(ctx, task.Submit{
		Type:      TypeOffsetBatch,
		Title:     fmt.Sprintf("批量支距导入 %s", tv.Code),
		Params:    params,
		ProjectID: tv.ProjectID,
		IdemExtra: fmt.Sprintf("file:%d", in.FileID),
	})
	if err != nil {
		return nil, err
	}
	return &ImportStart{TaskID: id, TraverseID: in.TraverseID}, nil
}

// offsetTaskParams 任务参数（与 StartImport 写入的键一一对应）。
type offsetTaskParams struct {
	TraverseID  int64  `json:"traverseId"`
	FileID      int64  `json:"fileId"`
	SectionType string `json:"sectionType"`
	GroupKey    string `json:"groupKey"`
}

// ExecuteImport 执行批量导入（任务处理器与测试共用同一条路径）。
func (s *Service) ExecuteImport(ctx context.Context, mineID, userID int64, p offsetTaskParams,
	report func(percent int, stage string)) (*ImportResult, error) {

	if report == nil {
		report = func(int, string) {}
	}
	tv, err := s.repo.GetTraverse(ctx, mineID, p.TraverseID)
	if err != nil {
		return nil, notFound("导线")
	}
	pts, err := parseLineStringZ(tv.GeomText)
	if err != nil {
		return nil, err
	}

	report(5, "读取支距表")
	raw, err := s.readFile(ctx, mineID, p.FileID)
	if err != nil {
		return nil, err
	}

	report(15, "解析支距表")
	rows, perr := parseOffsetCSV(raw, s.cfg.MaxImportRows)
	if perr != nil {
		return nil, perr
	}
	if len(rows) == 0 {
		return nil, errs.New(errs.CodeImportParse, "支距表里没有数据行（只有表头？）")
	}

	report(30, "逐行校验")
	existing, err := s.repo.ListOffsets(ctx, mineID, p.TraverseID)
	if err != nil {
		return nil, err
	}

	res := &ImportResult{
		TraverseID: p.TraverseID,
		TotalRows:  len(rows),
		Errors:     []ImportRowError{},
		Warnings:   []string{},
	}
	// accepted 收集校验通过的行；simulated 是"已接受的行"，用来逐行累积步距单调校验——
	// 只跟数据库里已有的比是不够的：同一个文件里第 3 行小于第 2 行，两边都不在库里。
	accepted := make([]preparedRow, 0, len(rows))
	simulated := append([]OffsetRecord(nil), existing...)

	for _, r := range rows {
		if r.err != "" {
			res.Errors = append(res.Errors, ImportRowError{Line: r.line, Message: r.err})
			continue
		}
		in := r.req
		if err := normalizeOffset(&in); err != nil {
			res.Errors = append(res.Errors, ImportRowError{Line: r.line, Seq: in.StationSeq, Message: errMsg(err)})
			continue
		}
		// 整批默认类型：行内没写就用请求里的（列缺失时 SectionType 为空）。
		if strings.TrimSpace(r.req.SectionType) == "" && p.SectionType != "" {
			t, err := NormalizeSectionType(p.SectionType)
			if err != nil {
				return nil, err
			}
			in.SectionType = t
		}
		if strings.TrimSpace(p.GroupKey) != "" && in.GroupKey == nil {
			gk := strings.TrimSpace(p.GroupKey)
			in.GroupKey = &gk
		}
		if err := CheckOffsetDims(in); err != nil {
			res.Errors = append(res.Errors, ImportRowError{Line: r.line, Seq: in.StationSeq, Message: errMsg(err)})
			continue
		}
		if err := CheckStepOrder(simulated, in); err != nil {
			res.Errors = append(res.Errors, ImportRowError{Line: r.line, Seq: in.StationSeq, Message: errMsg(err)})
			continue
		}
		build, err := buildSectionForOffset(pts, in)
		if err != nil {
			res.Errors = append(res.Errors, ImportRowError{Line: r.line, Seq: in.StationSeq, Message: errMsg(err)})
			continue
		}
		accepted = append(accepted, preparedRow{line: r.line, in: in, build: build, traverseName: tv.TunnelName})
		// 累积进 simulated：后续行要和它比步距，也要占用站序。
		simulated = append(simulated, OffsetRecord{
			StationSeq: in.StationSeq, StepDist: in.StepDist,
		})
		if len(build.Warnings) > 0 {
			for _, w := range build.Warnings {
				res.Warnings = append(res.Warnings, fmt.Sprintf("第 %d 行：%s", r.line, w))
			}
		}
	}

	if len(accepted) == 0 {
		res.Failed = len(res.Errors)
		return res, nil
	}

	report(60, fmt.Sprintf("写入 %d 组断面", len(accepted)))
	denom := len(accepted)
	if denom == 0 {
		denom = 1
	}
	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for i, a := range accepted {
			off := &OffsetRecord{
				MineID: mineID, TraverseID: p.TraverseID,
				StationSeq: a.in.StationSeq, StepDist: roundTo(a.in.StepDist, dimScale),
				LeftDist: roundTo(a.in.LeftDist, dimScale), RightDist: roundTo(a.in.RightDist, dimScale),
				UpHeight: roundTo(a.in.UpHeight, dimScale), DownHeight: roundTo(a.in.DownHeight, dimScale),
				AdvanceMode: a.in.AdvanceMode, GroupKey: a.in.GroupKey,
			}
			if _, err := s.repo.InsertOffset(ctx, tx, off); err != nil {
				return fmt.Errorf("第 %d 行写入支距失败：%w", a.line, err)
			}
			sec := &TunnelSection{
				MineID: mineID, TraverseID: &p.TraverseID,
				SectionNo:    fmt.Sprintf("%s#%d", tv.Code, a.in.StationSeq),
				Station:      ptrFloat(roundTo(a.in.StepDist, dimScale)),
				SectionType:  a.in.SectionType,
				Params:       sectionParamsJSON(a.in, a.build, a.traverseName),
				Area:         ptrFloat(roundTo(a.build.Section.Area, areaScale)),
				Perimeter:    ptrFloat(roundTo(a.build.Section.Perimeter, areaScale)),
				CenterOffset: roundTo(-a.in.DownHeight, dimScale),
				SourceMode:   "offset", IsClosed: true, IsActual: true, CreatedBy: userID,
			}
			if _, err := s.repo.InsertSection(ctx, tx, sec, a.build.GeomWKT); err != nil {
				return fmt.Errorf("第 %d 行写入断面失败：%w", a.line, err)
			}
			if i%50 == 0 {
				report(60+i*35/denom, fmt.Sprintf("写入断面 %d/%d", i+1, len(accepted)))
			}
		}
		return nil
	})
	if err != nil {
		// 事务已回滚：已接受的也必须算失败，否则报告说"成功 380"而库里一行都没有。
		res.Success = 0
		res.Failed = res.TotalRows
		res.Errors = append(res.Errors, ImportRowError{Line: 0, Seq: 0, Message: err.Error()})
		return res, nil
	}

	res.Success = len(accepted)
	res.Failed = len(res.Errors)
	report(100, "完成")
	return res, nil
}

// preparedRow 已通过校验、待写入的一行。
type preparedRow struct {
	line         int
	in           OffsetRequest
	build        *sectionBuild
	traverseName string
}

// csvRow 解析出的一行原始数据（还没做业务校验）。
// err 非空表示这一行在**解析层**就失败了（缺列/非数字），不进入业务校验。
type csvRow struct {
	line int
	req  OffsetRequest
	err  string
}

// parseOffsetCSV 解析支距表。
//
// 列识别策略：首行若含任一已知列名则按表头映射，否则按**固定顺序**
// 站序,步距,左距,右距,上高,下高 读。两种都支持是必要的——现场导出的表
// 一半有表头一半没有，只支持一种会让另一批人每次先手改表。
func parseOffsetCSV(raw []byte, maxRows int) ([]csvRow, error) {
	text := strings.TrimPrefix(string(raw), "\ufeff")
	if strings.TrimSpace(text) == "" {
		return nil, errs.New(errs.CodeImportParse, "支距文件为空")
	}
	// 分隔符探测：CSV 用逗号，从 Excel 复制粘贴常是制表符。
	delim := ','
	if n := strings.Count(firstLine(text), "\t"); n >= 2 {
		delim = '\t'
	} else if n := strings.Count(firstLine(text), ";"); n >= 2 {
		delim = ';'
	}

	rd := csv.NewReader(strings.NewReader(text))
	rd.Comma = delim
	rd.FieldsPerRecord = -1 // 列数不一致交由下面逐行判断，标准库的报错不含列名信息
	rd.LazyQuotes = true

	header, err := rd.Read()
	if err == io.EOF {
		return nil, errs.New(errs.CodeImportParse, "支距文件为空")
	}
	if err != nil {
		return nil, errs.New(errs.CodeImportParse, "支距文件格式错误，无法按 CSV 解析").Wrap(err)
	}

	idx, hasHeader := mapOffsetHeader(header)
	rowNo := 1
	var out []csvRow
	if !hasHeader {
		// 首行其实是数据：标准库的 Read 已经把它当表头读走了，这里要补回来。
		// 早期版本漏了这一步，导致"无表头文件"永远少第一组支距——而少的第一组
		// 通常是起点断面，后面的步距又都合法，界面上完全看不出异常。
		idx = defaultOffsetIndex()
		if !isBlankRecord(header) {
			if maxRows > 0 && len(out) >= maxRows {
				return nil, errs.New(errs.CodeFileTooBig, fmt.Sprintf(
					"支距表超过单次导入上限 %d 行，请拆分后分批导入", maxRows))
			}
			req, perr := rowToOffset(header, idx)
			if perr != nil {
				out = append(out, csvRow{line: 1, err: perr.Error()})
			} else {
				out = append(out, csvRow{line: 1, req: req})
			}
		}
	}
	for {
		rec, err := rd.Read()
		if err == io.EOF {
			break
		}
		rowNo++
		if err != nil {
			return nil, errs.New(errs.CodeImportParse, fmt.Sprintf(
				"第 %d 行格式错误：%v", rowNo, err)).Wrap(err)
		}
		if isBlankRecord(rec) {
			continue
		}
		if maxRows > 0 && len(out) >= maxRows {
			return nil, errs.New(errs.CodeFileTooBig, fmt.Sprintf(
				"支距表超过单次导入上限 %d 行，请拆分后分批导入", maxRows))
		}
		req, perr := rowToOffset(rec, idx)
		if perr != nil {
			// 解析层面的错（缺列/非数字）也算"这一行失败"，不整批中断：
			// 一张 400 行的表因为一行少了右距就全表退回，用户会去手改 CSV 而不是修数据。
			out = append(out, csvRow{line: rowNo, err: perr.Error()})
			continue
		}
		out = append(out, csvRow{line: rowNo, req: req})
	}
	return out, nil
}

// 列名别名（现场表头五花八门，能对上就尽量对上）。
var offsetHeaderAliases = map[string][]string{
	"stationSeq":  {"站序", "序号", "测站序号", "seq", "stationseq", "station_seq", "no"},
	"stepDist":    {"步距", "桩号", "里程", "距离", "step", "stepdist", "step_dist", "chainage"},
	"leftDist":    {"左距", "左宽", "左", "left", "leftdist", "left_dist"},
	"rightDist":   {"右距", "右宽", "右", "right", "rightdist", "right_dist"},
	"upHeight":    {"上高", "顶高", "上", "up", "upheight", "up_height"},
	"downHeight":  {"下高", "底高", "下", "down", "downheight", "down_height"},
	"sectionType": {"断面类型", "类型", "断面", "type", "sectiontype", "section_type"},
	"groupKey":    {"分组", "巷道", "巷道名", "组", "group", "groupkey", "group_key"},
}

// mapOffsetHeader 识别表头。返回列下标；hasHeader=false 表示首行其实是数据。
func mapOffsetHeader(header []string) (map[string]int, bool) {
	idx := map[string]int{}
	for i, h := range header {
		key := strings.ToLower(strings.TrimSpace(h))
		for name, aliases := range offsetHeaderAliases {
			if _, exists := idx[name]; exists {
				continue
			}
			for _, a := range aliases {
				if key == a {
					idx[name] = i
					break
				}
			}
		}
	}
	// 至少要认出"站序"和"步距"才算表头；只认出"左/右"这种常见词会把数据行误判成表头。
	_, hasSeq := idx["stationSeq"]
	_, hasStep := idx["stepDist"]
	return idx, hasSeq && hasStep
}

// defaultOffsetIndex 无表头时的固定列序。
func defaultOffsetIndex() map[string]int {
	return map[string]int{
		"stationSeq": 0, "stepDist": 1, "leftDist": 2,
		"rightDist": 3, "upHeight": 4, "downHeight": 5,
	}
}

// rowToOffset 把一行字符串转成 OffsetRequest。
func rowToOffset(rec []string, idx map[string]int) (OffsetRequest, error) {
	get := func(name string) string {
		i, ok := idx[name]
		if !ok || i < 0 || i >= len(rec) {
			return ""
		}
		return strings.TrimSpace(rec[i])
	}
	num := func(name, label string, required bool) (float64, error) {
		s := get(name)
		if s == "" {
			if required {
				return 0, fmt.Errorf("缺少%s", label)
			}
			return 0, nil
		}
		v, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", ""), 64)
		if err != nil {
			return 0, fmt.Errorf("%s %q 不是数字", label, s)
		}
		return v, nil
	}

	var req OffsetRequest
	if s := get("stationSeq"); s != "" {
		v, err := strconv.Atoi(strings.TrimSuffix(s, ".0"))
		if err != nil {
			return req, fmt.Errorf("站序 %q 不是整数", s)
		}
		req.StationSeq = v
	}
	var err error
	if req.StepDist, err = num("stepDist", "步距", true); err != nil {
		return req, err
	}
	if req.LeftDist, err = num("leftDist", "左距", true); err != nil {
		return req, err
	}
	if req.RightDist, err = num("rightDist", "右距", true); err != nil {
		return req, err
	}
	if req.UpHeight, err = num("upHeight", "上高", true); err != nil {
		return req, err
	}
	if req.DownHeight, err = num("downHeight", "下高", true); err != nil {
		return req, err
	}
	req.SectionType = get("sectionType")
	if g := get("groupKey"); g != "" {
		req.GroupKey = &g
	}
	return req, nil
}

// readFile 读取已上传文件（带大小上限）。
func (s *Service) readFile(ctx context.Context, mineID, fileID int64) ([]byte, error) {
	if s.files == nil {
		return nil, errs.New(errs.CodeInternal, "文件服务未注入，无法读取导入文件")
	}
	f, err := s.files.Get(ctx, mineID, fileID)
	if err != nil {
		return nil, notFound("导入文件")
	}
	rc, err := s.files.Open(ctx, f)
	if err != nil {
		return nil, errs.New(errs.CodeStorageUnavail, "读取导入文件失败").Wrap(err)
	}
	defer rc.Close()
	buf, err := io.ReadAll(io.LimitReader(rc, maxOffsetFileBytes+1))
	if err != nil {
		return nil, errs.New(errs.CodeStorageUnavail, "读取导入文件失败").Wrap(err)
	}
	if len(buf) > maxOffsetFileBytes {
		return nil, errs.New(errs.CodeFileTooBig, fmt.Sprintf(
			"支距文件超过 %d MB，请拆分后分批导入", maxOffsetFileBytes>>20))
	}
	return buf, nil
}

// 小工具

// firstLine 取首行（分隔符探测用）。
func firstLine(s string) string {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return s[:i]
	}
	return s
}

// isBlankRecord 判断整行为空（尾部空行在 Excel 导出里极常见）。
func isBlankRecord(rec []string) bool {
	for _, c := range rec {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

// errMsg 取用户可见的错误文案（业务错误给 Msg，其余给 Error()）。
func errMsg(err error) string {
	var e *errs.Error
	if errors.As(err, &e) {
		return e.Msg
	}
	return err.Error()
}
