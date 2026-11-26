<script setup lang="ts">
/**
 * 腰线生成（PG-64 / ALG-25 / API-141）
 *
 * 这一页解决的是"这条巷道的坡度对不对"：
 *   ① 左栏选巷道（没有巷道时从导线派生）+ 设首末延伸与加密点距；
 *   ② 右上给摘要（平均坡度、最大坡度、坡向、单调性、最大残差）；
 *   ③ 中间是**高程剖面 + 坡度色带**——哪一段陡、哪一段反向，看图就知道；
 *   ④ 下面是逐段坡度表与判定项，异常段直接定位到第几点。
 *
 * 四条不能让步的口径：
 *   - **坡度按小数存、按 ‰ 展示**。库里的 0.005 在界面写 5.0‰，不写 0.5%：
 *     现场口头说的"千分之五"与表格里的 5‰ 是同一个数，写 0.5% 反而要换算一次。
 *     转换只在这一层做，接口一律传小数（设计 C4）。
 *   - **非单调要用户明确确认**。驼峰是最常见的录入错，默认拦住；确认后仍落库，
 *     但 is_monotonic 记 false——这个字段记录事实，不记录"已处理"。
 *   - **残差超限直接拒绝**。它几乎只有一个成因：某一点抄错了一位。放过去，
 *     整条巷道的工程量与排水方向都跟着错，而图形看起来完全正常。
 *   - **延伸段要看得出来**。首末延伸是虚线，且里程是负值/超出巷道长度——
 *     用户一眼能分清哪一段是实测、哪一段是推出来的。
 */
import { computed, onMounted, reactive, ref } from 'vue'
import { LineChart, Ruler, TriangleAlert, Play, ListTree } from 'lucide-vue-next'
import {
  Badge,
  Button,
  EmptyState,
  Input,
  PageSection,
  toast,
} from '@mo/components'
import {
  buildGradeLineApi,
  deriveTunnelsApi,
  listGradeLinesApi,
  listTraversesApi,
  listTunnelsApi,
} from '../api/survey'
import type { GradeView, TraverseView, TunnelView } from '../api/survey'
import { useMine } from '../composables/useMine'
import { presentError, type PresentedError } from '../lib/apiError'

const { mineId, ensureMine } = useMine()

const loading = ref(false)
const submitting = ref(false)
const tunnels = ref<TunnelView[]>([])
const traverses = ref<TraverseView[]>([])
const result = ref<GradeView | null>(null)
const pageError = ref<PresentedError | null>(null)
/** 后端 70006 之后才出现的确认开关：不预设，只有真撞上驼峰才让用户选。 */
const needAck = ref(false)

const form = reactive({
  tunnelId: null as number | null,
  extendStart: 0,
  extendEnd: 0,
  densifyDist: 5,
  /** 界面按百分数输入（15 = 15%），接口传小数 0.15。 */
  maxSlopePercent: 15,
  /** 界面按毫米输入（50 mm），接口传米 0.05。 */
  tolResidualMm: 50,
  datum: 'roof' as 'roof' | 'floor' | 'center',
  zOffset: 0,
  ackNonMonotonic: false,
})

const DATUMS = [
  { code: 'roof', label: '顶板（默认）' },
  { code: 'floor', label: '底板' },
  { code: 'center', label: '测点' },
] as const

/** 没有巷道的导线：派生入口只列这些，避免把已经派过的再列一遍。 */
const underivedTraverses = computed(() => {
  const done = new Set(tunnels.value.map((t) => t.tunnelNo))
  return traverses.value.filter((t) => !done.has(t.code))
})

async function loadBase() {
  loading.value = true
  pageError.value = null
  try {
    await ensureMine()
    if (!mineId.value) return
    const [ts, trs] = await Promise.all([
      listTunnelsApi(mineId.value),
      listTraversesApi(mineId.value).catch(() => [] as TraverseView[]),
    ])
    tunnels.value = ts
    traverses.value = trs
    // 自动选中第一条：页面打开时右栏是空的会让人以为功能没加载出来。
    if (!form.tunnelId && ts.length > 0) form.tunnelId = ts[0].id
    if (form.tunnelId) await loadExisting()
  } catch (e) {
    pageError.value = presentError(e, '读取巷道列表失败')
  } finally {
    loading.value = false
  }
}

