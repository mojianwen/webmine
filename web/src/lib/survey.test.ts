import { describe, expect, it } from 'vitest'
import {
  ARC_SEGMENTS,
  SECTION_WIDTH_MAX,
  haunchOffsetOf,
  checkArchKeyPoints,
  checkOffsetInput,
  fmt2,
  fmt3,
  fmtDist,
  frameSection,
  previewSection,
  type OffsetInput,
} from './survey'

/**
 * 断面预览与校验的纯函数测试（PG-60）。
 *
 * 期望值全部按几何手算，不从实现里跑一遍抄回来：
 *   - 矩形 2.4×2.4 → 面积 5.76、周长 9.6；
 *   - 半圆拱 B=2.4、全高 2.5 → h₁=1.3、面积 2.4×1.3 + π×2.4²/8 = 5.3819…
 *
 * 为什么这些要单独测：剖面示意图是 UI-69 的硬要求，图画错了比没图更糟——
 * 用户会照着错的图去核对现场数据，然后去改本来没错的那一项。
 */

function base(over: Partial<OffsetInput> = {}): OffsetInput {
  return {
    stationSeq: 1,
    stepDist: 10,
    leftDist: 1.2,
    rightDist: 1.2,
    upHeight: 1.4,
    downHeight: 1.0,
    sectionType: 'rect',
    ...over,
  }
}

describe('previewSection 矩形包络', () => {
  it('面积/周长/中心偏移按解析值算，点列闭合且从左下角起', () => {
    const p = previewSection(base())
    expect(p.error).toBeNull()
    // 2.4 × 2.4
    expect(p.width).toBeCloseTo(2.4, 9)
    expect(p.height).toBeCloseTo(2.4, 9)
    expect(p.area).toBeCloseTo(5.76, 9)
    expect(p.perimeter).toBeCloseTo(9.6, 9)
    // BR-35：中心偏移 = −下高（中线在底板以上 1 m）
    expect(p.centerOffset).toBeCloseTo(-1.0, 9)
    // 闭合点列 5 个点，首末相同，起点在左下 (-left, -down)
    expect(p.points).toHaveLength(5)
    expect(p.points[0]).toEqual([-1.2, -1.0])
    expect(p.points[4]).toEqual(p.points[0])
  })

  it('左右距不等时不抹成对称（偏帮巷道很常见）', () => {
    const p = previewSection(base({ leftDist: 1.5, rightDist: 0.9 }))
    expect(p.width).toBeCloseTo(2.4, 9)
    expect(p.area).toBeCloseTo(5.76, 9)
    expect(p.points[0][0]).toBeCloseTo(-1.5, 9)
    expect(p.points[1][0]).toBeCloseTo(0.9, 9)
  })
})

describe('previewSection 半圆拱', () => {
  it('直墙高由全高反推，面积按解析式', () => {
    // B = 2.4、全高 2.5 → h₁ = 2.5 − 1.2 = 1.3
    const p = previewSection(base({ sectionType: 'arc_arch', upHeight: 1.5, downHeight: 1.0 }))
    expect(p.error).toBeNull()
    const want = 2.4 * 1.3 + (Math.PI * 2.4 * 2.4) / 8
    expect(p.area).toBeCloseTo(want, 9)
    // 周长 = B + 2h₁ + πB/2
    expect(p.perimeter).toBeCloseTo(2.4 + 2 * 1.3 + (Math.PI * 2.4) / 2, 9)
    // 点数 = 3（左下/右下/右上墙脚）+ ARC_SEGMENTS（弧）+ 1（闭合）
    expect(p.points).toHaveLength(3 + ARC_SEGMENTS + 1)
    // 拱顶最高点 V = 上高（1.5）
    const topV = Math.max(...p.points.map(([, v]) => v))
    expect(topV).toBeCloseTo(1.5, 6)
  })

  it('全高小于净宽一半时报错，不给一个负拱高的图', () => {
    const p = previewSection(base({ sectionType: 'arc_arch', upHeight: 0.3, downHeight: 0.3 }))
    expect(p.error).toContain('小于净宽的一半')
    expect(p.points).toHaveLength(0)
  })
})

describe('previewSection 参数边界', () => {
  it('净宽超出 [1,12] 报错（ALG-20 算例 D：B=13 → 70009）', () => {
    const p = previewSection(base({ leftDist: 6.5, rightDist: 6.5 }))
    expect(p.error).toContain('超出允许范围')
  })

  it('尺寸为 0 或负时报错', () => {
    expect(previewSection(base({ leftDist: 0 })).error).toBeTruthy()
    expect(previewSection(base({ upHeight: -1 })).error).toBeTruthy()
  })
})

