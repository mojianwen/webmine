// block_floor_integration_test.go 块段底板高程回填的集成回归（B-06，DSN 门控）。
//
// 钉四件事，每一件都对应一种「悄悄错掉」的可能：
//  1. 三级优先：manual 保留、level 优先于 segment、都没有则跳过并说清原因；
//  2. dryRun 真的不写库（否则「先看看」会变成「先改了」）；
//  3. 幂等：重复回填结果一致（中段改完可以再跑一遍，不会漂）；
//  4. 中段与矿段差超过 20 m 要有警告——这类偏差通常意味着挂错中段，
//     它不会让任何计算失败，只有主动比一次才看得见。
package reserve

import (
	"context"
	"strings"
	"testing"
)

// TestIntegrationBlockFloorFromSegment 没有中段时，用矿段推算底板：
//
//	顶板 = 孔口 Z − 段起点深度 = 100 − 0 = 100
//	底板 = 顶板 − 垂直厚度 = 100 − 4 = 96（孔 dip=-90 近垂直，沿孔长 4 即垂直厚度）
func TestIntegrationBlockFloorFromSegment(t *testing.T) {
	db := openTestDB(t)
	f := newBlockFixture(t, db)
	ctx := context.Background()

	div, err := f.svc.Divide(ctx, f.mineID, 1, f.divideInput(false))
	if err != nil {
		t.Fatalf("划分失败：%v", err)
	}
	if _, err := f.svc.CalcBlocks(ctx, f.mineID, 1, f.calcInput(div.BlockIDs)); err != nil {
		t.Fatalf("块段计算失败：%v", err)
	}

	const wantFloor = 100 - 4.0 // 96.0，垂直厚度沿孔长（B 方案修正后不再 ÷cos30°）

	// ① dryRun：算出结果但不落库
	dry, err := f.svc.FillBlockFloor(ctx, f.mineID, 1, FillFloorRequest{
		ProjectID: f.projectID, DryRun: true,
	})
	if err != nil {
		t.Fatalf("dryRun 回填失败：%v", err)
	}
	if dry.Filled != 2 || dry.FromSegment != 2 {
		t.Fatalf("dryRun 应算出 2 块来自矿段，实际 filled=%d fromSegment=%d", dry.Filled, dry.FromSegment)
	}
	for _, it := range dry.Items {
		if it.FloorElevation == nil || !almostEqual(*it.FloorElevation, wantFloor, 1e-3) {
			t.Fatalf("块段 %s 底板应为 %.6f，实际 %.6f（来源 %s）",
				it.BlockNo, wantFloor, deref(it.FloorElevation), it.Source)
		}
		if it.Source != FloorFromSegment {
			t.Fatalf("块段 %s 来源应为 segment，实际 %s", it.BlockNo, it.Source)
		}
	}
	var cnt int64
	if err := db.Raw(`SELECT count(*) FROM res_block WHERE project_id = ? AND floor_elevation IS NOT NULL`,
		f.projectID).Scan(&cnt).Error; err != nil {
		t.Fatalf("查库失败：%v", err)
	}
	if cnt != 0 {
		t.Fatalf("dryRun 不得写库，实际已有 %d 行被写入", cnt)
	}

	// ② 正式回填
	res, err := f.svc.FillBlockFloor(ctx, f.mineID, 1, FillFloorRequest{ProjectID: f.projectID})
	if err != nil {
		t.Fatalf("回填失败：%v", err)
	}
	if res.Filled != 2 || res.FromSegment != 2 || res.Skipped != 0 {
		t.Fatalf("应回填 2 块（均来自矿段），实际 filled=%d fromSegment=%d skipped=%d",
			res.Filled, res.FromSegment, res.Skipped)
	}
	var floorCount int64
	if err := db.Raw(`SELECT count(*) FROM res_block
		WHERE project_id = ? AND floor_source = 'segment' AND floor_filled_at IS NOT NULL`,
		f.projectID).Scan(&floorCount).Error; err != nil {
		t.Fatalf("查库失败：%v", err)
	}
	if floorCount != 2 {
		t.Fatalf("应有 2 行写入来源与时间，实际 %d", floorCount)
	}

	// ③ 幂等：再跑一次得到同样的值（中段/矿段改完可以放心重跑）
	again, err := f.svc.FillBlockFloor(ctx, f.mineID, 1, FillFloorRequest{ProjectID: f.projectID})
	if err != nil {
		t.Fatalf("二次回填失败：%v", err)
	}
	if again.Filled != 2 {
		t.Fatalf("二次回填应仍为 2 块，实际 %d", again.Filled)
	}
	var floors []float64
	if err := db.Raw(`SELECT floor_elevation FROM res_block
		WHERE project_id = ? ORDER BY block_no`, f.projectID).Scan(&floors).Error; err != nil {
		t.Fatalf("查库失败：%v", err)
	}
	for _, v := range floors {
		if !almostEqual(v, wantFloor, 1e-3) {
			t.Fatalf("幂等性被破坏：期望 %.6f，实际 %.6f", wantFloor, v)
		}
	}
}

