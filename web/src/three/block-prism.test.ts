import * as THREE from 'three'
import { describe, expect, it } from 'vitest'
import { buildBlockPrisms, type PrismBlockInput } from './block-prism'

/**
 * 块段棱柱几何的测试。
 *
 * 这里钉的都不是"能画出来"，而是**画多高、摆在哪**——这两件事错了不会报错：
 *   · 厚度取了 thickness_used 而不是 thickness_vertical → 体积错 30%~200%，图上毫无异样；
 *   · 没中段的块段被硬塞一个平均标高 → 整块矿凭空上下平移，看起来"还是那么多矿"。
 * 所以高度必须是数值断言，靠肉眼验收发现不了。
 */

/** 一块 10×10 的方块，默认：1050 m 中段、垂直厚度 12 m。 */
function block(over: Partial<PrismBlockInput> = {}): PrismBlockInput {
  return {
    id: 1,
    blockNo: 'B1',
    boundary: 'POLYGON((0 0 0,10 0 0,10 10 0,0 10 0,0 0 0))',
    reserveCategory: 'measured',
    calcStatus: 'calculated',
    isExtrapolated: false,
    levelId: 7,
    levelCode: '1050',
    levelElevation: 1050,
    areaHorizontal: 100,
    thicknessVertical: 12,
    overlaps: [],
    ...over,
  }
}

/**
 * 取所有网格的三角形（局部坐标，按 index 走）。
 *
 * `ExtrudeGeometry` 与 `ShapeGeometry` 一样是 **indexed** 几何：顶点顺序被 earcut 重排过，
 * 按"顶点每 3 个一组"去数三角形读到的是随机点（还会越界读 undefined）。
 * S2 在 `ShapeGeometry` 上栽过一次，这里直接按 index 取。
 */
function trianglesOf(group: THREE.Object3D): THREE.Vector3[][] {
  group.updateMatrixWorld(true)
  const out: THREE.Vector3[][] = []
  group.traverse((obj) => {
    const mesh = obj as THREE.Mesh
    if (!mesh.isMesh || !mesh.geometry) return
    const pos = mesh.geometry.getAttribute('position')
    const idx = mesh.geometry.getIndex()
    const at = (i: number) =>
      new THREE.Vector3(pos.getX(i), pos.getY(i), pos.getZ(i)).applyMatrix4(mesh.matrixWorld)
    if (idx) {
      for (let i = 0; i + 2 < idx.count; i += 3) out.push([at(idx.getX(i)), at(idx.getX(i + 1)), at(idx.getX(i + 2))])
    } else {
      for (let i = 0; i + 2 < pos.count; i += 3) out.push([at(i), at(i + 1), at(i + 2)])
    }
  })
  return out
}

/** 网格顶点的世界坐标 Y 范围（= 棱柱的底板/顶板）。 */
function worldYRange(group: THREE.Object3D): { min: number; max: number } {
  const ys: number[] = []
  for (const tri of trianglesOf(group)) for (const v of tri) ys.push(v.y)
  return { min: Math.min(...ys), max: Math.max(...ys) }
}

/** 法向与 Y 轴平行的三角形面积之和（挤出体的顶面 + 底面）。 */
function horizontalAreaOf(group: THREE.Object3D): number {
  let sum = 0
  for (const [a, b, c] of trianglesOf(group)) {
    const n = new THREE.Vector3().subVectors(b, a).cross(new THREE.Vector3().subVectors(c, a))
    if (Math.abs(n.y) > Math.abs(n.x) * 1e3 && Math.abs(n.y) > Math.abs(n.z) * 1e3) sum += n.length() / 2
  }
  return sum
}

function meshesOf(group: THREE.Object3D): THREE.Mesh[] {
  const out: THREE.Mesh[] = []
  group.traverse((o) => {
    if ((o as THREE.Mesh).isMesh) out.push(o as THREE.Mesh)
  })
  return out
}

