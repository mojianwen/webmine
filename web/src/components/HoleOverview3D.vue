<script setup lang="ts">
/**
 * 钻孔三维总览（PG-20 的三维视图）
 *
 * 一句话：**把整个钻孔库一次摆进一个场景**，孔口朝哪、打多深、偏多少一眼看清；
 * 并且能在图上量距离、量面积、算体积。
 *
 * 边界（与 S1/S2/S3 同一套）：
 *   · **只读**。不改任何钻孔数据、不做坐标回写；测量的结果只在本页内存里，不落库。
 *   · **不做第二套数据**：孔深/方位/倾角一律取列表接口（与表格同一份数据）。
 *   · **不做第二套计算**：轨迹推算只用"孔口 + 方位/倾角 + 孔深"的直线口径（见 hole-overview.ts），
 *     真实测斜轨迹留给单孔详情页；本页显示的"孔底"是**推算值**，卡片上写明。
 *   · **可降级**：无 WebGL / 空库 / 几何构建失败，只出一句提示；列表视图照常可用。
 *
 * 测量的两条"确定性"规则（否则量出来的数字没有意义）：
 *   ① 点击先**吸附**到真实存在的点（孔口/孔底/已放的点，屏幕 12 px 内取最近）；
 *   ② 吸附不到就落在**水平工作平面**上（标高可在面板里改）——一次点击只是一条射线，
 *      射线上有无穷多个点，"落在工作平面"是唯一能让两个人量出同一个数的约定。
 */
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { Drill, Crosshair, Info, RefreshCw, X } from 'lucide-vue-next'
import { Badge, Button, Input, Tooltip, TooltipContent, TooltipTrigger } from '@mo/components'
import { listHolesApi, type HoleView } from '../api/geo'
import {
  distancePointToSegment,
  measurePolygon,
  measurePrism,
  measureSegment,
  measureTriangle,
  nearestWithin,
  type Vec3,
} from '../three/measure'
import { holeTypeLabel } from '../lib/geo'
import type { HoleOverviewScene, HoleTraceInfo } from '../three/hole-overview'
import type { WorldPoint } from '../three/frame'
import type { Viewer, ViewPreset } from '../three/viewer'
import { supportsWebGL } from '../three/webgl'
import { fmt } from '../three/trajectory'

const props = defineProps<{
  /** 可为 null：页面还没拿到授权矿山的首帧（此时不取数，只显示一句提示） */
  mineId: number | null
  datasetId: number
  /** 视口高度（px），非填充模式下由页面按版面决定。 */
  height?: number
  /**
   * 填充模式：桌面端撑满父容器剩余高度（视口吃掉所有竖向空间，右栏内部滚动）。
   * 页面把卡片设成定高 flex 列时开它；窄屏仍按 height 的自然高度排，避免手机上被压扁。
   */
  fill?: boolean
}>()

const emit = defineEmits<{ (e: 'open-hole', id: number): void }>()

type MeasureMode = 'off' | 'distance' | 'triangle' | 'area' | 'volume'

const MODE_LABEL: Record<MeasureMode, string> = {
  off: '不测量',
  distance: '距离',
  triangle: '三角',
  area: '面积',
  volume: '体积',
}
/** 每种模式需要的点数；面积/体积是"至少 N，画完手动完成"。 */
const MODE_MIN_POINTS: Record<MeasureMode, number> = { off: 0, distance: 2, triangle: 3, area: 3, volume: 3 }

/** 后端 `size > 200` 会**静默回落到 20**（repo.go:105），所以这里一页就取 200、靠翻页取全。 */
const PAGE_SIZE = 200
/** 翻页上限：4000 孔。超过就只画前 4000 并明确提示，绝不悄悄少画。 */
const MAX_PAGES = 20
/** 拾取走廊半径（像素）：孔身只有 3~4 px 宽，给 14 px 才点得顺手，也不会误选隔壁孔。 */
const PICK_RADIUS_PX = 14

const host = ref<HTMLDivElement | null>(null)
const loading = ref(false)
const errorMsg = ref('')
const tips = ref<string[]>([])
const ready = ref(false)
const mounting = ref(false)
const autoRotate = ref(false)
const labelsOn = ref(false)
const ticksOn = ref(true)
/** 立面标高标尺：俯视下没有意义（退化成一根线 + 重叠数字），切到俯视时自动关 */
const rulerOn = ref(true)

const rawHoles = ref<HoleView[]>([])
const selected = ref<HoleTraceInfo | null>(null)

const keyword = ref('')
const activeMatch = ref(0)

const mode = ref<MeasureMode>('off')
/** 已放的点（场景坐标 + 工程坐标，两份都要：画图用前者、显示与体积用后者） */
const draftPoints = ref<{ scene: Vec3; world: WorldPoint }[]>([])
/** 工作平面标高（工程坐标 Z） */
const workZ = ref(0)
const volBottom = ref(0)
const volTop = ref(0)
const records = ref<MeasureRecord[]>([])

interface MeasureRecord {
  id: number
  mode: Exclude<MeasureMode, 'off'>
  points: Vec3[]
  world: WorldPoint[]
  bottomZ: number
  topZ: number
  summary: string
  details: string[]
}

const viewer = shallowRef<Viewer | null>(null)
const scene = shallowRef<HoleOverviewScene | null>(null)
type ThreeModule = typeof import('three')
const threeMod = shallowRef<ThreeModule | null>(null)
const ovMod = shallowRef<typeof import('../three/hole-overview') | null>(null)
const viewerMod = shallowRef<typeof import('../three/viewer') | null>(null)
const measureGroup = shallowRef<import('three').Group | null>(null)

/* ===== 显示用的统计与格式化 ===== */

const stats = computed(() => scene.value?.stats ?? null)

