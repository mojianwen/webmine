<script setup lang="ts">
/**
 * DTM 查看器（PG-52 / API-127 + 三维整网接口）
 *
 * 这一页存在的理由：DTM 的元数据（点数、面数、高程范围）全都"正常"，
 * 但地形可能整体偏了、有洞、或者根本不是这个矿区——只有看三维才知道。
 *
 * 三件必须做对的事：
 *   ① **剖切**：坑底、边坡内部靠旋转看不到。用 three 的 clippingPlanes，
 *      不重算几何，只切不改数据。
 *   ② **叠加套合**：钻孔孔口必须落在地表上、块段必须在它们的中段标高附近。
 *      这是"这份地形和数据对不对得上"的唯一直观证据。
 *   ③ **不完整就报错**：整网接口超上限时直接提示裁剪，绝不退回 preview——
 *      预览会截断，三维里就变成"地形缺一角"，而界面上看不出这是缺陷。
 */
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  ArrowLeft,
  Boxes,
  Crosshair,
  Download,
  Hash,
  Layers,
  Mountain,
  RefreshCw,
  Scissors,
  TriangleAlert,
} from 'lucide-vue-next'
import { Badge, Button, EmptyState, PageSection, toast } from '@mo/components'
import {
  exportContourDxfApi,
  exportSectionDxfApi,
  getDtmApi,
  getDtmMeshApi,
  type DtmMeshResult,
  type DtmView,
} from '../api/surface'
import { listHolesApi, type HoleView } from '../api/geo'
import { getBlockPrismsApi } from '../api/reserve'
import { useMine } from '../composables/useMine'
import { presentError } from '../lib/apiError'
import type { Viewer, ViewPreset } from '../three/viewer'
import type { ClipAxis, DtmSurfaceScene } from '../three/dtm-surface'
import type { HoleOverlay } from '../three/dtm-overlay'
import type { BlockPrismScene } from '../three/block-prism'
import { supportsWebGL } from '../three/webgl'

const route = useRoute()
const router = useRouter()
const { mineId, error: mineError, ensureMine } = useMine()

const dtmId = computed(() => Number(route.params.id ?? 0))
const dtm = ref<DtmView | null>(null)
const meshInfo = ref<DtmMeshResult | null>(null)
const loading = ref(false)
const loadError = ref('')
const webglMsg = ref('')

const host = ref<HTMLDivElement | null>(null)
const viewer = shallowRef<Viewer | null>(null)
const surface = shallowRef<DtmSurfaceScene | null>(null)
const ready = ref(false)

/* ---- 视图控制状态 ---- */
const wireframe = ref(false)
const contourSel = ref('auto')
const clipAxis = ref<ClipAxis>('off')
const clipKeep = ref(70)
const showHoles = ref(false)
const showBlocks = ref(false)
const holeCount = ref(0)
const blockCount = ref(0)
const overlayMsg = ref('')

// ===== B-07 导出（等高线 / 剖面）=====
// exporting 用一个联合字面量而不是两个 boolean：两个独立开关会出现"同时按下两个按钮"
// 且两个都不置灰的中间态，导出按钮一多就管不住。
const exporting = ref<'' | 'contour' | 'section'>('')
const sectionOpen = ref(false)
const sectionForm = ref({ e1: 0, n1: 0, e2: 0, n2: 0 })

const holes = ref<HoleView[]>([])
const holesTruncated = ref(false)
/** 建场景时按高程跨度算出的推荐等高线间距，「自动」档回到这个值 */
const autoInterval = ref(0)

let holeOverlay: HoleOverlay | null = null
let blockScene: BlockPrismScene | null = null

const stats = computed(() => surface.value?.stats ?? null)
const contourOptions = [
  { value: 'auto', label: '自动' },
  { value: '0', label: '关闭' },
  { value: '1', label: '1 m' },
  { value: '2', label: '2 m' },
  { value: '5', label: '5 m' },
  { value: '10', label: '10 m' },
  { value: '20', label: '20 m' },
]

function fmtNum(n: number | null | undefined, digits = 0): string {
  if (typeof n !== 'number' || !Number.isFinite(n)) return '—'
  return n.toLocaleString('zh-CN', { minimumFractionDigits: digits, maximumFractionDigits: digits })
}

