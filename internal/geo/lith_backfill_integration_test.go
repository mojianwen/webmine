package geo

import (
	"context"
	"strings"
	"testing"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// TestIntegrationLithBackfill 覆盖「补全岩性代号」全链路：
// 干跑不落库 → 执行落库 → 幂等重跑 → 已有代号不被覆盖。
//
// 造数刻意包含四种样品：完全落在一段、跨段、落在无代号段、已有代号；
// 岩性段里故意留一段描述映射不出来（「黏土」），验证"映射不出来就报出来，
// 绝不硬填 UNKNOWN"。
func TestIntegrationLithBackfill(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)
	userID := int64(1)

	ds, err := svc.CreateDataset(ctx, mineID, DatasetCreate{
		Code: "DB-LITH", Name: "岩性回填库", DatasetType: "drillhole", ElementCodes: []string{"Au"},
	})
	if err != nil {
		t.Fatalf("建数据集失败：%v", err)
	}

	hole, err := svc.UpsertHole(ctx, mineID, userID, HoleUpsert{
		DatasetID: ds.ID, HoleNo: "LB-001", HoleType: "vertical",
		CollarE: 452000, CollarN: 3000000, CollarZ: 100,
		DepthMax: 100, Azimuth: 0, Dip: -90,
		Samples: []SampleUpsert{
			{SampleNo: "S1", DepthFrom: 0, DepthTo: 20},                    // 落 WASTE
			{SampleNo: "S2", DepthFrom: 20, DepthTo: 40},                   // 落 ORE
			{SampleNo: "S3", DepthFrom: 40, DepthTo: 70},                   // 跨段：ORE 占 20m、未知段占 10m → ORE
			{SampleNo: "S4", DepthFrom: 70, DepthTo: 80},                   // 落无代号段 → 不填
			{SampleNo: "S5", DepthFrom: 90, DepthTo: 95},                   // 无任何段覆盖 → 不填
			{SampleNo: "S6", DepthFrom: 80, DepthTo: 90, LithCode: "SOIL"}, // 已有代号 → 不覆盖
		},
	})
	if err != nil {
		t.Fatalf("建孔失败：%v", err)
	}

	// 岩性段：0~20 岩石、20~60 矿体、60~90 黏土（映射不出来）
	descRock, descOre, descClay := "岩石", "矿体", "黏土"
	if err := svc.repo.LithologyReplace(ctx, nil, hole.HoleID, []LithologyInterval{
		{MineID: mineID, DatasetID: ds.ID, HoleID: hole.HoleID, DepthFrom: 0, DepthTo: 20, LithDesc: &descRock, DataVer: 1},
		{MineID: mineID, DatasetID: ds.ID, HoleID: hole.HoleID, DepthFrom: 20, DepthTo: 60, LithDesc: &descOre, DataVer: 1},
		{MineID: mineID, DatasetID: ds.ID, HoleID: hole.HoleID, DepthFrom: 60, DepthTo: 90, LithDesc: &descClay, DataVer: 1},
	}); err != nil {
		t.Fatalf("造岩性分层失败：%v", err)
	}

	// ① 默认干跑：统计要说人话，库里一个字都不能变
	dry, err := svc.BackfillLith(ctx, mineID, ds.ID, LithBackfillRequest{})
	if err != nil {
		t.Fatalf("干跑失败：%v", err)
	}
	if !dry.DryRun {
		t.Error("默认应为干跑")
	}
	if dry.IntervalTotal != 3 || dry.IntervalMissing != 3 || dry.IntervalFilled != 2 {
		t.Errorf("段统计错误：total=%d missing=%d filled=%d，期望 3/3/2",
			dry.IntervalTotal, dry.IntervalMissing, dry.IntervalFilled)
	}
	if dry.UnmappedDesc["黏土"] != 1 {
		t.Errorf("「黏土」应记为映射不出，实得 %v", dry.UnmappedDesc)
	}
	if dry.SampleFilled != 3 || dry.SampleSkipped != 1 || dry.SampleNoSegment != 2 {
		t.Errorf("样品统计错误：filled=%d skipped=%d noSeg=%d，期望 3/1/2",
			dry.SampleFilled, dry.SampleSkipped, dry.SampleNoSegment)
	}
	if dry.SampleStraddle != 1 {
		t.Errorf("跨段样品应为 1（S3），实得 %d", dry.SampleStraddle)
	}
	assertLithCodes(t, svc, ds.ID, map[string]string{"S1": "", "S2": "", "S6": "SOIL"})

	// ② 执行
	falseVal := false
	run, err := svc.BackfillLith(ctx, mineID, ds.ID, LithBackfillRequest{DryRun: &falseVal})
	if err != nil {
		t.Fatalf("执行失败：%v", err)
	}
	if run.IntervalFilled != 2 || run.SampleFilled != 3 {
		t.Errorf("实际落库行数错误：段 %d 行、样品 %d 行，期望 2/3", run.IntervalFilled, run.SampleFilled)
	}
	assertLithCodes(t, svc, ds.ID, map[string]string{
		"S1": "WASTE", "S2": "ORE", "S3": "ORE", "S4": "", "S5": "", "S6": "SOIL",
	})

	var intervals []LithologyInterval
	if err := db.Where("dataset_id = ?", ds.ID).Order("depth_from ASC").Find(&intervals).Error; err != nil {
		t.Fatalf("读分层失败：%v", err)
	}
	if intervals[0].LithCode == nil || *intervals[0].LithCode != "WASTE" {
		t.Errorf("0~20 段代号应为 WASTE，实得 %v", intervals[0].LithCode)
	}
	if intervals[1].LithCode == nil || *intervals[1].LithCode != "ORE" {
		t.Errorf("20~60 段代号应为 ORE，实得 %v", intervals[1].LithCode)
	}
	if intervals[2].LithCode != nil {
		t.Errorf("「黏土」段应保持无代号（不硬填 UNKNOWN），实得 %v", *intervals[2].LithCode)
	}

	// ③ 幂等：再跑一次影响 0 行，已有代号（含人工录的 SOIL）不被冲掉
	again, err := svc.BackfillLith(ctx, mineID, ds.ID, LithBackfillRequest{DryRun: &falseVal})
	if err != nil {
		t.Fatalf("幂等重跑失败：%v", err)
	}
	if again.IntervalFilled != 0 || again.SampleFilled != 0 {
		t.Errorf("重复执行应 0 变更，实得 段 %d / 样品 %d", again.IntervalFilled, again.SampleFilled)
	}
	assertLithCodes(t, svc, ds.ID, map[string]string{"S1": "WASTE", "S6": "SOIL"})
}