const fmtLen = (v: number) => `${v.toLocaleString('zh-CN', { maximumFractionDigits: 2, minimumFractionDigits: 2 })} m`
const fmtArea = (v: number) => `${v.toLocaleString('zh-CN', { maximumFractionDigits: 1, minimumFractionDigits: 1 })} m²`
const fmtVol = (v: number) => `${v.toLocaleString('zh-CN', { maximumFractionDigits: 1, minimumFractionDigits: 1 })} m³`

const matches = computed(() => {
  const kw = keyword.value.trim().toUpperCase()
  if (!kw) return []
  return rawHoles.value.filter((h) => h.holeNo.toUpperCase().includes(kw)).slice(0, 8)
})

/** 当前测量的主值与明细（未完成时也给"还差点什么"）。 */
const live = computed(() => {
  const m = mode.value
  if (m === 'off') return null
  const pts = draftPoints.value
  const need = MODE_MIN_POINTS[m]
  const hint =
    pts.length === 0
      ? '点第 1 个点（可吸附到孔口/孔底）'
      : pts.length < need
        ? `已点 ${pts.length} 个，再点 ${need - pts.length} 个`
        : '点「完成」记一条'
  return { need, hint, ...evaluate(m, pts.map((p) => p.scene), pts.map((p) => p.world)) }
})

function evaluate(
  m: Exclude<MeasureMode, 'off'>,
  pts: Vec3[],
  world: WorldPoint[],
  bottomZ = volBottom.value,
  topZ = volTop.value,
): { summary: string; details: string[]; ok: boolean } {
  if (m === 'distance') {
    if (pts.length < 2) return { summary: '—', details: [], ok: false }
    const r = measureSegment(pts[0], pts[1])
    if (!r) return { summary: '两点重合', details: [], ok: false }
    return {
      summary: fmtLen(r.length),
      details: [
        `水平 ${fmt(r.horizontal, 2)} m · 高差 ${r.rise >= 0 ? '+' : ''}${fmt(r.rise, 2)} m`,
        `坡度 ${fmt(r.slopeDeg, 1)}°${Number.isFinite(r.gradePct) ? `（${fmt(r.gradePct, 1)}%）` : '（直立）'} · 方位 ${fmt(r.azimuthDeg, 1)}°`,
      ],
      ok: true,
    }
  }
  if (m === 'triangle') {
    if (pts.length < 3) return { summary: '—', details: [], ok: false }
    const r = measureTriangle(pts[0], pts[1], pts[2])
    if (!r) return { summary: '三点共线', details: [], ok: false }
    return {
      summary: fmtArea(r.area),
      details: [
        `三边 ${fmt(r.sides[0], 2)} / ${fmt(r.sides[1], 2)} / ${fmt(r.sides[2], 2)} m`,
        `内角 ${fmt(r.angles[0], 1)}° / ${fmt(r.angles[1], 1)}° / ${fmt(r.angles[2], 1)}°`,
        `水平投影 ${fmtArea(r.areaHorizontal)} · 面倾角 ${fmt(r.dipDeg, 1)}°`,
      ],
      ok: true,
    }
  }
  if (m === 'area') {
    if (pts.length < 3) return { summary: '—', details: [], ok: false }
    const r = measurePolygon(pts)
    if (!r) return { summary: '点共线，无法成面', details: [], ok: false }
    const details = [`水平投影 ${fmtArea(r.areaHorizontal)} · 周长 ${fmt(r.perimeter, 1)} m`]
    details.push(`面倾角 ${fmt(r.dipDeg, 1)}°${r.planarity > 0.5 ? ` · 平面度偏差 ${fmt(r.planarity, 2)} m（点不共面，面积按最佳拟合面算）` : ''}`)
    return { summary: fmtArea(r.area), details, ok: true }
  }
  // volume
  if (pts.length < 3) return { summary: '—', details: [], ok: false }
  const r = measurePrism(pts, bottomZ, topZ)
  if (!r) return { summary: '面积太小，算不出体积', details: [], ok: false }
  return {
    summary: fmtVol(r.volume),
    details: [
      `底面积（水平投影）${fmtArea(r.baseArea)} × 高差 ${fmt(r.height, 2)} m`,
      `底标高 ${fmt(r.bottomZ, 2)} · 顶标高 ${fmt(r.topZ, 2)}（区域柱体法，可改）`,
    ],
    ok: true,
  }
}

/* ===== 数据 ===== */

/** 一次取全库：靠翻页，因为后端单页上限是 200。 */
async function loadAllHoles(mineId: number): Promise<{ items: HoleView[]; truncated: boolean }> {
  const items: HoleView[] = []
  let total = 0
  for (let page = 1; page <= MAX_PAGES; page++) {
    const res = await listHolesApi(mineId, { datasetId: props.datasetId, page, size: PAGE_SIZE })
    total = res.total
    items.push(...res.items)
    if (!res.items.length || items.length >= total) break
  }
  return { items, truncated: items.length < total }
}

async function load() {
  const mineId = props.mineId
  if (!mineId || !props.datasetId) {
    errorMsg.value = '还没有选择钻孔库，三维总览暂不可用。'
    return
  }
  loading.value = true
  errorMsg.value = ''
  tips.value = []
  selected.value = null
  clearMeasure()
  try {
    const { items, truncated } = await loadAllHoles(mineId)
    rawHoles.value = items
    if (!items.length) {
      errorMsg.value = '这个钻孔库还没有钻孔，先到列表视图「录入钻孔」。'
      scene.value?.dispose()
      scene.value = null
      ready.value = false
      return
    }
    if (truncated) {
      tips.value.push(`孔数超过 ${MAX_PAGES * PAGE_SIZE}，三维只画了前 ${items.length} 孔；请用搜索定位或按库拆分。`)
    }
    rebuild()
  } catch (e) {
    errorMsg.value = `钻孔数据加载失败（${e instanceof Error ? e.message : '未知原因'}）。`
  } finally {
    loading.value = false
  }
}

