import * as THREE from 'three'
import { describe, expect, it } from 'vitest'
import { buildOrebodyScene, type OrebodyBlockInput } from './orebody-scene'

/**
 * 矿体展示场景的测试。
 *
 * 钉的都是"错了不报错、只是图悄悄失真"的那几件：
 *   · 挤出高度取了「计算用厚度」而不是「竖直厚度」→ 棱柱厚 30%~200%，肉眼无差；
 *   · 多图层各自算原点 → 地形、矿体、钻孔互相错开几百米，看起来像"数据有问题"；
 *   · 失格计算照样上品位色 → 把作废结论当结论展示；
 *   · 没算过的块段画成实心矿体 → 凭空多出"矿"。
 *
 * 一律用数值断言，不靠截图。
 */

/** 10×10 方块，默认 1050 m 底板、竖直厚度 12 m、品位 2.0、1000 t。 */
function block(over: Partial<OrebodyBlockInput> = {}): OrebodyBlockInput {
  return {
    id: 1,
    blockNo: 'B1',
    boundary: 'POLYGON((0 0 0,10 0 0,10 10 0,0 10 0,0 0 0))',
    reserveCategory: 'measured',
    levelCode: '1050',
    floorElevation: 1050,
    levelElevation: 1050,
    thicknessVertical: 12,
    tonnage: 1000,
    grades: { Au: 2 },
    calcValid: true,
    overlaps: [],
    ...over,
  }
}

/** 取所有网格（按 index 展开三角形）的 y 范围。 */
function yRangeOf(obj: THREE.Object3D): { min: number; max: number } | null {
  let min = Infinity
  let max = -Infinity
  obj.traverse((o) => {
    const mesh = o as THREE.Mesh
    if (!mesh.isMesh) return
    const geo = mesh.geometry as THREE.BufferGeometry
    const pos = geo.getAttribute('position')
    if (!pos) return
    const idx = geo.getIndex()
    const n = idx ? idx.count : pos.count
    for (let i = 0; i < n; i++) {
      const vi = idx ? idx.getX(i) : i
      // 顶点要乘上父级的位移（棱柱是靠 group.position.y 抬到高程的）
      const v = new THREE.Vector3(pos.getX(vi), pos.getY(vi), pos.getZ(vi))
      mesh.localToWorld(v)
      if (v.y < min) min = v.y
      if (v.y > max) max = v.y
    }
  })
  return min === Infinity ? null : { min, max }
}

function blockGroup(scene: ReturnType<typeof buildOrebodyScene>, blockNo: string): THREE.Object3D | null {
  return scene.group.getObjectByName(`ore-${blockNo}`) ?? null
}

function meshColor(scene: ReturnType<typeof buildOrebodyScene>, blockNo: string): number | null {
  const g = blockGroup(scene, blockNo)
  let hex: number | null = null
  g?.traverse((o) => {
    const m = o as THREE.Mesh
    if (m.isMesh && hex === null) hex = (m.material as THREE.MeshStandardMaterial).color.getHex()
  })
  return hex
}

