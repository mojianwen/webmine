// clip_service.go 岔口先裁剪后计量（ALG-24 / BR-32 / API-145、API-146 / PG-63）。
//
// 这条链的顺序不能反，反了会出两种不同的错：
//
//	先合并再裁剪（正确）：交叉处是一块共享体积，裁掉它，两条巷道各自只算自己那份；
//	不合并直接裁剪：交叠面是破的，"差集"会把对面那条巷道的侧壁也切掉一块，
//	                 体积看着变小了、还挺像"扣掉了重叠"。
//
// 口径上与设计文档的两处偏离，都在代码里就地说清：
//
//	① 设计写 method='solid'，而 sur_quantity 的 CHECK 白名单是
//	   ('section_area','solid_volume')。写 'solid' 会撞 23514 整批 500，
//	   所以用 'solid_volume'。
//	② 设计写 flow 是"落 sur_junction_clip 然后写计量"，本实现把两者放在同一个
//	   事务里。分开写的话，任务在中途失败会留下"有裁剪留痕、没有计量"的状态，
//	   而裁剪已经把 target 的几何改了——事后既没法重算，也说不清计量去哪了。
package survey

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/platform/task"
	"github.com/daoyuntech/webmine/pkg/geom"
)

// TypeJunctionClip 岔口裁剪的任务类型。
const TypeJunctionClip = "survey.junction.clip"

const (
	// clipAbsTolerance ALG-24 C1 的绝对下限（m³）：小实体没有相对量可用，仍卡 1 cm³ 级。
	clipAbsTolerance = 0.01
	// clipRelTolerance ALG-24 C1 的相对容差。
	//
	// C1 拿「求交量」和「差集量」互校，而这两条路径是两次独立的 SFCGAL 布尔：
	// 三维布尔会重剖三角面并做坐标取整，结果体积不可能逐位相等。实测 4,080 m³
	// 的主巷差 0.301 m³（相对 7.4e-5），属正常离散噪声，不是实现错误。
	//
	// 原写法是绝对 0.01 m³：对 4,080 m³ 相当于要求 2.5e-6 相对精度，比双精度
	// 布尔的可达精度还紧两个数量级 → 换任何真实尺寸的实体都必失败（70015），
	// 任务重试 3 次后进死信。故改成 max(绝对下限, 1e-4×before)：
	// 既留下 1.36 倍于实测噪声的余量，又比业务验收容差（0.5%）紧 50 倍——
	// 换错实体、拿错卷、少算一块壳这类真错（误差 ≥1%）照样拦得住。
	clipRelTolerance = 1e-4
	// maxOverlapSolids 一次最多裁几个交叠实体。
	maxOverlapSolids = 20
)

// clipTolerance 返回本次裁剪允许的三列偏差（m³）。按裁剪前体积放宽：
// 大实体用相对容差，小实体退回绝对下限。
func clipTolerance(before float64) float64 {
	if v := clipRelTolerance * math.Abs(before); v > clipAbsTolerance {
		return v
	}
	return clipAbsTolerance
}

// ClipRequest API-145 请求体。
type ClipRequest struct {
	ProjectID       int64   `json:"projectId"`
	TargetSolidID   int64   `json:"targetSolidId"`
	OverlapSolidIDs []int64 `json:"overlapSolidIds"`
	// PeriodName 验收期次（YYYY-MM）。留空取当月。
	PeriodName  string `json:"periodName"`
	SupportType string `json:"supportType"`
	SupportQty  string `json:"supportQty"`
}

// ClipStart API-145 的 202 响应。
type ClipStart struct {
	TaskID        int64   `json:"taskId"`
	TargetSolidID int64   `json:"targetSolidId"`
	OverlapIDs    []int64 `json:"overlapSolidIds"`
	// Warnings 提交阶段就能判出来的提示（比如"这次没传交叠实体，系统自动检出 N 条"）。
	Warnings []string `json:"warnings"`
}

type clipTaskParams struct {
	ProjectID       int64   `json:"projectId"`
	TargetSolidID   int64   `json:"targetSolidId"`
	OverlapSolidIDs []int64 `json:"overlapSolidIds"`
	Period          string  `json:"period"`
	SupportType     string  `json:"supportType"`
	SupportQty      string  `json:"supportQty"`
}

