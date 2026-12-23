// volume_service.go 体积算量（M4 / F-D08、ALG-18、ALG-16）。
//
// 流程：
//
//	POST /surface/volumes/tin|grid → 校验两期 DTM → 生成编号 → 提交 surface.volume 任务
//	任务：求两期边界交集 → 逐块解码 TIN → 铺格网/逐三角积分 → 分层摊量 → 一个事务落库
//
// 三个刻意取舍：
//   - 结果只在成功时落库：srf_volume_result 没有 status 列，先插一行"计算中"会让
//     失败的任务永久留下一个全 0 结果，而用户看不出它没算完。202 因此只回 taskId，
//     volumeId 在任务的 resultRef 里给。
//   - 分块逐块读：500 万点 DTM 的载荷总量可到几百 MB，一次 SELECT data 会把 worker
//     内存打满；这里按块解码、合并成一份网格后就丢掉字节。
//   - 两法互校不自动双算：算两遍是 2 倍耗时且容易让人误以为"服务器算重了"。改为
//     GET 时查同一对 DTM 的另一种方法结果，有就带上 crossCheck。
package surface

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/platform/task"
	"github.com/daoyuntech/webmine/pkg/calc"
	"github.com/daoyuntech/webmine/pkg/geom"
)

// TypeVolumeCalc 体积算量任务类型（设计 3.4.3：surface.volume）。
const TypeVolumeCalc = "surface.volume"

// 体积方法（与 srf_volume_result.ck_volume_method 的白名单对齐）。
const (
	VolumeMethodTin  = "tin"
	VolumeMethodGrid = "grid"
)

const (
	// maxVolumeFaces 单次积分的三角形上限。100 万面约 80 MB 顶点+索引，
	// 再加格网柱体，worker 峰值在 300 MB 内。超过应先用裁剪接口缩小范围。
	maxVolumeFaces = 2000000
	// sampleGapTolerance 采样失败比例上限（ALG-18 60011）：超过 5% 说明两期
	// 覆盖范围对不上，静默跳过会让体积凭空少一截。
	sampleGapTolerance = 0.05
)

// VolumeRequest 体积计算请求（tin 与 grid 共用；method 由路由决定）。
type VolumeRequest struct {
	ProjectID    *int64  `json:"projectId"`
	Code         string  `json:"code"`
	UpperDtmID   int64   `json:"upperDtmId"`
	LowerDtmID   int64   `json:"lowerDtmId"`
	BoundaryWKT  string  `json:"boundaryWkt"`
	GridSpacing  float64 `json:"gridSpacing"`
	MinThickness float64 `json:"minThickness"`
	LayerDSL     string  `json:"layerDsl"`
	LevelID      *int64  `json:"levelId"`
}

// VolumeStartResult 受理响应。
//
// 与设计 7.3.28 的差异：没有 volumeId——结果表无 status 列，无法安全地预先落行。
// volumeId 在任务 succeeded 后的 resultRef 里给（前端轮询任务即可拿到）。
type VolumeStartResult struct {
	TaskID   int64  `json:"taskId"`
	VolumeID int64  `json:"volumeId,omitempty"` // 仅同步装配（无任务服务）时给
	Code     string `json:"code"`
	Method   string `json:"method"`
	Status   string `json:"status"`
}

// LayerView 分层结果（数值用字符串保留 6 位小数，避免 JSON 浮点丢精度）。
type LayerView struct {
	Seq          int    `json:"seq"`
	LayerFrom    string `json:"layerFrom"`
	LayerTo      string `json:"layerTo"`
	IsLastClosed bool   `json:"isLastClosed"`
	ClipVolume   string `json:"clipVolume"`
	FillVolume   string `json:"fillVolume"`
	NetVolume    string `json:"netVolume"`
}

// CrossCheckView 两法互校结果（同一对 DTM 的另一种方法）。
type CrossCheckView struct {
	VolumeID   int64   `json:"volumeId"`
	Method     string  `json:"method"`
	NetVolume  string  `json:"netVolume"`
	DiffPct    float64 `json:"diffPct"`
	WithinTol  bool    `json:"withinTol"`
	ComparedAt string  `json:"comparedAt"`
}

