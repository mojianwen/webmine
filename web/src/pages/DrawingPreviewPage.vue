<script setup lang="ts">
/**
 * 图纸预览与导出（PG-66 / API-150、API-151）
 *
 * 这一页是"出图工作台"：左边是**图纸本身**（按图纸毫米建的画布，纸的比例就是
 * 打印比例），右边是体检结论、要素统计、图签九项与图层开关。
 *
 * 五条不能让步的口径：
 *   - **预览几何只信服务端**。图元已经是图纸毫米，且"窗口居中 + 坐标网对齐"都在
 *     服务端算过了；前端再拿世界坐标换算一遍，就会出现"预览里的线没落在网格上"。
 *     预览与 DXF 走同一个装配器，所以"统计 = 预览图元数"是结构保证，不是巧合。
 *   - **导出是异步的（202）**。同步等十几秒会先被网关掐断，所以这里轮询任务，
 *     把阶段文案原样显示（体检 → 坐标网 → 主图 → 图例 → 图签 → 写 DXF）。
 *   - **已 ready 的图纸不会被"再点一次"覆盖**（10005/409）。要覆盖必须用户明确点
 *     「覆盖并重出」——图纸一旦签发过，覆盖是签字级别的动作。
 *   - **下载走签名链接**。file_id 拼不出 URL：本地存储要 HMAC token，MinIO 要预签名。
 *   - **图层可以单独关掉看**。验证"图例里有没有多余的层"最快的办法就是把那层关掉，
 *     看图上还剩什么。
 */
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  ArrowLeft,
  Download,
  FileDown,
  Layers,
  Minus,
  Plus,
  RefreshCw,
  TriangleAlert,
} from 'lucide-vue-next'
import { Badge, Button, EmptyState, PageSection, toast } from '@mo/components'
import {
  elementLabel,
  exportDrawingApi,
  listDrawingsApi,
  previewDrawingApi,
  signFileUrlApi,
  type DrawingView,
  type PreviewEnt,
  type PreviewResult,
} from '../api/output'
import { getTaskApi } from '../api/task'
import { useMine } from '../composables/useMine'
import { hasPermission } from '../stores/session'
import { presentError, hintForCode, type PresentedError } from '../lib/apiError'

const { mineId, ensureMine } = useMine()
const route = useRoute()
const router = useRouter()

const loading = ref(false)
const exporting = ref(false)
const canExport = computed(() => hasPermission('output:drawing:export'))
const drawings = ref<DrawingView[]>([])
const currentId = ref<number | null>(null)
const preview = ref<PreviewResult | null>(null)
const pageError = ref<PresentedError | null>(null)
/** 已 ready 的图纸再导出会 409，这时给用户一个明确的覆盖入口。 */
const askOverwrite = ref(false)

/** 导出任务进度（轮询得到）。 */
const taskStage = ref('')
const taskPercent = ref(0)

/** 被关掉的图层代号（仅本页可见性，不改数据）。 */
const hiddenLayers = ref<Set<string>>(new Set())

/** 缩放档位：0 = 适应宽度；正数是「纸宽 × zoom」像素。 */
const ZOOM_STEPS = [0, 0.5, 1, 1.5, 2, 3, 4]
const zoomIndex = ref(0)
const zoom = computed(() => ZOOM_STEPS[zoomIndex.value])

let pollTimer: ReturnType<typeof setTimeout> | null = null

function stopPoll() {
  if (pollTimer !== null) {
    clearTimeout(pollTimer)
    pollTimer = null
  }
}

const visibleLayers = computed(
  () => (preview.value?.layers ?? []).filter((l) => !hiddenLayers.value.has(l.code)),
)

/**
 * 摊平成一份渲染清单。
 *
 * 为什么要摊平：一张图上"折线"和"文字"的 y 轴处理是相反的（几何要翻转、文字不能翻）。
 * 如果在模板里对每个图层各写两遍 v-for，同一批图元会被画两次——而"多画一条线"
 * 在预览里几乎看不出来（都是同色细线），却会让"预览图元数 = 统计数"这个校验失效。
 */
interface RenderEnt {
  key: string
  isText: boolean
  pts?: Array<[number, number]>
  text?: string
  h?: number
  color: string
  dash?: string
}