// ClipResult 任务结果。
type ClipResult struct {
	ClipIDs      []int64  `json:"clipIds"`
	QuantityID   int64    `json:"quantityId"`
	VolumeBefore float64  `json:"volumeBefore"`
	ClipVolume   float64  `json:"clipVolume"`
	VolumeAfter  float64  `json:"volumeAfter"`
	IsClipped    bool     `json:"isClipped"`
	Warnings     []string `json:"warnings"`
}

// ClipJunction 提交岔口裁剪（API-145，异步 202）。
func (s *Service) ClipJunction(
	ctx context.Context, mineID, userID int64, in ClipRequest,
) (*ClipStart, error) {
	if in.TargetSolidID <= 0 {
		return nil, errs.New(errs.CodeBadParam, "targetSolidId 必填")
	}
	overlaps := dedupeIDs(in.OverlapSolidIDs)
	for _, id := range overlaps {
		if id == in.TargetSolidID {
			// 自己减自己没有意义，而且 CG_3DDifference 会算出 0 体积，
			// 走到后面成了"交叠实体把目标吃光"的 70011——用户看到的是
			// 一个完全不相关的错误信息。
			return nil, errs.New(errs.CodeBadParam, "overlapSolidIds 不能包含目标实体自身")
		}
	}
	if len(overlaps) > maxOverlapSolids {
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
			"一次最多裁剪 %d 个交叠实体，本次 %d 个", maxOverlapSolids, len(overlaps)))
	}

	period := strings.TrimSpace(in.PeriodName)
	if period == "" {
		period = time.Now().Format("2006-01")
	}
	if err := periodPattern(period); err != nil {
		return nil, errs.New(errs.CodeBadParam, err.Error())
	}

	target, err := s.repo.GetClippableSolid(ctx, mineID, in.TargetSolidID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, notFound("巷道实体")
		}
		return nil, err
	}
	if target.Status != "ready" {
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
			"实体 %s 当前状态是 %s：只有 ready 的实体才能裁剪和计量", target.Code, target.Status))
	}
	if target.GeomWKT == "" {
		return nil, errs.New(errs.CodeBadParam,
			"该实体没有几何数据：请先在 PG-62 重新生成实体")
	}
	// 闸门（ALG-24 步骤 1）：出口检查没通过不允许裁剪，更不允许计量。
	// 放在提交阶段而不是任务里：用户要等一次异步往返才知道"没资格裁"，
	// 而这条判断只看一个布尔，没有任何理由异步。
	if !target.ExitCheckPassed {
		return nil, exitGateError(ctx, s, mineID, in.TargetSolidID)
	}
	// 多壳实体同样在提交阶段挡住：SFCGAL 的布尔运算要求单壳，放进去只会在
	// 任务里抛一句 CGAL 英文。这条也一样只看一个整数，没有理由异步。
	if target.ShellCount > 1 {
		return nil, errs.New(errs.CodeSolidBooleanFail, fmt.Sprintf(
			"实体 %s 已被裁成 %d 块互不相连的碎块，不能再参与三维布尔运算："+
				"请先在拓扑合并里把碎块归并，或重新生成该实体",
			target.Code, target.ShellCount))
	}

	out := &ClipStart{
		TargetSolidID: in.TargetSolidID, OverlapIDs: overlaps, Warnings: []string{},
	}

	// 没传交叠实体时不等于"没有交叠"：系统要自己查一遍。查出来有 → 70008
	// （未裁剪就计量）；确实没有 → 允许计量，is_clipped=false。
	if len(overlaps) == 0 {
		th, _ := s.repo.LoadThresholds(ctx, mineID)
		hits, err := s.repo.FindOverlaps(ctx, mineID, in.TargetSolidID, th.OverlapMin)
		if err != nil {
			return nil, errs.New(errs.CodeSolidBooleanFail, "交叠检测失败").Wrap(err)
		}
		if len(hits) > 0 {
			codes := make([]string, 0, len(hits))
			total := 0.0
			for _, h := range hits {
				codes = append(codes, fmt.Sprintf("%s（%.3f m³）", h.Code, h.Volume))
				total += h.Volume
			}
			e := errs.New(errs.CodeClipNotClipped, fmt.Sprintf(
				"目标实体与 %d 条巷道存在交叠（合计 %.3f m³），未裁剪不能计量：%s",
				len(hits), total, strings.Join(codes, "、")))
			e.Details = map[string]any{
				"overlapCount": len(hits), "overlapVolume": roundTo(total, 3),
				"overlapSolidIds": func() []int64 {
					ids := make([]int64, 0, len(hits))
					for _, h := range hits {
						ids = append(ids, h.ID)
					}
					return ids
				}(),
			}
			return nil, e
		}
		out.Warnings = append(out.Warnings,
			"没有传入交叠实体，系统自动检测也没有发现交叠：将按未裁剪直接计量")
	}

	params := clipTaskParams{
		ProjectID: in.ProjectID, TargetSolidID: in.TargetSolidID,
		OverlapSolidIDs: overlaps, Period: period,
		SupportType: in.SupportType, SupportQty: in.SupportQty,
	}
	taskID, _, err := s.tasks.Submit(ctx, task.Submit{
		Type:   TypeJunctionClip,
		Title:  fmt.Sprintf("岔口裁剪 %s（%d 处交叠）", target.Code, len(overlaps)),
		Params: params,
		// 幂等键带期次：同一实体同一期次重复点提交不该跑两遍（第二遍会把
		// 已经裁过的几何再裁一次，体积凭空又少一块）。
		IdemExtra: fmt.Sprintf("clip:%d:%s:%s", in.TargetSolidID, period, strings.Join(toStrings(overlaps), ",")),
	})
	if err != nil {
		return nil, err
	}
	out.TaskID = taskID
	return out, nil
}

