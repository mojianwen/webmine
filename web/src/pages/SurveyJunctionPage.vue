<script setup lang="ts">
/**
 * 岔口裁剪算量（PG-63 / ALG-24 / API-145、API-146）
 *
 * 这一页解决的是"两条巷道在岔口处重叠，怎么只算一次"：
 *   ① 左栏选目标实体与期次，提交异步裁剪；
 *   ② 右上看裁剪留痕——**三列同屏**（裁剪前 / 裁剪量 / 裁剪后）；
 *   ③ 右下看验收工程量台账，每行标明是否裁过（is_clipped）。
 *
 * 四条不能让步的口径：
 *   - **三列必须同屏**。只给"体积 216.6"没人信，必须让他看到"裁剪前 230.4、
 *     裁掉 13.824"。这也是 ALG-24 C1 的闭合校验在界面上的投影。
 *   - **闸门前置**。出口检查没通过的实体，后端在提交阶段就拒。这里不预先过滤，
 *     因为"为什么这条实体不能裁"的答案在出口面板里（PG-62），藏起来反而难查。
 *   - **没传交叠实体 ≠ 没有交叠**。留空表示"系统自己查"，查出来有就回 70008
 *     并把命中的 id 放在 detail 里，这里给一键回填，省得用户自己找。
 *   - **裁剪是异步的**。一次要跑多次 SFCGAL 差集，秒级到十秒级；同步等会让
 *     页面像卡死，所以提交后轮询任务。
 */
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { GitMerge, ListChecks, Play, RefreshCw, Ruler } from 'lucide-vue-next'
import {
  Badge,
  Button,
  EmptyState,
  Input,
  PageSection,
  Progress,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  toast,
} from '@mo/components'
import {
  clipJunctionApi,
  listClipsApi,
  listQuantitiesApi,
  listSolidsApi,
} from '../api/survey'
import type { ClipRow, QuantityView, SolidView } from '../api/survey'
import { getTaskApi, type TaskView } from '../api/task'
import { useMine } from '../composables/useMine'
import { presentError, type PresentedError } from '../lib/apiError'

const { mineId, ensureMine } = useMine()

