// balance_service.go 土方平衡（B-05 / ALG-19 / F-D10）。
//
// 流程：
//
//	POST /surface/balances → 校验 DTM 可用 → 求计算范围 → 生成编号 → 提交 surface.balance 任务
//	任务：加载该 DTM 三角网 → 二分求平衡标高（或按指定标高直接算）→ 一个事务落库
//
// 四个刻意取舍：
//
//  1. **算法层不做 minThickness 过滤**（见 pkg/calc/balance.go 文件头）。
//     体积算量里的薄层过滤对"求差"是降噪，对"挖填分开统计"是引入偏差：
//     挖侧被滤掉的薄层比填侧多，平衡点就会系统性偏移。宁可多算，不能让两侧不同口径。
//
//  2. **未收敛不报错**。设计 EX-50 要求"输出最接近标高 + 残差"；做成硬失败
//     用户拿不到任何数字，反而不知道该把边界往哪调。结果里 isConverged=false
//     + balanceError 一起给，前端据此标黄条。
//
//  3. **绝不宣称"完全平衡"**（F-D10 规则②）。任何返回都给 balanceError，
//     平衡标高是二分逼近值，写"挖填相等"是谎话。
//
//  4. **只落一条结果、不预落行**。srf_balance 没有 status 列，先插"计算中"
//     会留下一个全 0 的结果，而用户看不出它没算完——因此 202 只回 taskId，
//     balanceId 在任务的 resultRef 里给（与 B-04 同一套处理）。
package surface

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/platform/task"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// TypeBalanceCalc 土方平衡任务类型（设计 3.4.3：surface.balance；DDL 早有 srf_balance，此前无任务）。
const TypeBalanceCalc = "surface.balance"

// 目标模式（与 srf_balance.ck_balance_mode 的白名单对齐）。
const (
	BalanceTargetBalance   = "balance"
	BalanceTargetElevation = "elevation"
)

const (
	// balanceRelTolDefault 平衡收敛的相对误差阈值（设计 surface.balanceTolerance 默认 0.5%）。
	// 为什么是 0.5% 而不是更小：这个量级下挖填差的绝对值已经小于外业测量的重复精度，
	// 再往下求只是把浮点噪声迭代出来。
	balanceRelTolDefault = 0.005
	// balanceMaxIterDefault 二分迭代上限（设计 surface.balanceMaxIterations）。
	// 30 轮把区间缩小到 2^-30 ≈ 十亿分之一，远超任何实测精度。
	balanceMaxIterDefault = 30
)

// BalanceRequest 土方平衡请求。
type BalanceRequest struct {
	ProjectID *int64 `json:"projectId"`
	Code      string `json:"code"`
	DtmID     int64  `json:"dtmId"`
	// BoundaryWKT 计算范围；为空表示取 DTM 自身边界
	BoundaryWKT string `json:"boundaryWkt"`
	// TargetMode balance=求平衡标高（默认）/ elevation=验算指定标高
	TargetMode string `json:"targetMode"`
	// TargetElevation 指定标高（仅 elevation 模式）；用指针以区分"没填"与"填了 0"
	TargetElevation *float64 `json:"targetElevation"`
	// Tolerance 相对误差阈值；0 表示用服务端默认
	Tolerance float64 `json:"tolerance"`
}

// BalanceStartResult 受理响应（无 balanceId，理由见文件头第 4 条）。
type BalanceStartResult struct {
	TaskID int64 `json:"taskId"`
	// BalanceID 仅同步装配（无任务服务）时给——集成测试走这条路
	BalanceID  int64  `json:"balanceId,omitempty"`
	Code       string `json:"code"`
	TargetMode string `json:"targetMode"`
	Status     string `json:"status"`
}

