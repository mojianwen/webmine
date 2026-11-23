import { describe, expect, it } from 'vitest'
import {
  changeFieldLabel,
  changeOpLabel,
  changeTableLabel,
  datasetTypeLabel,
  diffValueText,
  formatCollar,
  formatDepth,
  formatGrade,
  geoErrorHintOf,
  holeTypeLabel,
  mappingTableTypeLabel,
  trajectoryMethodLabel,
} from './geo'

describe('枚举标签', () => {
  it('孔别译成中文', () => {
    expect(holeTypeLabel('vertical')).toBe('直孔')
    expect(holeTypeLabel('inclined')).toBe('斜孔')
    expect(holeTypeLabel('bent')).toBe('bent') // 未知原样返回
  })

  it('数据集类型译成中文', () => {
    expect(datasetTypeLabel('drillhole')).toBe('钻孔库')
    expect(datasetTypeLabel('trench')).toBe('槽探')
  })

  it('轨迹方法译成中文', () => {
    expect(trajectoryMethodLabel('min_curvature')).toBe('最小曲率法')
    expect(trajectoryMethodLabel('linear')).toBe('直线法')
    expect(trajectoryMethodLabel('tangent')).toBe('正切法')
  })

  it('映射目标表译成中文', () => {
    expect(mappingTableTypeLabel('collar')).toBe('孔口表')
    expect(mappingTableTypeLabel('sample')).toBe('样品表')
  })
})

describe('错误码提示（40xxx 段）', () => {
  it('已知错误码给出下一步提示', () => {
    const dup = geoErrorHintOf(40001)
    expect(dup?.title).toBe('钻孔号重复')

    const overHole = geoErrorHintOf(40003)
    expect(overHole?.hint).toContain('孔深')

    // 映射缺列应引导去补映射
    const mapNoCol = geoErrorHintOf(40007)
    expect(mapNoCol?.jumpTo).toBe('geo-hole-mapping')
  })

  it('版本锁定与回滚目标非法有明确指引', () => {
    expect(geoErrorHintOf(40005)?.title).toBe('版本已锁定')
    expect(geoErrorHintOf(40005)?.jumpTo).toBe('geo-versions')
    expect(geoErrorHintOf(40031)?.title).toBe('回滚目标非法')
  })

  it('未知错误码返回 undefined', () => {
    expect(geoErrorHintOf(99999)).toBeUndefined()
    expect(geoErrorHintOf(0)).toBeUndefined()
    expect(geoErrorHintOf(-1)).toBeUndefined()
  })
})

describe('数值与坐标格式化', () => {
  it('深度 2 位小数 + 单位', () => {
    expect(formatDepth(100)).toBe('100.00 m')
    expect(formatDepth(null)).toBe('—')
  })

  it('孔口坐标一句话', () => {
    expect(formatCollar({ e: 452000, n: 3000000, z: 100 })).toBe(
      'E 452000.000 · N 3000000.000 · Z 100.000',
    )
    expect(formatCollar(null)).toBe('—')
  })

  it('品位空值显式标未检', () => {
    expect(formatGrade(3.5)).toBe('3.5')
    expect(formatGrade(null)).toBe('未检')
    expect(formatGrade(undefined)).toBe('未检')
  })
})

describe('版本差异展示', () => {
  it('操作与表名译成中文，未知原样返回', () => {
    expect(changeOpLabel('insert')).toBe('新增')
    expect(changeOpLabel('update')).toBe('修改')
    expect(changeOpLabel('delete')).toBe('删除')
    expect(changeTableLabel('geo_sample_grade')).toBe('品位')
    expect(changeTableLabel('geo_unknown')).toBe('geo_unknown')
    expect(changeFieldLabel('depth_max')).toBe('孔深')
  })

  it('null 与空串必须能区分', () => {
    expect(diffValueText(null)).toBe('（空）')
    expect(diffValueText(undefined)).toBe('（空）')
    expect(diffValueText('')).toBe('（空串）')
    expect(diffValueText('6.400000')).toBe('6.400000')
    expect(diffValueText(0)).toBe('0')
    expect(diffValueText({ e: 1 })).toBe('{"e":1}')
  })
})