describe('矿体棱柱几何', () => {
  it('挤出高度 = 竖直厚度，底面落在底板高程', () => {
    // 关掉平滑：这里守的是"原始棱柱的高程一丝不差"，平滑会故意把角点磨圆，
    // 两条路径分开验，否则一条断言同时管两件事，出问题分不清是哪边坏的
    const s = buildOrebodyScene({ blocks: [block({ thicknessVertical: 12 })], labels: false, smooth: false })
    const g = blockGroup(s, 'B1')!
    expect(g).toBeTruthy()
    const r = yRangeOf(g)!
    expect(r.min).toBeCloseTo(1050, 3)
    expect(r.max).toBeCloseTo(1062, 3)
    expect(s.stats.prismCount).toBe(1)
    expect(s.stats.smoothed).toBe(false)
  })

  it('平滑模式下高程只允许小幅走样（角点磨圆），不能整体跑位', () => {
    const s = buildOrebodyScene({ blocks: [block({ thicknessVertical: 12 })], labels: false })
    const r = yRangeOf(blockGroup(s, 'B1')!)!
    expect(s.stats.smoothed).toBe(true)
    // 底面/顶面各内缩几米以内（厚度 12 m，内缩不能超过 30%）
    expect(Math.abs(r.min - 1050)).toBeLessThan(3.6)
    expect(Math.abs(r.max - 1062)).toBeLessThan(3.6)
    expect(s.stats.smoothMaxShift).toBeGreaterThan(0)
    expect(s.stats.smoothTriangleCount).toBeGreaterThan(0)
  })

  it('没有底板高程时退回中段标高（两者都用于定位）', () => {
    const s = buildOrebodyScene({
      blocks: [block({ floorElevation: null, levelElevation: 980 })],
      labels: false,
      smooth: false,
    })
    const r = yRangeOf(blockGroup(s, 'B1')!)!
    expect(r.min).toBeCloseTo(980, 3)
    expect(s.stats.unlocatedCount).toBe(0)
  })

  it('既无底板也无中段 → 进未定位：不画实体（不猜标高），只留虚线轮廓', () => {
    const s = buildOrebodyScene({
      blocks: [block({ floorElevation: null, levelElevation: null })],
      labels: false,
    })
    // 没有高程 = 不知道这块矿在哪。旧实现在这里挤出个实体丢在 z=0 平面上，
    // 看起来就是"矿脉跑到世界原点去了"，比不画更误导。只剩虚线轮廓才诚实。
    expect(yRangeOf(blockGroup(s, 'B1')!)).toBeNull()
    expect(s.stats.prismCount).toBe(0)
    expect(s.stats.outlineOnlyCount).toBe(1)
    expect(s.stats.unlocatedCount).toBe(1)
    expect(s.stats.missingThicknessCount).toBe(0)
  })

  it('没有厚度只画虚线轮廓，不挤出实体', () => {
    const s = buildOrebodyScene({ blocks: [block({ thicknessVertical: null })], labels: false })
    expect(s.stats.missingThicknessCount).toBe(1)
    expect(s.stats.prismCount).toBe(0)
    expect(s.stats.outlineOnlyCount).toBe(1)
    let meshes = 0
    blockGroup(s, 'B1')!.traverse((o) => {
      if ((o as THREE.Mesh).isMesh) meshes++
    })
    expect(meshes).toBe(0)
  })

  it('相邻共边且高程一致的块：两侧内部墙都删掉', () => {
    const s = buildOrebodyScene({
      blocks: [
        block({ id: 1, blockNo: 'B1', floorElevation: 100, thicknessVertical: 10 }),
        block({
          id: 2,
          blockNo: 'B2',
          boundary: 'POLYGON((10 0 0,20 0 0,20 10 0,10 10 0,10 0 0))',
          floorElevation: 100,
          thicknessVertical: 10,
        }),
      ],
      labels: false,
    })
    expect(s.stats.prismCount).toBe(2)
    expect(s.stats.sidesRemoved).toBe(2)
  })

  it('正常块实体化：不透明且写深度（否则还是"一堆透亮的箱子"）', () => {
    const s = buildOrebodyScene({ blocks: [block()], labels: false })
    const mats: THREE.MeshStandardMaterial[] = []
    blockGroup(s, 'B1')!.traverse((o) => {
      const m = o as THREE.Mesh
      if (m.isMesh) mats.push(m.material as THREE.MeshStandardMaterial)
    })
    expect(mats).toHaveLength(1)
    expect(mats[0].transparent).toBe(false)
    expect(mats[0].depthWrite).toBe(true)
    expect(mats[0].opacity).toBe(1)
  })

  it('失格块保持半透明：作废结论不能涂成实体', () => {
    const s = buildOrebodyScene({ blocks: [block({ calcValid: false })], labels: false })
    const mats: THREE.MeshStandardMaterial[] = []
    blockGroup(s, 'B1')!.traverse((o) => {
      const m = o as THREE.Mesh
      if (m.isMesh) mats.push(m.material as THREE.MeshStandardMaterial)
    })
    expect(mats[0].transparent).toBe(true)
    expect(mats[0].depthWrite).toBe(false)
    expect(mats[0].opacity).toBeLessThan(0.5)
  })

  it('边界点不足 3 个的块段直接跳过（不画假多边形）', () => {
    const s = buildOrebodyScene({
      blocks: [block({ boundary: 'POLYGON((0 0 0,10 0 0,0 0 0))' })],
      labels: false,
    })
    expect(s.stats.prismCount).toBe(0)
    expect(blockGroup(s, 'B1')).toBeNull()
  })
})

