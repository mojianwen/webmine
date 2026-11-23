package calc

import (
	"math"
	"math/rand"
	"strings"
	"testing"
)

// ===== 造环 =====

// rect 逆时针矩形环（不含闭合重复点）。
func rect(w, h float64) []Point2D {
	return []Point2D{{0, 0}, {w, 0}, {w, h}, {0, h}}
}

// rectAt 平移后的逆时针矩形环。
func rectAt(x, y, w, h float64) []Point2D {
	return []Point2D{{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}}
}

// reverseRing 反转环序（用来造顺时针输入）。
func reverseRing(r []Point2D) []Point2D {
	out := make([]Point2D, len(r))
	for i, p := range r {
		out[len(r)-1-i] = p
	}
	return out
}

// ===== 算例：手性 =====

// TestPrism_ShoelaceDesignExample 设计 TABLE 385：四点梯形面积 66.00，反向 −66.00。
//
// 关键断言：绕向反例时 A_signed = −66、S 取绝对值 66——
// 写库的 area_value 永远是正值，符号只用于判绕向。
func TestPrism_ShoelaceDesignExample(t *testing.T) {
	ring := []Point2D{{0, 0}, {10, 0}, {12, 6}, {0, 6}}
	if got := ShoelaceSignedArea(ring); math.Abs(got-66) > 1e-9 {
		t.Errorf("有向面积 = %v，期望 66", got)
	}
	if got := ShoelaceSignedArea(reverseRing(ring)); math.Abs(got+66) > 1e-9 {
		t.Errorf("反向环有向面积 = %v，期望 −66", got)
	}
	// 带闭合重复点不应改变结果
	closed := append(append([]Point2D{}, ring...), ring[0])
	if got := ShoelaceSignedArea(closed); math.Abs(got-66) > 1e-9 {
		t.Errorf("带闭合点时有向面积 = %v，期望 66", got)
	}
}

// TestPrism_WindingExample 设计手性子算例（TABLE 404）。
//
// 顺时针 (0,0)→(0,30)→(40,30)→(40,0)：A_signed = −1200，winding_flip = 1，
// S₁ 取 1200，最终 V 与逆时针输入**完全一致**——这条最能防"绕向导致的负体积"。
func TestPrism_WindingExample(t *testing.T) {
	cw := []Point2D{{0, 0}, {0, 30}, {40, 30}, {40, 0}}
	signed := ShoelaceSignedArea(cw)
	if math.Abs(signed+1200) > 1e-9 {
		t.Fatalf("顺时针有向面积 = %v，期望 −1200", signed)
	}
	fixed, s, flipped := FixRingWinding(cw)
	if !flipped {
		t.Error("顺时针环应被判定为需要翻转")
	}
	if math.Abs(s+1200) > 1e-9 {
		t.Errorf("返回的有向面积 = %v，期望 −1200", s)
	}
	if got := math.Abs(ShoelaceSignedArea(fixed)); math.Abs(got-1200) > 1e-9 {
		t.Errorf("翻正后面积 = %v，期望 1200", got)
	}

	// 整体：顺时针输入与逆时针输入必须给同一个体积
	ccwTop := rect(40, 30)
	bot := rect(60, 45)
	r1, err := CalcPrism(PrismInput{Top: ccwTop, Bottom: bot, H: 20})
	if err != nil {
		t.Fatalf("逆时针输入计算失败：%v", err)
	}
	r2, err := CalcPrism(PrismInput{Top: cw, Bottom: bot, H: 20})
	if err != nil {
		t.Fatalf("顺时针输入计算失败：%v", err)
	}
	wantVolume(t, "逆时针体积", r1.Volume, 38000.00, 0.01)
	wantVolume(t, "顺时针体积", r2.Volume, 38000.00, 0.01)
	if math.Abs(r1.Volume-r2.Volume) > 1e-9 {
		t.Errorf("顺/逆时针结果不同：%v vs %v", r1.Volume, r2.Volume)
	}
	if r2.WindingFlip != 1 {
		t.Errorf("winding_flip = %d，期望 1（只有上底是顺时针）", r2.WindingFlip)
	}
	if r1.WindingFlip != 0 {
		t.Errorf("全逆时针输入不应有翻转，得到 %d", r1.WindingFlip)
	}
}

