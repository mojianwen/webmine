<script setup lang="ts">
/**
 * 矿体展示三维（M3 展示级：地形 + 矿体 + 钻孔同场景套合）
 *
 * 与 BlockPrisms3D 的区别（别当成同一个东西的升级版）：
 *   · BlockPrisms3D 是**作业图**：按中段叠、三类离散色、专标重叠，用来找错。
 *   · 本组件是**展示图**：按品位连续着色 + 地形 + 钻孔孔口同场景，用来给人看。
 *
 * 三条边界：
 *   ① **只读**。不改边界、不写库、不参与计算。
 *   ② **不猜数据**：没有厚度只画轮廓、没有高程进"未定位"、失格计算只上灰。
 *   ③ **可降级**：无 WebGL / 无块段 / 几何异常，只出一句提示，不影响别的页面。
 */
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { listHolesApi, type HoleView } from '../api/geo'
import { getBlockPrismsApi, type BlockPrismResult } from '../api/reserve'
import { getDtmMeshApi, listDtmsApi } from '../api/surface'
import type { DtmMeshData } from '../three/dtm-surface'
import type {
  OrebodyColorMode,
  OrebodyHoleInput,
  OrebodyPick,
  OrebodyScene,
} from '../three/orebody-scene'
import { legendStops, rampCssGradient } from '../three/grade-scale'
import { fmt } from '../three/trajectory'
import type { Viewer, ViewPreset } from '../three/viewer'
import { supportsWebGL } from '../three/webgl'

const props = withDefaults(
  defineProps<{
    mineId: number
    projectId: number
    /** 视口高度（px）；fill=true 时忽略此值，改为撑满父容器 */
    height?: number
    /**
     * 撑满父容器（整页展示用）。
     *
     * 要求父容器自己有确定高度（如 lg:h-[calc(100vh-11rem)]），否则 flex-1 算不出东西，
     * 表现是"卡片塌成一条"。与 BasicLayout 的 <main> 无定高是同一类坑。
     */
    fill?: boolean
  }>(),
  { height: 560, fill: false },
)

const emit = defineEmits<{ (e: 'pick', blockId: number): void }>()

const host = ref<HTMLDivElement | null>(null)
const viewer = shallowRef<Viewer | null>(null)
const scene = shallowRef<OrebodyScene | null>(null)
const threeMod = shallowRef<typeof import('three') | null>(null)
const sceneMod = shallowRef<typeof import('../three/orebody-scene') | null>(null)

const mounting = ref(false)
const loading = ref(false)
const ready = ref(false)
const errorMsg = ref('')
const noticeMsg = ref('')
const picked = ref<OrebodyPick | null>(null)
const autoRotate = ref(false)

const data = ref<BlockPrismResult | null>(null)
const terrainMesh = ref<DtmMeshData | null>(null)
const terrainLabel = ref('')
const holes = ref<OrebodyHoleInput[]>([])
const holeTotal = ref(0)

/* ===== 控件状态（都不落库：这是看图时的临时设置） ===== */
const mode = ref<OrebodyColorMode>('grade')
const element = ref('')
const showTerrain = ref(true)
const showHoles = ref(true)
const invalidOnly = ref(false)
/**
 * 矿体表面是否平滑。
 *
 * 默认开：块段法是"阶梯离散"，不平滑时 32 个块就是 32 个高低错落的箱子，
 * 拿去汇报会被问"这是矿体还是积木"。
 * 但平滑会挪动顶点（顶/底面离开原始高程），所以必须能一键切回"原始块段"，
 * 让看图的人自己确认"原貌长什么样"。
 */
const smooth = ref(true)
const categoryOn = ref<Record<string, boolean>>({ measured: true, indicated: true, inferred: true })

const CATEGORIES = [
  { key: 'measured', label: '探明', color: '#22d3ee' },
  { key: 'indicated', label: '控制', color: '#a78bfa' },
  { key: 'inferred', label: '推断', color: '#94a3b8' },
]

const elements = computed(() => data.value?.elements ?? [])
const stats = computed(() => scene.value?.stats ?? null)