// VolumeView 体积结果视图（API-133）。
type VolumeView struct {
	ID              int64          `json:"id"`
	ProjectID       *int64         `json:"projectId"`
	Code            string         `json:"code"`
	Method          string         `json:"method"`
	UpperDtmID      int64          `json:"upperDtmId"`
	LowerDtmID      int64          `json:"lowerDtmId"`
	UpperDtmVersion int            `json:"upperDtmVersion"`
	LowerDtmVersion int            `json:"lowerDtmVersion"`
	BoundarySource  string         `json:"boundarySource"`
	BoundaryArea    float64        `json:"boundaryArea"`
	ClipVolume      string         `json:"clipVolume"`
	FillVolume      string         `json:"fillVolume"`
	NetVolume       string         `json:"netVolume"`
	GridSpacing     *string        `json:"gridSpacing,omitempty"`
	MinThickness    *string        `json:"minThickness,omitempty"`
	LayerDSL        string         `json:"layerDsl,omitempty"`
	Params          map[string]any `json:"params"`
	Layers          []LayerView    `json:"layers"`
	LayerSumMatches bool           `json:"layerSumMatches"`
	// IsValid 输入 DTM 变更（重算/删除）后置 false：数值保留作历史，但不再代表当前图形。
	IsValid       bool            `json:"isValid"`
	InvalidReason string          `json:"invalidReason,omitempty"`
	CrossCheck    *CrossCheckView `json:"crossCheck,omitempty"`
	CreatedAt     time.Time       `json:"createdAt"`
}

// volumeTaskParams 任务参数（落 task.params，worker 与重算共用）。
type volumeTaskParams struct {
	UpperDtmID   int64   `json:"upperDtmId"`
	LowerDtmID   int64   `json:"lowerDtmId"`
	ProjectID    *int64  `json:"projectId,omitempty"`
	Method       string  `json:"method"`
	BoundaryWKT  string  `json:"boundaryWkt,omitempty"`
	GridSpacing  float64 `json:"gridSpacing,omitempty"`
	MinThickness float64 `json:"minThickness,omitempty"`
	LayerDSL     string  `json:"layerDsl,omitempty"`
	LevelID      *int64  `json:"levelId,omitempty"`
	Code         string  `json:"code"`
	CreatedBy    int64   `json:"createdBy"`
}

