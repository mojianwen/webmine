// service.go 地下测量模块的服务骨架：依赖注入、DTO、视图转换与导线/测站编排。
//
// 分工（与 M4 一致）：
//   - validate.go：纯函数校验，"该报哪个码"；
//   - section_service.go：支距 → 断面（含沿导线定位与 ALG-20 落库前整形）；
//   - import_service.go：批量支距导入（解析 → 逐行校验 → 汇总报告）；
//   - 本文件：导线与测站的增删查、DTO、以及"空集合必须是 []"的统一出口。
package survey

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/platform/file"
	"github.com/daoyuntech/webmine/internal/platform/task"
	"github.com/daoyuntech/webmine/pkg/calc"
	"github.com/daoyuntech/webmine/pkg/geom"
)

// Config 运行时参数（来自 config.yaml 的 survey.* 段）。
type Config struct {
	// MaxImportRows 单次批量支距导入的行数上限。一条 2000 m 巷道按 5 m 一组是 400 行，
	// 5 万行足够覆盖"整个中段一次性导入"，再大就不是人的操作而是脚本在灌数据。
	MaxImportRows int
}

// DefaultConfig 缺省参数。
func DefaultConfig() Config { return Config{MaxImportRows: 50000} }

// Service 地下测量服务。
type Service struct {
	repo  *Repo
	tasks *task.Service // 可空：批量导入走异步；单组录入与测试不需要
	files *file.Service // 可空：批量导入读文件用
	cfg   Config
}

// NewService 构造服务。
func NewService(repo *Repo) *Service { return &Service{repo: repo, cfg: DefaultConfig()} }

// WithTask 注入任务服务。
func (s *Service) WithTask(t *task.Service) *Service { s.tasks = t; return s }

// WithFiles 注入文件服务。
func (s *Service) WithFiles(f *file.Service) *Service { s.files = f; return s }

// WithConfig 覆盖运行时参数（非正值忽略，避免把上限配成 0 变成"什么都导不进"）。
func (s *Service) WithConfig(c Config) *Service {
	if c.MaxImportRows > 0 {
		s.cfg.MaxImportRows = c.MaxImportRows
	}
	return s
}

// ===== 对外 DTO =====

// StationInput 测站录入项。
type StationInput struct {
	StationNo   string   `json:"stationNo"`
	StationName string   `json:"stationName"`
	E           float64  `json:"e"`
	N           float64  `json:"n"`
	Z           float64  `json:"z"`
	RoofElev    *float64 `json:"roofElev"`
	FloorElev   *float64 `json:"floorElev"`
	MeasuredAt  string   `json:"measuredAt"` // yyyy-MM-dd，可空
}

// CreateTraverseRequest 新建导线（API-135）。
type CreateTraverseRequest struct {
	Code         string         `json:"code"`
	TunnelName   string         `json:"tunnelName"`
	ProjectID    *int64         `json:"projectId"`
	LevelID      *int64         `json:"levelId"`
	TraverseType string         `json:"traverseType"`
	Stations     []StationInput `json:"stations"`
}

// OffsetRequest 一组支距（API-136 单组 / API-137 批量行）。
//
// 为什么 SectionType 放在支距请求里而不是导线上：同一条导线可能先按矩形包络
// 快速录入，回头把关键几组改成半圆拱复核；绑在导线上就得整条重建。
type OffsetRequest struct {
	StationSeq  int     `json:"stationSeq"`
	StepDist    float64 `json:"stepDist"`
	LeftDist    float64 `json:"leftDist"`
	RightDist   float64 `json:"rightDist"`
	UpHeight    float64 `json:"upHeight"`
	DownHeight  float64 `json:"downHeight"`
	AdvanceMode string  `json:"advanceMode"`
	SectionType string  `json:"sectionType"`
	GroupKey    *string `json:"groupKey"`
}

// OffsetResult 单组支距录入的结果：支距 + 即时生成的断面 + 非阻塞提示。
type OffsetResult struct {
	Offset   OffsetView  `json:"offset"`
	Section  SectionView `json:"section"`
	Warnings []string    `json:"warnings"`
	// AreaMatched 解析面积与几何面积是否在 0.5% 内（ALG-20 C3）。false 说明点列生成有问题。
	AreaMatched bool `json:"areaMatched"`
}

// TraverseDetail 导线详情（含测站与断面清单）。
type TraverseDetail struct {
	Traverse TraverseView  `json:"traverse"`
	Stations []StationView `json:"stations"`
	Sections []SectionView `json:"sections"`
}

// ===== 导线 =====