const hud = computed(() => {
  const s = stats.value
  if (!s) return []
  const rows = [
    { label: '块段', value: `${s.blockCount} 块` },
    { label: '成体', value: `${s.prismCount} 块` },
    { label: '仅轮廓', value: `${s.outlineOnlyCount} 块` },
    { label: '吨位', value: `${fmt(s.tonnage / 10000, 1)} 万 t` },
  ]
  if (s.avgGrade !== null) {
    rows.push({ label: `平均品位${element.value ? `（${element.value}）` : ''}`, value: fmt(s.avgGrade, 3) })
  }
  if (s.terrainFaceCount) rows.push({ label: '地形面', value: `${s.terrainFaceCount.toLocaleString()} 面` })
  if (s.holeCount) rows.push({ label: '钻孔', value: `${s.holeCount} 孔` })
  rows.push({
    label: '几何',
    value: s.smoothed ? `平滑 · ${s.smoothTriangleCount.toLocaleString()} 面` : '原始块段',
  })
  return rows
})

/** 数据提醒：只列"看图的人需要知道"的问题，不堆术语。 */
const notices = computed(() => {
  const s = stats.value
  if (!s) return []
  const out: string[] = []
  // 地形被跳过要第一个说：图上看不到地形，人会以为"加载失败"
  if (s.terrainSkipped) {
    const km = s.terrainAwayMetres / 1000
    out.push(
      `地形与块段不在同一坐标范围（相距约 ${fmt(km, 0)} km），已隐藏地形。多半是演示数据用了占位坐标，真实数据不会这样`,
    )
  }
  if (s.holeSkipped) out.push(`${s.holeSkipped} 个钻孔没有孔口坐标、或不在本块段范围内，未画`)
  if (s.unlocatedCount) out.push(`${s.unlocatedCount} 块没有高程（未回填底板、也没挂中段），只画虚线轮廓、不摆三维体`)
  if (s.invalidCount) out.push(`${s.invalidCount} 块的计算结果已失格（图形改过），按灰色显示，不进吨位`)
  if (s.missingThicknessCount) out.push(`${s.missingThicknessCount} 块缺少有效厚度，只画了虚线轮廓`)
  if (s.overlapPairCount) out.push(`${s.overlapPairCount} 对块段边界重叠，吨位可能重复计算`)
  if (mode.value === 'grade' && !element.value) out.push('当前没有可着色的元素（块段都还没算过品位），已退回类别配色')
  // 平滑必须说明白：这是渲染层的示意曲面。
  // 位移小的时候（南坪实测 1.3 m）形状就是计算结果，别把话说重了；
  // 位移大时必须明确"高程已经不等于计算值"，否则图上那个漂亮曲面会被当成可量的结论。
  if (s.smoothed) {
    out.push(
      s.smoothMaxShift <= 3
        ? `矿体表面已加密平滑（顶点最大移动 ${fmt(s.smoothMaxShift, 1)} m，对高程影响可忽略），形状即块段计算结果`
        : `矿体表面已平滑（示意）：顶点最大移动 ${fmt(s.smoothMaxShift, 1)} m，顶/底板高程已不是计算值`,
    )
  }
  return out
})

const legendStopsView = computed(() => {
  const s = stats.value
  if (!s || mode.value !== 'grade' || !element.value) return []
  return legendStops(s.gradeMin, s.gradeMax, 5)
})

/* ===== 场景装配 ===== */

function currentFilters() {
  const allOn = CATEGORIES.every((c) => categoryOn.value[c.key])
  return {
    categories: allOn ? null : CATEGORIES.filter((c) => categoryOn.value[c.key]).map((c) => c.key),
    mode: mode.value,
    element: element.value,
    invalidOnly: invalidOnly.value,
  }
}