// TestIntegrationBlockFloorPriority 人工值默认保留、中段优先于矿段、差超阈值要警告。
func TestIntegrationBlockFloorPriority(t *testing.T) {
	db := openTestDB(t)
	f := newBlockFixture(t, db)
	ctx := context.Background()

	div, err := f.svc.Divide(ctx, f.mineID, 1, f.divideInput(false))
	if err != nil {
		t.Fatalf("划分失败：%v", err)
	}
	if _, err := f.svc.CalcBlocks(ctx, f.mineID, 1, f.calcInput(div.BlockIDs)); err != nil {
		t.Fatalf("块段计算失败：%v", err)
	}

	// ① 一块改成人工值 88.5：默认不能被自动推算覆盖
	if err := db.Exec(`UPDATE res_block SET floor_elevation = 88.5, floor_source = 'manual',
		floor_filled_at = now() WHERE id = ?`, div.BlockIDs[0]).Error; err != nil {
		t.Fatalf("造人工值失败：%v", err)
	}
	res, err := f.svc.FillBlockFloor(ctx, f.mineID, 1, FillFloorRequest{ProjectID: f.projectID})
	if err != nil {
		t.Fatalf("回填失败：%v", err)
	}
	if res.KeptManual != 1 {
		t.Fatalf("应保留 1 块人工值，实际 keptManual=%d", res.KeptManual)
	}
	var manualFloor float64
	if err := db.Raw(`SELECT floor_elevation FROM res_block WHERE id = ?`,
		div.BlockIDs[0]).Scan(&manualFloor).Error; err != nil {
		t.Fatalf("查库失败：%v", err)
	}
	if !almostEqual(manualFloor, 88.5, 1e-9) {
		t.Fatalf("人工值被覆盖了：期望 88.5，实际 %.6f", manualFloor)
	}

	// ② overwriteManual=true 时才覆盖
	res, err = f.svc.FillBlockFloor(ctx, f.mineID, 1, FillFloorRequest{
		ProjectID: f.projectID, OverwriteManual: true,
	})
	if err != nil {
		t.Fatalf("覆盖回填失败：%v", err)
	}
	if res.Filled != 2 || res.KeptManual != 0 {
		t.Fatalf("覆盖模式应重算 2 块、保留 0 块，实际 filled=%d keptManual=%d",
			res.Filled, res.KeptManual)
	}

	// ③ 挂一个中段（标高 200），中段应优先于矿段，且与矿段推算（95.38）差 104.6 m → 警告
	var levelID int64
	if err := db.Raw(`INSERT INTO prj_level (mine_id, code, name, elevation)
		VALUES (?, ?, ?, 200) RETURNING id`,
		f.mineID, "L-200", "200 中段").Scan(&levelID).Error; err != nil {
		t.Fatalf("造中段失败：%v", err)
	}
	if err := db.Exec(`UPDATE res_block SET level_id = ? WHERE project_id = ?`,
		levelID, f.projectID).Error; err != nil {
		t.Fatalf("挂中段失败：%v", err)
	}
	res, err = f.svc.FillBlockFloor(ctx, f.mineID, 1, FillFloorRequest{ProjectID: f.projectID})
	if err != nil {
		t.Fatalf("中段回填失败：%v", err)
	}
	if res.FromLevel != 2 || res.FromSegment != 0 {
		t.Fatalf("有中段时应全部来自中段，实际 fromLevel=%d fromSegment=%d",
			res.FromLevel, res.FromSegment)
	}
	if len(res.Warnings) == 0 {
		t.Fatal("中段 200 与矿段推算 95.38 相差 104.6 m，必须报警告（否则挂错中段永远看不见）")
	}
	if !strings.Contains(strings.Join(res.Warnings, " "), "相差") {
		t.Fatalf("警告应说明相差多少，实际：%v", res.Warnings)
	}
}

// TestIntegrationBlockFloorSkipReason 既没有中段也没有矿段时跳过，且原因必须具体。
func TestIntegrationBlockFloorSkipReason(t *testing.T) {
	db := openTestDB(t)
	f := newBlockFixture(t, db)
	ctx := context.Background()

	div, err := f.svc.Divide(ctx, f.mineID, 1, f.divideInput(false))
	if err != nil {
		t.Fatalf("划分失败：%v", err)
	}
	// 断开矿段关联：模拟「块段是手工圈的，没有来源矿段」
	if err := db.Exec(`UPDATE res_block SET segment_id = NULL WHERE project_id = ?`,
		f.projectID).Error; err != nil {
		t.Fatalf("断开矿段失败：%v", err)
	}

	res, err := f.svc.FillBlockFloor(ctx, f.mineID, 1, FillFloorRequest{ProjectID: f.projectID})
	if err != nil {
		t.Fatalf("回填失败：%v", err)
	}
	if res.Filled != 0 || res.Skipped != len(div.BlockIDs) {
		t.Fatalf("应全部跳过，实际 filled=%d skipped=%d（共 %d 块）",
			res.Filled, res.Skipped, len(div.BlockIDs))
	}
	for _, it := range res.Items {
		if !it.Skipped || it.Reason == "" {
			t.Fatalf("跳过的块段必须带原因，实际 %+v", it)
		}
		if it.FloorElevation != nil {
			t.Fatalf("跳过时不应给高程（会被误当成算出来的），实际 %v", *it.FloorElevation)
		}
	}
	if !strings.Contains(res.Items[0].Reason, "中段") {
		t.Fatalf("原因应提示「没有中段标高、也没有关联矿段」，实际：%s", res.Items[0].Reason)
	}
}