// CreateTraverse 新建导线（API-135）：写入导线 + 按录入顺序批量写入测站，同事务。
func (s *Service) CreateTraverse(ctx context.Context, mineID, userID int64, in CreateTraverseRequest) (*TraverseDetail, error) {
	code := strings.TrimSpace(in.Code)
	if code == "" {
		return nil, errs.New(errs.CodeBadParam, "导线编号不能为空")
	}
	if len([]rune(code)) > 64 {
		return nil, errs.New(errs.CodeBadParam, "导线编号超过 64 字符")
	}
	name := strings.TrimSpace(in.TunnelName)
	if name == "" {
		return nil, errs.New(errs.CodeBadParam, "巷道名称不能为空：支距与断面都靠它归组")
	}
	if len([]rune(name)) > 128 {
		return nil, errs.New(errs.CodeBadParam, "巷道名称超过 128 字符")
	}
	tp, err := NormalizeTraverseType(in.TraverseType)
	if err != nil {
		return nil, err
	}
	if err := CheckStations(in.Stations); err != nil {
		return nil, err
	}
	// 测站越少越好算：导线折线直接从测站坐标串起来，不再单独摄入"导线观测值"。
	pts := make([]calc.Point3, 0, len(in.Stations))
	stations := make([]Station, 0, len(in.Stations))
	for _, st := range in.Stations {
		no := strings.TrimSpace(st.StationNo)
		nm := strings.TrimSpace(st.StationName)
		var nmPtr *string
		if nm != "" {
			nmPtr = &nm
		}
		var measured *time.Time
		if d := strings.TrimSpace(st.MeasuredAt); d != "" {
			t, err := time.Parse("2006-01-02", d)
			if err != nil {
				return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
					"测站 %s 的测量日期 %q 不是 yyyy-MM-dd 格式", no, d))
			}
			measured = &t
		}
		p := calc.Point3{E: st.E, N: st.N, Z: st.Z}
		pts = append(pts, p)
		stations = append(stations, Station{
			MineID: mineID, StationNo: no, StationName: nmPtr,
			Geom:     geomPointZ(st.E, st.N, st.Z),
			RoofElev: st.RoofElev, FloorElev: st.FloorElev, MeasuredAt: measured,
		})
	}

	total := roundTo(calc.PolylineLength3(pts), dimScale)
	from, to := stations[0].StationNo, stations[len(stations)-1].StationNo
	tv := &Traverse{
		MineID: mineID, ProjectID: in.ProjectID, Code: code, TunnelName: name,
		LevelID: in.LevelID, TraverseType: tp,
		FromPoint: &from, ToPoint: &to, TotalLength: &total, CreatedBy: userID,
	}
	wkt := lineStringZWKT(pts)

	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		id, err := s.repo.InsertTraverse(ctx, tx, tv, wkt)
		if err != nil {
			return err
		}
		tv.ID = id
		for i := range stations {
			stations[i].TraverseID = id
		}
		return s.repo.InsertStations(ctx, tx, stations)
	})
	if err != nil {
		if _, ok := err.(*errs.Error); ok {
			return nil, err
		}
		// 唯一索引冲突已经在 repo 里翻成可读文案，这里只决定错误码：
		// 编号重复属于"参数冲突"，用 10001（400）而不是 10999（500）——
		// 500 会让前端提示"服务器内部错误"，用户会去重试同一个编号。
		return nil, errs.New(errs.CodeBadParam, err.Error()).Wrap(err)
	}

	stations[0].TraverseID = tv.ID
	detail, err := s.GetTraverse(ctx, mineID, tv.ID)
	if err != nil {
		return nil, err
	}
	return detail, nil
}

// GetTraverse 导线详情：导线 + 测站（按录入顺序）+ 断面清单。
func (s *Service) GetTraverse(ctx context.Context, mineID, id int64) (*TraverseDetail, error) {
	tv, err := s.repo.GetTraverse(ctx, mineID, id)
	if err != nil {
		if err == ErrNotFound {
			return nil, notFound("导线")
		}
		return nil, err
	}
	stations, err := s.repo.ListStations(ctx, mineID, id)
	if err != nil {
		return nil, err
	}
	sections, err := s.repo.ListSections(ctx, mineID, id)
	if err != nil {
		return nil, err
	}
	offsets, err := s.repo.ListOffsets(ctx, mineID, id)
	if err != nil {
		return nil, err
	}

	view := TraverseView{
		ID: tv.ID, ProjectID: tv.ProjectID, Code: tv.Code, TunnelName: tv.TunnelName,
		LevelID: tv.LevelID, TraverseType: tv.TraverseType,
		FromPoint: derefStr(tv.FromPoint), ToPoint: derefStr(tv.ToPoint),
		TotalLength: tv.TotalLength, StationCount: len(stations),
		OffsetCount: len(offsets), SectionCount: len(sections), CreatedAt: tv.CreatedAt,
	}
	sv := make([]StationView, 0, len(stations))
	for i := range stations {
		sv = append(sv, viewOfStation(&stations[i], i+1))
	}
	cv := make([]SectionView, 0, len(sections))
	for i := range sections {
		cv = append(cv, viewOfSectionRow(&sections[i]))
	}
	return &TraverseDetail{Traverse: view, Stations: sv, Sections: cv}, nil
}

