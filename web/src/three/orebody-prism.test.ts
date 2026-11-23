/**
 * 块段棱柱几何（档 1「去内部面」）的单测。
 *
 * 断言全部用**解析解**：面积、三角形个数、外轮廓边数。不看"画出来了"——
 * 一个把内部面删光的实现也能"画出来"，只是矿体上全是洞。
 */

import * as THREE from 'three'
import { describe, expect, it } from 'vitest'
import {
  buildEdgeIndex,
  buildPrismGeometry,
  geometryFrom,
  outlinePositions,
  type PrismBuild,
  type PrismSpec,
} from './orebody-prism'

const FRAME = { origin: { e: 0, n: 0 } }
type Ring = [number, number][]

function square(x0: number, y0: number, x1: number, y1: number): Ring {
  return [
    [x0, y0],
    [x1, y0],
    [x1, y1],
    [x0, y1],
  ]
}

function build(specs: PrismSpec[], i: number): PrismBuild {
  return buildPrismGeometry(specs[i], i, buildEdgeIndex(specs), FRAME)
}

function posOf(b: PrismBuild): number[] {
  return b.positions
}

/** 逐三角形拆出来，方便按高程筛顶面/底面、按面积做守恒校验。 */
function tris(b: PrismBuild): { area: number; ys: number[] }[] {
  const p = b.positions
  const idx = b.indices
  const out: { area: number; ys: number[] }[] = []
  for (let t = 0; t < idx.length; t += 3) {
    const i0 = idx[t] * 3
    const i1 = idx[t + 1] * 3
    const i2 = idx[t + 2] * 3
    const a = new THREE.Vector3(p[i0], p[i0 + 1], p[i0 + 2])
    const v1 = new THREE.Vector3(p[i1], p[i1 + 1], p[i1 + 2])
    const v2 = new THREE.Vector3(p[i2], p[i2 + 1], p[i2 + 2])
    const area =
      new THREE.Vector3().subVectors(v1, a).cross(new THREE.Vector3().subVectors(v2, a)).length() / 2
    out.push({ area, ys: [a.y, v1.y, v2.y] })
  }
  return out
}

/** 水平面的面积和（顶面或底面），用来跟多边形解析面积对账。 */
function horizontalArea(b: PrismBuild, y: number): number {
  return tris(b)
    .filter((t) => t.ys.every((v) => Math.abs(v - y) < 1e-9))
    .reduce((s, t) => s + t.area, 0)
}

describe('边索引', () => {
  it('孤立块段：0 条内部边', () => {
    const idx = buildEdgeIndex([{ ring: square(0, 0, 10, 10), base: 100, top: 110 }])
    expect(idx.totalEdges).toBe(4)
    expect(idx.sharedEdges).toBe(0)
  })

  it('并排两块共用 1 条边，不论环的起点和方向是否一致', () => {
    const a: PrismSpec = { ring: square(0, 0, 10, 10), base: 100, top: 110 }
    // b 用逆序环，且从另一角起笔：量化键是无向的，必须照样匹配上
    const b: PrismSpec = {
      ring: [
        [20, 10],
        [20, 0],
        [10, 0],
        [10, 10],
      ],
      base: 100,
      top: 110,
    }
    const idx = buildEdgeIndex([a, b])
    expect(idx.totalEdges).toBe(8)
    expect(idx.sharedEdges).toBe(1)
  })

  it('端点在 0.1 m 内的抖动不影响匹配（不同来源的边界会带微小差）', () => {
    const a: PrismSpec = { ring: square(0, 0, 10, 10), base: 100, top: 110 }
    const b: PrismSpec = {
      ring: [
        [10.04, 0.03],
        [20, 0],
        [20, 10],
        [10.04, 9.98],
      ],
      base: 100,
      top: 110,
    }
    expect(buildEdgeIndex([a, b]).sharedEdges).toBe(1)
  })
})

