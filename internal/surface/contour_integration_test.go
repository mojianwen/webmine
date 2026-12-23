package surface

import (
	"context"
	"math"
	"strings"
	"testing"
)

// B-07 集成：真实 DTM（经导入→构网→分块→解码）→ 等高线 → DXF → 剖面 → DXF。
//
// 走完整链路而不是拿内存里的三角面直接调算法：分块编码/解码、跨块顶点偏移、
// 元数据与载荷一致性这些环节只有走了才知道，而它们在三维渲染里已经埋过一次雷。
func TestIntegrationContoursAndSection(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	fs := newFileService(t, db)
	svc := NewService(NewRepo(db)).WithFiles(fs)
	ctx := context.Background()

	// z = 100 + 5x（网格 0~10 m）：等高线应是一组平行于 N 轴的直线，x = (z-100)/5。
	// 用 5 的坡度而不是 0.1：z 范围只有 1 m 时，2 m 等高距会产生不了任何一层。
	id := buildPlaneDtm(t, svc, fs, mineID, "DTM-B07", 12, func(x, y float64) float64 { return 100 + x*5 })

	// ---- 等高线 ----
	res, err := svc.Contours(ctx, mineID, id, ContourQuery{Interval: 7})
	if err != nil {
		t.Fatalf("生成等高线失败：%v", err)
	}
	if len(res.Lines) == 0 {
		t.Fatal("等高线为空")
	}
	// 网格范围取决于 gridPlaneCSV(12)，这里只断言"每条线的点都在自己的等高面上"
	checked := 0
	for _, l := range res.Lines {
		if math.Abs(l.Elevation/7-math.Round(l.Elevation/7)) > 1e-9 {
			t.Errorf("等高线高程 %v 不是等高距 7 的整数倍", l.Elevation)
		}
		wantX := (l.Elevation - 100) / 5
		for _, p := range l.Points {
			checked++
			// 解析解：z = 100 + 5x ⇒ x = (z-100)/5。
			// 容差 1 mm：CSV 的高程只存 6 位小数、坐标 4 位小数，再经去重平均，
			// 实测链路偏差 2.4e-5 m（纯算法单测能到 1e-6，见 pkg/calc）。
			// 1 mm 的平面偏差在任何工程判读里都不可见，收紧到 1e-6 只会变成"测试自己写死自己"。
			if math.Abs(p[0]-wantX) > 1e-3 {
				t.Errorf("z=%v 的等高线上点 x=%v，理论 x=%v", l.Elevation, p[0], wantX)
			}
			// 7 m 等高距 / 5 坡度 = 1.4 m 间距，等高线之间应平行且等距
		}
	}
	if checked < 20 {
		t.Errorf("校验点太少（%d）", checked)
	}
	t.Logf("等高线 %d 条 / %d 个点，全部落在理论位置", len(res.Lines), checked)

	// ---- 等高线 DXF ----
	f, err := svc.ExportContoursDxf(ctx, mineID, id, ContourQuery{Interval: 7, IndexEvery: 5})
	if err != nil {
		t.Fatalf("导出等高线 DXF 失败：%v", err)
	}
	assertDXF(t, f)
	if !strings.Contains(f.FileName, "等高线") {
		t.Errorf("文件名应含「等高线」：%q", f.FileName)
	}

	// ---- 剖面：沿 E 方向横穿 ----
	// 取范围中点，用 mesh 反算（gridPlaneCSV 的坐标起点不确定，从网格取）
	mesh, err := svc.meshForExport(ctx, mineID, id)
	if err != nil {
		t.Fatalf("取网格失败：%v", err)
	}
	e0, e1, n0, n1 := meshExtent(mesh)
	midN := (n0 + n1) / 2

	prof, err := svc.SectionProfile(ctx, mineID, id, SectionQuery{X1: e0, Y1: midN, X2: e1, Y2: midN})
	if err != nil {
		t.Fatalf("切剖面失败：%v", err)
	}
	if math.Abs(prof.Length-(e1-e0)) > 1e-6 {
		t.Errorf("剖面长 期望 %v，实际 %v", e1-e0, prof.Length)
	}
	// z = 100 + 5x ⇒ 起点 z=100+5·e0，终点 z=100+5·e1
	zStart, zEnd := 100+5*e0, 100+5*e1
	if math.Abs(prof.ZMin-math.Min(zStart, zEnd)) > 0.05 {
		t.Errorf("剖面最低点 期望 ≈%v，实际 %v", math.Min(zStart, zEnd), prof.ZMin)
	}
	if math.Abs(prof.ZMax-math.Max(zStart, zEnd)) > 0.05 {
		t.Errorf("剖面最高点 期望 ≈%v，实际 %v", math.Max(zStart, zEnd), prof.ZMax)
	}
	st := prof.Points[0]
	if math.Abs(st.Dist) > 1e-6 {
		t.Errorf("剖面首点 dist 应为 0，实际 %v", st.Dist)
	}
	end := prof.Points[len(prof.Points)-1]
	if math.Abs(end.Dist-prof.Length) > 1e-6 {
		t.Errorf("剖面末点 dist 应为全长 %v，实际 %v", prof.Length, end.Dist)
	}
	t.Logf("剖面 长 %.1fm 点 %d 个 Z %.2f~%.2f", prof.Length, len(prof.Points), prof.ZMin, prof.ZMax)

	// ---- 剖面 DXF ----
	sf, err := svc.ExportSectionDxf(ctx, mineID, id, SectionQuery{X1: e0, Y1: midN, X2: e1, Y2: midN})
	if err != nil {
		t.Fatalf("导出剖面 DXF 失败：%v", err)
	}
	assertDXF(t, sf)
	if !strings.Contains(sf.FileName, "剖面") {
		t.Errorf("文件名应含「剖面」：%q", f.FileName)
	}
}

