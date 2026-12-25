<script setup lang="ts">
/**
 * 单孔轨迹三维视图（PG-22 增强 / S1 场景底座的第一个业务用法）
 *
 * 边界（重要）：
 *   · **只读**。不做任何录入、编辑、坐标拾取回写，三维在这里的职责是"看清楚"。
 *   · **失败可降级**：WebGL 不可用（远程桌面/老显卡）、数据为空、几何构建异常，
 *     一律退化成一句提示，页面原有表格照常可用。
 *   · **数值只显示不重算**：加权品位、偏移量都由纯函数从后端数据算出并标注口径，
 *     三维不参与任何储量计算。
 *   · **three 按需加载**：先探测 WebGL，可用才 import。这样 ① 不支持的环境连
 *     1 MB 的渲染库都不下载；② 页面单测（jsdom，无 WebGL）不会因为加载 three 变慢。
 */
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import type { HoleDetail, SampleGradeView, TrajectoryResult } from '../api/geo'
import type { BandPick, HoleScene } from '../three/hole-scene'
import type { Viewer, ViewPreset } from '../three/viewer'
import { gradeColor, legendStops, rampCssGradient, rgbToCss } from '../three/grade-scale'
import { findOutliers } from '../three/frame'
import { fmt } from '../three/trajectory'
import { supportsWebGL } from '../three/webgl'

const props = withDefaults(
  defineProps<{
    detail: HoleDetail
    trajectory: TrajectoryResult | null
    /** 主元素；不传则取样品里出现的第一个元素 */
    elementCode?: string
    height?: number
    /** 填充模式：撑满父容器剩余高度（页签切换、单屏锁高时用），视口高度不再写死 */
    fill?: boolean
  }>(),
  { elementCode: '', height: 520, fill: false },
)

const host = ref<HTMLDivElement | null>(null)
const errorMsg = ref('')
const ready = ref(false)
const mounting = ref(false)
const autoRotate = ref(false)
const oreOnly = ref(false)
const showTicks = ref(true)
/** 矿体阈值：仅用于着色分档与"只看矿段"，不参与任何计算（UI 上也写明） */
const cutoff = ref(0)
const activeElement = ref('')
/** 被离群判据忽略的测点数（>0 时在工具条上提示，避免"少了一段还不知道"） */
const droppedPoints = ref(0)

const viewer = shallowRef<Viewer | null>(null)
const scene = shallowRef<HoleScene | null>(null)
type ViewerModule = typeof import('../three/viewer')
type HoleSceneModule = typeof import('../three/hole-scene')
type ThreeModule = typeof import('three')

const viewerMod = shallowRef<ViewerModule | null>(null)
const sceneMod = shallowRef<HoleSceneModule | null>(null)
const threeMod = shallowRef<ThreeModule | null>(null)

const hover = ref<{ x: number; y: number; pick: BandPick } | null>(null)

/** 数据集里出现过的元素（多于一个时给下拉，避免"默认拿 Au"这种硬猜） */
const elements = computed(() => {
  const set = new Set<string>()
  for (const row of props.detail.samples) for (const g of row.grades) if (g.elementCode) set.add(g.elementCode)
  return [...set]
})

const rows = computed(() => {
  const code = activeElement.value
  return props.detail.samples
    .map((row) => ({
      sampleNo: row.sample.sampleNo,
      depthFrom: row.sample.depthFrom,
      depthTo: row.sample.depthTo,
      grade: pickGrade(row.grades, code),
    }))
    .sort((a, b) => a.depthFrom - b.depthFrom)
})

const gradeRange = computed(() => {
  const vals = rows.value.map((r) => r.grade).filter((v): v is number => v !== null && Number.isFinite(v))
  if (!vals.length) return { min: 0, max: 0 }
  return { min: Math.min(...vals), max: Math.max(...vals) }
})

const legend = computed(() => legendStops(gradeRange.value.min, gradeRange.value.max, 5))
const gradient = computed(() => rampCssGradient())

const hud = computed(() => {
  const s = scene.value?.stats
  if (!s) return null
  return [
    { label: '孔深', value: `${fmt(props.detail.hole.depthMax, 1)} m` },
    { label: '样品', value: `${s.sampleCount} 段` },
    { label: '矿段', value: `${s.oreCount} 段` },
    { label: '加权品位', value: `${fmt(s.weightedAvg, 3)} ${unitOf(activeElement.value)}` },
    { label: '最大偏移', value: `${fmt(s.maxDeviation, 2)} m` },
  ]
})

function unitOf(code: string): string {
  for (const row of props.detail.samples) {
    for (const g of row.grades) if (g.elementCode === code && g.gradeUnit) return g.gradeUnit
  }
  return ''
}