/** 当前月，YYYY-MM。期次默认当月：这是"本月验收量"最常见的情形。 */
function currentPeriod(): string {
  const d = new Date()
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}`
}

const form = reactive({
  targetSolidId: null as number | null,
  /** 留空 = 让后端自己检出交叠实体。 */
  overlapIds: [] as number[],
  period: currentPeriod(),
  supportType: '',
  supportQty: '',
})

/** 支护类型来自字典 support_type（0009 种子），这里直接列出来免得为五个值加接口。 */
const SUPPORT_TYPES = [
  { code: '', label: '不区分' },
  { code: 'none', label: '无支护' },
  { code: 'bolt', label: '锚杆' },
  { code: 'mesh', label: '锚网' },
  { code: 'shotcrete', label: '喷浆' },
  { code: 'bolt_mesh_shotcrete', label: '锚网喷' },
]

const solids = ref<SolidView[]>([])
const clips = ref<ClipRow[]>([])
const quantities = ref<QuantityView[]>([])
const quantityTotal = ref(0)
const loading = ref(false)
const submitting = ref(false)
const pageError = ref<PresentedError | null>(null)
const taskView = ref<TaskView | null>(null)
const lastWarnings = ref<string[]>([])
const lastResult = ref<{ before: number; clip: number; after: number } | null>(null)

/** 只有 ready 的实体能裁（后端硬条件），其余列出来但禁用，别让人白点。 */
const readySolids = computed(() => solids.value.filter((s) => s.status === 'ready'))
const candidateOverlaps = computed(() =>
  readySolids.value.filter((s) => s.id !== form.targetSolidId),
)

const canSubmit = computed(
  () => !!mineId.value && form.targetSolidId !== null && !submitting.value,
)

const taskActive = computed(() => {
  const s = taskView.value?.status
  return s === 'queued' || s === 'running'
})

/** 70008（未裁剪不能计量）里带的命中 id，用来一键回填。 */
const suggestedOverlaps = computed<number[]>(() => {
  const d = pageError.value?.detail as { overlapSolidIds?: number[] } | undefined
  return d?.overlapSolidIds ?? []
})

let pollTimer: number | undefined

function stopPoll() {
  if (pollTimer !== undefined) {
    window.clearInterval(pollTimer)
    pollTimer = undefined
  }
}

async function loadBase() {
  if (!(await ensureMine())) return
  loading.value = true
  pageError.value = null
  try {
    const list = await listSolidsApi(mineId.value!, { limit: 100 })
    solids.value = list.items
    if (form.targetSolidId === null && readySolids.value[0]) {
      form.targetSolidId = readySolids.value[0].id
    }
    await Promise.all([refreshClips(), refreshQuantities()])
  } catch (e) {
    pageError.value = presentError(e, '读取实体与算量表失败')
  } finally {
    loading.value = false
  }
}

async function refreshClips() {
  if (!mineId.value || form.targetSolidId === null) {
    clips.value = []
    return
  }
  clips.value = await listClipsApi(mineId.value, form.targetSolidId)
}

async function refreshQuantities() {
  if (!mineId.value) return
  const res = await listQuantitiesApi(mineId.value, { limit: 50 })
  quantities.value = res.items
  quantityTotal.value = res.total
}

async function submit() {
  if (!mineId.value || !canSubmit.value) return
  submitting.value = true
  pageError.value = null
  taskView.value = null
  lastResult.value = null
  lastWarnings.value = []
  try {
    const start = await clipJunctionApi(mineId.value, {
      targetSolidId: form.targetSolidId!,
      overlapSolidIds: form.overlapIds,
      periodName: form.period.trim(),
      supportType: form.supportType,
      supportQty: form.supportQty.trim(),
    })
    lastWarnings.value = start.warnings
    pollTask(start.taskId)
  } catch (e) {
    pageError.value = presentError(e, '提交裁剪任务失败')
  } finally {
    submitting.value = false
  }
}

function pollTask(taskId: number) {
  stopPoll()
  const tick = async () => {
    if (!mineId.value) return
    try {
      const t = await getTaskApi(mineId.value, taskId)
      taskView.value = t
      if (t.status === 'succeeded') {
        stopPoll()
        await Promise.all([refreshClips(), refreshQuantities()])
        toast({ title: '岔口裁剪完成', description: '右下角可查看三列明细与验收工程量' })
      } else if (t.status === 'failed' || t.status === 'dead') {
        stopPoll()
        pageError.value = { message: t.errorMessage || '裁剪任务失败', code: t.errorCode ?? -1 }
      } else if (t.status === 'canceled') {
        stopPoll()
      }
    } catch (e) {
      stopPoll()
      pageError.value = presentError(e, '查询任务进度失败')
    }
  }
  void tick()
  pollTimer = window.setInterval(tick, 1500)
}

function toggleOverlap(id: number) {
  const i = form.overlapIds.indexOf(id)
  if (i >= 0) form.overlapIds.splice(i, 1)
  else form.overlapIds.push(id)
}

/** 70008 的一键回填：把后端检出的交叠实体直接填进选择里。 */
function applySuggested() {
  if (suggestedOverlaps.value.length === 0) return
  form.overlapIds = [...suggestedOverlaps.value]
  pageError.value = null
  toast({ title: `已填入 ${form.overlapIds.length} 条交叠实体`, description: '再点一次「执行裁剪」即可' })
}

async function pickTarget(id: number) {
  form.targetSolidId = id
  form.overlapIds = []
  lastResult.value = null
  lastWarnings.value = []
  pageError.value = null
  try {
    await refreshClips()
  } catch (e) {
    pageError.value = presentError(e, '读取裁剪留痕失败')
  }
}

function fmt(v: number | null | undefined, digits = 3): string {
  if (v === null || v === undefined || !Number.isFinite(v)) return '—'
  return v.toFixed(digits)
}

/**
 * 三列闭合的自检：|前后差 − 裁剪量| 是否在 0.01 内（ALG-24 C1）。
 *
 * 界面上也要判一次，而不是只信后端：用户可能看到的是几条不同批次留下的留痕，
 * 组在一起就不再闭合了。不闭合必须标出来，不然这张表等于在骗人。
 */
function rowClosure(c: ClipRow): 'ok' | 'bad' | 'unknown' {
  if (c.volumeBefore === null || c.clipVolume === null || c.volumeAfter === null) return 'unknown'
  return Math.abs(c.volumeBefore - c.clipVolume - c.volumeAfter) <= 0.01 ? 'ok' : 'bad'
}

const clipsTotal = computed(() => {
  const sum = { before: 0, clip: 0, after: 0 }
  for (const c of clips.value) {
    sum.before += c.volumeBefore ?? 0
    sum.clip += c.clipVolume ?? 0
    sum.after += c.volumeAfter ?? 0
  }
  return sum
})

onMounted(loadBase)
onBeforeUnmount(stopPoll)
</script>

<template>
  <div class="grid h-full grid-cols-1 gap-3 lg:grid-cols-[340px_1fr]">
    <!-- 左栏：裁剪参数 -->
    <PageSection class="flex min-h-0 flex-col gap-3 overflow-y-auto">
      <div class="flex items-center gap-2">
        <GitMerge class="size-4 text-muted-foreground" />
        <h2 class="text-sm font-semibold">裁剪参数</h2>
      </div>

      <div class="space-y-1.5">
        <p class="text-xs font-medium text-muted-foreground">目标实体（被裁的那条）</p>
        <div v-if="readySolids.length === 0" class="rounded-md border border-dashed p-3 text-xs text-muted-foreground">
          没有可裁剪的实体。请先到「巷道实体生成」建出实体，并在出口检查里把出口处置完。
        </div>
        <button
          v-for="s in readySolids"
          :key="s.id"
          type="button"
          class="flex w-full items-center justify-between gap-2 rounded-md border px-2.5 py-2 text-left text-xs transition hover:bg-accent"
          :class="form.targetSolidId === s.id ? 'border-primary bg-primary/5' : ''"
          @click="pickTarget(s.id)"
        >
          <span class="min-w-0">
            <span class="block truncate font-medium">{{ s.code }}</span>
            <span class="block truncate text-muted-foreground">{{ s.tunnelName || s.traverseCode }}</span>
          </span>
          <span class="shrink-0 text-right">
            <span class="block font-mono">{{ fmt(s.volume, 2) }} m³</span>
            <span
              class="block text-[10px]"
              :class="s.exitCheckPassed ? 'text-emerald-600' : 'text-amber-600'"
            >
              {{ s.exitCheckPassed ? '出口已通过' : '出口未通过' }}
            </span>
          </span>
        </button>
      </div>

      <div class="space-y-1.5">
        <p class="text-xs font-medium text-muted-foreground">
          交叠实体（不选 = 让系统自动检出）
        </p>
        <p v-if="candidateOverlaps.length === 0" class="text-[11px] text-muted-foreground">
          没有别的实体可选。
        </p>
        <button
          v-for="s in candidateOverlaps"
          :key="s.id"
          type="button"
          class="flex w-full items-center justify-between gap-2 rounded-md border px-2.5 py-2 text-left text-xs transition hover:bg-accent"
          :class="form.overlapIds.includes(s.id) ? 'border-primary bg-primary/5' : ''"
          @click="toggleOverlap(s.id)"
        >
          <span class="min-w-0 truncate">{{ s.code }} · {{ s.tunnelName || s.traverseCode }}</span>
          <span class="shrink-0 font-mono text-[11px] text-muted-foreground">{{ fmt(s.volume, 2) }}</span>
        </button>
        <p class="text-[11px] leading-relaxed text-muted-foreground">
          留空直接提交时，系统会自己查一遍：查到交叠就拒绝计量（70008）并列出命中的实体。
        </p>
      </div>

      <div class="space-y-1.5">
        <label class="text-xs font-medium text-muted-foreground" for="period">验收期次</label>
        <Input id="period" v-model="form.period" type="text" class="h-8" placeholder="YYYY-MM" />
      </div>

      <div class="grid grid-cols-2 gap-2">
        <div class="space-y-1.5">
          <label class="text-xs font-medium text-muted-foreground" for="stype">支护类型</label>
          <select
            id="stype"
            v-model="form.supportType"
            class="h-8 w-full rounded-md border bg-background px-2 text-xs outline-none focus:ring-1 focus:ring-ring"
          >
            <option v-for="t in SUPPORT_TYPES" :key="t.code" :value="t.code">{{ t.label }}</option>
          </select>
        </div>
        <div class="space-y-1.5">
          <label class="text-xs font-medium text-muted-foreground" for="sqty">支护数量</label>
          <Input id="sqty" v-model="form.supportQty" type="text" inputmode="decimal" class="h-8" />
        </div>
      </div>

      <Button class="w-full" :disabled="!canSubmit" @click="submit">
        <Play class="mr-1.5 size-4" />
        {{ submitting ? '提交中…' : '执行裁剪并计量' }}
      </Button>

      <div v-if="taskView" class="space-y-1.5 rounded-md border p-2.5">
        <div class="flex items-center justify-between text-xs">
          <span class="font-medium">裁剪任务 #{{ taskView.id }}</span>
          <Badge :variant="taskActive ? 'secondary' : taskView.status === 'succeeded' ? 'default' : 'destructive'">
            {{ taskActive ? '进行中' : taskView.status === 'succeeded' ? '已完成' : '失败' }}
          </Badge>
        </div>
        <Progress :model-value="taskView.progress ?? 0" class="h-1.5" />
        <p class="text-[11px] text-muted-foreground">{{ taskView.stage || '排队中' }}</p>
      </div>

      <div
        v-if="lastWarnings.length > 0"
        class="rounded-md border border-amber-300/60 bg-amber-50/60 p-2.5"
      >
        <p class="mb-1 text-[11px] font-medium text-amber-700">提交回执</p>
        <ul class="space-y-1 text-[11px] leading-relaxed text-amber-800">
          <li v-for="(w, i) in lastWarnings" :key="i">{{ w }}</li>
        </ul>
      </div>
    </PageSection>

    <!-- 右栏：留痕 + 算量台账 -->
    <div class="flex min-h-0 flex-col gap-3">
      <PageSection class="flex min-h-0 flex-1 flex-col">
        <div class="mb-2 flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-2">
            <Ruler class="size-4 text-muted-foreground" />
            <h2 class="text-sm font-semibold">裁剪留痕（三列同屏）</h2>
            <span v-if="clips.length > 0" class="text-xs text-muted-foreground">
              合计：裁剪前 {{ fmt(clipsTotal.before, 2) }} − 裁掉 {{ fmt(clipsTotal.clip, 2) }}
              = {{ fmt(clipsTotal.after, 2) }} m³
            </span>
          </div>
          <Button variant="ghost" size="sm" :disabled="loading" @click="refreshClips">
            <RefreshCw class="mr-1 size-3.5" :class="loading ? 'animate-spin' : ''" />
            刷新
          </Button>
        </div>

        <p
          v-if="pageError"
          class="mb-2 rounded-md border border-destructive/40 bg-destructive/5 p-2 text-xs text-destructive"
        >
          {{ pageError.message }}<span v-if="pageError.code > 0">（错误码 {{ pageError.code }}）</span>
          <Button
            v-if="suggestedOverlaps.length > 0"
            variant="outline"
            size="sm"
            class="ml-2"
            @click="applySuggested"
          >
            填入这 {{ suggestedOverlaps.length }} 条交叠实体
          </Button>
        </p>

        <div v-if="clips.length === 0" class="flex flex-1 items-center justify-center">
          <EmptyState
            title="还没有裁剪留痕"
            description="在左侧选目标实体与交叠实体，点「执行裁剪并计量」。不选交叠实体也可以先提交一次，系统会把相交的巷道列出来。"
          />
        </div>

        <div v-else class="min-h-0 flex-1 overflow-auto">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead class="w-[52px]">序</TableHead>
                <TableHead>交叠实体</TableHead>
                <TableHead class="w-[110px] text-right">裁剪前 (m³)</TableHead>
                <TableHead class="w-[110px] text-right">裁剪量 (m³)</TableHead>
                <TableHead class="w-[110px] text-right">裁剪后 (m³)</TableHead>
                <TableHead class="w-[70px]">闭合</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="c in clips" :key="c.id">
                <TableCell class="font-mono text-xs">{{ c.seq }}</TableCell>
                <TableCell class="text-xs">
                  <span class="block truncate">{{ c.overlapCode || '（已删除）' }}</span>
                  <span v-if="c.overlapSolidId" class="block text-[10px] text-muted-foreground">
                    solid #{{ c.overlapSolidId }}
                  </span>
                </TableCell>
                <TableCell class="text-right font-mono text-xs">{{ fmt(c.volumeBefore) }}</TableCell>
                <TableCell class="text-right font-mono text-xs text-amber-600">−{{ fmt(c.clipVolume) }}</TableCell>
                <TableCell class="text-right font-mono text-xs font-medium">{{ fmt(c.volumeAfter) }}</TableCell>
                <TableCell class="text-xs">
                  <span v-if="rowClosure(c) === 'ok'" class="text-emerald-600">闭合</span>
                  <span v-else-if="rowClosure(c) === 'bad'" class="text-destructive">不闭合</span>
                  <span v-else class="text-muted-foreground">—</span>
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
      </PageSection>

      <PageSection class="flex max-h-[42%] min-h-0 flex-col">
        <div class="mb-2 flex items-center justify-between">
          <div class="flex items-center gap-2">
            <ListChecks class="size-4 text-muted-foreground" />
            <h2 class="text-sm font-semibold">验收工程量</h2>
            <span class="text-xs text-muted-foreground">共 {{ quantityTotal }} 行</span>
          </div>
          <Button variant="ghost" size="sm" :disabled="loading" @click="refreshQuantities">
            <RefreshCw class="mr-1 size-3.5" :class="loading ? 'animate-spin' : ''" />
            刷新
          </Button>
        </div>

        <div v-if="quantities.length === 0" class="flex flex-1 items-center justify-center">
          <EmptyState title="还没有计量记录" description="裁剪完成后会按实体与期次写入验收工程量。" />
        </div>

        <div v-else class="min-h-0 flex-1 overflow-auto">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead class="w-[90px]">期次</TableHead>
                <TableHead>实体</TableHead>
                <TableHead class="w-[100px] text-right">计量体积</TableHead>
                <TableHead class="w-[110px] text-right">裁剪前 / 裁掉</TableHead>
                <TableHead class="w-[80px]">已裁剪</TableHead>
                <TableHead class="w-[100px]">口径</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="q in quantities" :key="q.id">
                <TableCell class="font-mono text-xs">{{ q.period }}</TableCell>
                <TableCell class="text-xs">
                  <span class="block truncate">{{ q.solidCode || '—' }}</span>
                  <span class="block truncate text-[10px] text-muted-foreground">
                    {{ q.tunnelName || (q.tunnelId ? `tunnel #${q.tunnelId}` : '未关联巷道') }}
                  </span>
                </TableCell>
                <TableCell class="text-right font-mono text-xs font-medium">{{ fmt(q.volume) }}</TableCell>
                <TableCell class="text-right font-mono text-[11px] text-muted-foreground">
                  {{ fmt(q.volumeBefore, 2) }} / {{ fmt(q.clipVolume, 2) }}
                </TableCell>
                <TableCell>
                  <Badge :variant="q.isClipped ? 'default' : 'secondary'">
                    {{ q.isClipped ? '已裁剪' : '未裁剪' }}
                  </Badge>
                </TableCell>
                <TableCell class="text-[11px] text-muted-foreground">{{ q.method }}</TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
      </PageSection>
    </div>
  </div>
</template>