// TestPrism_MixedWindingStillPositive 单测要点③：上下底绕向不一致，修正后仍得正体积。
func TestPrism_MixedWindingStillPositive(t *testing.T) {
	top := rect(40, 30)              // 逆时针
	bot := reverseRing(rect(60, 45)) // 顺时针
	res, err := CalcPrism(PrismInput{Top: top, Bottom: bot, H: 20})
	if err != nil {
		t.Fatalf("绕向不一致时计算失败：%v", err)
	}
	if res.Volume <= 0 {
		t.Fatalf("体积 = %v，必须为正", res.Volume)
	}
	wantVolume(t, "体积", res.Volume, 38000.00, 0.01)
	if res.WindingFlip != 1 {
		t.Errorf("winding_flip = %d，期望 1", res.WindingFlip)
	}
	if res.S1 <= 0 || res.S2 <= 0 {
		t.Errorf("面积应取绝对值，得到 %v / %v", res.S1, res.S2)
	}
}

// ===== 算例：分支 ③ 棱台 =====

// TestPrism_FrustumDesignExample 设计主算例（TABLE 403）。
//
// 顶 40×30（1200）、底 60×45（2700）、H=20：
// 棱台 38000.00；通用棱柱体公式（S_m=1875）也是 38000.00，两式差 0（C2）。
func TestPrism_FrustumDesignExample(t *testing.T) {
	res, err := CalcPrism(PrismInput{Top: rect(40, 30), Bottom: rect(60, 45), H: 20})
	if err != nil {
		t.Fatalf("计算失败：%v", err)
	}
	if res.Branch != PrismFrustum {
		t.Errorf("分支 = %q，期望 %q", res.Branch, PrismFrustum)
	}
	wantVolume(t, "S₁", res.S1, 1200.00, 0.01)
	wantVolume(t, "S₂", res.S2, 2700.00, 0.01)
	wantVolume(t, "S_m", res.Sm, 1875.000, 0.001)
	wantVolume(t, "棱台体积", res.Volume, 38000.00, 0.01)

	// 通用公式（用解析 S_m）必须与棱台公式一致
	generic := genericPrismVolume(res.S1, res.S2, res.Sm, 20)
	wantVolume(t, "通用棱柱体公式", generic, 38000.00, 0.01)
	if math.Abs(generic-res.Volume) > 1e-6 {
		t.Errorf("两式差 %v，期望 ≤ 1e-6", math.Abs(generic-res.Volume))
	}
	// 中截面 = ((√1200+√2700)/2)² = 1875
	wantVolume(t, "解析中截面", math.Pow((math.Sqrt(1200)+math.Sqrt(2700))/2, 2), 1875.000, 0.001)
}

// ===== 算例：分支 ② 斜棱柱 =====

// TestPrism_ObliqueDesignExample 设计子算例。
//
// S₁=S₂=1200，底面平移 15，H=20 → 24000.00（错位不影响体积）。
// 若误按斜长 √(20²+15²)=25 算得 30000，多 25%——这里把两个数都断言出来，
// 让"垂直高 vs 斜高"这个经典错误在测试里留个记号。
func TestPrism_ObliqueDesignExample(t *testing.T) {
	res, err := CalcPrism(PrismInput{Top: rect(40, 30), Bottom: rectAt(15, 0, 40, 30), H: 20})
	if err != nil {
		t.Fatalf("计算失败：%v", err)
	}
	if res.Branch != PrismOblique {
		t.Errorf("分支 = %q，期望 %q", res.Branch, PrismOblique)
	}
	wantVolume(t, "斜棱柱体积", res.Volume, 24000.00, 0.01)

	// 错误的做法：按斜长当高度
	slant := math.Hypot(20, 15)
	wantVolume(t, "斜长", slant, 25.0, 1e-9)
	wantVolume(t, "按斜长算的错值", 1200*slant, 30000.00, 0.01)
	if over := (1200*slant - 24000) / 24000; math.Abs(over-0.25) > 1e-9 {
		t.Errorf("按斜长算超出的比例 = %v，期望 0.25", over)
	}
}

