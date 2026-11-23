<script setup lang="ts">
/**
 * 断面切片墙三维视图（PG-47 增强 / S2）
 *
 * 一句话：把**一个系列**的所有断面按桩号摆成一面"墙"，每条断面上画它的矿体/夹石轮廓。
 * 这是断面法计算的唯一输入，也是二维清单永远讲不清的那件事——
 * "0 线和 50 线之间的矿体是不是连着的"，只能靠着墙看。
 *
 * 边界（与 S1 单孔同一套）：
 *   · **只读**。不做任何录入、坐标拾取回写。点击一片断面只是"通知父页面选中它"。
 *   · **不做第二套计算**。面积、桩号、是否自交全部取后端已落库的值；
 *     三维里连"净面积"都不加总（矿体 − 夹石 的口径在服务端，前端再算一遍就有两个答案）。
 *   · **失败可降级**：WebGL 不可用、系列为空、几何构建异常，一律退化成一句提示，
 *     页面左侧清单与右侧编辑区照常可用。
 *   · **数据自己拉**：`/wall` 是专为三维做的聚合接口，页面别处用不到它，
 *     挂在父页面反而要多维护一份 state。父页面只传 mineId + seriesId。
 *
 * 交互上唯一"重"的地方是点击拾取，两个必须做对的细节：
 *   ① 面片是半透明且互相穿插的（夹石贴着矿体），所以只对 **Mesh** 求交，别把
 *      边框线（Line）也算进去——否则点到一条线就"选中"了整片断面，很莫名其妙；
 *   ② 拖拽旋转结束时也会触发 click，必须用"按下到抬起的位移 < 阈值"来区分
 *      拖动与点选，否则每次转视角都会随机选中一片墙。
 */
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { getSectionWallApi, type SectionWallResult } from '../api/reserve'
import type { SectionWallScene } from '../three/section-wall'
import type { Viewer, ViewPreset } from '../three/viewer'
import { fmt } from '../three/trajectory'
import { supportsWebGL } from '../three/webgl'

const props = withDefaults(
  defineProps<{
    mineId: number
    seriesId: number
    /** 视口高度（px）。父页面按版面需要调，组件不自作主张。 */
    height?: number
    /** 父页面当前选中的断面：把左侧清单的点选映射到墙上的一片。 */
    focusSectionId?: number | null
  }>(),
  { height: 440, focusSectionId: null },
)

const emit = defineEmits<{ (e: 'pick', sectionId: number): void }>()

const host = ref<HTMLDivElement | null>(null)
const loading = ref(false)
const errorMsg = ref('')
const ready = ref(false)
const mounting = ref(false)
const autoRotate = ref(false)
const data = ref<SectionWallResult | null>(null)
const wallIssues = ref<{ kind: string; message: string }[]>([])

/** 轮廓类型开关：默认全开。关掉是"这层太乱，先只看矿体"这种临时诉求，不落库。 */
const kindOn = ref<Record<string, boolean>>({ ore: true, waste: true, outline: true })
const KINDS = [
  { key: 'ore', label: '矿体', color: '#22d3ee' },
  { key: 'waste', label: '夹石', color: '#f97316' },
  { key: 'outline', label: '辅助轮廓', color: '#64748b' },
]

const viewer = shallowRef<Viewer | null>(null)
const scene = shallowRef<SectionWallScene | null>(null)
type WallModule = typeof import('../three/section-wall')
type ThreeModule = typeof import('three')
const wallMod = shallowRef<WallModule | null>(null)
const threeMod = shallowRef<ThreeModule | null>(null)

const stats = computed(() => scene.value?.stats ?? null)
const spacing = computed(() => data.value?.series.spacing ?? 0)

/** 一条轮廓都没画时，墙上只有虚线位置线——必须说清，否则会被当成"矿体没了"。 */
const nothingDrawn = computed(
  () => !!stats.value && stats.value.sectionCount > 0 && stats.value.drawnCount === 0,
)