function rebuild(resetCamera = true) {
  const v = viewer.value
  const ov = ovMod.value
  if (!v || !ov) return
  if (scene.value) {
    v.scene.remove(scene.value.group)
    scene.value.dispose()
    scene.value = null
  }
  if (!rawHoles.value.length) {
    ready.value = false
    return
  }
  try {
    const built = ov.buildHoleOverview(
      rawHoles.value.map((h) => ({
        id: h.id,
        holeNo: h.holeNo,
        holeType: h.holeType,
        collar: h.collar,
        depthMax: h.depthMax,
        azimuth: h.azimuth,
        dip: h.dip,
        isOutOfRange: h.isOutOfRange,
      })),
      { labels: false },
    )
    v.scene.add(built.group)
    scene.value = built
    built.setLabelsVisible(labelsOn.value)
    built.setTicksVisible(ticksOn.value)
    built.setRulerVisible(rulerOn.value)
    if (built.stats.droppedCount > 0) {
      tips.value = [
        ...tips.value,
        `${built.stats.droppedCount} 个孔的孔口离矿区太远（超出中位距 20 倍），三维中已隐藏——这类数据请在列表里核对坐标。`,
      ]
    }
    if (resetCamera) {
      v.setView('iso')
      // 重载后回到立体视角：把俯视/正视可能留下的长焦还回去
      v.camera.fov = 42
      v.camera.updateProjectionMatrix()
      // 孔是细线：fit 的 8 角点解法对线状几何近乎精确，padding 压到 1 以下会真的裁掉孔底，
      // 所以这里给 1.08（只留一点边，别让整库缩成中间一小团）。
      v.fit(built.box, 1.08)
    }
    // 工作平面默认落在最低孔口标高：面积/体积的"地面"就是它
    workZ.value = Math.round(built.stats.minCollarZ)
    volBottom.value = workZ.value
    volTop.value = Math.round(built.stats.maxCollarZ)
    ready.value = true
    v.requestRender()
  } catch (e) {
    errorMsg.value = `三维场景构建失败（${e instanceof Error ? e.message : '未知原因'}）。`
    ready.value = false
  }
}

/* ===== 场景初始化 ===== */

async function init(): Promise<boolean> {
  const el = host.value
  if (!el) return false
  if (!supportsWebGL()) {
    errorMsg.value = '当前环境不支持 WebGL（远程桌面或已禁用硬件加速时常见），三维总览已关闭。'
    return false
  }
  mounting.value = true
  try {
    const [vm, om, tm] = await Promise.all([
      import('../three/viewer'),
      import('../three/hole-overview'),
      import('three'),
    ])
    ovMod.value = om
    threeMod.value = tm
    viewerMod.value = vm
    // 制图风三件套，为什么必须显式给：
    //   · grid: false —— 底座自带的 GridHelper 是等分格，与本场景的 50 m 基准格会错位重影；
    //   · toneMapping: 'none' —— ACES 会把 #1d4ed8 压成灰蓝，2.3 px 的细线直接"褪墨"；
    //   · fog: false —— 雾把远处细线冲淡成纸色，整张图看起来像没渲染完。
    viewer.value = vm.createViewer(el, {
      grid: false,
      background: 0xf7f9fc,
      toneMapping: 'none',
      fog: false,
    })
    // 屏幕恒定粗细：管状柱的半径要按"当前 1 px 等于多少米"每帧算一次，
    // 否则拉远到整库视角就细成看不见的线、拉近又粗成管子。
    offFrame = viewer.value.onBeforeRender((cam, size) => {
      scene.value?.updateScreenScale(cam, size.height)
    })
    measureGroup.value = new tm.Group()
    measureGroup.value.name = 'measures'
    viewer.value.scene.add(measureGroup.value)
    const dom = viewer.value.renderer.domElement
    dom.addEventListener('pointerdown', onPointerDown)
    dom.addEventListener('pointerup', onPointerUp)
    return true
  } catch (e) {
    errorMsg.value = `三维初始化失败（${e instanceof Error ? e.message : '未知原因'}），三维总览已关闭。`
    return false
  } finally {
    mounting.value = false
  }
}

onMounted(async () => {
  if (!(await init())) return
  await load()
})

onBeforeUnmount(() => {
  const dom = viewer.value?.renderer.domElement
  dom?.removeEventListener('pointerdown', onPointerDown)
  dom?.removeEventListener('pointerup', onPointerUp)
  offFrame?.()
  offFrame = null
  clearMeasureObjects()
  if (scene.value) scene.value.dispose()
  viewer.value?.dispose()
  viewer.value = null
  scene.value = null
  measureGroup.value = null
})

watch(() => `${props.mineId}|${props.datasetId}`, () => void load())

/* ===== 交互：拾取 / 吸附 / 测量 ===== */

let raycaster: import('three').Raycaster | null = null
let ndc: import('three').Vector2 | null = null
let downAt: { x: number; y: number } | null = null
/** 每帧渲染前回调的取消函数（屏幕恒定粗细用） */
let offFrame: (() => void) | null = null

function onPointerDown(ev: PointerEvent) {
  downAt = { x: ev.clientX, y: ev.clientY }
}

function onPointerUp(ev: PointerEvent) {
  const start = downAt
  downAt = null
  if (!start) return
  // 位移 > 4 px 判为"转视角"：否则每次旋转结束都会随机选中一个孔 / 多放一个点
  if (Math.hypot(ev.clientX - start.x, ev.clientY - start.y) > 4) return
  if (mode.value !== 'off') addMeasurePoint(ev)
  else pickHole(ev)
}

function screenOf(world: WorldPoint): { x: number; y: number } | null {
  const el = host.value
  const v = viewer.value
  const THREE = threeMod.value
  const s = scene.value
  if (!el || !v || !THREE || !s) return null
  const p = s.frame.toScene(world)
  const vec = new THREE.Vector3(p.x, p.y, p.z).project(v.camera)
  const r = el.getBoundingClientRect()
  return { x: ((vec.x + 1) / 2) * r.width, y: ((1 - vec.y) / 2) * r.height }
}

