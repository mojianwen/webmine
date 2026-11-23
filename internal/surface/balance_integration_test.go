// balance_integration_test.go 土方平衡（B-05）的真实库链路。
//
// 为什么用"斜面 DTM"做基准：线性地形上的平衡标高有闭式答案——
// 设计面取区域的**平均高程**时挖填恰好相等。所以只要断言
//
//	平衡标高 ≈ 平均高程
//	挖方 ≈ 填方 ≈ 解析值
//
// 就能同时抓住三类错：二分方向反了（标高跑到区间另一头）、挖填命名颠倒
// （总量对但 clip/fill 互换）、范围没裁干净（面积偏大、挖填同比放大）。
package surface

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// balanceDtmZ 10 m×10 m 范围内的斜面 z = 100 + 0.1x（x∈[0,10]）。
// 区域平均高程 = 100 + 0.1×5 = 100.5 → 平衡标高应为 100.5。
func balanceDtmZ(x, _ float64) float64 { return 100 + 0.1*x }

// nearBal 绝对误差判定（本包的测试工具，与 pkg/calc 里同名的私有函数互不相干）。
func nearBal(a, b, tol float64) bool {
	d := a - b
	if d < 0 {
		d = -d
	}
	return d <= tol
}

// TestIntegrationBalanceSolved 求平衡标高：斜面应解出平均高程 100.5。
//
//	H = 100.5 时：挖 = 填 = ∫∫max(|0.1x−0.5|,0) dA 的单侧
//	              = 10 × ∫₅¹⁰(0.1x−0.5)dx = 10 × 3.75 − 10 × 2.5 = 12.5 m³
func TestIntegrationBalanceSolved(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	fs := newFileService(t, db)
	svc := NewService(NewRepo(db)).WithFiles(fs)
	ctx := context.Background()

	dtmID := buildPlaneDtm(t, svc, fs, mineID, "DTM-BAL", 10, balanceDtmZ)

	res, err := svc.StartBalance(ctx, mineID, 1, BalanceRequest{DtmID: dtmID, Code: "BAL-SOLVE"})
	if err != nil {
		t.Fatalf("受理土方平衡失败：%v", err)
	}
	if res.BalanceID == 0 {
		t.Fatal("同步装配下应直接返回 balanceId")
	}

	v, err := svc.GetBalance(ctx, mineID, res.BalanceID)
	if err != nil {
		t.Fatalf("取平衡结果失败：%v", err)
	}
	if v.TargetMode != BalanceTargetBalance {
		t.Fatalf("默认模式应为 balance，实际 %q", v.TargetMode)
	}
	if !v.IsConverged {
		t.Fatalf("斜面应能收敛，实际 error=%v 迭代 %d 次", v.BalanceError, v.Iterations)
	}
	elev, _ := strconv.ParseFloat(v.BalanceElevation, 64)
	if !nearBal(elev, 100.5, 1e-3) {
		t.Fatalf("平衡标高应为平均高程 100.5，实际 %.6f", elev)
	}
	clip := parseMoney(t, v.ClipVolume)
	fill := parseMoney(t, v.FillVolume)
	if !nearBal(clip, 12.5, 0.05) {
		t.Fatalf("挖方应为 12.5，实际 %.6f", clip)
	}
	if !nearBal(fill, 12.5, 0.05) {
		t.Fatalf("填方应为 12.5，实际 %.6f", fill)
	}
	if !nearBal(clip, fill, 0.05) {
		t.Fatalf("平衡时挖填应相等，实际挖 %.6f 填 %.6f", clip, fill)
	}
	// 守恒：净方量 = 挖 − 填，必须与两个分量自洽（符号写反会在这里现形）
	net := parseMoney(t, v.NetVolume)
	if !nearBal(net, clip-fill, 1e-6) {
		t.Fatalf("净方量应等于挖−填，实际 net=%.6f clip-fill=%.6f", net, clip-fill)
	}
	// F-D10 规则②：不允许宣称"完全平衡"，误差必须照样给出
	if v.BalanceError == "" || v.BalanceErrorPct > 0.5 {
		t.Fatalf("必须输出误差且应收敛到 0.5%% 内，实际 %s（%.4f%%）", v.BalanceError, v.BalanceErrorPct)
	}
	if v.BoundaryArea <= 0 {
		t.Fatalf("计算范围面积应大于 0，实际 %v", v.BoundaryArea)
	}
	if v.DtmCode != "DTM-BAL" || v.DtmVersion <= 0 {
		t.Fatalf("结果应能追溯到 DTM 编号与版本，实际 code=%q version=%d", v.DtmCode, v.DtmVersion)
	}
}

