// tin.go DTM 三角网的纯几何后处理（M4 / ALG-17）。
//
// 依据《webMine 系统概要设计说明书》8.5 ALG-17：
//
//	  构网本身由 PostGIS 的 ST_DelaunayTriangles 完成（GEOS 的强项，浮点鲁棒性已被
//	  验证过十年），本文件只做**构网之后**的三件工程事：
//
//		① 过滤：退化面（平面面积≈0）与超长边（maxEdge）——空旷区的 Delaunay 会沿凸包
//		   拉出一圈又长又薄的三角形，它们不是地形，是"没有数据的连接线"；
//		② 边界：从"只被一个面使用的边"链出外环与内环（洞），用于 srf_dtm.boundary 与
//		   has_hole 判定；
//		③ 分块：按 500 m 网格切块，每块面数 ≤ 配置上限，块内顶点重映射为局部索引
//		   （WMTIN1 每块独立可解，渲染端只取视锥内的块）。
//
// 不在这里做的事：三角化、面积/体积积分（前者下沉 PostGIS，后者归 ALG-18）。
package calc

import (
	"fmt"
	"math"
	"sort"

	"github.com/daoyuntech/webmine/pkg/geom"
)

// ===== 单面度量 =====

// FaceSignedArea2D 三角形在 EN 平面上的有向面积（逆时针为正）。
func FaceSignedArea2D(verts [][3]float64, f [3]uint32) float64 {
	a, b, c := verts[f[0]], verts[f[1]], verts[f[2]]
	return 0.5 * ((b[0]-a[0])*(c[1]-a[1]) - (c[0]-a[0])*(b[1]-a[1]))
}

// edgeLen2D 平面边长。
func edgeLen2D(p, q [3]float64) float64 {
	dx, dy := q[0]-p[0], q[1]-p[1]
	return math.Hypot(dx, dy)
}

// FaceMinAngleDeg 三角形的最小内角（度，按平面投影计算）。
//
// 用平面角而不是三维角：TIN 的质量指标关心"狭长"，平面狭长才是插值病态的来源；
// 陡崖上的三维角看起来正常，平面投影却可能是 0.1° 的刀片。
func FaceMinAngleDeg(verts [][3]float64, f [3]uint32) float64 {
	var minAng = math.Inf(1)
	for k := 0; k < 3; k++ {
		p := verts[f[k]]
		q := verts[f[(k+1)%3]]
		r := verts[f[(k+2)%3]]
		v1x, v1y := q[0]-p[0], q[1]-p[1]
		v2x, v2y := r[0]-p[0], r[1]-p[1]
		l1 := math.Hypot(v1x, v1y)
		l2 := math.Hypot(v2x, v2y)
		if l1 < 1e-12 || l2 < 1e-12 {
			return 0
		}
		cos := (v1x*v2x + v1y*v2y) / (l1 * l2)
		cos = math.Max(-1, math.Min(1, cos))
		if ang := math.Acos(cos) * 180 / math.Pi; ang < minAng {
			minAng = ang
		}
	}
	return minAng
}

// ===== 过滤 =====

// TinFilterStats 过滤统计（写进 srf_dtm.build_params，算量出问题时能回看）。
type TinFilterStats struct {
	Input             int     `json:"input"`
	Kept              int     `json:"kept"`
	DroppedDegenerate int     `json:"droppedDegenerate"`
	DroppedLongEdge   int     `json:"droppedLongEdge"`
	MinAngleDeg       float64 `json:"minAngleDeg"`
	MedianEdge        float64 `json:"medianEdge"`
	MaxEdgeLen        float64 `json:"maxEdgeLen"`
}

// FilterTinFaces 过滤退化面与超长边三角面。
//
// maxEdge <= 0 表示不按边长过滤（保留全部非退化面）。返回的 faces 保持输入顺序，
// 便于"第 N 个面"在日志里可定位；统计里的最小角是**保留面**的最小角，
// 用它判断"这批点够不够密"，而不是拿来拒绝建网（按角度剔除会真的挖出洞）。
func FilterTinFaces(verts [][3]float64, faces [][3]uint32, maxEdge float64) ([][3]uint32, TinFilterStats) {
	st := TinFilterStats{Input: len(faces)}
	kept := make([][3]uint32, 0, len(faces))
	edges := make([]float64, 0, len(faces)*3)
	minAngle := math.Inf(1)
	maxLen := 0.0

	for _, f := range faces {
		area := FaceSignedArea2D(verts, f)
		if math.Abs(area) < 1e-9 {
			st.DroppedDegenerate++
			continue
		}
		if maxEdge > 0 {
			long := 0.0
			for k := 0; k < 3; k++ {
				if l := edgeLen2D(verts[f[k]], verts[f[(k+1)%3]]); l > long {
					long = l
				}
			}
			if long > maxEdge {
				st.DroppedLongEdge++
				continue
			}
			if long > maxLen {
				maxLen = long
			}
		}
		if a := FaceMinAngleDeg(verts, f); a < minAngle {
			minAngle = a
		}
		for k := 0; k < 3; k++ {
			edges = append(edges, edgeLen2D(verts[f[k]], verts[f[(k+1)%3]]))
		}
		kept = append(kept, f)
	}

	st.Kept = len(kept)
	if len(kept) > 0 && !math.IsInf(minAngle, 1) {
		st.MinAngleDeg = roundTo(minAngle, 3)
		st.MaxEdgeLen = roundTo(maxLen, 3)
	}
	if len(edges) > 0 {
		sort.Float64s(edges)
		st.MedianEdge = roundTo(edges[len(edges)/2], 3)
	}
	return kept, st
}