const hud = computed(() => {
  const s = stats.value
  if (!s) return []
  return [
    { label: '断面', value: `${s.sectionCount} 片` },
    { label: '已绘制', value: `${s.drawnCount} 片` },
    { label: '轮廓', value: `${s.polygonCount} 条` },
    { label: '矿体面积', value: `${fmt(s.oreArea, 0)} m²` },
    { label: '夹石面积', value: `${fmt(s.wasteArea, 0)} m²` },
  ]
})

/* ===== 场景装配 ===== */

function rebuild(resetCamera = true) {
  const v = viewer.value
  const wm = wallMod.value
  const d = data.value
  if (!v || !wm) return
  // 先拆旧几何：换系列/重新加载都走这里，不拆就是显存泄漏（三维页会反复进出）
  if (scene.value) {
    v.scene.remove(scene.value.group)
    scene.value.dispose()
    scene.value = null
  }
  ready.value = false
  wallIssues.value = []
  if (!d || !d.sections.length) return

  try {
    // 直接把接口结构交给构建器：字段名就是契约，后端改了名字这里会编译报错，
    // 比手工 map 一遍（字段名写错只会得到 undefined，不报错）安全得多。
    const built = wm.buildSectionWall(d.sections)
    v.scene.add(built.group)
    // 顺序要紧：先定方向、再框选（viewer.setView 内部已是这个顺序）
    if (resetCamera) {
      v.setView('iso')
      v.fit(built.box, 1.1)
    }
    for (const k of KINDS) built.setKindVisible(k.key, kindOn.value[k.key] !== false)
    built.highlight(props.focusSectionId)
    wallIssues.value = built.issues
    scene.value = built
    ready.value = true
    errorMsg.value = ''
    v.requestRender()
  } catch (e) {
    errorMsg.value = `切片墙构建失败（${e instanceof Error ? e.message : '未知原因'}）`
    ready.value = false
  }
}

/** 初始化视口。返回是否可用——不可用时调用方**不要**再去拉数据或覆盖提示。 */
async function init(): Promise<boolean> {
  const el = host.value
  if (!el) return false
  if (!supportsWebGL()) {
    errorMsg.value = '当前环境不支持 WebGL（远程桌面或已禁用硬件加速时常见），三维切片墙已关闭。'
    return false
  }
  mounting.value = true
  try {
    const [vm, wm, tm] = await Promise.all([
      import('../three/viewer'),
      import('../three/section-wall'),
      import('three'),
    ])
    wallMod.value = wm
    threeMod.value = tm
    viewer.value = vm.createViewer(el)
    const dom = viewer.value.renderer.domElement
    dom.addEventListener('pointerdown', onPointerDown)
    dom.addEventListener('pointerup', onPointerUp)
    return true
  } catch (e) {
    errorMsg.value = `三维初始化失败（${e instanceof Error ? e.message : '未知原因'}），三维切片墙已关闭。`
    return false
  } finally {
    mounting.value = false
  }
}

async function load() {
  if (!props.mineId || !props.seriesId) {
    data.value = null
    errorMsg.value = '还没有选择断面系列，三维切片墙暂不可用。'
    return
  }
  loading.value = true
  try {
    data.value = await getSectionWallApi(props.mineId, props.seriesId)
    if (!data.value.sections.length) {
      errorMsg.value = '这个系列还没有断面（或全部缺少位置线），先到「断面系列管理」切制。'
      return
    }
    rebuild()
  } catch (e) {
    data.value = null
    errorMsg.value = `切片数据加载失败（${e instanceof Error ? e.message : '未知原因'}）。`
  } finally {
    loading.value = false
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
  if (scene.value) scene.value.dispose()
  viewer.value?.dispose()
  viewer.value = null
  scene.value = null
})

// 换系列才重新拉数据；同一系列不轮询（保存后由父页面调 reload()）
watch(
  () => `${props.mineId}|${props.seriesId}`,
  () => void load(),
)

