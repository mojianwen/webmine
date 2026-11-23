// Package calc 几何与口径纯计算：只做数学，不连库、不依赖 internal/。
//
// 为什么放在 pkg 而不是 internal/project：
//
//	① 同一套公式 M2/M3/M5 都要用（导入校验、块段计算、巷道放样），放模块里会变成跨模块依赖；
//	② 纯函数可以被算法单测直接钉住算例，而算例是设计文档里唯一"可执行"的部分。
package calc

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// ArcSecondToRadian 角秒 → 弧度（1″ = π/(180×3600)）。
const ArcSecondToRadian = math.Pi / (180 * 3600)

// PPM 百万分之一（尺度因子 s 的单位）。
const PPM = 1e-6

// Point2D 平面点（E 东 / N 北，单位 m）。
type Point2D struct {
	E float64
	N float64
}

// FourParams 平面四参数（ALG-01 分支 B）。
//
// 语义（关键，容易写错）：
//   - Origin 是旋转中心（矿山本地坐标原点），由矿山主数据给出；
//   - Dx/Dy 是**原点在目标系中的坐标**，不是"平移增量"。
//     设计算例：origin=(452000, 3000000)、dx=452000.021、dy=2999999.988，
//     点 (452345.678, 3000123.456) 转换后应得 (452345.681732, 3000123.494523)。
//     若把 dx 当增量写成 E' = origin.E + u·cos... + dx，结果会多出 452000 m，
//     这是实现这一节最容易犯的错，单测里用算例钉死。
//   - RotationArcSec 旋转角（角秒），ScalePPM 尺度（ppm，k = 1 + s×10⁻⁶）。
//   - 必须在 Dx/Dy 与 Origin 之间保持一致性：恒等参数时 Dx==Origin.E、Dy==Origin.N，
//     此时转换结果必须与原坐标**精确相等**（不是近似）。
type FourParams struct {
	Origin         Point2D
	Dx             float64
	Dy             float64
	RotationArcSec float64
	ScalePPM       float64
}

// IdentityFourParams 恒等参数（用于"无转换"与单测基线）。
func IdentityFourParams(origin Point2D) FourParams {
	return FourParams{Origin: origin, Dx: origin.E, Dy: origin.N}
}

// FourParamError 四参数不可用的原因（对应 30600）。
type FourParamError struct {
	Reason string
}

func (e *FourParamError) Error() string { return "crs: " + e.Reason }

// ErrThirdDimUnsupported 三维七参数本期不支持（ALG-01：dz/rx/ry 必须为 0）。
var ErrThirdDimUnsupported = &FourParamError{Reason: "本期仅支持平面四参数；三维七参数请联系实施"}

// Towgs84 解析 +towgs84=dx,dy,dz,rx,ry,rz,s。
//
// 一期只支持平面四参数：dz/rx/ry 必须为 0（或未给），否则返回 ErrThirdDimUnsupported。
// 注意 towgs84 里的 dx/dy 是地心坐标平移量，与四参数的 Dx/Dy 不是同一个东西，
// 这里刻意不把它们直接当 Dx/Dy 用——四参数需由测量员用已知点拟合后单独给出。
type Towgs84 struct {
	Dx, Dy, Dz float64
	Rx, Ry, Rz float64
	S          float64
	HasValue   bool
}

// ParseTowgs84 解析 towgs84 字符串；空串返回零值且 HasValue=false。
func ParseTowgs84(raw string) (Towgs84, error) {
	var t Towgs84
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return t, nil
	}
	parts := strings.Split(raw, ",")
	if len(parts) != 3 && len(parts) != 7 {
		return t, fmt.Errorf("crs: towgs84 参数个数应为 3 或 7，实际 %d", len(parts))
	}
	vals := make([]float64, len(parts))
	for i, p := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			return t, fmt.Errorf("crs: towgs84 第 %d 个参数不是数字：%q", i+1, p)
		}
		vals[i] = v
	}
	t.HasValue = true
	t.Dx, t.Dy, t.Dz = vals[0], vals[1], vals[2]
	if len(vals) == 7 {
		t.Rx, t.Ry, t.Rz, t.S = vals[3], vals[4], vals[5], vals[6]
	}
	if t.Dz != 0 || t.Rx != 0 || t.Ry != 0 {
		return t, ErrThirdDimUnsupported
	}
	return t, nil
}

