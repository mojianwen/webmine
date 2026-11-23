// trajectory.go 钻孔轨迹推算（最小曲率法，ALG-05）。
//
// 纯函数、不落库：输入孔口坐标 + 测斜点序列，输出每个测点与样品段的 (E,N,Z)。
// 坐标是派生量，落库会与测斜数据不同步（设计 5.4 有意让 geo_sample 不存坐标列）。
package calc

import (
	"math"
)

// EPS_ANGLE 狗腿角小于该值视为 0（直孔），RF 走极限分支 = 1。
const EPS_ANGLE = 1e-9

// SurveyPoint 测斜点（深度 + 方位 + 倾角）。
// Azimuth 方位角（度，正北 0 顺时针）；Dip 倾角（度，水平 0 向下为负）。
type SurveyPoint struct {
	Depth   float64
	Azimuth float64
	Dip     float64
}

// Point3 三维坐标（E/N/Z，米）。
type Point3 struct {
	E float64 `json:"e"`
	N float64 `json:"n"`
	Z float64 `json:"z"`
}

// TrajectoryInput 轨迹推算输入。
type TrajectoryInput struct {
	Collar Point3
	// HoleAzimuth / HoleDip 孔口开孔方位/倾角（测斜表缺 depth=0 点时用于补首点）。
	HoleAzimuth float64
	HoleDip     float64
	// Method 算法名：straight（恒用孔口角）/ minimum_curvature（最小曲率法）。
	Method  string
	Surveys []SurveyPoint
}

// TrajectoryResult 轨迹推算结果。
type TrajectoryResult struct {
	Points []Point3 `json:"points"`
	// DoglegWarnings 狗腿角 > 60° 的测段（下标 + 角度），非阻塞告警。
	DoglegWarnings []DoglegWarning `json:"doglegWarnings"`
	// Method 回显算法名（报告必须打印）。
	Method string `json:"method"`
}

// DoglegWarning 狗腿角告警。
type DoglegWarning struct {
	Segment int     `json:"segment"`
	Degrees float64 `json:"degrees"`
}

// deg2rad 角度转弧度。
func deg2rad(d float64) float64 { return d * math.Pi / 180 }

// Trajectory 按最小曲率法推算测点三维坐标。
//
// 依据 ALG-05：倾角取绝对值作为极角（θ = |dip|，向下为正）；方位角 φ 转弧度。
// 逐测段计算狗腿角 β、比例系数 RF（β→0 时极限 1），累计 ΔN/ΔE/ΔV。
//
// 调用方（geo 服务）负责先做校验：深度严格递增、首点 depth=0、depth ≤ depth_max。
// 本函数不报错，只负责"给合法输入算出正确坐标"——校验归 validate，算归算。
func Trajectory(in TrajectoryInput) TrajectoryResult {
	if in.Method == "straight" {
		return straightTrajectory(in)
	}
	return minimumCurvatureTrajectory(in)
}

// straightTrajectory 不测斜：所有测点都用孔口方位/倾角（沿直线向下）。
func straightTrajectory(in TrajectoryInput) TrajectoryResult {
	// θ = 偏离垂直的极角 = 90° − |dip|（与最小曲率法同一套约定）
	theta := deg2rad(90 - math.Abs(in.HoleDip))
	res := TrajectoryResult{Method: in.Method}

	// 用孔口角推整条直线：只需孔底一点（depth_max），但为与最小曲率法输出对齐，
	// 仍按测斜序列输出每个测点（若给了测斜点，深度递增）。
	points := []SurveyPoint{in.Surveys[0]}
	points = append(points, in.Surveys...)
	// 去重首点（depth=0 补点与首个测点可能重复）
	seen := map[float64]bool{}
	uniq := points[:0]
	for _, s := range points {
		if seen[s.Depth] {
			continue
		}
		seen[s.Depth] = true
		uniq = append(uniq, s)
	}

	for _, s := range uniq {
		// 直线：从孔口沿 (θ,φ) 前进 depth（沿孔长 = 垂深投影）
		// 注意：直孔 depth 即垂深，ΔN=ΔE=0，Z 递减。
		res.Points = append(res.Points, Point3{
			E: in.Collar.E,
			N: in.Collar.N,
			Z: in.Collar.Z - s.Depth*math.Cos(theta),
		})
	}
	return res
}

