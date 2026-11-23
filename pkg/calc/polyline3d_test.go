package calc

import (
	"math"
	"testing"
)

// TestInterpolatePoint3 沿折线按弧长定位。
//
// 期望值用解析解（沿 X 轴的直线 → 位置就是 (d,0,z)），不从实现里抄。
func TestInterpolatePoint3(t *testing.T) {
	pts := []Point3{{E: 0, N: 0, Z: 1000}, {E: 100, N: 0, Z: 1000}}

	pos, tan, clamped, err := InterpolatePoint3(pts, 10)
	if err != nil {
		t.Fatalf("插值失败：%v", err)
	}
	if math.Abs(pos.E-10) > 1e-9 || math.Abs(pos.N) > 1e-9 || math.Abs(pos.Z-1000) > 1e-9 {
		t.Errorf("桩号 10 的位置 = (%v,%v,%v)，期望 (10,0,1000)", pos.E, pos.N, pos.Z)
	}
	if math.Abs(tan.E-1) > 1e-9 || math.Abs(tan.N) > 1e-9 {
		t.Errorf("切线 = (%v,%v,%v)，期望 +E 单位向量", tan.E, tan.N, tan.Z)
	}
	if clamped {
		t.Error("桩号 10 在导线内，不应被夹紧")
	}

	// 超长：夹到末端并回报 clamped（现场量距比导线略长很常见，不该直接报错）。
	pos, _, clamped, err = InterpolatePoint3(pts, 150)
	if err != nil {
		t.Fatalf("超长插值失败：%v", err)
	}
	if !clamped {
		t.Error("桩号 150 超过导线长度 100，应回报 clamped")
	}
	if math.Abs(pos.E-100) > 1e-9 {
		t.Errorf("夹紧后位置 E = %v，期望 100", pos.E)
	}

	// 少于 2 点必须报错（否则会返回零值点，断面落在坐标原点——离矿山几千公里）。
	if _, _, _, err := InterpolatePoint3([]Point3{{E: 1}}, 0); err == nil {
		t.Error("单点折线应报错")
	}
	// 全部重合 → 总长为 0，也不能静默返回。
	if _, _, _, err := InterpolatePoint3([]Point3{{}, {}}, 0); err == nil {
		t.Error("零长折线应报错")
	}
}

// TestInterpolatePoint3MultiSegment 多段折线上的定位（弧长跨段）。
func TestInterpolatePoint3MultiSegment(t *testing.T) {
	// 先向北 30 m，再向东 40 m，总长 70 m。桩号 50 落在第二段 20 m 处。
	pts := []Point3{{E: 0, N: 0, Z: 0}, {E: 0, N: 30, Z: 0}, {E: 40, N: 30, Z: 0}}
	pos, tan, _, err := InterpolatePoint3(pts, 50)
	if err != nil {
		t.Fatalf("插值失败：%v", err)
	}
	if math.Abs(pos.E-20) > 1e-9 || math.Abs(pos.N-30) > 1e-9 {
		t.Errorf("桩号 50 的位置 = (%v,%v)，期望 (20,30)", pos.E, pos.N)
	}
	if math.Abs(tan.E-1) > 1e-9 || math.Abs(tan.N) > 1e-9 {
		t.Errorf("第二段切线 = (%v,%v)，期望 +E", tan.E, tan.N)
	}
}

// TestSectionPlaneBasis 断面放置基：右向与倾角。
//
// 关键断言是右向的**方向**：前进向东时右手边是南（N 减小）。
// 写反的话断面会整个镜像到巷道另一侧，面积一样、位置全错。
func TestSectionPlaneBasis(t *testing.T) {
	right, tilt, err := SectionPlaneBasis(Point3{E: 1, N: 0, Z: 0})
	if err != nil {
		t.Fatalf("基准计算失败：%v", err)
	}
	if math.Abs(right.E) > 1e-9 || math.Abs(right.N+1) > 1e-9 {
		t.Errorf("前进 +E 时的右向 = (%v,%v)，期望 (0,-1)", right.E, right.N)
	}
	if tilt != 0 {
		t.Errorf("水平导线倾角 = %v，期望 0", tilt)
	}

	// 45° 下坡：倾角应报 45。
	_, tilt, err = SectionPlaneBasis(Point3{E: 1, N: 0, Z: -1})
	if err != nil {
		t.Fatalf("斜线基准失败：%v", err)
	}
	if math.Abs(tilt-45) > 1e-6 {
		t.Errorf("1:1 下坡倾角 = %v，期望 45", tilt)
	}

	// 竖直导线（竖井/天井）：水平分量≈0，必须报错而不是给一个随机右向。
	if _, _, err := SectionPlaneBasis(Point3{E: 0, N: 0, Z: -1}); err == nil {
		t.Error("竖直切线应报错")
	}
}

