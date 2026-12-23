import { describe, expect, it } from 'vitest'
import * as THREE from 'three'
import { buildHoleOverview, straightEndPoint, type OverviewHole } from './hole-overview'

/**
 * 钻孔总览的几何测试。
 *
 * 钉住四件事：孔底推算的口径（方位/倾角/深度）、离群孔过滤、高亮的"一黑其余变淡"、
 * 以及"某个孔的包围盒真的包住整根孔"（相机定位靠它，算错就飞到别处去）。
 *
 * 视觉口径是**简洁专业风（工程制图）**：细杆 + 孔口空心圆 + 孔底实心点 + 50 m 刻度。
 * 换风格就要同步改这里的断言——否则测试锁住的是上一套视觉，改完之后"全绿"却已经不是想要的样子。
 */
function hole(over: Partial<OverviewHole> = {}): OverviewHole {
  return {
    id: 1,
    holeNo: 'ZK-001',
    holeType: 'vertical',
    collar: { e: 500000, n: 3200000, z: 1200 },
    depthMax: 100,
    azimuth: 0,
    dip: -90,
    ...over,
  }
}

function mats(scene: ReturnType<typeof buildHoleOverview>, id: number): { color: number; opacity: number }[] {
  const out: { color: number; opacity: number }[] = []
  scene.nodes.get(id)?.traverse((obj) => {
    const m = (obj as THREE.Mesh).material as THREE.MeshBasicMaterial | undefined
    if (m && !Array.isArray(m) && m.color) out.push({ color: m.color.getHex(), opacity: m.opacity })
  })
  return out
}

const partOf = (scene: ReturnType<typeof buildHoleOverview>, id: number, name: string) =>
  scene.nodes.get(id)!.children.find((c) => c.userData.part === name) as THREE.Mesh

describe('孔底推算（孔口 + 方位/倾角 + 孔深）', () => {
  it('直孔（dip=-90）：孔底正下方，标高减孔深，无水平偏移', () => {
    const end = straightEndPoint({ collar: { e: 1, n: 2, z: 1200 }, depthMax: 100, azimuth: 45, dip: -90 })
    expect(end.e).toBeCloseTo(1, 6)
    expect(end.n).toBeCloseTo(2, 6)
    expect(end.z).toBeCloseTo(1100, 6)
  })

  it('斜孔 45°、方位 0°（正北）：水平偏移 = 深度 × sin45，向北', () => {
    const end = straightEndPoint({ collar: { e: 1, n: 2, z: 1200 }, depthMax: 100, azimuth: 0, dip: -45 })
    const off = 100 * Math.sin(Math.PI / 4)
    expect(end.e).toBeCloseTo(1, 6)
    expect(end.n).toBeCloseTo(2 + off, 6)
    expect(end.z).toBeCloseTo(1200 - off, 6)
  })

  it('斜孔方位 90°（正东）：偏移落在 E 上', () => {
    const end = straightEndPoint({ collar: { e: 0, n: 0, z: 0 }, depthMax: 100, azimuth: 90, dip: -60 })
    const off = 100 * Math.sin(Math.PI / 6)
    expect(end.e).toBeCloseTo(off, 6)
    expect(end.n).toBeCloseTo(0, 6)
  })
})

