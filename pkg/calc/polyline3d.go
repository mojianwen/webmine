// polyline3d.go 三维折线工具：按弧长定位 + 计算断面放置所需的局部坐标基。
//
// 用途：支距法录入的是一组**断面内的局部量**（左距/右距/上高/下高），要落成
// sur_tunnel_section.geom（PolygonZ，世界坐标）就必须先知道"这一刀切在导线的哪儿、
// 朝向是什么"。设计 ALG-21 C4 要求"断面必须落在中线上（垂距 ≤ 0.1 m）"，
// 定位错了断面就飘在巷道外面，蒙皮出来的实体是歪的。
//
// 全部是纯函数，不碰数据库、不碰 PostGIS——这样单测可以直接拿设计算式验。
package calc

import (
	"fmt"
	"math"
	"strconv"
)

// 本文件复用 trajectory.go 里的 Point3（E/N/Z，米），不另立类型：
// 同一套工程坐标在两个算法里必须是同一个类型，否则"导线点 → 断面位置"这段
// 要多写一次字段拷贝，而拷贝处正是最容易把 N/E 写反的地方。

// PolylineLength3 三维折线总长（米）。
func PolylineLength3(pts []Point3) float64 {
	var sum float64
	for i := 1; i < len(pts); i++ {
		sum += dist3(pts[i-1], pts[i])
	}
	return sum
}

// dist3 两点三维距离。
func dist3(a, b Point3) float64 {
	de, dn, dz := b.E-a.E, b.N-a.N, b.Z-a.Z
	return math.Sqrt(de*de + dn*dn + dz*dz)
}

// InterpolatePoint3 沿折线按弧长定位。
//
// 返回该处的位置与**单位切线方向**（指向前进方向）。
// dist 会被夹到 [0, 总长]：桩号给超一点点（现场量距比导线长）不应该直接报错，
// 但返回的 clamped=true 让调用方能提示"桩号超出导线长度"。
//
// 单段退化（两测点重合）会被跳过；整条折线退化则报错。
func InterpolatePoint3(pts []Point3, dist float64) (pos, tangent Point3, clamped bool, err error) {
	if len(pts) < 2 {
		return Point3{}, Point3{}, false, fmt.Errorf("%w: 折线至少需要 2 个点（当前 %d）", ErrSectionParam, len(pts))
	}
	total := PolylineLength3(pts)
	if total <= 1e-9 {
		return Point3{}, Point3{}, false, fmt.Errorf("%w: 折线总长为 0（测点全部重合）", ErrSectionParam)
	}
	if dist < 0 {
		dist, clamped = 0, true
	}
	if dist > total {
		dist, clamped = total, true
	}

	acc := 0.0
	for i := 1; i < len(pts); i++ {
		seg := dist3(pts[i-1], pts[i])
		if seg <= 1e-12 {
			continue
		}
		if acc+seg >= dist || i == len(pts)-1 {
			t := (dist - acc) / seg
			if t < 0 {
				t = 0
			}
			if t > 1 {
				t = 1
			}
			a, b := pts[i-1], pts[i]
			pos = Point3{
				E: a.E + (b.E-a.E)*t,
				N: a.N + (b.N-a.N)*t,
				Z: a.Z + (b.Z-a.Z)*t,
			}
			tangent = Point3{E: (b.E - a.E) / seg, N: (b.N - a.N) / seg, Z: (b.Z - a.Z) / seg}
			return pos, tangent, clamped, nil
		}
		acc += seg
	}
	// 理论上走不到（前面已夹紧），兜底取末点。
	last := pts[len(pts)-1]
	return last, Point3{Z: 1}, false, nil
}

// ProjectOnPolyline3 把点投影到三维折线上：返回**沿折线的里程**与到折线的垂距。
//
// 用途：腰线的每个测站点都要折算成"沿中线的里程"，才能算坡度（ALG-25 步骤 1）。
// 不能拿测点序号当里程——导线点之间的间距由现场决定，5 m 与 50 m 在同一条导线里
// 都可能出现，按序号算坡度会把短段的坡度放大十倍。
//
// 逐段取最近点（三维距离），返回该点所在段的累计弧长 + 段内偏移。
// 折线退化（点数 < 2 或总长为 0）报错：此时任何投影结果都是假的。
func ProjectOnPolyline3(pts []Point3, p Point3) (dist, offset float64, err error) {
	if len(pts) < 2 {
		return 0, 0, fmt.Errorf("%w: 折线至少需要 2 个点（当前 %d）", ErrSectionParam, len(pts))
	}
	best := math.Inf(1)
	acc := 0.0
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		de, dn, dz := b.E-a.E, b.N-a.N, b.Z-a.Z
		segLen2 := de*de + dn*dn + dz*dz
		if segLen2 <= 1e-18 {
			continue
		}
		segLen := math.Sqrt(segLen2)
		t := ((p.E-a.E)*de + (p.N-a.N)*dn + (p.Z-a.Z)*dz) / segLen2
		if t < 0 {
			t = 0
		}
		if t > 1 {
			t = 1
		}
		proj := Point3{E: a.E + de*t, N: a.N + dn*t, Z: a.Z + dz*t}
		d := dist3(proj, p)
		if d < best {
			best = d
			dist = acc + t*segLen
			offset = d
		}
		acc += segLen
	}
	if math.IsInf(best, 1) {
		return 0, 0, fmt.Errorf("%w: 折线总长为 0（测点全部重合）", ErrSectionParam)
	}
	return dist, offset, nil
}