// StartVolume 受理体积计算（method 由路由固定为 tin 或 grid）。
func (s *Service) StartVolume(ctx context.Context, mineID, userID int64, in VolumeRequest, method string) (*VolumeStartResult, error) {
	if e := ValidateVolume(&in, method); e != nil {
		return nil, e
	}

	// 受理阶段就把"DTM 不可用"拦掉：让用户等 30 秒再看到"下期 DTM 还在构网"是最差的体验。
	for _, id := range []int64{in.UpperDtmID, in.LowerDtmID} {
		d, err := s.repo.DtmGet(ctx, mineID, id)
		if err != nil {
			if err == ErrNotFound {
				return nil, notFound("DTM")
			}
			return nil, err
		}
		if d.Status != "ready" {
			return nil, errs.New(errs.CodeStateConflict,
				fmt.Sprintf("DTM %s 当前状态为 %s，做成体积计算前必须 ready", d.Code, d.Status))
		}
		if len(d.Boundary) == 0 {
			return nil, errs.New(errs.CodeBadParam, fmt.Sprintf("DTM %s 没有有效边界，无法确定计算范围", d.Code))
		}
	}

	code := strings.TrimSpace(in.Code)
	if code == "" {
		code = autoVolumeCode(method)
	}

	// 受理阶段就先求一次边界交集：两期范围不相交时任务注定失败，但用户拿到的是
	// 一条"任务失败"的笼统提示，还得自己猜是范围问题还是数据问题。代价是一次
	// PostGIS 查询（与执行阶段同一句 SQL、同一套优先级：用户范围 > 两期边界交集），
	// 换的是"立刻回 60004 并说清原因"。执行阶段仍会重算，不缓存——两期 DTM 可能
	// 在受理与执行之间被重建，结果必须按执行时刻的边界为准。
	if _, area, _, ierr := s.repo.BoundaryIntersection(ctx, mineID, in.UpperDtmID, in.LowerDtmID, in.BoundaryWKT); ierr != nil || area <= 0 {
		if ierr != nil && ierr != ErrNotFound {
			return nil, errs.New(errs.CodeInternal, "求边界交集失败").Wrap(ierr)
		}
		msg := "两期 DTM 边界没有重叠区，无法计算体积（请核对两期范围）"
		if strings.TrimSpace(in.BoundaryWKT) != "" {
			msg = "指定的计算范围与两期 DTM 没有重叠区，无法计算体积（请核对外边界坐标）"
		}
		return nil, errs.New(errs.CodeDtmNoOverlap, msg)
	}
	p := volumeTaskParams{
		UpperDtmID: in.UpperDtmID, LowerDtmID: in.LowerDtmID, ProjectID: in.ProjectID,
		Method: method, BoundaryWKT: in.BoundaryWKT,
		GridSpacing: in.GridSpacing, MinThickness: in.MinThickness,
		LayerDSL: in.LayerDSL, LevelID: in.LevelID, Code: code, CreatedBy: userID,
	}

	res := &VolumeStartResult{Code: code, Method: method, Status: "queued"}
	if s.tasks == nil {
		// 没有任务服务（集成测试/降级装配）：同步算，语义与异步一致。
		id, err := s.ExecuteVolume(ctx, mineID, p, nil)
		if err != nil {
			return nil, err
		}
		res.Status = "ready"
		res.VolumeID = id
		return res, nil
	}

	taskID, _, err := s.tasks.Submit(ctx, task.Submit{
		Type: TypeVolumeCalc, Title: "体积算量：" + code,
		Params: map[string]any{
			"upperDtmId": p.UpperDtmID, "lowerDtmId": p.LowerDtmID,
			"projectId": p.ProjectID, "method": p.Method,
			"boundaryWkt": p.BoundaryWKT, "gridSpacing": p.GridSpacing,
			"minThickness": p.MinThickness, "layerDsl": p.LayerDSL,
			"levelId": p.LevelID, "code": p.Code, "createdBy": p.CreatedBy,
		},
		ProjectID: p.ProjectID,
		// 幂等键带上 code 与参数：同一请求 24h 内重复提交复用任务，
		// 但换个编号重算是新任务。
		IdemExtra: fmt.Sprintf("%s|%d|%d|%s|%.3f", p.Code, p.UpperDtmID, p.LowerDtmID, p.Method, p.GridSpacing),
	})
	if err != nil {
		return nil, errs.New(errs.CodeInternal, "体积算量任务提交失败").Wrap(err)
	}
	res.TaskID = taskID
	return res, nil
}