describe('品位着色', () => {
  it('统计出本次数据的品位范围与按吨位加权平均', () => {
    const s = buildOrebodyScene({
      blocks: [
        block({ id: 1, blockNo: 'B1', grades: { Au: 1 }, tonnage: 1000 }),
        block({ id: 2, blockNo: 'B2', grades: { Au: 3 }, tonnage: 3000 }),
      ],
      element: 'Au',
      labels: false,
    })
    expect(s.stats.gradeMin).toBe(1)
    expect(s.stats.gradeMax).toBe(3)
    // (1×1000 + 3×3000) / 4000 = 2.5 —— 加权，不是 (1+3)/2=2
    expect(s.stats.avgGrade).toBeCloseTo(2.5, 6)
    expect(s.stats.tonnage).toBe(4000)
  })

  it('按品位模式：高品位与低品位颜色不同', () => {
    const s = buildOrebodyScene({
      blocks: [
        block({ id: 1, blockNo: 'B1', grades: { Au: 1 } }),
        block({ id: 2, blockNo: 'B2', grades: { Au: 5 } }),
      ],
      element: 'Au',
      labels: false,
    })
    s.setFilters({ categories: null, mode: 'grade', element: 'Au', invalidOnly: false })
    const low = meshColor(s, 'B1')
    const high = meshColor(s, 'B2')
    expect(low).not.toBeNull()
    expect(high).not.toBeNull()
    expect(low).not.toBe(high)
  })

  it('按类别模式：同类别两块同色、不同类别不同色', () => {
    const s = buildOrebodyScene({
      blocks: [
        block({ id: 1, blockNo: 'B1', reserveCategory: 'measured' }),
        block({ id: 2, blockNo: 'B2', reserveCategory: 'measured' }),
        block({ id: 3, blockNo: 'B3', reserveCategory: 'inferred' }),
      ],
      labels: false,
    })
    s.setFilters({ categories: null, mode: 'category', element: '', invalidOnly: false })
    expect(meshColor(s, 'B1')).toBe(meshColor(s, 'B2'))
    expect(meshColor(s, 'B1')).not.toBe(meshColor(s, 'B3'))
  })

  it('失格计算只上灰，不上品位色，也不进吨位', () => {
    const s = buildOrebodyScene({
      blocks: [
        block({ id: 1, blockNo: 'B1', grades: { Au: 5 }, calcValid: false, tonnage: 9999 }),
        block({ id: 2, blockNo: 'B2', grades: { Au: 1 }, calcValid: true, tonnage: 1000 }),
      ],
      element: 'Au',
      labels: false,
    })
    s.setFilters({ categories: null, mode: 'grade', element: 'Au', invalidOnly: false })
    expect(meshColor(s, 'B1')).toBe(0x475569)
    expect(s.stats.invalidCount).toBe(1)
    // 失格块吨位不能混进汇总，否则明细之和与总量对不上
    expect(s.stats.tonnage).toBe(1000)
  })

  it('该元素没化验的块段走中性灰（不塞 0 当贫矿）', () => {
    const s = buildOrebodyScene({
      blocks: [
        block({ id: 1, blockNo: 'B1', grades: {} }),
        block({ id: 2, blockNo: 'B2', grades: { Au: 4 } }),
      ],
      element: 'Au',
      labels: false,
    })
    s.setFilters({ categories: null, mode: 'grade', element: 'Au', invalidOnly: false })
    expect(meshColor(s, 'B1')).toBe(0x64748b)
  })
})

describe('筛选与提醒', () => {
  it('类别筛选只改可见性，未定位块不受中段筛选影响（没有中段筛选）', () => {
    const s = buildOrebodyScene({
      blocks: [
        block({ id: 1, blockNo: 'B1', reserveCategory: 'measured' }),
        block({ id: 2, blockNo: 'B2', reserveCategory: 'inferred' }),
      ],
      labels: false,
    })
    s.setFilters({ categories: ['measured'], mode: 'category', element: '', invalidOnly: false })
    expect(blockGroup(s, 'B1')!.visible).toBe(true)
    expect(blockGroup(s, 'B2')!.visible).toBe(false)
  })

  it('只看失格：有失格就只剩失格块', () => {
    const s = buildOrebodyScene({
      blocks: [
        block({ id: 1, blockNo: 'B1', calcValid: true }),
        block({ id: 2, blockNo: 'B2', calcValid: false }),
      ],
      labels: false,
    })
    s.setFilters({ categories: null, mode: 'category', element: '', invalidOnly: true })
    expect(blockGroup(s, 'B1')!.visible).toBe(false)
    expect(blockGroup(s, 'B2')!.visible).toBe(true)
  })

  it('重叠对去重：后端给双向数据，一对只算一次', () => {
    const s = buildOrebodyScene({
      blocks: [
        block({ id: 1, blockNo: 'B1', overlaps: [2] }),
        block({ id: 2, blockNo: 'B2', overlaps: [1] }),
      ],
      labels: false,
    })
    expect(s.stats.overlapPairCount).toBe(1)
  })
})

