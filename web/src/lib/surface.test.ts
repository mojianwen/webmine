import { describe, expect, it } from 'vitest'
import {
  buildLayerDsl,
  checkLayerDsl,
  fmtDecimal,
  fmtPct,
  fmtVolume,
  layerPreview,
  MAX_LAYER_COUNT,
  numOf,
  suggestLayerSegment,
  trimNum,
} from './surface'

/**
 * 分层表达式本地预检的边界。
 *
 * 这些用例的取值原则：全部对着**后端 pkg/calc/layerdsl.go 的语义**写，
 * 不用"跑一遍看输出"反推期望值——那等于用实现验证实现。
 * 例如 1100 20 1200 必须是 6 个层界 / 5 层，这是算术事实，不是程序行为。
 */
describe('checkLayerDsl 本地预检', () => {
  it('等步距展开：1100 20 1200 = 6 个层界 / 5 层', () => {
    const r = checkLayerDsl('1100 20 1200 ; sum(net_volume)')
    expect(r.error).toBeUndefined()
    expect(r.spec?.levels).toEqual([1100, 1120, 1140, 1160, 1180, 1200])
    expect(r.spec?.levels).toHaveLength(6)
    expect(r.spec?.field).toBe('net_volume')
  })

  it('不能整除时补终点，最后一层短于步距', () => {
    // 1100 + 30*2 = 1160，再 +30 = 1190 > 1180，所以末尾补 1180
    const r = checkLayerDsl('1100 30 1180')
    expect(r.spec?.levels).toEqual([1100, 1130, 1160, 1180])
    expect(r.spec?.field).toBe('net_volume') // 未写 sum 时默认净方量
  })

  it('允许 layer 前缀与连续多段写法（不写分号）', () => {
    const r = checkLayerDsl('layer 1100 20 1160 1200 50 1300')
    expect(r.error).toBeUndefined()
    expect(r.spec?.levels).toEqual([1100, 1120, 1140, 1160, 1200, 1250, 1300])
  })

  it('注释与换行等价于空白（# 到行尾）', () => {
    const r = checkLayerDsl('# 按中段分层\n1100 20 1140 ; sum(clip_volume)')
    expect(r.spec?.levels).toEqual([1100, 1120, 1140])
    expect(r.spec?.field).toBe('clip_volume')
  })

  it('步距为 0 必须报错（否则 while 死循环）', () => {
    expect(checkLayerDsl('1100 0 1200').error).toContain('步距')
  })

  it('终点不大于起点必须报错', () => {
    expect(checkLayerDsl('1200 20 1100').error).toContain('终点')
    expect(checkLayerDsl('1100 20 1100').error).toContain('终点')
  })

  it('区间重叠必须报错，相邻相接不算重叠', () => {
    expect(checkLayerDsl('1100 20 1200 ; 1150 20 1250').error).toContain('重叠')
    expect(checkLayerDsl('1100 20 1200 ; 1200 20 1300').error).toBeUndefined()
  })

  it('sum 放在层界之前必须报错，重复 sum 也要报错', () => {
    expect(checkLayerDsl('sum(net_volume) ; 1100 20 1200').error).toContain('sum')
    expect(checkLayerDsl('1100 20 1200 ; sum(net_volume) ; sum(clip_volume)').error).toContain('sum')
  })

  it('聚合字段必须在白名单内', () => {
    expect(checkLayerDsl('1100 20 1200 ; sum(tonnage)').error).toContain('未知聚合字段')
  })

  it('长度上限 255（跟落库 varchar(255) 走）', () => {
    const long = '1100 20 1200 ; sum(net_volume) ' + '#'.repeat(300)
    expect(checkLayerDsl(long).error).toContain('过长')
  })

  it(`层数上限 ${MAX_LAYER_COUNT}：0 0.1 100 会展开 1000 层，必须拦下`, () => {
    const err = checkLayerDsl('0 0.1 100').error ?? ''
    expect(err).toContain(String(MAX_LAYER_COUNT))
  })

  it('空表达式与纯注释要报错，不能静默当成"不分层"', () => {
    expect(checkLayerDsl('').error).toBeTruthy()
    expect(checkLayerDsl('   # 只有注释  ').error).toBeTruthy()
  })

  it('三个数字成组的约束：1100 20 会被判成缺数字', () => {
    expect(checkLayerDsl('1100 20').error).toContain('三个数字')
  })
})

