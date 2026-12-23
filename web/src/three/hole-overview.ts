/**
 * 钻孔总览的三维场景构建（纯几何，不含 DOM）
 *
 * 这个文件回答一个问题：**把整个钻孔库一次摆进一个场景里，用什么画？**
 *
 * 视觉口径：**简洁专业风 · 工程制图**（2026-11 定稿，见 demo/hole-styles.ts 的 C 方案）
 *   —— 白纸底、2.3 px 细杆、孔口空心圆、孔底实心点、50 m 一道"卷尺"刻度、标高标尺；
 *   选中变墨黑 + 拉出投影虚线标偏移量。
 *   为什么不用写实/发光那两套：这一页是天天坐着看的作业界面，不是汇报配图。制图符号与
 *   右侧表格、CAD 出图是同一套语言（空心圆=孔口、实心点=孔底、点划线=投影），读图成本最低；
 *   白底截屏进报告、打印出来也不失真。
 *
 * 三条几何取舍：
 *   ① **不取测斜轨迹，按"孔口 + 方位/倾角 + 孔深"拉直线。**
 *      总览要的是一眼看清"孔怎么分布、往哪边打、打多深"，逐孔取最小曲率轨迹是
 *      N 次请求，首屏直接卡死；真实轨迹留给单孔详情页。偏差会在孔底标出来（斜孔），
 *      用户看到"这个孔偏得厉害"就点进去看真轨迹。
 *   ② **孔身是"屏幕恒定粗细"的细管，不是固定米数的柱。** 半径若写成米，拉远到整库视角
 *      就细成看不见的线、拉近又粗成管子；按像素给（2.3 px），远近都符合"钻孔在图上该多粗"。
 *   ③ **离群孔必须滤掉。** 库里真实存在过孔口在 48 km 外的残留数据（见 frame.ts），
 *      不滤的话相机会为了容纳它把整个矿区缩成一个像素。
 *
 * 坐标：所有入参是工程坐标（E/N/Z），内部用 frame 归一到场景坐标（x=东、y=高程、z=-北）。
 */

import * as THREE from 'three'
import { findOutliers, makeFrame, type LocalFrame, type WorldPoint } from './frame'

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
  /** 孔深刻度环（50 m 一道）。孔密的时候关掉能少一大片横纹。 */
  setTicksVisible(v: boolean): void
  /**
   * 标高标尺。俯视下它退化成一根线+一堆重叠数字（且与左下角图例打架），
   * 所以按视角关掉——平面图本来就没有"立面标尺"这回事。
   */
  setRulerVisible(v: boolean): void
  /** 高亮一个孔：它变墨黑并拉出投影虚线，其余降透明；传 null 恢复。 */
  highlight(id: number | null): void
  /** 某个孔的场景包围盒（相机定位用），孔不存在返回 null。 */
  boxOf(id: number): THREE.Box3 | null
  /** 从拾取命中的对象往上找孔 id。 */
  holeIdOf(obj: THREE.Object3D | null): number | null
  /** 标记半径（米）：孔口环/孔底点的初始尺寸，也用于相机贴脸保护。 */
  readonly markerRadius: number
  /**
   * 按相机换算"屏幕恒定粗细"，每帧渲染前调用。
   *
   * 除了孔身/孔口/孔底，孔号、标尺、刻度环、选中标签也在这里按像素还原——
   * 它们一旦写死世界尺寸，缩放到整库视角就全糊成一片。
   */
  updateScreenScale(camera: THREE.PerspectiveCamera, heightPx: number): void
  dispose(): void
}