const renderList = computed<RenderEnt[]>(() => {
  const out: RenderEnt[] = []
  for (const ly of visibleLayers.value) {
    ly.entities.forEach((e: PreviewEnt, i: number) => {
      out.push({
        key: `${ly.code}-${i}`,
        isText: e.kind === 'text',
        pts: e.pts,
        text: e.text,
        h: e.h,
        color: ly.color,
        dash: e.kind === 'text' ? undefined : dashArray(ly.lineType),
      })
    })
  }
  return out
})

const polys = computed(() => renderList.value.filter((e) => !e.isText))
const texts = computed(() => renderList.value.filter((e) => e.isText))

const statRows = computed(() => {
  const s = preview.value?.stats ?? {}
  const rows = Object.entries(s)
    .filter(([k]) => k !== 'total')
    .map(([k, v]) => ({ label: elementLabel(k), value: v }))
    .filter((r) => r.value > 0)
  if (s.total !== undefined) rows.push({ label: '合计', value: s.total })
  return rows
})

const blockingChecks = computed(() => (preview.value?.checks ?? []).filter((c) => c.blocking))
const softChecks = computed(() => (preview.value?.checks ?? []).filter((c) => !c.blocking))

const statusText = computed(() => {
  switch (preview.value?.status) {
    case 'draft':
      return '草稿'
    case 'generating':
      return '生成中'
    case 'ready':
      return '已出图'
    case 'failed':
      return '生成失败'
    default:
      return preview.value?.status ?? '—'
  }
})

const canDownload = computed(() => !!preview.value?.fileId)

/** 画布 viewBox 用纸的真实毫米——SVG 里 1 单位 = 1 mm，字高与线宽都是真实尺寸。 */
const viewBox = computed(() =>
  preview.value ? `0 0 ${preview.value.paperW} ${preview.value.paperH}` : '0 0 841 594',
)

/**
 * 世界 y 向上、SVG y 向下，所以几何统一用「平移 + 翻转」的组变换，
 * 只翻几何、不翻文字（文字翻了就是倒着的，数学上"对"、看上去是错的）。
 */
const flipTransform = computed(() => `translate(0,${preview.value?.paperH ?? 594}) scale(1,-1)`)

/** 缩放样式：0 档走 w-full 自适应，其余档给固定像素宽并允许容器滚动。 */
const canvasStyle = computed(() => {
  if (!preview.value || zoom.value === 0) return {}
  return { width: `${Math.round(preview.value.paperW * zoom.value)}px`, maxWidth: 'none' }
})

function pointsAttr(pts: Array<[number, number]> | undefined): string {
  if (!pts || pts.length === 0) return ''
  return pts.map((p) => `${p[0]},${p[1]}`).join(' ')
}

function dashArray(lineType: string): string | undefined {
  // 图元单位是 mm：虚线给 3/1.5 mm，A1 上打出来接近国标细虚线的间距。
  return lineType === 'DASHED' ? '3 1.5' : undefined
}

function zoomIn() {
  if (zoomIndex.value < ZOOM_STEPS.length - 1) zoomIndex.value++
}

function zoomOut() {
  if (zoomIndex.value > 0) zoomIndex.value--
}

function toggleLayer(code: string) {
  const s = new Set(hiddenLayers.value)
  if (s.has(code)) s.delete(code)
  else s.add(code)
  hiddenLayers.value = s
}

async function loadList() {
  if (!mineId.value) return
  try {
    drawings.value = await listDrawingsApi(mineId.value, 30)
  } catch {
    // 列表读失败不该挡住已经拿到 drawingId 的预览
    drawings.value = []
  }
}

async function loadPreview(id: number) {
  if (!mineId.value) return
  loading.value = true
  pageError.value = null
  try {
    const p = await previewDrawingApi(mineId.value, id)
    preview.value = p
    currentId.value = id
    hiddenLayers.value = new Set()
    // 地址栏同步：刷新页面、把链接发给同事都还能落在同一张图上
    if (String(route.query.drawingId ?? '') !== String(id)) {
      void router.replace({ name: 'drawing-preview', query: { drawingId: String(id) } })
    }
  } catch (e) {
    pageError.value = presentError(e, '读取图纸预览失败')
    preview.value = null
  } finally {
    loading.value = false
  }
}

/** 打开页面：优先用地址栏的 drawingId，否则接最近一张（"接着看上次那张"）。 */
async function boot() {
  await ensureMine()
  if (!mineId.value) return
  await loadList()
  const fromQuery = Number(route.query.drawingId ?? 0)
  const target = fromQuery > 0 ? fromQuery : drawings.value[0]?.id
  if (target) await loadPreview(target)
}

