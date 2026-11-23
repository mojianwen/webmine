/**
 * 钻孔总览的三维场景构建（纯几何，不含 DOM）
 *
 * 这个文件回答一个问题：**把整个钻孔库一次摆进一个场景里，用什么画？**
 *
 * 三条取舍：
 *   ① **不取测斜轨迹，按"孔口 + 方位/倾角 + 孔深"拉直线。**
 *      总览要的是一眼看清"孔怎么分布、往哪边打、打多深"，逐孔取最小曲率轨迹是
 *      N 次请求，首屏直接卡死；真实轨迹留给单孔详情页。偏差会在孔底标出来（斜孔），
 *      用户看到"这个孔偏得厉害"就点进去看真轨迹。
 *   ② **孔口/孔底用小八面体与小球，不画圆柱管。** 200 个孔各带一根 10 面圆柱就是
 *      200×10 个面片、且互相穿插；总览阶段管子只会糊在一起。管径留给选中那一个孔。
 *   ③ **离群孔必须滤掉。** 库里真实存在过孔口在 48 km 外的残留数据（见 frame.ts），
 *      不滤的话相机会为了容纳它把整个矿区缩成一个像素。
 *
 * 坐标：所有入参是工程坐标（E/N/Z），内部用 frame 归一到场景坐标（x=东、y=高程、z=-北）。
 */

import * as THREE from 'three'
import { findOutliers, makeFrame, type LocalFrame, type WorldPoint } from './frame'
import { makeLabel } from './viewer'

export interface OverviewHole {
  id: number
  holeNo: string
  holeType: string
  collar: WorldPoint
  depthMax: number
  azimuth: number
  dip: number
  /** 后端标记的"超范围/异常孔"，用警示色画 */
  isOutOfRange?: boolean
}

/** 一根孔在总览里被推算出来的几何信息（孔底坐标、偏移量）。 */
export interface HoleTraceInfo {
  holeId: number
  holeNo: string
  holeType: string
  collar: WorldPoint
  end: WorldPoint
  depthMax: number
  azimuth: number
  dip: number
  /** 孔底标高 */
  endZ: number
  /** 孔底相对孔口的水平偏移（m） */
  deviation: number
}

export type SnapKind = 'collar' | 'bottom'
export interface SnapPoint {
  holeId: number
  holeNo: string
  kind: SnapKind
  world: WorldPoint
}

export interface HoleOverviewStats {
  holeCount: number
  /** 因离群被丢弃的孔数（>0 时界面上必须提示） */
  droppedCount: number
  totalLength: number
  maxDepth: number
  minCollarZ: number
  maxCollarZ: number
  verticalCount: number
  inclinedCount: number
  outOfRangeCount: number
  /** 东西向跨度 / 南北向跨度（m），用于"这个库有多大"的一句话 */
  spanE: number
  spanN: number
}

export interface HoleOverviewScene {
  group: THREE.Group
  box: THREE.Box3
  frame: LocalFrame
  traces: Map<number, HoleTraceInfo>
  nodes: Map<number, THREE.Group>
  snaps: SnapPoint[]
  stats: HoleOverviewStats
  /** 孔号标签（默认不建：先建 200 个 canvas 是白花钱，用户要开才建） */
  setLabelsVisible(v: boolean): void
  /** 高亮一个孔：它变亮、其余降透明；传 null 恢复。 */
  highlight(id: number | null): void
  /** 某个孔的场景包围盒（相机定位用），孔不存在返回 null。 */
  boxOf(id: number): THREE.Box3 | null
  /** 从拾取命中的对象往上找孔 id。 */
  holeIdOf(obj: THREE.Object3D | null): number | null
  /** 标记半径（米）：孔口环/孔底盘的初始尺寸，也用于相机贴脸保护。 */
  readonly markerRadius: number
  /**
   * 按相机换算"屏幕恒定粗细"，每帧渲染前调用。
   *
   * 管状柱的半径若写成固定米数，拉远到整库视角就细成一条看不见的线；按像素给，
   * 不管远近都是 3~4 px，符合"钻孔在图上该有多粗"的直觉。
   */
  updateScreenScale(camera: THREE.PerspectiveCamera, heightPx: number): void
  dispose(): void
}

