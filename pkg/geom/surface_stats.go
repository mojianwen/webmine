// surface_stats.go 闭合面状实体的度量：壳数 + 体积。
//
// 为什么需要这个（而不是直接用 CG_Volume）：SFCGAL 的求体积函数（CG_Volume 与
// 老名字 ST_Volume）内部都会先 CG_MakeSolid，而**一个 SOLID 必须是单壳**。
// 一条支巷完全贯穿主干时，CG_3DDifference 把主干切成左右两个互不相连的实心体，
// 返回的 PolyhedralSurface 是两个壳——CG_Volume 直接报
//
//	Solid is invalid: PolyhedralSurface (shell) 0 is invalid: not connected
//
// 而不是给个数字。同一条路线上 CG_3DUnion 也死在同一处，所以"把碎块并回去再量"
// 也不通（已实测，见 .tmp-verify/m55_probe3，A/B/C 三条候选路全报同一个错）。
//
// 但差集结果本身是**闭合的二维流形**（ST_IsClosed = true，每条边恰好被两个面
// 引用），所以散度定理可以直接用：体积 = Σ 各三角形有向四面体体积。它对多壳
// 天然可加，对有内腔的实体也天然正确处理（内腔壳朝内，贡献为负）。
//
// 于是本文件的职责就一句话：把"CGAL 算不出来的那种闭合曲面"量出壳数与体积，
// 并如实报告是否闭合——不闭合就不给体积，绝不用一个看似正常的数字掩盖破面。
package geom

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

// ErrSurfaceOpen 面状实体不闭合（有开口边或非流形边），体积无意义。
var ErrSurfaceOpen = errors.New("geom: 面状实体不闭合")

// SurfaceStats 一张 PolyhedralSurface 的度量。
type SurfaceStats struct {
	Faces  int     // 面数
	Shells int     // 连通壳数（共享边的面属于同一壳）
	Closed bool    // 每条边恰好被两个面引用
	Volume float64 // 有向体积之和（多壳可加；内腔壳为负贡献）
}

// MeasureSurface 量一张面状实体。
//
// 返回 error 只有一种情形：曲面不闭合。此时 Volume 不可信，调用方必须当成
// "几何坏了"处理，而不是"体积是 0"——两者在计量表上长得一样，但处置完全不同。
func MeasureSurface(verts [][3]float64, faces []SkinFace) (SurfaceStats, error) {
	res := SurfaceStats{Faces: len(faces)}
	if len(faces) == 0 {
		return res, fmt.Errorf("%w: 没有面", ErrSurfaceOpen)
	}

	edgeFaces, openEdges, nonManifold := buildEdgeFaceIndex(faces)
	res.Closed = openEdges == 0 && nonManifold == 0

	// 壳数用并查集：共享一条边的两个面必然同壳。之所以不写"边-顶点图遍历"，
	// 是因为退化面上顶点可能重合但边不重合，按边并比按点并稳。
	group := faceGroups(len(faces), edgeFaces)
	roots := make(map[int]struct{}, len(group))
	for _, r := range group {
		roots[r] = struct{}{}
	}
	res.Shells = len(roots)

	if !res.Closed {
		return res, fmt.Errorf("%w: %d 条开口边、%d 条非流形边",
			ErrSurfaceOpen, openEdges, nonManifold)
	}

	res.Volume = signedVolume(verts, faces)
	// 求和后是 NaN/Inf 说明坐标里有脏数据（SFCGAL 在极端退化输入下会吐这样的面）。
	// 直接报错，别让它以 NaN 的形式流进计量表——NaN 在 SQL 里既不过 > 0 也不过
	// <= 0 的判定，会安静地落库。
	if math.IsNaN(res.Volume) || math.IsInf(res.Volume, 0) {
		return res, fmt.Errorf("%w: 体积求和得到 %v，坐标里有非法值", ErrSurfaceOpen, res.Volume)
	}
	return res, nil
}

// ShellVolumes 逐壳体积（按绝对值从大到小），便于诊断"碎成几块、各是多少"。
//
// 只在给用户写提示文案时用；计量口径一律用 MeasureSurface 的总和，避免两处
// 口径不一。
func ShellVolumes(verts [][3]float64, faces []SkinFace) ([]float64, error) {
	if _, err := MeasureSurface(verts, faces); err != nil {
		return nil, err
	}
	edgeFaces, _, _ := buildEdgeFaceIndex(faces)
	group := faceGroups(len(faces), edgeFaces)
	byRoot := make(map[int][]SkinFace, len(group))
	for fi, r := range group {
		byRoot[r] = append(byRoot[r], faces[fi])
	}
	out := make([]float64, 0, len(byRoot))
	for _, g := range byRoot {
		out = append(out, signedVolume(verts, g))
	}
	sort.Slice(out, func(i, j int) bool { return math.Abs(out[i]) > math.Abs(out[j]) })
	return out, nil
}

type surfEdge struct{ a, b uint32 }

// buildEdgeFaceIndex 边 → 引用它的面索引，同时统计开口边与非流形边。
//
// 同一个面里同一条边出现两次（退化环）只算一次引用，否则一个正常实体上会冒出
// "非流形边"的假警报。
func buildEdgeFaceIndex(faces []SkinFace) (map[surfEdge][]int, int, int) {
	edgeFaces := make(map[surfEdge][]int, len(faces)*3)
	for fi, f := range faces {
		k := len(f.Ring)
		for i := 0; i < k; i++ {
			a, b := f.Ring[i], f.Ring[(i+1)%k]
			if a == b {
				continue
			}
			if a > b {
				a, b = b, a
			}
			e := surfEdge{a, b}
			fl := edgeFaces[e]
			if n := len(fl); n > 0 && fl[n-1] == fi {
				continue
			}
			edgeFaces[e] = append(fl, fi)
		}
	}
	openEdges, nonManifold := 0, 0
	for _, fl := range edgeFaces {
		switch len(fl) {
		case 1:
			openEdges++
		case 2:
		default:
			nonManifold++
		}
	}
	return edgeFaces, openEdges, nonManifold
}

// faceGroups 返回每个面所属壳的代表面索引（并查集路径压缩）。
func faceGroups(n int, edgeFaces map[surfEdge][]int) []int {
	parent := make([]int, n)
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	for _, fl := range edgeFaces {
		for i := 1; i < len(fl); i++ {
			ra, rb := find(fl[0]), find(fl[i])
			if ra != rb {
				parent[rb] = ra
			}
		}
	}
	out := make([]int, n)
	for i := 0; i < n; i++ {
		out[i] = find(i)
	}
	return out
}