// ===== 边界 =====

// BoundaryRings 从三角面提取边界环：只被一个面使用的边就是边界边。
//
// 返回的环**不含重复的闭合点**（首点只出现一次）。第一个环是外环（面积绝对值最大），
// 其余为内环（洞）。外环统一为逆时针、内环顺时针（与 OGC 多边形环向约定一致）。
//
// 边界顶点度数不为 2 时返回错误：这代表三角网在边界上"分叉"或"两条边重合"，
// 继续往下画只会得到一条自交的多边形，宁可让构网任务失败也不要产出坏边界。
func BoundaryRings(verts [][3]float64, faces [][3]uint32) ([][]uint32, error) {
	type edge struct{ a, b uint32 }
	count := make(map[edge]int, len(faces)*3)
	for _, f := range faces {
		for k := 0; k < 3; k++ {
			a, b := f[k], f[(k+1)%3]
			if a == b {
				return nil, fmt.Errorf("三角面含重复顶点（%d），网格非法", a)
			}
			if a > b {
				a, b = b, a
			}
			count[edge{a, b}]++
		}
	}

	adj := make(map[uint32][]uint32, len(count))
	for e, c := range count {
		if c == 1 {
			adj[e.a] = append(adj[e.a], e.b)
			adj[e.b] = append(adj[e.b], e.a)
		}
		if c > 2 {
			return nil, fmt.Errorf("边 (%d,%d) 被 %d 个面共用，三角网非流形", e.a, e.b, c)
		}
	}
	if len(adj) == 0 {
		return nil, fmt.Errorf("三角网没有边界边（可能是闭合曲面，DTM 不应出现）")
	}

	starts := make([]uint32, 0, len(adj))
	for v := range adj {
		starts = append(starts, v)
	}
	sort.Slice(starts, func(i, j int) bool { return starts[i] < starts[j] })
	for _, v := range starts {
		if len(adj[v]) != 2 {
			return nil, fmt.Errorf("边界顶点 %d 关联 %d 条边界边（应为 2），边界分叉", v, len(adj[v]))
		}
	}

	type dirEdge struct{ a, b uint32 }
	visited := make(map[dirEdge]bool, len(adj))
	rings := make([][]uint32, 0, 2)

	for _, start := range starts {
		for _, first := range adj[start] {
			if visited[dirEdge{start, first}] {
				continue
			}
			ring := []uint32{start}
			prev, cur := start, first
			visited[dirEdge{prev, cur}] = true
			visited[dirEdge{cur, prev}] = true

			for cur != start {
				ring = append(ring, cur)
				if len(ring) > len(adj) {
					return nil, fmt.Errorf("边界链在顶点 %d 处未闭合，网格可能自交", cur)
				}
				n0, n1 := adj[cur][0], adj[cur][1]
				next := n0
				if n0 == prev {
					next = n1
				}
				prev, cur = cur, next
				if visited[dirEdge{prev, cur}] {
					return nil, fmt.Errorf("边界链在顶点 %d 处提前闭合（一个顶点被两个环共用）", prev)
				}
				visited[dirEdge{prev, cur}] = true
				visited[dirEdge{cur, prev}] = true
			}
			if len(ring) >= 3 {
				rings = append(rings, ring)
			}
		}
	}
	if len(rings) == 0 {
		return nil, fmt.Errorf("未链出有效边界环")
	}

	// 按面积绝对值降序：第一个是外环，其余是洞。
	sort.SliceStable(rings, func(i, j int) bool {
		return math.Abs(RingArea2D(verts, rings[i])) > math.Abs(RingArea2D(verts, rings[j]))
	})
	for i := range rings {
		area := RingArea2D(verts, rings[i])
		if i == 0 && area < 0 {
			reverseRingOrder(rings[i])
		}
		if i > 0 && area > 0 {
			reverseRingOrder(rings[i])
		}
	}
	return rings, nil
}

// RingArea2D 环的有向面积（鞋带公式，逆时针为正）。环不需要重复首点。
func RingArea2D(verts [][3]float64, ring []uint32) float64 {
	if len(ring) < 3 {
		return 0
	}
	var s float64
	for i, idx := range ring {
		j := ring[(i+1)%len(ring)]
		s += verts[idx][0]*verts[j][1] - verts[j][0]*verts[idx][1]
	}
	return 0.5 * s
}

