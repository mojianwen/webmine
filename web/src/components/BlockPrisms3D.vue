<script setup lang="ts">
/**
 * 块段棱柱三维视图（S3 / PG-43）
 *
 * 一句话：把整片块段按中段标高叠起来，**一块矿体就是一根棱柱**。
 * 这解决了二维表格永远说不清的两件事：
 *   ① 相邻块段压在一起了没有（重叠 = 同一块矿算两遍，储量直接虚高）；
 *   ② 高度方向是不是排乱了（少扣一块夹石、标高挂错中段，数字上完全看不出来）。
 *
 * 边界（与 S1/S2 同一套）：
 *   · **只读**。不做边界编辑、不做坐标拾取回写、不参与任何储量计算。
 *   · **不做第二套计算**：厚度、面积、是否重叠全部取后端；前端连"体积"都不乘。
 *   · **可降级**：无 WebGL / 项目为空 / 几何构建异常，只出一句提示，表格照常可用。
 *   · **不猜数据**：没中段 → 未定位层；没厚度 → 只画轮廓线。两者都在图上和提醒区写明。
 *
 * 点击拾取的两个必须做对的细节（同 S2）：
 *   ① 只对 **Mesh** 求交（边线、轮廓线不算），否则点到一条线就"选中"整块；
 *   ② 按下到抬起位移 > 4 px 判为"转视角"，否则每次旋转都会随机选中一块。
 */
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { fillBlockFloorApi, getBlockPrismsApi, type BlockPrismResult } from '../api/reserve'
import type { BlockPrismScene, PrismFilters, PrismPick, PrismIssue } from '../three/block-prism'
import type { Viewer, ViewPreset } from '../three/viewer'
import { fmt } from '../three/trajectory'
import { supportsWebGL } from '../three/webgl'

const props = withDefaults(
  defineProps<{
    mineId: number
    projectId: number
    /** 视口高度（px），由页面按版面决定。 */
    height?: number
    /** 页面侧选中的块段 id（用于把表格行的高亮映射到三维）。 */
    focusBlockId?: number | null
  }>(),
  { height: 420, focusBlockId: null },
)

const emit = defineEmits<{ (e: 'pick', blockId: number): void }>()

const host = ref<HTMLDivElement | null>(null)
const loading = ref(false)
const errorMsg = ref('')
const ready = ref(false)
const mounting = ref(false)
const autoRotate = ref(false)
const data = ref<BlockPrismResult | null>(null)
const issues = ref<PrismIssue[]>([])
const picked = ref<PrismPick | null>(null)

/** 类别开关（默认全开）；关掉只是"这层太乱先只看探明"，不落库。 */
const categoryOn = ref<Record<string, boolean>>({ measured: true, indicated: true, inferred: true })
const CATEGORIES = [
  { key: 'measured', label: '探明', color: '#22d3ee' },
  { key: 'indicated', label: '控制', color: '#a78bfa' },
  { key: 'inferred', label: '推断', color: '#64748b' },
]
/** 中段筛选：'all' 或某个中段 id（字符串形式，方便直接绑 select）。 */
const levelPick = ref<'all' | string>('all')
const overlapOnly = ref(false)

const viewer = shallowRef<Viewer | null>(null)
const scene = shallowRef<BlockPrismScene | null>(null)
type WallModule = typeof import('../three/block-prism')
type ThreeModule = typeof import('three')
const prismMod = shallowRef<WallModule | null>(null)
const threeMod = shallowRef<ThreeModule | null>(null)

const stats = computed(() => scene.value?.stats ?? null)
const levels = computed(() => scene.value?.levels ?? [])

const hud = computed(() => {
  const s = stats.value
  if (!s) return []
  return [
    { label: '块段', value: `${s.blockCount} 块` },
    { label: '成体', value: `${s.prismCount} 块` },
    { label: '仅轮廓', value: `${s.outlineOnlyCount} 块` },
    { label: '未定位', value: `${s.unlocatedCount} 块` },
    { label: '重叠', value: `${s.overlapPairCount} 对` },
  ]
})

/* ===== 场景装配 ===== */

