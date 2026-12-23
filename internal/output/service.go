// service.go 报表出图模块的服务层：图框、出图准备、预览、DXF 导出。
//
// 三个"为什么这么做"（其余口径见包注释与 assemble.go）：
//  1. **prepare 同步、export 异步**。设计 7.3.32/7.3.33 就是分的两步：prepare 只算
//     统计与体检（毫秒级），用户要立刻看到"这张图多少要素、缺什么"；写 DXF 可能几十万
//     实体，必须走任务中心，否则一个请求把 HTTP 线程占死。
//  2. **体检在 prepare 就拦**（EX-44）。等导出才报"体检没过"，用户已经等了十几秒，
//     还白占一个 worker。
//  3. **图号走 prj_code_rule 的 drawing_no 规则**。0010 里种的模板是 "{level}-{seq}"
//     （中段号-流水号），正是设计要的形态；规则没配时降级成同一套模板 + 当日计数，
//     否则新矿第一次出图就卡在"编号规则未配置"。
package output

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/platform/file"
	"github.com/daoyuntech/webmine/internal/platform/task"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// Config 出图配置。
type Config struct {
	// MaxDrawMS 单张图生成上限（设计 10.x：单张 A1 ≤ 30 s）。
	MaxDrawMS int
}

// DefaultMaxDrawMS 默认 30 s。
const DefaultMaxDrawMS = 30000

// Service 出图服务。
type Service struct {
	repo  *Repo
	files *file.Service
	task  *task.Service
	cfg   Config
}

// NewService 建服务。
func NewService(r *Repo) *Service {
	return &Service{repo: r, cfg: Config{MaxDrawMS: DefaultMaxDrawMS}}
}

// WithFiles 注入文件服务（写 DXF 产物必需）。
func (s *Service) WithFiles(f *file.Service) *Service { s.files = f; return s }

// WithTask 注入任务服务（导出走异步）。
func (s *Service) WithTask(t *task.Service) *Service { s.task = t; return s }

// WithConfig 注入配置。
func (s *Service) WithConfig(c Config) *Service {
	if c.MaxDrawMS > 0 {
		s.cfg.MaxDrawMS = c.MaxDrawMS
	}
	return s
}

// ===== 图框（API-147 / API-148）=====

// ListFrames 图框列表。
//
// 顺手补默认图框：新矿一条图框都没有时，用户打开 PG-65 只能看到空下拉框，
// 会以为功能没做完（EnsureDefaultFrames 靠唯一索引幂等）。
func (s *Service) ListFrames(ctx context.Context, mineID int64) ([]FrameView, error) {
	if err := s.repo.EnsureDefaultFrames(ctx, mineID); err != nil {
		return nil, err
	}
	rows, err := s.repo.ListFrames(ctx, mineID)
	if err != nil {
		return nil, err
	}
	out := make([]FrameView, 0, len(rows))
	for i := range rows {
		v, err := frameView(&rows[i])
		if err != nil {
			// 单个图框的图幅非法不该让整张列表失败：降级成一个"没有可用图签"的条目，
			// 用户仍能在下拉里看到它并改掉，而不是整个页面报错。
			v = FrameView{ID: rows[i].ID, Code: rows[i].Code, Name: rows[i].Name,
				PaperSize: rows[i].PaperSize, ScaleDenom: rows[i].ScaleDenom,
				IsDefault: rows[i].IsDefault, TitleBlockFields: []string{}, MissingFields: []string{}}
		}
		out = append(out, v)
	}
	return out, nil
}