// LineStringZWKT 把三维点列写成 LINESTRING Z(...) 文本。
//
// 不用 %v 拼：%v 对 float64 走 %g，坐标 4530123.456 会写成 4.530123456e+06。
// PostGIS 读得懂，但项目日志、审计前的"变更前后值"全是科学计数法，人工对账时
// 极难核对（M4 的 B04 就因为这个排查过一轮）。这里统一走最短无损定点表示。
func LineStringZWKT(pts []Point3) (string, error) {
	if len(pts) < 2 {
		return "", fmt.Errorf("%w: 折线至少需要 2 个点（当前 %d）", ErrSectionParam, len(pts))
	}
	var b []byte
	b = append(b, "LINESTRING Z("...)
	for i, p := range pts {
		if i > 0 {
			b = append(b, ',')
		}
		b = appendFloat(b, p.E)
		b = append(b, ' ')
		b = appendFloat(b, p.N)
		b = append(b, ' ')
		b = appendFloat(b, p.Z)
	}
	b = append(b, ')')
	return string(b), nil
}

// MaxPlaneTiltDeg 允许用"竖直断面"建模的最大切线倾角（度）。
//
// 为什么要有上限：支距法把断面内的 V（上下）直接映射到世界 Z，前提是断面近似**竖直**。
// 平巷、缓倾斜斜井（≤45°）都满足；竖井/天井（接近垂直）的断面是**水平**的，
// 上下高其实是东西向的偏移，硬套这套映射会把断面拧成纸片、面积算对而位置全错。
const MaxPlaneTiltDeg = 45

// SectionPlaneBasis 给定切线，算出断面局部坐标系的水平右向与倾角。
//
// 约定：U 正方向 = 面向前进方向的**右侧**，V 正方向 = 世界 +Z。
// 世界点 = P + U·right + (0, 0, V)。
//
// 返回的 tiltDeg 是切线偏离水平面的角度，用于闸门判断（> MaxPlaneTiltDeg 拒绝）。
func SectionPlaneBasis(tangent Point3) (right Point3, tiltDeg float64, err error) {
	tl := math.Sqrt(tangent.E*tangent.E + tangent.N*tangent.N + tangent.Z*tangent.Z)
	if tl <= 1e-12 {
		return Point3{}, 0, fmt.Errorf("%w: 切线方向为零向量", ErrSectionParam)
	}
	te, tn, tz := tangent.E/tl, tangent.N/tl, tangent.Z/tl
	horiz := math.Hypot(te, tn)
	if horiz <= 1e-9 {
		return Point3{}, 90, fmt.Errorf("%w: 导线在该处近似竖直（水平分量≈0），"+
			"竖井/天井断面需水平放置，暂不支持支距法自动定位", ErrSectionParam)
	}
	// 水平切线绕 Z 轴顺时针转 90°：(te,tn) → (tn,-te)。前进向东时右手边为南，符合右手系。
	right = Point3{E: tn / horiz, N: -te / horiz, Z: 0}
	tiltDeg = math.Atan2(math.Abs(tz), horiz) * 180 / math.Pi
	return right, tiltDeg, nil
}

// PlaceSection3D 把断面局部点列 (U,V) 放到世界坐标。
//
// P 为断面上中线与断面平面的交点（即桩号处的中线点），right 由 SectionPlaneBasis 给出。
// 这里不做旋转（V 直接加 Z）：见 SectionPlaneBasis 的倾角闸门说明。
func PlaceSection3D(local [][2]float64, at, right Point3) []Point3 {
	out := make([]Point3, len(local))
	for i, p := range local {
		out[i] = Point3{
			E: at.E + p[0]*right.E,
			N: at.N + p[0]*right.N,
			Z: at.Z + p[1],
		}
	}
	return out
}

// PolygonZWKT 把三维点列写成 POLYGON Z((...)) 文本。
//
// 为什么不用 ST_MakePolygon(ST_MakeLine(...))：一次 WKT 就让 PostGIS 自己解析，
// 少一次函数嵌套；而坐标为 SRID=0 的工程坐标，不需要任何投影处理。
//
// 会自动补闭合点（首末点相同）。点数 < 3（不含闭合点）报错——Polygon 至少要 3 个
// 不同顶点，2 个点的"多边形"会被 PostGIS 拒绝并抛出难懂的 XX000。
func PolygonZWKT(pts []Point3) (string, error) {
	if len(pts) < 3 {
		return "", fmt.Errorf("%w: 多边形至少需要 3 个点（当前 %d）", ErrSectionParam, len(pts))
	}
	var b []byte
	b = append(b, "POLYGON Z(("...)
	for i, p := range pts {
		if i > 0 {
			b = append(b, ',')
		}
		b = appendFloat(b, p.E)
		b = append(b, ' ')
		b = appendFloat(b, p.N)
		b = append(b, ' ')
		b = appendFloat(b, p.Z)
	}
	// 闭合：首末点相同时不重复追加，省一个顶点也避免"重复点"告警。
	first, last := pts[0], pts[len(pts)-1]
	if first != last {
		b = append(b, ',')
		b = appendFloat(b, first.E)
		b = append(b, ' ')
		b = appendFloat(b, first.N)
		b = append(b, ' ')
		b = appendFloat(b, first.Z)
	}
	b = append(b, "))"...)
	return string(b), nil
}

// appendFloat 以最短无损十进制写坐标，避免科学计数法（PostGIS 能读，但日志里难核对）。
func appendFloat(b []byte, v float64) []byte {
	return append(b, strconv.FormatFloat(v, 'f', -1, 64)...)
}
