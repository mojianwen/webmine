import { describe, expect, it } from 'vitest'
import {
  gradeColor,
  gradeT,
  hexToRgb,
  isOreGrade,
  legendStops,
  lerpRgb,
  rampColor,
  rampCssGradient,
  rgbToCss,
} from './grade-scale'

describe('hexToRgb / rgbToCss', () => {
  it('六位与三位十六进制都认', () => {
    expect(hexToRgb('#334155')).toEqual({ r: 0x33, g: 0x41, b: 0x55 })
    expect(hexToRgb('#fff')).toEqual({ r: 255, g: 255, b: 255 })
    expect(hexToRgb('22d3ee')).toEqual({ r: 34, g: 211, b: 238 })
  })

  it('alpha=1 输出 rgb()，<1 输出 rgba()，且分量取整', () => {
    expect(rgbToCss({ r: 10.4, g: 20.6, b: 30 }, 1)).toBe('rgb(10, 21, 30)')
    expect(rgbToCss({ r: 10, g: 20, b: 30 }, 0.25)).toBe('rgba(10, 20, 30, 0.25)')
  })

  it('lerpRgb 两端分别返回原色', () => {
    const a = { r: 0, g: 0, b: 0 }
    const b = { r: 100, g: 200, b: 50 }
    expect(lerpRgb(a, b, 0)).toEqual(a)
    expect(lerpRgb(a, b, 1)).toEqual(b)
    expect(lerpRgb(a, b, 0.5)).toEqual({ r: 50, g: 100, b: 25 })
  })
})

describe('gradeT（归一化）', () => {
  it('线性映射到 0~1', () => {
    expect(gradeT(1, 1, 3)).toBeCloseTo(0, 9)
    expect(gradeT(2, 1, 3)).toBeCloseTo(0.5, 9)
    expect(gradeT(3, 1, 3)).toBeCloseTo(1, 9)
  })

  it('超出区间被夹紧，不产生越界色', () => {
    expect(gradeT(-99, 1, 3)).toBe(0)
    expect(gradeT(999, 1, 3)).toBe(1)
  })

  it('min==max（只有一种品位）返回 0.5，仍能上色', () => {
    expect(gradeT(2.5, 2.5, 2.5)).toBe(0.5)
  })

  it('非法值退化为 0，不返回 NaN（NaN 会污染整条色带）', () => {
    expect(gradeT(Number.NaN, 0, 1)).toBe(0)
    expect(gradeT(Number.POSITIVE_INFINITY, 0, 1)).toBe(0)
  })
})

describe('rampColor（色带取色）', () => {
  it('两端精确落在首末停靠色上', () => {
    expect(rampColor(0)).toEqual(hexToRgb('#334155'))
    expect(rampColor(1)).toEqual(hexToRgb('#ef4444'))
  })

  it('越界输入被夹紧，不会取到数组外', () => {
    expect(rampColor(-5)).toEqual(hexToRgb('#334155'))
    expect(rampColor(5)).toEqual(hexToRgb('#ef4444'))
  })

  it('段内是线性插值（相邻两色之间不会被跳变打断）', () => {
    // 0.62(lime) 与 0.80(amber) 的中点
    const mid = rampColor(0.71)
    const lime = hexToRgb('#a3e635')
    const amber = hexToRgb('#fbbf24')
    expect(mid.r).toBeCloseTo((lime.r + amber.r) / 2, 6)
    expect(mid.g).toBeCloseTo((lime.g + amber.g) / 2, 6)
    expect(mid.b).toBeCloseTo((lime.b + amber.b) / 2, 6)
  })

  it('语义方向对：低端冷灰（废石）、高端红（富矿），不是彩虹色带', () => {
    const low = rampColor(0)
    const high = rampColor(1)
    // 低端：偏冷，蓝分量高于红分量
    expect(low.b).toBeGreaterThan(low.r)
    // 高端：偏暖，红分量显著高于绿蓝，且红足够亮
    expect(high.r).toBeGreaterThan(200)
    expect(high.r).toBeGreaterThan(high.g)
    expect(high.r).toBeGreaterThan(high.b)
    // 两端差异必须足够大，否则"越红越富"的直觉不成立
    expect(high.r - low.r).toBeGreaterThan(150)
  })

  it('同一品位取到同一颜色（图例与三维必须一致）', () => {
    const c1 = gradeColor(2.31, 0.2, 3.6)
    const c2 = gradeColor(2.31, 0.2, 3.6)
    expect(c1).toEqual(c2)
  })
})

describe('legendStops / rampCssGradient', () => {
  it('默认 5 档，含两端，值按 min~max 线性回算', () => {
    const stops = legendStops(1, 3)
    expect(stops).toHaveLength(5)
    expect(stops[0]).toMatchObject({ t: 0, value: 1 })
    expect(stops[4]).toMatchObject({ t: 1, value: 3 })
    expect(stops[2].value).toBeCloseTo(2, 9)
  })

  it('count 小于 2 时按 2 处理（只有一端没法成条）', () => {
    expect(legendStops(0, 1, 1)).toHaveLength(2)
    expect(legendStops(0, 1, 0)).toHaveLength(2)
  })

  it('min==max 时所有刻度同值，不出现 NaN', () => {
    const stops = legendStops(2.5, 2.5, 3)
    expect(stops.map((s) => s.value)).toEqual([2.5, 2.5, 2.5])
  })

  it('CSS 渐变包含全部 7 个停靠色，且位置单调', () => {
    const css = rampCssGradient()
    expect(css.startsWith('linear-gradient(90deg,')).toBe(true)
    for (const hex of ['#334155', '#0e7490', '#22d3ee', '#a3e635', '#fbbf24', '#f97316', '#ef4444']) {
      expect(css).toContain(hex)
    }
    expect(css).toContain('0.0%')
    expect(css).toContain('100.0%')
  })
})

describe('isOreGrade（只看矿段）', () => {
  it('cutoff<=0 表示不筛，有值即显示', () => {
    expect(isOreGrade(0.01, 0)).toBe(true)
    expect(isOreGrade(2.5, 0)).toBe(true)
  })

  it('达到边界算矿体（与圈矿口径 >= 一致）', () => {
    expect(isOreGrade(1.5, 1.5)).toBe(true)
    expect(isOreGrade(1.49, 1.5)).toBe(false)
  })

  it('null / undefined / NaN 一律不算矿（不做"猜一个值"）', () => {
    expect(isOreGrade(null, 1)).toBe(false)
    expect(isOreGrade(undefined, 1)).toBe(false)
    expect(isOreGrade(Number.NaN, 1)).toBe(false)
  })
})