function rebuild(resetCamera = true) {
  const v = viewer.value
  const sm = sceneMod.value
  const d = data.value
  if (!v || !sm) return
  if (scene.value) {
    v.scene.remove(scene.value.group)
    scene.value.dispose()
    scene.value = null
  }
  ready.value = false
  picked.value = null
  if (!d || !d.blocks.length) return

  try {
    const built = sm.buildOrebodyScene({
      blocks: d.blocks,
      terrain: showTerrain.value ? terrainMesh.value : null,
      holes: showHoles.value ? holes.value : [],
      element: element.value,
      labels: d.blocks.length <= 40,
      smooth: smooth.value,
    })
    v.scene.add(built.group)
    if (resetCamera) {
      v.setView('iso')
      v.fit(built.box, 1.1)
    }
    built.setFilters(currentFilters())
    scene.value = built
    ready.value = true
    errorMsg.value = ''
    v.requestRender()
  } catch (e) {
    errorMsg.value = `矿体场景构建失败（${e instanceof Error ? e.message : '未知原因'}）`
    ready.value = false
  }
}

function applyFilters() {
  scene.value?.setFilters(currentFilters())
  viewer.value?.requestRender()
}

/* ===== 数据加载 ===== */

async function loadPrisms() {
  if (!props.mineId || !props.projectId) {
    data.value = null
    errorMsg.value = '还没有选择储量项目，矿体展示暂不可用。'
    return false
  }
  const r = await getBlockPrismsApi(props.mineId, props.projectId)
  data.value = r
  if (!element.value && r.elements.length) element.value = r.elements[0]
  if (!r.blocks.length) {
    errorMsg.value = '这个项目还没有块段。先在「块段划分」里画一圈边界，再回来看。'
    return false
  }
  return true
}

/** 地形：取该项目（或该矿山）最新一个 ready 的 DTM 整网。失败不影响矿体显示。 */
async function loadTerrain() {
  terrainMesh.value = null
  terrainLabel.value = ''
  if (!props.mineId) return
  try {
    const list = await listDtmsApi(props.mineId, props.projectId || undefined)
    const readyOnes = list.filter((d) => d.status === 'ready')
    if (!readyOnes.length) return
    // 版本号最大的那份 = 最新构建的地形
    const latest = readyOnes.sort((a, b) => b.versionNo - a.versionNo || b.id - a.id)[0]
    const mesh = await getDtmMeshApi(props.mineId, latest.id)
    if (!mesh.vertices.length || !mesh.faces.length) return
    terrainMesh.value = { vertices: mesh.vertices, faces: mesh.faces }
    terrainLabel.value = `${mesh.name} v${mesh.versionNo}`
  } catch {
    // 地形是参考层，拿不到就不画，不打断矿体展示
    terrainMesh.value = null
  }
}

/** 钻孔孔口：一次列表（size=200 是后端上限，超过会静默回落成 20，必须显式写）。 */
async function loadHoles() {
  holes.value = []
  holeTotal.value = 0
  if (!props.mineId) return
  try {
    const r = await listHolesApi(props.mineId, { size: 200 })
    holeTotal.value = r.total
    holes.value = (r.items ?? []).map((h: HoleView) => ({
      holeNo: h.holeNo,
      e: h.collar.e,
      n: h.collar.n,
      z: h.collar.z,
      depthMax: h.depthMax,
    }))
  } catch {
    holes.value = []
  }
}

async function init(): Promise<boolean> {
  const el = host.value
  if (!el) return false
  if (!supportsWebGL()) {
    errorMsg.value = '当前环境不支持 WebGL（远程桌面或已禁用硬件加速时常见），矿体展示已关闭。'
    return false
  }
  mounting.value = true
  try {
    const [vm, sm, tm] = await Promise.all([
      import('../three/viewer'),
      import('../three/orebody-scene'),
      import('three'),
    ])
    sceneMod.value = sm
    threeMod.value = tm
    viewer.value = vm.createViewer(el)
    const dom = viewer.value.renderer.domElement
    dom.addEventListener('pointerdown', onPointerDown)
    dom.addEventListener('pointerup', onPointerUp)
    return true
  } catch (e) {
    errorMsg.value = `三维初始化失败（${e instanceof Error ? e.message : '未知原因'}），矿体展示已关闭。`
    return false
  } finally {
    mounting.value = false
  }
}