const COLOR_VERTICAL = 0x22d3ee
const COLOR_INCLINED = 0xa78bfa
const COLOR_WARN = 0xf59e0b
const COLOR_SELECTED = 0xfde047
/** 未选中时的透明度：既保留"整库分布"的观感，又让选中的孔跳出来。 */
const DIM_OPACITY = 0.22

const clamp = (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, v))

/* ---- 屏幕恒定粗细（像素半径）：孔身 / 孔口环 / 孔底盘 / 选中辉光 ---- */
const BODY_PX = 2.6
const RING_PX = 5.6
const DISC_PX = 3.6
/** 选中辉光半径 = 孔身半径 × 该倍数 */
const HALO_SCALE = 2.6

/** 复用朝向基准向量：200 个孔各 new 一个就是 400 个临时对象 */
const UP = new THREE.Vector3(0, 1, 0)
const Z_AXIS = new THREE.Vector3(0, 0, 1)

/** 一个孔的可见部件（每帧只需要改 scale 里的 x/z，长度与朝向是固定的） */
interface HoleSkin {
  body: THREE.Mesh
  ring: THREE.Mesh
  disc: THREE.Mesh | null
  mid: THREE.Vector3
  len: number
}

/**
 * 给单位圆柱烘一层顶点色，做出"越深越暗"的进深提示。
 *
 * 局部 +Y 经 quaternion 旋转后指向**孔底**（旋转基准是 collar→foot 方向），
 * 所以 +Y 端压暗、-Y 端（孔口）最亮。`MeshBasicMaterial` 会拿顶点色乘材质色，
 * 因此高亮时只改 `material.color`，不必重算顶点色。
 */
function applyDepthShade(geo: THREE.CylinderGeometry) {
  const pos = geo.getAttribute('position') as THREE.BufferAttribute
  const colors = new Float32Array(pos.count * 3)
  for (let i = 0; i < pos.count; i++) {
    // y ∈ [-0.5, 0.5] → k ∈ [1.0, 0.45]，孔底端压到 45%（够看出进深，又不至于断成两截）
    const k = 1 - (pos.getY(i) + 0.5) * 0.55
    colors[i * 3] = k
    colors[i * 3 + 1] = k
    colors[i * 3 + 2] = k
  }
  geo.setAttribute('color', new THREE.BufferAttribute(colors, 3))
}

/**
 * 直孔推算的孔底世界坐标（与 hole-scene.ts 的 straightCurve 同一口径）。
 *
 * dip 是**倾角**，向下为负（-90 = 竖直）。所以 theta = 90 - |dip| 是"偏离竖直方向的角度"。
 * 写成显式公式而不是复用 CatmullRomCurve3，是因为总览里要算 200 次、还要拿它做吸附点。
 */
export function straightEndPoint(hole: {
  collar: WorldPoint
  depthMax: number
  azimuth: number
  dip: number
}): WorldPoint {
  const theta = ((90 - Math.abs(hole.dip)) * Math.PI) / 180
  const phi = (hole.azimuth * Math.PI) / 180
  const d = hole.depthMax
  return {
    e: hole.collar.e + d * Math.sin(theta) * Math.sin(phi),
    n: hole.collar.n + d * Math.sin(theta) * Math.cos(phi),
    z: hole.collar.z - d * Math.cos(theta),
  }
}