describe('buildLayerDsl / trimNum', () => {
  it('拼出的表达式能被自己的预检通过（闭环）', () => {
    const dsl = buildLayerDsl({ from: 1100, step: 25, to: 1200 }, 'fill_volume')
    expect(dsl).toBe('1100 25 1200 ; sum(fill_volume)')
    const r = checkLayerDsl(dsl)
    expect(r.error).toBeUndefined()
    expect(r.spec?.levels).toEqual([1100, 1125, 1150, 1175, 1200])
    expect(r.spec?.field).toBe('fill_volume')
  })

  it('trimNum 去掉多余的 0，但保留有效小数', () => {
    expect(trimNum(1100)).toBe('1100')
    expect(trimNum(20.0)).toBe('20')
    expect(trimNum(12.5)).toBe('12.5')
    expect(trimNum(0.125)).toBe('0.125')
    expect(trimNum(NaN)).toBe('0')
  })
})

describe('layerPreview', () => {
  it('n 个层界给出 n-1 层，层厚等于相邻界之差', () => {
    const rows = layerPreview([1100, 1120, 1140])
    expect(rows).toHaveLength(2)
    expect(rows[0]).toEqual({ seq: 1, from: 1100, to: 1120, thickness: 20 })
    expect(rows[1]).toEqual({ seq: 2, from: 1120, to: 1140, thickness: 20 })
  })

  it('不足两个层界时没有层', () => {
    expect(layerPreview([1100])).toEqual([])
    expect(layerPreview([])).toEqual([])
  })
})

describe('suggestLayerSegment', () => {
  it('按高程跨度给出 5 m 倍数步距，并把首尾各外扩一个 5 m', () => {
    const seg = suggestLayerSegment(1102, 1248)
    expect(seg).not.toBeNull()
    expect(seg!.from % 5).toBe(0)
    expect(seg!.to % 5).toBe(0)
    expect(seg!.step % 5).toBe(0)
    expect(seg!.from).toBeLessThan(1102)
    expect(seg!.to).toBeGreaterThan(1248)
  })

  it('跨度极小也至少 5 m 一层（不能切成上千层）', () => {
    const seg = suggestLayerSegment(1100, 1103)
    expect(seg!.step).toBeGreaterThanOrEqual(5)
  })

  it('非法输入返回 null 而不是造一个假区间', () => {
    expect(suggestLayerSegment(null, 1200)).toBeNull()
    expect(suggestLayerSegment(1300, 1200)).toBeNull()
    expect(suggestLayerSegment(NaN, 1200)).toBeNull()
  })
})

describe('数值格式化', () => {
  it('numOf：字符串、数字、空值三种入口的语义', () => {
    expect(numOf('2450000.000000')).toBe(2450000)
    expect(numOf(12.5)).toBe(12.5)
    expect(numOf('')).toBeNull()
    expect(numOf(null)).toBeNull()
    expect(numOf('abc')).toBeNull()
    expect(numOf(NaN)).toBeNull()
  })

  it('fmtDecimal 保留位数，空值给「—」而不是 0', () => {
    expect(fmtDecimal('1004.68', 2)).toBe('1,004.68')
    expect(fmtDecimal(null)).toBe('—')
    expect(fmtDecimal(undefined)).toBe('—')
  })

  it('fmtVolume 只加千分位、不做万进位（单位恒为 m³）', () => {
    expect(fmtVolume('2450000.000000')).toBe('2,450,000.00')
    expect(fmtVolume('356.5')).toBe('356.500')
    expect(fmtVolume(null)).toBe('—')
    // 守住"不换算成万"这条：若有人把 2450000 → 245.00 再配「万 m³」，
    // 这一列就跟其它列差 1 万倍。数值本身必须仍是米³。
    expect(fmtVolume('10000')).toBe('10,000.00')
    expect(fmtVolume('9999')).toBe('9,999.000')
  })

  it('fmtPct：0.0674 表示 0.0674%（不是 6.74%）', () => {
    expect(fmtPct(0.0674)).toBe('0.0674%')
    expect(fmtPct(null)).toBe('—')
  })
})