// CreateFrame 新建图框（API-148）。
func (s *Service) CreateFrame(ctx context.Context, mineID, userID int64, in FrameInput) (*FrameView, error) {
	in.Code = strings.TrimSpace(in.Code)
	in.Name = strings.TrimSpace(in.Name)
	if in.Code == "" {
		return nil, errs.New(errs.CodeBadParam,
			"图框编码不能为空（写进图签与文件名，建议用 A1-2000 这种）")
	}
	if len([]rune(in.Code)) > 32 {
		return nil, errs.New(errs.CodeBadParam, "图框编码不能超过 32 个字符")
	}
	if in.Name == "" {
		in.Name = in.Code
	}
	if in.PaperSize == "" {
		in.PaperSize = "A1"
	}
	if _, _, err := paperDims(in.PaperSize, in.FrameConfig); err != nil {
		return nil, err
	}
	if in.ScaleDenom <= 0 || in.ScaleDenom > 20000 {
		return nil, errs.New(errs.CodeFrameUnsupported, fmt.Sprintf(
			"比例分母 %d 应在 1~20000 之间（1:2000 填 2000）", in.ScaleDenom))
	}
	// 图签锚点：给了就必须给全九项。半套锚点画出来的图签是错位的，
	// 而这种图打印出来才发现，代价比一次 80001 大得多。
	if len(in.TitleBlock) > 0 {
		raw, _ := json.Marshal(in.TitleBlock)
		tb := parseTitleBlock(raw)
		if miss := missingTitleAnchors(tb); len(miss) > 0 {
			return nil, errs.New(errs.CodeTplMissingCol, fmt.Sprintf(
				"图签字段映射缺 %d 项（%s）：九项必须齐全，或者不填（用默认九宫格版式）",
				len(miss), strings.Join(miss, "、")))
		}
		for k := range tb {
			if !titleKeySet[k] {
				return nil, errs.New(errs.CodeTplMissingCol, fmt.Sprintf(
					"图签字段 %q 不是九项之一（可用：%s）", k, titleKeysJoined()))
			}
		}
	}
	f, err := s.repo.CreateFrame(ctx, mineID, userID, in)
	if err != nil {
		return nil, err
	}
	v, err := frameView(f)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func titleKeysJoined() string {
	ks := make([]string, 0, len(titleKeys))
	for _, k := range titleKeys {
		ks = append(ks, k.Key)
	}
	return strings.Join(ks, "、")
}

func frameView(f *Frame) (FrameView, error) {
	cfg := parseFrameConfig(f.FrameConfig)
	w, h, err := paperDims(f.PaperSize, cfg)
	if err != nil {
		return FrameView{}, err
	}
	margin := 25.0
	if v, ok := numOpt(cfg, "margin"); ok && v > 0 {
		margin = v
	}
	spacing := 100.0
	if v, ok := numOpt(cfg, "coordNetSpacing"); ok && v > 0 {
		spacing = v
	}
	tb := parseTitleBlock(f.TitleBlock)
	have := make([]string, 0, len(titleKeys))
	miss := make([]string, 0, len(titleKeys))
	if len(tb) == 0 {
		// 空锚点 = 默认九宫格版式，九项齐全（版式由程序画）。
		for _, k := range titleKeys {
			have = append(have, k.Key)
		}
	} else {
		for _, k := range titleKeys {
			if _, ok := tb[k.Key]; ok {
				have = append(have, k.Key)
			} else {
				miss = append(miss, k.Key)
			}
		}
	}
	return FrameView{
		ID: f.ID, Code: f.Code, Name: f.Name, PaperSize: f.PaperSize,
		PaperW: w, PaperH: h, ScaleDenom: f.ScaleDenom, IsDefault: f.IsDefault, FileID: f.FileID,
		Margin: margin, CoordNetSpacing: spacing,
		TitleBlockFields: have, MissingFields: miss,
	}, nil
}

// ===== 出图准备（API-149）=====

// Prepare 出图准备：体检 + 要素统计 + 图签装配，落 drw_drawing(draft)。
func (s *Service) Prepare(ctx context.Context, mineID, userID int64, in PrepareRequest) (*PrepareResult, error) {
	if err := normalizePrepare(&in); err != nil {
		return nil, err
	}
	frame, err := s.repo.GetFrame(ctx, mineID, in.FrameID)
	if err != nil {
		return nil, err
	}
	en, err := s.loadEnrich(ctx, mineID, in)
	if err != nil {
		return nil, err
	}
	geo, err := s.loadGeometry(ctx, mineID, in)
	if err != nil {
		return nil, err
	}
	layers, err := s.resolveLayers(ctx, mineID, in)
	if err != nil {
		return nil, err
	}
	checks, err := s.br17Checks(ctx, mineID)
	if err != nil {
		return nil, err
	}

	sh, err := buildSheet(assembleInput{
		In: in, Frame: frame, Enrich: en, Geo: geo, Layers: layers, ExtraChecks: checks,
	})
	if err != nil {
		return nil, err
	}

	// 图签缺值：九项里任何一项空着都拦住（设计 6.9.1：缺项在预览前报，不等到落盘）。
	//
	// 图号例外：它此刻还没生成（号要从 prj_code_rule 取，取早了会给失败的请求留下
	// 号段空洞）。先跳过它，拿到号后再回填并复核——漏这一步会让**每一次** prepare
	// 都报"图签缺少图号"，功能等于完全不可用。
	if miss := missingTitleValuesExcept(sh.TitleBlock, "drawingNo"); len(miss) > 0 {
		return nil, errs.New(errs.CodeTplMissingCol, fmt.Sprintf(
			"图签缺少内容：%s。图签九项是图纸的法定标识，缺任何一项都不能出图",
			strings.Join(miss, "、")))
	}
	// BR-17：错误级体检问题阻断（EX-44）。detail 带上清单，前端直接列出待处理项。
	if n := blockingCount(sh.Checks); n > 0 {
		e := errs.New(errs.CodeExportNotPass, fmt.Sprintf(
			"出图前体检未通过：%d 项错误级问题，已阻止出图", n))
		e.Details = map[string]any{"checks": sh.Checks, "errorCount": n}
		return nil, e
	}

	stats := statsWithTotal(sh.Stats)
	statsJSON, _ := json.Marshal(stats)
	elemsJSON, _ := json.Marshal(in.Elements)

	code := strings.TrimSpace(in.Code)
	var draftID int64
	for attempt := 0; attempt < 3; attempt++ {
		if code == "" {
			code, err = s.nextCode(ctx, mineID, en)
			if err != nil {
				return nil, err
			}
		}
		// 图号回填进图签快照再序列化 params：params 里的图签是这张图的"法定内容"，
		// 导出时直接用它，不留空。
		sh.TitleBlock = setTitleValue(sh.TitleBlock, "drawingNo", code)
		// params 存全量：预览与导出要一模一样地复现这张图，而"当时的比例/中段/图名/图签"
		// 都在这里，光有 elements 不够。图签尤其要存快照——重算会用到"现在的"矿山名。
		paramsJSON, _ := json.Marshal(map[string]any{
			"scaleDenom": sh.ScaleDenom,
			"margin":     sh.Margin,
			"window":     sh.Win,
			"titleBlock": sh.TitleBlock,
			"frameLabel": sh.FrameLabel,
			"drawer":     in.Drawer,
			"checker":    in.Checker,
			"name":       in.Name,
		})
		draftID, err = s.repo.InsertDraft(ctx, mineID, userID, &Drawing{
			ProjectID: in.ProjectID, FrameID: frame.ID, LayerMapID: in.LayerMapID,
			Code: code, Name: in.Name, LevelID: in.LevelID,
			Elements: elemsJSON, Params: paramsJSON, EntityStats: statsJSON,
		})
		if err == nil {
			break
		}
		// 撞唯一索引：换个号再试。不把 23505 抛给前端——报错里只有索引名，
		// 用户不知道该改什么；并发出图撞号是正常现象，重试即可。
		// 但用户手工指定的图号撞了就是真冲突，必须让他知道。
		if !isDupKey(err) || strings.TrimSpace(in.Code) != "" {
			return nil, err
		}
		code = ""
	}
	if draftID == 0 {
		return nil, errs.New(errs.CodeStateConflict,
			"图号连续撞号（同一中段的流水号被并发占满）：请稍后重试，或手工指定图号")
	}
	in.Code = code

	fv, err := frameView(frame)
	if err != nil {
		return nil, err
	}
	return &PrepareResult{
		DrawingID:   draftID,
		Code:        code,
		Status:      "draft",
		EntityStats: stats,
		Checks:      sh.Checks,
		// 粗估：让用户知道"点一下要等多久"，也给 30 s 指标一个内部参照。
		EstimatedSeconds: estimateSeconds(stats["total"], len(sh.Layers)),
		Frame:            fv,
		TitleBlock:       sh.TitleBlock,
		Window:           sh.Win,
		Warnings:         sh.Warnings,
	}, nil
}

// normalizePrepare 入参规范化与区间校验。
func normalizePrepare(in *PrepareRequest) error {
	if in.FrameID <= 0 {
		return errs.New(errs.CodeBadParam, "请先选择图框模板（PG-65 最上面那一项）")
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return errs.New(errs.CodeBadParam, "图名不能为空：它要进图签，也是图纸的检索名")
	}
	if len([]rune(in.Name)) > 128 {
		return errs.New(errs.CodeBadParam, "图名不能超过 128 个字符")
	}
	if len(in.Elements) == 0 {
		return errs.New(errs.CodeBadParam, "要素清单为空：请至少勾选一类要素")
	}
	seen := map[string]bool{}
	for i := range in.Elements {
		e := &in.Elements[i]
		e.Type = strings.TrimSpace(e.Type)
		if e.Source == "" {
			e.Source = "project"
		}
		if !validElementType(e.Type) {
			return errs.New(errs.CodeBadParam, fmt.Sprintf(
				"第 %d 个要素的类型 %q 不支持（可用：%s）", i+1, e.Type,
				strings.Join(append(append([]string{}, mainTypes...), elGrid, elLegend, elTitle), "、")))
		}
		// 同一类型只能出现一次（注记除外）：重复会把同一批几何画两遍，统计也跟着翻倍。
		if seen[e.Type] && e.Type != elText {
			return errs.New(errs.CodeBadParam, fmt.Sprintf(
				"要素类型 %q 重复：每类要素只能出现一次（注记可以多条）", e.Type))
		}
		seen[e.Type] = true
	}
	if in.ScaleDenom < 0 || in.ScaleDenom > 20000 {
		return errs.New(errs.CodeFrameUnsupported, fmt.Sprintf(
			"比例分母 %d 不合理：请填 500 / 1000 / 2000 这类整数", in.ScaleDenom))
	}
	in.Drawer = strings.TrimSpace(in.Drawer)
	in.Checker = strings.TrimSpace(in.Checker)
	in.Code = strings.TrimSpace(in.Code)
	return nil
}

func validElementType(t string) bool {
	switch t {
	case elTraverse, elSection, elGrade, elPoint, elDrillhole, elBlock,
		elText, elLegend, elGrid, elTitle:
		return true
	}
	return false
}

// loadEnrich 取图签需要的库内名称。
func (s *Service) loadEnrich(ctx context.Context, mineID int64, in PrepareRequest) (enrich, error) {
	var en enrich
	db := s.repo.DB()
	if err := db.WithContext(ctx).Raw(
		`SELECT name FROM sys_mine WHERE id = ?`, mineID).Row().Scan(&en.MineName); err != nil {
		en.MineName = ""
	}
	// 中段名 + 代号：图号模板 {level}-{seq} 用的是代号，图签上要的是名称。
	if in.LevelID != nil {
		var n, code string
		if err := db.WithContext(ctx).Raw(
			`SELECT name, code FROM prj_level WHERE mine_id = ? AND id = ? AND deleted_at IS NULL`,
			mineID, *in.LevelID).Row().Scan(&n, &code); err == nil {
			en.LevelName = n
			en.LevelCode = code
		}
	}
	// 坐标系：矿山当前坐标系（缺了这张图没法判读，所以它是九项里的硬项）。
	if err := db.WithContext(ctx).Raw(`
		SELECT c.name FROM sys_mine m JOIN prj_crs c ON c.id = m.current_crs_id
		WHERE m.id = ? AND c.deleted_at IS NULL`, mineID).Row().Scan(&en.CRSName); err != nil {
		// 矿山没配当前坐标系时退而取"任一 is_current 的坐标系"，再不行留空（→80001）。
		if e2 := db.WithContext(ctx).Raw(`
			SELECT name FROM prj_crs WHERE mine_id = ? AND is_current AND deleted_at IS NULL
			ORDER BY id LIMIT 1`, mineID).Row().Scan(&en.CRSName); e2 != nil {
			en.CRSName = ""
		}
	}
	return en, nil
}

// resolveLayers 把要素类型解析成图层属性。
//
// 只有"元素显式给了 layerId"才查库：现场常有"把腰线画到巷道层"的图面要求，
// 显式指定必须生效。没指定就用内置默认，保证新矿第一次出图也有规范的图层。
func (s *Service) resolveLayers(ctx context.Context, mineID int64, in PrepareRequest) (map[string]layerSpec, error) {
	want := map[int64]bool{}
	for _, e := range in.Elements {
		if e.LayerID != nil && *e.LayerID > 0 {
			want[*e.LayerID] = true
		}
	}
	out := map[string]layerSpec{}
	if len(want) == 0 {
		return out, nil
	}
	ids := make([]int64, 0, len(want))
	for id := range want {
		ids = append(ids, id)
	}
	rows := []struct {
		ID       int64
		Code     string
		Name     string
		RGB      int
		LineType string
		InLegend bool
	}{}
	// id IN (?) 让 gorm 自己展开：传 []int64 给 ANY(?) 会报
	// "unable to encode ... _int8 (OID 1016)"，加 ::bigint[] 也没用（M5-6 踩过）。
	if err := s.repo.DB().WithContext(ctx).Raw(`
		SELECT id, layer_code AS code, layer_name AS name, color_rgb AS rgb,
			line_type, in_legend
		FROM prj_layer WHERE mine_id = ? AND deleted_at IS NULL AND id IN (?)`,
		mineID, ids).Scan(&rows).Error; err != nil {
		return nil, err
	}
	dict := map[int64]layerSpec{}
	for _, r := range rows {
		dict[r.ID] = layerSpec{
			Code: r.Code, Name: r.Name, ColorRGB: r.RGB,
			LineType: r.LineType, InLegend: r.InLegend,
		}
	}
	for _, e := range in.Elements {
		if e.LayerID == nil || *e.LayerID <= 0 {
			continue
		}
		if sp, ok := dict[*e.LayerID]; ok {
			out[e.Type] = sp
		}
	}
	return out, nil
}

// br17Checks BR-17 体检闸门：存在未处理的错误级问题就阻断出图。
//
// 取全矿所有未忽略的 error 级问题、不筛批次：体检批次只是"某次检查的记录"，
// 用户关心的是"现在还有没有不该出的图"。
func (s *Service) br17Checks(ctx context.Context, mineID int64) ([]CheckView, error) {
	var n int64
	if err := s.repo.DB().WithContext(ctx).Raw(`
		SELECT count(*) FROM geo_check_issue
		WHERE mine_id = ? AND level = 'error' AND NOT is_ignored`, mineID).Scan(&n).Error; err != nil {
		return nil, err
	}
	out := make([]CheckView, 0, 2)
	if n > 0 {
		out = append(out, CheckView{
			Code: errs.CodeExportNotPass, Level: "error", Blocking: true,
			Message: fmt.Sprintf("数据体检有 %d 项错误级问题未处理（BR-17）：处理后才能出图", n),
		})
	}
	// 断面未闭合是常见但可接受的：照实际几何画，提示核对（设计 7.3.32 的示例就是这条）。
	var unclosed int64
	if err := s.repo.DB().WithContext(ctx).Raw(`
		SELECT count(*) FROM sur_tunnel_section
		WHERE mine_id = ? AND deleted_at IS NULL AND NOT is_closed`, mineID).Scan(&unclosed).Error; err != nil {
		return nil, err
	}
	if unclosed > 0 {
		out = append(out, CheckView{
			Code: errs.CodeExportNotPass, Level: "warning", Blocking: false,
			Message: fmt.Sprintf("有 %d 个巷道断面未闭合，出图按实际几何绘制，请核对是否需要补闭合", unclosed),
		})
	}
	return out, nil
}

// missingTitleValues 九项里值为空的（中文标签，便于直接拼进提示）。
func missingTitleValues(tf []TitleFieldView) []string {
	return missingTitleValuesExcept(tf)
}

// missingTitleValuesExcept 同上，但跳过指定键（准备阶段要跳过还没生成的图号）。
func missingTitleValuesExcept(tf []TitleFieldView, except ...string) []string {
	skip := make(map[string]bool, len(except))
	for _, k := range except {
		skip[k] = true
	}
	out := make([]string, 0, len(tf))
	for _, f := range tf {
		if f.Missing && !skip[f.Key] {
			out = append(out, f.Label)
		}
	}
	return out
}

// setTitleValue 回填一项图签的值（返回新切片，不改入参：调用方可能还在用旧值）。
func setTitleValue(tf []TitleFieldView, key, val string) []TitleFieldView {
	out := make([]TitleFieldView, len(tf))
	copy(out, tf)
	for i := range out {
		if out[i].Key == key {
			out[i].Value = val
			out[i].Missing = val == ""
		}
	}
	return out
}

// blockingCount 阻断性问题的条数。
func blockingCount(cs []CheckView) int {
	n := 0
	for _, c := range cs {
		if c.Blocking {
			n++
		}
	}
	return n
}

// statsWithTotal 补 total（主图要素之和，不含坐标网/图例/图签）。
func statsWithTotal(m map[string]int) map[string]int {
	out := make(map[string]int, len(m)+1)
	total := 0
	for k, v := range m {
		out[k] = v
		total += v
	}
	out["total"] = total
	return out
}

// estimateSeconds 粗估耗时（800 实体/秒 + 每层 0.2 s 固定开销）。
func estimateSeconds(total, layers int) int {
	sec := float64(total)/800.0 + float64(layers)*0.2
	if sec < 1 {
		return 1
	}
	return int(sec + 0.999)
}

// isDupKey 判断是否唯一键冲突（23505）。
func isDupKey(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "23505") || strings.Contains(msg, "duplicate key")
}