export function buildHoleOverview(
  holes: OverviewHole[],
  opts: { labels?: boolean } = {},
): HoleOverviewScene {
  const group = new THREE.Group()
  group.name = 'hole-overview'

  /* ---- ① 离群过滤：先按孔口点做，别让一个 48 km 外的残留把整库缩成一个点 ---- */
  const collarPts = holes.map((h) => h.collar)
  const { kept, dropped } = findOutliers(collarPts)
  const keptSet = new Set(kept)
  const visible = holes.filter((h) => keptSet.has(h.collar))

  /* ---- ② 局部原点取包围盒中心：总览没有"第一个孔口"这种天然锚点 ---- */
  let minE = Infinity, maxE = -Infinity, minN = Infinity, maxN = -Infinity, minZ = Infinity
  for (const h of visible) {
    minE = Math.min(minE, h.collar.e)
    maxE = Math.max(maxE, h.collar.e)
    minN = Math.min(minN, h.collar.n)
    maxN = Math.max(maxN, h.collar.n)
    minZ = Math.min(minZ, h.collar.z)
  }
  const hasAny = Number.isFinite(minE)
  const originE = hasAny ? (minE + maxE) / 2 : 0
  const originN = hasAny ? (minN + maxN) / 2 : 0
  const originZ = hasAny ? minZ : 0
  const frame = makeFrame([{ e: originE, n: originN, z: originZ }])

  const spanE = hasAny ? maxE - minE : 0
  const spanN = hasAny ? maxN - minN : 0
  const diag = Math.hypot(spanE, spanN) || 100
  // 标记尺寸跟着矿区跨度走：500 m 的库用 5 m 的八面体，5 km 的库封顶 10 m，
  // 但绝不小于 2 m——否则 200 个孔口在整库视角下只是几个像素的点，既看不清也点不中。
  const markerRadius = clamp(diag * 0.01, 2, 10)

  /* ---- ② 共享几何：200 个孔共用 4 份，只做缩放与旋转 ---- */
  // 单位圆柱：沿 +Y、高 1、半径 1。每根孔只改 scale 与 quaternion，不新建顶点缓冲。
  const bodyGeo = new THREE.CylinderGeometry(1, 1, 1, 10, 3, true)
  applyDepthShade(bodyGeo)
  const ringGeo = new THREE.TorusGeometry(1, 0.26, 6, 18)
  const discGeo = new THREE.CircleGeometry(1, 14)
  const haloGeo = new THREE.CylinderGeometry(1, 1, 1, 12, 1, true)

  const traces = new Map<number, HoleTraceInfo>()
  const nodes = new Map<number, THREE.Group>()
  const skins: HoleSkin[] = []
  const snaps: SnapPoint[] = []
  const disposables: { dispose(): void }[] = [bodyGeo, ringGeo, discGeo, haloGeo]

  let totalLength = 0
  let maxDepth = 0
  let verticalCount = 0
  let inclinedCount = 0
  let outOfRangeCount = 0
  let maxCollarZ = -Infinity

  for (const h of visible) {
    const end = straightEndPoint(h)
    const deviation = Math.hypot(end.e - h.collar.e, end.n - h.collar.n)
    const isVertical = Math.abs(h.dip) >= 89.999
    const baseColor = h.isOutOfRange ? COLOR_WARN : isVertical ? COLOR_VERTICAL : COLOR_INCLINED

    totalLength += h.depthMax
    maxDepth = Math.max(maxDepth, h.depthMax)
    maxCollarZ = Math.max(maxCollarZ, h.collar.z)
    if (isVertical) verticalCount++
    else inclinedCount++
    if (h.isOutOfRange) outOfRangeCount++

    const node = new THREE.Group()
    node.name = `hole-${h.holeNo}`
    node.userData.holeId = h.id
    node.userData.baseColor = baseColor

    const a = frame.toScene(h.collar)
    const b = frame.toScene(end)
    const p0 = new THREE.Vector3(a.x, a.y, a.z)
    const p1 = new THREE.Vector3(b.x, b.y, b.z)

    const axis = new THREE.Vector3().subVectors(p1, p0)
    const len = Math.max(axis.length(), 1e-3)
    const dir = axis.clone().normalize()
    const mid = new THREE.Vector3().addVectors(p0, p1).multiplyScalar(0.5)

    // 孔身：管状柱（共享单位圆柱 + 缩放/旋转）。比 1px 的线有体积感，够 200 孔的量级
    const bodyMat = new THREE.MeshBasicMaterial({
      color: baseColor,
      vertexColors: true,
      transparent: true,
      opacity: 0.96,
    })
    const body = new THREE.Mesh(bodyGeo, bodyMat)
    body.position.copy(mid)
    body.quaternion.setFromUnitVectors(UP, dir)
    body.userData.holeId = h.id
    body.userData.part = 'trace'
    node.add(body)
    disposables.push(bodyMat)

    // 孔口环与孔底盘共用一个材质：高亮时一起变色，少 200 份材质
    const accentMat = new THREE.MeshBasicMaterial({
      color: baseColor,
      transparent: true,
      opacity: 1,
      side: THREE.DoubleSide,
    })
    const ring = new THREE.Mesh(ringGeo, accentMat)
    ring.position.copy(p0)
    ring.quaternion.setFromUnitVectors(Z_AXIS, dir)
    ring.userData.holeId = h.id
    ring.userData.part = 'collar'
    node.add(ring)

    // 孔底盘只在"有深度"时画：斜孔的孔底比孔口更值得看（偏移量）
    let disc: THREE.Mesh | null = null
    if (h.depthMax > 0) {
      disc = new THREE.Mesh(discGeo, accentMat)
      disc.position.copy(p1)
      disc.quaternion.copy(ring.quaternion)
      disc.userData.holeId = h.id
      disc.userData.part = 'bottom'
      node.add(disc)
    }
    disposables.push(accentMat)
    // 初始尺寸：在第一次 updateScreenScale 之前也不该是一根 1 m 粗的柱子
    // （样张/演示页直接用了这个场景，不一定有帧回调）
    const r0 = Math.max(diag * 0.0006, 1e-4)
    body.scale.set(r0, len, r0)
    ring.scale.setScalar(r0 * (RING_PX / BODY_PX))
    disc?.scale.setScalar(r0 * (DISC_PX / BODY_PX))
    skins.push({ body, ring, disc, mid, len })

    group.add(node)
    nodes.set(h.id, node)
    traces.set(h.id, {
      holeId: h.id,
      holeNo: h.holeNo,
      holeType: h.holeType,
      collar: h.collar,
      end,
      depthMax: h.depthMax,
      azimuth: h.azimuth,
      dip: h.dip,
      endZ: end.z,
      deviation,
    })
    snaps.push({ holeId: h.id, holeNo: h.holeNo, kind: 'collar', world: h.collar })
    if (h.depthMax > 0) snaps.push({ holeId: h.id, holeNo: h.holeNo, kind: 'bottom', world: end })
  }

  /* ---- ③ 孔号标签：懒建。总览阶段 200 个标签只会糊成一片，默认不建 ---- */
  const labelGroup = new THREE.Group()
  labelGroup.name = 'hole-labels'
  labelGroup.visible = false
  group.add(labelGroup)
  let labelsBuilt = false
  let labelsFailed = false
  const labelSize = clamp(diag * 0.006, 3, 12)

  function buildLabels() {
    if (labelsBuilt || labelsFailed) return
    try {
      for (const h of visible) {
        const s = frame.toScene(h.collar)
        const label = makeLabel(h.holeNo, { size: labelSize, color: '#cbd5e1' })
        label.position.set(s.x, s.y + labelSize * 1.4, s.z)
        label.userData.holeId = h.id
        labelGroup.add(label)
      }
      labelsBuilt = true
    } catch {
      // 无 2D 画布（jsdom / 极端降级环境）：静默放弃标签，几何照画
      labelsFailed = true
    }
  }
  if (opts.labels) {
    buildLabels()
    labelGroup.visible = labelsBuilt
  }

  const box = new THREE.Box3().setFromObject(group)

  /* ---- ④ 选中辉光：全局一个复用体，只有被选中时才可见（不选中时零开销） ---- */
  const haloMat = new THREE.MeshBasicMaterial({
    color: COLOR_SELECTED,
    transparent: true,
    opacity: 0.26,
    depthWrite: false,
    blending: THREE.AdditiveBlending,
    side: THREE.DoubleSide,
  })
  const halo = new THREE.Mesh(haloGeo, haloMat)
  halo.name = 'hole-halo'
  halo.visible = false
  halo.renderOrder = 2
  // 不参与包围盒计算，否则未选中时那根单位圆柱会挂在原点附近干扰视野
  halo.scale.setScalar(0)
  group.add(halo)

  const haloMid = new THREE.Vector3()
  let haloLen = 1

  const stats: HoleOverviewStats = {
    holeCount: visible.length,
    droppedCount: dropped.length,
    totalLength,
    maxDepth,
    minCollarZ: hasAny ? minZ : 0,
    maxCollarZ: Number.isFinite(maxCollarZ) ? maxCollarZ : 0,
    verticalCount,
    inclinedCount,
    outOfRangeCount,
    spanE,
    spanN,
  }

  let selectedId: number | null = null

  /** 改一个孔所有部件的颜色/透明度（基点、线、孔底统一处理）。 */
  function paint(node: THREE.Group, color: number, opacity: number) {
    node.traverse((obj) => {
      const mat = (obj as THREE.Mesh).material as THREE.Material | undefined
      if (!mat || Array.isArray(mat)) return
      const anyMat = mat as THREE.Material & { color?: THREE.Color; opacity: number; transparent: boolean }
      if (anyMat.color) anyMat.color.setHex(color)
      anyMat.transparent = true
      anyMat.opacity = opacity
      // Sprite 的透明是"文本遮罩"，压到 0.22 会连字都看不清，标签不进这套调色
      anyMat.needsUpdate = true
    })
  }

  return {
    group,
    box,
    frame,
    traces,
    nodes,
    snaps,
    stats,
    markerRadius,
    setLabelsVisible(v: boolean) {
      if (v && !labelsBuilt) buildLabels()
      labelGroup.visible = v && labelsBuilt && !labelsFailed
    },
    highlight(id: number | null) {
      selectedId = id
      for (const [holeId, node] of nodes) {
        const base = (node.userData.baseColor as number) ?? COLOR_VERTICAL
        if (selectedId === null) paint(node, base, 1)
        else if (holeId === selectedId) paint(node, COLOR_SELECTED, 1)
        else paint(node, base, DIM_OPACITY)
      }
      const skin = selectedId === null ? undefined : skins.find((s) => s.body.userData.holeId === selectedId)
      if (!skin) {
        halo.visible = false
        return
      }
      // 位置与朝向一次性写好；粗细由 updateScreenScale 每帧跟着相机算
      halo.position.copy(skin.mid)
      halo.quaternion.copy(skin.body.quaternion)
      haloMid.copy(skin.mid)
      haloLen = skin.len
      halo.scale.set(BODY_PX * HALO_SCALE * 0.02, haloLen, BODY_PX * HALO_SCALE * 0.02)
      halo.visible = true
    },
    updateScreenScale(camera: THREE.PerspectiveCamera, heightPx: number) {
      // 1 px 在该距离下等于多少米：可见高度 = 2·d·tan(fov/2)，再除以画布像素高
      const worldPerPxAt = (d: number) => (2 * d * Math.tan((camera.fov * Math.PI) / 360)) / Math.max(heightPx, 1)
      for (const s of skins) {
        const k = worldPerPxAt(camera.position.distanceTo(s.mid))
        const r = Math.max(BODY_PX * k, 1e-4)
        s.body.scale.set(r, s.len, r)
        s.ring.scale.setScalar(Math.max(RING_PX * k, 1e-4))
        s.disc?.scale.setScalar(Math.max(DISC_PX * k, 1e-4))
      }
      if (halo.visible) {
        const k = worldPerPxAt(camera.position.distanceTo(haloMid))
        const r = Math.max(BODY_PX * HALO_SCALE * k, 1e-4)
        halo.scale.set(r, haloLen, r)
      }
    },
    boxOf(id: number) {
      if (!traces.has(id)) return null
      const node = nodes.get(id)
      if (!node) return null
      const b = new THREE.Box3().setFromObject(node)
      // 线是零厚度，Box3 只有一条线段；给一点余量，避免相机贴到孔上
      const pad = Math.max(markerRadius * 4, b.isEmpty() ? markerRadius : b.getSize(new THREE.Vector3()).length() * 0.25)
      return b.expandByScalar(pad)
    },
    holeIdOf(obj: THREE.Object3D | null) {
      let cur: THREE.Object3D | null = obj
      for (let i = 0; i < 4 && cur; i++) {
        if (typeof cur.userData?.holeId === 'number') return cur.userData.holeId as number
        cur = cur.parent
      }
      return null
    },
    dispose() {
      group.traverse((obj) => {
        const mesh = obj as THREE.Mesh
        if (mesh.geometry) mesh.geometry.dispose()
        const m = mesh.material
        const disposeMat = (x: THREE.Material) => {
          const map = (x as THREE.SpriteMaterial).map
          if (map) map.dispose()
          x.dispose()
        }
        if (Array.isArray(m)) m.forEach(disposeMat)
        else if (m) disposeMat(m)
      })
      disposables.forEach((d) => d.dispose())
      group.clear()
      nodes.clear()
      traces.clear()
      snaps.length = 0
    },
  }
}