/** 取"品位值"用 gradeValue（已处理的品位居前），不做任何换算与重算。 */
function pickGrade(grades: SampleGradeView[], code: string): number | null {
  if (!grades.length) return null
  const hit = code ? grades.find((g) => g.elementCode === code) : grades[0]
  const v = hit?.gradeValue
  return v === null || v === undefined || !Number.isFinite(Number(v)) ? null : Number(v)
}

/* ===== 场景装配 ===== */

function rebuild(resetCamera = true) {
  const v = viewer.value
  const sm = sceneMod.value
  if (!v || !sm) return
  // 先拆旧几何：换孔/换元素都会走这里，不拆就是几何泄漏
  if (scene.value) {
    v.scene.remove(scene.value.group)
    scene.value.dispose()
    scene.value = null
  }
  const h = props.detail.hole
  if (!h) return

  const points = props.trajectory?.points?.length
    ? props.trajectory.points.map((p) => ({ e: p.e, n: p.n, z: p.z }))
    : [{ e: h.collar.e, n: h.collar.n, z: h.collar.z }]

  // 测斜数据里混进一个远端脏点时，相机会为了容纳它把整根孔缩成一个像素——
  // 先按"相对中位点的水平距离"判一次离群（frame.ts），被丢掉的点数如实提示，
  // 让用户知道"这里少了一段"，而不是看到一个莫名其妙的空场景。
  const { kept, dropped } = findOutliers(points)
  droppedPoints.value = dropped.length
  const clean = kept.length ? kept : [{ e: h.collar.e, n: h.collar.n, z: h.collar.z }]

  try {
    const built = sm.buildHoleScene({
      hole: {
        holeNo: h.holeNo,
        depthMax: h.depthMax,
        holeType: h.holeType,
        trajectoryMethod: h.trajectoryMethod,
        collar: { e: h.collar.e, n: h.collar.n, z: h.collar.z },
        dip: h.dip,
        azimuth: h.azimuth,
      },
      points: clean,
      samples: rows.value,
      cutoff: cutoff.value,
    })
    v.scene.add(built.group)
    // 换孔/换元素要把视角复位到轴测；只是调阈值着色则保留用户当前视角，
    // 否则"转好角度再调一下阈值"会白转一次，是很讨人嫌的体验。
    // 顺序要紧：先定方向、再框选（viewer.setView 内部就是这个顺序，这里保持一致）。
    if (resetCamera) {
      v.setView('iso')
      v.fit(built.box, 1.15)
    }
    scene.value = built
    built.setOreOnly(oreOnly.value)
    built.setTicksVisible(showTicks.value)
    ready.value = true
    errorMsg.value = ''
  } catch (e) {
    errorMsg.value = e instanceof Error ? e.message : '三维场景构建失败'
    ready.value = false
  }
}

/** WebGL 可用性探测：jsdom、远程桌面、禁用硬件加速都会在这里返回 false（S1 / S2 共用）。 */

async function init() {
  activeElement.value = props.elementCode || elements.value[0] || ''
  const el = host.value
  if (!el) return
  if (!supportsWebGL()) {
    errorMsg.value = '当前环境不支持 WebGL（远程桌面或已禁用硬件加速时常见），已回退为数据表展示。'
    return
  }
  mounting.value = true
  try {
    const [vm, hm, tm] = await Promise.all([
      import('../three/viewer'),
      import('../three/hole-scene'),
      import('three'),
    ])
    viewerMod.value = vm
    sceneMod.value = hm
    threeMod.value = tm
    viewer.value = vm.createViewer(el)
    rebuild()
    el.addEventListener('pointermove', onPointerMove)
    el.addEventListener('pointerleave', onPointerLeave)
  } catch (e) {
    errorMsg.value = `三维初始化失败（${e instanceof Error ? e.message : '未知原因'}），已回退为数据表展示。`
  } finally {
    mounting.value = false
  }
}

onMounted(() => {
  void init()
})

onBeforeUnmount(() => {
  host.value?.removeEventListener('pointermove', onPointerMove)
  host.value?.removeEventListener('pointerleave', onPointerLeave)
  if (scene.value) scene.value.dispose()
  viewer.value?.dispose()
  viewer.value = null
  scene.value = null
})

// 数据变了（换孔、重新加载、切元素）才重建；不用 deep watch，避免每次渲染都遍历大数组
watch(
  () => `${props.detail.hole?.id}|${props.trajectory?.points?.length ?? 0}|${rows.value.length}|${activeElement.value}`,
  () => rebuild(),
)
// 阈值参与着色分档，必须重建几何；但保留当前视角
watch(cutoff, () => rebuild(false))
// 这两个只改可见性，不需要重建
watch(oreOnly, (v) => scene.value?.setOreOnly(v))
watch(showTicks, (v) => scene.value?.setTicksVisible(v))
watch(autoRotate, (v) => {
  if (viewer.value) {
    viewer.value.controls.autoRotate = v
    viewer.value.requestRender()
  }
})