describe('frameSection 屏幕映射', () => {
  it('等比缩放并居中，Y 轴翻转（V 向上 → 屏幕 y 变小）', () => {
    const f = frameSection(
      [
        [-1.2, -1],
        [1.2, -1],
        [1.2, 1.4],
        [-1.2, 1.4],
        [-1.2, -1],
      ],
      { width: 320, height: 210, pad: 28 },
    )
    expect(f).not.toBeNull()
    // 可用区 264×154，V 跨度 2.4 → scale 受高度限制 = 154/2.4 ≈ 64.17
    expect(f!.scale).toBeCloseTo(154 / 2.4, 6)
    // 最高点（V=1.4）在屏幕上方，最低点（V=-1）在下方
    expect(f!.topY).toBeLessThan(f!.bottomY)
    // 图形水平居中：U=0 应在画布中线 160
    expect(f!.centerX).toBeCloseTo(160, 6)
    // 路径以 M 开头、Z 结尾
    expect(f!.path.startsWith('M')).toBe(true)
    expect(f!.path.endsWith('Z')).toBe(true)
  })

  it('空点列返回 null（调用方据此不画图）', () => {
    expect(frameSection([])).toBeNull()
  })

  it('退化形状（所有点重合）不会除零炸掉', () => {
    const f = frameSection([
      [0, 0],
      [0, 0],
      [0, 0],
    ])
    expect(f).not.toBeNull()
    expect(Number.isFinite(f!.scale)).toBe(true)
  })
})

describe('checkOffsetInput 本地预检', () => {
  it('合法输入返回 null', () => {
    expect(checkOffsetInput(base())).toBeNull()
  })

  it('站序必须从 1 开始的整数', () => {
    expect(checkOffsetInput(base({ stationSeq: 0 }))).toContain('站序')
    expect(checkOffsetInput(base({ stationSeq: 1.5 }))).toContain('站序')
  })

  it('四个尺寸都必须为正，负值点明"左右写反"', () => {
    expect(checkOffsetInput(base({ leftDist: -1.2 }))).toContain('左右写反')
    expect(checkOffsetInput(base({ upHeight: 0 }))).toContain('上高')
  })

  it('拱形左右距相差过大时提示改矩形', () => {
    const msg = checkOffsetInput(base({ sectionType: 'arc_arch', leftDist: 1.7, rightDist: 1.2 }))
    expect(msg).toContain('拱顶会偏离中线')
  })

  it('净宽超范围给出具体数值', () => {
    const msg = checkOffsetInput(base({ leftDist: 6.5, rightDist: 6.5 }))
    expect(msg).toContain('13.000')
  })
})

describe('格式化', () => {
  it('fmt3/fmt2 对 null 与非有限值给破折号', () => {
    expect(fmt3(null)).toBe('—')
    expect(fmt3(undefined)).toBe('—')
    expect(fmt3(Number.NaN)).toBe('—')
    expect(fmt2(null)).toBe('—')
  })

  it('fmtDist 整数补一位小数、小数保留三位', () => {
    expect(fmtDist(10)).toBe('10.0')
    expect(fmtDist(10.25)).toBe('10.250')
    expect(fmtDist(null)).toBe('—')
  })
})

describe('拱部实测点预检（API-140 的前置校验）', () => {
  it('拱顶 + 两侧拱腰的常规填法通过', () => {
    expect(
      checkArchKeyPoints(4, 1.5, [
        [-1, 2.4],
        [0, 2.8333],
        [1, 2.4],
      ]),
    ).toBeNull()
  })

  it('只给拱顶点也能过（形状交给服务端插值，但会给告警）', () => {
    expect(checkArchKeyPoints(4, 1.5, [[0, 2.8]])).toBeNull()
  })

  it('实测点超出半净宽时报错并指出是第几个', () => {
    const msg = checkArchKeyPoints(4, 1.5, [
      [0, 2.8],
      [2.5, 2.4],
    ])
    expect(msg).toContain('第 2 个')
    expect(msg).toContain('超出半净宽')
  })

  it('实测点不高于拱脚时报错（否则轮廓会穿到直墙里）', () => {
    const msg = checkArchKeyPoints(4, 1.5, [[1, 1.5]])
    expect(msg).toContain('不高于拱脚高程')
  })

  it('点数与净宽越界都拦下', () => {
    expect(checkArchKeyPoints(4, 1.5, [])).toContain('至少填 1 个')
    const many: Array<[number, number]> = Array.from({ length: 9 }, (_, i) => [i * 0.1, 2])
    expect(checkArchKeyPoints(4, 1.5, many)).toContain('最多 8 个')
    expect(checkArchKeyPoints(SECTION_WIDTH_MAX + 1, 1.5, [[0, 2]])).toContain('净宽需在')
  })

  it('拱腰参考位置是净宽的四分之一', () => {
    expect(haunchOffsetOf(4)).toBe(1)
    expect(haunchOffsetOf(3.2)).toBeCloseTo(0.8, 10)
  })
})
