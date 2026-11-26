package survey

import (
	"context"
	"math"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// 本文件覆盖 E07 + E08 这条链（出口检查 → 闸门 → 确认 → 裁剪 → 计量）。
// 之所以用一条端到端用例而不是七个互不相干的小用例：设计的 8.6 明确写了
// "E06 → E07 → E08 是一条不能拆的链……少任何一步，验收量系统性偏大或实体是破的"，
// 而"某一步单独测过、串起来不通"恰恰是这条链最容易出的问题。

// crossRig 一套"丁字交叉 + 一个真出口"的造数。
type crossRig struct {
	mainID      int64
	branchID    int64
	neighborID  int64
	mainSolid   int64
	branchSolid int64
}

// addRectSectionsFrom 从里程 start 起按 step 造 n 个矩形断面（2.4×2.4，面积 5.76）。
//
// 为什么不用 addRectSections：那个辅助从 10 m 起量，实体首尾就落在导线
// 端点往里 10 m 处，而出口判定比的是"环心到中线端点"的距离——一上来就有
// 10 m 偏差，整条链会被判成"全是疑似破面"。桩号从 0 起量，首尾断面正好压在
// 导线两端，这才符合"中线端点即设计出口位置"的设计前提。
func addRectSectionsFrom(t *testing.T, svc *Service, mineID, traverseID int64, start, step float64, n int) {
	t.Helper()
	ctx := context.Background()
	for i := 0; i < n; i++ {
		if _, err := svc.AddOffset(ctx, mineID, 1, traverseID, OffsetRequest{
			StationSeq: i + 1, StepDist: start + float64(i)*step,
			LeftDist: 1.2, RightDist: 1.2, UpHeight: 1.4, DownHeight: 1.0,
			SectionType: "rect",
		}); err != nil {
			t.Fatalf("造第 %d 个断面失败：%v", i+1, err)
		}
	}
}

// buildCrossRig 造主干（沿 +E）、支巷（沿 +N）与一条靠在主干首端盖上的
// 相邻巷道（沿 +N，位于 x=−10）。三者断面都是 2.4×2.4 矩形。
//
// 几何布局：
//
//	主干    x ∈ [−10, 30]，端盖在 x=−10 与 x=30
//	支巷    y ∈ [−10, 30]，端盖在 y=−10 与 y=30，与主干在原点相交
//	相邻巷  x = −10，y 方向 −10..30，其中 y=0 的断面正好套住主干的首端盖
//
// 于是主干实体得到"一真一假"两个出口——正是设计算例 P1/P2 的形态。
func buildCrossRig(t *testing.T, svc *Service, mineID int64, merge bool) crossRig {
	t.Helper()
	ctx := context.Background()

	mainID := createTraverseAt(t, svc, mineID, "K2-MAIN", "主运输巷",
		StationInput{StationNo: "M1", E: -10, N: 0, Z: 1000},
		StationInput{StationNo: "M2", E: 30, N: 0, Z: 1000})
	addRectSectionsFrom(t, svc, mineID, mainID, 0, 10, 5)

	branchID := createTraverseAt(t, svc, mineID, "K2-BRANCH", "支巷",
		StationInput{StationNo: "B1", E: 0, N: -10, Z: 1000},
		StationInput{StationNo: "B2", E: 0, N: 30, Z: 1000})
	addRectSectionsFrom(t, svc, mineID, branchID, 0, 10, 5)

	neighborID := createTraverseAt(t, svc, mineID, "K2-NEIGH", "相邻回风巷",
		StationInput{StationNo: "N1", E: -10, N: -10, Z: 1000},
		StationInput{StationNo: "N2", E: -10, N: 30, Z: 1000})
	addRectSectionsFrom(t, svc, mineID, neighborID, 0, 10, 5)

	mainSolid := prepareOneSolid(t, svc, mineID, mainID)
	branchSolid := prepareOneSolid(t, svc, mineID, branchID)

	res, err := svc.ExecuteSolidBuild(ctx, mineID, 1, solidTaskParams{
		MergeCrossing: merge, CheckExits: true,
		Items: []solidBuildItem{
			{TraverseID: mainID, SolidID: mainSolid},
			{TraverseID: branchID, SolidID: branchSolid},
		},
	}, nil)
	if err != nil {
		t.Fatalf("构体失败：%v", err)
	}
	if merge && res.Merged {
		// 合并后只有一条实体，后面的"两条独立实体互裁"就不适用了。
		return crossRig{mainID: mainID, branchID: branchID, neighborID: neighborID,
			mainSolid: res.SolidIDs[0]}
	}
	return crossRig{mainID: mainID, branchID: branchID, neighborID: neighborID,
		mainSolid: mainSolid, branchSolid: branchSolid}
}

// TestIntegrationExitCheckFindsTrueAndFalse 一条实体上同时检出真出口与假出口。
func TestIntegrationExitCheckFindsTrueAndFalse(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	rig := buildCrossRig(t, svc, mineID, false)

	res, err := svc.CheckExits(ctx, mineID, 1, rig.mainSolid)
	if err != nil {
		t.Fatalf("出口检查失败：%v", err)
	}
	if len(res.Exits) != 2 {
		t.Fatalf("主干应检出 2 个出口环，实得 %d 个：%+v", len(res.Exits), res.Exits)
	}
	if res.TrueCount != 1 || res.FalseCount != 1 {
		t.Fatalf("应是一真一假，实得真 %d 假 %d：%+v",
			res.TrueCount, res.FalseCount, res.Exits)
	}
	if res.Passed {
		t.Error("有 1 处假出口且全部 pending 时 exit_check_passed 必须为 false")
	}

	// 真出口必须点明找到了哪条断面——否则用户没法核对他画的控制线连得对不对。
	var trueExit *ExitView
	for i := range res.Exits {
		if !res.Exits[i].IsFalseExit {
			trueExit = &res.Exits[i]
		}
	}
	if trueExit == nil {
		t.Fatal("没找到真出口")
	}
	if !strings.Contains(trueExit.NeighborRef, "section:") {
		t.Errorf("真出口应记录邻居断面，实得 %q", trueExit.NeighborRef)
	}

	// 库里也要真的落了两行
	var n int
	db.Raw(`SELECT count(*) FROM sur_exit_check WHERE mine_id = ? AND solid_id = ?`,
		mineID, rig.mainSolid).Scan(&n)
	if n != 2 {
		t.Errorf("sur_exit_check 应有 2 行，实得 %d", n)
	}
}

// TestIntegrationExitGateBlocksClip 未通过出口检查的实体不能裁剪（70004）。
func TestIntegrationExitGateBlocksClip(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	rig := buildCrossRig(t, svc, mineID, false)
	if _, err := svc.CheckExits(ctx, mineID, 1, rig.mainSolid); err != nil {
		t.Fatalf("出口检查失败：%v", err)
	}

	_, err := svc.ClipJunction(ctx, mineID, 1, ClipRequest{
		TargetSolidID: rig.mainSolid, OverlapSolidIDs: []int64{rig.branchSolid},
	})
	if err == nil {
		t.Fatal("未通过出口检查时裁剪必须被拒绝")
	}
	var e *errs.Error
	if !asErrs(err, &e) || e.Code != errs.CodeFakeExit {
		t.Fatalf("应回 70004，实得 %v", err)
	}
	if !strings.Contains(err.Error(), "待确认") {
		t.Errorf("提示应说明还差几条待确认，实得：%v", err)
	}
}

// TestIntegrationConfirmExitsUnlocksGate 确认完所有出口后闸门打开。
func TestIntegrationConfirmExitsUnlocksGate(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	rig := buildCrossRig(t, svc, mineID, false)
	res, err := svc.CheckExits(ctx, mineID, 1, rig.mainSolid)
	if err != nil {
		t.Fatalf("出口检查失败：%v", err)
	}

	// 假出口不挂控制线就确认 → 必须被拒（设计 9.12.3）。
	var falseSeq int
	for _, v := range res.Exits {
		if v.IsFalseExit {
			falseSeq = v.Seq
		}
	}
	if _, err := svc.ConfirmExits(ctx, mineID, 1, rig.mainSolid, ConfirmExitsRequest{
		Exits: []ConfirmExitItem{{Seq: falseSeq, Decision: "confirmed"}},
	}); err == nil {
		t.Fatal("假出口不挂控制线就确认，必须被拒绝")
	}

	// 造一条控制线（gfx_object，obj_type 必须是线要素）。
	var ctrlID int64
	if err := db.Raw(`INSERT INTO gfx_object
		(mine_id, biz_type, obj_type, name, geom, created_by)
		VALUES (?, 'survey_control', 'line', '假出口控制线',
		        ST_GeomFromText('LINESTRING Z (0 0 0, 1 1 1)', 0), 1)
		RETURNING id`, mineID).Scan(&ctrlID).Error; err != nil {
		t.Fatalf("造控制线失败：%v", err)
	}

	// 真出口 confirmed 不需要控制线；假出口必须带。
	items := make([]ConfirmExitItem, 0, len(res.Exits))
	for _, v := range res.Exits {
		it := ConfirmExitItem{Seq: v.Seq, Decision: "confirmed"}
		if v.IsFalseExit {
			it.ControlID = &ctrlID
		}
		items = append(items, it)
	}
	after, err := svc.ConfirmExits(ctx, mineID, 1, rig.mainSolid, ConfirmExitsRequest{Exits: items})
	if err != nil {
		t.Fatalf("确认失败：%v", err)
	}
	if !after.Passed {
		t.Errorf("全部确认后 exit_check_passed 应为 true，实得 false：%+v", after.Exits)
	}

	var passed bool
	db.Raw(`SELECT exit_check_passed FROM sur_solid WHERE id = ?`, rig.mainSolid).Scan(&passed)
	if !passed {
		t.Error("sur_solid.exit_check_passed 必须落库为 true")
	}
}

// TestIntegrationRejectNeedsReason 驳回必须写理由（≥10 字）。
func TestIntegrationRejectNeedsReason(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	rig := buildCrossRig(t, svc, mineID, false)
	if _, err := svc.CheckExits(ctx, mineID, 1, rig.mainSolid); err != nil {
		t.Fatalf("出口检查失败：%v", err)
	}

	_, err := svc.ConfirmExits(ctx, mineID, 1, rig.mainSolid, ConfirmExitsRequest{
		Exits: []ConfirmExitItem{{Seq: 1, Decision: "rejected", Note: "误判"}},
	})
	if err == nil {
		t.Fatal("理由不足 10 字时必须拒绝")
	}
	if !strings.Contains(err.Error(), "10") {
		t.Errorf("提示应给出最少字数，实得：%v", err)
	}
}

// TestIntegrationRejectFalseExitUnlocksGate 驳回（误判）也是"处置完毕"，必须打开闸门。
//
// 这条守的是一个很容易写反的判据：早先闸门数的是
// `is_false_exit AND status <> 'confirmed'`，于是驳回之后假出口仍然阻塞——
// 而驳回的语义就是"这里没问题"。堵住它的后果不是报错，是**让"驳回"这条路死掉**：
// 用户只能去画一条明知不该画的假控制线来绕过，而那条线会留在库里，事后谁也说不清
// 当初为什么要连它。
func TestIntegrationRejectFalseExitUnlocksGate(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	rig := buildCrossRig(t, svc, mineID, false)
	res, err := svc.CheckExits(ctx, mineID, 1, rig.mainSolid)
	if err != nil {
		t.Fatalf("出口检查失败：%v", err)
	}

	var falseSeq int
	for _, v := range res.Exits {
		if v.IsFalseExit {
			falseSeq = v.Seq
		}
	}
	if falseSeq == 0 {
		t.Fatal("这条造数本应检出一处假出口")
	}

	items := make([]ConfirmExitItem, 0, len(res.Exits))
	for _, v := range res.Exits {
		if v.IsFalseExit {
			items = append(items, ConfirmExitItem{
				Seq: v.Seq, Decision: "rejected",
				Note: "该端已与相邻回风巷连通，属检出误判，按真出口处理",
			})
		} else {
			items = append(items, ConfirmExitItem{Seq: v.Seq, Decision: "confirmed"})
		}
	}
	after, err := svc.ConfirmExits(ctx, mineID, 1, rig.mainSolid, ConfirmExitsRequest{Exits: items})
	if err != nil {
		t.Fatalf("确认/驳回失败：%v", err)
	}
	if !after.Passed {
		t.Errorf("驳回假出口后闸门应当打开，实得 false：%+v", after.Exits)
	}

	var passed bool
	db.Raw(`SELECT exit_check_passed FROM sur_solid WHERE id = ?`, rig.mainSolid).Scan(&passed)
	if !passed {
		t.Error("sur_solid.exit_check_passed 必须落库为 true")
	}

	// 闸门开了就应当真的能裁——否则"闸门"只是个显示用的布尔。
	if _, err := svc.ExecuteClip(ctx, mineID, 1, clipTaskParams{
		TargetSolidID:   rig.mainSolid,
		OverlapSolidIDs: []int64{rig.branchSolid},
		Period:          "2026-11",
	}, nil); err != nil {
		t.Fatalf("闸门已开却仍不能裁剪：%v", err)
	}
}

// TestIntegrationClipThreeColumns 三列（裁剪前/裁剪量/裁剪后）闭合，计量落库。
func TestIntegrationClipThreeColumns(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	rig := buildCrossRig(t, svc, mineID, false)

	// 先把主干的出口全部确认掉，打开闸门。
	if err := forcePassExits(t, db, svc, mineID, rig.mainSolid); err != nil {
		t.Fatal(err)
	}

	res, err := svc.ExecuteClip(ctx, mineID, 1, clipTaskParams{
		TargetSolidID: rig.mainSolid, OverlapSolidIDs: []int64{rig.branchSolid},
		Period: "2026-11",
	}, nil)
	if err != nil {
		t.Fatalf("裁剪失败：%v", err)
	}
	if !res.IsClipped {
		t.Fatal("有实际交叠时 is_clipped 必须为 true")
	}
	// 主干 5.76 × 40 = 230.4；交叠 2.4³ = 13.824；裁剪后 216.576。
	if math.Abs(res.VolumeBefore-230.4) > 0.5 {
		t.Errorf("裁剪前应≈230.4，实得 %.3f", res.VolumeBefore)
	}
	if math.Abs(res.ClipVolume-13.824) > 0.5 {
		t.Errorf("裁剪量应≈13.824，实得 %.3f", res.ClipVolume)
	}
	if math.Abs(res.VolumeAfter-(res.VolumeBefore-res.ClipVolume)) > 0.01 {
		t.Errorf("三列不闭合：%.6f − %.6f ≠ %.6f",
			res.VolumeBefore, res.ClipVolume, res.VolumeAfter)
	}

	// 库里的 volume_after 是生成列，必须与算出来的一致。
	var row struct {
		Before *float64 `gorm:"column:volume_before"`
		Clip   *float64 `gorm:"column:clip_volume"`
		After  *float64 `gorm:"column:volume_after"`
	}
	db.Raw(`SELECT volume_before, clip_volume, volume_after
		FROM sur_junction_clip WHERE id = ?`, res.ClipIDs[0]).Scan(&row)
	if row.After == nil {
		t.Fatal("volume_after 生成列不应为空")
	}
	if math.Abs(*row.After-(*row.Before-*row.Clip)) > 0.01 {
		t.Errorf("生成列不闭合：%v − %v ≠ %v", *row.Before, *row.Clip, *row.After)
	}

	// 计量：is_clipped=true，体积取裁剪后。
	var q struct {
		Volume    *float64 `gorm:"column:volume"`
		IsClipped bool     `gorm:"column:is_clipped"`
		Method    string   `gorm:"column:method"`
		Period    string   `gorm:"column:period"`
	}
	db.Raw(`SELECT volume, is_clipped, method, period FROM sur_quantity
		WHERE mine_id = ? AND solid_id = ?`, mineID, rig.mainSolid).Scan(&q)
	if !q.IsClipped {
		t.Error("计量行 is_clipped 必须为 true")
	}
	if q.Method != "solid_volume" {
		t.Errorf("method 应为 solid_volume（DDL 白名单），实得 %q", q.Method)
	}
	if q.Period != "2026-11" {
		t.Errorf("期次应为 2026-11，实得 %q", q.Period)
	}
	if q.Volume == nil || math.Abs(*q.Volume-res.VolumeAfter) > 0.01 {
		t.Errorf("计量体积应等于裁剪后体积 %.3f，实得 %v", res.VolumeAfter, q.Volume)
	}

	// 列表接口必须真的能跑：它的 SQL 里有 LEFT JOIN sur_tunnel 与两个相关子查询，
	// 只对着 sur_quantity 查库是查不出列名写错的（曾经把 t.name 写成
	// t.tunnel_name，测试全绿而 /survey/quantities 直接 500）。
	list, total, err := svc.ListQuantities(ctx, mineID, "2026-11", 20, 0)
	if err != nil {
		t.Fatalf("工程量列表查询失败：%v", err)
	}
	if total == 0 || len(list) == 0 {
		t.Fatalf("工程量列表应至少 1 行，实得 total=%d len=%d", total, len(list))
	}
	var hit *QuantityView
	for i := range list {
		if list[i].SolidID != nil && *list[i].SolidID == rig.mainSolid {
			hit = &list[i]
		}
	}
	if hit == nil {
		t.Fatalf("列表里找不到实体 %d 的计量行", rig.mainSolid)
	}
	if hit.VolumeBefore == nil || hit.ClipVolume == nil {
		t.Errorf("三列汇总不应为空：before=%v clip=%v", hit.VolumeBefore, hit.ClipVolume)
	} else if math.Abs(*hit.VolumeBefore-*hit.ClipVolume-(*hit.Volume)) > 0.01 {
		t.Errorf("列表三列不闭合：%v − %v != %v", *hit.VolumeBefore, *hit.ClipVolume, *hit.Volume)
	}
	if hit.Method != "solid_volume" {
		t.Errorf("method 应为 solid_volume，实得 %q", hit.Method)
	}

	// 实体几何与体积都要跟着更新：裁剪后实体就是当前实体。
	var solid struct {
		Vol  *float64 `gorm:"column:volume"`
		Geom string   `gorm:"column:geom_wkt"`
	}
	db.Raw(`SELECT volume, COALESCE(ST_AsText(geom),'') AS geom_wkt
		FROM sur_solid WHERE id = ?`, rig.mainSolid).Scan(&solid)
	if solid.Vol == nil || math.Abs(*solid.Vol-res.VolumeAfter) > 0.01 {
		t.Errorf("实体体积应更新为 %.3f，实得 %v", res.VolumeAfter, solid.Vol)
	}
	if solid.Geom == "" {
		t.Error("实体几何必须更新为裁剪后的几何")
	}

	// 支巷完全贯穿主干，裁完主干是两块互不相连的实心体（左右各一段）。
	// 这个事实必须落到 shell_count 上：SFCGAL 的布尔运算内部要求单壳，
	// 不记下来，下一次裁剪会抛 "not connected" 变成一句看不懂的 500。
	var shells int
	db.Raw(`SELECT shell_count FROM sur_solid WHERE id = ?`, rig.mainSolid).Scan(&shells)
	if shells != 2 {
		t.Errorf("裁剪后 shell_count 应为 2（被贯穿切成两段），实得 %d", shells)
	}
	var warned bool
	for _, w := range res.Warnings {
		if strings.Contains(w, "互不相连的碎块") {
			warned = true
		}
	}
	if !warned {
		t.Errorf("被裁成多块时必须给出提示，实得 %v", res.Warnings)
	}

	// 已成碎块的实体不能再裁剪：必须给出可操作的提示，而不是 CGAL 的英文。
	_, err = svc.ExecuteClip(ctx, mineID, 1, clipTaskParams{
		TargetSolidID:   rig.mainSolid,
		OverlapSolidIDs: []int64{rig.branchSolid},
		Period:          "2026-12",
	}, nil)
	if err == nil {
		t.Fatal("多壳实体再裁剪必须被拒绝")
	}
	if !strings.Contains(err.Error(), "碎块") {
		t.Errorf("提示应说明已成碎块，实得：%v", err)
	}
}

// TestIntegrationClipWithoutOverlaps 不传交叠实体但存在交叠 → 70008。
func TestIntegrationClipWithoutOverlaps(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	rig := buildCrossRig(t, svc, mineID, false)
	if err := forcePassExits(t, db, svc, mineID, rig.mainSolid); err != nil {
		t.Fatal(err)
	}

	_, err := svc.ClipJunction(ctx, mineID, 1, ClipRequest{TargetSolidID: rig.mainSolid})
	if err == nil {
		t.Fatal("存在交叠却不传交叠实体，必须拒绝计量")
	}
	var e *errs.Error
	if !asErrs(err, &e) || e.Code != errs.CodeClipNotClipped {
		t.Fatalf("应回 70008，实得 %v", err)
	}
	if !strings.Contains(err.Error(), "未裁剪不能计量") {
		t.Errorf("提示应说明未裁剪不能计量，实得：%v", err)
	}
}

// TestIntegrationClipNoOverlapDirectQuantity 没有交叠的实体可以直接计量（is_clipped=false）。
func TestIntegrationClipNoOverlapDirectQuantity(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	// 只造一条独立巷道，周围什么都没有。
	id := createTraverseAt(t, svc, mineID, "K2-ALONE", "独头巷",
		StationInput{StationNo: "A1", E: 0, N: 0, Z: 900},
		StationInput{StationNo: "A2", E: 80, N: 0, Z: 900})
	addRectSectionsFrom(t, svc, mineID, id, 0, 10, 5)
	solidID := prepareOneSolid(t, svc, mineID, id)
	if _, err := svc.ExecuteSolidBuild(ctx, mineID, 1, solidTaskParams{
		CheckExits: true,
		Items:      []solidBuildItem{{TraverseID: id, SolidID: solidID}},
	}, nil); err != nil {
		t.Fatalf("构体失败：%v", err)
	}
	if err := forcePassExits(t, db, svc, mineID, solidID); err != nil {
		t.Fatal(err)
	}

	res, err := svc.ExecuteClip(ctx, mineID, 1, clipTaskParams{
		TargetSolidID: solidID, Period: "2026-11",
	}, nil)
	if err != nil {
		t.Fatalf("无交叠时应允许直接计量：%v", err)
	}
	if res.IsClipped {
		t.Error("没有交叠时 is_clipped 应为 false")
	}
	if math.Abs(res.VolumeAfter-res.VolumeBefore) > 0.01 {
		t.Errorf("没有裁剪时前后体积应相同：%.3f vs %.3f", res.VolumeBefore, res.VolumeAfter)
	}
	if res.QuantityID == 0 {
		t.Error("应写入一条计量行")
	}
}

// TestIntegrationExitCheckNoGeom 没几何的实体（M5-4 时期建的）要给出可操作的提示。
func TestIntegrationExitCheckNoGeom(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	id, err := svc.repo.PrepareSolid(ctx, nil, &TunnelSolid{
		MineID: mineID, Code: "K2-NOGEOM", Status: "ready", CreatedBy: 1,
	})
	if err != nil {
		t.Fatalf("预建失败：%v", err)
	}
	_, err = svc.CheckExits(ctx, mineID, 1, id)
	if err == nil {
		t.Fatal("没有几何时必须报错，不能回一个空的出口清单")
	}
	if !strings.Contains(err.Error(), "重新生成") {
		t.Errorf("提示应告诉用户怎么办，实得：%v", err)
	}
}

// ===== 辅助 =====

// forcePassExits 不走业务校验，直接把出口全部置为 confirmed 并放行闸门。
//
// 为什么允许测试绕开业务规则：后面几条用例测的是 ALG-24（裁剪与三列），
// 出口确认已经在 TestIntegrationConfirmExitsUnlocksGate 里覆盖过。让每条
// 裁剪用例都重走一遍"造控制线 + 逐条确认"，只会把用例写成一团。
func forcePassExits(t *testing.T, db *gorm.DB, svc *Service, mineID, solidID int64) error {
	t.Helper()
	ctx := context.Background()
	if _, err := svc.CheckExits(ctx, mineID, 1, solidID); err != nil {
		return err
	}
	var ctrlID int64
	if err := db.Raw(`INSERT INTO gfx_object
		(mine_id, biz_type, obj_type, name, geom, created_by)
		VALUES (?, 'survey_control', 'line', '测试控制线',
		        ST_GeomFromText('LINESTRING Z (0 0 0, 1 1 1)', 0), 1)
		RETURNING id`, mineID).Scan(&ctrlID).Error; err != nil {
		return err
	}
	// 必须一条语句同时置 control_object_id 与 status：ck_exit_control 要求
	// "confirmed 的假出口必须有控制线"，先置 status 再挂线会在中间态违反约束。
	if err := db.Exec(`UPDATE sur_exit_check SET
			control_object_id = CASE WHEN is_false_exit THEN ?::bigint ELSE NULL END,
			status = 'confirmed'
		WHERE mine_id = ? AND solid_id = ?`, ctrlID, mineID, solidID).Error; err != nil {
		return err
	}
	return svc.repo.SetExitCheckPassed(ctx, nil, mineID, solidID, true)
}

func asErrs(err error, target **errs.Error) bool {
	for err != nil {
		if e, ok := err.(*errs.Error); ok {
			*target = e
			return true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}
