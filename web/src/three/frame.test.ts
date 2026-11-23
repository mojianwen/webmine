import { describe, expect, it } from 'vitest'
import { findOutliers, makeFrame, type WorldPoint } from './frame'

const P = (e: number, n: number, z: number): WorldPoint => ({ e, n, z })

describe('makeFrame（坐标归一）', () => {
  it('原点取第一个点，且该点映射到场景原点', () => {
    const f = makeFrame([P(500123.45, 3200456.78, 1250.5)])
    expect(f.origin).toEqual({ e: 500123.45, n: 3200456.78, z: 1250.5 })
    const s = f.toScene(f.origin)
    expect(s.x).toBeCloseTo(0, 12)
    expect(s.y).toBeCloseTo(0, 12)
    expect(s.z).toBeCloseTo(0, 12)
  })

  it('轴向约定：x=E 为右、y=Z 为上、z=-N（北在屏幕里侧）', () => {
    const f = makeFrame([P(0, 0, 0)])
    // 东 10 m → 只有 x 变（用 closeTo 规避 -0 与 +0 的比较歧义）
    const east = f.toScene(P(10, 0, 0))
    expect(east.x).toBeCloseTo(10, 9)
    expect(east.y).toBeCloseTo(0, 9)
    expect(east.z).toBeCloseTo(0, 9)
    // 高程 +10 m → 只有 y 变
    const up = f.toScene(P(0, 0, 10))
    expect(up.x).toBeCloseTo(0, 9)
    expect(up.y).toBeCloseTo(10, 9)
    expect(up.z).toBeCloseTo(0, 9)
    // 北 +10 m → z 减小（three 里 -Z 是"远方"，这样俯视就是上北下南）
    expect(f.toScene(P(0, 10, 0)).z).toBeCloseTo(-10, 9)
  })

  it('toWorld 是 toScene 的严格逆运算（回写后端必须无误差）', () => {
    const f = makeFrame([P(500000, 3200000, 1200)])
    const cases = [
      P(500000, 3200000, 1200),
      P(500431.27, 3200876.91, 1187.33),
      P(499120.5, 3199210.25, 1350.75),
    ]
    for (const w of cases) {
      const back = f.toWorld(f.toScene(w))
      expect(back.e).toBeCloseTo(w.e, 9)
      expect(back.n).toBeCloseTo(w.n, 9)
      expect(back.z).toBeCloseTo(w.z, 9)
    }
  })

  it('归一后量级落在 float32 安全区（这是加这层换算的唯一原因）', () => {
    const f = makeFrame([P(500000, 3200000, 1200)])
    // 相邻两点的 5 cm 差，归一前在 float32 里会被抹平；归一后必须还能分辨
    const a = f.toScene(P(500010.0, 3200020.0, 1180.0))
    const b = f.toScene(P(500010.05, 3200020.0, 1180.0))
    expect(Math.abs(b.x - a.x)).toBeCloseTo(0.05, 6)
    expect(Math.abs(a.x)).toBeLessThan(1e4)
  })

  it('空数组不抛错，原点退化为 0', () => {
    const f = makeFrame([])
    expect(f.origin).toEqual({ e: 0, n: 0, z: 0 })
    expect(f.toScene(P(1, 2, 3))).toEqual({ x: 1, y: 3, z: -2 })
    expect(f.boundsOf([])).toBeNull()
  })

  it('boundsOf 返回场景坐标包围盒，min/max 不被顺序影响', () => {
    const f = makeFrame([P(0, 0, 0)])
    const box = f.boundsOf([P(10, 20, -5), P(-3, 4, 100), P(0, 0, 0)])!
    expect(box).not.toBeNull()
    expect(box.min.x).toBeCloseTo(-3, 9)
    expect(box.min.y).toBeCloseTo(-5, 9)
    expect(box.min.z).toBeCloseTo(-20, 9)
    expect(box.max.x).toBeCloseTo(10, 9)
    expect(box.max.y).toBeCloseTo(100, 9)
    expect(box.max.z).toBeCloseTo(0, 9)
  })

  it('单点时包围盒零体积（相机自适应不能出现 NaN）', () => {
    const f = makeFrame([P(500, 600, 700)])
    const box = f.boundsOf([P(500, 600, 700)])!
    expect(box.max.x - box.min.x).toBe(0)
    expect(box.max.y - box.min.y).toBe(0)
    expect(box.max.z - box.min.z).toBe(0)
  })
})

describe('findOutliers（离群点过滤）', () => {
  const cluster = (): WorldPoint[] => {
    const out: WorldPoint[] = []
    for (let i = 0; i < 9; i++) out.push(P(500000 + i * 120, 3200000 + i * 90, 1200))
    return out
  }

  it('2 个点以内直接全留（样本不足，判不了离群）', () => {
    const pts = [P(0, 0, 0), P(48000, 0, 0)]
    expect(findOutliers(pts)).toEqual({ kept: pts, dropped: [] })
  })

  it('把 48 km 外的残留孔判为离群，主体全部保留', () => {
    const pts = [...cluster(), P(452000, 3200000, 1200)]
    const { kept, dropped } = findOutliers(pts)
    expect(dropped).toHaveLength(1)
    expect(dropped[0].e).toBe(452000)
    expect(kept).toHaveLength(9)
  })

  it('正常千米级矿区不会被误杀', () => {
    const pts = [
      P(500000, 3200000, 1200),
      P(503500, 3200000, 1200),
      P(500000, 3203500, 1200),
      P(502000, 3202000, 1200),
    ]
    expect(findOutliers(pts).dropped).toHaveLength(0)
  })

  it('不修改入参（纯函数，调用方可能还要用原始坐标）', () => {
    const pts = [...cluster(), P(452000, 3200000, 1200)]
    const snapshot = JSON.stringify(pts)
    findOutliers(pts)
    expect(JSON.stringify(pts)).toBe(snapshot)
  })
})