// nextCode 按 prj_code_rule 的 drawing_no 规则生成图号。
//
// 用 UPDATE ... RETURNING 取号：读-加-写会被并发插队，两个请求拿到同一个号，
// 唯一索引只挡住其中一个，另一个用户看到的是"莫名其妙的图号重复"。
func (s *Service) nextCode(ctx context.Context, mineID int64, en enrich) (string, error) {
	var tpl string
	var width int
	var seq int64
	row := s.repo.DB().WithContext(ctx).Raw(`
		UPDATE prj_code_rule SET current_seq = current_seq + 1, updated_at = now()
		WHERE mine_id = ? AND rule_type = 'drawing_no' AND deleted_at IS NULL
		RETURNING template, seq_width, current_seq`, mineID).Row()
	if err := row.Scan(&tpl, &width, &seq); err != nil {
		// 没配规则：降级成 "{level}-{seq}"，流水号取当天已有图数 + 1。
		tpl, width = "{level}-{seq}", 3
		var n int64
		if e := s.repo.DB().WithContext(ctx).Raw(`
			SELECT count(*) FROM drw_drawing
			WHERE mine_id = ? AND deleted_at IS NULL AND created_at >= date_trunc('day', now())`,
			mineID).Scan(&n).Error; e != nil {
			return "", e
		}
		seq = n + 1
	}
	level := en.LevelCode
	if level == "" {
		level = "00"
	}
	vars := map[string]string{
		"level": level,
		"year":  fmt.Sprintf("%d", nowFn().Year()),
		"type":  "DRW",
	}
	code, warns, err := calc.RenderCode(tpl, seq, width, vars)
	if err != nil {
		return "", errs.New(errs.CodeBadParam,
			fmt.Sprintf("图号规则 %q 渲染失败：%v（请到项目设置核对该规则）", tpl, err)).Wrap(err)
	}
	if len(warns) > 0 {
		// 流水号超出位数只是"号变长了"，不该阻断出图；把提示带到下游由 prepare 汇总。
		_ = warns
	}
	// 列宽 64：规则可能被配得很长，截断比 22001 好——报错里看不见"宽度"二字。
	if r := []rune(code); len(r) > 64 {
		code = string(r[:64])
	}
	return code, nil
}