// BalanceView 平衡结果视图（数值用字符串保留落库精度）。
type BalanceView struct {
	ID        int64  `json:"id"`
	Code      string `json:"code"`
	ProjectID *int64 `json:"projectId"`
	DtmID     int64  `json:"dtmId"`
	DtmCode   string `json:"dtmCode"`
	// DtmVersion 结果必须能追溯到"哪一版 DTM 算的"
	DtmVersion int `json:"dtmVersion"`

	TargetMode       string  `json:"targetMode"`
	TargetElevation  *string `json:"targetElevation,omitempty"`
	BalanceElevation string  `json:"balanceElevation"`

	ClipVolume   string `json:"clipVolume"`
	FillVolume   string `json:"fillVolume"`
	NetVolume    string `json:"netVolume"`
	BalanceError string `json:"balanceError"`
	// BalanceErrorPct 相对误差百分比，前端直接显示"误差 0.42%"
	BalanceErrorPct float64 `json:"balanceErrorPct"`

	Iterations  int  `json:"iterations"`
	IsConverged bool `json:"isConverged"`
	// TolHit 是否达到请求的容差（未收敛时 false，界面上要明说）
	Tolerance float64 `json:"tolerance"`

	Boundary       string  `json:"boundaryWkt,omitempty"`
	BoundaryArea   float64 `json:"boundaryArea"`
	BoundarySource string  `json:"boundarySource"`

	Params  map[string]any `json:"params"`
	IsValid bool           `json:"isValid"`
	// InvalidReason 输入 DTM 变更后为失效原因（界面标黄条）
	InvalidReason string    `json:"invalidReason,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
	CreatedBy     int64     `json:"createdBy"`
}

// balanceTaskParams 任务参数（落 task.params，worker 与集成测试共用）。
type balanceTaskParams struct {
	DtmID           int64    `json:"dtmId"`
	ProjectID       *int64   `json:"projectId,omitempty"`
	BoundaryWKT     string   `json:"boundaryWkt,omitempty"`
	TargetMode      string   `json:"targetMode"`
	TargetElevation *float64 `json:"targetElevation,omitempty"`
	Tolerance       float64  `json:"tolerance,omitempty"`
	Code            string   `json:"code"`
	CreatedBy       int64    `json:"createdBy"`
}

// StartBalance 受理土方平衡计算。
func (s *Service) StartBalance(ctx context.Context, mineID, userID int64, in BalanceRequest) (*BalanceStartResult, error) {
	if e := ValidateBalance(&in); e != nil {
		return nil, e
	}

	// 受理阶段就拦掉"DTM 不可用"：让用户等 30 秒再看到"构网还没完"是最差的体验。
	d, err := s.repo.DtmGet(ctx, mineID, in.DtmID)
	if err != nil {
		if err == ErrNotFound {
			return nil, notFound("DTM")
		}
		return nil, err
	}
	if d.Status != "ready" {
		return nil, errs.New(errs.CodeStateConflict,
			fmt.Sprintf("DTM %s 当前状态为 %s，做土方平衡前必须 ready", d.Code, d.Status))
	}
	if len(d.Boundary) == 0 {
		return nil, errs.New(errs.CodeBadParam,
			fmt.Sprintf("DTM %s 没有有效边界，无法确定计算范围", d.Code))
	}

	// 计算范围：用户给了就与 DTM 边界求交，没给就用 DTM 边界。
	// 受理阶段先求一次：范围与 DTM 不相交时任务注定失败，此刻回 400 还能说清原因。
	if _, area, _, berr := s.repo.BalanceBoundary(ctx, mineID, in.DtmID, in.BoundaryWKT); berr != nil || area <= 0 {
		if berr != nil && berr != ErrNotFound {
			return nil, errs.New(errs.CodeInternal, "求计算范围失败").Wrap(berr)
		}
		msg := "DTM 边界为空或退化，无法确定计算范围"
		if strings.TrimSpace(in.BoundaryWKT) != "" {
			msg = "指定的计算范围与该 DTM 没有重叠区，无法计算（请核对外边界坐标）"
		}
		return nil, errs.New(errs.CodeDtmNoOverlap, msg)
	}

	code := strings.TrimSpace(in.Code)
	if code == "" {
		code = autoBalanceCode()
	}
	tol := in.Tolerance
	if tol <= 0 {
		tol = balanceRelTolDefault
	}
	p := balanceTaskParams{
		DtmID: in.DtmID, ProjectID: in.ProjectID, BoundaryWKT: in.BoundaryWKT,
		TargetMode: in.TargetMode, TargetElevation: in.TargetElevation,
		Tolerance: tol, Code: code, CreatedBy: userID,
	}

	res := &BalanceStartResult{Code: code, TargetMode: p.TargetMode, Status: "queued"}
	if s.tasks == nil {
		// 无任务服务（集成测试/降级装配）：同步算，语义与异步一致。
		id, err := s.ExecuteBalance(ctx, mineID, p, nil)
		if err != nil {
			return nil, err
		}
		res.Status = "ready"
		res.BalanceID = id
		return res, nil
	}

	params := map[string]any{
		"dtmId": p.DtmID, "projectId": p.ProjectID, "boundaryWkt": p.BoundaryWKT,
		"targetMode": p.TargetMode, "tolerance": p.Tolerance,
		"code": p.Code, "createdBy": p.CreatedBy,
	}
	if p.TargetElevation != nil {
		params["targetElevation"] = *p.TargetElevation
	}
	taskID, _, terr := s.tasks.Submit(ctx, task.Submit{
		Type: TypeBalanceCalc, Title: "土方平衡：" + code,
		Params:    params,
		ProjectID: p.ProjectID,
		// 幂等键带标高与容差：同一请求 24h 内复用任务；换个标高重算是新任务。
		IdemExtra: fmt.Sprintf("%s|%d|%s|%.4f|%.6f", p.Code, p.DtmID, p.TargetMode, derefF(p.TargetElevation), p.Tolerance),
	})
	if terr != nil {
		return nil, errs.New(errs.CodeInternal, "土方平衡任务提交失败").Wrap(terr)
	}
	res.TaskID = taskID
	return res, nil
}

// ExecuteBalance 同步执行土方平衡（任务处理器与集成测试共用）。
func (s *Service) ExecuteBalance(ctx context.Context, mineID int64, p balanceTaskParams, progress func(percent int, stage string)) (int64, error) {
	report := func(pc int, stage string) {
		if progress != nil {
			progress(pc, stage)
		}
	}
	report(5, "校验 DTM")

	d, err := s.repo.DtmGet(ctx, mineID, p.DtmID)
	if err != nil {
		if err == ErrNotFound {
			return 0, notFound("DTM")
		}
		return 0, err
	}
	if d.Status != "ready" {
		return 0, errs.New(errs.CodeStateConflict,
			fmt.Sprintf("DTM %s 当前状态为 %s，做土方平衡前必须 ready", d.Code, d.Status))
	}

	report(15, "求计算范围")
	wkt, area, parts, err := s.repo.BalanceBoundary(ctx, mineID, p.DtmID, p.BoundaryWKT)
	if err != nil {
		if err == ErrNotFound {
			return 0, errs.New(errs.CodeDtmNoOverlap, "DTM 边界为空或退化，无法确定计算范围")
		}
		return 0, errs.New(errs.CodeInternal, "求计算范围失败").Wrap(err)
	}
	if area <= 0 {
		return 0, errs.New(errs.CodeDtmNoOverlap, "计算范围面积为 0，无法计算土方量")
	}
	rings, err := parseWKTToRings(wkt)
	if err != nil {
		return 0, errs.New(errs.CodeInternal, "解析计算范围失败").Wrap(err)
	}

	report(30, "加载三角网")
	mesh, chunks, err := s.loadMesh(ctx, mineID, p.DtmID)
	if err != nil {
		return 0, err
	}

	tol := p.Tolerance
	if tol <= 0 {
		tol = balanceRelTolDefault
	}
	opt := calc.BalanceOptions{Tolerance: tol, MaxIterations: balanceMaxIterDefault}

	var res calc.BalanceResult
	switch p.TargetMode {
	case BalanceTargetElevation:
		if p.TargetElevation == nil {
			return 0, errs.New(errs.CodeBadParam, "指定标高模式缺少 targetElevation")
		}
		report(60, fmt.Sprintf("按指定标高 %.3f m 计算挖填", *p.TargetElevation))
		st, cerr := calc.PlaneCutFill(mesh.Vertices, mesh.Faces, rings, *p.TargetElevation)
		if cerr != nil {
			return 0, errs.New(errs.CodeBadParam, "挖填计算失败："+cerr.Error()).Wrap(cerr)
		}
		// 指定标高是"验算"，不存在迭代；收敛与否只取决于这一点的相对误差是否在容差内。
		res = calc.BalanceResult{
			Elevation: *p.TargetElevation, Stats: st, Error: st.RelError(),
			Iterations: 0, Converged: st.RelError() <= tol,
		}
	default:
		report(60, "二分求平衡标高")
		res, err = calc.SolveBalanceElevation(mesh.Vertices, mesh.Faces, rings, opt)
		if err != nil {
			return 0, errs.New(errs.CodeBadParam, "求平衡标高失败："+err.Error()).Wrap(err)
		}
	}
	if !res.Stats.AreaIsFinite() {
		// 面积为 0 却算出了体积，或者面积是 NaN —— 都说明三角网与范围对不上。
		// 这种结果宁可不落库：一条"挖填几百万方、影响面积 0 平方米"的记录比没有记录更危险。
		return 0, errs.New(errs.CodeDtmNoOverlap,
			"计算范围与三角网没有重叠的三角面（DTM 边界与实际网格可能不一致），无法计算土方量")
	}

	report(90, "写入平衡结果")
	id, err := s.saveBalance(ctx, mineID, p, d, wkt, area, parts, res, chunks, tol)
	if err != nil {
		return 0, err
	}
	// 只对"求平衡"记未收敛日志：指定标高模式本来就不是来找平衡点的，
	// 挖填不等是正常结果（第 0 轮就"未收敛"会让人以为迭代出故障了）。
	if p.TargetMode != BalanceTargetElevation && !res.Converged {
		log.Printf("[webmine][surface] 土方平衡 %s 未收敛：%d 轮后误差 %.6f%%（容差 %.4f%%），已返回最接近标高 %.3f",
			p.Code, res.Iterations, res.Error*100, tol*100, res.Elevation)
	}
	report(100, "土方平衡完成")
	return id, nil
}

// saveBalance 一个事务写结果（同编号先删后插，重算幂等）。
func (s *Service) saveBalance(ctx context.Context, mineID int64, p balanceTaskParams, d *Dtm,
	wkt string, area float64, parts int, res calc.BalanceResult, chunkCount int, tol float64) (int64, error) {

	boundarySource := "dtm"
	if strings.TrimSpace(p.BoundaryWKT) != "" {
		boundarySource = "user"
	}
	params := map[string]any{
		"boundarySource": boundarySource,
		"boundaryArea":   round6(area),
		"boundaryParts":  parts,
		"tolerance":      tol,
		"maxIterations":  balanceMaxIterDefault,
		"dtmCode":        d.Code,
		"dtmVersion":     d.VersionNo,
		"faceCount":      d.FaceCount,
		"chunks":         chunkCount,
		"targetMode":     p.TargetMode,
		// 挖填守恒自检：净方量 = 挖 − 填，必须与这两个数一致（差一位说明符号写反了）
		"netVolume": round6(res.Stats.Net()),
		// 投影面积是诊断量：它与 boundaryArea 有明显差时说明范围裁剪不干净
		"coveredArea": round6(res.Stats.Area),
		"areaDiff":    round6(res.Stats.Area - area),
	}
	if p.TargetElevation != nil {
		params["targetElevation"] = *p.TargetElevation
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return 0, errs.New(errs.CodeInternal, "序列化计算参数失败").Wrap(err)
	}

	elev := round3(res.Elevation)
	rec := &Balance{
		MineID: mineID, ProjectID: p.ProjectID, Code: p.Code, DtmID: p.DtmID,
		Boundary:         polygonWKT(wkt),
		TargetMode:       p.TargetMode,
		BalanceElevation: &elev,
		ClipVolume:       round6(res.Stats.Clip),
		FillVolume:       round6(res.Stats.Fill),
		// 落库列是 numeric(12,6)：相对误差量级很小（1e-3），6 位小数足够；
		// 这里不做百分比换算，存原始比值，视图层再乘 100。
		BalanceError: round6(res.Error),
		Iterations:   res.Iterations,
		IsConverged:  res.Converged,
		Params:       raw,
		IsValid:      true,
		CreatedBy:    p.CreatedBy,
	}
	if p.TargetMode == BalanceTargetElevation && p.TargetElevation != nil {
		te := round3(*p.TargetElevation)
		rec.TargetElevation = &te
	}

	var id int64
	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 同编号重算：先删旧行再插。与体积结果同一套理由——用 upsert 会撞
		// "生成列不能出现在 UPDATE"的坑（本表虽无生成列，但保持一致免得日后加）
		if err := tx.Exec(`DELETE FROM srf_balance WHERE mine_id = ? AND code = ?`, mineID, p.Code).Error; err != nil {
			return err
		}
		if err := s.repo.BalanceInsert(ctx, tx, rec); err != nil {
			return err
		}
		id = rec.ID
		return nil
	})
	if err != nil {
		if isUniqueViolation(err) {
			return 0, errs.New(errs.CodeCodeDup, fmt.Sprintf("平衡结果编号 %q 已存在，请换一个编号", p.Code))
		}
		return 0, errs.New(errs.CodeInternal, "写入平衡结果失败").Wrap(err)
	}
	return id, nil
}

// GetBalance 取平衡结果详情。
func (s *Service) GetBalance(ctx context.Context, mineID, id int64) (*BalanceView, error) {
	b, err := s.repo.BalanceGet(ctx, mineID, id)
	if err != nil {
		if err == ErrNotFound {
			return nil, notFound("土方平衡结果")
		}
		return nil, err
	}
	return s.viewOfBalance(ctx, mineID, b), nil
}

// ListBalances 平衡结果列表。
func (s *Service) ListBalances(ctx context.Context, mineID, projectID, dtmID int64, limit int) ([]BalanceView, error) {
	rows, err := s.repo.BalanceList(ctx, mineID, projectID, dtmID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]BalanceView, 0, len(rows))
	for i := range rows {
		out = append(out, *s.viewOfBalance(ctx, mineID, &rows[i]))
	}
	// 空集合必须回 []（PG-42 事故：null 会让前端 .filter() 直接崩）
	return nonNil(out), nil
}

// DeleteBalance 删除平衡结果（硬删；结果表无软删列，重算算错时靠它纠错）。
func (s *Service) DeleteBalance(ctx context.Context, mineID, id int64) error {
	var n int64
	if err := s.repo.DB().WithContext(ctx).Raw(
		`SELECT COUNT(*) FROM srf_balance WHERE id = ? AND mine_id = ?`, id, mineID).Scan(&n).Error; err != nil {
		return errs.New(errs.CodeInternal, "查询平衡结果失败").Wrap(err)
	}
	if n == 0 {
		return notFound("土方平衡结果")
	}
	if err := s.repo.DB().WithContext(ctx).Exec(
		`DELETE FROM srf_balance WHERE id = ? AND mine_id = ?`, id, mineID).Error; err != nil {
		return errs.New(errs.CodeInternal, "删除平衡结果失败").Wrap(err)
	}
	return nil
}

// viewOfBalance 组装视图。
func (s *Service) viewOfBalance(ctx context.Context, mineID int64, b *Balance) *BalanceView {
	out := &BalanceView{
		ID: b.ID, Code: b.Code, ProjectID: b.ProjectID, DtmID: b.DtmID,
		TargetMode:   b.TargetMode,
		ClipVolume:   money(b.ClipVolume),
		FillVolume:   money(b.FillVolume),
		NetVolume:    money(b.ClipVolume - b.FillVolume),
		BalanceError: money(b.BalanceError),
		// 前端要的是"误差 0.42%"，不是 0.004200；换算一次，避免三个页面各乘一次 100
		BalanceErrorPct: round4(b.BalanceError * 100),
		Iterations:      b.Iterations, IsConverged: b.IsConverged,
		IsValid: b.IsValid, CreatedAt: b.CreatedAt, CreatedBy: b.CreatedBy,
	}
	if b.BalanceElevation != nil {
		out.BalanceElevation = trimNum(*b.BalanceElevation)
	}
	if b.TargetElevation != nil {
		t := trimNum(*b.TargetElevation)
		out.TargetElevation = &t
	}
	if len(b.Boundary) > 0 {
		out.Boundary = string(b.Boundary)
	}

	out.Params = map[string]any{}
	if len(b.Params) > 0 {
		_ = json.Unmarshal(b.Params, &out.Params)
	}
	if v, ok := out.Params["tolerance"].(float64); ok {
		out.Tolerance = v
	}
	if v, ok := out.Params["boundaryArea"].(float64); ok {
		out.BoundaryArea = v
	}
	if v, ok := out.Params["boundarySource"].(string); ok {
		out.BoundarySource = v
	}
	if v, ok := out.Params["invalidReason"].(string); ok {
		out.InvalidReason = v
	}

	// DTM 编号/版本：结果必须能追溯到"哪一版图形算出来的"
	if d, err := s.repo.DtmGet(ctx, mineID, b.DtmID); err == nil {
		out.DtmCode = d.Code
		out.DtmVersion = d.VersionNo
	} else if v, ok := out.Params["dtmCode"].(string); ok {
		// DTM 已被删（srf_balance.dtm_id 是 ON DELETE CASCADE，理论上不会走到这里）：
		// 退回用 params 里留的编号，至少还知道这条记录原本基于什么。
		out.DtmCode = v
		if n, ok := out.Params["dtmVersion"].(float64); ok {
			out.DtmVersion = int(n)
		}
	}
	return out
}

// autoBalanceCode 生成平衡结果编号：BAL-20261124-A1B2C3。
func autoBalanceCode() string {
	suffix := make([]byte, 3)
	if _, err := rand.Read(suffix); err != nil {
		log.Printf("[webmine][surface] 生成平衡编号随机后缀失败: %v", err)
	}
	return fmt.Sprintf("BAL-%s-%s", time.Now().Format("20060102"), strings.ToUpper(hex.EncodeToString(suffix)))
}

// derefF 取指针值，nil 记 0（只用于幂等键拼接）。
func derefF(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}