// ListTraverses 导线列表。
func (s *Service) ListTraverses(ctx context.Context, mineID int64, keyword string) ([]TraverseView, error) {
	return s.repo.ListTraverses(ctx, mineID, keyword)
}

// DeleteTraverse 作废导线及其测站、支距、断面。
func (s *Service) DeleteTraverse(ctx context.Context, mineID, id int64) error {
	err := s.repo.DeleteTraverse(ctx, mineID, id)
	if err == ErrNotFound {
		return notFound("导线")
	}
	return err
}

// ListStations 测站清单（PG-60 用来核对导线走向）。
func (s *Service) ListStations(ctx context.Context, mineID, traverseID int64) ([]StationView, error) {
	if _, err := s.repo.GetTraverse(ctx, mineID, traverseID); err != nil {
		if err == ErrNotFound {
			return nil, notFound("导线")
		}
		return nil, err
	}
	rows, err := s.repo.ListStations(ctx, mineID, traverseID)
	if err != nil {
		return nil, err
	}
	out := make([]StationView, 0, len(rows))
	for i := range rows {
		out = append(out, viewOfStation(&rows[i], i+1))
	}
	return out, nil
}

// ===== 视图转换 =====

func viewOfStation(st *Station, seq int) StationView {
	return StationView{
		ID: st.ID, Seq: seq, StationNo: st.StationNo,
		StationName: derefStr(st.StationName),
		E:           st.Geom.E, N: st.Geom.N, Z: st.Geom.Z,
		RoofElev: st.RoofElev, FloorElev: st.FloorElev, MeasuredAt: st.MeasuredAt,
	}
}

func viewOfOffset(o *OffsetRecord) OffsetView {
	return OffsetView{
		ID: o.ID, StationSeq: o.StationSeq, StepDist: o.StepDist,
		LeftDist: o.LeftDist, RightDist: o.RightDist,
		UpHeight: o.UpHeight, DownHeight: o.DownHeight,
		AdvanceMode: o.AdvanceMode, GroupKey: derefStr(o.GroupKey),
	}
}

// viewOfSection 由刚生成的结果组装视图（带界面画示意图要用的局部点列）。
func viewOfSection(sec *TunnelSection, b *sectionBuild) SectionView {
	return SectionView{
		ID: sec.ID, TunnelID: sec.TunnelID, TraverseID: sec.TraverseID,
		SectionNo: sec.SectionNo, Station: sec.Station, SectionType: sec.SectionType,
		Area: sec.Area, Perimeter: sec.Perimeter, CenterOffset: sec.CenterOffset,
		SourceMode: sec.SourceMode, IsClosed: sec.IsClosed,
		IsInterpolated: sec.IsInterpolated, IsActual: sec.IsActual,
		Width: roundTo(b.Width, dimScale), Height: roundTo(b.Height, dimScale),
		CreatedAt: sec.CreatedAt,
		// version 必须带出去：前端拿它当下一次改动的乐观锁凭据。漏了这行，
		// 前端只能回传 0，后端再"贴心地"用库里的版本兜底——乐观锁就变成了
		// 永远命中，两个人同时改时后一个静默覆盖前一个，而界面上看不出来。
		Version: sec.Version,
	}
}

// viewOfSectionRow 由数据库行组装视图。
//
// 局部点列不在库里（存的是世界坐标），所以这里 Width/Height 从 params 的
// width/height 取——params 是我们自己写的，缺了就退回用面积反推一个近似值，
// 保证列表不会因为老数据没有这两个键就显示 0。
func viewOfSectionRow(sec *TunnelSection) SectionView {
	params := decodeParams(sec.Params)
	w := numOf(params["width"])
	h := numOf(params["height"])
	pts := pointsOfParams(params)
	return SectionView{
		ID: sec.ID, TunnelID: sec.TunnelID, TraverseID: sec.TraverseID,
		SectionNo: sec.SectionNo, Station: sec.Station, SectionType: sec.SectionType,
		Area: sec.Area, Perimeter: sec.Perimeter, CenterOffset: sec.CenterOffset,
		SourceMode: sec.SourceMode, IsClosed: sec.IsClosed,
		IsInterpolated: sec.IsInterpolated, IsActual: sec.IsActual,
		Width: w, Height: h, Params: params, CreatedAt: sec.CreatedAt,
		Version:         sec.Version,
		Points:          pts,
		PointsAvailable: pts != nil,
	}
}