// ===== 图纸记录与预览（API-151 + preview）=====

// GetDrawing 图纸记录。
func (s *Service) GetDrawing(ctx context.Context, mineID, id int64) (*DrawingView, error) {
	d, err := s.repo.GetDrawing(ctx, mineID, id)
	if err != nil {
		return nil, err
	}
	v := drawingView(d)
	// 图签快照取落库时的 params，**不重算**：重算会用"现在的"矿山名/坐标系，
	// 而库里这张图是当时出的——图签内容必须与 DXF 里的一致。
	var p struct {
		TitleBlock []TitleFieldView `json:"titleBlock"`
	}
	if len(d.Params) > 0 {
		_ = json.Unmarshal(d.Params, &p)
	}
	if p.TitleBlock != nil {
		v.TitleBlock = p.TitleBlock
	}
	return v, nil
}

// ListDrawings 最近图纸。
func (s *Service) ListDrawings(ctx context.Context, mineID int64, limit int) ([]DrawingView, error) {
	rows, err := s.repo.ListDrawings(ctx, mineID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]DrawingView, 0, len(rows))
	for i := range rows {
		out = append(out, *drawingView(&rows[i]))
	}
	return out, nil
}

func drawingView(d *Drawing) *DrawingView {
	stats := map[string]int{}
	if len(d.EntityStats) > 0 {
		_ = json.Unmarshal(d.EntityStats, &stats)
	}
	elems := []ElementInput{}
	if len(d.Elements) > 0 {
		_ = json.Unmarshal(d.Elements, &elems)
	}
	v := &DrawingView{
		ID: d.ID, Code: d.Code, Name: d.Name, Status: d.Status,
		ProjectID: d.ProjectID, FrameID: d.FrameID, LevelID: d.LevelID, FileID: d.FileID,
		EntityStats: stats, Elements: elems, CreatedAt: d.CreatedAt.Format(time.RFC3339),
		Version: d.Version,
	}
	if d.DurationMS != nil {
		v.DurationMS = *d.DurationMS
	}
	if d.GeneratedAt != nil {
		g := d.GeneratedAt.Format(time.RFC3339)
		v.GeneratedAt = &g
	}
	return v
}

