import { describe, expect, it } from 'vitest'
import {
  buildBands,
  depthTicks,
  depthToT,
  fmt,
  gradeRange,
  trajectoryStats,
  type SampleRow,
} from './trajectory'

const S = (sampleNo: string, from: number, to: number, grade: number | null): SampleRow => ({
  sampleNo,
  depthFrom: from,
  depthTo: to,
  grade,
})

describe('depthToT（深度 → 曲线参数）', () => {
  it('孔口是 0、孔底是 1', () => {
    expect(depthToT(0, 250)).toBe(0)
    expect(depthToT(250, 250)).toBe(1)
    expect(depthToT(62.5, 250)).toBeCloseTo(0.25, 9)
  })

  it('孔深为 0 或负数时返回 0，不产生除零 NaN', () => {
    expect(depthToT(10, 0)).toBe(0)
    expect(depthToT(10, -5)).toBe(0)
  })

  it('越界深度被夹紧（脏数据不会把色带画到轨迹外面）', () => {
    expect(depthToT(-10, 250)).toBe(0)
    expect(depthToT(9999, 250)).toBe(1)
  })
})

describe('buildBands（样品 → 色带）', () => {
  const rows = [S('H1-3', 20, 30, 2.4), S('H1-1', 0, 10, 0.3), S('H1-2', 10, 20, 1.8)]

  it('按起点排序（后端顺序不可依赖）', () => {
    expect(buildBands(rows, 100).map((b) => b.sampleNo)).toEqual(['H1-1', 'H1-2', 'H1-3'])
  })

  it('from/to 是归一化参数，与深度成比例', () => {
    const [first] = buildBands([S('a', 0, 25, 1)], 100)
    expect(first.from).toBe(0)
    expect(first.to).toBeCloseTo(0.25, 9)
  })

  it('反向区间与零长区间被剔除，不报错（脏数据交给 M2 体检）', () => {
    const dirty = [S('ok', 0, 10, 1), S('rev', 30, 20, 1), S('zero', 40, 40, 1)]
    expect(buildBands(dirty, 100).map((b) => b.sampleNo)).toEqual(['ok'])
  })

  it('整段超出孔深的样品被剔除（夹紧后 from==to）', () => {
    expect(buildBands([S('deep', 120, 130, 1)], 100)).toHaveLength(0)
  })

  it('cutoff 判定矿体：达到边界算矿，未达算废石', () => {
    const bands = buildBands([S('a', 0, 10, 1.5), S('b', 10, 20, 1.49)], 100, 1.5)
    expect(bands.map((b) => b.waste)).toEqual([false, true])
  })

  it('cutoff<=0 时"有无品位"决定矿/废，不按数值大小判', () => {
    const bands = buildBands([S('a', 0, 10, 0.01), S('b', 10, 20, null)], 100, 0)
    expect(bands.map((b) => b.waste)).toEqual([false, true])
  })

  it('品位为 null 一律算废石，不猜值', () => {
    expect(buildBands([S('a', 0, 10, null)], 100, 1)[0].waste).toBe(true)
  })

  it('空输入返回空数组', () => {
    expect(buildBands([], 100)).toEqual([])
  })
})

describe('gradeRange（品位统计）', () => {
  it('平均品位按长度加权（Σ LᵢCᵢ / ΣLᵢ），不是算术平均', () => {
    // 长 10 m 的 0.5 + 长 2 m 的 3.0：算术平均 1.75，加权 0.9167
    const r = gradeRange([S('a', 0, 10, 0.5), S('b', 10, 12, 3.0)])
    expect(r.weightedAvg).toBeCloseTo((0.5 * 10 + 3.0 * 2) / 12, 9)
    expect(r.weightedAvg).toBeCloseTo(0.9167, 4)
    expect(r.min).toBe(0.5)
    expect(r.max).toBe(3.0)
    expect(r.count).toBe(2)
  })

  it('null 品位不参与统计（当 0 会把均值拉低）', () => {
    const r = gradeRange([S('a', 0, 10, 2), S('b', 10, 20, null)])
    expect(r.weightedAvg).toBeCloseTo(2, 9)
    expect(r.count).toBe(1)
    expect(r.min).toBe(2)
  })

  it('空输入 / 全部为 null 时返回全 0，不返回 Infinity', () => {
    expect(gradeRange([])).toEqual({ min: 0, max: 0, weightedAvg: 0, count: 0 })
    expect(gradeRange([S('a', 0, 10, null)]).weightedAvg).toBe(0)
  })

  it('全部零长样品时不出 NaN（无有效长度则贡献为 0，交给体检报脏数据）', () => {
    const r = gradeRange([S('a', 5, 5, 1), S('b', 8, 8, 3)])
    expect(Number.isFinite(r.weightedAvg)).toBe(true)
    expect(r.weightedAvg).toBe(0)
    expect(r.count).toBe(2)
  })
})