// ExecuteVolume 同步执行体积算量（任务处理器与集成测试共用）。
func (s *Service) ExecuteVolume(ctx context.Context, mineID int64, p volumeTaskParams, progress func(percent int, stage string)) (int64, error) {
	report := func(pc int, stage string) {
		if progress != nil {
			progress(pc, stage)
		}
	}
	report(5, "校验两期 DTM")

	upper, err := s.repo.DtmGet(ctx, mineID, p.UpperDtmID)
	if err != nil {
		if err == ErrNotFound {
			return 0, notFound("上期 DTM")
		}
		return 0, err
	}
	lower, err := s.repo.DtmGet(ctx, mineID, p.LowerDtmID)
	if err != nil {
		if err == ErrNotFound {
			return 0, notFound("下期 DTM")
		}
		return 0, err
	}

	report(15, "求两期边界交集")
	wkt, area, parts, err := s.repo.BoundaryIntersection(ctx, mineID, p.UpperDtmID, p.LowerDtmID, p.BoundaryWKT)
	if err != nil {
		if err == ErrNotFound {
			return 0, errs.New(errs.CodeDtmNoOverlap, "两期 DTM 边界没有重叠区，无法计算体积（请核对两期范围）")
		}
		return 0, errs.New(errs.CodeInternal, "求边界交集失败").Wrap(err)
	}
	if area <= 0 {
		return 0, errs.New(errs.CodeDtmNoOverlap, "两期 DTM 边界没有重叠区，无法计算体积（请核对两期范围）")
	}
	rings, err := parseWKTToRings(wkt)
	if err != nil {
		return 0, errs.New(errs.CodeInternal, "解析计算范围失败").Wrap(err)
	}

	report(30, "加载上期三角网")
	upperMesh, upperChunks, err := s.loadMesh(ctx, mineID, p.UpperDtmID)
	if err != nil {
		return 0, err
	}
	report(45, "加载下期三角网")
	lowerMesh, _, err := s.loadMesh(ctx, mineID, p.LowerDtmID)
	if err != nil {
		return 0, err
	}

	bucket := samplerBucket(upperMesh)
	upperSampler, err := calc.TinSampler(upperMesh, bucket)
	if err != nil {
		return 0, errs.New(errs.CodeInternal, "上期三角网无法建采样索引").Wrap(err)
	}
	lowerSampler, err := calc.TinSampler(lowerMesh, bucket)
	if err != nil {
		return 0, errs.New(errs.CodeInternal, "下期三角网无法建采样索引").Wrap(err)
	}

	var st calc.VolumeStats
	var cells []calc.VolumeCell
	spacing := p.GridSpacing
	minThickness := p.MinThickness
	if p.Method == VolumeMethodTin {
		report(60, "逐三角棱柱积分")
		// tin 法不吃 gridSpacing，但仍按 minThickness 过滤薄层（浮点噪声）。
		st, err = calc.TinPrismVolume(upperMesh.Vertices, upperMesh.Faces, rings, lowerSampler, minThickness)
		if err != nil {
			return 0, errs.New(errs.CodeBadParam, "三角面积分失败："+err.Error()).Wrap(err)
		}
	} else {
		report(60, fmt.Sprintf("铺 %g m 格网并逐格求差", spacing))
		cells, st, err = calc.GridCells(rings, calc.VolumeOptions{GridSpacing: spacing, MinThickness: minThickness}, upperSampler, lowerSampler)
		if err != nil {
			return 0, errs.New(errs.CodeBadParam, "格网积分失败："+err.Error()).Wrap(err)
		}
	}
	if err := calc.CheckVolumeConsistency(st); err != nil {
		return 0, errs.New(errs.CodeInternal, "挖填净自洽校验失败（实现缺陷）").Wrap(err)
	}
	if err := sampleGapError(st); err != nil {
		return 0, err
	}

	// 分层摊量（只有 grid 法有柱体可摊；tin 法的"柱"是三角形，摊到绝对高程层没有意义）。
	var layers []calc.LayerVolume
	if strings.TrimSpace(p.LayerDSL) != "" {
		if p.Method != VolumeMethodGrid {
			return 0, errs.New(errs.CodeLayerSemantic, "分层报量只支持格网法（grid），三角网法没有竖向柱体可摊")
		}
		report(80, "分层摊量")
		spec, perr := calc.ParseLayerDSL(p.LayerDSL)
		if perr != nil {
			return 0, translateLayerError(perr)
		}
		// 层界必须覆盖实际高程范围，否则层界之外的方量不属于任何一层，
		// 摊完只会得到一句"层内挖 vs 总量挖 对不上"。这里先算出差集并直接
		// 说清"顶层 1045 以外还有 42020 m³、占 1.71%、请写到 1049.9"。
		if gap, ok := calc.CheckLayerCoverage(cells, spec); !ok {
			return 0, errs.New(errs.CodeLayerSum,
				calc.LayerCoverageError(gap, st.ClipVolume+st.FillVolume))
		}
		layers = calc.ApportionLayers(cells, spec)
		if err := calc.CheckLayerSum(layers, st); err != nil {
			return 0, errs.New(errs.CodeLayerSum, "分层摊量总和不等于总方量："+err.Error())
		}
	}

	report(90, "写入体积结果")
	id, err := s.saveVolume(ctx, mineID, p, upper, lower, wkt, area, parts, st, layers, spacing, minThickness, upperChunks)
	if err != nil {
		return 0, err
	}
	report(100, "体积算量完成")
	return id, nil
}

