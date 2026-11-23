package calc

import (
	"math"
	"testing"
)

func TestDedupeRules(t *testing.T) {
	base := []SurfacePoint{
		{No: "A", E: 100.000, N: 200.000, Z: 10},
		{No: "B", E: 100.004, N: 200.003, Z: 12}, // 与 A 相距 0.005 < 0.01
		{No: "C", E: 100.020, N: 200.000, Z: 11}, // 与 A 相距 0.02 > 0.01
	}

	cases := []struct {
		rule string
		z    float64
		len  int
	}{
		{DedupeHighest, 12, 2},
		{DedupeLowest, 10, 2},
		{DedupeAverage, 11, 2},
		{DedupeFirst, 10, 2},
	}
	for _, c := range cases {
		out, st := DedupeSurfacePoints(base, DedupeOptions{Rule: c.rule, Dist: 0.01})
		if len(out) != c.len {
			t.Fatalf("%s：期望 %d 点，实得 %d", c.rule, c.len, len(out))
		}
		if st.Merged != 1 {
			t.Fatalf("%s：应合并 1 点，实得 %d", c.rule, st.Merged)
		}
		if math.Abs(out[0].Z-c.z) > 1e-9 {
			t.Fatalf("%s：合并后高程应为 %v，实得 %v", c.rule, c.z, out[0].Z)
		}
		if out[0].No != "A" {
			t.Fatalf("%s：点号应保留首次出现的 A，实得 %s", c.rule, out[0].No)
		}
	}
}

func TestDedupeCrossCell(t *testing.T) {
	// 两点相距 0.002 m，但恰好跨在网格分界两侧（E=0.0099 与 0.0101）。
	// 只查"同格"的实现会漏掉这一对，必须查 9 邻格。
	pts := []SurfacePoint{
		{No: "A", E: 0.0099, N: 0.5, Z: 5},
		{No: "B", E: 0.0101, N: 0.5, Z: 6},
	}
	out, st := DedupeSurfacePoints(pts, DedupeOptions{Rule: DedupeHighest, Dist: 0.01})
	if len(out) != 1 || st.Merged != 1 {
		t.Fatalf("跨格重复点未合并：len=%d merged=%d", len(out), st.Merged)
	}
	if out[0].Z != 6 {
		t.Fatalf("highest 规则应取 6，实得 %v", out[0].Z)
	}
}

func TestDedupeDisabled(t *testing.T) {
	pts := []SurfacePoint{{No: "A", E: 1, N: 1, Z: 1}, {No: "B", E: 1, N: 1, Z: 2}}
	out, st := DedupeSurfacePoints(pts, DedupeOptions{Rule: DedupeHighest, Dist: 0})
	if len(out) != 2 || st.Merged != 0 {
		t.Fatalf("Dist=0 不应去重：len=%d merged=%d", len(out), st.Merged)
	}
	if out, _ := DedupeSurfacePoints(nil, DedupeOptions{Rule: DedupeFirst, Dist: 0.01}); len(out) != 0 {
		t.Fatal("空输入应返回空切片")
	}
}

func TestMarkPointAnomalies(t *testing.T) {
	zmin, zmax := 900.0, 1100.0
	pts := []SurfacePoint{
		{No: "ok", Z: 1000},
		{No: "zero", Z: 0},
		{No: "low", Z: 800},
		{No: "high", Z: 1200},
		{No: "nan", Z: math.NaN()},
	}
	if n := MarkPointAnomalies(pts, &zmin, &zmax); n != 4 {
		t.Fatalf("应标记 4 个异常点，实得 %d", n)
	}
	if pts[0].IsAnomaly {
		t.Fatal("正常点被误标")
	}
	for _, i := range []int{1, 2, 3, 4} {
		if !pts[i].IsAnomaly || pts[i].Anomaly == "" {
			t.Fatalf("第 %d 个点应标记异常并带说明：%+v", i, pts[i])
		}
	}

	// 不传围栏时只判 0 与非有限值
	pts2 := []SurfacePoint{{Z: 0}, {Z: -500}, {Z: 12}}
	if n := MarkPointAnomalies(pts2, nil, nil); n != 1 {
		t.Fatalf("无围栏时应只标记高程 0，实得 %d", n)
	}
}