describe('总览统计', () => {
  it('孔数 / 直斜孔计数 / 总进尺 / 最大孔深', () => {
    const scene = buildHoleOverview([
      hole({ id: 1, holeNo: 'ZK-001', depthMax: 100 }),
      hole({ id: 2, holeNo: 'ZK-002', depthMax: 300, holeType: 'inclined', dip: -60, azimuth: 90 }),
      hole({ id: 3, holeNo: 'ZK-003', depthMax: 200 }),
    ])
    expect(scene.stats.holeCount).toBe(3)
    expect(scene.stats.verticalCount).toBe(2)
    expect(scene.stats.inclinedCount).toBe(1)
    expect(scene.stats.totalLength).toBeCloseTo(600, 6)
    expect(scene.stats.maxDepth).toBeCloseTo(300, 6)
    scene.dispose()
  })

  it('空库不抛错，统计全 0', () => {
    const scene = buildHoleOverview([])
    expect(scene.stats.holeCount).toBe(0)
    expect(scene.box.isEmpty()).toBe(true)
    expect(scene.snaps).toHaveLength(0)
    expect(() => scene.dispose()).not.toThrow()
  })

  it('48 km 外的残留孔被剔掉，并在 droppedCount 里报出来', () => {
    const holes = Array.from({ length: 10 }, (_, i) =>
      hole({ id: i + 1, holeNo: `ZK-${i + 1}`, collar: { e: 500000 + i * 50, n: 3200000, z: 1200 } }),
    )
    holes.push(hole({ id: 99, holeNo: 'ZK-FAR', collar: { e: 548000, n: 3200000, z: 1200 } }))
    const scene = buildHoleOverview(holes)
    expect(scene.stats.holeCount).toBe(10)
    expect(scene.stats.droppedCount).toBe(1)
    expect(scene.traces.has(99)).toBe(false)
    scene.dispose()
  })

  it('超范围孔单独计数（用警示色画）', () => {
    const scene = buildHoleOverview([hole({ id: 1, isOutOfRange: true })])
    expect(scene.stats.outOfRangeCount).toBe(1)
    const colors = mats(scene, 1).map((m) => m.color)
    expect(colors).toContain(0xdc2626)
    scene.dispose()
  })
})

describe('吸附点与高亮', () => {
  it('每孔两个吸附点（孔口 + 孔底）；无深度的孔只有孔口', () => {
    const scene = buildHoleOverview([hole({ id: 1, depthMax: 100 }), hole({ id: 2, depthMax: 0 })])
    expect(scene.snaps.filter((s) => s.holeId === 1)).toHaveLength(2)
    expect(scene.snaps.filter((s) => s.holeId === 2)).toHaveLength(1)
    scene.dispose()
  })

  it('高亮：选中的孔变墨黑并满亮，其余孔身降到 0.62、孔口/孔底降到 0.5；传 null 全部恢复', () => {
    const scene = buildHoleOverview([
      hole({ id: 1, holeNo: 'ZK-001', collar: { e: 500000, n: 3200000, z: 1200 } }),
      hole({ id: 2, holeNo: 'ZK-002', collar: { e: 500100, n: 3200000, z: 1200 } }),
    ])
    scene.highlight(1)
    const selBody = partOf(scene, 1, 'trace').material as THREE.MeshBasicMaterial
    const selCollar = partOf(scene, 1, 'collar').material as THREE.MeshBasicMaterial
    expect(selBody.color.getHex()).toBe(0x0f172a)
    expect(selCollar.color.getHex()).toBe(0x0f172a)
    expect(selBody.opacity).toBe(1)

    const dimBody = partOf(scene, 2, 'trace').material as THREE.MeshBasicMaterial
    const dimCollar = partOf(scene, 2, 'collar').material as THREE.MeshBasicMaterial
    expect(dimBody.opacity).toBeCloseTo(0.62, 6)
    expect(dimCollar.opacity).toBeCloseTo(0.5, 6)
    // 压淡不等于变色：没选中的孔必须回到自己的本色（直孔蓝）
    expect(dimBody.color.getHex()).toBe(0x1d4ed8)

    scene.highlight(null)
    expect(dimBody.opacity).toBe(1)
    expect(dimCollar.opacity).toBe(1)
    scene.dispose()
  })

  it('holeIdOf 从子对象往上找到孔 id', () => {
    const scene = buildHoleOverview([hole({ id: 7 })])
    const node = scene.nodes.get(7)!
    const collar = node.children.find((c) => c.userData.part === 'collar')!
    expect(scene.holeIdOf(collar)).toBe(7)
    expect(scene.holeIdOf(null)).toBeNull()
    scene.dispose()
  })

  it('boxOf 包住孔口与孔底；未知孔返回 null', () => {
    const scene = buildHoleOverview([hole({ id: 1, collar: { e: 0, n: 0, z: 1000 }, depthMax: 200 })])
    const b = scene.boxOf(1)!
    expect(b.min.y).toBeLessThanOrEqual(-200) // 场景 y = Z - originZ，孔底在 -200
    expect(b.max.y).toBeGreaterThanOrEqual(0)
    expect(scene.boxOf(12345)).toBeNull()
    scene.dispose()
  })
})

