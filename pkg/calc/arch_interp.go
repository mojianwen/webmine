// arch_interp.go 拱部实测点内插（F-E05 / API-140 "2/4 点内插三心拱"）。
//
// 为什么单独一个文件、而且**不叫 three_center**：
//
//	ALG-20 正文对三心拱给了两套互相矛盾的规则，而且两套都不满足"真圆弧三心拱"：
//	  · 处理逻辑段：拱腰 (±B/4, h₁+0.8f)、拱顶 (0, h₁+f)
//	  · 算例 B：拱腰 (±0.3B, h₁+0.675f)——B=4 时是 (±1.2, 2.4)，面积 9.4000
//	两套面积差 0.7%（9.4666 vs 9.4000）。若再要求"拱脚切线竖直 + 顶弧与侧弧内切
//	+ 两弧分别过拱脚与拱腰"，则 B=4/f=1.3333 时方程组无实数解（见下方"为什么不做
//	参数化三心拱"）。也就是说：设计里那个 7 点算例只是个折线近似，不是三心拱。
//
//	所以本文件实现的是**内插**，不是**参数化生成**：用户给出 2 个或 4 个实测特征点，
//	系统只在点与点之间补曲线，不引入任何"院所系数"。这正是老莫定的 C 方案
//	（靠实测点列录入，不靠参数化），也是 API-140 名字里"内插"二字的字面意思。
//
// 为什么不做参数化三心拱（记录一次推导，避免后人再走一遍）：
//
//	设拱脚 (±B/2, h₁)、切线竖直 → 侧弧圆心 C2=(B/2−R2, h₁)；
//	拱顶 (0, h₁+f)、切线水平 → 顶弧圆心 C1=(0, h₁+f−R1)；
//	两弧内切 → |C1C2| = R1 − R2（单方程）
//	要让"拱腰 U=B/4 处升高 hs"也成立，还需第 2 个方程，即侧弧过拱腰点：
//	   R2 = B/8 + 2hs²/B
//	代回内切式解得 R1 = (B·R2 − B²/4 − f²) / (2(R2 − f))
//	B=4、f=1.3333、hs=0.9 时 R1=2.5189、R2=0.905，两圆确实内切，但**切点落在
//	U=1.709、而拱腰点在 U=1.000**——拱腰点跑到切点之外（顶弧一侧），侧弧弧段根本
//	不经过它。换 hs=0.8f=1.0667 仍然如此（切点 58°、拱腰 86°）。
//	结论：内切 + 竖直 + 过拱腰 + 过拱顶 是超定方程组，无解不是实现缺陷而是几何事实。
//	硬给一组"看起来对"的系数（0.8f、B/4）等于给所有三心拱巷道定错断面：
//	ALG-20 算例自己写着面积差 23%、工程量虚增 30%，而界面上完全看不出异常。
package calc

import (
	"fmt"
	"math"
	"sort"
)

// ===== 内插参数 =====

const (
	// ArchKeyPointsMin 拱部实测点下限。1 个点只能定拱顶，形状还得靠"过拱顶 + 两端
	// 拱脚"的两段弧补齐，属于最省事的现场做法，允许。
	ArchKeyPointsMin = 1
	// ArchKeyPointsMax 上限只为防呆：现场量到 8 个点已经比模板还密。
	ArchKeyPointsMax = 8
	// ArchSamplesMin 每段最少细分数。低于 4 段时目视能看出折线。
	ArchSamplesMin = 4
	// ArchSamplesMax 每段细分上限。
	ArchSamplesMax = 60
	// ArchDefaultSamples 每段缺省细分数。
	ArchDefaultSamples = 12
	// ArchKeyPointOffsetTol 实测点"落在中线附近"的判定（相对净宽）。用于识别拱顶点。
	ArchKeyPointOffsetTol = 0.05
)

// ErrArchKeyPoints 拱部实测点不成立（对应 70009）。
var ErrArchKeyPoints = fmt.Errorf("%w: 拱部实测点不成立", ErrSectionParam)