/* ---- 制图口径的调色板：与页面图例、表格里的强调色是同一套 ---- */
const COLOR_VERTICAL = 0x1d4ed8 // 蓝：直孔
const COLOR_INCLINED = 0x5b21b6 // 紫：斜孔
const COLOR_WARN = 0xdc2626 // 红：超范围
const COLOR_SELECTED = 0x0f172a // 墨黑：选中（图纸上"加深加粗"）
const COLOR_GRID_FINE = 0xdbe4ef
const COLOR_GRID_BOLD = 0xbfcbdb
const COLOR_GRID_EDGE = 0xcbd5e1
const COLOR_RULER = 0x94a3b8
/** 投影虚线：#94a3b8 在白纸上几乎看不见，压深到 slate-600 才读得出"打歪了多少" */
const COLOR_PROJ = 0x475569

/** 选中某个孔时，其余孔的透明度。孔口/孔底再压一点，避免一堆圆圈抢眼。 */
const DIM_BODY = 0.62
const DIM_ACCENT = 0.5
const TICK_OPACITY = 0.55
const TICK_OPACITY_DIM = 0.12
/** 选中孔的线条加粗倍数：制图惯例就是"选中加深加粗"，只变黑在整库视角里不够看 */
const SEL_BOLD = 1.45

/* ---- 屏幕恒定粗细（像素半径）：孔身 / 孔口空心圆 / 孔底点 / 深度刻度 ---- */
const BODY_PX = 2.3
/** RingGeometry 内径 1、外径 1.55：换算后内径 4.2 px、外径 6.5 px，正好把 2.3 px 的杆包在中间 */
const RING_PX = 4.2
const DOT_PX = 2.2
/**
 * 深度刻度半径。**必须比孔身明显宽**（2.3 → 4.8）：只宽一点点时，
 * 每 50 m 一道环会把杆身糊成"螺纹/蛇皮"，一串孔看下去全是锯齿；
 * 宽出去才读得成"一根杆上打了几道卡子"。
 */
const TICK_PX = 4.8
/** 深度刻度间隔（m）：与钻探班报的"每 50 m 一盘"一致 */
const TICK_STEP = 50

const clamp = (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, v))

/** 工程上习惯的千分位；标尺与偏移量标签用它，避免 1,234 写成 1234 读错位 */
const num = (v: number, d = 0) => v.toLocaleString('zh-CN', { minimumFractionDigits: d, maximumFractionDigits: d })

/** 复用朝向基准向量：200 个孔各 new 一个就是 400 个临时对象 */
const UP = new THREE.Vector3(0, 1, 0)
const Z_AXIS = new THREE.Vector3(0, 0, 1)

/** 1 px 在该距离下等于多少米（屏幕恒定粗细的唯一口径）。 */
function worldPerPx(cam: THREE.PerspectiveCamera, heightPx: number, dist: number): number {
  return (2 * dist * Math.tan((cam.fov * Math.PI) / 360)) / Math.max(heightPx, 1)
}

/* ===== 文字牌：面向相机、按像素还原（制图风靠它读孔号/标高，不能随缩放变形） ===== */

interface TagLook {
  color: string
  bg: string
  border?: string
  mono?: boolean
  /** 目标屏幕字高（px），每帧按相机距离换算成世界尺寸 */
  px?: number
  weight?: number
}