function rebuild(resetCamera = true) {
  const v = viewer.value
  const pm = prismMod.value
  const d = data.value
  if (!v || !pm) return
  if (scene.value) {
    v.scene.remove(scene.value.group)
    scene.value.dispose()
    scene.value = null
  }
  ready.value = false
  issues.value = []
  picked.value = null
  if (!d || !d.blocks.length) return

  try {
    // 块段多的时候标签会糊成一片：超过 40 块就不挂块段号（要看号就去点它）
    const built = pm.buildBlockPrisms(d.blocks, { labels: d.blocks.length <= 40 })
    v.scene.add(built.group)
    if (resetCamera) {
      v.setView('iso')
      v.fit(built.box, 1.1)
    }
    issues.value = built.issues
    scene.value = built
    // 层级下拉的选项来自实际数据，切项目时要复位，否则会停在一个不存在的层上
    if (levelPick.value !== 'all' && !built.levels.some((l) => String(l.id) === levelPick.value)) {
      levelPick.value = 'all'
    }
    applyFilters()
    built.highlight(props.focusBlockId)
    ready.value = true
    errorMsg.value = ''
    v.requestRender()
  } catch (e) {
    errorMsg.value = `块段体构建失败（${e instanceof Error ? e.message : '未知原因'}）`
    ready.value = false
  }
}

function currentFilters(): PrismFilters {
  const allOn = CATEGORIES.every((c) => categoryOn.value[c.key])
  return {
    categories: allOn ? null : CATEGORIES.filter((c) => categoryOn.value[c.key]).map((c) => c.key),
    levelIds: levelPick.value === 'all' ? null : [Number(levelPick.value)],
    overlapOnly: overlapOnly.value,
  }
}

function applyFilters() {
  scene.value?.setFilters(currentFilters())
  viewer.value?.requestRender()
}

async function init(): Promise<boolean> {
  const el = host.value
  if (!el) return false
  if (!supportsWebGL()) {
    errorMsg.value = '当前环境不支持 WebGL（远程桌面或已禁用硬件加速时常见），块段体三维已关闭。'
    return false
  }
  mounting.value = true
  try {
    const [vm, pm, tm] = await Promise.all([
      import('../three/viewer'),
      import('../three/block-prism'),
      import('three'),
    ])
    prismMod.value = pm
    threeMod.value = tm
    viewer.value = vm.createViewer(el)
    const dom = viewer.value.renderer.domElement
    dom.addEventListener('pointerdown', onPointerDown)
    dom.addEventListener('pointerup', onPointerUp)
    return true
  } catch (e) {
    errorMsg.value = `三维初始化失败（${e instanceof Error ? e.message : '未知原因'}），块段体三维已关闭。`
    return false
  } finally {
    mounting.value = false
  }
}

/** 回填进度与结果提示（B-06）。失败要说出卡在哪一级，不能只写"失败了"。 */
const filling = ref(false)
const fillMsg = ref('')
const fillIsError = ref(false)

/**
 * 回填底板高程。
 *
 * 为什么要在三维页面上给这个按钮：没有底板的块段会被放进「未定位层」，
 * 用户在图上一眼就看见"这批块堆在最底下"，却没有任何地方能修。
 * 把它放在看见问题的地方，比放在某个设置页里更合理。
 */
async function fillFloor() {
  if (!props.mineId || !props.projectId || filling.value) return
  filling.value = true
  fillMsg.value = ''
  fillIsError.value = false
  try {
    const r = await fillBlockFloorApi(props.mineId, { projectId: props.projectId })
    const parts = [`回填 ${r.filled} 块`]
    if (r.fromLevel) parts.push(`中段标高 ${r.fromLevel}`)
    if (r.fromSegment) parts.push(`矿段推算 ${r.fromSegment}`)
    if (r.keptManual) parts.push(`保留人工 ${r.keptManual}`)
    if (r.skipped) parts.push(`跳过 ${r.skipped}`)
    fillMsg.value = parts.join(' · ')
    // 有警告时优先展示第一条：通常就是"挂错中段"这类需要人看一眼的问题
    if (r.warnings.length) fillMsg.value += ` ｜ ${r.warnings[0]}`
    await load()
  } catch (e) {
    fillIsError.value = true
    fillMsg.value = `回填失败（${e instanceof Error ? e.message : '未知原因'}）`
  } finally {
    filling.value = false
  }
}