function pickDrawing(e: Event) {
  const id = Number((e.target as HTMLSelectElement).value)
  if (id > 0) void loadPreview(id)
}

async function doExport(overwrite: boolean) {
  if (!canExport.value || exporting.value || !mineId.value || !currentId.value) return
  exporting.value = true
  pageError.value = null
  askOverwrite.value = false
  taskStage.value = '已提交'
  taskPercent.value = 0
  try {
    const start = await exportDrawingApi(mineId.value, currentId.value, overwrite)
    pollTask(start.taskId)
  } catch (e) {
    const p = presentError(e, '提交导出失败')
    pageError.value = p
    // 10005/409 = 状态冲突：这张图已经 ready，要覆盖得用户点头
    if (p.code === 10005) askOverwrite.value = true
    exporting.value = false
  }
}

/**
 * 轮询任务状态。
 *
 * 不用 setInterval：上一次请求还没回来就发下一次，慢接口会把请求堆起来。
 * 递归 setTimeout 保证"同一时刻只有一个在飞"。
 */
function pollTask(taskId: number) {
  stopPoll()
  const tick = async () => {
    if (!mineId.value) return
    try {
      const t = await getTaskApi(mineId.value, taskId)
      taskStage.value = t.stage || statusLabel(t.status)
      taskPercent.value = t.progress
      if (t.status === 'succeeded') {
        exporting.value = false
        taskStage.value = '完成'
        taskPercent.value = 100
        toast({ title: 'DXF 已生成', description: '可以下载了' })
        if (currentId.value) await loadPreview(currentId.value)
        await loadList()
        return
      }
      if (t.status === 'failed' || t.status === 'dead' || t.status === 'canceled') {
        exporting.value = false
        const code = t.errorCode ?? -1
        // 任务失败时手上没有 ApiError（code 来自任务记录），但 80003「体检未通过」
        // 这类提示必须给出来——否则用户只看到"任务失败"，不知道去改什么。
        pageError.value = {
          message: t.errorMessage || `出图任务${statusLabel(t.status)}`,
          code,
          hint: hintForCode(code),
        }
        return
      }
      pollTimer = setTimeout(tick, 1000)
    } catch {
      // 网络抖动再轮一次；真断开时用户会看到进度停住，再点一次导出即可
      pollTimer = setTimeout(tick, 2000)
    }
  }
  void tick()
}

function statusLabel(s: string): string {
  return s === 'queued' ? '排队中' : s === 'running' ? '生成中' : s
}

async function download() {
  const fid = preview.value?.fileId
  if (!mineId.value || !fid) return
  try {
    const { url } = await signFileUrlApi(mineId.value, fid)
    // 用 a[download] 而不是 window.open：后者会被弹窗拦截器吃掉，
    // 而这里是一次明确的用户动作，不该被当成广告。
    const a = document.createElement('a')
    a.href = url
    a.rel = 'noopener'
    a.click()
  } catch (e) {
    pageError.value = presentError(e, '获取下载链接失败')
  }
}

function backToConfig() {
  void router.push({ name: 'drawing-config' })
}

watch(
  () => preview.value?.fileId,
  () => {
    askOverwrite.value = false
  },
)

onMounted(boot)
onUnmounted(stopPoll)
</script>