describe('去内部面', () => {
  it('孤立块段：4 条侧墙全保留，外轮廓 4 条边', () => {
    const specs: PrismSpec[] = [{ ring: square(0, 0, 10, 10), base: 100, top: 110 }]
    const b = build(specs, 0)
    expect(b.removedSides).toBe(0)
    // 顶 2 + 底 2 + 侧 4×2 = 12 个三角形
    expect(tris(b)).toHaveLength(12)
    // 4 条边 ×（底 + 顶）各 2 个点 × 3 分量
    expect(outlinePositions(b)).toHaveLength(4 * 2 * 2 * 3)
  })

  it('两块高程完全一致：共享边两侧都删，各剩 3 条侧墙', () => {
    const specs: PrismSpec[] = [
      { ring: square(0, 0, 10, 10), base: 100, top: 110 },
      { ring: square(10, 0, 20, 10), base: 100, top: 110 },
    ]
    const a = build(specs, 0)
    const b = build(specs, 1)
    expect(a.removedSides).toBe(1)
    expect(b.removedSides).toBe(1)
    // 顶 2 + 底 2 + 侧 3×2 = 10 个三角形
    expect(tris(a)).toHaveLength(10)
    // 共用的那条边不算矿体边界
    expect(outlinePositions(a)).toHaveLength(3 * 2 * 2 * 3)
    expect(outlinePositions(b)).toHaveLength(3 * 2 * 2 * 3)
  })

  it('两块高程完全错开（台阶）：一条侧墙都不删', () => {
    const specs: PrismSpec[] = [
      { ring: square(0, 0, 10, 10), base: 100, top: 110 },
      { ring: square(10, 0, 20, 10), base: 110, top: 120 },
    ]
    expect(build(specs, 0).removedSides).toBe(0)
    expect(build(specs, 1).removedSides).toBe(0)
  })

  it('部分重叠：两侧都保留——裁剪会在台阶处穿孔，比多一片墙糟得多', () => {
    const specs: PrismSpec[] = [
      { ring: square(0, 0, 10, 10), base: 100, top: 110 },
      { ring: square(10, 0, 20, 10), base: 105, top: 115 },
    ]
    expect(build(specs, 0).removedSides).toBe(0)
    expect(build(specs, 1).removedSides).toBe(0)
  })

  it('薄块被厚块完整包住：只删薄块那条侧墙，厚块保留', () => {
    const specs: PrismSpec[] = [
      { ring: square(0, 0, 10, 10), base: 100, top: 130 },
      { ring: square(10, 0, 20, 10), base: 105, top: 115 },
    ]
    expect(build(specs, 0).removedSides).toBe(0)
    expect(build(specs, 1).removedSides).toBe(1)
  })
})