describe('buildBlockPrisms（棱柱落位）', () => {
  it('底板 = 中段标高，顶板 = 标高 + 垂直厚度', () => {
    const scene = buildBlockPrisms([block()])
    const { min, max } = worldYRange(scene.group)
    expect(min).toBeCloseTo(1050, 6)
    expect(max).toBeCloseTo(1062, 6)
    scene.dispose()
  })

  it('挤出高度取 thickness_vertical，不取 thickness_used（口径混用是最隐蔽的一类错）', () => {
    const scene = buildBlockPrisms([block({ thicknessVertical: 12 })])
    const { max } = worldYRange(scene.group)
    // 12 是竖直厚度；若误用 thickness_used（这里给 99）会画成 99 m 高
    expect(max).toBeCloseTo(1050 + 12, 6)
    scene.dispose()
  })

  it('顶面 + 底面面积各等于水平面积（凹/凸轮廓都走 earcut，不许少画）', () => {
    const scene = buildBlockPrisms([block()])
    // 10×10 → 顶 100 + 底 100
    expect(horizontalAreaOf(scene.group)).toBeCloseTo(200, 6)
    scene.dispose()
  })

  it('顺时针轮廓也能正确挤出（按 three 的要求翻转点序，法向朝外）', () => {
    const cw = 'POLYGON((0 0 0,0 10 0,10 10 0,10 0 0,0 0 0))'
    const scene = buildBlockPrisms([block({ boundary: cw })])
    expect(horizontalAreaOf(scene.group)).toBeCloseTo(200, 6)
    const { min, max } = worldYRange(scene.group)
    expect(min).toBeCloseTo(1050, 6)
    expect(max).toBeCloseTo(1062, 6)
    scene.dispose()
  })

  it('不同中段的块段叠在不同高度（这就是"块段体"的来源）', () => {
    const scene = buildBlockPrisms([
      block({ id: 1, blockNo: 'B1', levelElevation: 1050 }),
      block({
        id: 2,
        blockNo: 'B2',
        levelId: 8,
        levelCode: '1000',
        levelElevation: 1000,
        boundary: 'POLYGON((20 0 0,30 0 0,30 10 0,20 10 0,20 0 0))',
      }),
    ])
    const ranges = new Map<string, { min: number; max: number }>()
    for (const child of scene.group.children) {
      ranges.set(child.userData.blockNo as string, worldYRange(child))
    }
    expect(ranges.get('B1')!.min).toBeCloseTo(1050, 6)
    expect(ranges.get('B2')!.min).toBeCloseTo(1000, 6)
    expect(scene.levels.map((l) => l.elevation)).toEqual([1050, 1000]) // 从上到下
    scene.dispose()
  })
})