// TestIntegrationLithBackfillNeedsIntervals 没有岩性分层时，要明确让用户先导岩性表，
// 而不是返回一堆"0 变更"让人以为点错了。
func TestIntegrationLithBackfillNeedsIntervals(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)

	ds, err := svc.CreateDataset(ctx, mineID, DatasetCreate{
		Code: "DB-NOLITH", Name: "无岩性库", DatasetType: "drillhole", ElementCodes: []string{"Au"},
	})
	if err != nil {
		t.Fatalf("建数据集失败：%v", err)
	}
	_, err = svc.BackfillLith(ctx, mineID, ds.ID, LithBackfillRequest{})
	if err == nil {
		t.Fatal("没有岩性分层时应报错")
	}
	var e *errs.Error
	if !asErr(err, &e) || e.Code != errs.CodeImportUnsup {
		t.Fatalf("应报 40006，实得 %v", err)
	}
	if !strings.Contains(e.Msg, "岩性表") {
		t.Errorf("提示应引导先导岩性表，实得：%s", e.Msg)
	}
}

// assertLithCodes 断言若干样品的 lith_code（空串表示应为空/NULL）。
func assertLithCodes(t *testing.T, svc *Service, datasetID int64, want map[string]string) {
	t.Helper()
	var samples []Sample
	if err := svc.repo.DB().Where("dataset_id = ? AND deleted_at IS NULL", datasetID).
		Find(&samples).Error; err != nil {
		t.Fatalf("读样品失败：%v", err)
	}
	got := make(map[string]string, len(samples))
	for _, s := range samples {
		if s.LithCode != nil {
			got[s.SampleNo] = *s.LithCode
		} else {
			got[s.SampleNo] = ""
		}
	}
	for no, w := range want {
		if got[no] != w {
			t.Errorf("样品 %s 的岩性代号应为 %q，实得 %q", no, w, got[no])
		}
	}
}