/** 屏幕坐标 → 画布内像素（与 screenOf 同一套换算）。 */
function localOf(ev: PointerEvent): { x: number; y: number } | null {
  const el = host.value
  if (!el) return null
  const r = el.getBoundingClientRect()
  return { x: ev.clientX - r.left, y: ev.clientY - r.top }
}

/** 准备一次射线（拾取与测量共用）。 */
function prepareRay(ev: PointerEvent) {
  const el = host.value
  const v = viewer.value
  const THREE = threeMod.value
  if (!el || !v || !THREE) return null
  if (!raycaster) {
    raycaster = new THREE.Raycaster()
    ndc = new THREE.Vector2()
  }
  const r = el.getBoundingClientRect()
  ndc!.set(((ev.clientX - r.left) / r.width) * 2 - 1, -((ev.clientY - r.top) / r.height) * 2 + 1)
  raycaster.setFromCamera(ndc!, v.camera)
  return raycaster
}

function pickHole(ev: PointerEvent) {
  const s = scene.value
  const mouse = localOf(ev)
  if (!s || !mouse) return
  // 拾取走屏幕空间：孔身只有 3~4 px 宽，靠射线"穿针"点不中；改成算点击位置到
  // 该孔投影线段的距离，命中区是按像素给的走廊，跟柱子粗细无关。
  let bestId: number | null = null
  let bestD = PICK_RADIUS_PX
  for (const t of s.traces.values()) {
    const a = screenOf(t.collar)
    const b = screenOf(t.end)
    if (!a || !b) continue
    const d = distancePointToSegment(mouse, a, b)
    if (d <= bestD) {
      bestD = d
      bestId = t.holeId
    }
  }
  if (bestId !== null) selectHole(bestId, false)
}

function addMeasurePoint(ev: PointerEvent) {
  const rc = prepareRay(ev)
  const s = scene.value
  const THREE = threeMod.value
  const el = host.value
  const v = viewer.value
  if (!rc || !s || !THREE || !el || !v) return
  const mouse = localOf(ev)
  if (!mouse) return

  // ① 先吸附：孔口/孔底 + 已放的点，屏幕 12 px 内取最近
  const candidates: { world: WorldPoint; screen: { x: number; y: number } }[] = []
  for (const sp of s.snaps) {
    const screen = screenOf(sp.world)
    if (screen) candidates.push({ world: sp.world, screen })
  }
  for (const p of draftPoints.value) {
    const screen = screenOf(p.world)
    if (screen) candidates.push({ world: p.world, screen })
  }
  const idx = nearestWithin(candidates.map((c) => c.screen), mouse, 12)
  let world: WorldPoint
  if (idx >= 0) {
    world = candidates[idx].world
  } else {
    // ② 吸附不到：落在水平工作平面上（工程 Z = workZ）
    const planeY = workZ.value - s.frame.origin.z
    const plane = new THREE.Plane(new THREE.Vector3(0, 1, 0), -planeY)
    const hit = new THREE.Vector3()
    if (!rc.ray.intersectPlane(plane, hit)) return
    world = s.frame.toWorld({ x: hit.x, y: hit.y, z: hit.z })
  }

  const sc = s.frame.toScene(world)
  draftPoints.value = [...draftPoints.value, { scene: { x: sc.x, y: sc.y, z: sc.z }, world }]

  const m = mode.value
  if (m === 'off') return
  const need = MODE_MIN_POINTS[m]
  // 距离/三角点满即出结果，自动记一条（少一次"完成"点击）
  if ((m === 'distance' || m === 'triangle') && draftPoints.value.length === need) finishMeasure()
  else renderMeasure()
}

/* ===== 测量记录 ===== */

let seq = 0

function finishMeasure() {
  const m = mode.value
  if (m === 'off') return
  const pts = draftPoints.value
  if (pts.length < MODE_MIN_POINTS[m]) return
  const scenePts = pts.map((p) => p.scene)
  const world = pts.map((p) => p.world)
  const r = evaluate(m, scenePts, world)
  if (!r.ok) {
    tips.value = [...tips.value, `${MODE_LABEL[m]}测量：${r.summary}，已丢弃。`]
    draftPoints.value = []
    renderMeasure()
    return
  }
  records.value = [
    ...records.value,
    {
      id: ++seq,
      mode: m,
      points: scenePts,
      world,
      bottomZ: volBottom.value,
      topZ: volTop.value,
      summary: r.summary,
      details: r.details,
    },
  ]
  draftPoints.value = []
  renderMeasure()
}

function cancelMeasure() {
  draftPoints.value = []
  renderMeasure()
}

function setMode(m: MeasureMode) {
  mode.value = m
  draftPoints.value = []
  renderMeasure()
}

function clearMeasure() {
  records.value = []
  draftPoints.value = []
  mode.value = 'off'
  clearMeasureObjects()
  viewer.value?.requestRender()
}

function removeRecord(id: number) {
  records.value = records.value.filter((r) => r.id !== id)
  renderMeasure()
}

/* ===== 测量图元的绘制 ===== */

function clearMeasureObjects() {
  const g = measureGroup.value
  if (!g) return
  g.traverse((obj) => {
    const mesh = obj as import('three').Mesh
    if (mesh.geometry) mesh.geometry.dispose()
    const m = mesh.material
    const disposeMat = (x: import('three').Material) => {
      const map = (x as import('three').SpriteMaterial).map
      if (map) map.dispose()
      x.dispose()
    }
    if (Array.isArray(m)) m.forEach(disposeMat)
    else if (m) disposeMat(m)
  })
  g.clear()
}

/** 标签用 Sprite（makeLabel），需要 2D 画布；环境没有就只画点线不写字，不影响数值。 */
function addLabel(g: import('three').Group, text: string, at: Vec3, size: number, color: string) {
  const mod = viewerMod.value
  if (!mod || !text) return
  try {
    const label = mod.makeLabel(text, { size, color, bg: 'rgba(255,255,255,0.94)' })
    label.position.set(at.x, at.y, at.z)
    g.add(label)
  } catch {
    /* 无 2D 画布：跳过标签 */
  }
}