// saveVolume 一个事务写结果与分层（先删同编号旧行，重算幂等）。
func (s *Service) saveVolume(ctx context.Context, mineID int64, p volumeTaskParams,
	upper, lower *Dtm, wkt string, area float64, parts int, st calc.VolumeStats,
	layers []calc.LayerVolume, spacing, minThickness float64, chunkCount int) (int64, error) {

	boundarySource := "intersection"
	if strings.TrimSpace(p.BoundaryWKT) != "" {
		boundarySource = "user"
	}
	params := map[string]any{
		"boundarySource": boundarySource,
		"boundaryArea":   round6(area),
		"boundaryParts":  parts,
		"cellCount":      st.CellCount,
		"edgeCells":      st.EdgeCells,
		"filteredCells":  st.FilteredCells,
		"skippedCells":   st.SkippedCells,
		"cellAreaSum":    round6(st.CellAreaSum),
		"cellAreaDiff":   round6(st.CellAreaSum - area),
		"upperVersion":   upper.VersionNo,
		"lowerVersion":   lower.VersionNo,
		"upperFaceCount": upper.FaceCount,
		"lowerFaceCount": lower.FaceCount,
		"upperChunks":    chunkCount,
		"method":         p.Method,
	}
	if p.LevelID != nil {
		// 中段（level）属于储量模块的概念，M4 暂不按中段裁剪范围；
		// 记录下来并在视图里明说"未参与计算"，比静默忽略安全。
		params["levelId"] = *p.LevelID
		params["levelFiltered"] = false
		params["levelNote"] = "中段限定暂未参与计算，当前结果为整个重叠区"
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return 0, errs.New(errs.CodeInternal, "序列化计算参数失败").Wrap(err)
	}

	rec := &VolumeResult{
		MineID: mineID, ProjectID: p.ProjectID, Code: p.Code, Method: p.Method,
		UpperDtmID: &p.UpperDtmID, LowerDtmID: &p.LowerDtmID,
		Boundary:   polygonWKT(wkt),
		ClipVolume: round6(st.ClipVolume), FillVolume: round6(st.FillVolume),
		Params: raw, IsValid: true, CreatedBy: p.CreatedBy,
	}
	if p.Method == VolumeMethodGrid {
		gs, mt := spacing, minThickness
		rec.GridSpacing, rec.MinThickness = &gs, &mt
	} else if minThickness > 0 {
		mt := minThickness
		rec.MinThickness = &mt
	}
	if strings.TrimSpace(p.LayerDSL) != "" {
		dsl := p.LayerDSL
		rec.LayerDSL = &dsl
	}

	var id int64
	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.repo.VolumeUpsert(ctx, tx, rec); err != nil {
			if err == gorm.ErrDuplicatedKey {
				return errs.New(errs.CodeCodeDup, "体积编号已被其他项目使用，请更换编号")
			}
			return err
		}
		id = rec.ID
		if len(layers) == 0 {
			return nil
		}
		rows := make([]VolumeLayer, 0, len(layers))
		for _, l := range layers {
			rows = append(rows, VolumeLayer{
				MineID: mineID, VolumeResultID: id, Seq: l.Seq,
				LayerFrom: round3(l.From), LayerTo: round3(l.To), IsLastClosed: l.IsLastClosed,
				ClipVolume: round6(l.ClipVolume), FillVolume: round6(l.FillVolume),
			})
		}
		return s.repo.VolumeLayersInsert(ctx, tx, rows)
	})
	if err != nil {
		// code 撞唯一索引说明并发有同编号的另一笔在写：给可读原因，别只回 500。
		if isUniqueViolation(err) {
			return 0, errs.New(errs.CodeCodeDup, fmt.Sprintf("体积编号 %q 已存在，请换一个编号", p.Code))
		}
		return 0, errs.New(errs.CodeInternal, "写入体积结果失败").Wrap(err)
	}
	return id, nil
}