// IsPlaneOnly 是否为可用的平面四参数配置。
func (t Towgs84) IsPlaneOnly() bool {
	return !t.HasValue || (t.Dz == 0 && t.Rx == 0 && t.Ry == 0)
}

// TransformPoint 把一个点从源系转到目标系（ALG-01 分支 B）。
//
//	u = E − origin.E，v = N − origin.N
//	E' = Dx + k·(u·cosθ − v·sinθ)
//	N' = Dy + k·(u·sinθ + v·cosθ)
//
// 数学恒等（无平移/旋转/缩放）时直接返回入参：
// a+(b−a) 在浮点下不恒等于 b（大坐标减原点再相加会抵消掉有效位），
// 而"没有转换"被要求是**精确相等**，否则现场无法区分"没转"和"转出微小偏差"。
func (p FourParams) TransformPoint(pt Point2D) Point2D {
	u := pt.E - p.Origin.E
	v := pt.N - p.Origin.N

	if p.RotationArcSec == 0 && p.ScalePPM == 0 && p.Dx == p.Origin.E && p.Dy == p.Origin.N {
		return pt
	}

	theta := p.RotationArcSec * ArcSecondToRadian
	k := 1 + p.ScalePPM*PPM
	cos, sin := math.Cos(theta), math.Sin(theta)

	return Point2D{
		E: p.Dx + k*(u*cos-v*sin),
		N: p.Dy + k*(u*sin+v*cos),
	}
}

// Inverse 求逆参数（ALG-01 约束 C2：往返误差 ≤ 1 mm）。
//
// 先绕 Dx/Dy 反旋转缩放回到 u/v，再加回 origin，得到"反向四参数"：
// 其 Origin' = (Dx, Dy)、Dx' = origin.E、Dy' = origin.N、θ' = −θ、s' = −s/(1+s)。
// s' 之所以不是简单取负：k'·k = 1 要求 k' = 1/k，而 k = 1+s×10⁻⁶，
// 故 1/k − 1 = −s/(1+s)，换算回 ppm 即为 −s/(1+s)。
func (p FourParams) Inverse() FourParams {
	invK := 1 / (1 + p.ScalePPM*PPM)
	return FourParams{
		Origin:         Point2D{E: p.Dx, N: p.Dy},
		Dx:             p.Origin.E,
		Dy:             p.Origin.N,
		RotationArcSec: -p.RotationArcSec,
		ScalePPM:       (invK - 1) / PPM,
	}
}

// StripZone 带号剥离（ALG-01：y_contains_zone=true 时 Y 为 7 位，真实 Y = Y − 带号×10⁶）。
//
// 不剥离的后果不是"差一点点"，而是把 38 带号当成 38,000 km 的偏移，
// 误差 3.8e7 m——所以这一步必须在转换前做。
func StripZone(y float64, zoneNo int, containsZone bool) float64 {
	if !containsZone || zoneNo == 0 {
		return y
	}
	return y - float64(zoneNo)*1e6
}

// AddZone 输出前按目标 CRS 的规则把带号加回。
func AddZone(y float64, zoneNo int, containsZone bool) float64 {
	if !containsZone || zoneNo == 0 {
		return y
	}
	return y + float64(zoneNo)*1e6
}

// MaxShiftThreshold 位移告警阈值（ALG-01 约束 C3：超 5 km 通常意味着带号没剥离）。
const MaxShiftThreshold = 5000.0

// MaxShift 各点转换位移的最大值，用于 30601 判定。
func MaxShift(src, dst []Point2D) float64 {
	n := len(src)
	if len(dst) < n {
		n = len(dst)
	}
	maxShift := 0.0
	for i := 0; i < n; i++ {
		d := math.Hypot(dst[i].E-src[i].E, dst[i].N-src[i].N)
		if d > maxShift {
			maxShift = d
		}
	}
	return maxShift
}