// Preview 图纸预览（GET /output/drawings/{id}/preview）。
//
// 重算而非直接读库里的统计：库里的 entity_stats 是准备时的快照，而预览要画的是
// **现在**的几何（用户可能刚补了两个测站）。重算后把两份数一起看，数量不一致就
// 明确告警——"统计与预览一致"这条要求靠对比来保证，而不是靠信任。
func (s *Service) Preview(ctx context.Context, mineID, id int64) (*PreviewResult, error) {
	d, err := s.repo.GetDrawing(ctx, mineID, id)
	if err != nil {
		return nil, err
	}
	in, err := s.rebuildRequest(ctx, d)
	if err != nil {
		return nil, err
	}
	frame, err := s.repo.GetFrame(ctx, mineID, d.FrameID)
	if err != nil {
		return nil, err
	}
	en, err := s.loadEnrich(ctx, mineID, in)
	if err != nil {
		return nil, err
	}
	geo, err := s.loadGeometry(ctx, mineID, in)
	if err != nil {
		return nil, err
	}
	layers, err := s.resolveLayers(ctx, mineID, in)
	if err != nil {
		return nil, err
	}
	checks, err := s.br17Checks(ctx, mineID)
	if err != nil {
		return nil, err
	}
	sh, err := buildSheet(assembleInput{
		In: in, Frame: frame, Enrich: en, Geo: geo, Layers: layers, ExtraChecks: checks,
	})
	if err != nil {
		return nil, err
	}
	// 图签以落库快照为准（与 GetDrawing / 导出保持三处一致）。
	if p := d.titleSnapshot(); p != nil {
		sh.TitleBlock = p
	}
	stats := statsWithTotal(sh.Stats)
	warns := append([]string{}, sh.Warnings...)
	if old := drawingStats(d); old["total"] > 0 && old["total"] != stats["total"] {
		warns = append(warns, fmt.Sprintf(
			"要素数量已变化：准备时 %d 个、现在 %d 个（数据在此期间被改过，导出按现在的数据出图）",
			old["total"], stats["total"]))
	}
	res := &PreviewResult{
		DrawingID: d.ID, Code: d.Code, Name: d.Name, Status: d.Status,
		PaperW: sh.PaperW, PaperH: sh.PaperH, Margin: sh.Margin, ScaleDenom: sh.ScaleDenom,
		Window: sh.Win, Layers: toPreview(sh), Stats: stats, Checks: sh.Checks,
		TitleBlock: sh.TitleBlock, FileID: d.FileID, Warnings: warns,
	}
	if d.DurationMS != nil {
		res.DurationMS = *d.DurationMS
	}
	return res, nil
}