// GetVolume 取体积结果（含分层与两法互校）。
func (s *Service) GetVolume(ctx context.Context, mineID, id int64) (*VolumeView, error) {
	v, err := s.repo.VolumeGet(ctx, mineID, id)
	if err != nil {
		if err == ErrNotFound {
			return nil, notFound("体积结果")
		}
		return nil, err
	}
	layers, err := s.repo.VolumeLayers(ctx, mineID, id)
	if err != nil {
		return nil, err
	}
	view := s.viewOfVolume(ctx, mineID, v, layers)
	return view, nil
}

// ListVolumes 体积结果列表。
func (s *Service) ListVolumes(ctx context.Context, mineID, projectID int64, limit int) ([]VolumeView, error) {
	rows, err := s.repo.VolumeList(ctx, mineID, projectID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]VolumeView, 0, len(rows))
	for i := range rows {
		// 列表不查分层：一次 20 条 × N 层会让列表接口变成 N+1 查询。
		// layerSumMatches 在列表里恒为 true（没有分层就无从校验），详情页才给真值。
		out = append(out, *s.viewOfVolume(ctx, mineID, &rows[i], nil))
	}
	return nonNil(out), nil
}

// DeleteVolume 删除体积结果（结果与分层一起走，明细文件不在这里删）。
func (s *Service) DeleteVolume(ctx context.Context, mineID, id int64) error {
	var n int64
	if err := s.repo.DB().WithContext(ctx).Raw(
		`SELECT COUNT(*) FROM srf_volume_result WHERE id = ? AND mine_id = ?`, id, mineID).Scan(&n).Error; err != nil {
		return errs.New(errs.CodeInternal, "查询体积结果失败").Wrap(err)
	}
	if n == 0 {
		return notFound("体积结果")
	}
	if err := s.repo.DB().WithContext(ctx).Exec(
		`DELETE FROM srf_volume_result WHERE id = ? AND mine_id = ?`, id, mineID).Error; err != nil {
		return errs.New(errs.CodeInternal, "删除体积结果失败").Wrap(err)
	}
	return nil
}

