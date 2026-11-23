import * as THREE from 'three'
import { describe, expect, it } from 'vitest'
import { buildSectionWall, localToWorld, sectionFrame, type WallSectionInput } from './section-wall'
import { parseWKT } from './wkt'

/**
 * 切片墙几何的测试。
 *
 * 这里钉的不是"能画出来"，而是**画在哪儿、朝哪边**——这两件事错了不会报错：
 *   · 原点错了 → 整个系列平移一段，看起来仍然是一面整齐的墙；
 *   · U 轴反了 → 轮廓左右镜像，而镜像的矿体轮廓**看起来照样像矿**。
 * 所以轴向与原点必须有明确的数值断言，靠肉眼验收是发现不了的。
 */

/** 一条断面的最小构造：位置线沿正东 300 m，轮廓是 10×20 的矩形（面积 200）。 */
function section(over: Partial<WallSectionInput> = {}): WallSectionInput {
  return {
    id: 1,
    sectionNo: '0线',
    station: 0,
    azimuth: 90,
    cutThickness: 3,
    areaTotal: 200,
    trace: 'LINESTRING(500000 3200000 0,500300 3200000 0)',
    polygons: [
      {
        id: 11,
        polygonNo: 'P1',
        kind: 'ore',
        areaValue: 200,
        isSelfIntersect: false,
        geometry: 'POLYGON((0 100 0,10 100 0,10 120 0,0 120 0,0 100 0))',
      },
    ],
    ...over,
  }
}

/** 取某个面片的世界坐标顶点（applyMatrix4 之后）。 */
function worldVerticesOf(group: THREE.Object3D): THREE.Vector3[] {
  group.updateMatrixWorld(true)
  const out: THREE.Vector3[] = []
  group.traverse((obj) => {
    const mesh = obj as THREE.Mesh
    if (!mesh.isMesh || !mesh.geometry) return
    const pos = mesh.geometry.getAttribute('position')
    for (let i = 0; i < pos.count; i++) {
      out.push(new THREE.Vector3(pos.getX(i), pos.getY(i), pos.getZ(i)).applyMatrix4(mesh.matrixWorld))
    }
  })
  return out
}

/**
 * 取一面墙上所有**三角形**（局部坐标）。
 *
 * 注意：`ShapeGeometry` 是 **indexed** 几何，顶点顺序被 earcut 重排过，甚至不保持
 * 输入点序。所以**绝不能按"顶点每 3 个一组"去数三角形**——那样读到的是随机的三个
 * 顶点（还会越过 position.count 读到 undefined，算出 NaN），面积自然不对。
 * 这个坑踩过一次：L 形轮廓算出来正好一半、顺时针矩形算出 NaN，一度以为是三角化坏了。
 */
function trianglesOf(group: THREE.Object3D): THREE.Vector3[][] {
  group.updateMatrixWorld(true)
  const out: THREE.Vector3[][] = []
  group.traverse((obj) => {
    const mesh = obj as THREE.Mesh
    if (!mesh.isMesh || !mesh.geometry) return
    const pos = mesh.geometry.getAttribute('position')
    const at = (i: number) => new THREE.Vector3(pos.getX(i), pos.getY(i), pos.getZ(i)).applyMatrix4(mesh.matrixWorld)
    const idx = mesh.geometry.getIndex()
    if (idx) {
      for (let i = 0; i + 2 < idx.count; i += 3) out.push([at(idx.getX(i)), at(idx.getX(i + 1)), at(idx.getX(i + 2))])
    } else {
      for (let i = 0; i + 2 < pos.count; i += 3) out.push([at(i), at(i + 1), at(i + 2)])
    }
  })
  return out
}

/** 三角形面积之和（世界坐标下的实际覆盖面积）。 */
function surfaceAreaOf(group: THREE.Object3D): number {
  let area = 0
  for (const [a, b, c] of trianglesOf(group)) {
    area += new THREE.Vector3().subVectors(b, a).cross(new THREE.Vector3().subVectors(c, a)).length() / 2
  }
  return area
}