async function loadAll() {
  loading.value = true
  noticeMsg.value = ''
  try {
    const ok = await loadPrisms()
    if (ok) {
      await Promise.all([loadTerrain(), loadHoles()])
      rebuild()
      if (holeTotal.value > holes.value.length) {
        noticeMsg.value = `钻孔共 ${holeTotal.value} 个，图上显示前 ${holes.value.length} 个（按编号排序）`
      }
    }
  } catch (e) {
    errorMsg.value = `矿体数据加载失败（${e instanceof Error ? e.message : '未知原因'}）`
  } finally {
    loading.value = false
  }
}

onMounted(async () => {
  if (!(await init())) return
  await loadAll()
})

onBeforeUnmount(() => {
  const dom = viewer.value?.renderer.domElement
  dom?.removeEventListener('pointerdown', onPointerDown)
  dom?.removeEventListener('pointerup', onPointerUp)
  if (scene.value) scene.value.dispose()
  viewer.value?.dispose()
  viewer.value = null
  scene.value = null
})

watch(
  () => `${props.mineId}|${props.projectId}`,
  () => {
    element.value = ''
    picked.value = null
    void loadAll()
  },
)

// 着色模式/元素/类别/失格：只改材质，不重建场景（重建会跳镜头）
watch([mode, element, invalidOnly, categoryOn], () => applyFilters(), { deep: true })

// 叠加层开关：必须重建（地形与钻孔是独立 group，不在筛选逻辑里）
watch([showTerrain, showHoles, smooth], () => rebuild(false))

watch(autoRotate, (v) => {
  const vr = viewer.value
  if (!vr) return
  vr.controls.autoRotate = v
  vr.requestRender()
})

/* ===== 交互 ===== */

let raycaster: import('three').Raycaster | null = null
let ndc: import('three').Vector2 | null = null
let downAt: { x: number; y: number } | null = null

function onPointerDown(ev: PointerEvent) {
  downAt = { x: ev.clientX, y: ev.clientY }
}

function onPointerUp(ev: PointerEvent) {
  const start = downAt
  downAt = null
  if (!start) return
  // 位移 > 4px 判为"转视角"，否则每次旋转都会随机选中一块
  if (Math.hypot(ev.clientX - start.x, ev.clientY - start.y) > 4) return
  pick(ev)
}

function pick(ev: PointerEvent) {
  const el = host.value
  const v = viewer.value
  const s = scene.value
  const THREE = threeMod.value
  if (!el || !v || !s || !THREE) return
  if (!raycaster) {
    raycaster = new THREE.Raycaster()
    ndc = new THREE.Vector2()
  }
  const r = el.getBoundingClientRect()
  ndc!.set(((ev.clientX - r.left) / r.width) * 2 - 1, -((ev.clientY - r.top) / r.height) * 2 + 1)
  raycaster.setFromCamera(ndc!, v.camera)

  // 只对可见 Mesh 求交：边线/轮廓线不算，否则点到一条线就"选中"整块
  const meshes: import('three').Object3D[] = []
  s.group.traverse((obj) => {
    const m = obj as import('three').Mesh
    if (m.isMesh && obj.visible) meshes.push(obj)
  })
  const hits = raycaster.intersectObjects(meshes, false)
  if (!hits.length) return
  let cur: import('three').Object3D | null = hits[0].object
  for (let i = 0; i < 4 && cur; i++) {
    const info = cur.userData?.pick as OrebodyPick | undefined
    if (info) {
      picked.value = info
      s.highlight(info.blockId)
      v.requestRender()
      emit('pick', info.blockId)
      return
    }
    cur = cur.parent
  }
}

function setView(preset: ViewPreset) {
  const v = viewer.value
  if (!v) return
  autoRotate.value = false
  v.setView(preset, scene.value?.box)
}

/** 聚焦矿体：用只含块段的包围盒取景。钻孔散布范围常比矿体大数倍，不聚焦就看不清矿。 */
function focusOrebody() {
  const v = viewer.value
  const s = scene.value
  if (!v || !s) return
  autoRotate.value = false
  if (s.blockBox.isEmpty()) return
  v.setView('iso')
  v.fit(s.blockBox, 1.1)
}

function resetView() {
  const v = viewer.value
  const s = scene.value
  if (!v || !s) return
  autoRotate.value = false
  s.highlight(null)
  picked.value = null
  v.setView('iso')
  v.fit(s.box, 1.1)
}