// drawingParams 落库的 params 结构。
type drawingParams struct {
	ScaleDenom float64          `json:"scaleDenom"`
	Margin     float64          `json:"margin"`
	Window     WorldRect        `json:"window"`
	TitleBlock []TitleFieldView `json:"titleBlock"`
	FrameLabel string           `json:"frameLabel"`
	Drawer     string           `json:"drawer"`
	Checker    string           `json:"checker"`
	Name       string           `json:"name"`
}

// paramsOf 解 params（坏 JSON 不报错：出图不能因为一个展示字段坏掉就整张作废）。
func paramsOf(d *Drawing) drawingParams {
	var p drawingParams
	if len(d.Params) > 0 {
		_ = json.Unmarshal(d.Params, &p)
	}
	return p
}

// titleSnapshot 图签快照。
func (d *Drawing) titleSnapshot() []TitleFieldView { return paramsOf(d).TitleBlock }

// drawingStats 落库的要素统计。
func drawingStats(d *Drawing) map[string]int {
	out := map[string]int{}
	if len(d.EntityStats) > 0 {
		_ = json.Unmarshal(d.EntityStats, &out)
	}
	return out
}

// rebuildRequest 从落库记录还原出图请求（预览/导出共用）。
//
// 图名用库里的 d.Name 而不是 params.name：图名能在 PG-65 被改，
// 而 d.Name 是唯一权威（params 里那份是准备时的快照）。
func (s *Service) rebuildRequest(ctx context.Context, d *Drawing) (PrepareRequest, error) {
	p := paramsOf(d)
	elems := []ElementInput{}
	if len(d.Elements) > 0 {
		if err := json.Unmarshal(d.Elements, &elems); err != nil {
			return PrepareRequest{}, errs.New(errs.CodeBadParam,
				"图纸的要素清单已损坏（elements 不是合法数组）：请在 PG-65 重新准备一次")
		}
	}
	return PrepareRequest{
		ProjectID: d.ProjectID, FrameID: d.FrameID, LevelID: d.LevelID,
		ScaleDenom: int(p.ScaleDenom), Elements: elems, LayerMapID: d.LayerMapID,
		Name: d.Name, Drawer: p.Drawer, Checker: p.Checker, Code: d.Code,
	}, nil
}