// ExecuteClip 真正的裁剪与计量（任务与单测共用）。
func (s *Service) ExecuteClip(
	ctx context.Context, mineID, userID int64, p clipTaskParams,
	report func(percent int, stage string),
) (*ClipResult, error) {
	if report == nil {
		report = func(int, string) {}
	}
	target, err := s.repo.GetClippableSolid(ctx, mineID, p.TargetSolidID)
	if err != nil {
		return nil, err
	}
	// 任务内复核闸门：提交到执行之间用户可能已经把出口改回 pending。
	if !target.ExitCheckPassed {
		return nil, exitGateError(ctx, s, mineID, p.TargetSolidID)
	}
	if target.Volume == nil || *target.Volume <= 0 {
		return nil, errs.New(errs.CodeSolidBooleanFail,
			"目标实体没有有效体积：请先在 PG-62 重新生成实体")
	}
	// 多壳实体不能再参与布尔运算：SFCGAL 的 CG_MakeSolid 对这种输入直接抛
	// "not connected"。这里提前挡住并说清来龙去脉，别让用户在下一次裁剪时
	// 收到一句 CGAL 英文——那看不出是自己上一步把它裁断的。
	if target.ShellCount > 1 {
		return nil, errs.New(errs.CodeSolidBooleanFail, fmt.Sprintf(
			"实体 %s 已被裁成 %d 块互不相连的碎块，不能再参与三维布尔运算："+
				"请先在拓扑合并里把碎块归并，或重新生成该实体",
			target.Code, target.ShellCount))
	}

	th, _ := s.repo.LoadThresholds(ctx, mineID)
	res := &ClipResult{Warnings: []string{}, VolumeBefore: *target.Volume}
	curWKT := target.GeomWKT
	curVol := *target.Volume
	// 壳数随每刀更新：落到库上是"这个实体还能不能再做布尔运算"的依据。
	curShells := target.ShellCount
	if curShells <= 0 {
		curShells = 1
	}

	type pending struct {
		overlapID int64
		before    float64
		clip      float64
	}
	done := make([]pending, 0, len(p.OverlapSolidIDs))
	skipped := 0

	for i, ovID := range p.OverlapSolidIDs {
		report(10+i*60/maxInt(1, len(p.OverlapSolidIDs)), fmt.Sprintf("裁剪 %d/%d", i+1, len(p.OverlapSolidIDs)))
		ov, err := s.repo.GetClippableSolid(ctx, mineID, ovID)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
					"交叠实体 %d 不存在或不属于该矿山", ovID))
			}
			return nil, err
		}
		if ov.GeomWKT == "" {
			return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
				"交叠实体 %s 没有几何数据：请先重新生成它", ov.Code))
		}

		// 交叠体积用"求交"，不用"差集前后相减"：两者在退化输入下的行为不同，
		// 而 C1 的三列闭合校验正是拿它们互校。用一个去算另一个，校验就恒成立、
		// 等于没有校验。
		ovVol, hit, err := s.repo.SolidOverlap(ctx, curWKT, ov.GeomWKT)
		if err != nil {
			return nil, errs.New(errs.CodeSolidBooleanFail,
				"SFCGAL 交叠判定失败：几何退化").Wrap(err)
		}
		if !hit || ovVol < th.OverlapMin {
			// 不相交或交叠小于阈值：不算交叠，不留痕。
			// 这里不写一行 clip_volume=0 的记录：三列同屏时一行 0 会让用户
			// 以为"裁了但没裁掉"，反复重算。
			skipped++
			res.Warnings = append(res.Warnings, fmt.Sprintf(
				"%s 与目标实体无交叠（%.6f m³ < 阈值 %.3f m³），已跳过",
				ov.Code, ovVol, th.OverlapMin))
			continue
		}

		before := curVol
		newWKT, err := s.repo.ClipGeometry(ctx, curWKT, ov.GeomWKT)
		if err != nil {
			return nil, errs.New(errs.CodeClipEmpty, fmt.Sprintf(
				"SFCGAL 差集失败：交叠实体 %s 的几何退化或自交（%v）", ov.Code, err)).Wrap(err)
		}
		// 差集的体积由我们从曲面上量：SFCGAL 的 CG_Volume 要求单壳，
		// 而支巷贯穿主干时差集必然是多壳（主干被切两段），CG_Volume 会直接报错。
		newVol, newShells, err := measureSolidWKT(newWKT)
		if err != nil {
			return nil, errs.New(errs.CodeClipEmpty, fmt.Sprintf(
				"交叠实体 %s 把目标实体裁出了破面（差集结果不闭合）：%v", ov.Code, err)).Wrap(err)
		}
		if newShells > 1 {
			res.Warnings = append(res.Warnings, fmt.Sprintf(
				"目标实体被 %s 裁成 %d 块互不相连的碎块（体积按 %d 块的合计计量）；"+
					"该实体此后不能再参与三维布尔运算，需在拓扑合并里重新归并",
				ov.Code, newShells, newShells))
		}
		if newVol <= 0 {
			// C3：裁剪后必须 > 0。≤0 说明交叠实体把目标整个吃掉——真实巷道
			// 不可能出现，多半是两条实体被错误地指着同一段断面。
			return nil, errs.New(errs.CodeClipEmpty, fmt.Sprintf(
				"裁剪后体积 %.6f m³（非正数）：交叠实体 %s（%.3f m³）把目标实体整个吃掉，"+
					"请检查两条实体是否指向了同一段断面",
				newVol, ov.Code, ovVol))
		}
		// C1：三列必须闭合。这里用的是"求交算出来的 clip"与"差集算出来的 after"，
		// 两条路径互相独立，对不上就是实现问题（比如串了 target/overlap），
		// 而不是数据问题——所以是 70015，不是 70010。容差随裁剪前体积放宽，
		// 否则两次 SFCGAL 布尔的取整噪声就能把它顶穿（见 clipRelTolerance）。
		tol := clipTolerance(before)
		if d := math.Abs(newVol - (before - ovVol)); d > tol {
			e := errs.New(errs.CodeClipMismatch, fmt.Sprintf(
				"三列不闭合：裁剪前 %.6f − 裁剪量 %.6f = %.6f，而差集实测裁剪后 %.6f，差 %.6f m³（容差 %.4f）",
				before, ovVol, before-ovVol, newVol, d, tol))
			e.Details = map[string]any{
				"volumeBefore": before, "clipVolume": ovVol,
				"volumeAfter": newVol, "diff": roundTo(d, 6),
			}
			return nil, e
		}

		done = append(done, pending{overlapID: ovID, before: before, clip: ovVol})
		curWKT, curVol, curShells = newWKT, newVol, newShells
	}

	res.VolumeAfter = curVol
	res.ClipVolume = roundTo(res.VolumeBefore-curVol, 6)
	res.IsClipped = len(done) > 0
	if skipped == len(p.OverlapSolidIDs) && len(p.OverlapSolidIDs) > 0 {
		res.Warnings = append(res.Warnings,
			"所有交叠实体都没有实际交叠：目标实体按未裁剪计量")
	}

	report(80, "写计量")
	projectID := p.ProjectID
	var projPtr *int64
	if projectID > 0 {
		projPtr = &projectID
	}
	travIDs := parsePgIntArray(target.MergedTunnelIDs)
	// tunnel_id 必须留空，不能拿导线 id 回填：
	// sur_quantity.tunnel_id 有外键指向 sur_tunnel，而 M5 至今没有 sur_tunnel
	// 的写入路径（见 solid_service.go 文件头）。填 traverse_id 会撞 23503，
	// 整批计量写不进去——而错误信息只会说"违反外键约束 sur_quantity_tunnel_id_fkey"，
	// 看不出是"导线不是巷道"这件事。按巷道分组只能走 solid_id。
	_ = travIDs
	var tunnelID *int64
	var supportType *string
	if st := strings.TrimSpace(p.SupportType); st != "" {
		supportType = &st
	}
	var supportQty *string
	if sq := strings.TrimSpace(p.SupportQty); sq != "" {
		// 用对象而不是裸字符串：support_qty 是 jsonb，裸字符串要走
		// to_jsonb 才合法，而且报表列取值得写成 #>> '{}'，容易错。
		j := fmt.Sprintf(`{"qty":%q}`, sq)
		supportQty = &j
	}

	var clipIDs []int64
	var quantityID int64
	if err := s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 先删旧留痕再写新的：同一实体重复裁剪时，旧的三列会与新的混在
		// 一起，"裁剪前"取到哪一次就成了随机。
		if e := tx.Exec(`DELETE FROM sur_junction_clip
			WHERE mine_id = ? AND target_solid_id = ?`, mineID, p.TargetSolidID).Error; e != nil {
			return e
		}
		for i, d := range done {
			ovID := d.overlapID
			before, clip := roundTo(d.before, 3), roundTo(d.clip, 3)
			id, e := s.repo.InsertClipRow(ctx, tx, &ClipRow{
				TargetSolidID: p.TargetSolidID, OverlapSolidID: &ovID, Seq: i + 1,
				VolumeBefore: &before, ClipVolume: &clip,
			}, mineID, userID)
			if e != nil {
				return e
			}
			clipIDs = append(clipIDs, id)
		}
		if len(done) > 0 {
			if e := s.repo.UpdateSolidAfterClip(ctx, tx, mineID, p.TargetSolidID,
				curWKT, roundTo(curVol, 3), curShells); e != nil {
				return e
			}
		}
		qid, e := s.repo.UpsertQuantity(ctx, tx, mineID, userID, QuantityWrite{
			SolidID: p.TargetSolidID, ProjectID: projPtr, TunnelID: tunnelID,
			Period: p.Period, Volume: roundTo(curVol, 3), IsClipped: len(done) > 0,
			SupportType: supportType, SupportQtyJSON: supportQty,
		})
		if e != nil {
			return e
		}
		quantityID = qid
		return nil
	}); err != nil {
		// 整批失败时原实体保持不动：UpdateSolidAfterClip 也在同一个事务里，
		// 事务回滚后几何与体积都还是裁剪前的值。
		return nil, err
	}

	res.ClipIDs = clipIDs
	res.QuantityID = quantityID
	report(100, "完成")
	return res, nil
}

