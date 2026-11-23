// perf_integration_test.go B-08 收口：B-01/B-02/B-07 的性能指标要有人守着。
//
// 设计给的验收标准是「万级点导入 < 3 s」「1 万点建网 < 2 s」「等高线秒级」。
// 此前只在交付报告里手工实测过一次，代码里没有任何东西拦得住"某次改动让它慢 5 倍"
// ——而这类退化在功能测试里完全看不出来，测试照样全绿，只是甲方现场开始转圈。
//
// 门限取设计的 3~4 倍：抓的是**数量级退化**，不是 100 ms 的机器抖动。
// 本机实测导入 ~1 s、建网 ~0.7 s，余量足够；真慢 4 倍就是真出事了。
// `-short` 下跳过，日常改代码不必等这 4 秒。
package surface

import (
	"context"
	"testing"
	"time"
)

const (
	perfImportLimit  = 12 * time.Second // 设计 3 s
	perfBuildLimit   = 8 * time.Second  // 设计 2 s
	perfContourLimit = 3 * time.Second  // B-07 实测 38 ms（19602 面）
)

// TestIntegrationPerf10kPoints 1 万点：导入、建网、等高线三段耗时 + 面数正确性。
//
// 面数断言不是凑数：100×100 规则网格的 Delaunay 结果必须是 2×99×99 = 19602 面。
// 如果三角化退化（比如边界点被漏掉、退化面没过滤干净），面数会偏差，
// 而体积/等高线的数值偏差可能小到看不出来。
func TestIntegrationPerf10kPoints(t *testing.T) {
	if testing.Short() {
		t.Skip("性能冒烟测试在 -short 下跳过")
	}
	db := openTestDB(t)
	mineID := setupMine(t, db)
	fs := newFileService(t, db)
	svc := NewService(NewRepo(db)).WithFiles(fs)
	ctx := context.Background()

	// z = 100 + 5x：x ∈ [0,10] → 落差 50 m，等高距 2 能出 25 条线
	body := gridPlaneCSV(99, func(x, _ float64) float64 { return 100 + 5*x })
	fileID := uploadCSV(t, fs, mineID, body)

	t0 := time.Now()
	imp, err := svc.ImportPointSet(ctx, mineID, 1, ImportRequest{
		Code: "PS-10K", Name: "万点地表", SourceType: "csv", FileID: fileID,
		DedupeRule: "average", DedupeDist: 0.01,
	})
	importDur := time.Since(t0)
	if err != nil {
		t.Fatalf("导入 1 万点失败：%v", err)
	}
	if imp.PointSet.ValidCount != 10000 {
		t.Fatalf("有效点应为 10000，实际 %d", imp.PointSet.ValidCount)
	}

	t1 := time.Now()
	br, err := svc.BuildDtm(ctx, mineID, 1, BuildRequest{
		Code: "DTM-10K", Name: "万点地表", PointSetID: imp.PointSet.ID,
	})
	acceptDur := time.Since(t1)
	if err != nil {
		t.Fatalf("受理构网失败：%v", err)
	}

	t2 := time.Now()
	if err := svc.ExecuteBuild(ctx, mineID, br.DtmID, nil); err != nil {
		t.Fatalf("1 万点构网失败：%v", err)
	}
	buildDur := time.Since(t2)

	dtm, err := svc.GetDtm(ctx, mineID, br.DtmID)
	if err != nil {
		t.Fatalf("读 DTM 失败：%v", err)
	}
	if dtm.FaceCount != 19602 {
		t.Fatalf("100×100 规则网应得 19602 面（2×99×99），实际 %d", dtm.FaceCount)
	}
	if dtm.PointCount != 10000 {
		t.Fatalf("DTM 点数字段应为 10000，实际 %d", dtm.PointCount)
	}

	t3 := time.Now()
	cont, err := svc.Contours(ctx, mineID, br.DtmID, ContourQuery{Interval: 2, IndexEvery: 5})
	contourDur := time.Since(t3)
	if err != nil {
		t.Fatalf("等高线生成失败：%v", err)
	}
	if len(cont.Lines) == 0 {
		t.Fatal("50 m 落差、等高距 2 m 应生成多条等高线，实际 0 条")
	}

	t.Logf("万点链路：导入 %v（限 %v）、受理 %v、构网 %v（限 %v）、等高线 %v（限 %v）；"+
		"面 %d、块 %d、等高线 %d 条",
		importDur.Round(time.Millisecond), perfImportLimit,
		acceptDur.Round(time.Millisecond),
		buildDur.Round(time.Millisecond), perfBuildLimit,
		contourDur.Round(time.Millisecond), perfContourLimit,
		dtm.FaceCount, dtm.ChunkCount, len(cont.Lines))

	if importDur > perfImportLimit {
		t.Fatalf("1 万点导入耗时 %v，超过门限 %v（设计标准 3 s，已放宽 4 倍）", importDur, perfImportLimit)
	}
	if buildDur > perfBuildLimit {
		t.Fatalf("1 万点构网耗时 %v，超过门限 %v（设计标准 2 s，已放宽 4 倍）", buildDur, perfBuildLimit)
	}
	if contourDur > perfContourLimit {
		t.Fatalf("1 万面等高线耗时 %v，超过门限 %v（实测基准 ~40 ms）", contourDur, perfContourLimit)
	}
}