function fmtArea(m2: number | null | undefined): string {
  if (typeof m2 !== 'number' || !Number.isFinite(m2) || m2 <= 0) return '—'
  return m2 >= 10000 ? `${(m2 / 10000).toFixed(2)} 万 m²` : `${m2.toFixed(0)} m²`
}

/** 地形的世界坐标范围（E/N），用于解释"为什么叠加层一个都看不见"。 */
function footprint(): string {
  const s = surface.value
  if (!s || s.box.isEmpty()) return '范围未知'
  const west = s.frame.origin.e + s.box.min.x
  const east = s.frame.origin.e + s.box.max.x
  // scene z = -(n - originN) ⇒ n = originN - z
  const north = s.frame.origin.n - s.box.min.z
  const south = s.frame.origin.n - s.box.max.z
  return `E ${west.toFixed(0)}~${east.toFixed(0)} / N ${south.toFixed(0)}~${north.toFixed(0)}`
}

// ===== 载入 =====

async function load() {
  if (!(await ensureMine())) return
  loading.value = true
  loadError.value = ''
  try {
    const d = await getDtmApi(mineId.value!, dtmId.value)
    dtm.value = d
    if (d.status !== 'ready') {
      loadError.value = `DTM 当前状态为「${d.status}」，三维查看需要 ready。构网完成后再回来。`
      return
    }
    meshInfo.value = await getDtmMeshApi(mineId.value!, d.id)
    await mountScene()
  } catch (e) {
    loadError.value = presentError(e, '读取地形数据失败').message
  } finally {
    loading.value = false
  }
}

// ===== 三维装配 =====

async function mountScene() {
  if (!host.value || !meshInfo.value) return
  if (!supportsWebGL()) {
    webglMsg.value = '当前环境不支持 WebGL，三维视图不可用；元数据与面积仍以上方数值为准。'
    return
  }
  try {
    const [viewerMod, surfaceMod] = await Promise.all([
      import('../three/viewer'),
      import('../three/dtm-surface'),
    ])
    const v = viewerMod.createViewer(host.value, {})
    // 剖切是渲染器级开关，不开的话材质上的 clippingPlanes 完全不起作用
    v.renderer.localClippingEnabled = true
    const built = surfaceMod.buildDtmSurface(
      { vertices: meshInfo.value.vertices, faces: meshInfo.value.faces },
      { contourInterval: surfaceMod.suggestContourInterval(meshInfo.value.zMin ?? 0, meshInfo.value.zMax ?? 0) },
    )
    v.scene.add(built.group)
    v.fit(built.box, 1.06)
    viewer.value = v
    surface.value = built
    autoInterval.value = built.stats.contourInterval
    ready.value = true
  } catch (e) {
    webglMsg.value = presentError(e, '三维视图初始化失败').message
  }
}

function setView(preset: ViewPreset) {
  const v = viewer.value
  const s = surface.value
  if (!v || !s) return
  // 俯视/正视是"当平面图用"，透视会让前后地形产生视差；长焦压一下再看
  v.camera.fov = preset === 'top' || preset === 'front' || preset === 'side' ? 14 : 42
  v.camera.updateProjectionMatrix()
  v.setView(preset, s.box)
}

function resetView() {
  const v = viewer.value
  const s = surface.value
  if (!v || !s) return
  v.camera.fov = 42
  v.camera.updateProjectionMatrix()
  v.fit(s.box, 1.06)
  v.requestRender()
}

watch(wireframe, (on) => {
  surface.value?.setWireframe(on)
  viewer.value?.requestRender()
})

watch(contourSel, (val) => {
  const s = surface.value
  if (!s) return
  // 「自动」回到建场景时算出的推荐间距：用户手动选 5 m 再切回自动，应该复原而不是停在 5
  s.setContourInterval(val === 'auto' ? autoInterval.value : Number(val))
  viewer.value?.requestRender()
})

watch([clipAxis, clipKeep], () => {
  surface.value?.setClip(clipAxis.value, clipKeep.value / 100)
  viewer.value?.requestRender()
})

// ===== 叠加层 =====

async function ensureHoles() {
  if (holes.value.length) return
  // size 上限是 200（后端静默回落到 20，写 500 只会拿到 20 条而看不出来）
  const res = await listHolesApi(mineId.value!, { size: 200 })
  holes.value = res.items
  holesTruncated.value = res.total > res.items.length
}