// 参数校验：非法输入要报业务错（40001），不能落到内部错误。
func TestIntegrationContourValidation(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	fs := newFileService(t, db)
	svc := NewService(NewRepo(db)).WithFiles(fs)
	ctx := context.Background()
	id := buildPlaneDtm(t, svc, fs, mineID, "DTM-B07V", 6, func(x, y float64) float64 { return 100 + x*5 })

	cases := []struct {
		name string
		q    ContourQuery
	}{
		{"等高距为 0", ContourQuery{Interval: 0}},
		{"等高距过小", ContourQuery{Interval: 0.01}},
		{"等高距过大", ContourQuery{Interval: 500}},
	}
	for _, c := range cases {
		if _, err := svc.Contours(ctx, mineID, id, c.q); err == nil {
			t.Errorf("%s：应报错，实际成功", c.name)
		}
	}

	// 剖面：起点终点重合
	if _, err := svc.SectionProfile(ctx, mineID, id, SectionQuery{X1: 500000, Y1: 4000000, X2: 500000, Y2: 4000000}); err == nil {
		t.Error("零长度剖切线应报错")
	}
	// 剖面：完全在地形之外
	if _, err := svc.SectionProfile(ctx, mineID, id, SectionQuery{X1: -1e6, Y1: -1e6, X2: -1e6 + 100, Y2: -1e6}); err == nil {
		t.Error("地形外的剖切线应报错")
	}
}

// assertDXF 抽查 DXF 结构（完整校验见注入脚本 + ezdxf，这里守"别退化成空文件/半截文件"）。
func assertDXF(t *testing.T, f *ExportFile) {
	t.Helper()
	if f == nil || len(f.Content) < 200 {
		t.Fatalf("DXF 内容过短（%d 字节），疑似空文件", len(f.Content))
	}
	s := string(f.Content)
	if !strings.HasPrefix(s, "0\nSECTION") {
		t.Errorf("DXF 应以 SECTION 开头，实际前 20 字节：%q", s[:minInt(20, len(s))])
	}
	if !strings.HasSuffix(s, "0\nEOF\n") {
		t.Error("DXF 应以 0/EOF 收尾")
	}
	if !strings.Contains(s, "AC1009") {
		t.Error("缺少 $ACADVER=AC1009")
	}
	if !strings.Contains(s, "$INSUNITS\n70\n6\n") {
		t.Error("地形未声明米")
	}
	if !strings.Contains(s, "$EXTMAX") {
		t.Error("缺少 $EXTMAX（CAD 打开后视口会停在原点）")
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