// 高亮只改材质，不重建：重建会重置视角，点一下左侧清单就"跳镜头"很讨厌
watch(
  () => props.focusSectionId,
  (id) => {
    scene.value?.highlight(id ?? null)
    viewer.value?.requestRender()
  },
)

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
  // 拖动旋转也会走到 pointerup：位移超过 4 px 就当成"转视角"，不当点选
  if (Math.hypot(ev.clientX - start.x, ev.clientY - start.y) > 4) return
  pick(ev)
}

/** 从命中的网格往上找所属断面（Mesh 的父节点就是该断面的 Group）。 */
function ownerSectionId(obj: import('three').Object3D): number | null {
  let cur: import('three').Object3D | null = obj
  for (let i = 0; i < 4 && cur; i++) {
    const id = cur.userData?.sectionId
    if (typeof id === 'number') return id
    cur = cur.parent
  }
  return null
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

  const meshes: import('three').Object3D[] = []
  s.group.traverse((obj) => {
    if ((obj as import('three').Mesh).isMesh && obj.visible) meshes.push(obj)
  })
  const hits = raycaster.intersectObjects(meshes, false)
  if (!hits.length) return
  const id = ownerSectionId(hits[0].object)
  if (id === null) return
  s.highlight(id)
  v.requestRender()
  emit('pick', id)
}

function setView(preset: ViewPreset) {
  const v = viewer.value
  if (!v) return
  autoRotate.value = false
  v.setView(preset, scene.value?.box)
}

function resetView() {
  const v = viewer.value
  const s = scene.value
  if (!v || !s) return
  autoRotate.value = false
  v.setView('iso')
  v.fit(s.box, 1.1)
}

function toggleKind(key: string) {
  kindOn.value[key] = !kindOn.value[key]
  scene.value?.setKindVisible(key, kindOn.value[key])
  viewer.value?.requestRender()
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
    a.download = `${data.value?.series.code ?? '断面系列'}-切片墙.png`
    a.click()
  } catch (e) {
    errorMsg.value = `导出图片失败：${e instanceof Error ? e.message : '未知原因'}`
  }
}

/**
 * 父页面保存轮廓后调它重拉。
 *
 * 保留当前视角（`rebuild(false)`）：用户可能正转着一个角度在核对某两块矿体连不连着，
 * 保存动作把他镜头拽回去轴测视角，是很讨人嫌的体验。
 */
async function reload() {
  if (!props.mineId || !props.seriesId) return
  try {
    data.value = await getSectionWallApi(props.mineId, props.seriesId)
    rebuild(false)
  } catch (e) {
    errorMsg.value = `切片数据刷新失败（${e instanceof Error ? e.message : '未知原因'}）。`
  }
}

defineExpose({ reload })
</script>