describe('多图层套合（同场景不能各自算原点）', () => {
  /** 一块 20×20 的地形，高程 1000~1010，覆盖块段所在区域。 */
  const terrain = {
    vertices: [
      [0, 0, 1000],
      [20, 0, 1000],
      [20, 20, 1010],
      [0, 20, 1010],
    ] as [number, number, number][],
    faces: [[0, 1, 2], [0, 2, 3]] as [number, number, number][],
  }

  it('地形与矿体在同一坐标系下对齐：地形顶点到位、棱柱底面与地形面吻合', () => {
    const s = buildOrebodyScene({ blocks: [block()], terrain, labels: false })
    expect(s.terrain).not.toBeNull()
    // 地形 group 已按原点差平移；两者都用"世界坐标 → 场景坐标"，
    // 所以同一世界点的场景坐标必须一致（容差 0.01 m 只为吸收 float 误差）
    const world = { e: 10, n: 10, z: 1050 }
    const mine = s.frame.toScene(world)
    const tg = s.terrain!.group
    const dtm = s.terrain!.frame.toScene(world)
    const corrected = new THREE.Vector3(dtm.x, dtm.y, dtm.z).add(tg.position)
    expect(corrected.x).toBeCloseTo(mine.x, 2)
    expect(corrected.y).toBeCloseTo(mine.y, 2)
    expect(corrected.z).toBeCloseTo(mine.z, 2)
  })

  it('不传地形时不画地形层，也不影响矿体', () => {
    const s = buildOrebodyScene({ blocks: [block()], labels: false })
    expect(s.terrain).toBeNull()
    expect(s.stats.terrainFaceCount).toBe(0)
    expect(s.stats.prismCount).toBe(1)
  })

  it('整片包围盒覆盖地形与矿体（相机 fit 才有意义）', () => {
    const s = buildOrebodyScene({ blocks: [block()], terrain, labels: false })
    expect(s.box.isEmpty()).toBe(false)
    expect(s.box.min.y).toBeLessThanOrEqual(1000)
    expect(s.box.max.y).toBeGreaterThanOrEqual(1062)
  })

  it('blockBox 只框矿体、比整体 box 小（聚焦取景用）', () => {
    const s = buildOrebodyScene({
      blocks: [block()],
      holes: [{ holeNo: 'ZK1', e: 400, n: 400, z: 1100, depthMax: 100 }],
      labels: false,
      holeLabels: false,
    })
    expect(s.blockBox.isEmpty()).toBe(false)
    const blockW = s.blockBox.max.x - s.blockBox.min.x
    const allW = s.box.max.x - s.box.min.x
    expect(blockW).toBeLessThan(allW)
  })

  it('地形与块段相差几百公里时不叠上去（否则相机被拉到极远、整图空白）', () => {
    // QA 占位坐标 (500000,3200000) 与实测坐标差 800 km 的真实情形
    const far = {
      vertices: [
        [500000, 3200000, 1000],
        [500020, 3200000, 1000],
        [500020, 3200020, 1010],
        [500000, 3200020, 1010],
      ] as [number, number, number][],
      faces: [[0, 1, 2], [0, 2, 3]] as [number, number, number][],
    }
    const s = buildOrebodyScene({ blocks: [block()], terrain: far, labels: false })
    expect(s.terrain).toBeNull()
    expect(s.stats.terrainSkipped).toBe(true)
    expect(s.stats.terrainAwayMetres).toBeGreaterThan(100000)
    // 关键：包围盒不能被撑爆，否则相机拉远后什么都看不见
    const size = s.box.getSize(new THREE.Vector3())
    expect(size.x).toBeLessThan(1000)
    expect(size.z).toBeLessThan(1000)
  })

  it('孔口坐标缺失的钻孔被跳过，不参与包围盒', () => {
    const s = buildOrebodyScene({
      blocks: [block()],
      holes: [
        { holeNo: 'ZK01', e: 5, n: 5, z: 1050, depthMax: 200 },
        { holeNo: 'ZK99', e: 0, n: 0, z: 0, depthMax: 200 },
      ],
      labels: false,
      holeLabels: false,
    })
    expect(s.stats.holeCount).toBe(1)
    expect(s.stats.holeSkipped).toBe(1)
    const size = s.box.getSize(new THREE.Vector3())
    expect(size.x).toBeLessThan(1000)
    expect(size.z).toBeLessThan(1000)
  })
})