async function applyHoles(on: boolean) {
  const v = viewer.value
  const s = surface.value
  if (!v || !s) return
  if (!on) {
    if (holeOverlay) {
      v.scene.remove(holeOverlay.group)
      holeOverlay.dispose()
      holeOverlay = null
    }
    holeCount.value = 0
    overlayMsg.value = ''
    v.requestRender()
    return
  }
  try {
    await ensureHoles()
    const ov = await import('../three/dtm-overlay')
    const input = holes.value.map((h) => ({
      holeNo: h.holeNo,
      e: h.collar.e,
      n: h.collar.n,
      z: h.collar.z,
      depthMax: h.depthMax,
    }))
    holeOverlay = ov.buildHoleOverlay(input, s.frame)
    v.scene.add(holeOverlay.group)
    holeCount.value = holeOverlay.holeCount
    // 一个都不落在地形范围内时，画面上只有"什么都没有"——必须解释原因，
    // 否则用户会以为叠加坏了（实际是那批孔用了局部坐标/别的矿区）。
    const inside = ov.countHolesInside(input, s.frame, s.box)
    overlayMsg.value =
      inside === 0 && input.length > 0
        ? `${input.length} 个钻孔无一落在地形平面范围内（地形 ${footprint()}），请确认是否同一套坐标`
        : ''
    v.requestRender()
  } catch (e) {
    showHoles.value = false
    toast({ title: '钻孔叠加失败', description: presentError(e, '钻孔叠加失败').message, variant: 'error' })
  }
}

async function applyBlocks(on: boolean) {
  const v = viewer.value
  const s = surface.value
  if (!v || !s) return
  if (!on) {
    if (blockScene) {
      v.scene.remove(blockScene.group)
      blockScene.dispose()
      blockScene = null
    }
    blockCount.value = 0
    overlayMsg.value = ''
    v.requestRender()
    return
  }
  const pid = dtm.value?.projectId
  if (!pid) {
    showBlocks.value = false
    overlayMsg.value = '该 DTM 未挂项目，无法叠加块段（块段按项目组织）'
    return
  }
  try {
    const res = await getBlockPrismsApi(mineId.value!, pid)
    const [bm, ov] = await Promise.all([import('../three/block-prism'), import('../three/dtm-overlay')])
    blockScene = bm.buildBlockPrisms(res.blocks, { labels: false })
    // 块段自建了局部原点：不搬过来就是整体平移几百米，而画面里仍然"整齐"
    ov.relocateTo(blockScene.group, blockScene.frame, s.frame)
    v.scene.add(blockScene.group)
    blockCount.value = res.blocks.length
    if (res.blocks.length === 0) {
      overlayMsg.value = '该项目还没有块段（先在 M3 圈定并划分块段）'
    } else {
      const moved = blockScene.box.clone()
      moved.min.add(blockScene.group.position)
      moved.max.add(blockScene.group.position)
      overlayMsg.value = moved.intersectsBox(s.box)
        ? ''
        : `块段范围与地形不相交（地形 ${footprint()}），请确认是否同一套坐标`
    }
    v.requestRender()
  } catch (e) {
    showBlocks.value = false
    toast({ title: '块段叠加失败', description: presentError(e, '块段叠加失败').message, variant: 'error' })
  }
}

watch(showHoles, applyHoles)
watch(showBlocks, applyBlocks)

// ===== 清理 =====

function teardown() {
  holeOverlay?.dispose()
  holeOverlay = null
  blockScene?.dispose()
  blockScene = null
  surface.value?.dispose()
  surface.value = null
  viewer.value?.dispose()
  viewer.value = null
  ready.value = false
}

onMounted(load)
onBeforeUnmount(teardown)


// ===== B-07 导出：等高线 / 剖面 DXF =====

/** 地形平面范围（从整网顶点算）。导出默认剖切线用它的中线。 */
function planeExtent() {
  const vs = meshInfo.value?.vertices ?? []
  if (!vs.length) return null
  let e0 = Infinity, e1 = -Infinity, n0 = Infinity, n1 = -Infinity
  for (const v of vs) {
    if (v[0] < e0) e0 = v[0]
    if (v[0] > e1) e1 = v[0]
    if (v[1] < n0) n0 = v[1]
    if (v[1] > n1) n1 = v[1]
  }
  return { e0, e1, n0, n1 }
}

/**
 * 导出用的等高距：跟随三维视图上选的那个。
 * 「自动」时用建场景时算出的推荐值；选了「关闭」（0）则退回 5 m ——
 * 关闭只表示"三维里别画"，不代表用户不想导出等高线。
 */