/* ===== 交互 ===== */

let raycaster: import('three').Raycaster | null = null
let ndc: import('three').Vector2 | null = null
let hoverRaf = 0

function onPointerMove(ev: PointerEvent) {
  if (hoverRaf) return
  // 拾取按帧节流：pointermove 在触控板上每秒能来上百次，每次 raycast 都是全场景求交
  hoverRaf = requestAnimationFrame(() => {
    hoverRaf = 0
    doPick(ev)
  })
}

function doPick(ev: PointerEvent) {
  const el = host.value
  const v = viewer.value
  const s = scene.value
  const THREE = threeMod.value
  if (!el || !v || !s || !THREE || !s.bands.length) return
  if (!raycaster) {
    raycaster = new THREE.Raycaster()
    ndc = new THREE.Vector2()
  }
  const r = el.getBoundingClientRect()
  ndc!.set(((ev.clientX - r.left) / r.width) * 2 - 1, -((ev.clientY - r.top) / r.height) * 2 + 1)
  raycaster.setFromCamera(ndc!, v.camera)
  const hits = raycaster.intersectObjects(s.bands.map((b) => b.object), false)
  if (!hits.length) {
    hover.value = null
    return
  }
  const idx = s.bands.findIndex((b) => b.object === hits[0].object)
  if (idx < 0) return
  hover.value = { x: ev.clientX - r.left, y: ev.clientY - r.top, pick: s.bands[idx] }
}

function onPointerLeave() {
  hover.value = null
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
  v.fit(s.box, 1.15)
}

/** 把当前视角导出成 PNG（报告页配图用；preserveDrawingBuffer 已开） */
function snapshot() {
  const v = viewer.value
  if (!v) return
  v.requestRender()
  try {
    const url = v.renderer.domElement.toDataURL('image/png')
    const a = document.createElement('a')
    a.href = url
    a.download = `${props.detail.hole.holeNo}-轨迹三维.png`
    a.click()
  } catch (e) {
    errorMsg.value = `导出图片失败：${e instanceof Error ? e.message : '未知原因'}`
  }
}
</script>