// ===== 导出（API-150）=====

// Export 提交导出任务，返回 taskId。
//
// 预检只读不写：把 409 在提交阶段就返回（"正在生成中"/"已生成过请勾覆盖"），
// 让用户提交完再等任务中心报错，等于白等一个轮次。
// 真正的状态抢占在 ExecuteExport 里做——任务可能被 worker 重放，每次都重新抢。
func (s *Service) Export(ctx context.Context, mineID, userID, id int64, overwrite bool) (int64, error) {
	if s.task == nil {
		return 0, errs.New(errs.CodeInternal, "任务服务未注入：导出必须异步执行")
	}
	d, err := s.repo.GetDrawing(ctx, mineID, id)
	if err != nil {
		return 0, err
	}
	switch d.Status {
	case "generating":
		return 0, errs.New(errs.CodeStateConflict,
			"这张图正在生成中：请等当前任务结束（或到任务中心取消）再导出")
	case "ready":
		if !overwrite {
			return 0, errs.New(errs.CodeStateConflict,
				"同名图已生成过：如需重出请勾选「覆盖已有图纸」，否则先改图名另存")
		}
	}
	taskID, _, err := s.task.Submit(ctx, task.Submit{
		Type:      TypeOutputDrawing,
		Title:     fmt.Sprintf("出图 %s %s", d.Code, d.Name),
		Params:    map[string]any{"drawingId": id, "overwrite": overwrite},
		ProjectID: d.ProjectID,
		// 幂等键带 version：同一张图重复点导出应合并成同一个任务（防连点），
		// 但"改了配置再出一次"必须算新任务——version 每次状态流转都会 +1。
		IdemExtra: fmt.Sprintf("drawing:%d:v%d", id, d.Version),
	})
	if err != nil {
		return 0, err
	}
	return taskID, nil
}