// ===== 算例：分支 ① 正棱柱 =====

func TestPrism_Regular(t *testing.T) {
	res, err := CalcPrism(PrismInput{Top: rect(40, 30), Bottom: rect(40, 30), H: 20})
	if err != nil {
		t.Fatalf("计算失败：%v", err)
	}
	if res.Branch != PrismRegular {
		t.Errorf("分支 = %q，期望 %q", res.Branch, PrismRegular)
	}
	wantVolume(t, "正棱柱体积", res.Volume, 24000.00, 0.01)
	if res.WindingFlip != 0 {
		t.Errorf("winding_flip = %d，期望 0", res.WindingFlip)
	}
}

// TestPrism_RegularC1 约束 C1：S₁=S₂ 时分支①②给出同一个 V（斜棱柱公式不依赖错位量）。
func TestPrism_RegularC1(t *testing.T) {
	same := 1200.0
	for _, shift := range []float64{0, 0.001, 5, 15, 39.9} {
		res, err := CalcPrism(PrismInput{
			Top: rect(40, 30), Bottom: rectAt(shift, 0, 40, 30), H: 20,
		})
		if err != nil {
			t.Fatalf("shift=%v 计算失败：%v", shift, err)
		}
		wantVolume(t, "体积(shift="+itoa(int(shift*1000))+")", res.Volume, same*20, 0.01)
	}
}

// ===== 分支判定表 =====

func TestPrism_DecideBranch(t *testing.T) {
	cases := []struct {
		name string
		topo PrismTopology
		s1   float64
		s2   float64
		h    float64
		want string
		err  bool
	}{
		{"正棱柱", PrismTopology{true, true, true}, 1200, 1200, 20, PrismRegular, false},
		{"斜棱柱", PrismTopology{false, true, false}, 1200, 1200, 20, PrismOblique, false},
		{"棱台", PrismTopology{false, true, true}, 1200, 2700, 20, PrismFrustum, false},
		{"部分重叠", PrismTopology{false, true, false}, 1200, 2700, 20, PrismWedge, false},
		{"完全不重叠", PrismTopology{false, false, false}, 1200, 2700, 20, PrismRejected, true},
		{"H=0", PrismTopology{true, true, true}, 1200, 1200, 0, PrismRejected, true},
		{"H<0", PrismTopology{true, true, true}, 1200, 1200, -1, PrismRejected, true},
		{"面积为 0", PrismTopology{true, true, true}, 0, 1200, 20, PrismRejected, true},
	}
	for _, c := range cases {
		got, err := DecidePrismBranch(c.topo, c.s1, c.s2, c.h)
		if c.err {
			if err == nil {
				t.Errorf("%s：应报错，实际得到分支 %q", c.name, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s：不应报错：%v", c.name, err)
			continue
		}
		if got != c.want {
			t.Errorf("%s：分支 = %q，期望 %q", c.name, got, c.want)
		}
	}
}

// TestPrism_RejectedMessage 分支⑤的错误必须说清"错开，检查边界或标高"。
func TestPrism_RejectedMessage(t *testing.T) {
	_, err := CalcPrism(PrismInput{
		Top: rect(10, 10), Bottom: rectAt(1000, 1000, 10, 10), H: 20,
		Topology: &PrismTopology{Intersects: false},
	})
	if err == nil {
		t.Fatal("完全不重叠应报错")
	}
	for _, want := range []string{"重叠", "边界", "标高"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("错误信息缺少 %q：%v", want, err)
		}
	}
}

// ===== 顶点配对 =====

// TestPrism_VertexCountMismatch 单测要点⑤：4 与 5 个顶点。
//
// 顶点配对只对分支④（部分重叠，需要中截面）有影响：分支③棱台只用面积，
// 根本不需要逐点配对。所以这里必须构造"相交但不包含"的拓扑——
// 用"包含"去测配对会永远通过，测了个寂寞。
func TestPrism_VertexCountMismatch(t *testing.T) {
	top := rect(40, 30)                                                // 0..40 × 0..30
	bot := []Point2D{{20, 10}, {50, 10}, {80, 10}, {80, 55}, {20, 55}} // 20..80 × 10..55，5 点
	topo := PrismTopology{Intersects: true, Contains: false}           // 部分重叠 → ④

	_, err := CalcPrism(PrismInput{Top: top, Bottom: bot, H: 20, Topology: &topo})
	if err == nil {
		t.Fatal("顶点数不同且不允许重采样时应报错")
	}
	for _, want := range []string{"顶点数不同", "4", "5", "ST_Segmentize"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("错误信息缺少 %q：%v", want, err)
		}
	}

	res, err := CalcPrism(PrismInput{Top: top, Bottom: bot, H: 20, AllowResample: true, Topology: &topo})
	if err != nil {
		t.Fatalf("允许重采样时不应失败：%v", err)
	}
	if !res.Resampled {
		t.Error("应标记 Resampled=true（重采样会轻微改变形状）")
	}
	if res.Branch != PrismWedge {
		t.Errorf("分支 = %q，期望 %q", res.Branch, PrismWedge)
	}
	// 体积落在两个"纯棱台"上下界之间：下限按 S₁、上限按 S₂ 的纯柱体
	if res.Volume < 1200*20*0.5 || res.Volume > 2700*20*1.2 {
		t.Errorf("重采样后体积 = %v，明显越界（S₁=1200 S₂=2700 H=20）", res.Volume)
	}
}