async function load() {
  if (!props.mineId || !props.projectId) {
    data.value = null
    errorMsg.value = '还没有选择储量项目，块段体三维暂不可用。'
    return
  }
  loading.value = true
  try {
    data.value = await getBlockPrismsApi(props.mineId, props.projectId)
    if (!data.value.blocks.length) {
      errorMsg.value = '这个项目还没有块段，先在上方「手工划块」画一圈边界。'
      return
    }
    rebuild()
  } catch (e) {
    data.value = null
    errorMsg.value = `块段数据加载失败（${e instanceof Error ? e.message : '未知原因'}）。`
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

watch(
  () => `${props.mineId}|${props.projectId}`,
  () => void load(),
)

watch([categoryOn, levelPick, overlapOnly], () => applyFilters(), { deep: true })

// 表格里选中一行 → 墙上亮一块；不重建，避免"点一下就跳镜头"
watch(
  () => props.focusBlockId,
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

  const meshes: import('three').Object3D[] = []
  s.group.traverse((obj) => {
    if ((obj as import('three').Mesh).isMesh && obj.visible) meshes.push(obj)
  })
  const hits = raycaster.intersectObjects(meshes, false)
  if (!hits.length) return
  let cur: import('three').Object3D | null = hits[0].object
  for (let i = 0; i < 4 && cur; i++) {
    const info = cur.userData?.pick as PrismPick | undefined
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

function resetView() {
  const v = viewer.value
  const s = scene.value
  if (!v || !s) return
  autoRotate.value = false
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
    a.download = `块段体-${props.projectId}.png`
    a.click()
  } catch (e) {
    errorMsg.value = `导出图片失败：${e instanceof Error ? e.message : '未知原因'}`
  }
}

/** 页面划完块/算完储量后调它重拉；保留当前视角。 */
async function reload() {
  if (!props.mineId || !props.projectId) return
  try {
    data.value = await getBlockPrismsApi(props.mineId, props.projectId)
    rebuild(false)
  } catch (e) {
    errorMsg.value = `块段数据刷新失败（${e instanceof Error ? e.message : '未知原因'}）。`
  }
}

defineExpose({ reload })
</script>

<template>
  <div class="overflow-hidden rounded-xl border border-slate-800/70 bg-slate-950 shadow-sm">
    <!-- 工具条 -->
    <div class="flex flex-wrap items-center justify-between gap-2 border-b border-slate-800/70 px-3 py-2">
      <div class="flex items-center gap-2 text-xs text-slate-300">
        <span class="font-medium text-slate-100">块段体三维</span>
        <span class="text-slate-500">·</span>
        <span class="text-slate-400">按底板高程叠放，挤出高度 = 竖直厚度</span>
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
        <select
          v-model="levelPick"
          class="h-7 rounded border border-slate-700 bg-slate-900 px-1.5 text-[11px] text-slate-200"
          title="只看某个中段；「未定位」那批块段不受此筛选影响，避免把问题藏起来"
        >
          <option value="all">全部中段</option>
          <option v-for="l in levels" :key="String(l.id)" :value="String(l.id)">
            {{ l.code }}（{{ fmt(l.elevation, 0) }} m，{{ l.blockCount }} 块）
          </option>
        </select>
        <button
          class="h-7 rounded border border-slate-700 px-2 text-[11px] text-slate-300 hover:bg-slate-800"
          :class="{ 'bg-rose-500/20 text-rose-200': overlapOnly }"
          title="只看压在一起的块段：这是「同一块矿算两遍」的直接证据"
          @click="overlapOnly = !overlapOnly"
        >
          只看重叠
        </button>
        <button
          class="h-7 rounded border border-slate-700 px-2 text-[11px] text-slate-300 hover:bg-slate-800 disabled:opacity-50"
          :disabled="filling"
          title="按「中段标高 → 矿段推算」补全底板高程；没有中段也能正确落位，人工填写的不覆盖"
          @click="fillFloor"
        >
          {{ filling ? '回填中…' : '回填底板高程' }}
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
        <button class="h-7 rounded border border-slate-700 px-2 text-[11px] text-slate-300 hover:bg-slate-800" @click="resetView">复位</button>
        <button class="h-7 rounded border border-slate-700 px-2 text-[11px] text-slate-300 hover:bg-slate-800" @click="snapshot">存图</button>
      </div>
    </div>

    <!-- 回填结果：给出逐类计数，跳过多少要说清，否则"回填了但图没变"没法解释 -->
    <div
      v-if="fillMsg"
      class="border-b px-3 py-1.5 text-[11px]"
      :class="fillIsError
        ? 'border-rose-500/30 bg-rose-500/10 text-rose-200/90'
        : 'border-emerald-500/30 bg-emerald-500/10 text-emerald-200/90'"
    >
      {{ fillMsg }}
    </div>

    <!-- 数据问题：放在工具条下方，不盖在图上 -->
    <div
      v-if="issues.length"
      class="border-b border-amber-500/30 bg-amber-500/10 px-3 py-1.5 text-[11px] text-amber-200/90"
    >
      <p class="font-medium">数据提醒（{{ issues.length }} 条，图形已按最保守方式降级绘制）</p>
      <ul class="mt-0.5 space-y-0.5">
        <li v-for="(it, i) in issues.slice(0, 3)" :key="i">· {{ it.message }}</li>
      </ul>
      <p v-if="issues.length > 3" class="mt-0.5 text-amber-300/70">还有 {{ issues.length - 3 }} 条</p>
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
          <p class="mb-1 font-medium text-slate-300">块段体三维不可用</p>
          <p>{{ errorMsg }}</p>
          <p class="mt-2 text-slate-500">下方的块段表格与合并/分解不受影响，可继续作业。</p>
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

      <!-- 拾取卡 -->
      <div
        v-if="picked"
        class="absolute right-3 top-3 max-w-[240px] rounded-lg border border-slate-700 bg-slate-900/95 px-2.5 py-2 text-[11px] text-slate-300 shadow-xl backdrop-blur"
      >
        <div class="mb-1 flex items-center gap-1.5">
          <span class="font-medium text-slate-100">{{ picked.blockNo }}</span>
          <span class="rounded bg-slate-800 px-1 py-0.5 text-[10px] text-slate-400">{{ picked.levelCode }}</span>
        </div>
        <div class="tabular-nums text-slate-400">
          底板 {{ fmt(picked.elevation, 1) }} m ·
          {{ picked.thickness === null ? '厚度未知（未计算）' : `厚度 ${fmt(picked.thickness, 2)} m` }}
        </div>
        <div v-if="picked.overlaps.length" class="mt-1 text-rose-300">
          与 {{ picked.overlaps.length }} 块重叠（储量被重复计算）
        </div>
        <div v-else class="mt-1 text-slate-500">无重叠</div>
      </div>

      <!-- 图例 + 口径说明 -->
      <div v-if="ready" class="pointer-events-none absolute bottom-3 left-3 text-[10px] leading-4 text-slate-400">
        <div class="flex flex-wrap items-center gap-2">
          <span v-for="c in CATEGORIES" :key="c.key" class="flex items-center gap-1">
            <span class="inline-block h-2 w-2 rounded-sm" :style="{ background: c.color }" />
            {{ c.label }}
          </span>
          <span class="flex items-center gap-1">
            <span class="inline-block h-2 w-2 rounded-sm" style="background: #f43f5e" />
            重叠
          </span>
          <span class="flex items-center gap-1">
            <span class="inline-block h-2 w-2 rounded-sm" style="background: #b45309" />
            未定位
          </span>
        </div>
        <div class="mt-1 text-slate-500">
          显示口径：以中段标高为底板向上挤出垂直厚度；虚线 = 尚未计算，只画轮廓
        </div>
      </div>

      <div v-if="ready" class="pointer-events-none absolute bottom-3 right-3 text-[10px] text-slate-500">
        拖拽旋转 · 滚轮缩放 · 右键平移 · 点一块看厚度与重叠
      </div>

      <div
        v-if="!ready && !errorMsg"
        class="absolute inset-0 flex items-center justify-center text-xs text-slate-500"
      >
        {{ mounting || loading ? '正在准备块段体…' : '等待块段数据…' }}
      </div>
    </div>
  </div>
</template>