// ListClips 目标实体的三列明细（PG-63 表格数据源）。
func (s *Service) ListClips(ctx context.Context, mineID, targetID int64) ([]ClipRow, error) {
	if _, err := s.repo.GetSolid(ctx, mineID, targetID); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, notFound("巷道实体")
		}
		return nil, err
	}
	return s.repo.ListClips(ctx, mineID, targetID)
}

// QuantityView 验收工程量视图。
type QuantityView struct {
	ID          int64    `json:"id"`
	Period      string   `json:"period"`
	Volume      *float64 `json:"volume"`
	IsClipped   bool     `json:"isClipped"`
	SolidID     *int64   `json:"solidId"`
	SolidCode   string   `json:"solidCode"`
	TunnelID    *int64   `json:"tunnelId"`
	TunnelName  string   `json:"tunnelName"`
	SupportType string   `json:"supportType,omitempty"`
	Method      string   `json:"method"`
	// 三列同屏（UI-70）：裁剪前 / 裁剪量 / 裁剪后。前两个来自
	// sur_junction_clip 的汇总，第三个就是 volume。
	VolumeBefore *float64 `json:"volumeBefore"`
	ClipVolume   *float64 `json:"clipVolume"`
	CreatedAt    string   `json:"createdAt,omitempty"`
}