function makeTag(text: string, look: TagLook): THREE.Sprite {
  const dpr = Math.min(window.devicePixelRatio || 1, 2)
  const fontPx = 40
  const padX = 14
  const padY = 9
  const lines = text.split('\n')
  const family = look.mono
    ? '"JetBrains Mono", ui-monospace, Consolas, monospace'
    : 'ui-sans-serif, system-ui, "Microsoft YaHei", sans-serif'
  const font = `${look.weight ?? 600} ${fontPx}px ${family}`

  const cv = document.createElement('canvas')
  const ctx = cv.getContext('2d')
  if (!ctx) throw new Error('无法创建 2D 画布')
  ctx.font = font
  const textW = Math.max(...lines.map((l) => ctx.measureText(l).width))
  const lh = fontPx * 1.28
  const w = Math.ceil(textW) + padX * 2
  const h = Math.ceil(lh * lines.length) + padY * 2
  cv.width = Math.ceil(w * dpr)
  cv.height = Math.ceil(h * dpr)
  ctx.scale(dpr, dpr)

  ctx.fillStyle = look.bg
  ctx.beginPath()
  ctx.roundRect(0, 0, w, h, Math.min(8, h * 0.26))
  ctx.fill()
  if (look.border) {
    ctx.strokeStyle = look.border
    ctx.lineWidth = 1.4
    ctx.stroke()
  }
  ctx.font = font
  ctx.fillStyle = look.color
  ctx.textBaseline = 'middle'
  lines.forEach((l, i) => ctx.fillText(l, padX, padY + lh * (i + 0.5)))

  const tex = new THREE.CanvasTexture(cv)
  tex.colorSpace = THREE.SRGBColorSpace
  tex.minFilter = THREE.LinearFilter
  const mat = new THREE.SpriteMaterial({ map: tex, transparent: true, depthWrite: false })
  const sp = new THREE.Sprite(mat)
  sp.userData.px = look.px ?? 12
  sp.userData.aspect = w / h
  sp.renderOrder = 5
  return sp
}

/** 按相机距离把文字牌换算成"屏幕字高恒为 px"的世界尺寸。 */
function syncTag(sp: THREE.Sprite, cam: THREE.PerspectiveCamera, hPx: number) {
  const k = worldPerPx(cam, hPx, cam.position.distanceTo(sp.position))
  const worldH = (sp.userData.px as number) * k
  sp.scale.set(worldH * (sp.userData.aspect as number), worldH, 1)
}

/**
 * 清空一个组并释放其中的材质与纹理（选中标签/投影线每次点选都重建，不释放就是持续泄漏）。
 *
 * **不释放几何**：这里面的球（孔底投影点）用的是全局共享的 dotGeo，释放一次会把
 * 200 个孔的孔底点一起变成空白；线几何是每次新建的细小对象，交给 GC 即可。
 */
function clearGroup(g: THREE.Group) {
  for (const child of [...g.children]) {
    g.remove(child)
    const mat = (child as THREE.Mesh).material
    const disposeMat = (x: THREE.Material) => {
      ;(x as THREE.SpriteMaterial).map?.dispose()
      x.dispose()
    }
    if (Array.isArray(mat)) mat.forEach(disposeMat)
    else if (mat) disposeMat(mat)
  }
}

/** 一个孔的可见部件（每帧只改 scale 的 x/z 与刻度半径，长度与朝向固定） */
interface HolePart {
  holeId: number
  base: number
  p0: THREE.Vector3
  p1: THREE.Vector3
  dir: THREE.Vector3
  mid: THREE.Vector3
  len: number
  qz: THREE.Quaternion
  body: THREE.Mesh
  ring: THREE.Mesh
  dot: THREE.Mesh | null
  mBody: THREE.MeshBasicMaterial
  mAccent: THREE.MeshBasicMaterial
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
  // 标记尺寸跟着矿区跨度走：500 m 的库用 5 m 的圆，5 km 的库封顶 10 m，
  // 但绝不小于 2 m——否则 200 个孔口在整库视角下只是几个像素的点，既看不清也点不中。
  const markerRadius = clamp(diag * 0.01, 2, 10)
  /** 制图尺度单位：孔号上浮高度、标尺离边距离都按它缩放，换库时不至于错得离谱 */
  const u = clamp(diag / 555, 0.35, 4)

  /* ---- ③ 共享几何：200 个孔共用 4 份，只做缩放与旋转 ---- */
  // 单位圆柱：沿 +Y、高 1、半径 1。每根孔只改 scale 与 quaternion，不新建顶点缓冲。
  // 两端封口：拉近看单孔时若敞口，会看穿成一根玻璃管（C 方案不加套管，封口是唯一的"实心"）
  const bodyGeo = new THREE.CylinderGeometry(1, 1, 1, 10, 1, false)
  const ringGeo = new THREE.RingGeometry(1, 1.55, 22)
  const dotGeo = new THREE.SphereGeometry(1, 10, 8)

