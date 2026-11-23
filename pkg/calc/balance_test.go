// balance_test.go 土方平衡的解析算例（ALG-19）。
//
// 用"斜面"做基准，因为它的答案能手算：
//
//	z = 0.1x，x∈[0,50]，矩形 50×50 → 平均高程 2.5
//	设计面 H = 2.5 时，挖方 = 填方 = 1562.5 m³（左右各一半，完全对称）
//
// 这组数专门用来抓两类错：
//
//	· 按重心符号"整块归一档"→ 平衡标高偏离 2.5（斜面上一半三角形跨平面）；
//	· 挖填命名颠倒（把平面以上算成填）→ clip/fill 互换，总量对但方向错。
package calc

import (
	"math"
	"testing"
)

// slopeMesh 50×50 的斜面 z = 0.1x（两个三角形，斜率为正）。
func slopeMesh() ([][3]float64, [][3]uint32) {
	verts := [][3]float64{
		{0, 0, 0}, {50, 0, 5}, {50, 50, 5}, {0, 50, 0},
	}
	faces := [][3]uint32{{0, 1, 2}, {0, 2, 3}}
	return verts, faces
}

func nearBal(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

// TestPlaneCutFillSlope 指定标高下挖填的解析值。
func TestPlaneCutFillSlope(t *testing.T) {
	verts, faces := slopeMesh()

	// ① 恰好在中位高程：挖填各半
	st, err := PlaneCutFill(verts, faces, nil, 2.5)
	if err != nil {
		t.Fatalf("算挖填失败：%v", err)
	}
	if !nearBal(st.Clip, 1562.5, 1e-6) || !nearBal(st.Fill, 1562.5, 1e-6) {
		t.Fatalf("H=2.5 时挖填应各 1562.5，实际挖 %.6f 填 %.6f", st.Clip, st.Fill)
	}
	if !nearBal(st.Area, 2500, 1e-6) {
		t.Fatalf("投影面积应为 2500，实际 %.6f", st.Area)
	}
	if !nearBal(st.Net(), 0, 1e-9) {
		t.Fatalf("对称时应净方量 0，实际 %.9f", st.Net())
	}

	// ② 平面高于全部地表：只填不挖，填方 = 2500×(10−2.5)
	st, err = PlaneCutFill(verts, faces, nil, 10)
	if err != nil {
		t.Fatalf("算挖填失败：%v", err)
	}
	if !nearBal(st.Clip, 0, 1e-9) || !nearBal(st.Fill, 2500*7.5, 1e-6) {
		t.Fatalf("H=10 时应全填 18750，实际挖 %.6f 填 %.6f", st.Clip, st.Fill)
	}

	// ③ 平面低于全部地表：只挖不填
	st, err = PlaneCutFill(verts, faces, nil, -1)
	if err != nil {
		t.Fatalf("算挖填失败：%v", err)
	}
	if !nearBal(st.Fill, 0, 1e-9) || !nearBal(st.Clip, 2500*3.5, 1e-6) {
		t.Fatalf("H=−1 时应全挖 8750，实际挖 %.6f 填 %.6f", st.Clip, st.Fill)
	}
}

// TestPlaneCutFillHalfRing 裁剪范围只覆盖左半（x∈[0,25]）：该范围全在 H 以下。
func TestPlaneCutFillHalfRing(t *testing.T) {
	verts, faces := slopeMesh()
	ring := []Point2D{{0, 0}, {25, 0}, {25, 50}, {0, 50}}

	st, err := PlaneCutFill(verts, faces, [][]Point2D{ring}, 2.5)
	if err != nil {
		t.Fatalf("算挖填失败：%v", err)
	}
	// 左半 x∈[0,25] 地表 0~2.5，全在 H=2.5 之下 → 只填
	// 填方 = 50 × ∫₀²⁵(2.5−0.1x)dx = 50 × (62.5−31.25) = 1562.5
	if !nearBal(st.Clip, 0, 1e-6) {
		t.Fatalf("左半应无挖方，实际 %.6f", st.Clip)
	}
	if !nearBal(st.Fill, 1562.5, 1e-4) {
		t.Fatalf("左半填方应为 1562.5，实际 %.6f", st.Fill)
	}
	if !nearBal(st.Area, 1250, 1e-6) {
		t.Fatalf("裁剪后面积应为 1250，实际 %.6f", st.Area)
	}
}

// TestSolveBalanceElevation 求平衡标高：斜面应为 2.5。
func TestSolveBalanceElevation(t *testing.T) {
	verts, faces := slopeMesh()
	res, err := SolveBalanceElevation(verts, faces, nil, DefaultBalanceOptions())
	if err != nil {
		t.Fatalf("求平衡失败：%v", err)
	}
	if !res.Converged {
		t.Fatalf("对称斜面应能收敛，实际 error=%.6f 迭代 %d 次", res.Error, res.Iterations)
	}
	if !nearBal(res.Elevation, 2.5, 1e-4) {
		t.Fatalf("平衡标高应为 2.5，实际 %.6f", res.Elevation)
	}
	if !nearBal(res.Stats.Clip, res.Stats.Fill, 1e-3) {
		t.Fatalf("平衡后挖填应相等，实际挖 %.6f 填 %.6f", res.Stats.Clip, res.Stats.Fill)
	}
	// 挖填守恒：净方量（挖−填）应接近 0
	if !nearBal(res.Stats.Net(), 0, res.Stats.Clip*0.005) {
		t.Fatalf("净方量应接近 0，实际 %.6f", res.Stats.Net())
	}
}

// TestSolveBalanceElevationWedge 线性地形（单三角形 z=0/0/10）的平衡标高 = 平均高程 3.3333。
//
// 这条用例专抓「二分方向反了」：地形不对称，第一次二分（H=5）必然不平衡，
// 方向一反就会朝 0~10 的另一头跑，误差越来越大，最终返回 5（首轮的标高）。
// 对称斜面用例抓不到它——那种地形第一轮 mid 就正落在答案上，误差恰为 0 直接返回。
func TestSolveBalanceElevationWedge(t *testing.T) {
	verts := [][3]float64{{0, 0, 0}, {10, 0, 0}, {0, 10, 10}}
	faces := [][3]uint32{{0, 1, 2}}
	// 这里刻意用紧容差，不用默认的 0.005：默认容差是"体积相对误差 0.5%"，
	// 折算到这个三角形上允许 0.007 m 的标高偏差，用它验"算得准"太宽松。
	res, err := SolveBalanceElevation(verts, faces, nil, BalanceOptions{Tolerance: 1e-9, MaxIterations: 60})
	if err != nil {
		t.Fatalf("求平衡失败：%v", err)
	}
	if !res.Converged {
		t.Fatalf("应能在 60 轮内收敛，实际 error=%.6g", res.Error)
	}
	// 线性函数在区域上的平均值即平衡标高：(0+0+10)/3
	if !nearBal(res.Elevation, 10.0/3.0, 1e-5) {
		t.Fatalf("平衡标高应为平均高程 3.33333，实际 %.6f", res.Elevation)
	}
	// 用默认容差跑一遍：必须收敛，且落在同一答案附近（体积 0.5% 容差允许的标高误差）
	res2, err := SolveBalanceElevation(verts, faces, nil, DefaultBalanceOptions())
	if err != nil {
		t.Fatalf("默认参数求平衡失败：%v", err)
	}
	if !res2.Converged || !nearBal(res2.Elevation, 10.0/3.0, 0.05) {
		t.Fatalf("默认容差下应收敛到 3.3333 附近，实际 %.6f（converged=%v error=%.6g）",
			res2.Elevation, res2.Converged, res2.Error)
	}
	if res2.Error > DefaultBalanceOptions().Tolerance {
		t.Fatalf("收敛后残差应低于阈值，实际 %.6g", res2.Error)
	}
}

// TestSolveBalanceElevationHalfRing 裁剪一半时，平衡标高是该范围的平均高程 1.25。
func TestSolveBalanceElevationHalfRing(t *testing.T) {
	verts, faces := slopeMesh()
	ring := []Point2D{{0, 0}, {25, 0}, {25, 50}, {0, 50}}
	res, err := SolveBalanceElevation(verts, faces, [][]Point2D{ring}, DefaultBalanceOptions())
	if err != nil {
		t.Fatalf("求平衡失败：%v", err)
	}
	if !nearBal(res.Elevation, 1.25, 1e-3) {
		t.Fatalf("左半的平衡标高应为 1.25（该范围平均高程），实际 %.6f", res.Elevation)
	}
}

// TestSolveBalanceNotConverged 迭代次数不够时：不报错、给最接近值、明确标记未收敛。
//
// 这是设计 EX-50 的要求——"输出最接近标高 + 残差"，让人能判断该往哪调。
func TestSolveBalanceNotConverged(t *testing.T) {
	// 用不对称地形（单个三角形 z=0/0/10，平均高程 3.33）：对称斜面第一次二分
	// 就会正落在 2.5 上、误差恰好为 0，测不出"迭代耗尽"这条路径。
	verts := [][3]float64{{0, 0, 0}, {10, 0, 0}, {0, 10, 10}}
	faces := [][3]uint32{{0, 1, 2}}
	res, err := SolveBalanceElevation(verts, faces, nil, BalanceOptions{Tolerance: 1e-12, MaxIterations: 3})
	if err != nil {
		t.Fatalf("未收敛不应报错（EX-50 要求给出最接近值）：%v", err)
	}
	if res.Converged {
		t.Fatal("3 次迭代不可能达到 1e-12，不应标记为已收敛")
	}
	// Iterations 记的是"跑了几轮"，不是"最好那轮是第几轮"。
	if res.Iterations != 3 {
		t.Fatalf("迭代次数应为 3，实际 %d", res.Iterations)
	}
	if res.Error <= 0 || math.IsInf(res.Error, 0) {
		t.Fatalf("未收敛必须给出有限的残差，实际 %v", res.Error)
	}
	// 最接近的一次也应落在真实高程区间里（0~10），不能跑到区间外
	if res.Elevation < 0 || res.Elevation > 10 {
		t.Fatalf("最接近标高应在 0~10 之间，实际 %.6f", res.Elevation)
	}
	// 3 轮二分后最接近值应已明显靠近 3.3333（首轮 5.0、次轮 2.5、三轮 3.75）
	if !nearBal(res.Elevation, 3.3333, 0.5) {
		t.Fatalf("3 轮后最接近值应已接近 3.3333，实际 %.6f", res.Elevation)
	}
}

// TestSolveBalanceFlatMesh 完全水平的地形：任何标高都平衡，不能死循环、不能除零。
func TestSolveBalanceFlatMesh(t *testing.T) {
	verts := [][3]float64{{0, 0, 100}, {10, 0, 100}, {10, 10, 100}, {0, 10, 100}}
	faces := [][3]uint32{{0, 1, 2}, {0, 2, 3}}
	res, err := SolveBalanceElevation(verts, faces, nil, DefaultBalanceOptions())
	if err != nil {
		t.Fatalf("水平地形不应报错：%v", err)
	}
	if !res.Converged {
		t.Fatal("水平地形应直接判定收敛")
	}
	if !nearBal(res.Elevation, 100, 1e-9) {
		t.Fatalf("水平地形标高应为 100，实际 %.6f", res.Elevation)
	}
}