// TestIntegrationBalanceElevationMode 指定标高模式：不迭代，直接算该标高下的挖填。
func TestIntegrationBalanceElevationMode(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	fs := newFileService(t, db)
	svc := NewService(NewRepo(db)).WithFiles(fs)
	ctx := context.Background()

	dtmID := buildPlaneDtm(t, svc, fs, mineID, "DTM-ELEV", 10, balanceDtmZ)

	target := 101.0 // 高于平均高程 → 填多挖少
	res, err := svc.StartBalance(ctx, mineID, 1, BalanceRequest{
		DtmID: dtmID, Code: "BAL-ELEV", TargetMode: BalanceTargetElevation, TargetElevation: &target,
	})
	if err != nil {
		t.Fatalf("受理指定标高失败：%v", err)
	}
	v, err := svc.GetBalance(ctx, mineID, res.BalanceID)
	if err != nil {
		t.Fatalf("取结果失败：%v", err)
	}
	if v.Iterations != 0 {
		t.Fatalf("指定标高模式不应迭代，实际 %d 次", v.Iterations)
	}
	if v.TargetElevation == nil {
		t.Fatal("指定标高模式必须在结果里回显 targetElevation")
	}
	elev, _ := strconv.ParseFloat(v.BalanceElevation, 64)
	if !nearBal(elev, 101, 1e-3) {
		t.Fatalf("平衡标高应等于指定标高 101，实际 %.6f", elev)
	}
	// H=101：填 = 10×∫₀¹⁰(1−0.1x)dx = 10×(10−5) = 50；挖 = 0（全在地表之上无挖）
	fill := parseMoney(t, v.FillVolume)
	clip := parseMoney(t, v.ClipVolume)
	if !nearBal(fill, 50, 0.05) || !nearBal(clip, 0, 0.01) {
		t.Fatalf("H=101 时应填 50、挖 0，实际填 %.6f 挖 %.6f", fill, clip)
	}
	if v.IsConverged {
		t.Fatal("挖填严重不等（50 vs 0）时不能标为已收敛")
	}
	if v.BalanceErrorPct < 99 {
		t.Fatalf("此时相对误差应接近 100%%，实际 %.4f%%", v.BalanceErrorPct)
	}
}

// TestIntegrationBalanceClipRange 用户范围只覆盖左半（x∈[0,5]）：平衡标高是该范围的平均高程。
//
// 左半地形 100~100.5，平均 100.25；挖填各 = 10×∫₂.₅⁵(0.1x−0.25)dx = 3.125。
func TestIntegrationBalanceClipRange(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	fs := newFileService(t, db)
	svc := NewService(NewRepo(db)).WithFiles(fs)
	ctx := context.Background()

	dtmID := buildPlaneDtm(t, svc, fs, mineID, "DTM-CLIP", 10, balanceDtmZ)

	ring := "POLYGON((0 0, 5 0, 5 10, 0 10, 0 0))"
	res, err := svc.StartBalance(ctx, mineID, 1, BalanceRequest{
		DtmID: dtmID, Code: "BAL-CLIP", BoundaryWKT: ring,
	})
	if err != nil {
		t.Fatalf("受理带范围平衡失败：%v", err)
	}
	v, err := svc.GetBalance(ctx, mineID, res.BalanceID)
	if err != nil {
		t.Fatalf("取结果失败：%v", err)
	}
	elev, _ := strconv.ParseFloat(v.BalanceElevation, 64)
	if !nearBal(elev, 100.25, 0.01) {
		t.Fatalf("左半的平衡标高应为 100.25，实际 %.6f", elev)
	}
	if !nearBal(v.BoundaryArea, 50, 0.5) {
		t.Fatalf("计算范围面积应为 50，实际 %.4f", v.BoundaryArea)
	}
	if v.BoundarySource != "user" {
		t.Fatalf("给了范围时 boundarySource 应为 user，实际 %q", v.BoundarySource)
	}
	clip := parseMoney(t, v.ClipVolume)
	if !nearBal(clip, 3.125, 0.06) {
		t.Fatalf("左半挖方应为 3.125，实际 %.6f", clip)
	}
}