  const traces = new Map<number, HoleTraceInfo>()
  const nodes = new Map<number, THREE.Group>()
  const parts: HolePart[] = []
  const snaps: SnapPoint[] = []
  const disposables: { dispose(): void }[] = [bodyGeo, ringGeo, dotGeo]

  let totalLength = 0
  let maxDepth = 0
  let verticalCount = 0
  let inclinedCount = 0
  let outOfRangeCount = 0
  let maxCollarZ = -Infinity

  /** 孔身只由孔口/孔底两点决定：包围盒也手算，不让地面/标尺/刻度把它撑大 */
  const box = new THREE.Box3()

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
    const qy = new THREE.Quaternion().setFromUnitVectors(UP, dir)
    const qz = new THREE.Quaternion().setFromUnitVectors(Z_AXIS, dir)

    // 孔身：细管。**不加顶点色渐变**——制图风里深度靠"50 m 刻度"读，不靠明暗
    const mBody = new THREE.MeshBasicMaterial({ color: baseColor, transparent: true, opacity: 1 })
    const body = new THREE.Mesh(bodyGeo, mBody)
    body.position.copy(mid)
    body.quaternion.copy(qy)
    body.userData.holeId = h.id
    body.userData.part = 'trace'
    node.add(body)

    // 孔口空心圆 + 孔底实心点共用一个材质：高亮时一起变墨黑，少 200 份材质
    const mAccent = new THREE.MeshBasicMaterial({
      color: baseColor,
      transparent: true,
      opacity: 1,
      side: THREE.DoubleSide,
    })
    const ring = new THREE.Mesh(ringGeo, mAccent)
    ring.position.copy(p0)
    ring.quaternion.copy(qz)
    ring.userData.holeId = h.id
    ring.userData.part = 'collar'
    node.add(ring)

    // 孔底点只在"有深度"时画：斜孔的孔底比孔口更值得看（偏移量）
    let dot: THREE.Mesh | null = null
    if (h.depthMax > 0) {
      dot = new THREE.Mesh(dotGeo, mAccent)
      dot.position.copy(p1)
      dot.userData.holeId = h.id
      dot.userData.part = 'bottom'
      node.add(dot)
    }

    // 初始尺寸：在第一次 updateScreenScale 之前也不该是一根 1 m 粗的柱子
    // （截图/导出不必有帧回调，也会直接读这个场景）
    const r0 = Math.max(diag * 0.0006, 1e-4)
    body.scale.set(r0, len, r0)
    ring.scale.setScalar(r0 * (RING_PX / BODY_PX))
    dot?.scale.setScalar(r0 * (DOT_PX / BODY_PX))

    parts.push({ holeId: h.id, base: baseColor, p0, p1, dir, mid, len, qz, body, ring, dot, mBody, mAccent })
    box.expandByPoint(p0)
    box.expandByPoint(p1)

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

  if (!box.isEmpty()) box.expandByScalar(markerRadius)
  const floorY = box.isEmpty() ? 0 : box.min.y