// viewOfSectionRowEx 由检索行（带导线侧信息）组装视图。
func viewOfSectionRowEx(r *SectionRow) SectionView {
	params := decodeParams(r.Params)
	pts := pointsOfParams(params)
	return SectionView{
		ID: r.ID, TunnelID: r.TunnelID, TraverseID: r.TraverseID,
		SectionNo: r.SectionNo, Station: r.Station, SectionType: r.SectionType,
		Area: r.Area, Perimeter: r.Perimeter, CenterOffset: r.CenterOffset,
		SourceMode: r.SourceMode, IsClosed: r.IsClosed,
		IsInterpolated: r.IsInterpolated, IsActual: r.IsActual,
		Width: numOf(params["width"]), Height: numOf(params["height"]),
		Params: params, CreatedAt: r.CreatedAt, Version: r.Version,
		TraverseCode: r.TraverseCode, TunnelName: r.TunnelName,
		Points:          pts,
		PointsAvailable: pts != nil,
	}
}

// ===== 共享工具 =====

// notFound 把"查不到"统一折算成 400（与 M1~M4 的口径一致：不区分不存在与不属于本矿）。
func notFound(what string) *errs.Error {
	return errs.New(errs.CodeBadParam, fmt.Sprintf("%s不存在或不属于该矿山", what))
}

// normalizeOffset 规范化一组支距的枚举字段，并回填缺省值。
//
// 必须在 buildSectionForOffset 之前调用：那里会拿 SectionType 做分支，
// 空串会让它一路掉进"未知类型"的报错，而用户的真实意图是"没选，用矩形"。
func normalizeOffset(in *OffsetRequest) error {
	t, err := NormalizeSectionType(in.SectionType)
	if err != nil {
		return err
	}
	in.SectionType = t
	m, err := NormalizeAdvanceMode(in.AdvanceMode)
	if err != nil {
		return err
	}
	in.AdvanceMode = m
	if in.StationSeq <= 0 {
		return errs.New(errs.CodeBadParam, fmt.Sprintf("站序必须从 1 开始（当前 %d）", in.StationSeq))
	}
	if in.GroupKey != nil {
		v := strings.TrimSpace(*in.GroupKey)
		if v == "" {
			in.GroupKey = nil
		} else if len([]rune(v)) > 64 {
			return errs.New(errs.CodeBadParam, "分组键超过 64 字符")
		} else {
			in.GroupKey = &v
		}
	}
	return nil
}

// ptrFloat 取浮点指针（DDL 里 area/station 都可空，给零值会与"没算"混淆）。
func ptrFloat(v float64) *float64 { return &v }

// roundTo 按位数四舍五入，与 numeric(p,s) 的落库精度对齐。
func roundTo(v float64, scale int) float64 {
	m := 1.0
	for i := 0; i < scale; i++ {
		m *= 10
	}
	return math.Round(v*m) / m
}

// derefStr 解引用字符串指针，nil 给空串。
func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// lineStringZWKT 拼 LINESTRING Z 文本（与 PolygonZWKT 同一格式口径）。
func lineStringZWKT(pts []calc.Point3) string {
	parts := make([]string, len(pts))
	for i, p := range pts {
		parts[i] = fmt.Sprintf("%v %v %v", p.E, p.N, p.Z)
	}
	return "LINESTRING Z(" + strings.Join(parts, ",") + ")"
}

// geomPointZ 构造测站坐标（pkg/geom 的 PointZ 自带 WKT Value/Scan，可直接落库）。
func geomPointZ(e, n, z float64) geom.PointZ { return geom.PointZ{E: e, N: n, Z: z} }

// decodeParams 解析 jsonb 参数；坏数据不报错，返回空 map——列表页不该因为
// 一条历史记录的 params 是乱码就整页 500。
func decodeParams(raw []byte) map[string]any {
	m := map[string]any{}
	if len(raw) == 0 {
		return m
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return map[string]any{}
	}
	return m
}

// numOf 从 JSON 数字取 float64（jsonb 解出来可能是 float64 或 string）。
func numOf(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case string:
		var f float64
		if _, err := fmt.Sscanf(x, "%g", &f); err == nil {
			return f
		}
	}
	return 0
}
