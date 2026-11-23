package reserve

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// TestIntegrationSectionWall 切片墙接口：一次取回整系列的断面 + 轮廓。
//
// 这条用例锁的不是"接口能跑"，而是**三维落位的前提**：
//   - 断面必须按桩号升序（墙是从一侧推向另一侧的一叠切片，顺序错了墙就是折的）；
//   - 每条断面都必须带 trace（三维用它算平面原点与走向；没有它就只能瞎猜位置）；
//   - 没有轮廓的断面，polygons 必须是 []（JSON null 会让前端墙渲染直接崩，PG-42 事故）；
//   - 不泄漏 version / createdBy / mineId 这类内部列（三维是外部视图）。
func TestIntegrationSectionWall(t *testing.T) {
	db := openTestDB(t)
	f := newSectionFixture(t, db)
	ctx := context.Background()

	// 4 条断面，前 3 条有矿（面积 400/600/300），第 4 条故意不画
	areas := []float64{400, 600, 300}
	series := f.makeSeries(t, 90, 50, 0, 150, areas)

	wall, err := f.svc.SectionWall(ctx, f.mineID, series.Series.ID)
	if err != nil {
		t.Fatalf("取切片墙失败：%v", err)
	}
	if wall.Series.ID != series.Series.ID {
		t.Fatalf("系列 ID 应为 %d，实得 %d", series.Series.ID, wall.Series.ID)
	}
	if len(wall.Sections) != 4 {
		t.Fatalf("0~150 按 50 m 间距应有 4 条断面，实得 %d", len(wall.Sections))
	}
	if !almostEqual(wall.Series.Azimuth, 90, 1e-9) {
		t.Errorf("系列方位应为 90，实得 %v", wall.Series.Azimuth)
	}

	for i, sec := range wall.Sections {
		want := float64(i) * 50
		if !almostEqual(sec.Station, want, 1e-9) {
			t.Errorf("第 %d 条桩号 %.9f，期望 %.9f（顺序错则墙是折的）", i+1, sec.Station, want)
		}
		if !strings.HasPrefix(sec.Trace, "LINESTRING") {
			t.Errorf("第 %d 条 trace 不是 LINESTRING：%q", i+1, sec.Trace)
		}
		if i >= len(areas) {
			continue // 第 4 条无轮廓，下面单独断言
		}
		if len(sec.Polygons) != 1 {
			t.Fatalf("第 %d 条应有 1 条轮廓，实得 %d", i+1, len(sec.Polygons))
		}
		p := sec.Polygons[0]
		if p.Kind != PolygonKindOre {
			t.Errorf("第 %d 条轮廓类型应为 ore，实得 %q", i+1, p.Kind)
		}
		if !strings.HasPrefix(p.Geometry, "POLYGON") {
			t.Errorf("第 %d 条轮廓几何不是 POLYGON：%q", i+1, p.Geometry)
		}
		if p.AreaValue == nil || !almostEqual(*p.AreaValue, areas[i], 1e-6) {
			t.Errorf("第 %d 条面积应为 %v，实得 %v", i+1, areas[i], p.AreaValue)
		}
	}

	// 没画轮廓的断面：空切片，不是 nil —— 序列化后必须是 [] 而不是 null
	last := wall.Sections[len(wall.Sections)-1]
	if last.Polygons == nil {
		t.Fatal("无轮廓断面的 Polygons 必须是 []，nil 会被序列化成 JSON null")
	}
	if len(last.Polygons) != 0 {
		t.Fatalf("第 4 条不该有轮廓，实得 %d 条", len(last.Polygons))
	}
	lastJSON, err := json.Marshal(last)
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	if !strings.Contains(string(lastJSON), `"polygons":[]`) {
		t.Errorf("无轮廓断面必须序列化成 \"polygons\":[]，实际：%s", lastJSON)
	}

	// 内部列不泄漏：三维视图只该看到几何与展示需要的字段
	all, err := json.Marshal(wall)
	if err != nil {
		t.Fatalf("序列化整墙失败：%v", err)
	}
	for _, banned := range []string{"createdBy", "deletedAt", "mineId", `"version"`} {
		if strings.Contains(string(all), banned) {
			t.Errorf("切片墙响应泄漏了内部列 %s", banned)
		}
	}
}

// TestIntegrationSectionWallNotFound 越权/不存在的系列必须报"找不到"，不能回空墙。
//
// 为什么单独钉：如果查不到系列时返回"空墙"，前端会显示"这个系列没有断面"，
// 用户会以为是自己没切制成功，而不是"选错了矿山/系列被删了"——排查方向直接跑偏。
func TestIntegrationSectionWallNotFound(t *testing.T) {
	db := openTestDB(t)
	f := newSectionFixture(t, db)
	ctx := context.Background()

	series := f.makeSeries(t, 90, 50, 0, 50, []float64{100})

	if _, err := f.svc.SectionWall(ctx, f.mineID, 999999); err == nil {
		t.Fatal("不存在的系列应报错，实际返回了空墙")
	}
	if _, err := f.svc.SectionWall(ctx, f.mineID+1000, series.Series.ID); err == nil {
		t.Fatal("跨矿山访问系列应报错（mine_id 隔离）")
	}
	if _, err := f.svc.SectionWall(ctx, f.mineID, 0); err == nil {
		t.Fatal("seriesId=0 应报参数错误")
	}
}

// TestIntegrationSectionWallEmptyIsArray 系列还没画任何轮廓时回 []，不回 null。
//
// 这条是 PG-42 的同型回归：新建系列、一条都没画，是最常见的初始状态，
// 恰恰最容易踩空集合序列化。
func TestIntegrationSectionWallEmptyIsArray(t *testing.T) {
	db := openTestDB(t)
	f := newSectionFixture(t, db)
	ctx := context.Background()

	series := f.makeSeries(t, 90, 50, 0, 100, nil) // 一条轮廓都不画

	wall, err := f.svc.SectionWall(ctx, f.mineID, series.Series.ID)
	if err != nil {
		t.Fatalf("取空墙失败：%v", err)
	}
	if len(wall.Sections) != 3 {
		t.Fatalf("0~100 按 50 m 应有 3 条断面，实得 %d", len(wall.Sections))
	}
	for _, sec := range wall.Sections {
		if sec.Polygons == nil {
			t.Fatalf("断面 %s 的 Polygons 是 nil，必须是 []", sec.SectionNo)
		}
	}

	b, err := json.Marshal(wall)
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	if strings.Contains(string(b), `"polygons":null`) {
		t.Errorf("空轮廓不能序列化成 null：%s", b)
	}
}