  /* ---- ④ 地面：50 m 方格（100 m 加重）+ 边框。给"米"一个参照，又不抢孔 ---- */
  const ground = new THREE.Group()
  ground.name = 'hole-ground'
  if (!box.isEmpty()) {
    const half = Math.max(Math.max(spanE, spanN) * 0.78, 50)
    const fine: THREE.Vector3[] = []
    const bold: THREE.Vector3[] = []
    // 从 50 的整数倍起步：否则半宽是 475.8 这种数，整张格子会整体错开半格
    for (let v = Math.ceil(-half / TICK_STEP) * TICK_STEP; v <= half; v += TICK_STEP) {
      const arr = Math.abs(v % 100) < 1e-6 ? bold : fine
      arr.push(new THREE.Vector3(v, floorY, -half), new THREE.Vector3(v, floorY, half))
      arr.push(new THREE.Vector3(-half, floorY, v), new THREE.Vector3(half, floorY, v))
    }
    const mFine = new THREE.LineBasicMaterial({ color: COLOR_GRID_FINE })
    const mBold = new THREE.LineBasicMaterial({ color: COLOR_GRID_BOLD })
    const mEdge = new THREE.LineBasicMaterial({ color: COLOR_GRID_EDGE })
    disposables.push(mFine, mBold, mEdge)
    ground.add(new THREE.LineSegments(new THREE.BufferGeometry().setFromPoints(fine), mFine))
    ground.add(new THREE.LineSegments(new THREE.BufferGeometry().setFromPoints(bold), mBold))
    ground.add(
      new THREE.LineSegments(
        new THREE.BufferGeometry().setFromPoints([
          new THREE.Vector3(-half, floorY, -half), new THREE.Vector3(half, floorY, -half),
          new THREE.Vector3(half, floorY, -half), new THREE.Vector3(half, floorY, half),
          new THREE.Vector3(half, floorY, half), new THREE.Vector3(-half, floorY, half),
          new THREE.Vector3(-half, floorY, half), new THREE.Vector3(-half, floorY, -half),
        ]),
        mEdge,
      ),
    )
  }
  group.add(ground)

  /* ---- ⑤ 孔深刻度：每 50 m 一道细环，用 InstancedMesh 一次画完（1 个 draw call） ---- */
  const tickItems: { p: THREE.Vector3; q: THREE.Quaternion; k: number }[] = []
  for (const p of parts) {
    for (let d = TICK_STEP; d <= p.len - TICK_STEP * 0.35; d += TICK_STEP) {
      tickItems.push({ p: p.p0.clone().addScaledVector(p.dir, d), q: p.qz, k: d / p.len })
    }
  }
  const tickGeo = new THREE.TorusGeometry(1, 0.07, 4, 12)
  const tickMat = new THREE.MeshBasicMaterial({ color: 0xffffff, transparent: true, opacity: TICK_OPACITY })
  disposables.push(tickGeo, tickMat)
  let tickMesh: THREE.InstancedMesh | null = null
  if (tickItems.length) {
    tickMesh = new THREE.InstancedMesh(tickGeo, tickMat, tickItems.length)
    tickMesh.name = 'hole-ticks'
    tickMesh.frustumCulled = false
    const c0 = new THREE.Color('#93a1b3')
    const c1 = new THREE.Color('#c2ccda')
    const tmp = new THREE.Color()
    tickItems.forEach((it, i) => {
      tmp.copy(c0).lerp(c1, it.k)
      tickMesh!.setColorAt(i, tmp)
    })
    if (tickMesh.instanceColor) tickMesh.instanceColor.needsUpdate = true
    group.add(tickMesh)
  }

  /* ---- ⑥ 标高标尺：竖线 + 50 m 短刻度 + 每 100 m 一个字。放在西南角，不挡孔 ---- */
  const rulerTags: THREE.Sprite[] = []
  const ruler = new THREE.Group()
  ruler.name = 'hole-ruler'
  if (!box.isEmpty()) {
    const inset = 30 * u
    const rx = box.min.x - inset
    const rz = box.max.z + inset
    const tickLen = 12 * u
    const zTop = Math.floor((box.max.y + originZ) / TICK_STEP) * TICK_STEP
    const zBot = Math.ceil((box.min.y + originZ) / TICK_STEP) * TICK_STEP
    if (zTop - zBot >= TICK_STEP) {
      const mat = new THREE.LineBasicMaterial({ color: COLOR_RULER, transparent: true, opacity: 0.85 })
      disposables.push(mat)
      const yTop = zTop - originZ
      const yBot = zBot - originZ
      ruler.add(
        new THREE.Line(
          new THREE.BufferGeometry().setFromPoints([new THREE.Vector3(rx, yBot, rz), new THREE.Vector3(rx, yTop, rz)]),
          mat,
        ),
      )
      const tickPts: THREE.Vector3[] = []
      for (let z = zBot; z <= zTop; z += TICK_STEP) {
        const y = z - originZ
        const major = Math.abs(z % 100) < 1e-6
        tickPts.push(new THREE.Vector3(rx, y, rz), new THREE.Vector3(rx + (major ? tickLen * 1.9 : tickLen), y, rz))
        // 只给整百米挂字：50 m 一根刻度是给"读深"用的，全都挂字会糊成一片
        if (!major) continue
        try {
          const tag = makeTag(num(z), {
            color: '#64748b', bg: 'rgba(255,255,255,0.92)', border: '#e2e8f0', mono: true, px: 12, weight: 500,
          })
          tag.position.set(rx + tickLen * 2.1, y, rz)
          ruler.add(tag)
          rulerTags.push(tag)
        } catch {
          /* 无 2D 画布：只画刻度线，标尺数值可从右侧面板读 */
        }
      }
      ruler.add(new THREE.LineSegments(new THREE.BufferGeometry().setFromPoints(tickPts), mat))
    }
  }
  group.add(ruler)

