<script setup lang="ts">
/**
 * 巷道实体生成（PG-62 / API-142 蒙皮构体 + ALG-22 交叉巷道布尔并集）
 *
 * 这一页解决的是"断面录完了，怎么变成能算量的实体"：
 *   ① 左栏选巷道（导线）与参数，提交异步构体；
 *   ② 右栏看实体台账——体积、合并不合并的差额、面数、校验状态；
 *   ③ 选中一行看合并留痕（谁跟谁合并、交叠多少、来源实体）。
 *
 * 三条不能让步的口径：
 *   - **体积三列同屏**：合并前之和 / 合并后 / 虚增量。只给一个"体积 96.7"
 *     没人信，必须让他看到"不合并会多算 6.5 m³（6.7%）"——这才是 BR-30 存在的理由。
 *   - **出口检查没做就明说**。M5-4 只落蒙皮与合并，exitCheckPassed 恒为 false。
 *     页面上必须写清"出口确认完成前禁止计量"，不能让用户以为实体已经能出量了。
 *   - **构体是异步的**，提交后轮询任务。不在前端假装"点一下就出结果"——
 *     SFCGAL 布尔在万面级是秒级到十秒级，同步等只会让页面像卡死。
 */
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import {
  Boxes,
  CircleCheck,
  CircleSlash,
  Layers,
  Play,
  RefreshCw,
  TriangleAlert,
} from 'lucide-vue-next'
import {
  Badge,
  Button,
  EmptyState,
  Input,
  PageSection,
  Progress,
  Switch,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  toast,
} from '@mo/components'
import { buildSolidsApi, listSolidsApi, listTraversesApi } from '../api/survey'
import type { BuildSolidStart, SolidView, TraverseView } from '../api/survey'
import { getTaskApi, type TaskView } from '../api/task'
import { useMine } from '../composables/useMine'
import { presentError, type PresentedError } from '../lib/apiError'

const { mineId, ensureMine } = useMine()

const form = reactive({
  traverseIds: [] as number[],
  /** 0 = 取各断面最大点数（后端语义：<=0 自动）。 */
  resampleCount: 24,
  mergeCrossing: true,
  checkExits: false,
})

const traverses = ref<TraverseView[]>([])
const solids = ref<SolidView[]>([])
const selectedId = ref<number | null>(null)
const loading = ref(false)
const submitting = ref(false)
const pageError = ref<PresentedError | null>(null)
const taskView = ref<TaskView | null>(null)
const startInfo = ref<BuildSolidStart | null>(null)

const selected = computed(() => solids.value.find((s) => s.id === selectedId.value) ?? null)

/** 只有断面够 3 个的导线才能构体（BR-33），选之前就标出来，别等提交才报错。 */
const usableTraverses = computed(() => traverses.value.filter((t) => t.sectionCount >= 3))
const blockedTraverses = computed(() => traverses.value.filter((t) => t.sectionCount < 3))

const canSubmit = computed(
  () => form.traverseIds.length > 0 && !submitting.value && !!mineId.value,
)

const taskActive = computed(() => {
  const s = taskView.value?.status
  return s === 'queued' || s === 'running'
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
    const [tvs, list] = await Promise.all([
      listTraversesApi(mineId.value!),
      listSolidsApi(mineId.value!, { limit: 50 }),
    ])
    traverses.value = tvs
    solids.value = list.items
    // 默认勾上第一条能构体的巷道：这一页进来十有八九就是要建它
    if (form.traverseIds.length === 0 && usableTraverses.value[0]) {
      form.traverseIds = [usableTraverses.value[0].id]
    }
    if (selectedId.value === null && solids.value[0]) selectedId.value = solids.value[0].id
  } catch (e) {
    pageError.value = presentError(e, '读取巷道与实体列表失败')
  } finally {
    loading.value = false
  }
}

async function refreshSolids() {
  if (!mineId.value) return
  const list = await listSolidsApi(mineId.value, { limit: 50 })
  solids.value = list.items
  if (selectedId.value === null && solids.value[0]) selectedId.value = solids.value[0].id
  // 合并会把两条实体换成一条新的：原来选中的 id 已经软删，
  // 不重新挑一条会让右侧详情永远显示"请先选择"。
  if (selectedId.value !== null && !solids.value.some((s) => s.id === selectedId.value)) {
    selectedId.value = solids.value[0]?.id ?? null
  }
}