/** 选中巷道后拉一次已有腰线：让用户知道"再点生成会覆盖"。 */
async function loadExisting() {
  if (!mineId.value || !form.tunnelId) return
  try {
    const rows = await listGradeLinesApi(mineId.value, form.tunnelId)
    if (rows.length > 0) {
      result.value = rows[0]
      form.extendStart = rows[0].extendStart
      form.extendEnd = rows[0].extendEnd
      form.densifyDist = rows[0].densifyDist || 5
    } else {
      result.value = null
    }
  } catch {
    // 读已有腰线失败不该挡住页面：生成时会重新读到真正的错误。
    result.value = null
  }
}

function pickTunnel(id: number) {
  if (form.tunnelId === id) return
  form.tunnelId = id
  needAck.value = false
  form.ackNonMonotonic = false
  void loadExisting()
}

async function deriveFrom(traverseId: number) {
  if (!mineId.value) return
  try {
    const res = await deriveTunnelsApi(mineId.value, [traverseId])
    if (res.warnings.length > 0) toast({ title: '已生成，但有告警', description: res.warnings.join('；') })
    await loadBase()
    if (res.tunnelIds.length > 0) pickTunnel(res.tunnelIds[0])
    toast({ title: '已从导线生成巷道' })
  } catch (e) {
    pageError.value = presentError(e, '生成巷道失败')
  }
}

async function submit() {
  if (!mineId.value || !form.tunnelId) return
  submitting.value = true
  pageError.value = null
  try {
    const res = await buildGradeLineApi(mineId.value, {
      tunnelId: form.tunnelId,
      extendStart: form.extendStart,
      extendEnd: form.extendEnd,
      densifyDist: form.densifyDist,
      maxSlope: form.maxSlopePercent / 100,
      tolResidual: form.tolResidualMm / 1000,
      datum: form.datum,
      zOffset: form.zOffset,
      ackNonMonotonic: form.ackNonMonotonic,
    })
    result.value = res
    needAck.value = false
    if (res.warnings.length > 0) toast({ title: '腰线已生成，但有告警', description: res.warnings[0] })
    else toast({ title: '腰线已生成', description: '剖面与逐段坡度见右侧' })
    // 只刷新巷道列表（gradeLineCount 变了），**不重跑 loadBase**：
    // loadBase 会调 loadExisting，而它对"列表为空"的处置是把 result 清空——
    // 生成刚成功、页面却退回"还没有腰线"，用户会以为生成失败了。
    try {
      tunnels.value = await listTunnelsApi(mineId.value)
    } catch {
      // 刷新失败不影响刚拿到的结果。
    }
  } catch (e) {
    const p = presentError(e, '生成腰线失败')
    pageError.value = p
    // 70006 允许"确认后保存"，必须把这条路显式摆出来：否则用户只会反复点生成，
    // 每次都得到同一句错误，然后认定功能坏了。
    if (p.code === 70006) needAck.value = true
  } finally {
    submitting.value = false
  }
}

const fmt = (v: number | null | undefined, d = 3): string =>
  v === null || v === undefined || !Number.isFinite(v) ? '—' : v.toFixed(d)

/** ‰ 展示：库里的 0.005 → 5.0‰。 */
const permille = (slope: number): string => (slope * 1000).toFixed(2)

const directionText = computed(() => {
  switch (result.value?.slopeDirection) {
    case 'up':
      return '上坡'
    case 'down':
      return '下坡'
    case 'flat':
      return '水平'
    default:
      return '—'
  }
})

/**
 * 坡度颜色。
 *
 * 设计 02 的 UI 稿写的是固定阈值（>3‰ 红、1–3‰ 黄、<1‰ 绿），但运输巷道常用坡度
 * 就是 5‰——按固定阈值整条线全红，色带等于失效。这里改成**相对本次设定的上限**：
 * 超上限红、超一半黄、其余绿。这样"红"永远等于"你自己设的规则被突破了"。
 */
function slopeColor(s: number): string {
  const limit = form.maxSlopePercent / 100
  const a = Math.abs(s)
  if (a > limit) return '#ef4444'
  if (a > limit / 2) return '#f59e0b'
  return '#10b981'
}

/** 剖面图的坐标换算。宽高固定，靠 viewBox 自适应容器。 */
const CHART = { w: 680, h: 230, pad: 34 }