function renderMeasure() {
  const THREE = threeMod.value
  const g = measureGroup.value
  if (!THREE || !g) return
  clearMeasureObjects()

  // 白纸底上的测量色：琥珀 600 是"记号笔"色，与孔身的蓝/紫/墨黑都不撞；
  // 草稿用中性灰，一眼能分清"还没完成"与"已记一条"。
  const color = 0xd97706
  const draftColor = 0x64748b
  const pointR = (scene.value?.markerRadius ?? 2) * 0.9
  const markerLabelSize = pointR * 3.2
  const markerLabelLift = pointR * 1.6

  const pointGeo = new THREE.SphereGeometry(pointR, 10, 8)

  interface Drawable {
    points: Vec3[]
    closed: boolean
    color: number
    label: string
  }
  const drawables: Drawable[] = []

  for (const rec of records.value) {
    const d = evaluate(rec.mode, rec.points, rec.world, rec.bottomZ, rec.topZ)
    drawables.push({
      points: rec.points,
      closed: rec.mode === 'area' || rec.mode === 'volume',
      color,
      label: d.summary,
    })
  }
  if (draftPoints.value.length) {
    const m = mode.value
    const d = m === 'off' ? null : evaluate(m, draftPoints.value.map((p) => p.scene), draftPoints.value.map((p) => p.world))
    drawables.push({
      points: draftPoints.value.map((p) => p.scene),
      closed: m === 'area' || m === 'volume',
      color: draftColor,
      label: d && d.ok ? d.summary : '',
    })
  }

  for (const d of drawables) {
    // 点
    for (const p of d.points) {
      const mesh = new THREE.Mesh(pointGeo, new THREE.MeshBasicMaterial({ color: d.color }))
      mesh.position.set(p.x, p.y, p.z)
      g.add(mesh)
    }
    // 线
    if (d.points.length >= 2) {
      const pts = d.closed ? [...d.points, d.points[0]] : d.points
      const geo = new THREE.BufferGeometry().setFromPoints(pts.map((p) => new THREE.Vector3(p.x, p.y, p.z)))
      const mat = new THREE.LineBasicMaterial({ color: d.color, depthWrite: false })
      g.add(new THREE.Line(geo, mat))
    }
    // 面（面积/体积都画半透明填充；体积的填充代表"水平投影底面积"）
    if (d.closed && d.points.length >= 3) {
      const cx = d.points.reduce((s, p) => s + p.x, 0) / d.points.length
      const cy = d.points.reduce((s, p) => s + p.y, 0) / d.points.length
      const cz = d.points.reduce((s, p) => s + p.z, 0) / d.points.length
      const verts: number[] = []
      for (let i = 0; i < d.points.length; i++) {
        const p = d.points[i]
        const q = d.points[(i + 1) % d.points.length]
        verts.push(cx, cy, cz, p.x, p.y, p.z, q.x, q.y, q.z)
      }
      const geo = new THREE.BufferGeometry()
      geo.setAttribute('position', new THREE.Float32BufferAttribute(verts, 3))
      const mat = new THREE.MeshBasicMaterial({
        color: d.color,
        transparent: true,
        opacity: 0.16,
        side: THREE.DoubleSide,
        depthWrite: false,
      })
      g.add(new THREE.Mesh(geo, mat))
    }
    // 数值标签：挂在形心正上方一点，避免压住线
    if (d.label) {
      const n = d.points.length
      const at = {
        x: d.points.reduce((s, p) => s + p.x, 0) / n,
        y: d.points.reduce((s, p) => s + p.y, 0) / n + markerLabelLift,
        z: d.points.reduce((s, p) => s + p.z, 0) / n,
      }
      addLabel(g, d.label, at, markerLabelSize, d.color === draftColor ? '#475569' : '#92400e')
    }
  }

  // 注意：pointGeo 是**共享**几何（每个测量点都复用它），这里不能 dispose，
  // 否则画面上的球体全部变成空白；它的生命周期由 clearMeasureObjects 统一管。
  viewer.value?.requestRender()
}

/* ===== 视图操作 ===== */

function setView(preset: ViewPreset) {
  const v = viewer.value
  if (!v) return
  autoRotate.value = false
  // 俯视/正视换成 14° 长焦：透视相机看"平面图/立面图"时，深处的孔底会被推离孔口
  // （250 m 深度差在 2000 m 视距下有 12% 的视差，图上像"每个孔都歪了一截"）。
  // 长焦把视差压到 ~3%，看起来才像一张工程平面图；轴测仍用 42° 保留立体感。
  v.camera.fov = preset === 'iso' ? 42 : 14
  v.camera.updateProjectionMatrix()
  // 平面图不带立面标尺：俯视下标尺退化成一根线加一串重叠数字，还压着左下角图例
  rulerOn.value = preset !== 'top'
  scene.value?.setRulerVisible(rulerOn.value)
  v.setView(preset, scene.value?.box)
}

function resetView() {
  const v = viewer.value
  const s = scene.value
  if (!v || !s) return
  autoRotate.value = false
  v.camera.fov = 42 // 复位回轴测视角，把长焦还回去
  v.camera.updateProjectionMatrix()
  rulerOn.value = true
  s.setRulerVisible(true)
  v.setView('iso')
  v.fit(s.box, 1.08)
}

/** 定位到一个孔：高亮 + 相机框住它（不是整库）。 */
function selectHole(id: number, moveCamera = true) {
  const s = scene.value
  const v = viewer.value
  if (!s || !v) return
  const trace = s.traces.get(id)
  if (!trace) return
  selected.value = trace
  s.highlight(id)
  if (moveCamera) {
    const box = s.boxOf(id)
    if (box) {
      if (autoRotate.value) autoRotate.value = false
      v.fit(box, 2.4)
    }
  }
  v.requestRender()
}