describe('标签降级', () => {
  it('无 2D 画布（jsdom）时开标签不抛错，也不显示空标签组', () => {
    const scene = buildHoleOverview([hole({ id: 1 })])
    expect(() => scene.setLabelsVisible(true)).not.toThrow()
    const labelGroup = scene.group.children.find((c) => c.name === 'hole-labels')!
    expect(labelGroup.visible).toBe(false)
    scene.dispose()
  })
})

describe('孔身渲染（细杆 / 孔口空心圆 / 孔底实心点 / 刻度）', () => {
  const twoHoles = () =>
    buildHoleOverview([
      hole({ id: 1, holeNo: 'ZK-001', collar: { e: 0, n: 0, z: 1000 }, depthMax: 100 }),
      hole({ id: 2, holeNo: 'ZK-002', collar: { e: 200, n: 0, z: 1000 }, depthMax: 80 }),
    ])

  it('孔身是圆柱、孔口是空心圆环、孔底是球点；几何在孔之间共享（200 孔不新建 200 份顶点缓冲）', () => {
    const scene = twoHoles()
    const body1 = partOf(scene, 1, 'trace')
    const body2 = partOf(scene, 2, 'trace')
    expect(body1.geometry.type).toBe('CylinderGeometry')
    expect(body1.geometry).toBe(body2.geometry)
    const collar = partOf(scene, 1, 'collar')
    expect(collar.geometry.type).toBe('RingGeometry')
    // 空心圆：内径 1、外径 1.55 —— 换成实心圆会像"孔口盖了个塞子"
    const ring = collar.geometry as THREE.RingGeometry
    expect(ring.parameters.innerRadius).toBeCloseTo(1, 6)
    expect(ring.parameters.outerRadius).toBeCloseTo(1.55, 6)
    expect(partOf(scene, 1, 'bottom').geometry.type).toBe('SphereGeometry')
    scene.dispose()
  })

  it('孔深为 0 时只画孔口圆，不画孔底点（避免一个孤零零的圆点）', () => {
    const scene = buildHoleOverview([hole({ id: 3, depthMax: 0 })])
    const parts = scene.nodes.get(3)!.children.map((c) => c.userData.part)
    expect(parts).toContain('collar')
    expect(parts).not.toContain('bottom')
    scene.dispose()
  })

  it('柱高等于孔深，柱心在孔口与孔底的中点', () => {
    const scene = twoHoles()
    const body = partOf(scene, 1, 'trace')
    expect(body.scale.y).toBeCloseTo(100, 6)
    // 直孔：孔口 y 与孔底 y 的中点在上下各一半
    const collar = partOf(scene, 1, 'collar')
    const bottom = partOf(scene, 1, 'bottom')
    expect(body.position.y).toBeCloseTo((collar.position.y + bottom.position.y) / 2, 6)
    scene.dispose()
  })

  it('孔身是纯色细杆，不烘深度渐变色（制图风靠 50 m 刻度读深度，不靠明暗）', () => {
    const scene = twoHoles()
    const body = partOf(scene, 1, 'trace')
    expect(body.geometry.getAttribute('color')).toBeUndefined()
    expect((body.material as THREE.MeshBasicMaterial).vertexColors).toBe(false)
    scene.dispose()
  })

  it('50 m 刻度：深度 100 m 的孔有一道；关掉后整批刻度不显示', () => {
    const scene = buildHoleOverview([hole({ id: 1, depthMax: 100 })])
    const ticks = scene.group.children.find((c) => c.name === 'hole-ticks') as THREE.InstancedMesh
    expect(ticks).toBeTruthy()
    // 100 m 只放 50 m 那一道：最后一道要留 35% 步长的余量，否则会贴在孔底"溢出"
    expect(ticks.count).toBe(1)
    expect(ticks.visible).toBe(true)
    scene.setTicksVisible(false)
    expect(ticks.visible).toBe(false)
    scene.dispose()
  })

  it('地面网格与标高标尺不撑大包围盒（否则相机为了容纳网格会把孔缩成一小团）', () => {
    const scene = twoHoles()
    const ground = scene.group.children.find((c) => c.name === 'hole-ground')!
    expect(ground).toBeTruthy()
    const groundW = new THREE.Box3().setFromObject(ground).max.x * 2
    const holeW = scene.box.max.x - scene.box.min.x
    // 网格确实铺得比孔宽（否则这条测试本身没有意义）
    expect(groundW).toBeGreaterThan(holeW)
    // 包围盒只由孔口/孔底决定：200 m 间距 + 两侧各一点标记余量
    expect(holeW).toBeLessThan(210)
    scene.dispose()
  })

  it('updateScreenScale：世界半径与相机距离成正比（屏幕恒定粗细的逆运算）', () => {
    const scene = twoHoles()
    const cam = new THREE.PerspectiveCamera(42, 1, 0.5, 20000)
    cam.position.set(0, 0, 0)
    scene.updateScreenScale(cam, 900)

    const b1 = partOf(scene, 1, 'trace')
    const b2 = partOf(scene, 2, 'trace')
    const d1 = cam.position.distanceTo(b1.position)
    const d2 = cam.position.distanceTo(b2.position)
    expect(b1.scale.x).toBeGreaterThan(0)
    // 同一套 fov/画布高下，近的孔世界半径必须更小，且比值正好是距离比
    expect(b2.scale.x / b1.scale.x).toBeCloseTo(d2 / d1, 3)
    // 换更大的画布（像素更密）→ 同样的像素粗细对应更小的世界半径
    const r1 = b1.scale.x
    scene.updateScreenScale(cam, 1800)
    expect(b1.scale.x).toBeCloseTo(r1 / 2, 6)
    scene.dispose()
  })

  it('选中：拉出投影虚线（孔底垂直落地 + 横到孔口正下方）；取消选中即清空', () => {
    const scene = twoHoles()
    const selGroup = () => scene.group.children.find((c) => c.name === 'hole-selection')!
    expect(selGroup().children).toHaveLength(0)

    // 直孔（偏移 0）：只画"孔底 → 地面"那一条，不画水平虚线也不标偏移量
    scene.highlight(2)
    expect(selGroup().children.filter((c) => c.type === 'Line')).toHaveLength(1)

    scene.highlight(null)
    expect(selGroup().children).toHaveLength(0)
    scene.dispose()
  })

  it('斜孔选中：竖直 + 水平两条虚线，落点小圆点在承影面上', () => {
    const scene = buildHoleOverview([
      hole({ id: 1, collar: { e: 0, n: 0, z: 1000 }, depthMax: 200, dip: -60, azimuth: 90, holeType: 'inclined' }),
    ])
    scene.highlight(1)
    const kids = scene.group.children.find((c) => c.name === 'hole-selection')!.children
    // 竖直虚线 + 水平虚线 + 落点小圆点（标签在 jsdom 里建不出来，跳过）
    expect(kids.filter((c) => c.type === 'Line')).toHaveLength(2)
    expect(kids.filter((c) => c.type === 'Mesh')).toHaveLength(1)
    // 落点落在承影面（整库最低孔底）上，不是孔底高度
    const foot = kids.find((c) => c.type === 'Mesh')!
    expect(foot.position.y).toBeCloseTo(scene.box.min.y, 6)
    scene.dispose()
  })
})