function exportInterval(): number {
  const n = Number(contourSel.value)
  if (contourSel.value === 'auto') return autoInterval.value > 0 ? autoInterval.value : 5
  return n > 0 ? n : 5
}

function saveBlob(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  a.click()
  URL.revokeObjectURL(url)
}

async function exportContours() {
  if (!mineId.value) return
  exporting.value = 'contour'
  try {
    const { blob, filename } = await exportContourDxfApi(mineId.value, dtmId.value, {
      interval: exportInterval(),
      indexEvery: 5,
    })
    saveBlob(blob, filename)
    toast({ title: '等高线 DXF 已导出', description: filename, variant: 'success' })
  } catch (e) {
    toast({ title: '导出失败', description: presentError(e).message, variant: 'error' })
  } finally {
    exporting.value = ''
  }
}

function openSection() {
  const r = planeExtent()
  if (!r) {
    toast({ title: '地形还没载入，稍后再试', variant: 'error' })
    return
  }
  // 默认：东西向穿过地形中线（最常用的一刀，也是"不知道选哪"时最中性的选择）
  const midN = Math.round((r.n0 + r.n1) / 2)
  sectionForm.value = { e1: Math.round(r.e0), n1: midN, e2: Math.round(r.e1), n2: midN }
  sectionOpen.value = true
}

async function exportSection() {
  if (!mineId.value) return
  const f = sectionForm.value
  if (Math.hypot(f.e2 - f.e1, f.n2 - f.n1) < 1e-6) {
    toast({ title: '起点与终点不能重合', variant: 'error' })
    return
  }
  exporting.value = 'section'
  try {
    const { blob, filename } = await exportSectionDxfApi(mineId.value, dtmId.value, {
      x1: f.e1, y1: f.n1, x2: f.e2, y2: f.n2,
    })
    saveBlob(blob, filename)
    toast({ title: '剖面 DXF 已导出', description: filename, variant: 'success' })
    sectionOpen.value = false
  } catch (e) {
    toast({ title: '导出失败', description: presentError(e).message, variant: 'error' })
  } finally {
    exporting.value = ''
  }
}

function goBack() {
  router.push({ name: 'surface-dtm' })
}
</script>