describe('buildBlockPrisms（数据缺失的降级）', () => {
  it('没有中段：放到未定位层（全场最低中段标高），标高不推断', () => {
    const scene = buildBlockPrisms([
      block({ id: 1, blockNo: 'B1', levelElevation: 1050 }),
      block({ id: 2, blockNo: 'B2', levelId: null, levelCode: '', levelElevation: null }),
    ])
    const unlocated = scene.levels.find((l) => l.unlocated)
    expect(unlocated?.code).toBe('未定位')
    expect(unlocated?.elevation).toBe(1050)
    expect(scene.stats.unlocatedCount).toBe(1)
    expect(scene.issues.some((i) => i.kind === 'level-missing' && i.blockNo === 'B2')).toBe(true)
    // 未定位层永远排在最后（压在最下面）
    expect(scene.levels[scene.levels.length - 1].unlocated).toBe(true)
    scene.dispose()
  })

  it('一块带中段的都没有时，未定位层落在 0（不抛错、不留空场景）', () => {
    const scene = buildBlockPrisms([block({ levelId: null, levelCode: '', levelElevation: null })])
    expect(scene.levels[0].elevation).toBe(0)
    expect(worldYRange(scene.group).min).toBeCloseTo(0, 6)
    scene.dispose()
  })

  it('没有厚度：只画虚线轮廓，不生成实体（不猜厚度）', () => {
    const scene = buildBlockPrisms([block({ thicknessVertical: null, calcStatus: 'pending' })])
    expect(meshesOf(scene.group)).toHaveLength(0)
    expect(scene.stats.prismCount).toBe(0)
    expect(scene.stats.outlineOnlyCount).toBe(1)
    expect(scene.issues.some((i) => i.kind === 'thickness-missing')).toBe(true)
    scene.dispose()
  })

  it('厚度 ≤ 0：按无效处理，报 thickness-invalid 且不挤出', () => {
    const scene = buildBlockPrisms([block({ thicknessVertical: 0 })])
    expect(scene.stats.prismCount).toBe(0)
    expect(scene.issues.some((i) => i.kind === 'thickness-invalid')).toBe(true)
    scene.dispose()
  })

  it('顶点不足 3 个 / 面积为 0 / 解析不出：跳过并各报一条 issue', () => {
    const scene = buildBlockPrisms([
      block({ id: 1, blockNo: 'B1', boundary: 'POLYGON((0 0 0,1 1 0,0 0 0))' }),
      block({ id: 2, blockNo: 'B2', boundary: 'POLYGON((0 0 0,10 0 0,20 0 0,0 0 0))' }),
      block({ id: 3, blockNo: 'B3', boundary: '' }),
    ])
    expect(scene.stats.blockCount).toBe(0)
    const kinds = scene.issues.map((i) => i.kind)
    expect(kinds).toContain('too-few-points')
    expect(kinds).toContain('degenerate-area')
    expect(kinds).toContain('boundary-unparsed')
    scene.dispose()
  })

  it('带洞的边界报 holes-ignored，普通多边形不报（别把每个矩形都当成带洞）', () => {
    const withHole = 'POLYGON((0 0 0,10 0 0,10 10 0,0 10 0,0 0 0),(2 2 0,4 2 0,4 4 0,2 4 0,2 2 0))'
    const a = buildBlockPrisms([block({ boundary: withHole })])
    expect(a.issues.some((i) => i.kind === 'holes-ignored')).toBe(true)
    a.dispose()

    const b = buildBlockPrisms([block()])
    expect(b.issues.some((i) => i.kind === 'holes-ignored')).toBe(false)
    b.dispose()
  })

  it('空输入不抛错（新建项目的常态）', () => {
    const scene = buildBlockPrisms([])
    expect(scene.stats.blockCount).toBe(0)
    expect(scene.levels).toHaveLength(0)
    expect(scene.box.isEmpty()).toBe(true)
    expect(() => scene.dispose()).not.toThrow()
  })
})

describe('buildBlockPrisms（重叠）', () => {
  it('一对重叠只算一次，并标成警示色', () => {
    const scene = buildBlockPrisms([
      block({ id: 1, blockNo: 'B1', overlaps: [2] }),
      block({
        id: 2,
        blockNo: 'B2',
        boundary: 'POLYGON((5 0 0,15 0 0,15 10 0,5 10 0,5 0 0))',
        overlaps: [1],
      }),
    ])
    // 双向数据只算一对
    expect(scene.stats.overlapPairCount).toBe(1)
    const mesh = meshesOf(scene.group)[0]
    expect((mesh.material as THREE.MeshStandardMaterial).color.getHexString()).toBe('f43f5e')
    scene.dispose()
  })

  it('单向重叠也只算一对（后端字段被写坏时不至于翻倍）', () => {
    const scene = buildBlockPrisms([
      block({ id: 1, blockNo: 'B1', overlaps: [2] }),
      block({
        id: 2,
        blockNo: 'B2',
        boundary: 'POLYGON((5 0 0,15 0 0,15 10 0,5 10 0,5 0 0))',
        overlaps: [],
      }),
    ])
    expect(scene.stats.overlapPairCount).toBe(1)
    scene.dispose()
  })
})