async function submit() {
  if (!mineId.value || !canSubmit.value) return
  submitting.value = true
  pageError.value = null
  taskView.value = null
  startInfo.value = null
  try {
    const res = await buildSolidsApi(mineId.value, {
      traverseIds: form.traverseIds,
      resampleCount: form.resampleCount,
      mergeCrossing: form.mergeCrossing,
      checkExits: form.checkExits,
    })
    startInfo.value = res
    if (res.skipped.length > 0) {
      toast({
        title: `${res.skipped.length} 条巷道被跳过`,
        description: res.skipped.map((s) => `${s.traverseCode || '#' + s.traverseId}：${s.reason}`).join('；'),
        variant: 'error',
      })
    }
    pollTask(res.taskId)
  } catch (e) {
    pageError.value = presentError(e, '提交构体任务失败')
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
        await refreshSolids()
        toast({ title: '巷道实体已生成', description: '右侧台账可查看体积与合并留痕' })
      } else if (t.status === 'failed' || t.status === 'dead') {
        stopPoll()
        pageError.value = { message: t.errorMessage || '构体任务失败', code: t.errorCode ?? -1 }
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

function toggleTraverse(id: number) {
  const i = form.traverseIds.indexOf(id)
  if (i >= 0) form.traverseIds.splice(i, 1)
  else form.traverseIds.push(id)
}

function fmt(v: number | null | undefined, digits = 3): string {
  if (v === null || v === undefined || !Number.isFinite(v)) return '—'
  return v.toFixed(digits)
}

/** 虚增占比。有这个小数字，用户才知道合并到底值不值。 */
function virtualRatio(s: SolidView): string {
  if (!s.virtualVolume || !s.volumeBeforeMerge || s.volumeBeforeMerge <= 0) return ''
  return `${((s.virtualVolume / s.volumeBeforeMerge) * 100).toFixed(2)}%`
}

const STATUS_LABEL: Record<string, string> = {
  building: '生成中',
  ready: '已就绪',
  invalid: '不可用',
}

const STATUS_VARIANT: Record<string, 'default' | 'secondary' | 'destructive'> = {
  building: 'secondary',
  ready: 'default',
  invalid: 'destructive',
}

onMounted(loadBase)
onBeforeUnmount(stopPoll)
</script>

<template>
  <div class="grid h-full grid-cols-1 gap-3 lg:grid-cols-[340px_1fr]">
    <!-- 左栏：构体参数 -->
    <PageSection class="flex min-h-0 flex-col gap-3 overflow-y-auto">
      <div class="flex items-center gap-2">
        <Layers class="size-4 text-muted-foreground" />
        <h2 class="text-sm font-semibold">构体参数</h2>
      </div>

      <div class="space-y-1.5">
        <p class="text-xs font-medium text-muted-foreground">
          选择巷道（可多选，交集部分会被布尔并集合并）
        </p>
        <div v-if="usableTraverses.length === 0" class="rounded-md border border-dashed p-3 text-xs text-muted-foreground">
          没有可构体的巷道。每条巷道至少需要 3 个断面（BR-33），请先到「测量数据导入」录断面。
        </div>
        <button
          v-for="t in usableTraverses"
          :key="t.id"
          type="button"
          class="flex w-full items-center justify-between gap-2 rounded-md border px-2.5 py-2 text-left text-xs transition hover:bg-accent"
          :class="form.traverseIds.includes(t.id) ? 'border-primary bg-primary/5' : ''"
          @click="toggleTraverse(t.id)"
        >
          <span class="min-w-0">
            <span class="block truncate font-medium">{{ t.code }}</span>
            <span class="block truncate text-muted-foreground">{{ t.tunnelName }}</span>
          </span>
          <span class="shrink-0 text-muted-foreground">{{ t.sectionCount }} 段</span>
        </button>
        <p v-if="blockedTraverses.length > 0" class="text-[11px] leading-relaxed text-muted-foreground">
          另有 {{ blockedTraverses.length }} 条巷道断面不足 3 段，无法构体：
          {{ blockedTraverses.map((t) => t.code).join('、') }}
        </p>
      </div>

      <div class="space-y-1.5">
        <label class="text-xs font-medium text-muted-foreground" for="resample">每断面点数</label>
        <Input
          id="resample"
          v-model="form.resampleCount"
          type="text"
          inputmode="numeric"
          class="h-8"
        />
        <p class="text-[11px] leading-relaxed text-muted-foreground">
          相邻断面点数必须一致才能连面（否则会把第 24 点连到第 29 点，实体扭转）。
          24 是默认值；断面顶点很密时可提到 48。留 0 表示取各断面最大点数。
        </p>
      </div>

      <div class="space-y-2">
        <label class="flex items-start gap-2 text-xs">
          <Switch v-model="form.mergeCrossing" />
          <span>
            <span class="font-medium">合并交叉巷道</span>
            <span class="block text-[11px] leading-relaxed text-muted-foreground">
              相交的巷道做布尔并集，交叠体积只算一次（BR-30）。关掉会让验收量系统性偏大。
            </span>
          </span>
        </label>
        <label class="flex items-start gap-2 text-xs">
          <Switch v-model="form.checkExits" />
          <span>
            <span class="font-medium">出口检查</span>
            <span class="block text-[11px] leading-relaxed text-amber-600">
              本批尚未实现（E07 / ALG-23）。勾选只会返回提示，实体照常生成但不可进入计量。
            </span>
          </span>
        </label>
      </div>

      <Button class="w-full" :disabled="!canSubmit" @click="submit">
        <Play class="mr-1.5 size-4" />
        {{ submitting ? '提交中…' : '生成巷道实体' }}
      </Button>

      <div v-if="taskView" class="space-y-1.5 rounded-md border p-2.5">
        <div class="flex items-center justify-between text-xs">
          <span class="font-medium">构体任务 #{{ taskView.id }}</span>
          <Badge :variant="taskActive ? 'secondary' : taskView.status === 'succeeded' ? 'default' : 'destructive'">
            {{ taskActive ? '进行中' : taskView.status === 'succeeded' ? '已完成' : '失败' }}
          </Badge>
        </div>
        <Progress :model-value="taskView.progress ?? 0" class="h-1.5" />
        <p class="text-[11px] text-muted-foreground">{{ taskView.stage || '排队中' }}</p>
      </div>

      <div v-if="startInfo && startInfo.warnings.length > 0" class="rounded-md border border-amber-300/60 bg-amber-50/60 p-2.5">
        <p class="mb-1 flex items-center gap-1 text-[11px] font-medium text-amber-700">
          <TriangleAlert class="size-3.5" /> 提交回执
        </p>
        <ul class="space-y-1 text-[11px] leading-relaxed text-amber-800">
          <li v-for="(w, i) in startInfo.warnings" :key="i">{{ w }}</li>
        </ul>
      </div>
    </PageSection>

    <!-- 右栏：实体台账 + 详情 -->
    <div class="flex min-h-0 flex-col gap-3">
      <PageSection class="flex min-h-0 flex-1 flex-col">
        <div class="mb-2 flex items-center justify-between">
          <div class="flex items-center gap-2">
            <Boxes class="size-4 text-muted-foreground" />
            <h2 class="text-sm font-semibold">实体台账</h2>
            <span class="text-xs text-muted-foreground">共 {{ solids.length }} 条</span>
          </div>
          <Button variant="ghost" size="sm" :disabled="loading" @click="refreshSolids">
            <RefreshCw class="mr-1 size-3.5" :class="loading ? 'animate-spin' : ''" />
            刷新
          </Button>
        </div>

        <p v-if="pageError" class="mb-2 rounded-md border border-destructive/40 bg-destructive/5 p-2 text-xs text-destructive">
          {{ pageError.message }}<span v-if="pageError.code > 0">（错误码 {{ pageError.code }}）</span>
        </p>

        <div v-if="solids.length === 0" class="flex flex-1 items-center justify-center">
          <EmptyState
            title="还没有巷道实体"
            description="在左侧选一条断面齐全的巷道，点「生成巷道实体」。构体会把断面沿中线连成闭合实体并算出体积。"
          />
        </div>

        <div v-else class="min-h-0 flex-1 overflow-auto">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead class="w-[130px]">编号</TableHead>
                <TableHead>巷道</TableHead>
                <TableHead class="w-[110px] text-right">合并前 (m³)</TableHead>
                <TableHead class="w-[110px] text-right">体积 (m³)</TableHead>
                <TableHead class="w-[120px] text-right">虚增量</TableHead>
                <TableHead class="w-[80px] text-right">面数</TableHead>
                <TableHead class="w-[90px]">状态</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow
                v-for="s in solids"
                :key="s.id"
                class="cursor-pointer"
                :class="s.id === selectedId ? 'bg-accent' : ''"
                @click="selectedId = s.id"
              >
                <TableCell class="font-mono text-xs">{{ s.code }}</TableCell>
                <TableCell class="text-xs">
                  <span class="block truncate">{{ s.tunnelName || '—' }}</span>
                  <span class="block truncate text-muted-foreground">{{ s.traverseCode }}</span>
                </TableCell>
                <TableCell class="text-right font-mono text-xs">{{ fmt(s.volumeBeforeMerge) }}</TableCell>
                <TableCell class="text-right font-mono text-xs font-medium">{{ fmt(s.volume) }}</TableCell>
                <TableCell class="text-right text-xs">
                  <span v-if="s.virtualVolume !== null && s.virtualVolume > 0" class="text-amber-600">
                    −{{ fmt(s.virtualVolume) }}<span class="text-[10px]">（{{ virtualRatio(s) }}）</span>
                  </span>
                  <span v-else class="text-muted-foreground">—</span>
                </TableCell>
                <TableCell class="text-right font-mono text-xs">{{ s.faceCount.toLocaleString() }}</TableCell>
                <TableCell>
                  <Badge :variant="STATUS_VARIANT[s.status] ?? 'secondary'">
                    {{ STATUS_LABEL[s.status] ?? s.status }}
                  </Badge>
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
      </PageSection>

      <!-- 详情 -->
      <PageSection v-if="selected" class="shrink-0">
        <div class="grid grid-cols-1 gap-3 text-xs md:grid-cols-3">
          <div class="space-y-1">
            <p class="font-medium">校验状态</p>
            <p class="flex items-center gap-1.5" :class="selected.isClosed ? 'text-emerald-600' : 'text-destructive'">
              <CircleCheck v-if="selected.isClosed" class="size-3.5" />
              <CircleSlash v-else class="size-3.5" />
              {{ selected.isClosed ? '闭合流形（每条边恰好被 2 个面引用）' : '不闭合，禁止计量' }}
            </p>
            <p class="flex items-center gap-1.5" :class="selected.isSelfIntersect ? 'text-destructive' : 'text-muted-foreground'">
              {{ selected.isSelfIntersect ? '检出实体自交（70003）' : '未检出实体自交' }}
            </p>
            <p class="flex items-start gap-1.5 text-amber-600">
              <TriangleAlert class="mt-0.5 size-3.5 shrink-0" />
              <span>
                {{ selected.exitCheckPassed ? '出口检查已通过' : '出口检查未通过（本批未实现）：确认出口前禁止进入岔口裁剪与计量' }}
              </span>
            </p>
          </div>

          <div class="space-y-1">
            <p class="font-medium">几何量</p>
            <p class="text-muted-foreground">顶点 {{ selected.vertexCount.toLocaleString() }} · 面 {{ selected.faceCount.toLocaleString() }}</p>
            <p class="text-muted-foreground">合并前 {{ fmt(selected.volumeBeforeMerge) }} m³ → 合并后 {{ fmt(selected.volume) }} m³</p>
            <p v-if="selected.virtualVolume" class="text-amber-600">
              虚增 {{ fmt(selected.virtualVolume) }} m³（{{ virtualRatio(selected) }}）：不合并就会多算这么多
            </p>
            <p class="text-muted-foreground">
              关联巷道 {{ selected.mergedTraverseIds.length }} 条
              <span v-if="selected.mergedTraverseIds.length >= 2">（已布尔并集）</span>
            </p>
          </div>

          <div class="space-y-1">
            <p class="font-medium">留痕</p>
            <pre class="max-h-28 overflow-auto rounded bg-muted/50 p-2 text-[10px] leading-relaxed">{{
              selected.mergeRecord ? JSON.stringify(selected.mergeRecord, null, 1) : '（无合并记录）'
            }}</pre>
            <p v-if="selected.validatedAt" class="text-muted-foreground">校验于 {{ selected.validatedAt }}</p>
          </div>
        </div>
      </PageSection>
    </div>
  </div>
</template>
