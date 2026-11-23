/**
 * 矿体平滑（档 2）的单测。
 *
 * 断言原则：**不看"看起来平滑了"**——一个把顶点全缩到质心的实现也很平滑。
 * 这里钉的是四件事：
 *   ① 体积守恒（Taubin 的意义所在，纯 Laplacian 会缩水）；
 *   ② 台阶真的被连接（跨块竖直接缝起作用）；
 *   ③ 关掉竖直平滑后高程**严格**不变（这是能拿去对甲方说的那条）；
 *   ④ 跨块顶点真的合并了（不合并就一定是"散架的块"，不是整座矿体）。
 */

import { describe, expect, it } from 'vitest'
import { buildEdgeIndex, buildPrismGeometry, type PrismSpec } from './orebody-prism'
import { smoothOrebody } from './orebody-smooth'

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

function buildAll(specs: PrismSpec[]) {
  const idx = buildEdgeIndex(specs)
  return specs.map((s, i) => buildPrismGeometry(s, i, idx, FRAME))
}

/** 封闭网格的有向体积（散度定理）。只对"没有删内部面"的孤立块成立。 */
function meshVolume(positions: number[], indices: number[]): number {
  let v = 0
  for (let t = 0; t < indices.length; t += 3) {
    const i0 = indices[t] * 3
    const i1 = indices[t + 1] * 3
    const i2 = indices[t + 2] * 3
    const ax = positions[i0]
    const ay = positions[i0 + 1]
    const az = positions[i0 + 2]
    const bx = positions[i1]
    const by = positions[i1 + 1]
    const bz = positions[i1 + 2]
    const cx = positions[i2]
    const cy = positions[i2 + 1]
    const cz = positions[i2 + 2]
    v += (ax * (by * cz - bz * cy) - ay * (bx * cz - bz * cx) + az * (bx * cy - by * cx)) / 6
  }
  return Math.abs(v)
}

describe('体积守恒（Taubin 的意义）', () => {
  const specs: PrismSpec[] = [{ ring: square(0, 0, 10, 10), base: 0, top: 10 }]

  it('10×10×10 的块平滑后体积仍在 85% 以上', () => {
    const builds = buildAll(specs)
    const res = smoothOrebody(specs, builds, FRAME, { iterations: 3, subdivisions: 1 })
    const v0 = meshVolume(builds[0].positions, builds[0].indices)
    const v1 = meshVolume(res.blocks[0].positions, res.blocks[0].indices)
    expect(v0).toBeCloseTo(1000, 0)
    expect(v1 / v0).toBeGreaterThan(0.85)
    expect(v1 / v0).toBeLessThan(1.02)
  })

  it('同样迭代下，纯 Laplacian（μ=0）比 Taubin 缩得更多', () => {
    const builds = buildAll(specs)
    const v0 = meshVolume(builds[0].positions, builds[0].indices)

    const taubin = smoothOrebody(specs, builds, FRAME, { iterations: 4, mu: -0.53, subdivisions: 1 })
    const laplace = smoothOrebody(specs, builds, FRAME, { iterations: 4, mu: 0, subdivisions: 1 })

    const rT = meshVolume(taubin.blocks[0].positions, taubin.blocks[0].indices) / v0
    const rL = meshVolume(laplace.blocks[0].positions, laplace.blocks[0].indices) / v0
    // μ 步必须真的把收缩补回来，否则就是"每平滑一次矿体小一圈"
    expect(rT).toBeGreaterThan(rL)
  })
})

