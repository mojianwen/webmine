import { describe, expect, it } from 'vitest'
import { dropClosingPoint, isSelfIntersecting, parseWKT, signedArea } from './wkt'

describe('parseWKT', () => {
  it('解析后端真实的断面位置线（三维，Z 恒 0）', () => {
    const wkt = 'LINESTRING(500000 3200000 0,500300 3200000 0)'
    expect(parseWKT(wkt)).toEqual([
      [500000, 3200000],
      [500300, 3200000],
    ])
  })

  it('解析轮廓：第三位是占位 0，高程取第二位 V', () => {
    const wkt = 'POLYGON((0 0 0, 10 0 0, 12 6 0, 0 6 0, 0 0 0))'
    expect(parseWKT(wkt)).toEqual([
      [0, 0],
      [10, 0],
      [12, 6],
      [0, 6],
      [0, 0],
    ])
  })

  it('多边形有多层括号时只取外环（内环忽略，不混成一条自交折线）', () => {
    expect(parseWKT('POLYGON((0 0,10 0,10 10,0 0),(2 2,4 2,4 4,2 2))')).toEqual([
      [0, 0],
      [10, 0],
      [10, 10],
      [0, 0],
    ])
  })

  it('容忍 SRID 前缀与紧凑写法（无空格逗号）', () => {
    expect(parseWKT('SRID=0;LINESTRING(1 2,3 4)')).toEqual([
      [1, 2],
      [3, 4],
    ])
  })

  it('容忍科学计数法与负数', () => {
    expect(parseWKT('LINESTRING(-1.5e2 2.5,0 -3.25)')).toEqual([
      [-150, 2.5],
      [0, -3.25],
    ])
  })

  it('空串 / 非法串返回 []，不抛错', () => {
    expect(parseWKT('')).toEqual([])
    expect(parseWKT('POINT(1)')).toEqual([])
    expect(parseWKT('LINESTRING()')).toEqual([])
    expect(parseWKT('garbage')).toEqual([])
  })
})

describe('dropClosingPoint', () => {
  it('去掉与首点重复的尾点', () => {
    expect(dropClosingPoint([[0, 0], [1, 0], [1, 1], [0, 0]])).toEqual([
      [0, 0],
      [1, 0],
      [1, 1],
    ])
  })

  it('未闭合时原样返回', () => {
    expect(dropClosingPoint([[0, 0], [1, 0], [1, 1]])).toHaveLength(3)
  })

  it('两个点 / 空数组不越界', () => {
    expect(dropClosingPoint([])).toEqual([])
    expect(dropClosingPoint([[0, 0]])).toEqual([[0, 0]])
  })
})

describe('signedArea', () => {
  it('逆时针为正、顺时针为负，绝对值是真实面积', () => {
    const ccw: [number, number][] = [[0, 0], [10, 0], [10, 10], [0, 10]]
    expect(signedArea(ccw)).toBeCloseTo(100, 9)
    expect(signedArea([...ccw].reverse())).toBeCloseTo(-100, 9)
  })

  it('凹多边形（L 形）也按真实面积算，不是凸包', () => {
    // L 形：10×10 方形挖掉右上 5×5 → 75
    const lShape: [number, number][] = [[0, 0], [10, 0], [10, 5], [5, 5], [5, 10], [0, 10]]
    expect(signedArea(lShape)).toBeCloseTo(75, 9)
  })

  it('少于 3 点返回 0', () => {
    expect(signedArea([])).toBe(0)
    expect(signedArea([[0, 0], [1, 1]])).toBe(0)
  })
})

describe('isSelfIntersecting', () => {
  it('正常矩形/凹形不算自交', () => {
    expect(isSelfIntersecting([[0, 0], [10, 0], [10, 10], [0, 10]])).toBe(false)
    expect(isSelfIntersecting([[0, 0], [10, 0], [10, 5], [5, 5], [5, 10], [0, 10]])).toBe(false)
  })

  it('蝴蝶结（对角交叉）判为自交', () => {
    expect(isSelfIntersecting([[0, 0], [10, 10], [10, 0], [0, 10]])).toBe(true)
  })

  it('少于 4 点不可能自交', () => {
    expect(isSelfIntersecting([[0, 0], [10, 0], [5, 5]])).toBe(false)
  })
})