// viewOfVolume 组装视图；layers 为 nil 表示"本次不查分层"（列表场景）。
func (s *Service) viewOfVolume(ctx context.Context, mineID int64, v *VolumeResult, layers []VolumeLayer) *VolumeView {
	out := &VolumeView{
		ID: v.ID, ProjectID: v.ProjectID, Code: v.Code, Method: v.Method,
		ClipVolume: money(v.ClipVolume), FillVolume: money(v.FillVolume), NetVolume: money(v.NetVolume),
		Layers: []LayerView{}, LayerSumMatches: true, CreatedAt: v.CreatedAt,
		IsValid: v.IsValid,
	}
	if v.UpperDtmID != nil {
		out.UpperDtmID = *v.UpperDtmID
	}
	if v.LowerDtmID != nil {
		out.LowerDtmID = *v.LowerDtmID
	}
	if v.GridSpacing != nil {
		s := trimNum(*v.GridSpacing)
		out.GridSpacing = &s
	}
	if v.MinThickness != nil {
		s := trimNum(*v.MinThickness)
		out.MinThickness = &s
	}
	if v.LayerDSL != nil {
		out.LayerDSL = *v.LayerDSL
	}

	// 参数里带 boundarySource / boundaryArea / 采样统计，原样透出便于排障。
	out.Params = map[string]any{}
	if len(v.Params) > 0 {
		_ = json.Unmarshal(v.Params, &out.Params)
	}
	if src, ok := out.Params["boundarySource"].(string); ok {
		out.BoundarySource = src
	}
	if a, ok := out.Params["boundaryArea"].(float64); ok {
		out.BoundaryArea = a
	}
	if r, ok := out.Params["invalidReason"].(string); ok {
		out.InvalidReason = r
	}

	// 两期版本号：结果必须能追溯到"哪一版 DTM 算的"，否则改了点集重算后
	// 老报表里的数字就再也解释不清了。
	if d, err := s.repo.DtmGet(ctx, mineID, out.UpperDtmID); err == nil {
		out.UpperDtmVersion = d.VersionNo
	}
	if d, err := s.repo.DtmGet(ctx, mineID, out.LowerDtmID); err == nil {
		out.LowerDtmVersion = d.VersionNo
	}

	if layers != nil {
		var clip, fill float64
		for _, l := range layers {
			out.Layers = append(out.Layers, LayerView{
				Seq: l.Seq, LayerFrom: trimNum(l.LayerFrom), LayerTo: trimNum(l.LayerTo),
				IsLastClosed: l.IsLastClosed,
				ClipVolume:   money(l.ClipVolume), FillVolume: money(l.FillVolume), NetVolume: money(l.NetVolume),
			})
			clip += l.ClipVolume
			fill += l.FillVolume
		}
		if len(layers) > 0 {
			scale := math.Max(1, math.Abs(v.ClipVolume)+math.Abs(v.FillVolume))
			out.LayerSumMatches = math.Abs(clip-v.ClipVolume)/scale <= 1e-9 &&
				math.Abs(fill-v.FillVolume)/scale <= 1e-9
		}
	}

	// 两法互校：找同一对上下期 DTM 的另一种方法结果，不重算。
	pairs, err := s.repo.VolumeByPair(ctx, mineID, out.UpperDtmID, out.LowerDtmID)
	if err == nil {
		for i := range pairs {
			if pairs[i].ID == v.ID || pairs[i].Method == v.Method {
				continue
			}
			base := math.Max(1, math.Abs(v.NetVolume))
			diff := math.Abs(pairs[i].NetVolume-v.NetVolume) / base
			out.CrossCheck = &CrossCheckView{
				VolumeID: pairs[i].ID, Method: pairs[i].Method,
				NetVolume: money(pairs[i].NetVolume), DiffPct: round4(diff * 100),
				WithinTol:  diff <= s.cfg.VolumeDiffThreshold,
				ComparedAt: pairs[i].CreatedAt.Format(time.RFC3339),
			}
			break
		}
	}
	return out
}

// loadMesh 读取某 DTM 的全部分块并合并成一份索引网格。
func (s *Service) loadMesh(ctx context.Context, mineID, dtmID int64) (geom.TriMesh, int, error) {
	metas, err := s.repo.ChunkMetaByDtm(ctx, mineID, dtmID)
	if err != nil {
		return geom.TriMesh{}, 0, errs.New(errs.CodeInternal, "读取分块清单失败").Wrap(err)
	}
	if len(metas) == 0 {
		return geom.TriMesh{}, 0, errs.New(errs.CodeBadParam, "DTM 没有分块数据，无法参与计算")
	}

	mesh := geom.TriMesh{}
	for i := range metas {
		c, err := s.repo.ChunkGet(ctx, mineID, metas[i].ID)
		if err != nil {
			return geom.TriMesh{}, 0, errs.New(errs.CodeInternal, "读取分块失败").Wrap(err)
		}
		payload, err := s.loadChunkPayload(ctx, mineID, c)
		if err != nil {
			return geom.TriMesh{}, 0, err
		}
		m, _, err := geom.DecodeTin(payload)
		if err != nil {
			return geom.TriMesh{}, 0, errs.New(errs.CodeStorageUnavail,
				fmt.Sprintf("分块 #%d 解码失败", c.ChunkNo)).Wrap(err)
		}
		off := uint32(len(mesh.Vertices))
		mesh.Vertices = append(mesh.Vertices, m.Vertices...)
		for _, f := range m.Faces {
			mesh.Faces = append(mesh.Faces, [3]uint32{f[0] + off, f[1] + off, f[2] + off})
		}
		if len(mesh.Faces) > maxVolumeFaces {
			return geom.TriMesh{}, 0, errs.New(errs.CodeDtmTooMany, fmt.Sprintf(
				"三角面数超过体积算量上限 %d（当前已 %d），请先用裁剪把范围缩小", maxVolumeFaces, len(mesh.Faces)))
		}
	}
	return mesh, len(metas), nil
}