// KnownPoint 已知点（源系坐标 + 目标系坐标）。
type KnownPoint struct {
	Name string  `json:"name"`
	SE   float64 `json:"srcE"`
	SN   float64 `json:"srcN"`
	DE   float64 `json:"dstE"`
	DN   float64 `json:"dstN"`
}

// Residual 单点残差（逐点保留，不能只留 RMS——现场排障第一句话永远是"哪个点差多少"）。
type Residual struct {
	Name string  `json:"name"`
	DE   float64 `json:"dE"`
	DN   float64 `json:"dN"`
	D    float64 `json:"d"` // 点位误差 √(ΔE²+ΔN²)
}

// KnownPointReport 已知点校验结论（ALG-02）。
type KnownPointReport struct {
	Residuals   []Residual `json:"residuals"`
	Count       int        `json:"count"`       // 参与计算的点数 n
	RMSE        float64    `json:"rmse"`        // 中误差 m = √(Σd²/n)
	MaxResidual float64    `json:"maxResidual"` // d_max
	WorstPoint  string     `json:"worstPoint"`  // 最差点名称
	Passed      bool       `json:"passed"`
	Reasons     []string   `json:"reasons"` // 不通过的具体原因（给人看）
}

// KnownPointLimits 判定限差（ALG-02）。默认 tolPoint=0.05 m、tolRMS=0.03 m、最少 5 点。
type KnownPointLimits struct {
	MinPoints int
	TolPoint  float64
	TolRMS    float64
}

// DefaultKnownPointLimits 设计给出的默认限差。
func DefaultKnownPointLimits() KnownPointLimits {
	return KnownPointLimits{MinPoints: 5, TolPoint: 0.05, TolRMS: 0.03}
}

// ErrTooFewPoints 已知点不足 5 个（ALG-02 约束 C1：3 点无法发现粗差）。
var ErrTooFewPoints = errors.New("crs: 已知点少于 5 个，无法发现粗差")

// CheckKnownPoints 用给定四参数校验已知点并给出评审结论（ALG-02）。
//
// 判定三条同时满足才算通过：n ≥ MinPoints、d_max ≤ TolPoint、m ≤ TolRMS。
// RMS 除以 n 而不是 n−1——这是测量惯例里的"中误差"，不是统计学的无偏估计。
func CheckKnownPoints(params FourParams, points []KnownPoint, lim KnownPointLimits) (KnownPointReport, error) {
	if lim.MinPoints <= 0 {
		lim.MinPoints = DefaultKnownPointLimits().MinPoints
	}
	if len(points) < lim.MinPoints {
		return KnownPointReport{}, fmt.Errorf("%w（当前 %d 个，至少 %d 个）",
			ErrTooFewPoints, len(points), lim.MinPoints)
	}

	rep := KnownPointReport{Count: len(points)}
	var sumSq float64
	for _, p := range points {
		got := params.TransformPoint(Point2D{E: p.SE, N: p.SN})
		dE := got.E - p.DE
		dN := got.N - p.DN
		d := math.Hypot(dE, dN)

		rep.Residuals = append(rep.Residuals, Residual{Name: p.Name, DE: dE, DN: dN, D: d})
		sumSq += d * d
		if d > rep.MaxResidual || rep.WorstPoint == "" {
			rep.MaxResidual = d
			rep.WorstPoint = p.Name
		}
	}

	rep.RMSE = math.Sqrt(sumSq / float64(len(points)))
	rep.Passed = true
	if rep.MaxResidual > lim.TolPoint {
		rep.Passed = false
		rep.Reasons = append(rep.Reasons, fmt.Sprintf(
			"最差点 %s 的点位误差 %.4f m 超过单点限差 %.3f m",
			rep.WorstPoint, rep.MaxResidual, lim.TolPoint))
	}
	if rep.RMSE > lim.TolRMS {
		rep.Passed = false
		rep.Reasons = append(rep.Reasons, fmt.Sprintf(
			"中误差 %.4f m 超过限差 %.3f m", rep.RMSE, lim.TolRMS))
	}
	return rep, nil
}

// MaxRemovable 允许剔除的已知点数上限 ⌊n/5⌋（ALG-02 约束 C2：防止"删到通过"）。
func MaxRemovable(n int) int {
	if n <= 0 {
		return 0
	}
	return n / 5
}