const chart = computed(() => {
  const p = result.value?.profile ?? []
  if (p.length < 2) return null
  const minL = p[0].l
  const maxL = p[p.length - 1].l
  let minZ = Math.min(...p.map((x) => x.z))
  let maxZ = Math.max(...p.map((x) => x.z))
  // 水平腰线：高差为 0 时给一条可见的带子，否则线会贴在图底、看不出是水平。
  if (maxZ - minZ < 0.2) {
    const mid = (maxZ + minZ) / 2
    minZ = mid - 0.1
    maxZ = mid + 0.1
  }
  const spanL = maxL - minL || 1
  const spanZ = maxZ - minZ || 1
  const x = (l: number) => CHART.pad + ((l - minL) / spanL) * (CHART.w - CHART.pad * 2)
  const y = (z: number) => CHART.h - CHART.pad - ((z - minZ) / spanZ) * (CHART.h - CHART.pad * 2)

  const segs = []
  for (let i = 0; i + 1 < p.length; i++) {
    segs.push({
      x1: x(p[i].l),
      y1: y(p[i].z),
      x2: x(p[i + 1].l),
      y2: y(p[i + 1].z),
      color: slopeColor(p[i].slope),
      dashed: p[i].extended || p[i + 1].extended,
      key: `${i}`,
    })
  }
  // 三条高程参考线（上/中/下）。
  const grid = [0, 0.5, 1].map((t) => ({
    y: CHART.h - CHART.pad - t * (CHART.h - CHART.pad * 2),
    label: (minZ + t * spanZ).toFixed(2),
  }))
  return { segs, grid, x, y, minL, maxL, minZ, maxZ, first: p[0], last: p[p.length - 1] }
})

const overLimitCount = computed(
  () => (result.value?.segments ?? []).filter((s) => s.overLimit).length,
)

onMounted(loadBase)
</script>

