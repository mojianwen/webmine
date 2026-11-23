import * as THREE from 'three'
import { describe, expect, it } from 'vitest'
import {
  buildDtmSurface,
  elevationColor,
  projectedArea,
  suggestContourInterval,
  type DtmMeshData,
} from './dtm-surface'

/**
 * 地形渲染的测试。
 *
 * 这里钉的是"看不清但不报错"的东西：色标错位、坐标没归一、索引类型选错。
 * 三个都不会抛异常，只会在屏幕上表现为"平淡的一张纸"或"整面墙在抖"，
 * 靠肉眼验收基本抓不到。
 */

/** 一块 200×200 的水平方块（z 固定），4 顶点 2 三角，投影面积 40000。 */
function flatPatch(z = 100, size = 200): DtmMeshData {
  return {
    vertices: [
      [500000, 3200000, z],
      [500000 + size, 3200000, z],
      [500000 + size, 3200000 + size, z],
      [500000, 3200000 + size, z],
    ],
    faces: [
      [0, 1, 2],
      [0, 2, 3],
    ],
  }
}

describe('elevationColor', () => {
  it('把最低/最高点映射到色标两端', () => {
    expect(elevationColor(900, 900, 950)).toEqual([0x14 / 255, 0x53 / 255, 0x2d / 255])
    const top = elevationColor(950, 900, 950)
    expect(top[0]).toBeCloseTo(0xf0 / 255, 5)
    expect(top[2]).toBeCloseTo(0xe4 / 255, 5)
  })

  it('中点颜色应落在中间档位，且比两端都亮', () => {
    const mid = elevationColor(925, 900, 950)
    const lo = elevationColor(900, 900, 950)
    const hi = elevationColor(950, 900, 950)
    const luma = (c: [number, number, number]) => 0.299 * c[0] + 0.587 * c[1] + 0.114 * c[2]
    expect(luma(mid)).toBeGreaterThan(luma(lo) * 1.2)
    expect(luma(hi)).toBeGreaterThan(luma(mid))
  })

  it('超出范围夹取，不出现负色或溢出色', () => {
    const below = elevationColor(800, 900, 950)
    const above = elevationColor(1100, 900, 950)
    expect(below).toEqual(elevationColor(900, 900, 950))
    expect(above).toEqual(elevationColor(950, 900, 950))
    for (const c of [...below, ...above]) {
      expect(c).toBeGreaterThanOrEqual(0)
      expect(c).toBeLessThanOrEqual(1)
    }
  })

  it('全平场地（跨度 0）不应除零', () => {
    const c = elevationColor(100, 100, 100)
    expect(c.every((v) => Number.isFinite(v))).toBe(true)
  })
})

describe('suggestContourInterval', () => {
  it('100 m 落差给 10 m（十级台阶）', () => {
    expect(suggestContourInterval(900, 1000)).toBe(10)
  })
  it('5 m 落差给 0.5 m，而不是 1 m（那只有 5 条线）', () => {
    expect(suggestContourInterval(100, 105)).toBe(0.5)
  })
  it('零落差退回 1 m，避免间距 0 把 shader 除成碎片', () => {
    expect(suggestContourInterval(100, 100)).toBe(1)
  })
  it('结果永远是 1/2/5×10^n，读图的人找的就是这些档位', () => {
    for (const span of [3, 7, 12, 33, 78, 250, 999]) {
      const step = suggestContourInterval(0, span)
      const mag = Math.pow(10, Math.floor(Math.log10(step)))
      expect([1, 2, 5, 10]).toContain(Math.round(step / mag))
    }
  })
})

describe('projectedArea', () => {
  it('按索引累加投影面积，200×200 方块 = 40000', () => {
    expect(projectedArea(flatPatch())).toBeCloseTo(40000, 6)
  })

  it('跳过越界索引而不是算成 NaN', () => {
    const mesh = flatPatch()
    mesh.faces.push([0, 1, 99])
    expect(projectedArea(mesh)).toBeCloseTo(40000, 6)
  })

  it('坡度不影响投影面积（垂直投影 vs 真面积是两个量）', () => {
    const sloped = flatPatch()
    sloped.vertices[2] = [500200, 3200200, 160]
    sloped.vertices[3] = [500000, 3200200, 160]
    // 平面位移没变，只是 z 抬高：投影仍是 40000
    expect(projectedArea(sloped)).toBeCloseTo(40000, 6)
  })
})