// TestIntegrationBalanceRangeOutside DTM 之外的范围必须被拦下来（60004），不能算出一个 0 范围的结果。
func TestIntegrationBalanceRangeOutside(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	fs := newFileService(t, db)
	svc := NewService(NewRepo(db)).WithFiles(fs)
	ctx := context.Background()

	dtmID := buildPlaneDtm(t, svc, fs, mineID, "DTM-OUT", 4, balanceDtmZ)

	_, err := svc.StartBalance(ctx, mineID, 1, BalanceRequest{
		DtmID: dtmID, Code: "BAL-OUT",
		BoundaryWKT: "POLYGON((1000 1000, 1010 1000, 1010 1010, 1000 1010, 1000 1000))",
	})
	if err == nil {
		t.Fatal("范围与 DTM 无重叠必须报错，不能受理")
	}
	var se *errs.Error
	if !errors.As(err, &se) {
		t.Fatalf("应返回业务错误，实际 %T：%v", err, err)
	}
	if se.Code != errs.CodeDtmNoOverlap {
		t.Fatalf("错误码应为 %d（无重叠），实际 %d（%s）", errs.CodeDtmNoOverlap, se.Code, se.Msg)
	}
}

// TestIntegrationBalanceIdempotentByCode 同编号重算按"先删后插"覆盖，不产生第二行。
func TestIntegrationBalanceIdempotentByCode(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	fs := newFileService(t, db)
	svc := NewService(NewRepo(db)).WithFiles(fs)
	ctx := context.Background()

	dtmID := buildPlaneDtm(t, svc, fs, mineID, "DTM-IDA", 6, balanceDtmZ)

	first, err := svc.StartBalance(ctx, mineID, 1, BalanceRequest{DtmID: dtmID, Code: "BAL-SAME"})
	if err != nil {
		t.Fatalf("第一次受理失败：%v", err)
	}
	target := 100.3
	second, err := svc.StartBalance(ctx, mineID, 1, BalanceRequest{
		DtmID: dtmID, Code: "BAL-SAME", TargetMode: BalanceTargetElevation, TargetElevation: &target,
	})
	if err != nil {
		t.Fatalf("第二次受理失败：%v", err)
	}
	if first.BalanceID == second.BalanceID {
		t.Fatal("同编号重算应覆盖成新行（自增 id 不同），而不是复用旧行")
	}

	rows, err := svc.ListBalances(ctx, mineID, 0, dtmID, 50)
	if err != nil {
		t.Fatalf("列结果失败：%v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("同编号只应留一行，实际 %d 行", len(rows))
	}
	if rows[0].TargetMode != BalanceTargetElevation {
		t.Fatalf("留下的应是后一次（elevation 模式），实际 %q", rows[0].TargetMode)
	}
	if _, err := svc.GetBalance(ctx, mineID, first.BalanceID); err == nil {
		t.Fatal("被覆盖的旧行应已删除，仍能取到说明先删没生效")
	}
}

// TestIntegrationBalanceInvalidatedOnRebuild DTM 重算后平衡结果必须失格，且数值不被改写。
func TestIntegrationBalanceInvalidatedOnRebuild(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	fs := newFileService(t, db)
	svc := NewService(NewRepo(db)).WithFiles(fs)
	ctx := context.Background()

	dtmID := buildPlaneDtm(t, svc, fs, mineID, "DTM-INV", 6, balanceDtmZ)
	res, err := svc.StartBalance(ctx, mineID, 1, BalanceRequest{DtmID: dtmID, Code: "BAL-INV"})
	if err != nil {
		t.Fatalf("受理失败：%v", err)
	}
	before, err := svc.GetBalance(ctx, mineID, res.BalanceID)
	if err != nil {
		t.Fatalf("取结果失败：%v", err)
	}
	if !before.IsValid || before.InvalidReason != "" {
		t.Fatalf("刚算完应有效，实际 isValid=%v reason=%q", before.IsValid, before.InvalidReason)
	}

	// 同编号重算 DTM（新版本行 + 重新构网）
	d, err := svc.repo.DtmGet(ctx, mineID, dtmID)
	if err != nil || d.PointSetID == nil {
		t.Fatalf("取 DTM 失败：%v", err)
	}
	br, err := svc.BuildDtm(ctx, mineID, 1, BuildRequest{
		Code: "DTM-INV", Name: "DTM DTM-INV（重算）", PointSetID: *d.PointSetID,
	})
	if err != nil {
		t.Fatalf("受理重算失败：%v", err)
	}
	if err := svc.ExecuteBuild(ctx, mineID, br.DtmID, nil); err != nil {
		t.Fatalf("重算构网失败：%v", err)
	}

	after, err := svc.GetBalance(ctx, mineID, res.BalanceID)
	if err != nil {
		t.Fatalf("重算后取结果失败：%v", err)
	}
	if after.IsValid {
		t.Fatal("DTM 重算后平衡结果必须失格（is_valid=false）")
	}
	if after.InvalidReason == "" {
		t.Fatal("失格必须带 invalidReason，否则界面只能说'这条不算数了'却说不出为什么")
	}
	// 数值不改写：历史结果要保持可解释
	if after.ClipVolume != before.ClipVolume || after.FillVolume != before.FillVolume {
		t.Fatalf("失格只打标记不改数值，实际 %s/%s → %s/%s",
			before.ClipVolume, before.FillVolume, after.ClipVolume, after.FillVolume)
	}
}

// TestIntegrationBalanceDeleteAndNotFound 删除后再取按 10001/400 回（与 geo、reserve 同口径）。
func TestIntegrationBalanceDeleteAndNotFound(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	fs := newFileService(t, db)
	svc := NewService(NewRepo(db)).WithFiles(fs)
	ctx := context.Background()

	dtmID := buildPlaneDtm(t, svc, fs, mineID, "DTM-DEL", 4, balanceDtmZ)
	res, err := svc.StartBalance(ctx, mineID, 1, BalanceRequest{DtmID: dtmID, Code: "BAL-DEL"})
	if err != nil {
		t.Fatalf("受理失败：%v", err)
	}
	if err := svc.DeleteBalance(ctx, mineID, res.BalanceID); err != nil {
		t.Fatalf("删除失败：%v", err)
	}
	_, err = svc.GetBalance(ctx, mineID, res.BalanceID)
	var se *errs.Error
	if !errors.As(err, &se) || se.Code != errs.CodeBadParam {
		t.Fatalf("删除后应回 %d（不存在），实际 %v", errs.CodeBadParam, err)
	}
	// 重复删除同样回 10001，而不是静默成功——静默成功会让人以为"删掉了别的东西"
	if err := svc.DeleteBalance(ctx, mineID, res.BalanceID); !errors.As(err, &se) || se.Code != errs.CodeBadParam {
		t.Fatalf("重复删除应回 %d，实际 %v", errs.CodeBadParam, err)
	}

	// 空列表必须是 []，不能是 null（PG-42 事故）
	rows, err := svc.ListBalances(ctx, mineID, 0, 0, 50)
	if err != nil {
		t.Fatalf("列结果失败：%v", err)
	}
	if rows == nil {
		t.Fatal("空集合必须是非 nil 切片（序列化成 []，否则前端 .filter 直接崩）")
	}
}