describe('台阶与跨块连接', () => {
  // 两块共边，高程完全错开（A 0~10，B 30~40）：典型的"台阶"
  const specs: PrismSpec[] = [
    { ring: square(0, 0, 10, 10), base: 0, top: 10 },
    { ring: square(10, 0, 20, 10), base: 30, top: 40 },
  ]

  it('竖直平滑打开时，接缝上会出现原始数据里不存在的高度（台阶被磨成斜坡）', () => {
    const builds = buildAll(specs)
    // 局部 y 是从各自底板起算的，比高度必须加上 base 换成绝对高程
    const raw = new Set<number>()
    for (let i = 0; i < builds.length; i++) {
      for (let v = 1; v < builds[i].positions.length; v += 3) {
        raw.add(Math.round((builds[i].positions[v] + specs[i].base) * 1000) / 1000)
      }
    }
    // 原始只有 0/10/30/40 四个绝对高程
    expect([...raw].sort((a, b) => a - b)).toEqual([0, 10, 30, 40])

    // 不细分：细分本身会造出中点（5/20/35），会把"平滑是否动了高程"搅浑
    const res = smoothOrebody(specs, builds, FRAME, { iterations: 4, subdivisions: 0, vertical: true })
    expect(res.seamEdges).toBeGreaterThan(0)
    expect(res.maxVerticalShift).toBeGreaterThan(0.5)

    const ys = new Set<number>()
    for (let i = 0; i < res.blocks.length; i++) {
      const blk = res.blocks[i]
      for (let v = 1; v < blk.positions.length; v += 3) {
        ys.add(Math.round((blk.positions[v] + specs[i].base) * 100) / 100)
      }
    }
    // 高度种类变多 = 台阶之间长出了中间高程 = 斜坡形成
    expect(ys.size).toBeGreaterThan(4)
    // 但整体范围不能跑偏：平滑会让上下边界各内缩几米（角点变圆），
    // 内缩超过原高度 15% 就说明被过度抹平了，那不是平滑是融化
    const lo = Math.min(...ys)
    const hi = Math.max(...ys)
    expect(lo).toBeGreaterThan(0)
    expect(lo).toBeLessThan(6)
    expect(hi).toBeGreaterThan(34)
    expect(hi).toBeLessThan(40.01)
  })

  it('关掉竖直平滑后，顶点的高程一个都不许动', () => {
    const builds = buildAll(specs)
    // 不细分：细分本身会造出中点（y=5），那是加密不是平滑，不能算"改了高程"
    const res = smoothOrebody(specs, builds, FRAME, { iterations: 4, subdivisions: 0, vertical: false })
    for (const blk of res.blocks) {
      for (let i = 1; i < blk.positions.length; i += 3) {
        const y = blk.positions[i]
        const ok = [0, 10].some((v) => Math.abs(y - v) < 1e-9)
        if (!ok) throw new Error(`局部 y=${y} 不该出现（只允许 0 或 10）`)
      }
    }
    expect(res.maxVerticalShift).toBe(0)
  })

  it('同高程的相邻块跨块合并顶点：不是各画各的', () => {
    const flat: PrismSpec[] = [
      { ring: square(0, 0, 10, 10), base: 0, top: 10 },
      { ring: square(10, 0, 20, 10), base: 0, top: 10 },
    ]
    const builds = buildAll(flat)
    // 不细分时，两块共 16 个局部顶点；共享边那 4 个应合并成 2 个 → 12
    const res = smoothOrebody(flat, builds, FRAME, { iterations: 0, subdivisions: 0 })
    expect(res.vertexCount).toBe(12)
  })

  it('高差悬殊时不把整块拽塌：位移受 maxVerticalShift 限制', () => {
    const builds = buildAll(specs)
    const res = smoothOrebody(specs, builds, FRAME, {
      iterations: 6,
      subdivisions: 1,
      maxVerticalShift: 3,
    })
    expect(res.maxVerticalShift).toBeLessThanOrEqual(3 + 1e-6)
  })
})

describe('细分与规模', () => {
  it('细分一次后三角形数 ×4', () => {
    const specs: PrismSpec[] = [{ ring: square(0, 0, 10, 10), base: 0, top: 10 }]
    const builds = buildAll(specs)
    const n0 = builds[0].indices.length / 3
    const res = smoothOrebody(specs, builds, FRAME, { iterations: 0, subdivisions: 1 })
    expect(res.triangleCount).toBe(n0 * 4)
  })

  it('subdivisions=0 时三角形数不变（只平滑，不加密）', () => {
    const specs: PrismSpec[] = [{ ring: square(0, 0, 10, 10), base: 0, top: 10 }]
    const builds = buildAll(specs)
    const n0 = builds[0].indices.length / 3
    const res = smoothOrebody(specs, builds, FRAME, { iterations: 2, subdivisions: 0 })
    expect(res.triangleCount).toBe(n0)
  })

  it('三角形数超过上限时自动不细分（防止大矿直接卡死浏览器）', () => {
    const specs: PrismSpec[] = [{ ring: square(0, 0, 10, 10), base: 0, top: 10 }]
    const builds = buildAll(specs)
    const n0 = builds[0].indices.length / 3
    const res = smoothOrebody(specs, builds, FRAME, { subdivisions: 2, maxTrianglesForSubdivision: 2 })
    expect(res.triangleCount).toBe(n0)
  })

  it('空输入返回空结果，不抛异常（展示页崩掉比不平滑严重得多）', () => {
    const res = smoothOrebody([], [], FRAME)
    expect(res.blocks).toHaveLength(0)
    expect(res.vertexCount).toBe(0)
  })

  it('32 块 × 细分一次 + 3 轮平滑在 200 ms 内（防止 O(n²) 回潮）', () => {
    const specs: PrismSpec[] = []
    for (let i = 0; i < 32; i++) {
      const x = (i % 8) * 12
      const y = Math.floor(i / 8) * 12
      specs.push({ ring: square(x, y, x + 10, y + 10), base: (i % 5) * 8, top: (i % 5) * 8 + 40 })
    }
    const builds = buildAll(specs)
    const t0 = performance.now()
    smoothOrebody(specs, builds, FRAME, { iterations: 3, subdivisions: 1 })
    const ms = performance.now() - t0
    expect(ms).toBeLessThan(200)
  })
})

describe('外轮廓', () => {
  it('平滑模式不输出逐块轮廓——连续皮上再按块画线，砖缝就回来了', () => {
    const specs: PrismSpec[] = [{ ring: square(0, 0, 10, 10), base: 0, top: 10 }]
    const builds = buildAll(specs)
    const res = smoothOrebody(specs, builds, FRAME, { iterations: 3, subdivisions: 1 })
    expect(res.blocks[0].outline).toHaveLength(0)
    // 但几何本身必须在（轮廓可以没有，面不能没有）
    expect(res.blocks[0].indices.length).toBeGreaterThan(0)
  })
})