// InterpolateArchInput 拱部实测点内插入参。
//
// KeyPoints 是**实测**的拱部特征点，局部坐标（U 向右为正、V 向上为正，原点在
// 底板中点），按 U 递增给出；不含左右拱脚（拱脚由 Width/WallHeight 给出）。
//
// 只量了一侧（现场常见：量半边、另一半按对称）时，系统自动镜像补全并在
// Warnings 里说明——不静默，因为偏帮巷道镜像后就错了。
type InterpolateArchInput struct {
	Width        float64
	WallHeight   float64
	KeyPoints    [][2]float64
	Samples      int
	CenterOffset float64
}

// ArchInterpolation 内插结果。
type ArchInterpolation struct {
	Section *TunnelSection
	// Mirrored 是否由单侧实测点镜像补全另一侧。
	Mirrored bool
	// KeyPointCount 参与内插的实测点数（镜像前）。
	KeyPointCount int
	// CrownRise 拱顶升高（相对拱脚高程）。
	CrownRise float64
	// HaunchRise U=±B/4 处的轮廓升高，界面用来核对"拱腰量得对不对"。
	HaunchRise float64
	// Warnings 非阻塞提示。
	Warnings []string
}

// InterpolateArch 用实测拱部点内插出完整断面轮廓。
//
// 点列照样是逆时针、闭合、已应用 CenterOffset——与参数化生成的断面走同一个
// finalize 收尾，保证蒙皮（ALG-21）看到的绕向与闭合性完全一致。
func InterpolateArch(in InterpolateArchInput) (*ArchInterpolation, error) {
	b := in.Width
	if err := CheckSectionWidth(b); err != nil {
		return nil, err
	}
	h1 := in.WallHeight
	if !isFinite(h1) || h1 < 0 {
		return nil, fmt.Errorf("%w: wallHeight 必须 ≥ 0（当前 %v）", ErrSectionParam, h1)
	}
	if n := len(in.KeyPoints); n < ArchKeyPointsMin || n > ArchKeyPointsMax {
		return nil, fmt.Errorf("%w: 拱部实测点需 %d~%d 个（当前 %d 个）",
			ErrArchKeyPoints, ArchKeyPointsMin, ArchKeyPointsMax, n)
	}
	samples := in.Samples
	if samples == 0 {
		samples = ArchDefaultSamples
	}
	if samples < ArchSamplesMin || samples > ArchSamplesMax {
		return nil, fmt.Errorf("%w: samples 需在 [%d, %d]（当前 %d）",
			ErrSectionParam, ArchSamplesMin, ArchSamplesMax, samples)
	}

	pts, mirrored, warn, err := normalizeArchKeyPoints(b, h1, in.KeyPoints)
	if err != nil {
		return nil, err
	}

	// 拼完整拱部路径：右拱脚 → 实测点（U 递减）→ 左拱脚。
	// 逆时针行进方向是"从右往左"，所以这里把升序的关键点反过来。
	path := make([][2]float64, 0, len(pts)+2)
	path = append(path, [2]float64{b / 2, h1})
	for i := len(pts) - 1; i >= 0; i-- {
		path = append(path, pts[i])
	}
	path = append(path, [2]float64{-b / 2, h1})

	// 端点切线由物理约束给出，不用差分：
	//   右拱脚处衔接直墙 → 竖直向上；左拱脚同理 → 竖直向下（行进方向）；
	//   拱顶点 → 水平向左。其余点用中心差分（Catmull-Rom）。
	tang := archTangents(path, h1)

	arch := make([][2]float64, 0, (len(path)-1)*samples+1)
	for seg := 0; seg < len(path)-1; seg++ {
		for k := 0; k < samples; k++ {
			t := float64(k) / float64(samples)
			arch = append(arch, hermite2d(path[seg], path[seg+1], tang[seg], tang[seg+1], t))
		}
	}
	arch = append(arch, path[len(path)-1])

	// 自交/回折检查：逆时针走拱部时 U 必须单调递减。U 回升说明实测点顺序错了
	// （或某一侧的点填到了另一侧），继续生成会得到蝴蝶结形轮廓，而 Shoelace
	// 仍能算出"看起来正常"的面积——这种错只能靠断言拦。
	for i := 1; i < len(arch); i++ {
		if arch[i][0] > arch[i-1][0]+1e-9 {
			return nil, fmt.Errorf(
				"%w: 内插后轮廓在 U=%v 处回折（上一段 U=%v）：实测点必须按 U 单调排列，"+
					"且左右两侧的点不能混填",
				ErrArchKeyPoints, roundN(arch[i][0], 3), roundN(arch[i-1][0], 3))
		}
	}

	// 收尾：底板两角 + 拱部路径 → 完整断面轮廓。
	full := make([][2]float64, 0, len(arch)+3)
	full = append(full, [2]float64{-b / 2, 0}, [2]float64{b / 2, 0})
	full = append(full, arch...)

	sec, err := finalize(full, SectionThreeCenter, 0, 0, in.CenterOffset)
	if err != nil {
		return nil, err
	}

	res := &ArchInterpolation{
		Section:       sec,
		Mirrored:      mirrored,
		KeyPointCount: len(in.KeyPoints),
		CrownRise:     roundN(sec.MaxV-in.CenterOffset-h1, 4),
		HaunchRise:    roundN(riseAt(sec, b/4)-in.CenterOffset-h1, 4),
		Warnings:      warn,
	}
	return res, nil
}