function toggleCategory(key: string) {
  categoryOn.value[key] = !categoryOn.value[key]
}

/** 导出当前视角（报告配图用；viewer 已开 preserveDrawingBuffer）。 */
function snapshot() {
  const v = viewer.value
  if (!v) return
  v.requestRender()
  try {
    const url = v.renderer.domElement.toDataURL('image/png')
    const a = document.createElement('a')
    a.href = url
    a.download = `矿体展示-${props.projectId}.png`
    a.click()
  } catch (e) {
    errorMsg.value = `导出图片失败：${e instanceof Error ? e.message : '未知原因'}`
  }
}

/** 外部（页面按钮）刷新用。 */
async function reload() {
  await loadAll()
}

defineExpose({ reload })
</script>

<template>
  <div
    class="overflow-hidden rounded-xl border border-slate-800/70 bg-slate-950 shadow-sm"
    :class="fill ? 'flex h-full min-h-0 flex-col' : ''"
  >
    <!-- 工具条 -->
    <div class="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-slate-800/70 px-3 py-2">
      <div class="flex flex-wrap items-center gap-2 text-xs">
        <span class="font-medium text-slate-100">矿体展示三维</span>
        <span class="text-slate-500">·</span>
        <template v-if="elements.length">
          <button
            class="h-7 rounded border px-2 text-[11px]"
            :class="mode === 'grade'
              ? 'border-cyan-500/60 bg-cyan-500/15 text-cyan-200'
              : 'border-slate-700 text-slate-300 hover:bg-slate-800'"
            @click="mode = 'grade'"
          >
            按品位
          </button>
          <button
            class="h-7 rounded border px-2 text-[11px]"
            :class="mode === 'category'
              ? 'border-cyan-500/60 bg-cyan-500/15 text-cyan-200'
              : 'border-slate-700 text-slate-300 hover:bg-slate-800'"
            @click="mode = 'category'"
          >
            按类别
          </button>
          <select
            v-if="mode === 'grade'"
            v-model="element"
            class="h-7 rounded border border-slate-700 bg-slate-900 px-1.5 text-[11px] text-slate-200"
          >
            <option v-for="e in elements" :key="e" :value="e">{{ e }}</option>
          </select>
        </template>
        <span v-else class="text-[11px] text-slate-500">（尚未计算品位，只能按类别看）</span>
      </div>

      <div class="flex flex-wrap items-center gap-1">
        <button
          v-for="c in CATEGORIES"
          :key="c.key"
          class="flex h-7 items-center gap-1 rounded border border-slate-700 px-2 text-[11px] text-slate-300 hover:bg-slate-800"
          :class="{ 'bg-slate-800/80 text-slate-100': categoryOn[c.key] }"
          @click="toggleCategory(c.key)"
        >
          <span
            class="inline-block h-2 w-2 rounded-sm"
            :style="{ background: c.color, opacity: categoryOn[c.key] ? 1 : 0.35 }"
          />
          {{ c.label }}
        </button>
        <button
          class="h-7 rounded border px-2 text-[11px]"
          :class="invalidOnly
            ? 'border-rose-500/50 bg-rose-500/15 text-rose-200'
            : 'border-slate-700 text-slate-300 hover:bg-slate-800'"
          title="只看计算结果已失格的块段（图形改过、数字作废）"
          @click="invalidOnly = !invalidOnly"
        >
          只看失格
        </button>
        <span class="mx-1 h-4 w-px bg-slate-700" />
        <button
          class="h-7 rounded border px-2 text-[11px]"
          :class="showTerrain
            ? 'border-slate-600 bg-slate-800/80 text-slate-100'
            : 'border-slate-700 text-slate-400 hover:bg-slate-800'"
          @click="showTerrain = !showTerrain"
        >
          地形
        </button>
        <button
          class="h-7 rounded border px-2 text-[11px]"
          :class="showHoles
            ? 'border-slate-600 bg-slate-800/80 text-slate-100'
            : 'border-slate-700 text-slate-400 hover:bg-slate-800'"
          @click="showHoles = !showHoles"
        >
          钻孔
        </button>
        <button
          class="h-7 rounded border px-2 text-[11px]"
          :class="smooth
            ? 'border-cyan-500/60 bg-cyan-500/15 text-cyan-200'
            : 'border-slate-700 text-slate-300 hover:bg-slate-800'"
          title="平滑：把块段的阶梯边界磨成连续曲面。切回原始块段可看计算边界的原貌（高程更准，但像积木）"
          @click="smooth = !smooth"
        >
          {{ smooth ? '平滑' : '原始块段' }}
        </button>
        <span class="mx-1 h-4 w-px bg-slate-700" />
        <button class="h-7 rounded border border-slate-700 px-2 text-[11px] text-slate-300 hover:bg-slate-800" @click="setView('iso')">轴测</button>
        <button class="h-7 rounded border border-slate-700 px-2 text-[11px] text-slate-300 hover:bg-slate-800" @click="setView('top')">俯视</button>
        <button class="h-7 rounded border border-slate-700 px-2 text-[11px] text-slate-300 hover:bg-slate-800" @click="setView('front')">正视</button>
        <button
          class="h-7 rounded border border-slate-700 px-2 text-[11px] text-slate-300 hover:bg-slate-800"
          :class="{ 'bg-cyan-500/20 text-cyan-200': autoRotate }"
          @click="autoRotate = !autoRotate"
        >
          自转
        </button>
        <button
          class="h-7 rounded border border-slate-700 px-2 text-[11px] text-slate-300 hover:bg-slate-800"
          title="只框住矿体（钻孔散布范围通常比矿体大几倍，不聚焦就看不清矿）"
          @click="focusOrebody"
        >
          聚焦矿体
        </button>
        <button class="h-7 rounded border border-slate-700 px-2 text-[11px] text-slate-300 hover:bg-slate-800" @click="resetView">复位</button>
        <button class="h-7 rounded border border-slate-700 px-2 text-[11px] text-slate-300 hover:bg-slate-800" @click="snapshot">存图</button>
      </div>
    </div>

    <!-- 提醒：只放需要人知道的问题 -->
    <div
      v-if="notices.length || noticeMsg"
      class="shrink-0 border-b border-amber-500/25 bg-amber-500/10 px-3 py-1.5 text-[11px] leading-5 text-amber-200/90"
    >
      <p v-if="noticeMsg">· {{ noticeMsg }}</p>
      <p v-for="(n, i) in notices" :key="i">· {{ n }}</p>
    </div>

    <!-- 视口：fill 时撑满剩余高度，否则用固定 height -->
    <div
      class="relative"
      :class="fill ? 'min-h-0 flex-1' : ''"
      :style="fill ? undefined : { height: `${height}px` }"
    >
      <div
        ref="host"
        class="absolute inset-0"
        style="background: radial-gradient(120% 90% at 30% 0%, #10233c 0%, #0a1220 45%, #05080f 100%)"
      />

      <div
        v-if="errorMsg"
        class="absolute inset-0 flex items-center justify-center p-6 text-center text-xs leading-relaxed text-slate-400"
      >
        <div>
          <p class="mb-1 font-medium text-slate-300">矿体展示不可用</p>
          <p>{{ errorMsg }}</p>
        </div>
      </div>

      <!-- HUD：展示图的第一排数字 -->
      <div v-if="ready" class="pointer-events-none absolute left-3 top-3 flex flex-wrap gap-1.5">
        <div
          v-for="item in hud"
          :key="item.label"
          class="rounded-md border border-slate-700/60 bg-slate-900/70 px-2 py-1 backdrop-blur-sm"
        >
          <div class="text-[10px] leading-none text-slate-400">{{ item.label }}</div>
          <div class="mt-0.5 text-[12px] font-medium leading-none text-slate-100">{{ item.value }}</div>
        </div>
      </div>

      <!-- 拾取卡 -->
      <div
        v-if="picked"
        class="absolute right-3 top-3 w-[236px] rounded-lg border border-slate-700 bg-slate-900/95 px-2.5 py-2 text-[11px] text-slate-300 shadow-xl backdrop-blur"
      >
        <div class="mb-1 flex items-center gap-1.5">
          <span class="font-medium text-slate-100">{{ picked.blockNo }}</span>
          <span class="rounded bg-slate-800 px-1 py-0.5 text-[10px] text-slate-400">{{ picked.levelCode }}</span>
        </div>
        <div class="tabular-nums text-slate-400">
          底板 {{ fmt(picked.elevation, 1) }} m ·
          {{ picked.thickness === null ? '厚度未知' : `厚 ${fmt(picked.thickness, 2)} m` }}
        </div>
        <div class="mt-0.5 tabular-nums text-slate-400">
          吨位 {{ picked.tonnage === null ? '—' : `${fmt(picked.tonnage / 10000, 2)} 万 t` }}
        </div>
        <div v-if="Object.keys(picked.grades).length" class="mt-1 space-y-0.5 border-t border-slate-800 pt-1">
          <div v-for="(v, k) in picked.grades" :key="k" class="flex justify-between tabular-nums">
            <span class="text-slate-500">{{ k }}</span>
            <span class="text-slate-200">{{ fmt(v, 3) }}</span>
          </div>
        </div>
        <div v-else class="mt-1 text-slate-500">无品位数据</div>
        <div v-if="picked.calcValid === false" class="mt-1 text-rose-300">计算结果已失格</div>
        <div v-if="picked.overlaps.length" class="mt-1 text-rose-300">
          与 {{ picked.overlaps.length }} 块重叠
        </div>
      </div>

      <!-- 图例 -->
      <div v-if="ready" class="pointer-events-none absolute bottom-3 left-3 max-w-[320px] text-[10px] leading-4 text-slate-400">
        <template v-if="mode === 'grade' && element && legendStopsView.length">
          <div class="mb-1 flex items-center gap-1.5 text-slate-300">
            <span class="font-medium">{{ element }}</span>
            <span class="text-slate-500">品位（本次数据实际范围）</span>
          </div>
          <div class="h-2 w-[240px] rounded-sm" :style="{ background: rampCssGradient() }" />
          <div class="mt-0.5 flex w-[240px] justify-between tabular-nums text-slate-500">
            <span>{{ fmt(legendStopsView[0].value, 2) }}</span>
            <span>{{ fmt(legendStopsView[Math.floor(legendStopsView.length / 2)].value, 2) }}</span>
            <span>{{ fmt(legendStopsView[legendStopsView.length - 1].value, 2) }}</span>
          </div>
        </template>
        <div v-else class="flex flex-wrap items-center gap-2">
          <span v-for="c in CATEGORIES" :key="c.key" class="flex items-center gap-1">
            <span class="inline-block h-2 w-2 rounded-sm" :style="{ background: c.color }" />
            {{ c.label }}
          </span>
        </div>
        <div class="mt-1 flex flex-wrap items-center gap-2">
          <span class="flex items-center gap-1">
            <span class="inline-block h-2 w-2 rounded-sm" style="background: #475569" />
            计算失格
          </span>
          <span class="flex items-center gap-1">
            <span class="inline-block h-2 w-2 rounded-sm" style="background: #b45309" />
            无高程
          </span>
          <span v-if="showHoles && holes.length" class="flex items-center gap-1">
            <span class="inline-block h-2 w-2 rounded-sm" style="background: #64d2ff" />
            钻孔孔口
          </span>
        </div>
        <div class="mt-1 text-slate-500">
          棱柱底面 = 底板高程，向上挤出竖直厚度<template v-if="terrainLabel && stats?.terrainFaceCount">；地形 {{ terrainLabel }}</template>
        </div>
      </div>

      <div v-if="ready" class="pointer-events-none absolute bottom-3 right-3 text-[10px] text-slate-500">
        拖拽旋转 · 滚轮缩放 · 右键平移 · 点一块看品位
      </div>

      <div
        v-if="!ready && !errorMsg"
        class="absolute inset-0 flex items-center justify-center text-xs text-slate-500"
      >
        {{ mounting || loading ? '正在装配矿体场景…' : '等待块段数据…' }}
      </div>
    </div>
  </div>
</template>