func reverseRingOrder(r []uint32) {
	for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
		r[i], r[j] = r[j], r[i]
	}
}

// ===== 分块 =====

// TinChunk 一个分块（局部索引已重排，可直接编码成 WMTIN1）。
type TinChunk struct {
	No    int
	CellX int
	CellY int
	Mesh  geom.TriMesh
	ZMin  float64
	ZMax  float64
	Faces int
	Verts int
	MinE  float64
	MinN  float64
	MaxE  float64
	MaxN  float64
}

// SplitTinChunks 按平面网格切块，每块面数不超过 maxFaces。
//
// 切块依据是**三角形重心**所在的网格单元（不是顶点包围盒相交）：
// 一个三角形必须完整属于某一块，否则渲染端按块加载时会出现"半张面"。
// 同一单元面数超限时按输入顺序再切成若干子块（chunk_no 连续），
// 这样 chunk_x/chunk_y 仍是网格坐标，前端可按 (x,y) 粗筛后只取需要的子块。
func SplitTinChunks(verts [][3]float64, faces [][3]uint32, cellSize float64, maxFaces int) []TinChunk {
	if cellSize <= 0 {
		cellSize = 500
	}
	if maxFaces <= 0 {
		maxFaces = 50000
	}

	type cell struct{ x, y int }
	cells := make(map[cell][]int, 16)
	for i, f := range faces {
		e := (verts[f[0]][0] + verts[f[1]][0] + verts[f[2]][0]) / 3
		n := (verts[f[0]][1] + verts[f[1]][1] + verts[f[2]][1]) / 3
		c := cell{int(math.Floor(e / cellSize)), int(math.Floor(n / cellSize))}
		cells[c] = append(cells[c], i)
	}

	keys := make([]cell, 0, len(cells))
	for c := range cells {
		keys = append(keys, c)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].y != keys[j].y {
			return keys[i].y < keys[j].y
		}
		return keys[i].x < keys[j].x
	})

	out := make([]TinChunk, 0, len(keys))
	for _, c := range keys {
		idxs := cells[c]
		for start := 0; start < len(idxs); start += maxFaces {
			end := start + maxFaces
			if end > len(idxs) {
				end = len(idxs)
			}
			sub := make([][3]uint32, 0, end-start)
			for _, fi := range idxs[start:end] {
				sub = append(sub, faces[fi])
			}
			mesh := compactSubMesh(verts, sub)
			min, max, _ := mesh.Bounds()
			out = append(out, TinChunk{
				No:    len(out),
				CellX: c.x,
				CellY: c.y,
				Mesh:  mesh,
				Faces: len(mesh.Faces),
				Verts: len(mesh.Vertices),
				MinE:  min[0], MinN: min[1], MaxE: max[0], MaxN: max[1],
				ZMin: min[2], ZMax: max[2],
			})
		}
	}
	return out
}

// compactSubMesh 抽取子网格并把顶点索引重映射为 0..n-1。
//
// 重映射顺序按"首次使用"而非全局索引：同一块内相邻面大概率共享顶点，
// 这样顶点数组的局部性更好（解码后直接上传 GPU 也不会随机跳索引）。
func compactSubMesh(verts [][3]float64, faces [][3]uint32) geom.TriMesh {
	remap := make(map[uint32]uint32, len(faces))
	out := geom.TriMesh{
		Vertices: make([][3]float64, 0, len(faces)),
		Faces:    make([][3]uint32, 0, len(faces)),
	}
	for _, f := range faces {
		var nf [3]uint32
		for k := 0; k < 3; k++ {
			g := f[k]
			local, ok := remap[g]
			if !ok {
				local = uint32(len(out.Vertices))
				remap[g] = local
				out.Vertices = append(out.Vertices, verts[g])
			}
			nf[k] = local
		}
		out.Faces = append(out.Faces, nf)
	}
	return out
}

// TinMeshStats 整网统计（写 srf_dtm 与响应）。
type TinMeshStats struct {
	PointCount int     `json:"pointCount"`
	FaceCount  int     `json:"faceCount"`
	ZMin       float64 `json:"zMin"`
	ZMax       float64 `json:"zMax"`
	Area       float64 `json:"area"` // 平面投影面积（m²）
}

// MeshStats 汇总整网统计（面积是所有三角面有向面积之和，洞会被自然扣掉）。
func MeshStats(verts [][3]float64, faces [][3]uint32) TinMeshStats {
	st := TinMeshStats{PointCount: len(verts), FaceCount: len(faces)}
	min, max, ok := (geom.TriMesh{Vertices: verts}).Bounds()
	if ok {
		st.ZMin, st.ZMax = min[2], max[2]
	}
	for _, f := range faces {
		st.Area += math.Abs(FaceSignedArea2D(verts, f))
	}
	st.Area = roundTo(st.Area, 3)
	return st
}

func roundTo(v float64, digits int) float64 {
	p := math.Pow(10, float64(digits))
	return math.Round(v*p) / p
}