<template>
  <div class="space-y-4">
    <div v-if="mineError" class="rounded-lg border border-amber-500/40 bg-amber-500/10 p-4 text-sm">
      <TriangleAlert class="mr-1 inline size-4" />{{ mineError.message }}
    </div>

    <!-- 概要 -->
    <PageSection bare>
      <div class="flex flex-wrap items-center justify-between gap-3 border-b border-border px-6 py-4">
        <div class="flex items-center gap-3">
          <Button variant="ghost" size="sm" @click="goBack">
            <ArrowLeft class="mr-1 size-4" />返回
          </Button>
          <div>
            <h2 class="flex items-center gap-2 text-lg font-semibold">
              <Mountain class="size-5 text-primary" />
              {{ dtm?.code ?? '—' }}
              <Badge v-if="dtm" variant="outline" class="text-[10px]">v{{ dtm.versionNo }}</Badge>
              <Badge v-if="dtm" :variant="dtm.status === 'ready' ? 'success' : 'warning'">
                {{ dtm.status === 'ready' ? '可用' : dtm.status }}
              </Badge>
            </h2>
            <p class="mt-1 text-sm text-muted-foreground">
              {{ dtm?.name ?? '—' }}
              <span v-if="dtm?.hasHole" class="ml-2 text-amber-600">· 存在空洞：{{ dtm.holeNote || '未说明位置' }}</span>
            </p>
          </div>
        </div>
        <Button variant="outline" size="sm" :disabled="loading" @click="load">
          <RefreshCw class="mr-1 size-3.5" :class="{ 'animate-spin': loading }" />重载
        </Button>
      </div>

      <div class="grid grid-cols-2 gap-3 px-6 py-4 sm:grid-cols-3 lg:grid-cols-6">
        <div>
          <div class="text-[11px] text-muted-foreground">点数</div>
          <div class="text-sm font-medium tabular-nums">{{ fmtNum(dtm?.pointCount) }}</div>
        </div>
        <div>
          <div class="text-[11px] text-muted-foreground">三角面</div>
          <div class="text-sm font-medium tabular-nums">{{ fmtNum(dtm?.faceCount) }}</div>
        </div>
        <div>
          <div class="text-[11px] text-muted-foreground">分块</div>
          <div class="text-sm font-medium tabular-nums">{{ fmtNum(dtm?.chunkCount) }}</div>
        </div>
        <div>
          <div class="text-[11px] text-muted-foreground">高程范围</div>
          <div class="text-sm font-medium tabular-nums">
            {{ dtm?.zMin != null ? dtm.zMin.toFixed(2) : '—' }} ~ {{ dtm?.zMax != null ? dtm.zMax.toFixed(2) : '—' }}
          </div>
        </div>
        <div>
          <div class="text-[11px] text-muted-foreground">投影面积（后端）</div>
          <div class="text-sm font-medium tabular-nums">{{ fmtArea(dtm?.area) }}</div>
        </div>
        <div>
          <div class="text-[11px] text-muted-foreground">三角面积（按索引）</div>
          <div class="text-sm font-medium tabular-nums">{{ fmtArea(stats?.area) }}</div>
        </div>
      </div>
    </PageSection>

    <!-- 三维 -->
    <PageSection bare class="overflow-hidden">
      <div class="flex flex-wrap items-center gap-2 border-b border-border px-4 py-3">
        <Button variant="outline" size="sm" :disabled="!ready" @click="setView('iso')">轴测</Button>
        <Button variant="outline" size="sm" :disabled="!ready" @click="setView('top')">俯视</Button>
        <Button variant="outline" size="sm" :disabled="!ready" @click="setView('front')">正视</Button>
        <Button variant="outline" size="sm" :disabled="!ready" @click="setView('side')">侧视</Button>
        <Button variant="ghost" size="sm" :disabled="!ready" @click="resetView">
          <Crosshair class="mr-1 size-3.5" />复位
        </Button>

        <span class="mx-1 h-5 w-px bg-border" />

        <label class="flex items-center gap-1.5 text-xs text-muted-foreground">
          <Hash class="size-3.5" />等高线
          <select
            v-model="contourSel"
            class="h-8 rounded-md border border-border bg-card px-2 text-xs"
            :disabled="!ready"
          >
            <option v-for="o in contourOptions" :key="o.value" :value="o.value">{{ o.label }}</option>
          </select>
        </label>

        <label class="flex items-center gap-1.5 text-xs text-muted-foreground">
          <Scissors class="size-3.5" />剖切
          <select
            v-model="clipAxis"
            class="h-8 rounded-md border border-border bg-card px-2 text-xs"
            :disabled="!ready"
          >
            <option value="off">不剖</option>
            <option value="east">东西向（切东侧）</option>
            <option value="north">南北向（切南侧）</option>
            <option value="level">按高程（切上部）</option>
          </select>
        </label>
        <input
          v-if="clipAxis !== 'off'"
          v-model.number="clipKeep"
          type="range"
          min="5"
          max="95"
          step="1"
          class="h-1 w-28 accent-primary"
          :disabled="!ready"
        />
        <span v-if="clipAxis !== 'off'" class="text-[11px] tabular-nums text-muted-foreground">
          保留 {{ clipKeep }}%
        </span>

        <span class="mx-1 h-5 w-px bg-border" />

        <Button
          :variant="wireframe ? 'default' : 'outline'"
          size="sm"
          :disabled="!ready"
          @click="wireframe = !wireframe"
        >
          <Layers class="mr-1 size-3.5" />线框
        </Button>
        <Button
          :variant="showHoles ? 'default' : 'outline'"
          size="sm"
          :disabled="!ready"
          @click="showHoles = !showHoles"
        >
          钻孔 {{ showHoles ? `(${holeCount})` : '' }}
        </Button>
        <Button
          :variant="showBlocks ? 'default' : 'outline'"
          size="sm"
          :disabled="!ready || !dtm?.projectId"
          @click="showBlocks = !showBlocks"
        >
          <Boxes class="mr-1 size-3.5" />块段 {{ showBlocks ? `(${blockCount})` : '' }}
        </Button>

        <span class="mx-1 h-5 w-px bg-border" />

        <Button variant="outline" size="sm" :disabled="!ready || exporting !== ''" @click="exportContours">
          <Download class="mr-1 size-3.5" />
          {{ exporting === 'contour' ? '导出中…' : '等高线 DXF' }}
        </Button>
        <Button variant="outline" size="sm" :disabled="!ready || exporting !== ''" @click="openSection">
          <Download class="mr-1 size-3.5" />剖面 DXF
        </Button>
      </div>

      <!-- 剖面参数：默认东西向穿过地形中线，可改四个角点坐标 -->
      <div
        v-if="sectionOpen"
        class="flex flex-wrap items-end gap-2 border-b border-border bg-muted/30 px-4 py-3"
      >
        <span class="text-[11px] leading-8 text-muted-foreground">剖切线（工程坐标）</span>
        <label class="text-[11px] text-muted-foreground">
          起点 E
          <input
            v-model.number="sectionForm.e1"
            type="number"
            class="mt-0.5 block h-8 w-28 rounded-md border border-border bg-card px-2 text-xs tabular-nums"
          />
        </label>
        <label class="text-[11px] text-muted-foreground">
          起点 N
          <input
            v-model.number="sectionForm.n1"
            type="number"
            class="mt-0.5 block h-8 w-28 rounded-md border border-border bg-card px-2 text-xs tabular-nums"
          />
        </label>
        <label class="text-[11px] text-muted-foreground">
          终点 E
          <input
            v-model.number="sectionForm.e2"
            type="number"
            class="mt-0.5 block h-8 w-28 rounded-md border border-border bg-card px-2 text-xs tabular-nums"
          />
        </label>
        <label class="text-[11px] text-muted-foreground">
          终点 N
          <input
            v-model.number="sectionForm.n2"
            type="number"
            class="mt-0.5 block h-8 w-28 rounded-md border border-border bg-card px-2 text-xs tabular-nums"
          />
        </label>
        <Button size="sm" :disabled="exporting !== ''" @click="exportSection">
          {{ exporting === 'section' ? '导出中…' : '导出剖面' }}
        </Button>
        <Button variant="ghost" size="sm" @click="sectionOpen = false">取消</Button>
        <span class="text-[11px] leading-8 text-muted-foreground">
          剖面图横轴是累计距离、纵轴是高程（不是工程坐标）
        </span>
      </div>

      <div class="relative">
        <div
          ref="host"
          class="h-[calc(100vh-24rem)] min-h-[420px] w-full"
          :class="{ 'opacity-40': !ready }"
        />

        <!-- 状态覆盖层 -->
        <div
          v-if="loading"
          class="absolute inset-0 grid place-items-center bg-card/60 text-sm text-muted-foreground"
        >
          正在载入地形…
        </div>
        <div
          v-else-if="loadError || webglMsg"
          class="absolute inset-0 grid place-items-center p-6"
        >
          <EmptyState
            :title="webglMsg ? '三维视图不可用' : '无法显示地形'"
            :description="webglMsg || loadError"
          />
        </div>

        <!-- HUD -->
        <div
          v-if="ready && stats"
          class="pointer-events-none absolute bottom-3 left-3 rounded-lg border border-border/60 bg-card/85 px-3 py-2 text-[11px] leading-5 text-muted-foreground backdrop-blur"
        >
          <div>顶点 {{ fmtNum(stats.vertexCount) }} · 三角面 {{ fmtNum(stats.faceCount) }}</div>
          <div>高程 {{ stats.zMin.toFixed(2) }} ~ {{ stats.zMax.toFixed(2) }} m</div>
          <div>等高线间距 {{ stats.contourInterval > 0 ? `${stats.contourInterval} m` : '已关闭' }}</div>
          <div v-if="holesTruncated">钻孔仅显示前 {{ holes.length }} 个（共更多）</div>
          <div v-if="overlayMsg" class="text-amber-600">{{ overlayMsg }}</div>
        </div>

        <!-- 色标图例 -->
        <div
          v-if="ready && stats"
          class="pointer-events-none absolute right-3 top-3 w-28 rounded-lg border border-border/60 bg-card/85 p-2 text-[10px] backdrop-blur"
        >
          <div class="mb-1 flex justify-between text-muted-foreground">
            <span>高程</span><span>{{ stats.zMax.toFixed(0) }} m</span>
          </div>
          <div
            class="h-3 w-full rounded"
            style="background: linear-gradient(to right, #14532d, #2f7d4f, #86b84a, #d9c94b, #b8763f, #8c6a55, #f0ece4)"
          />
          <div class="mt-1 flex justify-between text-muted-foreground">
            <span>{{ stats.zMin.toFixed(0) }} m</span><span>低 → 高</span>
          </div>
        </div>
      </div>
    </PageSection>
  </div>
</template>