// TestPlaceSection3D 局部点列转世界坐标。
func TestPlaceSection3D(t *testing.T) {
	right := Point3{E: 0, N: -1, Z: 0}
	at := Point3{E: 10, N: 0, Z: 1000}
	local := [][2]float64{{-1.2, -1.0}, {1.2, -1.0}, {1.2, 1.4}, {-1.2, 1.4}}
	got := PlaceSection3D(local, at, right)

	want := []Point3{
		{E: 10, N: 1.2, Z: 999},
		{E: 10, N: -1.2, Z: 999},
		{E: 10, N: -1.2, Z: 1001.4},
		{E: 10, N: 1.2, Z: 1001.4},
	}
	for i := range want {
		if math.Abs(got[i].E-want[i].E) > 1e-9 ||
			math.Abs(got[i].N-want[i].N) > 1e-9 ||
			math.Abs(got[i].Z-want[i].Z) > 1e-9 {
			t.Errorf("第 %d 点 = (%.4f,%.4f,%.4f)，期望 (%.4f,%.4f,%.4f)",
				i, got[i].E, got[i].N, got[i].Z, want[i].E, want[i].N, want[i].Z)
		}
	}
}

// TestPolygonZWKT WKT 文本格式与自动闭合。
func TestPolygonZWKT(t *testing.T) {
	wkt, err := PolygonZWKT([]Point3{{E: 1, N: 2, Z: 3}, {E: 4, N: 5, Z: 6}, {E: 7, N: 8, Z: 9}})
	if err != nil {
		t.Fatalf("生成 WKT 失败：%v", err)
	}
	want := "POLYGON Z((1 2 3,4 5 6,7 8 9,1 2 3))"
	if wkt != want {
		t.Errorf("WKT = %q，期望 %q", wkt, want)
	}

	// 已闭合的输入不重复追加首点（否则 PostGIS 会多一个重复顶点）。
	wkt, err = PolygonZWKT([]Point3{{E: 1, N: 2, Z: 3}, {E: 4, N: 5, Z: 6}, {E: 1, N: 2, Z: 3}})
	if err != nil {
		t.Fatalf("生成 WKT 失败：%v", err)
	}
	if wkt != "POLYGON Z((1 2 3,4 5 6,1 2 3))" {
		t.Errorf("已闭合输入的 WKT = %q", wkt)
	}

	// 少于 3 点：PostGIS 会抛难懂的 XX000，这里提前拦住。
	if _, err := PolygonZWKT([]Point3{{E: 1, N: 2, Z: 3}, {E: 4, N: 5, Z: 6}}); err == nil {
		t.Error("两点多边形应报错")
	}
}

// TestPolylineLength3 折线长度。
func TestPolylineLength3(t *testing.T) {
	// 3-4-5 直角三角形两段：3 + 4 = 7。
	pts := []Point3{{E: 0, N: 0, Z: 0}, {E: 3, N: 0, Z: 0}, {E: 3, N: 4, Z: 0}}
	if got := PolylineLength3(pts); math.Abs(got-7) > 1e-9 {
		t.Errorf("折线长度 = %v，期望 7", got)
	}
	// 含高程：两点间三维距离 sqrt(3²+4²+12²) = 13。
	pts = []Point3{{E: 0, N: 0, Z: 0}, {E: 3, N: 4, Z: 12}}
	if got := PolylineLength3(pts); math.Abs(got-13) > 1e-9 {
		t.Errorf("三维长度 = %v，期望 13", got)
	}
}