<template>
  <div class="grid h-full grid-cols-1 gap-3 lg:grid-cols-[1fr_320px]">
    <!-- 画布 -->
    <PageSection class="flex min-h-0 flex-col gap-2 overflow-hidden">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex min-w-0 items-center gap-2">
          <Button variant="ghost" size="sm" @click="backToConfig">
            <ArrowLeft class="mr-1 size-3.5" />
            出图配置
          </Button>
          <h2 class="truncate text-sm font-semibold">
            {{ preview ? `${preview.code} · ${preview.name}` : '图纸预览' }}
          </h2>
          <Badge v-if="preview" variant="secondary">{{ statusText }}</Badge>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <select
            v-if="drawings.length > 1"
            :value="currentId ?? ''"
            class="h-8 max-w-[220px] rounded-md border bg-background px-2 text-xs outline-none focus:ring-1 focus:ring-ring"
            @change="pickDrawing"
          >
            <option v-for="d in drawings" :key="d.id" :value="d.id">
              {{ d.code }} · {{ d.status }}
            </option>
          </select>
          <Button size="sm" variant="outline" :disabled="loading || !currentId" @click="currentId && loadPreview(currentId)">
            <RefreshCw class="mr-1 size-3.5" />
            刷新
          </Button>
          <Button v-if="canDownload" size="sm" variant="outline" @click="download">
            <Download class="mr-1 size-3.5" />
            下载 DXF
          </Button>
          <Button size="sm" :disabled="!canExport || exporting || !preview" @click="doExport(false)">
            <FileDown class="mr-1 size-3.5" />
            {{ exporting ? '出图中…' : '导出 DXF' }}
          </Button>
        </div>
      </div>

      <p v-if="!canExport" class="text-xs text-muted-foreground">当前账号没有图纸导出权限，可预览。请联系有权限的测量技术员出图。</p>
      <div v-if="exporting" class="space-y-1">
        <p class="text-[11px] text-muted-foreground">
          导出任务：{{ taskStage }}（{{ taskPercent }}%）
        </p>
        <div class="h-1 w-full overflow-hidden rounded bg-muted">
          <div class="h-full bg-primary transition-all" :style="{ width: `${taskPercent}%` }" />
        </div>
      </div>

      <div
        v-if="askOverwrite"
        class="flex flex-wrap items-center justify-between gap-2 rounded-md border border-amber-300 bg-amber-50 p-2 text-[11px] leading-relaxed text-amber-800"
      >
        <span>这张图已经出过图（已签发）。重新生成会覆盖已有文件——确认吗？</span>
        <Button size="sm" variant="outline" :disabled="!canExport || exporting" @click="doExport(true)">覆盖并重出</Button>
      </div>

      <div
        v-if="pageError"
        class="space-y-1 rounded-md border border-destructive/40 bg-destructive/5 p-2 text-[11px] leading-relaxed text-destructive"
      >
        <p>{{ pageError.message }}</p>
        <p v-if="pageError.hint" class="text-destructive/80">{{ pageError.hint.hint }}</p>
      </div>

      <div class="relative min-h-0 flex-1 overflow-auto rounded-md border bg-muted/30 p-2">
        <!-- 缩放：独立于画布固定在右上角，滚动时不会跟着跑 -->
        <div v-if="preview" class="sticky top-0 z-10 mb-1 flex items-center justify-end gap-1">
          <Button size="sm" variant="outline" class="h-6 px-1.5" :disabled="zoomIndex === 0" @click="zoomOut">
            <Minus class="size-3" />
          </Button>
          <span class="min-w-10 text-center text-[10px] text-muted-foreground">
            {{ zoom === 0 ? '适应' : `${Math.round(zoom * 100)}%` }}
          </span>
          <Button
            size="sm"
            variant="outline"
            class="h-6 px-1.5"
            :disabled="zoomIndex === ZOOM_STEPS.length - 1"
            @click="zoomIn"
          >
            <Plus class="size-3" />
          </Button>
        </div>

        <svg
          v-if="preview"
          :viewBox="viewBox"
          :class="zoom === 0 ? 'h-auto w-full' : 'h-auto'"
          :style="canvasStyle"
          role="img"
          :aria-label="`图纸预览 ${preview.code}`"
        >
          <rect x="0" y="0" :width="preview.paperW" :height="preview.paperH" fill="#ffffff" />

          <!-- 几何：y 轴翻转 -->
          <g :transform="flipTransform">
            <polyline
              v-for="e in polys"
              :key="e.key"
              :points="pointsAttr(e.pts)"
              :stroke="e.color"
              :stroke-dasharray="e.dash"
              fill="none"
              stroke-width="0.35"
              stroke-linecap="round"
              stroke-linejoin="round"
            />
          </g>

          <!-- 文字：不翻转，按 baseline 定位 -->
          <text
            v-for="e in texts"
            :key="e.key"
            :x="e.pts?.[0]?.[0] ?? 0"
            :y="preview.paperH - (e.pts?.[0]?.[1] ?? 0)"
            :font-size="e.h ?? 3"
            :fill="e.color"
            font-family="'Microsoft YaHei', 'PingFang SC', sans-serif"
          >
            {{ e.text }}
          </text>
        </svg>

        <EmptyState
          v-else-if="!loading && !pageError"
          title="还没有图纸"
          description="先去「出图配置」准备一张图：选图框与中段、补齐图签三项、勾好要素。准备完之后这里就能看到成图。"
        />
        <p v-else-if="loading" class="p-6 text-center text-xs text-muted-foreground">加载中…</p>
      </div>

      <p v-if="preview" class="text-[11px] leading-relaxed text-muted-foreground">
        画布按纸面 {{ preview.paperW }}×{{ preview.paperH }} mm 建（1 单位 = 1 mm），比例 1:{{
          preview.scaleDenom
        }}。世界窗口 E {{ Math.round(preview.window.minE) }}–{{ Math.round(preview.window.maxE) }}、N
        {{ Math.round(preview.window.minN) }}–{{ Math.round(preview.window.maxN) }}。
      </p>
    </PageSection>

    <!-- 右栏：统计 / 体检 / 图签 / 图层 -->
    <div class="flex min-h-0 flex-col gap-3 overflow-y-auto">
      <PageSection class="space-y-2">
        <div class="flex items-center justify-between">
          <h3 class="text-xs font-semibold">要素统计</h3>
          <span v-if="preview?.durationMs" class="text-[11px] text-muted-foreground">
            上次耗时 {{ (preview.durationMs / 1000).toFixed(1) }} s
          </span>
        </div>
        <p v-if="statRows.length === 0" class="text-[11px] text-muted-foreground">
          这张图上还没有要素。
        </p>
        <div v-else class="grid grid-cols-3 gap-2">
          <div v-for="r in statRows" :key="r.label" class="rounded-md border p-2">
            <p class="text-[11px] text-muted-foreground">{{ r.label }}</p>
            <p class="font-mono text-sm">{{ r.value }}</p>
          </div>
        </div>
      </PageSection>

      <PageSection class="space-y-1">
        <h3 class="text-xs font-semibold">出图体检（BR-17）</h3>
        <p v-if="(preview?.checks ?? []).length === 0" class="text-[11px] text-muted-foreground">
          体检通过。
        </p>
        <p
          v-for="(c, i) in blockingChecks"
          :key="`b${i}`"
          class="flex items-start gap-1.5 text-[11px] leading-relaxed text-destructive"
        >
          <TriangleAlert class="mt-0.5 size-3.5 shrink-0" />
          <span>[{{ c.code }}] {{ c.message }}</span>
        </p>
        <p
          v-for="(c, i) in softChecks"
          :key="`s${i}`"
          class="flex items-start gap-1.5 text-[11px] leading-relaxed text-amber-600"
        >
          <TriangleAlert class="mt-0.5 size-3.5 shrink-0" />
          <span>[{{ c.code }}] {{ c.message }}</span>
        </p>
        <p
          v-for="(w, i) in preview?.warnings ?? []"
          :key="`w${i}`"
          class="text-[11px] leading-relaxed text-muted-foreground"
        >
          · {{ w }}
        </p>
      </PageSection>

      <PageSection class="space-y-2">
        <h3 class="text-xs font-semibold">图签九项</h3>
        <div class="space-y-1">
          <div
            v-for="t in preview?.titleBlock ?? []"
            :key="t.key"
            class="flex items-baseline justify-between gap-2 text-[11px]"
          >
            <span class="text-muted-foreground">{{ t.label }}</span>
            <span class="truncate font-medium" :class="t.missing ? 'text-destructive' : ''">
              {{ t.value || '（缺）' }}
            </span>
          </div>
        </div>
      </PageSection>

      <PageSection class="space-y-2">
        <div class="flex items-center gap-2">
          <Layers class="size-3.5 text-muted-foreground" />
          <h3 class="text-xs font-semibold">图层</h3>
          <span class="text-[10px] text-muted-foreground">点一下可隐藏</span>
        </div>
        <button
          v-for="ly in preview?.layers ?? []"
          :key="ly.code"
          type="button"
          class="flex w-full items-center gap-2 rounded px-1 py-1 text-left text-[11px] hover:bg-accent"
          :class="hiddenLayers.has(ly.code) ? 'opacity-40' : ''"
          @click="toggleLayer(ly.code)"
        >
          <i class="inline-block h-2 w-2 shrink-0 rounded-sm" :style="{ background: ly.color }" />
          <span class="min-w-0 flex-1 truncate">{{ ly.name }}</span>
          <span class="shrink-0 font-mono text-muted-foreground">{{ ly.entities.length }}</span>
        </button>
        <p v-if="(preview?.layers ?? []).length === 0" class="text-[11px] text-muted-foreground">
          没有图层。
        </p>
      </PageSection>
    </div>
  </div>
</template>