<template>
  <div class="overflow-hidden rounded-xl border border-slate-800/70 bg-slate-950 shadow-sm">
    <!-- 工具条 -->
    <div class="flex flex-wrap items-center justify-between gap-2 border-b border-slate-800/70 px-3 py-2">
      <div class="flex items-center gap-2 text-xs text-slate-300">
        <span class="font-medium text-slate-100">切片墙三维</span>
        <span class="text-slate-500">·</span>
        <span class="max-w-[220px] truncate">{{ data?.series.code }} {{ data?.series.name }}</span>
        <span
          v-if="spacing"
          class="rounded bg-slate-800 px-1.5 py-0.5 text-[10px] text-slate-400"
          title="断面间距，墙的疏密就由它决定"
        >
          间距 {{ fmt(spacing, 0) }} m
        </span>
      </div>
      <div class="flex flex-wrap items-center gap-1">
        <button
          v-for="k in KINDS"
          :key="k.key"
          class="flex h-7 items-center gap-1 rounded border border-slate-700 px-2 text-[11px] text-slate-300 hover:bg-slate-800"
          :class="{ 'bg-slate-800/80 text-slate-100': kindOn[k.key] }"
          @click="toggleKind(k.key)"
        >
          <span
            class="inline-block h-2 w-2 rounded-sm"
            :style="{ background: k.color, opacity: kindOn[k.key] ? 1 : 0.35 }"
          />
          {{ k.label }}
        </button>
        <span class="mx-1 h-4 w-px bg-slate-700" />
        <button class="h-7 rounded border border-slate-700 px-2 text-[11px] text-slate-300 hover:bg-slate-800" @click="setView('iso')">轴测</button>
        <button class="h-7 rounded border border-slate-700 px-2 text-[11px] text-slate-300 hover:bg-slate-800" @click="setView('front')">正视</button>
        <button class="h-7 rounded border border-slate-700 px-2 text-[11px] text-slate-300 hover:bg-slate-800" @click="setView('side')">侧视</button>
        <button
          class="h-7 rounded border border-slate-700 px-2 text-[11px] text-slate-300 hover:bg-slate-800"
          :class="{ 'bg-cyan-500/20 text-cyan-200': autoRotate }"
          @click="autoRotate = !autoRotate"
        >
          自转
        </button>
        <button class="h-7 rounded border border-slate-700 px-2 text-[11px] text-slate-300 hover:bg-slate-800" @click="resetView">复位</button>
        <button class="h-7 rounded border border-slate-700 px-2 text-[11px] text-slate-300 hover:bg-slate-800" @click="snapshot">存图</button>
      </div>
    </div>

    <!-- 数据问题：放在工具条下方而不是盖在图上，避免挡住本该被检查的图形 -->
    <div
      v-if="wallIssues.length"
      class="border-b border-amber-500/30 bg-amber-500/10 px-3 py-1.5 text-[11px] text-amber-200/90"
    >
      <p class="font-medium">数据提醒（{{ wallIssues.length }} 条，图形已按最保守方式降级绘制）</p>
      <ul class="mt-0.5 space-y-0.5">
        <li v-for="(it, i) in wallIssues.slice(0, 3)" :key="i">· {{ it.message }}</li>
      </ul>
      <p v-if="wallIssues.length > 3" class="mt-0.5 text-amber-300/70">
        还有 {{ wallIssues.length - 3 }} 条，修完这批再看
      </p>
    </div>

    <!-- 视口 -->
    <div class="relative" :style="{ height: `${height}px` }">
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
          <p class="mb-1 font-medium text-slate-300">三维切片墙不可用</p>
          <p>{{ errorMsg }}</p>
          <p class="mt-2 text-slate-500">左侧断面清单与右侧轮廓编辑不受影响，可继续作业。</p>
        </div>
      </div>

      <!-- HUD -->
      <div v-if="ready" class="pointer-events-none absolute left-3 top-3 flex flex-wrap gap-1.5">
        <div
          v-for="item in hud"
          :key="item.label"
          class="rounded-md border border-slate-700/60 bg-slate-900/65 px-2 py-1 backdrop-blur-sm"
        >
          <div class="text-[10px] leading-none text-slate-400">{{ item.label }}</div>
          <div class="mt-0.5 text-[12px] font-medium leading-none text-slate-100">{{ item.value }}</div>
        </div>
      </div>

      <!-- "一条轮廓都没画"的显式提示 -->
      <div
        v-if="ready && nothingDrawn"
        class="pointer-events-none absolute left-1/2 top-3 -translate-x-1/2 rounded-md border border-amber-500/40 bg-amber-500/15 px-2.5 py-1 text-[11px] text-amber-200 backdrop-blur-sm"
      >
        这个系列还没有绘制任何轮廓，图中显示的是断面位置线
      </div>

      <div v-if="ready" class="pointer-events-none absolute bottom-3 right-3 text-[10px] text-slate-500">
        拖拽旋转 · 滚轮缩放 · 右键平移 · 点一片断面可联动左侧清单
      </div>

      <div
        v-if="!ready && !errorMsg"
        class="absolute inset-0 flex items-center justify-center text-xs text-slate-500"
      >
        {{ mounting || loading ? '正在准备三维切片墙…' : '等待断面数据…' }}
      </div>
    </div>
  </div>
</template>