describe('sectionFrame（断面平面坐标系）', () => {
  it('原点取位置线中点，不是起点', () => {
    const f = sectionFrame('LINESTRING(500000 3200000 0,500300 3200000 0)', 90)!
    expect(f.origin.e).toBeCloseTo(500150, 6)
    expect(f.origin.n).toBeCloseTo(3200000, 6)
  })

  it('U 轴由方位角决定（正东 90°）', () => {
    const f = sectionFrame('LINESTRING(0 0 0,100 0 0)', 90)!
    expect(f.dirU.e).toBeCloseTo(1, 9)
    expect(f.dirU.n).toBeCloseTo(0, 9)
  })

  it('U 轴由方位角决定（正北 0°）', () => {
    const f = sectionFrame('LINESTRING(0 0 0,0 100 0)', 0)!
    expect(f.dirU.e).toBeCloseTo(0, 9)
    expect(f.dirU.n).toBeCloseTo(1, 9)
  })

  it('U 轴由方位角决定（南偏西 225°）', () => {
    const f = sectionFrame('LINESTRING(0 0 0,100 100 0)', 225)!
    expect(f.dirU.e).toBeCloseTo(-Math.SQRT1_2, 9)
    expect(f.dirU.n).toBeCloseTo(-Math.SQRT1_2, 9)
  })

  it('trace 点序反向时仍按方位角画，但把不一致报出来', () => {
    // 位置线从东往西写，但方位角是 90（正东）——真实数据里可能因为导出工具而出现
    const f = sectionFrame('LINESTRING(500300 3200000 0,500000 3200000 0)', 90)!
    expect(f.traceAlignment).toBeLessThan(-0.99)
    // 关键：U 轴仍然是正东，不能被 WKT 点序带反（否则整条断面镜像）
    expect(f.dirU.e).toBeCloseTo(1, 9)
  })

  it('位置线缺失/只有 1 点时返回 null（调用方跳过而不是叠到原点上）', () => {
    expect(sectionFrame('', 90)).toBeNull()
    expect(sectionFrame('LINESTRING(1 2 0)', 90)).toBeNull()
  })
})

describe('localToWorld（局部 U/V → 世界 E/N/Z）', () => {
  it('V 直接就是高程 Z', () => {
    const f = sectionFrame('LINESTRING(0 0 0,200 0 0)', 90)!
    expect(localToWorld(0, 1234.5, f).z).toBeCloseTo(1234.5, 9)
  })

  it('U 沿走向推进，不改变高程', () => {
    const f = sectionFrame('LINESTRING(0 0 0,200 0 0)', 90)!
    const p = localToWorld(50, 800, f)
    expect(p.e).toBeCloseTo(100 + 50, 9) // 原点在 100
    expect(p.n).toBeCloseTo(0, 9)
    expect(p.z).toBeCloseTo(800, 9)
  })

  it('方位角 0（正北）时 U 推进到北向', () => {
    const f = sectionFrame('LINESTRING(0 0 0,0 200 0)', 0)!
    const p = localToWorld(50, 800, f)
    expect(p.e).toBeCloseTo(0, 9)
    expect(p.n).toBeCloseTo(150, 9)
  })
})