// normalizeArchKeyPoints 校验实测点并按"是否需要镜像"整理成关于中线对称的一组点。
//
// 返回的点按 U 升序，包含左右两侧（镜像时只含单侧原始 + 补出的另一侧）。
func normalizeArchKeyPoints(b, h1 float64, raw [][2]float64) ([][2]float64, bool, []string, error) {
	half := b / 2
	pts := make([][2]float64, 0, len(raw))
	for i, p := range raw {
		u, v := p[0], p[1]
		if !isFinite(u) || !isFinite(v) {
			return nil, false, nil, fmt.Errorf("%w: 第 %d 个实测点坐标不是有效数字", ErrArchKeyPoints, i+1)
		}
		if math.Abs(u) > half+1e-9 {
			return nil, false, nil, fmt.Errorf(
				"%w: 第 %d 个实测点的 U=%v m 超出半净宽 %v m：实测点必须落在断面净宽范围内",
				ErrArchKeyPoints, i+1, roundN(u, 3), roundN(half, 3))
		}
		if v <= h1+1e-9 {
			return nil, false, nil, fmt.Errorf(
				"%w: 第 %d 个实测点的 V=%v m 不高于拱脚高程 %v m：拱部实测点必须在直墙顶以上",
				ErrArchKeyPoints, i+1, roundN(v, 3), roundN(h1, 3))
		}
		pts = append(pts, [2]float64{u, v})
	}
	sort.SliceStable(pts, func(i, j int) bool { return pts[i][0] < pts[j][0] })

	// 判单侧：所有点都在中线同一边（允许拱顶点 U≈0 混在其中）。
	hasLeft, hasRight := false, false
	for _, p := range pts {
		if p[0] < -1e-9 {
			hasLeft = true
		}
		if p[0] > 1e-9 {
			hasRight = true
		}
	}
	var warn []string
	mirrored := false
	switch {
	case hasLeft && hasRight:
		// 两侧都有，按实测。
	case hasLeft || hasRight:
		// 只给了一侧：镜像补另一侧。
		// 镜像必须同时检查 V 相同——偏帮巷道两侧拱腰高度本来就不同，
		// 镜像后左右等高，是错的；但用户只有一个实测点，也只能这样，
		// 所以给明确告警而不是拒绝。
		mirrored = true
		src := append([][2]float64(nil), pts...)
		for i := len(src) - 1; i >= 0; i-- {
			if math.Abs(src[i][0]) <= 1e-9 {
				continue // 拱顶点不重复补
			}
			pts = append(pts, [2]float64{-src[i][0], src[i][1]})
		}
		sort.SliceStable(pts, func(i, j int) bool { return pts[i][0] < pts[j][0] })
		warn = append(warn, fmt.Sprintf(
			"只提供了单侧 %d 个拱部实测点，另一侧已按对称镜像补全；偏帮巷道请补录两侧实测点",
			len(src)))
	default:
		// 全在中线附近：视为"只量了拱顶"的最省事做法。形状由
		// 「拱顶水平切线 + 两拱脚竖直切线」这两条物理约束决定，仍然可生成，
		// 但脊线形状完全依赖插值方法，精度最低——给告警。
		warn = append(warn, "只提供了中线附近的拱顶点，拱腰形状由插值推算而非实测："+
			"验收前请补录至少一对拱腰实测点")
	}

	if len(pts) == 0 {
		return nil, false, nil, fmt.Errorf("%w: 没有可用的拱部点", ErrArchKeyPoints)
	}
	return pts, mirrored, warn, nil
}