// TestPrism_MidSectionNotHull 中截面必须是"顶点插值"，不是凸包。
//
// 用凹多边形做反例：凹口的顶点插值会让中截面保留凹口（面积更小），
// 而凸包会把凹口抹平（面积更大）。两者不同即证明走的是插值路径。
func TestPrism_MidSectionNotHull(t *testing.T) {
	// 凹 L 形（逆时针）
	top := []Point2D{{0, 0}, {40, 0}, {40, 15}, {15, 15}, {15, 40}, {0, 40}}
	// 按 2 倍缩放
	bot := make([]Point2D, len(top))
	for i, p := range top {
		bot[i] = Point2D{p.E * 2, p.N * 2}
	}
	area, resampled, err := MidSectionArea(top, bot, false)
	if err != nil {
		t.Fatalf("MidSectionArea 失败：%v", err)
	}
	if resampled {
		t.Error("顶点数相同不应触发重采样")
	}
	// 解析值：L 形面积 = 40*15 + 15*(40-15) = 600+375 = 975；放大 1.5 倍 → 975*2.25 = 2193.75
	wantVolume(t, "中截面（L 形）", area, 2193.75, 0.01)

	// 凸包面积（矩形 80×80=6400 的一半？不，L 形外接框 80×80=6400）明显不同
	hullish := 6400.0
	if math.Abs(area-hullish) < 1 {
		t.Error("中截面面积与凸包接近，说明用错了算法")
	}
}

// ===== C2 一致性（随机相似多边形）=====