<template>
  <div
    class="overflow-hidden rounded-xl border border-slate-800/70 bg-slate-950 shadow-sm"
    :class="fill ? 'flex h-full min-h-0 flex-col' : ''"
  >
    <!-- 工具条 -->
    <div class="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-slate-800/70 px-3 py-2">
      <div class="flex items-center gap-2 text-xs text-slate-300">
        <span class="font-medium text-slate-100">轨迹三维</span>
        <span class="text-slate-500">·</span>
        <span>{{ detail.hole.holeNo }}</span>
        <span class="rounded bg-slate-800 px-1.5 py-0.5 text-[10px] text-slate-400">
          {{ detail.hole.holeType === 'vertical' ? '直孔' : '斜孔' }} / {{ detail.hole.trajectoryMethod }}
        </span>
        <span
          v-if="droppedPoints > 0"
          class="rounded bg-amber-500/15 px-1.5 py-0.5 text-[10px] text-amber-300"
          title="这些测点距主体过远（疑似脏数据），已从三维中略去；原始数据仍在下方测斜表中"
        >
          忽略 {{ droppedPoints }} 个异常测点
        </span>
      </div>
      <div class="flex flex-wrap items-center gap-1">
        <select
          v-if="elements.length > 1"
          v-model="activeElement"
          class="h-7 rounded border border-slate-700 bg-slate-900 px-1.5 text-xs text-slate-200"
        >
          <option v-for="e in elements" :key="e" :value="e">{{ e }}</option>
        </select>
        <label
          class="flex h-7 items-center gap-1 rounded border border-slate-700 bg-slate-900 px-1.5 text-[11px] text-slate-300"
          title="仅用于着色分档与「只看矿段」，不参与任何计算与圈矿口径"
        >
          矿体 ≥
          <input
            v-model.number="cutoff"
            type="number"
            step="0.1"
            min="0"
            class="w-12 bg-transparent text-right text-slate-100 outline-none"
          />
        </label>
        <button
          class="h-7 rounded border border-slate-700 px-2 text-[11px] text-slate-300 hover:bg-slate-800"
          :class="{ 'bg-cyan-500/20 text-cyan-200': oreOnly }"
          @click="oreOnly = !oreOnly"
        >
          只看矿段
        </button>
        <button
          class="h-7 rounded border border-slate-700 px-2 text-[11px] text-slate-300 hover:bg-slate-800"
          :class="{ 'bg-cyan-500/20 text-cyan-200': showTicks }"
          @click="showTicks = !showTicks"
        >
          刻度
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

    <!-- 视口：fill 模式下由 flex 吃掉剩余高度，并留最小高度兜底（窄屏/未锁高时不成 0 高） -->
    <div
      class="relative"
      :class="fill ? 'min-h-[320px] flex-1' : ''"
      :style="fill ? undefined : { height: `${height}px` }"
    >
      <div
        ref="host"
        class="absolute inset-0"
        style="background: radial-gradient(120% 90% at 30% 0%, #10233c 0%, #0a1220 45%, #05080f 100%)"
      />

      <!-- 失败/降级提示 -->
      <div
        v-if="errorMsg"
        class="absolute inset-0 flex items-center justify-center p-6 text-center text-xs leading-relaxed text-slate-400"
      >
        <div>
          <p class="mb-1 font-medium text-slate-300">三维视图不可用</p>
          <p>{{ errorMsg }}</p>
          <p class="mt-2 text-slate-500">下方的样品表与测斜表不受影响，可继续核对数据。</p>
        </div>
      </div>

      <!-- HUD -->
      <div v-if="ready && hud" class="pointer-events-none absolute left-3 top-3 flex flex-wrap gap-1.5">
        <div
          v-for="item in hud"
          :key="item.label"
          class="rounded-md border border-slate-700/60 bg-slate-900/65 px-2 py-1 backdrop-blur-sm"
        >
          <div class="text-[10px] leading-none text-slate-400">{{ item.label }}</div>
          <div class="mt-0.5 text-[12px] font-medium leading-none text-slate-100">{{ item.value }}</div>
        </div>
      </div>

      <!-- 图例 -->
      <div v-if="ready" class="pointer-events-none absolute bottom-3 left-3 w-56">
        <div class="mb-1 flex items-center justify-between text-[10px] text-slate-400">
          <span>{{ activeElement || '品位' }} 色标</span>
          <span>{{ unitOf(activeElement) }}</span>
        </div>
        <div class="h-2 rounded-full" :style="{ background: gradient }" />
        <div class="mt-1 flex justify-between text-[10px] text-slate-400">
          <span v-for="s in legend" :key="s.t">{{ fmt(s.value, 2) }}</span>
        </div>
        <div class="mt-1.5 flex items-center gap-2 text-[10px] text-slate-500">
          <span
            class="inline-block h-2 w-2 rounded-full"
            :style="{ background: rgbToCss(gradeColor(gradeRange.max, gradeRange.min, gradeRange.max)) }"
          />
          实心 = 矿体段
          <span class="inline-block h-2 w-2 rounded-full bg-slate-600/50" />
          半透明 = 未达阈值
        </div>
      </div>

      <!-- 操作提示 -->
      <div v-if="ready" class="pointer-events-none absolute bottom-3 right-3 text-[10px] text-slate-500">
        拖拽旋转 · 滚轮缩放 · 右键平移 · 悬停看样品
      </div>

      <!-- 悬停卡 -->
      <div
        v-if="hover"
        class="pointer-events-none absolute z-10 min-w-[168px] rounded-lg border border-slate-700 bg-slate-900/95 px-2.5 py-2 text-[11px] shadow-xl backdrop-blur"
        :style="{ left: `${hover.x + 12}px`, top: `${hover.y + 12}px` }"
      >
        <div class="mb-1 flex items-center gap-1.5">
          <span class="inline-block h-2.5 w-2.5 rounded-sm" :style="{ background: hover.pick.cssColor }" />
          <span class="font-medium text-slate-100">{{ hover.pick.band.sampleNo }}</span>
        </div>
        <div class="text-slate-400">
          {{ fmt(hover.pick.band.depthFrom, 1) }} ~ {{ fmt(hover.pick.band.depthTo, 1) }} m
          <span class="text-slate-600">（{{ fmt(hover.pick.band.depthTo - hover.pick.band.depthFrom, 1) }} m）</span>
        </div>
        <div class="mt-0.5 text-slate-200">
          {{ activeElement || '品位' }}：{{ hover.pick.band.grade === null ? '无数据' : fmt(hover.pick.band.grade, 3) }}
          <span class="text-slate-500">{{ unitOf(activeElement) }}</span>
        </div>
      </div>

      <!-- 首帧提示 -->
      <div
        v-if="!ready && !errorMsg"
        class="absolute inset-0 flex items-center justify-center text-xs text-slate-500"
      >
        {{ mounting ? '正在准备三维场景…' : '等待钻孔数据…' }}
      </div>
    </div>
  </div>
</template>
