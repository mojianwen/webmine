package geom

import (
	"math"
	"testing"
)

// straightSections 沿 +X 造 m 个等截面正 n 边形断面（等截面直巷，桩号每 5 m）。
func straightSections(m, n int, radius float64) []SkinSection {
	secs := make([]SkinSection, 0, m)
	for i := 0; i < m; i++ {
		x := float64(i) * 5
		secs = append(secs, SkinSection{Station: x, Ring: regularRing(x, radius, n)})
	}
	return secs
}

// TestSimplifySectionsStraightRun 等截面直巷：81 个断面一路跨到末端，只剩首末。
//
// 这是裁剪性能的关键用例：面数 650 → 20 量级，CG_MakeSolid 从 4 分 38 秒
// 回到毫秒级，而几何一个点都没动（中间断面本来就落在首末顶点的连线上）。
func TestSimplifySectionsStraightRun(t *testing.T) {
	secs := straightSections(81, 4, 2)
	out, removed := SimplifySections(secs, SectSimplifyTolM)
	if len(out) != 2 {
		t.Errorf("等截面直巷应简化到 2 个断面，实得 %d（删了 %d）", len(out), removed)
	}
	if removed != 79 {
		t.Errorf("应删掉 79 个中间断面，实得 %d", removed)
	}
	if out[0].Station != secs[0].Station || out[len(out)-1].Station != secs[len(secs)-1].Station {
		t.Error("首末断面必须保留：删了实体端点就移位")
	}

	// 体积必须一点不差：棱柱公式对线性插值的断面是精确的。
	full, err := Skin(SkinInput{Sections: secs})
	if err != nil {
		t.Fatalf("蒙皮失败：%v", err)
	}
	slim, err := Skin(SkinInput{Sections: out})
	if err != nil {
		t.Fatalf("简化后蒙皮失败：%v", err)
	}
	if math.Abs(full.VolumePrism-slim.VolumePrism) > 1e-6 {
		t.Errorf("简化改变了体积：%.9f → %.9f", full.VolumePrism, slim.VolumePrism)
	}
	if slim.FaceCount >= full.FaceCount/10 {
		t.Errorf("面数应降一个数量级以上：%d → %d", full.FaceCount, slim.FaceCount)
	}
}

// TestSimplifySectionsKeepsBend 方向变化处不能跨过去：插值出来的断面会跑到
// 巷道外面，几何被"拉直"。
func TestSimplifySectionsKeepsBend(t *testing.T) {
	// 沿 +X 三段，第三段折向 +Y：中点 (10,0) 之后 y 开始增加。
	secs := []SkinSection{
		{Station: 0, Ring: regularRing(0, 2, 4)},
		{Station: 5, Ring: regularRing(5, 2, 4)},
		{Station: 10, Ring: regularRing(10, 2, 4)},
		{Station: 15, Ring: shiftY(regularRing(10, 2, 4), 5)},
		{Station: 20, Ring: shiftY(regularRing(10, 2, 4), 10)},
	}
	out, _ := SimplifySections(secs, SectSimplifyTolM)
	if len(out) != 3 {
		t.Fatalf("折点必须保留：期望 3 个断面（首/折点/末），实得 %d", len(out))
	}
	if out[1].Station != 10 {
		t.Errorf("折点桩号应为 10，实得 %.1f", out[1].Station)
	}
}

// TestSimplifySectionsKeepsGradeChange 变坡点（顶板坡度改变）必须保留：
// 跨过去会把两段不同坡度的顶板连成一条直线，体积与真实值偏差远超容差。
func TestSimplifySectionsKeepsGradeChange(t *testing.T) {
	// z 前两段每 5 m 升 0.5，后两段每 5 m 升 2.0。
	bump := func(x, z float64) [][3]float64 {
		r := regularRing(x, 2, 4)
		for i := range r {
			r[i][2] += z
		}
		return r
	}
	secs := []SkinSection{
		{Station: 0, Ring: bump(0, 0)},
		{Station: 5, Ring: bump(5, 0.5)},
		{Station: 10, Ring: bump(10, 1.0)},
		{Station: 15, Ring: bump(15, 3.0)},
		{Station: 20, Ring: bump(20, 5.0)},
	}
	out, _ := SimplifySections(secs, SectSimplifyTolM)
	if len(out) != 3 {
		t.Fatalf("变坡点必须保留：期望 3 个断面，实得 %d", len(out))
	}
	if out[1].Station != 10 {
		t.Errorf("变坡点桩号应为 10，实得 %.1f", out[1].Station)
	}
}

// TestSimplifySectionsDifferentPointCount 点数不同的断面之间一律不简化：
// 逐点比较没有意义（点对不上），而按点数补齐是 Skin 重采样的职责。
func TestSimplifySectionsDifferentPointCount(t *testing.T) {
	secs := []SkinSection{
		{Station: 0, Ring: regularRing(0, 2, 4)},
		{Station: 5, Ring: regularRing(5, 2, 6)},
		{Station: 10, Ring: regularRing(10, 2, 8)},
	}
	out, removed := SimplifySections(secs, SectSimplifyTolM)
	if len(out) != 3 || removed != 0 {
		t.Errorf("点数不同不该简化：实得 %d 个断面（删 %d）", len(out), removed)
	}
}

// TestSimplifySectionsTwoOrLess 只有 1~2 个断面时原样返回（没有中间断面可删）。
func TestSimplifySectionsTwoOrLess(t *testing.T) {
	one := []SkinSection{{Station: 0, Ring: regularRing(0, 2, 4)}}
	out, removed := SimplifySections(one, SectSimplifyTolM)
	if len(out) != 1 || removed != 0 {
		t.Errorf("单断面应原样返回，实得 %d（删 %d）", len(out), removed)
	}
}

func shiftY(r [][3]float64, dy float64) [][3]float64 {
	out := make([][3]float64, len(r))
	for i := range r {
		out[i] = [3]float64{r[i][0], r[i][1] + dy, r[i][2]}
	}
	return out
}