describe('buildDtmSurface', () => {
  it('原点是顶点均值，场景坐标已归一（500000 量级不进缓冲）', () => {
    const scene = buildDtmSurface(flatPatch(100, 200))
    const mesh = scene.group.children.find((o) => (o as THREE.Mesh).isMesh) as THREE.Mesh
    const pos = mesh.geometry.getAttribute('position')
    // 均值 = (500100, 3200100)，归一后应在 ±100 内
    for (let i = 0; i < pos.count; i++) {
      expect(Math.abs(pos.getX(i))).toBeLessThanOrEqual(101)
      expect(Math.abs(pos.getZ(i))).toBeLessThanOrEqual(101)
    }
    expect(scene.frame.origin.e).toBeCloseTo(500100, 6)
    expect(scene.frame.origin.n).toBeCloseTo(3200100, 6)
  })

  it('轴向：y 必须是高程，z 取北向的负数（上北下南）', () => {
    const data = flatPatch(100, 200)
    data.vertices[2] = [500200, 3200200, 130] // 东北角抬高 30 m
    const scene = buildDtmSurface(data)
    const mesh = scene.group.children.find((o) => (o as THREE.Mesh).isMesh) as THREE.Mesh
    const pos = mesh.geometry.getAttribute('position')
    const northEast = [...Array(pos.count).keys()]
      .map((i) => ({ x: pos.getX(i), y: pos.getY(i), z: pos.getZ(i) }))
      .find((p) => p.x > 0 && p.z < 0)
    expect(northEast).toBeTruthy()
    expect(northEast!.y).toBeCloseTo(130 - 115, 6) // origin.z = (100+130)/2
    expect(northEast!.z).toBeLessThan(0) // 北在远处（-z）
  })

  it('索引用 Uint32：超过 6.5 万顶点时不能回绕', () => {
    const big: DtmMeshData = { vertices: [], faces: [] }
    for (let i = 0; i < 70000; i++) big.vertices.push([500000 + i, 3200000, 100])
    big.faces.push([0, 1, 69999])
    const scene = buildDtmSurface(big)
    const mesh = scene.group.children.find((o) => (o as THREE.Mesh).isMesh) as THREE.Mesh
    const index = mesh.geometry.getIndex()
    expect(index).toBeTruthy()
    expect(index!.array).toBeInstanceOf(Uint32Array)
    expect(index!.getX(2)).toBe(69999)
  })

  it('stats 的面积与投影面积一致，包围盒高度等于高程跨度', () => {
    const data = flatPatch(100, 200)
    data.vertices[2] = [500200, 3200200, 130]
    const scene = buildDtmSurface(data)
    expect(scene.stats.vertexCount).toBe(4)
    expect(scene.stats.faceCount).toBe(2)
    expect(scene.stats.area).toBeCloseTo(40000, 6)
    expect(scene.stats.zMax - scene.stats.zMin).toBeCloseTo(30, 6)
    expect(scene.box.max.y - scene.box.min.y).toBeCloseTo(30, 6)
  })

  it('空网格返回空场景而不是抛错', () => {
    const scene = buildDtmSurface({ vertices: [], faces: [] })
    expect(scene.stats.faceCount).toBe(0)
    expect(scene.group.children.length).toBe(0)
    expect(() => scene.dispose()).not.toThrow()
  })

  it('等高线间距可改，且关掉后强度归零', () => {
    const scene = buildDtmSurface(flatPatch(), { contourInterval: 5 })
    expect(scene.stats.contourInterval).toBe(5)
    scene.setContourInterval(2)
    expect(scene.stats.contourInterval).toBe(2)
    scene.setContourInterval(0)
    expect(scene.stats.contourInterval).toBe(0)
  })
})