function locateFirstMatch() {
  const m = matches.value
  if (!m.length) {
    tips.value = [...tips.value, `没有匹配「${keyword.value.trim()}」的孔号。`]
    return
  }
  activeMatch.value = 0
  selectHole(m[0].id)
}

function stepMatch(delta: number) {
  const m = matches.value
  if (!m.length) return
  const next = (activeMatch.value + delta + m.length) % m.length
  activeMatch.value = next
  selectHole(m[next].id)
}

function openDetail(id: number) {
  emit('open-hole', id)
}

function toggleLabels() {
  labelsOn.value = !labelsOn.value
  scene.value?.setLabelsVisible(labelsOn.value)
  viewer.value?.requestRender()
}

function toggleTicks() {
  ticksOn.value = !ticksOn.value
  scene.value?.setTicksVisible(ticksOn.value)
  viewer.value?.requestRender()
}

watch(autoRotate, (val) => {
  const v = viewer.value
  if (!v) return
  v.controls.autoRotate = val
  v.requestRender()
})

// 体积的两个标高改了要立刻重算（用户就是在"试一个高差看多少方"）
watch([volBottom, volTop], () => renderMeasure())

defineExpose({ reload: load, focusHole: selectHole })
</script>

<template>
  <div
    class="overflow-hidden rounded-xl border border-border bg-white shadow-sm"
    :class="fill ? 'lg:flex lg:min-h-0 lg:flex-1 lg:flex-col' : ''"
  >
    <!-- 工具条 -->
    <div class="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-slate-200 px-3 py-2">
      <div class="flex items-center gap-2 text-xs text-slate-600">
        <span class="font-medium text-slate-900">钻孔三维总览</span>
        <span class="text-slate-500">·</span>
        <span class="text-slate-500">孔底按「孔口 + 方位/倾角 + 孔深」推算，真实轨迹见单孔详情</span>
      </div>
      <div class="flex flex-wrap items-center gap-1">
        <Button variant="outline" size="sm" class="h-7 px-2 text-[11px] text-slate-600" :disabled="loading" @click="load()">
          <RefreshCw class="h-3 w-3" :class="loading ? 'animate-spin' : ''" />
          重载
        </Button>
        <span class="mx-1 h-4 w-px bg-slate-300" />
        <button class="h-7 rounded border border-slate-300 px-2 text-[11px] text-slate-600 hover:bg-slate-100" @click="setView('iso')">轴测</button>
        <button class="h-7 rounded border border-slate-300 px-2 text-[11px] text-slate-600 hover:bg-slate-100" @click="setView('top')">俯视</button>
        <button class="h-7 rounded border border-slate-300 px-2 text-[11px] text-slate-600 hover:bg-slate-100" @click="setView('front')">正视</button>
        <button
          class="h-7 rounded border px-2 text-[11px]"
          :class="labelsOn ? 'border-slate-900 bg-slate-900 text-white' : 'border-slate-300 text-slate-600 hover:bg-slate-100'"
          @click="toggleLabels"
        >
          孔号
        </button>
        <button
          class="h-7 rounded border px-2 text-[11px]"
          :class="ticksOn ? 'border-slate-900 bg-slate-900 text-white' : 'border-slate-300 text-slate-600 hover:bg-slate-100'"
          title="每 50 m 一道孔深刻度环"
          @click="toggleTicks"
        >
          刻度
        </button>
        <button
          class="h-7 rounded border px-2 text-[11px]"
          :class="autoRotate ? 'border-slate-900 bg-slate-900 text-white' : 'border-slate-300 text-slate-600 hover:bg-slate-100'"
          @click="autoRotate = !autoRotate"
        >
          自转
        </button>
        <button class="h-7 rounded border border-slate-300 px-2 text-[11px] text-slate-600 hover:bg-slate-100" @click="resetView">复位</button>
      </div>
    </div>

    <!-- 数据提醒 -->
    <div v-if="tips.length" class="shrink-0 border-b border-amber-300 bg-amber-50 px-3 py-1.5 text-[11px] text-amber-800">
      <ul class="space-y-0.5">
        <li v-for="(t, i) in tips.slice(0, 3)" :key="i">· {{ t }}</li>
      </ul>
    </div>

    <div class="flex flex-col gap-2 p-2 lg:flex-row" :class="fill ? 'lg:min-h-0 lg:flex-1' : ''">
      <!-- 视口：lg 下由 flex 吃掉剩余高度；窄屏是竖向排列，给固定高度（此处不能带 flex-1，
           否则 flex-basis:0 会盖掉 height，视口被压成 0、HUD 溢出糊在工具条上） -->
      <div
        class="relative min-w-0 overflow-hidden rounded-lg border border-slate-200 lg:flex-1"
        :class="fill ? 'h-[420px] lg:h-auto lg:min-h-0' : 'max-h-[70vh]'"
        :style="fill ? undefined : { height: `${height ?? 560}px` }"
      >
        <div
          ref="host"
          class="absolute inset-0"
          style="background: linear-gradient(180deg, #ffffff 0%, #f2f6fb 100%)"
        />

        <div v-if="errorMsg" class="absolute inset-0 flex items-center justify-center p-6 text-center text-xs leading-relaxed text-slate-500">
          <div>
            <p class="mb-1 font-medium text-slate-600">钻孔三维总览不可用</p>
            <p>{{ errorMsg }}</p>
            <p class="mt-2 text-slate-500">切到「列表视图」照常浏览与检索钻孔。</p>
          </div>
        </div>

        <!-- HUD -->
        <div v-if="ready && stats" class="pointer-events-none absolute left-3 top-3 flex flex-wrap gap-1.5">
          <div v-for="item in [
            { label: '钻孔', value: `${stats.holeCount} 孔` },
            { label: '总进尺', value: `${fmt(stats.totalLength, 0)} m` },
            { label: '直孔/斜孔', value: `${stats.verticalCount}/${stats.inclinedCount}` },
            { label: '跨度', value: `${fmt(stats.spanE, 0)}×${fmt(stats.spanN, 0)} m` },
            { label: '孔口标高', value: `${fmt(stats.minCollarZ, 0)}~${fmt(stats.maxCollarZ, 0)}` },
          ]" :key="item.label" class="rounded-md border border-slate-200 bg-white/85 px-2 py-1 backdrop-blur-sm">
            <div class="text-[10px] leading-none text-slate-500">{{ item.label }}</div>
            <div class="mt-0.5 text-[12px] font-medium leading-none text-slate-900">{{ item.value }}</div>
          </div>
        </div>

        <!-- 测量提示条 -->
        <div
          v-if="ready && mode !== 'off'"
          class="pointer-events-none absolute left-1/2 top-3 -translate-x-1/2 rounded-full border border-amber-300 bg-amber-50 px-3 py-1 text-[11px] text-amber-800 shadow-sm"
        >
          {{ MODE_LABEL[mode] }}测量 · {{ live?.hint }}
        </div>

        <!-- 图例 -->
        <div v-if="ready" class="pointer-events-none absolute bottom-3 left-3 rounded-md bg-white/75 px-2 py-1 text-[10px] leading-4 text-slate-600 backdrop-blur-sm">
          <div class="flex flex-wrap items-center gap-2">
            <span class="flex items-center gap-1"><span class="inline-block h-2 w-2 rounded-sm" style="background:#1d4ed8" />直孔</span>
            <span class="flex items-center gap-1"><span class="inline-block h-2 w-2 rounded-sm" style="background:#5b21b6" />斜孔</span>
            <span class="flex items-center gap-1"><span class="inline-block h-2 w-2 rounded-sm" style="background:#dc2626" />超范围</span>
            <span class="flex items-center gap-1"><span class="inline-block h-2 w-2 rounded-sm" style="background:#0f172a" />选中</span>
            <span class="flex items-center gap-1"><span class="inline-block h-2 w-2 rounded-sm" style="background:#d97706" />测量</span>
            <span class="flex items-center gap-1"><span class="inline-block h-px w-2.5" style="background:#a6b3c4" />50 m 刻度</span>
          </div>
          <div class="mt-1 text-slate-500">拖拽旋转 · 滚轮缩放 · 右键平移 · 单击选中钻孔（触屏：单指旋转 / 双指缩放平移）</div>
        </div>

        <div v-if="!ready && !errorMsg" class="absolute inset-0 flex items-center justify-center text-xs text-slate-500">
          {{ mounting || loading ? '正在准备三维场景…' : '等待钻孔数据…' }}
        </div>
      </div>

      <!-- 右栏：搜索定位 / 选中孔 / 测量。填充模式下自己滚动，不撑高整页 -->
      <div
        class="w-full shrink-0 space-y-2 lg:w-[300px]"
        :class="fill ? 'lg:h-full lg:overflow-y-auto lg:pr-0.5' : ''"
      >
        <!-- 搜索定位 -->
        <div class="rounded-lg border border-slate-200 bg-white p-2">
          <div class="mb-1.5 flex items-center justify-between">
            <span class="text-[11px] font-medium text-slate-800">搜索与定位</span>
            <span class="text-[10px] text-slate-500">共 {{ rawHoles.length }} 孔</span>
          </div>
          <div class="flex gap-1">
            <Input
              v-model="keyword"
              class="h-7 text-xs"
              placeholder="孔号，如 ZK-12"
              @keyup.enter="locateFirstMatch"
            />
            <button class="h-7 shrink-0 rounded border border-slate-300 px-2 text-[11px] text-slate-600 hover:bg-slate-100" @click="locateFirstMatch">定位</button>
          </div>
          <ul v-if="matches.length" class="mt-1.5 max-h-40 space-y-0.5 overflow-y-auto">
            <li v-for="(h, i) in matches" :key="h.id">
              <button
                class="flex w-full items-center justify-between rounded px-1.5 py-1 text-left text-[11px] hover:bg-slate-100"
                :class="i === activeMatch ? 'bg-slate-100 text-slate-900' : 'text-slate-600'"
                @click="activeMatch = i; selectHole(h.id)"
              >
                <span class="font-mono">{{ h.holeNo }}</span>
                <span class="text-slate-500">{{ holeTypeLabel(h.holeType) }} · {{ fmt(h.depthMax, 0) }} m</span>
              </button>
            </li>
          </ul>
          <p v-else-if="keyword.trim()" class="mt-1.5 text-[11px] text-slate-500">没有匹配的孔号</p>
          <p v-else class="mt-1.5 text-[10px] leading-4 text-slate-500">
            回车定位第一条；命中多条时可用下方「上一条/下一条」逐个定位。
          </p>
        </div>

        <!-- 选中孔 -->
        <div class="rounded-lg border border-slate-200 bg-white p-2">
          <div class="mb-1.5 flex items-center justify-between">
            <span class="text-[12px] font-medium text-slate-800">当前钻孔</span>
            <div v-if="matches.length > 1" class="flex gap-1">
              <button class="rounded border border-slate-300 px-1.5 text-[11px] text-slate-600 hover:bg-slate-100" @click="stepMatch(-1)">上一条</button>
              <button class="rounded border border-slate-300 px-1.5 text-[11px] text-slate-600 hover:bg-slate-100" @click="stepMatch(1)">下一条</button>
            </div>
          </div>
          <div v-if="selected" class="space-y-1 text-[12px] text-slate-600">
            <div class="flex items-center gap-1.5">
              <span class="font-mono text-[13px] font-medium text-slate-900">{{ selected.holeNo }}</span>
              <Badge variant="outline" class="h-5 px-1.5 text-[11px]">{{ holeTypeLabel(selected.holeType) }}</Badge>
            </div>
            <div class="font-mono text-[11px] text-slate-500">
              孔口 E {{ fmt(selected.collar.e, 2) }} · N {{ fmt(selected.collar.n, 2) }} · Z {{ fmt(selected.collar.z, 2) }}
            </div>
            <div class="text-slate-500">
              孔深 {{ fmt(selected.depthMax, 1) }} m · 方位 {{ fmt(selected.azimuth, 1) }}° · 倾角 {{ fmt(selected.dip, 1) }}°
            </div>
            <div class="text-slate-500">
              孔底（推算）Z {{ fmt(selected.endZ, 2) }} m · 水平偏移 {{ fmt(selected.deviation, 1) }} m
            </div>
            <div class="flex gap-1 pt-1">
              <Button size="sm" variant="outline" class="h-7 px-2.5 text-[12px]" @click="selectHole(selected.holeId)">
                <Crosshair class="h-3.5 w-3.5" />
                定位
              </Button>
              <Button size="sm" class="h-7 px-2.5 text-[12px]" @click="openDetail(selected.holeId)">
                <Drill class="h-3.5 w-3.5" />
                进详情
              </Button>
            </div>
          </div>
          <p v-else class="text-[12px] text-slate-500">在图上单击一个孔，或用上面的搜索框定位。</p>
        </div>

        <!-- 测量 -->
        <div class="rounded-lg border border-slate-200 bg-white p-2">
          <div class="mb-1.5 flex items-center justify-between">
            <span class="text-[11px] font-medium text-slate-800">测量</span>
            <button v-if="records.length" class="text-[10px] text-slate-500 hover:text-slate-800" @click="clearMeasure">清除全部</button>
          </div>
          <div class="flex flex-wrap gap-1">
            <button
              v-for="m in (['distance', 'triangle', 'area', 'volume'] as MeasureMode[])"
              :key="m"
              class="h-6 rounded border px-2 text-[11px]"
              :class="mode === m ? 'border-amber-600 bg-amber-600 text-white' : 'border-slate-300 text-slate-600 hover:bg-slate-100'"
              @click="setMode(mode === m ? 'off' : m)"
            >
              {{ MODE_LABEL[m] }}
            </button>
          </div>

          <div v-if="mode !== 'off'" class="mt-1.5 space-y-1">
            <label v-if="mode === 'area' || mode === 'volume'" class="flex items-center gap-1 text-[10px] text-slate-500">
              工作平面 Z
              <input v-model.number="workZ" type="number" class="h-6 w-20 rounded border border-slate-300 bg-white px-1 text-[11px] text-slate-800" />
              <span class="text-slate-500">m（点击落点所在水平面）</span>
            </label>
            <template v-if="mode === 'volume'">
              <label class="flex items-center gap-1 text-[10px] text-slate-500">
                底标高
                <input v-model.number="volBottom" type="number" class="h-6 w-20 rounded border border-slate-300 bg-white px-1 text-[11px] text-slate-800" />
                顶标高
                <input v-model.number="volTop" type="number" class="h-6 w-20 rounded border border-slate-300 bg-white px-1 text-[11px] text-slate-800" />
              </label>
            </template>
            <div class="rounded border border-amber-300 bg-amber-50/70 px-2 py-1">
              <div class="text-[12px] font-medium text-amber-800">{{ live?.summary }}</div>
              <div v-for="(d, i) in live?.details ?? []" :key="i" class="text-[10px] leading-4 text-slate-500">{{ d }}</div>
              <div class="mt-1 flex gap-1">
                <button class="h-6 rounded border border-slate-300 px-2 text-[10px] text-slate-600 hover:bg-slate-100" @click="finishMeasure">完成</button>
                <button class="h-6 rounded border border-slate-300 px-2 text-[10px] text-slate-600 hover:bg-slate-100" @click="cancelMeasure">取消</button>
              </div>
            </div>
          </div>

          <ul v-if="records.length" class="mt-1.5 space-y-1">
            <li v-for="(r, i) in records" :key="r.id" class="rounded border border-slate-200 bg-slate-50 px-2 py-1">
              <div class="flex items-start justify-between gap-1">
                <div>
                  <div class="text-[11px] font-medium text-amber-700">{{ i + 1 }}. {{ MODE_LABEL[r.mode] }} · {{ r.summary }}</div>
                  <div v-for="(d, j) in r.details" :key="j" class="text-[10px] leading-4 text-slate-500">{{ d }}</div>
                </div>
                <button class="shrink-0 text-slate-500 hover:text-slate-800" title="删除这条测量" @click="removeRecord(r.id)">
                  <X class="h-3 w-3" />
                </button>
              </div>
            </li>
          </ul>
        </div>

        <!-- 统计与说明：收成一条 tips，悬停/聚焦时展开完整说明 -->
        <Tooltip v-if="stats">
          <TooltipTrigger as-child>
            <button
              type="button"
              class="flex w-full cursor-help items-center justify-center gap-1 rounded-lg border border-slate-200 bg-slate-50 px-2 py-1.5 text-[11px] text-slate-500 transition-colors hover:bg-slate-100 hover:text-slate-700"
            >
              <Info class="h-3.5 w-3.5 shrink-0" />
              统计与口径说明
            </button>
          </TooltipTrigger>
          <TooltipContent side="left" class="max-w-[300px] space-y-1 text-[11px] leading-relaxed">
            <p>离群隐藏 {{ stats.droppedCount }} 孔 · 超范围 {{ stats.outOfRangeCount }} 孔 · 最大孔深 {{ fmt(stats.maxDepth, 0) }} m</p>
            <p>孔底为推算值（直线口径）。看完整体分布后，点「进详情」可看真实测斜轨迹与样品。</p>
            <p>
              <b class="font-semibold">测量口径：</b>面积按最佳拟合平面取空间面积（同时给水平投影）；体积按<b class="font-semibold">区域柱体法</b>——水平投影面积
              × 指定高差。点会先吸附孔口/孔底，吸附不到才落在工作平面。
            </p>
          </TooltipContent>
        </Tooltip>
      </div>
    </div>
  </div>
</template>
