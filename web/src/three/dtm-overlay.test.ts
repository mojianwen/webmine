import * as THREE from 'three'
import { describe, expect, it } from 'vitest'
import { makeFrame } from './frame'
import { buildHoleOverlay, countHolesInside, relocateTo, type HolePointInput } from './dtm-overlay'

/**
 * 叠加层的测试。
 *
 * 这里最危险的函数是 `relocateTo`：偏移量算错时，块段群照样是"一坨整齐的方块"，
 * 只是整体挪了几百米——除了懂业务的人，谁也看不出它不在原位。
 */

function hole(over: Partial<HolePointInput> = {}): HolePointInput {
  return { holeNo: 'ZK001', e: 500000, n: 3200000, z: 100, depthMax: 50, ...over }
}

describe('buildHoleOverlay', () => {
  it('孔口落在 frame 换算后的位置上，进尺柱朝下', () => {
    const frame = makeFrame([{ e: 500000, n: 3200000, z: 100 }])
    const built = buildHoleOverlay([hole()], frame)
    const lines = built.group.children.find((o) => o.name === 'hole-sticks') as THREE.LineSegments
    const pos = lines.geometry.getAttribute('position')
    expect(pos.count).toBe(2)
    // 原点取孔口 → 顶(0,0,0)、底(0,-50,0)
    expect(pos.getX(0)).toBeCloseTo(0, 6)
    expect(pos.getY(0)).toBeCloseTo(0, 6)
    expect(pos.getY(1)).toBeCloseTo(-50, 6)
    expect(built.holeCount).toBe(1)
  })

  it('孔深封顶 200 m：深孔不画成一根戳穿地形的长枪', () => {
    const frame = makeFrame([{ e: 500000, n: 3200000, z: 100 }])
    const built = buildHoleOverlay([hole({ depthMax: 900 })], frame)
    const lines = built.group.children.find((o) => o.name === 'hole-sticks') as THREE.LineSegments
    const pos = lines.geometry.getAttribute('position')
    expect(pos.getY(1)).toBeCloseTo(-200, 6)
  })

  it('孔深缺失按 30 m 画，不产生 NaN', () => {
    const frame = makeFrame([{ e: 500000, n: 3200000, z: 100 }])
    const built = buildHoleOverlay([hole({ depthMax: null })], frame)
    const lines = built.group.children.find((o) => o.name === 'hole-sticks') as THREE.LineSegments
    expect(lines.geometry.getAttribute('position').getY(1)).toBeCloseTo(-30, 6)
  })

  it('非法坐标（NaN）被跳过，剩下几个画几个', () => {
    const frame = makeFrame([{ e: 500000, n: 3200000, z: 100 }])
    const built = buildHoleOverlay([hole(), hole({ holeNo: 'BAD', e: Number.NaN })], frame)
    expect(built.holeCount).toBe(1)
  })

  it('空列表返回空 group，不抛错', () => {
    const built = buildHoleOverlay([], makeFrame([]))
    expect(built.holeCount).toBe(0)
    expect(built.group.children.length).toBe(0)
    expect(() => built.dispose()).not.toThrow()
  })
})

describe('relocateTo', () => {
  it('把子场景原点差值落到 position 上（含北向取负）', () => {
    const dtm = makeFrame([{ e: 500000, n: 3200000, z: 900 }])
    const blocks = makeFrame([{ e: 500300, n: 3200200, z: 940 }])
    const obj = new THREE.Object3D()
    relocateTo(obj, blocks, dtm)
    expect(obj.position.x).toBeCloseTo(300, 6)
    expect(obj.position.y).toBeCloseTo(40, 6)
    // 块段原点在 dtm 原点的北侧 200 m → 场景 z 应为 -200
    expect(obj.position.z).toBeCloseTo(-200, 6)
  })

  it('同一坐标系时偏移为 0', () => {
    const frame = makeFrame([{ e: 1, n: 2, z: 3 }])
    const obj = new THREE.Object3D()
    relocateTo(obj, frame, frame)
    expect(obj.position.length()).toBeCloseTo(0, 9)
  })
})

describe('countHolesInside', () => {
  it('只数落在地形平面范围内的孔（这是"叠加没反应"的唯一证据）', () => {
    const frame = makeFrame([{ e: 500000, n: 3200000, z: 0 }])
    const box = new THREE.Box3(new THREE.Vector3(-100, -10, -100), new THREE.Vector3(100, 10, 100))
    const holes = [
      { holeNo: 'IN', e: 500050, n: 3200050, z: 100 },
      { holeNo: 'OUT-E', e: 501000, n: 3200000, z: 100 },
      { holeNo: 'OUT-N', e: 500000, n: 3199000, z: 100 },
    ]
    expect(countHolesInside(holes, frame, box)).toBe(1)
  })

  it('空包围盒返回 0，不误报"全部在内"', () => {
    const frame = makeFrame([])
    expect(countHolesInside([{ holeNo: 'A', e: 0, n: 0, z: 0 }], frame, new THREE.Box3())).toBe(0)
  })
})