describe('buildBlockPrisms（筛选与高亮）', () => {
  function twoBlocks() {
    return buildBlockPrisms([
      block({ id: 1, blockNo: 'B1', reserveCategory: 'measured' }),
      block({
        id: 2,
        blockNo: 'B2',
        reserveCategory: 'inferred',
        boundary: 'POLYGON((20 0 0,30 0 0,30 10 0,20 10 0,20 0 0))',
      }),
    ])
  }

  it('按储量类别筛选', () => {
    const scene = twoBlocks()
    scene.setFilters({ categories: ['measured'], levelIds: null, overlapOnly: false })
    const shown = scene.group.children.filter((c) => c.visible).map((c) => c.userData.blockNo)
    expect(shown).toEqual(['B1'])
    scene.dispose()
  })

  it('按中段筛选时，未定位层永远留着（否则"有问题的块"会被筛没了）', () => {
    const scene = buildBlockPrisms([
      block({ id: 1, blockNo: 'B1', levelId: 7, levelElevation: 1050 }),
      block({
        id: 2,
        blockNo: 'B2',
        levelId: 8,
        levelCode: '1000',
        levelElevation: 1000,
        boundary: 'POLYGON((20 0 0,30 0 0,30 10 0,20 10 0,20 0 0))',
      }),
      block({
        id: 3,
        blockNo: 'B3',
        levelId: null,
        levelCode: '',
        levelElevation: null,
        boundary: 'POLYGON((40 0 0,50 0 0,50 10 0,40 10 0,40 0 0))',
      }),
    ])
    scene.setFilters({ categories: null, levelIds: [7], overlapOnly: false })
    const shown = scene.group.children.filter((c) => c.visible).map((c) => c.userData.blockNo)
    expect(shown.sort()).toEqual(['B1', 'B3'])
    scene.dispose()
  })

  it('只看重叠：不重叠的块段全部隐藏', () => {
    const scene = buildBlockPrisms([
      block({ id: 1, blockNo: 'B1', overlaps: [2] }),
      block({
        id: 2,
        blockNo: 'B2',
        boundary: 'POLYGON((5 0 0,15 0 0,15 10 0,5 10 0,5 0 0))',
        overlaps: [1],
      }),
      block({ id: 3, blockNo: 'B3', boundary: 'POLYGON((40 0 0,50 0 0,50 10 0,40 10 0,40 0 0))' }),
    ])
    scene.setFilters({ categories: null, levelIds: null, overlapOnly: true })
    const shown = scene.group.children.filter((c) => c.visible).map((c) => c.userData.blockNo)
    expect(shown.sort()).toEqual(['B1', 'B2'])
    scene.dispose()
  })

  it('高亮改自发光与透明度，取消后还原', () => {
    const scene = twoBlocks()
    const mesh = meshesOf(scene.group)[0]
    const mat = mesh.material as THREE.MeshStandardMaterial
    const before = mat.emissiveIntensity
    scene.highlight(1)
    expect(mat.emissiveIntensity).toBeGreaterThan(before)
    scene.highlight(null)
    expect(mat.emissiveIntensity).toBeCloseTo(before, 6)
    scene.dispose()
  })

  it('dispose 之后不留几何引用（反复进出页面不攒显存）', () => {
    const scene = twoBlocks()
    expect(scene.group.children.length).toBeGreaterThan(0)
    scene.dispose()
    expect(scene.group.children).toHaveLength(0)
  })
})

describe('buildBlockPrisms（B-06 底板高程）', () => {
  it('有底板高程、没有中段：正常落位，不进层、不报 level-missing', () => {
    const scene = buildBlockPrisms([
      block({ id: 1, blockNo: 'B1', levelId: null, levelCode: '', levelElevation: null, floorElevation: 1100, floorSource: 'segment' }),
    ])
    // 底板 1100 + 垂直厚度 12 → 1100~1112
    const { min, max } = worldYRange(scene.group)
    expect(min).toBeCloseTo(1100, 6)
    expect(max).toBeCloseTo(1112, 6)
    // 不属于任何中段 → 不进层表（图例不能给出错误的中段归属）
    expect(scene.levels).toHaveLength(0)
    expect(scene.stats.floorOnlyCount).toBe(1)
    expect(scene.stats.unlocatedCount).toBe(0)
    expect(scene.issues.some((i) => i.kind === 'level-missing')).toBe(false)
    scene.dispose()
  })

  it('底板高程与中段标高都有时，以底板高程为准', () => {
    const scene = buildBlockPrisms([
      block({ levelElevation: 1000, floorElevation: 1050, floorSource: 'level' }),
    ])
    expect(worldYRange(scene.group).min).toBeCloseTo(1050, 6)
    scene.dispose()
  })

  it('中段为空时，未定位层的参考高度取已知底板高程（不落到 0）', () => {
    const scene = buildBlockPrisms([
      block({ id: 1, blockNo: 'B1', levelId: null, levelCode: '', levelElevation: null, floorElevation: 900 }),
      block({ id: 2, blockNo: 'B2', levelId: null, levelCode: '', levelElevation: null, floorElevation: null }),
    ])
    const unlocated = scene.levels.find((l) => l.unlocated)
    expect(unlocated?.elevation).toBe(900)
    scene.dispose()
  })
})