// ExecuteExport 导出任务的实际执行（任务层调，与集成测试走同一条路径）。
//
// 与 M4/M5 一致：Exec* 幂等、任务可重放。每跑一次都重新抢状态，
// 抢不到就按冲突返回——两个窗口同时点导出时，后到的那个必须失败，否则
// 两份内容不同的 DXF 会互相覆盖，而 file_id 只有一个。
func (s *Service) ExecuteExport(ctx context.Context, mineID, userID, id int64, overwrite bool,
	progress func(percent int, stage string)) error {
	start := nowFn()
	step := func(p int, stage string) {
		if progress != nil {
			progress(p, stage)
		}
	}
	step(5, "体检")
	d, err := s.repo.GetDrawing(ctx, mineID, id)
	if err != nil {
		return err
	}
	if _, _, err := s.repo.ClaimForExport(ctx, mineID, id, overwrite); err != nil {
		return err
	}
	fail := func(e error) error {
		_ = s.repo.MarkFailed(ctx, mineID, id, int(nowFn().Sub(start).Milliseconds()))
		return e
	}

	in, err := s.rebuildRequest(ctx, d)
	if err != nil {
		return fail(err)
	}
	frame, err := s.repo.GetFrame(ctx, mineID, d.FrameID)
	if err != nil {
		return fail(err)
	}
	en, err := s.loadEnrich(ctx, mineID, in)
	if err != nil {
		return fail(err)
	}
	geo, err := s.loadGeometry(ctx, mineID, in)
	if err != nil {
		return fail(err)
	}
	step(25, "坐标网")
	layers, err := s.resolveLayers(ctx, mineID, in)
	if err != nil {
		return fail(err)
	}
	checks, err := s.br17Checks(ctx, mineID)
	if err != nil {
		return fail(err)
	}
	step(40, "主图")
	sh, err := buildSheet(assembleInput{
		In: in, Frame: frame, Enrich: en, Geo: geo, Layers: layers, ExtraChecks: checks,
	})
	if err != nil {
		return fail(err)
	}
	// 图签以落库快照为准：库里这张图的图签是准备时定下的（否则会出现
	// "预览里审核人是张三、DXF 里是李四"）。
	if p := d.titleSnapshot(); p != nil {
		sh.TitleBlock = p
	}
	// 体检在导出前再判一次：从准备到导出之间可能又造出了问题（EX-44 的时序）。
	if n := blockingCount(sh.Checks); n > 0 {
		return fail(errs.New(errs.CodeExportNotPass, fmt.Sprintf(
			"出图前体检未通过：%d 项错误级问题，已阻止出图", n)))
	}
	step(60, "图例")
	step(75, "图签")
	// 30 s 闸门放在"写文件之前"：写了一半再报超时，产物是不完整的 DXF，
	// 用户还会拿到"failed 但有文件"的矛盾状态。
	if ms := int(nowFn().Sub(start).Milliseconds()); ms > s.cfg.MaxDrawMS {
		return fail(errs.New(errs.CodeDrawTimeout, fmt.Sprintf(
			"DXF 生成超时：已用 %.1f s 仍未完成（上限 %d s）。请减少要素类型或换更大比例后重试",
			float64(ms)/1000, s.cfg.MaxDrawMS/1000)))
	}
	step(85, "写 DXF")
	raw, err := toDXF(sh)
	if err != nil {
		return fail(err)
	}
	if s.files == nil {
		return fail(errs.New(errs.CodeStorageUnavail, "文件服务未注入：无法保存 DXF 产物"))
	}
	fileName := safeFileName(d.Code + "_" + d.Name)
	f, err := s.files.SaveGenerated(ctx, mineID, userID, fileName, "dxf",
		"application/dxf", raw, "drw_drawing", &id)
	if err != nil {
		return fail(errs.New(errs.CodeStorageUnavail, "保存 DXF 失败："+err.Error()).Wrap(err))
	}
	statsJSON, _ := json.Marshal(statsWithTotal(sh.Stats))
	if err := s.repo.MarkReady(ctx, mineID, id, f.ID, statsJSON,
		int(nowFn().Sub(start).Milliseconds())); err != nil {
		return err
	}
	step(100, "完成")
	return nil
}

// safeFileName 文件名只保留安全字符。
//
// 中文名靠下载时的 Content-Disposition（filename*）处理，但如果图名里出现
// "A1/2000" 这种斜杠，它会跳出目标目录——存档件写错位置，比名字难看严重得多。
func safeFileName(s string) string {
	rep := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "*", "_", "?", "_",
		"\"", "_", "<", "_", ">", "_", "|", "_", " ", "_")
	s = strings.TrimSpace(rep.Replace(s))
	if len([]rune(s)) > 80 {
		s = string([]rune(s)[:80])
	}
	if s == "" {
		s = "drawing"
	}
	return s
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("{}")
	}
	return b
}