// ===== 工具 =====

// parseWKTToRings 把交集 WKT 转成 calc 的环表示。
func parseWKTToRings(wkt string) ([][]calc.Point2D, error) {
	raw, err := geom.ParsePolygonWKT(wkt)
	if err != nil {
		return nil, err
	}
	out := make([][]calc.Point2D, 0, len(raw))
	for _, r := range raw {
		ring := make([]calc.Point2D, 0, len(r))
		for _, p := range r {
			ring = append(ring, calc.Point2D{E: p[0], N: p[1]})
		}
		out = append(out, ring)
	}
	return out, nil
}

// samplerBucket 采样索引的桶边长：按网格对角线 / 64 自适应，限定 5~200 m。
func samplerBucket(mesh geom.TriMesh) float64 {
	min, max, ok := mesh.Bounds()
	if !ok {
		return 50
	}
	d := math.Hypot(max[0]-min[0], max[1]-min[1]) / 64
	if d < 5 {
		d = 5
	}
	if d > 200 {
		d = 200
	}
	return d
}

// sampleGapError 采样失败比例超过 5% 时拒绝（ALG-18 60011）。
func sampleGapError(st calc.VolumeStats) error {
	total := st.CellCount + st.FilteredCells + st.SkippedCells
	if total == 0 || st.SkippedCells == 0 {
		return nil
	}
	ratio := float64(st.SkippedCells) / float64(total)
	if ratio > sampleGapTolerance {
		return errs.New(errs.CodeVolumeSampleGap, fmt.Sprintf(
			"有 %.1f%% 的格无法在两期 DTM 上采到高程（上限 %.0f%%），请检查两期边界是否对齐或补测空洞区域",
			ratio*100, sampleGapTolerance*100))
	}
	return nil
}

// translateLayerError 把分层 DSL 错误翻成业务错误码（语法 60003 / 语义 60008）。
// 返回具体类型 *errs.Error：受理阶段的校验要把它直接回给 HTTP 层。
func translateLayerError(err error) *errs.Error {
	var de *calc.LayerDSLError
	if errors.As(err, &de) {
		code := errs.CodeExprSyntax
		if de.Semantic {
			code = errs.CodeLayerSemantic
		}
		return errs.New(code, de.Error())
	}
	return errs.New(errs.CodeExprSyntax, "分层表达式解析失败："+err.Error())
}

func autoVolumeCode(method string) string {
	suffix := make([]byte, 3)
	if _, err := rand.Read(suffix); err != nil {
		log.Printf("[webmine][surface] 生成体积编号随机后缀失败: %v", err)
	}
	return fmt.Sprintf("VOL-%s-%s-%s", strings.ToUpper(method),
		time.Now().Format("20060102"), strings.ToUpper(hex.EncodeToString(suffix)))
}

// money 体积数值统一 6 位小数（numeric(20,6) 的精度，不多不少）。
func money(v float64) string { return strconv.FormatFloat(v, 'f', 6, 64) }

// trimNum 高程/参数数值去掉无意义的尾零（1100.000 → "1100.000"，保留 3 位）。
func trimNum(v float64) string { return strconv.FormatFloat(v, 'f', 3, 64) }

func round6(v float64) float64 { return math.Round(v*1e6) / 1e6 }

func round4(v float64) float64 { return math.Round(v*1e4) / 1e4 }