describe('trajectoryStats（轨迹统计）', () => {
  it('0 点 / 1 点时全部为 0', () => {
    const zero = { length: 0, maxDeviation: 0, endDeviation: 0, endDrop: 0 }
    expect(trajectoryStats([])).toEqual(zero)
    expect(trajectoryStats([{ e: 0, n: 0, z: 0 }])).toEqual(zero)
  })

  it('垂直孔：长度=孔深、水平偏移=0、落差=孔深', () => {
    const s = trajectoryStats([
      { e: 500000, n: 3200000, z: 1200 },
      { e: 500000, n: 3200000, z: 1150 },
      { e: 500000, n: 3200000, z: 1100 },
    ])
    expect(s.length).toBeCloseTo(100, 9)
    expect(s.maxDeviation).toBeCloseTo(0, 9)
    expect(s.endDeviation).toBeCloseTo(0, 9)
    expect(s.endDrop).toBeCloseTo(100, 9)
  })

  it('斜孔：长度是三维折线长，偏移按水平距离算', () => {
    const s = trajectoryStats([
      { e: 0, n: 0, z: 100 },
      { e: 30, n: 40, z: 0 },
    ])
    // 水平 50 m、垂直 100 m → 三维长 √(50²+100²)
    expect(s.length).toBeCloseTo(Math.hypot(30, 40, 100), 9)
    expect(s.endDeviation).toBeCloseTo(50, 9)
    expect(s.endDrop).toBeCloseTo(100, 9)
  })

  it('maxDeviation 取全程最远点，不是只看孔底（中途甩出去再回来也能发现）', () => {
    const s = trajectoryStats([
      { e: 0, n: 0, z: 100 },
      { e: 80, n: 0, z: 50 },
      { e: 10, n: 0, z: 0 },
    ])
    expect(s.maxDeviation).toBeCloseTo(80, 9)
    expect(s.endDeviation).toBeCloseTo(10, 9)
  })

  it('孔底高于孔口时 endDrop 为负（不硬写成正数）', () => {
    const s = trajectoryStats([
      { e: 0, n: 0, z: 0 },
      { e: 0, n: 0, z: 12 },
    ])
    expect(s.endDrop).toBeCloseTo(-12, 9)
  })
})

describe('depthTicks（深度刻度）', () => {
  it('按孔深自动选档：浅孔 20、中孔 50、深孔 100', () => {
    expect(depthTicks(100)).toEqual([0, 20, 40, 60, 80, 100])
    expect(depthTicks(250)).toEqual([0, 50, 100, 150, 200, 250])
    expect(depthTicks(800)).toEqual([0, 100, 200, 300, 400, 500, 600, 700, 800])
  })

  it('末段不足 1/4 档距时不补一个挤在一起的刻度', () => {
    // 84 用 20 档：0/20/40/60/80，剩 4 m 不足 5 m，不再补 84
    expect(depthTicks(84)).toEqual([0, 20, 40, 60, 80])
  })

  it('可以显式指定档距', () => {
    expect(depthTicks(100, 25)).toEqual([0, 25, 50, 75, 100])
  })

  it('孔深非法时返回空数组（不要拿 [0] 去画一个悬空的环）', () => {
    expect(depthTicks(0)).toEqual([])
    expect(depthTicks(-30)).toEqual([])
    expect(depthTicks(Number.NaN)).toEqual([])
  })
})

describe('fmt', () => {
  it('默认两位小数', () => {
    expect(fmt(1.23456)).toBe('1.23')
    expect(fmt(2)).toBe('2.00')
  })

  it('可指定小数位', () => {
    expect(fmt(1.23456, 3)).toBe('1.235')
    expect(fmt(1.6, 0)).toBe('2')
  })

  it('非法值统一显示破折号（前端不显示 NaN 给客户看）', () => {
    expect(fmt(Number.NaN)).toBe('—')
    expect(fmt(Number.POSITIVE_INFINITY)).toBe('—')
  })
})