// ListQuantities 验收工程量列表（API-146）。
func (s *Service) ListQuantities(
	ctx context.Context, mineID int64, period string, limit, offset int,
) ([]QuantityView, int, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > maxSectionPageSize {
		return nil, 0, errs.New(errs.CodeBadParam, fmt.Sprintf(
			"limit %d 超出上限 %d", limit, maxSectionPageSize))
	}
	if offset < 0 {
		offset = 0
	}
	if period != "" {
		if err := periodPattern(period); err != nil {
			return nil, 0, errs.New(errs.CodeBadParam, err.Error())
		}
	}
	rows, total, err := s.repo.ListQuantities(ctx, mineID, period, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	out := make([]QuantityView, 0, len(rows))
	for _, r := range rows {
		v := QuantityView{
			ID: r.ID, Period: r.Period, Volume: r.Volume, IsClipped: r.IsClipped,
			SolidID: r.SolidID, SolidCode: r.SolidCode, TunnelID: r.TunnelID,
			TunnelName: r.TunnelName, Method: r.Method,
			VolumeBefore: r.VolumeBefore, ClipVolume: r.ClipVolume, CreatedAt: r.CreatedAt,
		}
		if r.SupportType != nil {
			v.SupportType = *r.SupportType
		}
		out = append(out, v)
	}
	return out, total, nil
}

// exitGateError 出口闸门未通过时的错误（70004）。
//
// 文案要给出"还差几条、是什么"，而不是一句"未通过出口检查"：
// 用户下一步的动作取决于它是 pending 还是未确认的假出口，两种处置完全不同
// （前者点确认，后者要画控制线）。
func exitGateError(ctx context.Context, s *Service, mineID, solidID int64) error {
	passed, pending, falseN, err := s.repo.ExitGate(ctx, nil, mineID, solidID)
	if err != nil {
		return err
	}
	if passed {
		// 闸门说通过了却走到这里：只剩"还没跑过检查"这一种可能。
		return errs.New(errs.CodeFakeExit,
			"该实体还没有做过出口检查：请先在 PG-62 执行出口检查并确认出口清单")
	}
	parts := make([]string, 0, 2)
	if pending > 0 {
		parts = append(parts, fmt.Sprintf("%d 处出口待确认", pending))
	}
	if falseN > 0 {
		// 只说"待处置"，不说"未画控制线"：假出口的处置有两条路（确认画线 /
		// 驳回填理由），把话说死会让用户以为只有画线一条路。
		parts = append(parts, fmt.Sprintf("%d 处假出口待处置（确认需画控制线，误判可驳回）", falseN))
	}
	if len(parts) == 0 {
		parts = append(parts, "出口清单未全部确认")
	}
	e := errs.New(errs.CodeFakeExit, fmt.Sprintf(
		"出口检查未通过（%s）：未通过出口检查的实体禁止进入岔口裁剪与计量",
		strings.Join(parts, "，")))
	e.Details = map[string]any{"pending": pending, "unconfirmedFalseExits": falseN}
	return e
}

func toStrings(ids []int64) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, fmt.Sprintf("%d", id))
	}
	return out
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// measureSolidWKT 从一张 PolyhedralSurface 的 WKT 量出体积与壳数。
//
// 为什么不用 SQL 里的 CG_Volume：它对**多壳**输入直接报
//
//	Solid is invalid: PolyhedralSurface (shell) 0 is invalid: not connected
//
// 而"多壳"恰恰是支巷贯穿主干后的必然结果（主干被切成左右两段）。CG_3DUnion
// 与 ST_Volume 死在同一处，三条路都实测过。差集结果本身是闭合流形，散度定理
// 可以直接算且对多壳可加——这段逻辑在 pkg/geom.MeasureSurface 里，这里只是
// 把 WKT 解析与错误归类接上。
//
// 壳数一并返回：调用方要拿它决定"这个实体以后还能不能做布尔运算"。
func measureSolidWKT(wkt string) (volume float64, shells int, err error) {
	verts, faces, err := geom.ParseSurfaceZWKT(wkt)
	if err != nil {
		return 0, 0, err
	}
	st, err := geom.MeasureSurface(verts, faces)
	if err != nil {
		return 0, st.Shells, err
	}
	return st.Volume, st.Shells, nil
}