describe('几何正确性', () => {
  it('底面落在 y=0、顶面落在 y=厚度（调用方再用 group.position.y 摆到底板）', () => {
    const specs: PrismSpec[] = [{ ring: square(0, 0, 10, 10), base: 1234.5, top: 1254.5 }]
    const ys = new Set(posOf(build(specs, 0)).filter((_, i) => i % 3 === 1))
    expect([...ys].sort((x, y) => x - y)).toEqual([0, 20])
  })

  it('顶面三角化面积 = 多边形解析面积（正方形 10×10）', () => {
    const specs: PrismSpec[] = [{ ring: square(0, 0, 10, 10), base: 100, top: 110 }]
    expect(horizontalArea(build(specs, 0), 10)).toBeCloseTo(100, 6)
    expect(horizontalArea(build(specs, 0), 0)).toBeCloseTo(100, 6)
  })

  it('凹多边形（L 形）三角化面积仍等于解析面积 300', () => {
    const ring: Ring = [
      [0, 0],
      [20, 0],
      [20, 10],
      [10, 10],
      [10, 20],
      [0, 20],
    ]
    const specs: PrismSpec[] = [{ ring, base: 0, top: 5 }]
    const b = build(specs, 0)
    // 20×20 − 10×10 = 300
    expect(horizontalArea(b, 5)).toBeCloseTo(300, 6)
    // 6 边形：顶 4 + 底 4 + 侧 12 = 20 个三角形
    expect(tris(b)).toHaveLength(6 - 2 + (6 - 2) + 6 * 2)
  })

  it('侧墙竖直：每个侧面三角形的两个顶点同高程、第三个在另一高程', () => {
    const specs: PrismSpec[] = [{ ring: square(0, 0, 10, 10), base: 0, top: 7 }]
    const b = build(specs, 0)
    const p = b.positions
    let checked = 0
    for (let t = 0; t < b.indices.length; t += 3) {
      const i0 = b.indices[t] * 3
      const i1 = b.indices[t + 1] * 3
      const i2 = b.indices[t + 2] * 3
      const ys = [p[i0 + 1], p[i1 + 1], p[i2 + 1]]
      if (ys.every((v) => v === 0) || ys.every((v) => v === 7)) continue // 顶/底面
      // 侧面三角形一定有两个点在同一高程、第三个在另一高程
      const same = ys[0] === ys[1] || ys[1] === ys[2] || ys[0] === ys[2]
      expect(same).toBe(true)
      checked++
    }
    expect(checked).toBe(8)
  })

  it('本地坐标系：x = e、z = -n（与 orebody-scene 的约定一致）', () => {
    const specs: PrismSpec[] = [{ ring: square(5, 7, 15, 17), base: 0, top: 3 }]
    const p = posOf(build(specs, 0))
    const xs = new Set<number>()
    const zs = new Set<number>()
    for (let i = 0; i < p.length; i += 3) {
      xs.add(Math.round(p[i] * 1000) / 1000)
      zs.add(Math.round(p[i + 2] * 1000) / 1000)
    }
    expect([...xs].sort((a, b) => a - b)).toEqual([5, 15])
    expect([...zs].sort((a, b) => a - b)).toEqual([-17, -7])
  })

  it('顶点共享：正方形块只有 8 个顶点（4 底 + 4 顶），不是 36', () => {
    const b = build([{ ring: square(0, 0, 10, 10), base: 0, top: 10 }], 0)
    // 索引化的意义就在这里：平滑要知道"哪些顶点是同一个点"
    expect(b.positions.length / 3).toBe(8)
    expect(b.vertexKeys).toHaveLength(8)
  })

  it('法线朝外：顶面朝上、底面朝下、侧壁背离中心', () => {
    const b = build([{ ring: square(0, 0, 10, 10), base: 0, top: 10 }], 0)
    const p = b.positions
    const idx = b.indices
    let checked = 0
    for (let t = 0; t < idx.length; t += 3) {
      const i0 = idx[t] * 3
      const i1 = idx[t + 1] * 3
      const i2 = idx[t + 2] * 3
      const a = new THREE.Vector3(p[i0], p[i0 + 1], p[i0 + 2])
      const v1 = new THREE.Vector3(p[i1], p[i1 + 1], p[i1 + 2])
      const v2 = new THREE.Vector3(p[i2], p[i2 + 1], p[i2 + 2])
      const nrm = new THREE.Vector3()
        .subVectors(v1, a)
        .cross(new THREE.Vector3().subVectors(v2, a))
        .normalize()
      const ys = [a.y, v1.y, v2.y]
      if (ys.every((y) => y === 10)) {
        expect(nrm.y).toBeGreaterThan(0.9)
      } else if (ys.every((y) => y === 0)) {
        expect(nrm.y).toBeLessThan(-0.9)
      } else {
        // 3D 中心是 (5, ·, -5)，侧面法线必须指向外侧
        const cx = (a.x + v1.x + v2.x) / 3 - 5
        const cz = (a.z + v1.z + v2.z) / 3 + 5
        expect(cx * nrm.x + cz * nrm.z).toBeGreaterThan(0)
      }
      checked++
    }
    expect(checked).toBe(12)
  })

  it('装出来的几何带索引，法线按顶点平均（不是逐面硬法线）', () => {
    const b = build([{ ring: square(0, 0, 10, 10), base: 0, top: 10 }], 0)
    const g = geometryFrom(b.positions, b.indices)
    expect(g.getIndex()).not.toBeNull()
    const n = g.getAttribute('normal')
    expect(n).toBeTruthy()
    // 共享顶点上，法线不可能恰好是某个面的法线（除非是退化位置），
    // 正方形块的 8 个顶点里必然有 y 分量介于 0 和 1 之间的"过渡法线"
    let blended = 0
    for (let i = 0; i < n.count; i++) {
      const ny = n.getY(i)
      if (ny > 0.05 && ny < 0.95) blended++
    }
    expect(blended).toBeGreaterThan(0)
  })
})

describe('近重合点（真实数据里会撞上）', () => {
  // 南坪 NP-B-ZK11 的边界里就有一对：(2089.469, 4798.055) 与 (2089.47, 4798.054)，
  // 相距 1.4 mm。三角化会切出零面积面，法线归一化后是 NaN，棱上出现黑斑、拾取不稳。
  const ring: Ring = [
    [0, 0],
    [10, 0],
    [10, 10],
    [10.001, 10.001],
    [0, 10],
  ]

  it('相邻点相距 1.4 mm 时被去掉，不产生零面积三角形', () => {
    const b = build([{ ring, base: 0, top: 5 }], 0)
    const areas = tris(b).map((t) => t.area)
    expect(areas.length).toBeGreaterThan(0)
    expect(Math.min(...areas)).toBeGreaterThan(1e-6)
    expect(b.droppedFaces).toBe(0)
    // 处理后是四边形：顶 2 + 底 2 + 侧 4×2 = 12
    expect(tris(b)).toHaveLength(12)
  })

  it('去重后的顶面面积等于解析面积（近重合点不该改变多边形）', () => {
    const b = build([{ ring, base: 0, top: 5 }], 0)
    expect(horizontalArea(b, 5)).toBeCloseTo(100, 4)
  })
})