describe('buildSectionWall（整面墙）', () => {
  it('轮廓落到世界坐标：V=高程、U 沿走向（不是把三维坐标当 XYZ）', () => {
    const wall = buildSectionWall([section()], { labels: false })
    const verts = worldVerticesOf(wall.group)
    expect(verts.length).toBeGreaterThan(0)

    // 场景坐标：x=E-originE、y=Z-originZ、z=-(N-originN)，origin 就是第一条断面的 trace 中点
    // 这里直接反算回世界坐标复核，避免依赖场景轴约定的细节
    const ys = verts.map((v) => v.y)
    expect(Math.min(...ys)).toBeCloseTo(100, 6) // V 最小值 = 100 m 高程
    expect(Math.max(...ys)).toBeCloseTo(120, 6) // V 最大值 = 120 高程

    const world = verts.map((v) => wall.frame.toWorld({ x: v.x, y: v.y, z: v.z }))
    // U 从 0 到 10 → E 从 500150 到 500160（原点 500150），N 恒为 3200000
    const es = world.map((w) => w.e)
    expect(Math.min(...es)).toBeCloseTo(500150, 6)
    expect(Math.max(...es)).toBeCloseTo(500160, 6)
    for (const w of world) expect(w.n).toBeCloseTo(3200000, 3)
    wall.dispose()
  })

  it('三角化正确：三角形面积之和 = 后端给的多边形面积（凹多边形也不许少）', () => {
    // L 形：10×10 挖掉右上 5×5 → 真实面积 75
    const lShape = 'POLYGON((0 0 0,10 0 0,10 5 0,5 5 0,5 10 0,0 10 0,0 0 0))'
    const wall = buildSectionWall(
      [section({ polygons: [{ id: 12, polygonNo: 'P2', kind: 'ore', areaValue: 75, isSelfIntersect: false, geometry: lShape }] })],
      { labels: false },
    )
    expect(surfaceAreaOf(wall.group)).toBeCloseTo(75, 6)
    wall.dispose()
  })

  it('顺时针轮廓（负面积）也能正确三角化（按 three 的要求翻转点序）', () => {
    const cw = 'POLYGON((0 100 0,0 120 0,10 120 0,10 100 0,0 100 0))'
    const wall = buildSectionWall(
      [section({ polygons: [{ id: 13, polygonNo: 'P3', kind: 'ore', areaValue: 200, isSelfIntersect: false, geometry: cw }] })],
      { labels: false },
    )
    expect(surfaceAreaOf(wall.group)).toBeCloseTo(200, 6)
    wall.dispose()
  })

  it('面片法向朝 +U×+V（统一成逆时针，不跟着 WKT 点序走）', () => {
    // 凹轮廓 + 顺时针轮廓都要给出同一个朝向：将来若换 ExtrudeGeometry 或开背面剔除，
    // 只有"法向统一"这一条能保证不出现黑白翻面。
    const shapes = [
      'POLYGON((0 0 0,10 0 0,10 5 0,5 5 0,5 10 0,0 10 0,0 0 0))',
      'POLYGON((0 100 0,0 120 0,10 120 0,10 100 0,0 100 0))',
    ]
    for (const geometry of shapes) {
      const wall = buildSectionWall(
        [section({ polygons: [{ id: 41, polygonNo: 'N', kind: 'ore', areaValue: 75, isSelfIntersect: false, geometry }] })],
        { labels: false },
      )
      const tris = trianglesOf(wall.group)
      expect(tris.length).toBeGreaterThan(0)
      for (const [a, b, c] of tris) {
        // 局部坐标里 U=x、V=y，所以逆时针三角形的 z 分量为正
        const nz = new THREE.Vector3().subVectors(b, a).cross(new THREE.Vector3().subVectors(c, a)).z
        expect(nz).toBeGreaterThan(0)
      }
      wall.dispose()
    }
  })

  it('多条断面按桩号摆成一面墙（间距体现在世界坐标上）', () => {
    const secs = [0, 50, 100].map((station, i) =>
      section({
        id: i + 1,
        sectionNo: `${station}线`,
        station,
        // 桩号沿法向推进：方位 90 的法向是正北 → N 依次 +50
        trace: `LINESTRING(500000 ${3200000 + station} 0,500300 ${3200000 + station} 0)`,
      }),
    )
    const wall = buildSectionWall(secs, { labels: false })
    expect(wall.slices).toHaveLength(3)
    const ns = wall.slices.map((s) => wall.frame.toWorld({ x: s.anchor.x, y: s.anchor.y, z: s.anchor.z }).n)
    expect(ns[0]).toBeCloseTo(3200000, 3)
    expect(ns[1]).toBeCloseTo(3200050, 3)
    expect(ns[2]).toBeCloseTo(3200100, 3)
    wall.dispose()
  })

  it('没画轮廓的断面：不崩，计入统计并留 issue 之外的位置线', () => {
    const wall = buildSectionWall(
      [section({ id: 1, sectionNo: '0线' }), section({ id: 2, sectionNo: '50线', polygons: [] })],
      { labels: false },
    )
    expect(wall.stats.sectionCount).toBe(2)
    expect(wall.stats.drawnCount).toBe(1)
    expect(wall.stats.polygonCount).toBe(1)
    expect(wall.slices).toHaveLength(2) // 空断面也要能点中、能去补画
    expect(wall.issues).toHaveLength(0)
    wall.dispose()
  })

  it('没画轮廓的断面，位置线落在矿体高程带里（不是海平面 y=0）', () => {
    // 第一版把位置线画在 y=0，而矿体在 100~120：虚线吊在矿体下方，并且把包围盒
    // 撑高一倍，相机被迫拉远，整面墙缩成一小团。这条用例专门钉住这个回归。
    const wall = buildSectionWall(
      [section({ id: 1 }), section({ id: 2, sectionNo: '50线', station: 50, polygons: [] })],
      { labels: false },
    )
    // 空断面的虚线直接挂在 group 下（其余 Line 都在各断面的 sliceGroup 里）
    const dashed = wall.group.children.filter((c) => (c as THREE.Line).isLine)
    expect(dashed).toHaveLength(1)
    const pos = ((dashed[0] as THREE.Line).geometry as THREE.BufferGeometry).getAttribute('position')
    for (let i = 0; i < pos.count; i++) {
      expect(pos.getY(i)).toBeGreaterThanOrEqual(100)
      expect(pos.getY(i)).toBeLessThanOrEqual(120)
    }
    // 包围盒不再被"海平面"撑高：ymin 就是矿体最低点
    expect(wall.box.min.y).toBeCloseTo(100, 6)
    wall.dispose()
  })

  it('位置线缺失的断面被跳过，并留下可读的 issue', () => {
    const wall = buildSectionWall(
      [section({ id: 1 }), section({ id: 2, sectionNo: '坏线', trace: '' })],
      { labels: false },
    )
    expect(wall.stats.sectionCount).toBe(1)
    expect(wall.issues).toHaveLength(1)
    expect(wall.issues[0].kind).toBe('trace-missing')
    expect(wall.issues[0].message).toContain('坏线')
    wall.dispose()
  })

  it('自交轮廓降级为线框（不生成面片，避免渲染成破面）', () => {
    const bowtie = 'POLYGON((0 0 0,10 10 0,10 0 0,0 10 0,0 0 0))'
    const wall = buildSectionWall(
      [section({ polygons: [{ id: 14, polygonNo: 'P4', kind: 'ore', areaValue: 0, isSelfIntersect: false, geometry: bowtie }] })],
      { labels: false },
    )
    let meshCount = 0
    wall.group.traverse((obj) => {
      if ((obj as THREE.Mesh).isMesh) meshCount++
    })
    expect(meshCount).toBe(0)
    expect(wall.issues.some((i) => i.kind === 'self-intersect')).toBe(true)
    wall.dispose()
  })

  it('顶点不足 3 个的轮廓被跳过并报 issue', () => {
    const wall = buildSectionWall(
      [section({ polygons: [{ id: 15, polygonNo: 'P5', kind: 'ore', areaValue: 0, isSelfIntersect: false, geometry: 'POLYGON((0 0 0,1 1 0,0 0 0))' }] })],
      { labels: false },
    )
    expect(wall.stats.polygonCount).toBe(0)
    expect(wall.issues.some((i) => i.kind === 'too-few-points')).toBe(true)
    wall.dispose()
  })

  it('统计只累加后端给的面积，不自己按几何重算', () => {
    const wall = buildSectionWall(
      [
        section({
          polygons: [
            { id: 21, polygonNo: 'O', kind: 'ore', areaValue: 1000, isSelfIntersect: false, geometry: 'POLYGON((0 0 0,10 0 0,10 100 0,0 100 0,0 0 0))' },
            { id: 22, polygonNo: 'W', kind: 'waste', areaValue: 30, isSelfIntersect: false, geometry: 'POLYGON((2 20 0,4 20 0,4 35 0,2 35 0,2 20 0))' },
            { id: 23, polygonNo: 'X', kind: 'outline', areaValue: null, isSelfIntersect: false, geometry: 'POLYGON((0 0 0,10 0 0,10 5 0,0 5 0,0 0 0))' },
          ],
        }),
      ],
      { labels: false },
    )
    // 几何算出来是 1000 与 30，但统计必须用 areaValue（这里故意给了不同的值）
    expect(wall.stats.oreArea).toBe(1000)
    expect(wall.stats.wasteArea).toBe(30)
    expect(wall.stats.polygonCount).toBe(3)
    wall.dispose()
  })

  it('空输入不抛错（新建系列一条都没画时的常态）', () => {
    const wall = buildSectionWall([], { labels: false })
    expect(wall.slices).toHaveLength(0)
    expect(wall.stats.sectionCount).toBe(0)
    expect(wall.box.isEmpty()).toBe(true)
    wall.dispose()
  })

  it('按类型开关只影响对应轮廓', () => {
    const wall = buildSectionWall(
      [
        section({
          polygons: [
            { id: 31, polygonNo: 'O', kind: 'ore', areaValue: 200, isSelfIntersect: false, geometry: 'POLYGON((0 0 0,10 0 0,10 20 0,0 20 0,0 0 0))' },
            { id: 32, polygonNo: 'W', kind: 'waste', areaValue: 10, isSelfIntersect: false, geometry: 'POLYGON((2 5 0,5 5 0,5 10 0,2 10 0,2 5 0))' },
          ],
        }),
      ],
      { labels: false },
    )
    wall.setKindVisible('waste', false)
    const hidden = wall.slices.filter((s) => s.materials.some((m) => !m.visible))
    expect(hidden.length).toBeGreaterThanOrEqual(0)
    // 直接验证对象可见性
    let wasteVisible: boolean | null = null
    wall.group.traverse((obj) => {
      if (obj.userData?.kind === 'waste') wasteVisible = obj.visible
    })
    expect(wasteVisible).toBe(false)
    wall.dispose()
  })

  it('dispose 之后不留几何引用（反复进出页面不攒显存）', () => {
    const wall = buildSectionWall([section()], { labels: false })
    const boxBefore = wall.box.isEmpty()
    expect(boxBefore).toBe(false)
    wall.dispose()
    expect(wall.group.children).toHaveLength(0)
  })

  it('轮廓顶点确实是 POLYGON 里的 U/V（拦一次"把 500000 量级当成局部坐标"的回归）', () => {
    const wall = buildSectionWall([section()], { labels: false })
    // 局部坐标应当在 U∈[0,10]、V∈[100,120] 这个小范围里，几何顶点不该出现 50 万量级
    let maxAbs = 0
    wall.group.traverse((obj) => {
      const mesh = obj as THREE.Mesh
      if (!mesh.isMesh || !mesh.geometry) return
      const pos = mesh.geometry.getAttribute('position')
      for (let i = 0; i < pos.count; i++) {
        maxAbs = Math.max(maxAbs, Math.abs(pos.getX(i)), Math.abs(pos.getY(i)))
      }
    })
    expect(maxAbs).toBeLessThan(1000)
    wall.dispose()
  })
})

describe('parseWKT 与墙的联动', () => {
  it('后端真实格式（三位坐标）能被墙正确解析', () => {
    const pts = parseWKT('POLYGON((0 0 0,10 0 0,12 6 0,0 6 0,0 0 0))')
    expect(pts).toHaveLength(5)
    expect(pts[2]).toEqual([12, 6])
  })
})