  /* ---- ⑦ 孔号标签：懒建。总览阶段 200 个标签只会糊成一片，默认不建 ---- */
  const labelGroup = new THREE.Group()
  labelGroup.name = 'hole-labels'
  labelGroup.visible = false
  group.add(labelGroup)
  let labelsBuilt = false
  let labelsFailed = false
  const labelTags: THREE.Sprite[] = []

  function buildLabels() {
    if (labelsBuilt || labelsFailed) return
    try {
      for (const h of visible) {
        const s = frame.toScene(h.collar)
        const tag = makeTag(h.holeNo, {
          color: '#334155', bg: 'rgba(255,255,255,0.94)', border: '#dbe3ee', mono: true, px: 10, weight: 600,
        })
        tag.position.set(s.x, s.y + 15 * u, s.z)
        tag.userData.holeId = h.id
        labelGroup.add(tag)
        labelTags.push(tag)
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

  /* ---- ⑧ 选中标注：墨黑标签 + 投影虚线（孔底垂直投到地面，再横到孔口正下方） ---- */
  const selGroup = new THREE.Group()
  selGroup.name = 'hole-selection'
  group.add(selGroup)
  let selTag: THREE.Sprite | null = null
  let projLabel: THREE.Sprite | null = null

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
  let ticksOn = true

  /** 一个孔的孔身/孔口/孔底配色。选中=墨黑，其余=本色压淡。 */
  function paint() {
    for (const p of parts) {
      const isSel = selectedId !== null && p.holeId === selectedId
      const dim = selectedId !== null && !isSel
      const c = isSel ? COLOR_SELECTED : p.base
      p.mBody.color.setHex(c)
      p.mAccent.color.setHex(c)
      p.mBody.opacity = dim ? DIM_BODY : 1
      p.mAccent.opacity = dim ? DIM_ACCENT : 1
    }
    if (tickMesh) tickMesh.visible = ticksOn
    tickMat.opacity = selectedId === null ? TICK_OPACITY : TICK_OPACITY_DIM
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
    setTicksVisible(v: boolean) {
      ticksOn = v
      if (tickMesh) tickMesh.visible = v
    },
    setRulerVisible(v: boolean) {
      ruler.visible = v
    },
    highlight(id: number | null) {
      selectedId = id
      paint()
      clearGroup(selGroup)
      selTag = null
      projLabel = null
      if (id === null) return
      const trace = traces.get(id)
      const part = parts.find((p) => p.holeId === id)
      if (!trace || !part) return

      try {
        selTag = makeTag(`${trace.holeNo} · ${num(trace.depthMax, 1)}m`, {
          color: '#0f172a', bg: 'rgba(255,255,255,0.97)', border: '#94a3b8', mono: true, px: 12, weight: 600,
        })
        selTag.position.copy(part.p0).addScaledVector(UP, 28 * u)
        selGroup.add(selTag)
      } catch {
        /* 无画布：只画投影虚线 */
      }

      // 投影：孔底 → 地面同点（竖直），再 → 孔口正下方（水平），末端标偏移量。
      // 斜孔的"打歪了多少"在图上就是这一小段水平虚线，不用去读数字。
      const foot = new THREE.Vector3(part.p1.x, floorY, part.p1.z)
      const dash = { color: COLOR_PROJ, dashSize: 9 * u, gapSize: 7 * u, transparent: true }
      const vline = new THREE.Line(
        new THREE.BufferGeometry().setFromPoints([part.p1.clone(), foot]),
        new THREE.LineDashedMaterial({ ...dash, opacity: 0.95 }),
      )
      vline.computeLineDistances()
      selGroup.add(vline)
      const footDot = new THREE.Mesh(dotGeo, new THREE.MeshBasicMaterial({ color: COLOR_PROJ }))
      footDot.position.copy(foot)
      footDot.scale.setScalar(Math.max(2.4 * u, 0.6))
      selGroup.add(footDot)

      // 直孔/近直孔（偏移 < 0.5 m）的"水平虚线 + 偏移量"只是把一个点画成一条线，
      // 白白多两处文字和图元——只在真的打歪了才画。
      if (trace.deviation >= 0.5) {
        const hline = new THREE.Line(
          new THREE.BufferGeometry().setFromPoints([foot, new THREE.Vector3(part.p0.x, floorY, part.p0.z)]),
          new THREE.LineDashedMaterial({ ...dash, opacity: 0.8 }),
        )
        hline.computeLineDistances()
        selGroup.add(hline)
        try {
          projLabel = makeTag(`偏移 ${num(trace.deviation, 1)} m`, {
            color: '#334155', bg: 'rgba(255,255,255,0.94)', border: '#cbd5e1', mono: true, px: 11, weight: 500,
          })
          projLabel.position.copy(foot).add(new THREE.Vector3(0, 14 * u, 0))
          selGroup.add(projLabel)
        } catch {
          /* 无画布：跳过 */
        }
      }
    },
    updateScreenScale(camera: THREE.PerspectiveCamera, heightPx: number) {
      const wp = (d: number) => worldPerPx(camera, heightPx, d)
      for (const p of parts) {
        const k = wp(camera.position.distanceTo(p.mid))
        const bold = p.holeId === selectedId ? SEL_BOLD : 1
        const r = Math.max(BODY_PX * bold * k, 1e-4)
        p.body.scale.set(r, p.len, r)
        p.ring.scale.setScalar(Math.max(RING_PX * k * (bold > 1 ? 1.12 : 1), 1e-4))
        p.dot?.scale.setScalar(Math.max(DOT_PX * bold * k, 1e-4))
      }
      if (tickMesh && tickMesh.visible) {
        const m4 = new THREE.Matrix4()
        const sc = new THREE.Vector3()
        for (let i = 0; i < tickItems.length; i++) {
          const it = tickItems[i]
          const r = Math.max(TICK_PX * wp(camera.position.distanceTo(it.p)), 1e-4)
          sc.set(r, r, r)
          m4.compose(it.p, it.q, sc)
          tickMesh.setMatrixAt(i, m4)
        }
        tickMesh.instanceMatrix.needsUpdate = true
      }
      if (labelGroup.visible) for (const t of labelTags) syncTag(t, camera, heightPx)
      if (ruler.visible) for (const t of rulerTags) syncTag(t, camera, heightPx)
      if (selTag) syncTag(selTag, camera, heightPx)
      if (projLabel) syncTag(projLabel, camera, heightPx)
    },
    boxOf(id: number) {
      if (!traces.has(id)) return null
      const node = nodes.get(id)
      if (!node) return null
      const b = new THREE.Box3().setFromObject(node)
      // 细管是零厚度余光：给一点余量，避免相机贴到孔上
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
      parts.length = 0
      tickItems.length = 0
    },
  }
}