// minimumCurvatureTrajectory 最小曲率法。
//
// dip 约定（与迁移 0003 的 ck_hole_vertical_dip 一致，这是权威）：
//
//	水平 = 0，向下为负，-90 = 垂直向下（直孔）。
//
// 最小曲率法标准公式里的 θ 是「偏离垂直的极角」，故 θ = 90° − |dip|：
//
//	垂直孔（dip=-90）→ θ=0 → ΔV=孔长；水平孔（dip=0）→ θ=90° → ΔV=0。
//
// 注意：设计 ALG-05 的算例把「dip=0」当垂直向下（θ=|dip|），与数据库约束
// ck_hole_vertical_dip（vertical → dip=-90）相反，属文档内部矛盾。
// 本实现以数据库约束为准（那是硬事实 + 行业标准口径），算例数字不照抄设计。
func minimumCurvatureTrajectory(in TrajectoryInput) TrajectoryResult {
	res := TrajectoryResult{Method: in.Method}

	if len(in.Surveys) == 0 {
		return res
	}

	// 补首点：测斜表缺 depth=0 时用孔口角补一行（缺这一步第一个测段就没起点）。
	surveys := in.Surveys
	if surveys[0].Depth > 0 {
		surveys = append([]SurveyPoint{{Depth: 0, Azimuth: in.HoleAzimuth, Dip: in.HoleDip}}, surveys...)
	}

	// 从孔口出发逐段累计
	cur := in.Collar
	res.Points = append(res.Points, cur)

	for i := 0; i < len(surveys); i++ {
		if i == 0 {
			// 首点就是孔口（depth=0），坐标已加
			continue
		}
		p1 := surveys[i-1]
		p2 := surveys[i]
		L := p2.Depth - p1.Depth
		if L <= 0 {
			continue // 调用方已保证严格递增，这里兜底
		}

		// θ = 偏离垂直的极角 = 90° − |dip|（dip 向下为负）
		theta1 := deg2rad(90 - math.Abs(p1.Dip))
		theta2 := deg2rad(90 - math.Abs(p2.Dip))
		phi1 := deg2rad(p1.Azimuth)
		phi2 := deg2rad(p2.Azimuth)

		// 狗腿角 β = arccos(cosθ1·cosθ2 + sinθ1·sinθ2·cos(φ2−φ1))
		cosBeta := math.Cos(theta1)*math.Cos(theta2) +
			math.Sin(theta1)*math.Sin(theta2)*math.Cos(phi2-phi1)
		// 浮点误差可能让 cosBeta 略超 [-1,1]，夹一下
		if cosBeta > 1 {
			cosBeta = 1
		}
		if cosBeta < -1 {
			cosBeta = -1
		}
		beta := math.Acos(cosBeta)

		// RF 比例系数：β→0 时极限 1（否则 2/0 → +Inf，直孔就把整表算成 NaN）
		var rf float64
		if beta < EPS_ANGLE {
			rf = 1
		} else {
			rf = (2 / beta) * math.Tan(beta/2)
		}

		// 狗腿角 > 60°/段 → 告警（现场极少见，通常是测斜数据错行）
		if beta*180/math.Pi > 60 {
			res.DoglegWarnings = append(res.DoglegWarnings, DoglegWarning{
				Segment: i, Degrees: beta * 180 / math.Pi,
			})
		}

		dE := (L / 2) * (math.Sin(theta1)*math.Sin(phi1) + math.Sin(theta2)*math.Sin(phi2)) * rf
		dN := (L / 2) * (math.Sin(theta1)*math.Cos(phi1) + math.Sin(theta2)*math.Cos(phi2)) * rf
		dV := (L / 2) * (math.Cos(theta1) + math.Cos(theta2)) * rf

		cur = Point3{E: cur.E + dE, N: cur.N + dN, Z: cur.Z - dV}
		res.Points = append(res.Points, cur)
	}

	return res
}

// SampleTrace 样品段首末坐标（段内弦线线性内插）。
type SampleTrace struct {
	From Point3
	To   Point3
}

// LocateSample 在轨迹上按深度定位样品段首末坐标。
//
// 对样品 [depthFrom, depthTo]，找到包含它的测段，按深度比例线性内插。
// 段内用弦线近似（误差 ≈ L·(1−cos(β/2))，30m 段约 0.1m 级，见设计 ALG-05）。
// 返回 (found bool, trace SampleTrace)。depth 超出轨迹范围时 found=false。
func LocateSample(points []Point3, depths []float64, depthFrom, depthTo float64) (bool, SampleTrace) {
	if len(points) == 0 || len(points) != len(depths) {
		return false, SampleTrace{}
	}
	locate := func(d float64) (bool, Point3) {
		if d < depths[0] || d > depths[len(depths)-1] {
			return false, Point3{}
		}
		// 找包含 d 的测段 [i, i+1]
		for i := 0; i < len(depths)-1; i++ {
			if d >= depths[i] && d <= depths[i+1] {
				seg := depths[i+1] - depths[i]
				if seg == 0 {
					return true, points[i]
				}
				t := (d - depths[i]) / seg
				return true, Point3{
					E: points[i].E + t*(points[i+1].E-points[i].E),
					N: points[i].N + t*(points[i+1].N-points[i].N),
					Z: points[i].Z + t*(points[i+1].Z-points[i].Z),
				}
			}
		}
		return true, points[len(points)-1]
	}

	okFrom, from := locate(depthFrom)
	if !okFrom {
		return false, SampleTrace{}
	}
	okTo, to := locate(depthTo)
	if !okTo {
		return false, SampleTrace{}
	}
	return true, SampleTrace{From: from, To: to}
}