<template>
  <div class="grid h-full grid-cols-1 gap-3 lg:grid-cols-[320px_1fr]">
    <!-- 左栏：巷道与参数 -->
    <PageSection class="flex min-h-0 flex-col gap-3 overflow-y-auto">
      <div class="flex items-center gap-2">
        <Ruler class="size-4 text-muted-foreground" />
        <h2 class="text-sm font-semibold">腰线参数</h2>
      </div>

      <div class="space-y-1.5">
        <p class="text-xs font-medium text-muted-foreground">巷道</p>
        <p v-if="loading" class="text-xs text-muted-foreground">加载中…</p>
        <p v-else-if="tunnels.length === 0" class="rounded-md border border-dashed p-3 text-xs leading-relaxed text-muted-foreground">
          还没有巷道。巷道由导线派生：在下面选一条导线点「生成巷道」即可，不用手工填编号与中线。
        </p>
        <button
          v-for="t in tunnels"
          :key="t.id"
          type="button"
          class="flex w-full items-center justify-between gap-2 rounded-md border px-2.5 py-2 text-left text-xs transition hover:bg-accent"
          :class="form.tunnelId === t.id ? 'border-primary bg-primary/5' : ''"
          @click="pickTunnel(t.id)"
        >
          <span class="min-w-0">
            <span class="block truncate font-medium">{{ t.name }}</span>
            <span class="block truncate text-[11px] text-muted-foreground">
              {{ t.tunnelNo }} · {{ t.tunnelTypeName }} · {{ t.stationCount }} 站
            </span>
          </span>
          <span v-if="t.gradeLineCount > 0" class="shrink-0">
            <Badge variant="secondary">已有 {{ t.gradeLineCount }}</Badge>
          </span>
        </button>
      </div>

      <!-- 派生入口：只在有"还没派生的导线"时出现，避免页面常驻一块用不上的区域 -->
      <div v-if="underivedTraverses.length > 0" class="space-y-1.5 rounded-md border border-dashed p-2">
        <p class="text-[11px] font-medium text-muted-foreground">
          还没派生巷道的导线（点一下即生成）
        </p>
        <button
          v-for="tv in underivedTraverses.slice(0, 6)"
          :key="tv.id"
          type="button"
          class="flex w-full items-center justify-between gap-2 rounded px-2 py-1.5 text-left text-[11px] hover:bg-accent"
          @click="deriveFrom(tv.id)"
        >
          <span class="min-w-0 truncate">{{ tv.code }} · {{ tv.tunnelName }}</span>
          <span class="shrink-0 text-muted-foreground">{{ tv.stationCount }} 站</span>
        </button>
      </div>

      <div class="grid grid-cols-2 gap-2">
        <div class="space-y-1.5">
          <label class="text-xs font-medium text-muted-foreground" for="ext-s">首端延伸 (m)</label>
          <Input id="ext-s" v-model.number="form.extendStart" type="number" step="0.5" min="0" class="h-8" />
        </div>
        <div class="space-y-1.5">
          <label class="text-xs font-medium text-muted-foreground" for="ext-e">末端延伸 (m)</label>
          <Input id="ext-e" v-model.number="form.extendEnd" type="number" step="0.5" min="0" class="h-8" />
        </div>
      </div>

      <div class="space-y-1.5">
        <label class="text-xs font-medium text-muted-foreground" for="dens">加密点距 (m)</label>
        <Input id="dens" v-model.number="form.densifyDist" type="number" step="1" min="0.5" class="h-8" />
        <p class="text-[11px] leading-relaxed text-muted-foreground">
          出图用的点距。加密后每段都不大于该值，原始测站点位置不变。
        </p>
      </div>

      <div class="grid grid-cols-2 gap-2">
        <div class="space-y-1.5">
          <label class="text-xs font-medium text-muted-foreground" for="mslope">坡度上限 (%)</label>
          <Input id="mslope" v-model.number="form.maxSlopePercent" type="number" step="1" min="1" class="h-8" />
        </div>
        <div class="space-y-1.5">
          <label class="text-xs font-medium text-muted-foreground" for="tol">残差容差 (mm)</label>
          <Input id="tol" v-model.number="form.tolResidualMm" type="number" step="5" min="1" class="h-8" />
        </div>
      </div>

      <div class="grid grid-cols-2 gap-2">
        <div class="space-y-1.5">
          <label class="text-xs font-medium text-muted-foreground" for="datum">高程基准</label>
          <select
            id="datum"
            v-model="form.datum"
            class="h-8 w-full rounded-md border bg-background px-2 text-xs outline-none focus:ring-1 focus:ring-ring"
          >
            <option v-for="d in DATUMS" :key="d.code" :value="d.code">{{ d.label }}</option>
          </select>
        </div>
        <div class="space-y-1.5">
          <label class="text-xs font-medium text-muted-foreground" for="zoff">偏移 (m)</label>
          <Input id="zoff" v-model.number="form.zOffset" type="number" step="0.1" class="h-8" />
        </div>
      </div>
      <p class="text-[11px] leading-relaxed text-muted-foreground">
        腰线默认取测站<span class="font-medium">顶板高</span>（设计 ALG-25）。要做「顶板下 1 m」的腰线，把偏移填 −1。
      </p>

      <label v-if="needAck" class="flex items-start gap-2 rounded-md border border-amber-300 bg-amber-50 p-2 text-xs">
        <input v-model="form.ackNonMonotonic" type="checkbox" class="mt-0.5" />
        <span>
          <span class="font-medium">确认这条巷道本来就有反坡</span>
          <span class="block text-[11px] leading-relaxed text-amber-700">
            勾选后用实测值落库，单调性会记为「非单调」并留痕。若只是某个点抄错，请回 PG-60 改数据。
          </span>
        </span>
      </label>

      <Button class="w-full" :disabled="!form.tunnelId || submitting" @click="submit">
        <Play class="mr-1.5 size-4" />
        {{ submitting ? '生成中…' : '生成腰线' }}
      </Button>

      <p v-if="pageError" class="rounded-md border border-destructive/40 bg-destructive/5 p-2 text-[11px] leading-relaxed text-destructive">
        {{ pageError.message }}
      </p>
    </PageSection>

    <!-- 右栏：结果 -->
    <div class="flex min-h-0 flex-col gap-3 overflow-y-auto">
      <PageSection v-if="!result" class="flex flex-1 items-center justify-center">
        <EmptyState
          title="还没有腰线"
          description="选一条巷道后点「生成腰线」：系统会把测站顶板高展点到中线上，算出逐段坡度、平均坡度与残差。"
        />
      </PageSection>

      <template v-else>
        <!-- 摘要 -->
        <PageSection class="space-y-3">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex items-center gap-2">
              <LineChart class="size-4 text-muted-foreground" />
              <h2 class="text-sm font-semibold">{{ result.tunnelName }} · {{ result.code }}</h2>
            </div>
            <div class="flex items-center gap-2">
              <Badge v-if="result.isMonotonic" variant="secondary">坡度单调</Badge>
              <Badge v-else class="bg-amber-100 text-amber-800">非单调（有反坡）</Badge>
              <Badge variant="secondary">{{ directionText }}</Badge>
            </div>
          </div>

          <div class="grid grid-cols-2 gap-2 md:grid-cols-5">
            <div class="rounded-md border p-2">
              <p class="text-[11px] text-muted-foreground">巷道里程</p>
              <p class="font-mono text-sm">{{ fmt(result.length, 2) }} m</p>
            </div>
            <div class="rounded-md border p-2">
              <p class="text-[11px] text-muted-foreground">平均坡度</p>
              <p class="font-mono text-sm">{{ permille(result.avgSlope) }} ‰</p>
            </div>
            <div class="rounded-md border p-2">
              <p class="text-[11px] text-muted-foreground">最大坡度</p>
              <p class="font-mono text-sm" :class="overLimitCount > 0 ? 'text-destructive' : ''">
                {{ permille(result.maxSlope) }} ‰
              </p>
            </div>
            <div class="rounded-md border p-2">
              <p class="text-[11px] text-muted-foreground">最大残差</p>
              <p class="font-mono text-sm">{{ (result.maxResidual * 1000).toFixed(0) }} mm</p>
            </div>
            <div class="rounded-md border p-2">
              <p class="text-[11px] text-muted-foreground">腰线长度 / 点数</p>
              <p class="font-mono text-sm">
                {{ fmt(result.length + result.extendStart + result.extendEnd, 1) }} m / {{ result.pointCount }}
              </p>
            </div>
          </div>

          <!-- 判定 -->
          <div v-if="result.issues.length > 0" class="space-y-1">
            <p
              v-for="(it, i) in result.issues"
              :key="i"
              class="flex items-start gap-1.5 text-[11px] leading-relaxed"
              :class="it.blocking ? 'text-destructive' : 'text-amber-600'"
            >
              <TriangleAlert class="mt-0.5 size-3.5 shrink-0" />
              <span>{{ it.message }}</span>
            </p>
          </div>
          <div v-if="result.warnings.length > 0" class="space-y-1">
            <p v-for="(w, i) in result.warnings" :key="i" class="text-[11px] leading-relaxed text-muted-foreground">
              · {{ w }}
            </p>
          </div>
        </PageSection>

        <!-- 剖面 -->
        <PageSection class="space-y-2">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <h3 class="text-xs font-semibold">高程剖面 · 坡度色带</h3>
            <div class="flex items-center gap-3 text-[10px] text-muted-foreground">
              <span class="flex items-center gap-1"><i class="inline-block h-0.5 w-4" style="background: #10b981" />≤ 半限</span>
              <span class="flex items-center gap-1"><i class="inline-block h-0.5 w-4" style="background: #f59e0b" />超半限</span>
              <span class="flex items-center gap-1"><i class="inline-block h-0.5 w-4" style="background: #ef4444" />超上限</span>
              <span class="flex items-center gap-1"><i class="inline-block h-0.5 w-4 border-t border-dashed border-foreground" />延伸段</span>
            </div>
          </div>

          <svg
            v-if="chart"
            :viewBox="`0 0 ${CHART.w} ${CHART.h}`"
            class="w-full"
            role="img"
            aria-label="腰线高程剖面图，颜色表示坡度"
          >
            <line
              v-for="(g, i) in chart.grid"
              :key="`g${i}`"
              :x1="CHART.pad"
              :x2="CHART.w - CHART.pad"
              :y1="g.y"
              :y2="g.y"
              stroke="currentColor"
              class="text-border"
              stroke-width="1"
            />
            <text
              v-for="(g, i) in chart.grid"
              :key="`t${i}`"
              :x="CHART.pad - 6"
              :y="g.y + 3"
              text-anchor="end"
              class="fill-muted-foreground"
              font-size="9"
            >
              {{ g.label }}
            </text>

            <line
              v-for="s in chart.segs"
              :key="s.key"
              :x1="s.x1"
              :y1="s.y1"
              :x2="s.x2"
              :y2="s.y2"
              :stroke="s.color"
              stroke-width="2.5"
              stroke-linecap="round"
              :stroke-dasharray="s.dashed ? '6 4' : undefined"
            />

            <!-- 起终点标注：里程与高程 -->
            <circle :cx="chart.x(chart.first.l)" :cy="chart.y(chart.first.z)" r="3" fill="currentColor" class="text-foreground" />
            <circle :cx="chart.x(chart.last.l)" :cy="chart.y(chart.last.z)" r="3" fill="currentColor" class="text-foreground" />
            <text
              :x="CHART.pad"
              :y="CHART.h - 8"
              class="fill-muted-foreground"
              font-size="9"
            >
              {{ chart.first.l.toFixed(1) }} m / {{ chart.first.z.toFixed(3) }} m
            </text>
            <text
              :x="CHART.w - CHART.pad"
              :y="CHART.h - 8"
              text-anchor="end"
              class="fill-muted-foreground"
              font-size="9"
            >
              {{ chart.last.l.toFixed(1) }} m / {{ chart.last.z.toFixed(3) }} m
            </text>
          </svg>
          <p v-else class="text-xs text-muted-foreground">剖面点不足，无法绘图。</p>
        </PageSection>

        <!-- 逐段坡度 -->
        <PageSection class="space-y-2">
          <div class="flex items-center gap-2">
            <ListTree class="size-4 text-muted-foreground" />
            <h3 class="text-xs font-semibold">逐段坡度（{{ result.segments.length }} 段）</h3>
          </div>
          <div class="max-h-72 overflow-y-auto rounded-md border">
            <table class="w-full text-[11px]">
              <thead class="sticky top-0 bg-muted/60 text-left text-muted-foreground">
                <tr>
                  <th class="px-2 py-1.5 font-medium">段</th>
                  <th class="px-2 py-1.5 font-medium">里程 (m)</th>
                  <th class="px-2 py-1.5 font-medium">高程 (m)</th>
                  <th class="px-2 py-1.5 text-right font-medium">坡度 ‰</th>
                  <th class="px-2 py-1.5 text-right font-medium">坡度 %</th>
                  <th class="px-2 py-1.5 font-medium">判定</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="s in result.segments" :key="s.index" class="border-t">
                  <td class="px-2 py-1.5 font-mono">{{ s.index }}</td>
                  <td class="px-2 py-1.5 font-mono">{{ fmt(s.l0, 2) }} → {{ fmt(s.l1, 2) }}</td>
                  <td class="px-2 py-1.5 font-mono">{{ fmt(s.z0, 3) }} → {{ fmt(s.z1, 3) }}</td>
                  <td class="px-2 py-1.5 text-right font-mono" :style="{ color: slopeColor(s.slope) }">
                    {{ fmt(s.permille, 2) }}
                  </td>
                  <td class="px-2 py-1.5 text-right font-mono">{{ fmt(s.percent, 2) }}</td>
                  <td class="px-2 py-1.5">
                    <span v-if="s.overLimit" class="text-destructive">超上限</span>
                    <span v-else class="text-muted-foreground">正常</span>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </PageSection>

        <!-- 展点明细：给"某点高程可疑"提供逐点依据 -->
        <PageSection class="space-y-2">
          <h3 class="text-xs font-semibold">展点明细（{{ result.points.length }} 点）</h3>
          <div class="max-h-56 overflow-y-auto rounded-md border">
            <table class="w-full text-[11px]">
              <thead class="sticky top-0 bg-muted/60 text-left text-muted-foreground">
                <tr>
                  <th class="px-2 py-1.5 font-medium">序</th>
                  <th class="px-2 py-1.5 font-medium">测站</th>
                  <th class="px-2 py-1.5 text-right font-medium">里程 (m)</th>
                  <th class="px-2 py-1.5 text-right font-medium">高程 (m)</th>
                  <th class="px-2 py-1.5 text-right font-medium">残差 (mm)</th>
                  <th class="px-2 py-1.5 font-medium">高程来源</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="p in result.points" :key="p.seq" class="border-t">
                  <td class="px-2 py-1.5 font-mono">{{ p.seq }}</td>
                  <td class="px-2 py-1.5">{{ p.stationNo }}</td>
                  <td class="px-2 py-1.5 text-right font-mono">{{ fmt(p.l, 3) }}</td>
                  <td class="px-2 py-1.5 text-right font-mono">{{ fmt(p.z, 3) }}</td>
                  <td
                    class="px-2 py-1.5 text-right font-mono"
                    :class="Math.abs(result.residuals[p.seq - 1] ?? 0) * 1000 > form.tolResidualMm ? 'text-destructive' : ''"
                  >
                    {{ ((result.residuals[p.seq - 1] ?? 0) * 1000).toFixed(0) }}
                  </td>
                  <td class="px-2 py-1.5">
                    <span v-if="p.zSource === 'fallback'" class="text-amber-600">测点（缺顶板高）</span>
                    <span v-else class="text-muted-foreground">{{ p.zSource }}</span>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </PageSection>
      </template>
    </div>
  </div>
</template>