// TestPrism_FrustumEqualsGenericRandom 单测要点⑥：棱台公式与通用棱柱体公式一致性。
//
// 构造 500 组相似多边形（同一个形状按 k 缩放），断言
// (H/3)(S₁+S₂+√(S₁S₂)) == (H/6)(S₁+4S_m+S₂)，其中 S_m = ((√S₁+√S₂)/2)²。
// 这条不成立说明面积比与缩放比脱节（比如面积算错了）。
func TestPrism_FrustumEqualsGenericRandom(t *testing.T) {
	rnd := rand.New(rand.NewSource(20261109))
	for i := 0; i < 500; i++ {
		n := 3 + rnd.Intn(6) // 3~8 边
		base := randomConvexRing(rnd, n)
		k := 1.01 + rnd.Float64()*3 // 缩放 1.01~4.01
		scaled := make([]Point2D, len(base))
		for j, p := range base {
			scaled[j] = Point2D{p.E * k, p.N * k}
		}
		s1 := math.Abs(ShoelaceSignedArea(base))
		s2 := math.Abs(ShoelaceSignedArea(scaled))
		if s1 <= 0 || s2 <= 0 {
			continue
		}
		h := 1 + rnd.Float64()*100
		frustum := FrustumVolume(s1, s2, h)
		sm := math.Pow((math.Sqrt(s1)+math.Sqrt(s2))/2, 2)
		generic := genericPrismVolume(s1, s2, sm, h)
		if diff := relDiff(frustum, generic); diff > 1e-12 {
			t.Fatalf("第 %d 组：棱台 %v 与通用 %v 相对差 %g > 1e-12（S₁=%v S₂=%v）",
				i, frustum, generic, diff, s1, s2)
		}
	}
}

// randomConvexRing 生成逆时针凸环（极角排序 + 随机半径）。
func randomConvexRing(rnd *rand.Rand, n int) []Point2D {
	angles := make([]float64, n)
	for i := range angles {
		angles[i] = rnd.Float64() * 2 * math.Pi
	}
	// 插入排序（n 很小）
	for i := 1; i < n; i++ {
		for j := i; j > 0 && angles[j] < angles[j-1]; j-- {
			angles[j], angles[j-1] = angles[j-1], angles[j]
		}
	}
	out := make([]Point2D, n)
	for i, a := range angles {
		r := 5 + rnd.Float64()*50
		out[i] = Point2D{E: r * math.Cos(a), N: r * math.Sin(a)}
	}
	return out
}

// ===== 交叉校验 =====

func TestPrism_CheckAgainstSolidVolume(t *testing.T) {
	// 差 0.05% → 通过
	if err := CheckAgainstSolidVolume(38000, 38019); err != nil {
		t.Errorf("0.05%% 差异应通过：%v", err)
	}
	// 差 0.5% → 失败，且两个值都要出现在错误里
	err := CheckAgainstSolidVolume(38000, 38190)
	if err == nil {
		t.Fatal("0.5% 差异应失败")
	}
	for _, want := range []string{"38000", "38190", "0.1"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("错误信息缺少 %q：%v", want, err)
		}
	}
	// ST_Volume 为 0（没有闭合实体）→ 必须报错，不能"正好比过"
	if err := CheckAgainstSolidVolume(38000, 0); err == nil {
		t.Error("ST_Volume 为 0 时应报错")
	}
}

// ===== 输入校验 =====

func TestPrism_InvalidInput(t *testing.T) {
	if _, err := CalcPrism(PrismInput{Top: []Point2D{{0, 0}, {1, 0}}, Bottom: rect(10, 10), H: 10}); err == nil {
		t.Error("上底顶点不足 3 应报错")
	}
	// 三点共线 → 面积 0
	collinear := []Point2D{{0, 0}, {1, 1}, {2, 2}}
	if _, err := CalcPrism(PrismInput{Top: collinear, Bottom: rect(10, 10), H: 10}); err == nil {
		t.Error("共线顶点（面积 0）应报错")
	}
	// H = NaN
	if _, err := CalcPrism(PrismInput{Top: rect(10, 10), Bottom: rect(20, 20), H: math.NaN()}); err == nil {
		t.Error("H 为 NaN 应报错")
	}
}

// itoa 避免为了一行转换引入 strconv。
func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var b []byte
	for v > 0 {
		b = append([]byte{byte('0' + v%10)}, b...)
		v /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}