// archTangents 给拱部路径（右拱脚 → … → 左拱脚）逐点求切向量。
//
// 端点用物理约束（接直墙竖直、拱顶水平），中间点用中心差分。
// 切向量按"相邻弦长"缩放：不缩放时实测点疏密不均会让曲线在密的一侧鼓起。
func archTangents(path [][2]float64, h1 float64) [][2]float64 {
	n := len(path)
	tang := make([][2]float64, n)
	// 端点：拱脚处必须与直墙光滑衔接，切线竖直。
	tang[0] = [2]float64{0, 1}    // 右拱脚，向上
	tang[n-1] = [2]float64{0, -1} // 左拱脚，向下（行进方向）
	for i := 1; i < n-1; i++ {
		prev, next := path[i-1], path[i+1]
		t := [2]float64{(next[0] - prev[0]) / 2, (next[1] - prev[1]) / 2}
		// 拱顶点：切线必须水平（这是"拱顶"的定义，不是靠差分碰巧接近 0）。
		if math.Abs(path[i][0]) <= 1e-9 {
			if math.Abs(t[0]) < 1e-12 {
				t[0] = -1
			} else {
				t[0] = -math.Abs(t[0])
			}
			t[1] = 0
		}
		tang[i] = t
	}
	// 按段弦长缩放端点切线，避免首末段过冲。
	scale := func(m [2]float64, a, b [2]float64) [2]float64 {
		l := math.Hypot(m[0], m[1])
		if l < 1e-12 {
			return [2]float64{b[0] - a[0], b[1] - a[1]}
		}
		s := math.Hypot(b[0]-a[0], b[1]-a[1])
		return [2]float64{m[0] / l * s, m[1] / l * s}
	}
	tang[0] = scale(tang[0], path[0], path[1])
	tang[n-1] = scale(tang[n-1], path[n-2], path[n-1])
	return tang
}

// hermite2d 三次 Hermite 插值（t ∈ [0,1]）。
func hermite2d(p0, p1, m0, m1 [2]float64, t float64) [2]float64 {
	t2 := t * t
	t3 := t2 * t
	h00 := 2*t3 - 3*t2 + 1
	h10 := t3 - 2*t2 + t
	h01 := -2*t3 + 3*t2
	h11 := t3 - t2
	return [2]float64{
		h00*p0[0] + h10*m0[0] + h01*p1[0] + h11*m1[0],
		h00*p0[1] + h10*m0[1] + h01*p1[1] + h11*m1[1],
	}
}

// riseAt 求轮廓在 U=u 处（右侧）的最高 V。用于界面对核拱腰实测值。
func riseAt(sec *TunnelSection, u float64) float64 {
	best := math.Inf(-1)
	for i := 1; i < len(sec.Points); i++ {
		a, b := sec.Points[i-1], sec.Points[i]
		if (a[0]-u)*(b[0]-u) > 0 && math.Abs(a[0]-b[0]) > 1e-12 {
			continue // u 不在这一段之间
		}
		if math.Abs(b[0]-a[0]) <= 1e-12 {
			continue
		}
		t := (u - a[0]) / (b[0] - a[0])
		if t < -1e-9 || t > 1+1e-9 {
			continue
		}
		v := a[1] + t*(b[1]-a[1])
		if v > best {
			best = v
		}
	}
	if math.IsInf(best, -1) {
		return sec.MaxV
	}
	return best
}

// roundN 保留 n 位小数（文案用）。
func roundN(v float64, n int) float64 {
	m := math.Pow(10, float64(n))
	return math.Round(v*m) / m
}
