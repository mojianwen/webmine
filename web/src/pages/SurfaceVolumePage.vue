<script setup lang="ts">
/**
 * 体积计算（PG-53 / API-131 三角网法、API-132 格网法、API-133 结果详情）
 *
 * 这一页要回答的是"两期地形之间挖填了多少方"，所以三件事必须写在界面上：
 *   ① **上期=新曲面、下期=旧曲面**。反了会让挖方变填方，数字依然"看着正常"；
 *   ② **净方量 = 挖方 − 填方**（正值为净出方）。这个口径以 `srf_volume_result.net_volume`
 *      的数据库生成列为准——设计文档 ALG-18 正文写的是 fill−clip，与生成列相反，
 *      前端标注清楚，避免两个人拿同一份结果表明相反；
 *   ③ 分层报量只支持格网法。三角网法是逐三角积分，没有"格"可分。
 *
 * 提交后是异步任务（202），受理阶段后端就拦掉了"DTM 未就绪/两期不重叠"，
 * 所以这里的进度条只在真正开算之后才动。
 */
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { Calculator, RefreshCw, Trash2, TriangleAlert } from 'lucide-vue-next'
import { DialogRoot } from 'reka-ui'
import {
  Badge,
  Button,
  DialogContent,
  DialogDescription,
  DialogTitle,
  EmptyState,
  Input,
  PageSection,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  toast,
} from '@mo/components'
import {
  createVolumeApi,
  deleteVolumeApi,
  getVolumeApi,
  listDtmsApi,
  listVolumesApi,
  type DtmView,
  type VolumeListItem,
  type VolumeMethod,
  type VolumeView,
} from '../api/surface'
import { getTaskApi, type TaskView } from '../api/task'
import { useMine } from '../composables/useMine'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import { checkLayerDsl, fmtArea, fmtDecimal, fmtVolume, numOf, VOLUME_METHOD_LABEL } from '../lib/surface'
import { isActive, statusMeta } from '../lib/task'
import { hasPermission } from '../stores/session'

const { mineId, error: mineError, ensureMine } = useMine()
const route = useRoute()

const canRun = hasPermission('surface:volume:run')
const canDelete = hasPermission('surface:volume:delete')

const dtms = ref<DtmView[]>([])
const history = ref<VolumeListItem[]>([])
const loading = ref(false)
const pageError = ref<PresentedError | null>(null)

const form = ref({
  upperDtmId: 0,
  lowerDtmId: 0,
  method: 'tin' as VolumeMethod,
  code: '',
  gridSpacing: 1,
  minThickness: 0.05,
  layerDsl: '',
})

const submitting = ref(false)
/** 提交后、首次轮询返回前的占位态：不伪造 TaskView，避免模板读到 undefined 字段 */
const submittedTaskId = ref<number | null>(null)
const taskView = ref<TaskView | null>(null)
const volume = ref<VolumeView | null>(null)
const pendingDelete = ref<VolumeListItem | null>(null)
const deleting = ref(false)

/** 进度区统一读这里：有完整任务就用它，否则显示"已提交等待调度"。 */
const taskInfo = computed(() => {
  if (taskView.value) {
    return {
      status: taskView.value.status,
      progress: taskView.value.progress ?? 0,
      stage: taskView.value.stage || '执行中',
    }
  }
  if (submittedTaskId.value) {
    return { status: 'queued', progress: 0, stage: '已提交，等待调度' }
  }
  return null
})

/** 只有 ready 的 DTM 能参与算量（构建中/失败的上期下期算出来必然没有意义）。 */
const readyDtms = computed(() => dtms.value.filter((d) => d.status === 'ready'))

const layerCheck = computed(() => (form.value.layerDsl.trim() ? checkLayerDsl(form.value.layerDsl) : null))

/** 提交前自检：这里拦一条，用户就少等一次 30 秒的任务失败。 */
const readyIssue = computed<string | null>(() => {
  if (readyDtms.value.length < 2) return '至少需要两期可用的 DTM 才能计算体积'
  if (!form.value.upperDtmId) return '请选择上期 DTM（较新的一期地表）'
  if (!form.value.lowerDtmId) return '请选择下期 DTM（较旧的一期地表）'
  if (form.value.upperDtmId === form.value.lowerDtmId) return '上期与下期不能是同一期 DTM（自己做差恒为 0）'
  if (form.value.method === 'grid') {
    if (!(form.value.gridSpacing >= 0.1 && form.value.gridSpacing <= 10)) return '格距必须在 0.1~10 米之间'
    if (form.value.minThickness < 0 || form.value.minThickness > 10) return '最小厚度应在 0~10 米之间'
  }
  if (layerCheck.value?.error) return `分层表达式预检未通过：${layerCheck.value.error}`
  if (form.value.code.trim() && !/^[A-Za-z0-9_\-.]+$/.test(form.value.code.trim())) {
    return '结果编号只允许字母、数字、下划线、连字符与点'
  }
  return null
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
    const [dtmRows, volRows] = await Promise.all([listDtmsApi(mineId.value!), listVolumesApi(mineId.value!, { limit: 30 })])
    dtms.value = dtmRows
    history.value = volRows
    // 默认挑两期最新的（列表按创建时间倒序由后端保证），省掉两次点击
    const ready = dtmRows.filter((d) => d.status === 'ready')
    if (!form.value.upperDtmId && ready[0]) form.value.upperDtmId = ready[0].id
    if (!form.value.lowerDtmId && ready[1]) form.value.lowerDtmId = ready[1].id
  } catch (e) {
    pageError.value = presentError(e, '读取 DTM / 体积结果失败')
  } finally {
    loading.value = false
  }
}

async function submit() {
  if (!mineId.value || readyIssue.value) return
  submitting.value = true
  pageError.value = null
  submittedTaskId.value = null
  taskView.value = null
  volume.value = null
  try {
    const res = await createVolumeApi(mineId.value, form.value.method, {
      upperDtmId: form.value.upperDtmId,
      lowerDtmId: form.value.lowerDtmId,
      code: form.value.code.trim() || undefined,
      // tin 法不接受格距/最小厚度/分层，多传会被后端当错误拦下
      gridSpacing: form.value.method === 'grid' ? form.value.gridSpacing : undefined,
      minThickness: form.value.method === 'grid' ? form.value.minThickness : undefined,
      layerDsl: form.value.method === 'grid' ? form.value.layerDsl.trim() || undefined : undefined,
    })
    // 同步装配（集成测试/降级）直接给 volumeId
    if (res.volumeId) {
      await loadVolume(res.volumeId)
      await refreshHistory()
      return
    }
    submittedTaskId.value = res.taskId
    pollTask(res.taskId, res.code)
  } catch (e) {
    pageError.value = presentError(e, '提交体积计算失败')
  } finally {
    submitting.value = false
  }
}

/** 1.5 s 轮询：算量典型 300~400 ms，但两期大网可能几秒，间隔再短就是刷接口。 */
function pollTask(taskId: number, code: string) {
  stopPoll()
  const tick = async () => {
    if (!mineId.value) return
    try {
      const t = await getTaskApi(mineId.value, taskId)
      taskView.value = t
      if (!isActive(t.status)) {
        stopPoll()
        if (t.status === 'succeeded') {
          await loadResultFromTask(t, code)
          await refreshHistory()
        } else if (t.status === 'failed' || t.status === 'dead') {
          pageError.value = {
            message: t.errorMessage || '体积计算任务失败',
            code: t.errorCode ?? -1,
          }
        }
      }
    } catch (e) {
      stopPoll()
      pageError.value = presentError(e, '查询任务进度失败')
    }
  }
  void tick()
  pollTimer = window.setInterval(tick, 1500)
}

/**
 * 任务成功后定位结果 id。
 *
 * 优先用 resultRef.id（后端 TaskView 的 resultRef 结构是 kind/id/table/url）；
 * 拿不到时按 code 在历史列表里找——这是兜底，不是主路径：同一 code 同矿山唯一，
 * 所以匹配不会串到别人的结果上。
 */
async function loadResultFromTask(t: TaskView, code: string) {
  const ref = t.resultRef as { id?: number } | null | undefined
  let id = typeof ref?.id === 'number' && ref.id > 0 ? ref.id : 0
  if (!id && mineId.value) {
    const list = await listVolumesApi(mineId.value, { limit: 30 })
    id = list.find((v) => v.code === code)?.id ?? 0
  }
  if (id) {
    await loadVolume(id)
  } else {
    pageError.value = { message: '任务已完成，但未能定位到结果记录，请刷新历史列表查看', code: -1 }
  }
}

async function loadVolume(id: number) {
  if (!mineId.value) return
  try {
    volume.value = await getVolumeApi(mineId.value, id)
  } catch (e) {
    pageError.value = presentError(e, '读取体积结果失败')
  }
}

async function refreshHistory() {
  if (!mineId.value) return
  try {
    history.value = await listVolumesApi(mineId.value, { limit: 30 })
  } catch {
    /* 历史列表非关键路径，失败不打断主流程 */
  }
}

async function confirmDelete() {
  const row = pendingDelete.value
  if (!row || !mineId.value) return
  deleting.value = true
  try {
    await deleteVolumeApi(mineId.value, row.id)
    toast({ title: `已删除 ${row.code}`, variant: 'success' })
    pendingDelete.value = null
    if (volume.value?.id === row.id) volume.value = null
    await refreshHistory()
  } catch (e) {
    toast({ title: '删除失败', description: toastText(e, '删除失败'), variant: 'error' })
  } finally {
    deleting.value = false
  }
}

function openHistory(row: VolumeListItem) {
  void loadVolume(row.id)
}

function dtmLabel(id: number): string {
  const d = dtms.value.find((x) => x.id === id)
  return d ? `${d.code}（v${d.versionNo}）` : `#${id}`
}

onMounted(async () => {
  applyQuery()
  await loadBase()
})
onBeforeUnmount(stopPoll)

/**
 * 承接「分层报量配置」页带过来的参数（?method=grid&layerDsl=...）。
 *
 * 只接受白名单值：query 是用户可改的，直接塞进 method 会让后端收到一个
 * 非 tin/grid 的方法名；DSL 长度也在这里先挡一道，避免把超长串打进请求体。
 */
function applyQuery() {
  const q = route.query
  if (q.method === 'grid' || q.method === 'tin') {
    form.value.method = q.method
  }
  const dsl = typeof q.layerDsl === 'string' ? q.layerDsl : ''
  if (dsl && dsl.length <= 255) {
    form.value.layerDsl = dsl
    // 分层只对格网法有效，带上 DSL 就强制切到 grid，避免用户以为 tin 会分层
    form.value.method = 'grid'
  }
}
</script>

<template>
  <div class="flex min-h-0 flex-col gap-3 lg:h-full">
    <div v-if="mineError" class="shrink-0 rounded-lg border border-amber-500/40 bg-amber-500/10 p-4 text-sm">
      <TriangleAlert class="mr-1 inline size-4" />{{ mineError.message }}
    </div>

    <PageSection
      bare
      title="体积计算"
      description="两期 DTM 之间的挖填方量。上期为较新地表、下期为较旧地表，净方量 = 挖方 − 填方。"
      class="flex min-h-0 flex-1 flex-col overflow-hidden"
    >
      <template #icon><Calculator class="size-5 text-primary" /></template>
      <template #actions>
        <Button variant="outline" size="sm" :disabled="loading" @click="loadBase">
          <RefreshCw class="mr-1 size-3.5" :class="{ 'animate-spin': loading }" />刷新
        </Button>
      </template>

      <div v-if="pageError" class="m-4 shrink-0 rounded-lg border border-red-500/40 bg-red-500/10 p-3 text-sm">
        {{ pageError.message }}
      </div>

      <EmptyState
        v-if="!loading && readyDtms.length < 2"
        title="可用的 DTM 不足两期"
        description="体积计算需要两期已就绪的地形。请先在「DTM 生成向导」里用点集构建地形，等状态变为可用后再回来计算。"
      />

      <div v-else class="min-h-0 flex-1 space-y-4 overflow-y-auto p-4">
        <div class="rounded-lg border border-border p-3">
          <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <label class="block text-xs">
              <span class="text-muted-foreground">上期 DTM（新地表）</span>
              <select
                v-model.number="form.upperDtmId"
                class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
              >
                <option :value="0">请选择</option>
                <option v-for="d in readyDtms" :key="d.id" :value="d.id">
                  {{ d.code }}（v{{ d.versionNo }}，{{ d.pointCount }} 点）
                </option>
              </select>
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">下期 DTM（旧地表）</span>
              <select
                v-model.number="form.lowerDtmId"
                class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
              >
                <option :value="0">请选择</option>
                <option v-for="d in readyDtms" :key="d.id" :value="d.id">
                  {{ d.code }}（v{{ d.versionNo }}，{{ d.pointCount }} 点）
                </option>
              </select>
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">计算方法</span>
              <select
                v-model="form.method"
                class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
              >
                <option value="tin">三角网法（逐三角积分）</option>
                <option value="grid">格网法（按格柱积分，可分层）</option>
              </select>
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">结果编号（可留空自动生成）</span>
              <Input v-model="form.code" class="mt-1 h-8 text-xs" placeholder="如 NP-VOL-2026-01" />
            </label>
          </div>

          <div v-if="form.method === 'grid'" class="mt-3 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <label class="block text-xs">
              <span class="text-muted-foreground">格距（m，0.1~10）</span>
              <Input v-model.number="form.gridSpacing" type="number" step="0.1" class="mt-1 h-8 text-xs" />
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">最小厚度（m，0~10）</span>
              <Input v-model.number="form.minThickness" type="number" step="0.01" class="mt-1 h-8 text-xs" />
            </label>
            <label class="block text-xs sm:col-span-2">
              <span class="text-muted-foreground">
                分层表达式（可选，仅格网法）
                <RouterLink to="/surface/volume/layers" class="ml-1 text-primary hover:underline">去配置</RouterLink>
              </span>
              <Input
                v-model="form.layerDsl"
                class="mt-1 h-8 font-mono text-xs"
                placeholder="1100 20 1200 ; sum(net_volume)"
              />
            </label>
          </div>

          <div class="mt-3 flex flex-wrap items-center gap-3">
            <Button v-if="canRun" size="sm" :disabled="submitting || !!readyIssue" @click="submit">
              <Calculator class="mr-1 size-3.5" />{{ submitting ? '提交中…' : '开始计算' }}
            </Button>
            <span v-if="readyIssue" class="text-[11px] text-amber-600">{{ readyIssue }}</span>
            <span v-else-if="layerCheck?.spec" class="text-[11px] text-muted-foreground">
              分层预检通过：{{ layerCheck.spec.levels.length - 1 }} 层，{{ layerCheck.spec.levels[0] }} ~
              {{ layerCheck.spec.levels[layerCheck.spec.levels.length - 1] }} m（最终以后端解析为准）
            </span>
          </div>
        </div>

        <div v-if="taskInfo && !volume" class="rounded-lg border border-border p-3 text-xs">
          <div class="flex items-center gap-2">
            <Badge :variant="taskInfo.status === 'running' ? 'secondary' : 'outline'">
              {{ statusMeta(taskInfo.status).label }}
            </Badge>
            <span class="text-muted-foreground">{{ taskInfo.stage }}</span>
            <span class="ml-auto tabular-nums">{{ taskInfo.progress }}%</span>
          </div>
          <div class="mt-2 h-1.5 overflow-hidden rounded-full bg-muted">
            <div class="h-full bg-primary transition-all" :style="{ width: `${taskInfo.progress}%` }" />
          </div>
        </div>

        <div v-if="volume" class="rounded-lg border border-border p-4">
          <div class="mb-3 flex flex-wrap items-center gap-2">
            <span class="text-sm font-medium">{{ volume.code }}</span>
            <Badge variant="outline">{{ VOLUME_METHOD_LABEL[volume.method] ?? volume.method }}</Badge>
            <Badge v-if="!volume.isValid" variant="destructive">已失效</Badge>
            <span class="text-xs text-muted-foreground">
              上期 {{ dtmLabel(volume.upperDtmId) }} · 下期 {{ dtmLabel(volume.lowerDtmId) }}
            </span>
          </div>

          <p v-if="!volume.isValid && volume.invalidReason" class="mb-3 rounded border border-amber-500/40 bg-amber-500/10 p-2 text-xs">
            {{ volume.invalidReason }}
          </p>

          <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <div class="rounded-md border border-border p-3">
              <div class="text-xs text-muted-foreground">挖方量</div>
              <div class="mt-1 text-lg font-medium tabular-nums">{{ fmtVolume(volume.clipVolume) }}</div>
              <div class="text-[11px] text-muted-foreground">m³</div>
            </div>
            <div class="rounded-md border border-border p-3">
              <div class="text-xs text-muted-foreground">填方量</div>
              <div class="mt-1 text-lg font-medium tabular-nums">{{ fmtVolume(volume.fillVolume) }}</div>
              <div class="text-[11px] text-muted-foreground">m³</div>
            </div>
            <div class="rounded-md border border-border p-3">
              <div class="text-xs text-muted-foreground">净方量（挖 − 填）</div>
              <div
                class="mt-1 text-lg font-medium tabular-nums"
                :class="(numOf(volume.netVolume) ?? 0) >= 0 ? 'text-red-600' : 'text-emerald-600'"
              >
                {{ fmtVolume(volume.netVolume) }}
              </div>
              <div class="text-[11px] text-muted-foreground">m³ · 正值为净出方</div>
            </div>
            <div class="rounded-md border border-border p-3">
              <div class="text-xs text-muted-foreground">计算范围面积</div>
              <div class="mt-1 text-lg font-medium tabular-nums">{{ fmtArea(volume.boundaryArea) }}</div>
              <div class="text-[11px] text-muted-foreground">{{ volume.boundarySource || '—' }}</div>
            </div>
          </div>

          <div v-if="volume.crossCheck" class="mt-3 rounded-md border border-border p-3 text-xs">
            <span class="text-muted-foreground">两法互校：</span>
            另用 {{ VOLUME_METHOD_LABEL[volume.crossCheck.method] ?? volume.crossCheck.method }} 算得净方量
            <span class="tabular-nums">{{ fmtVolume(volume.crossCheck.netVolume) }}</span> m³，差异
            <span class="tabular-nums" :class="volume.crossCheck.withinTol ? 'text-emerald-600' : 'text-amber-600'">
              {{ volume.crossCheck.diffPct.toFixed(3) }}%
            </span>
            <span v-if="!volume.crossCheck.withinTol" class="ml-1 text-amber-600">（超出容差，建议核对口径）</span>
          </div>
          <p v-else class="mt-3 text-[11px] text-muted-foreground">
            暂无两法互校结果：用另一种方法对同一对 DTM 再算一次即可自动对比。
          </p>

          <div v-if="volume.layers.length" class="mt-4">
            <div class="mb-2 flex items-center gap-2">
              <span class="text-xs font-medium">分层报量</span>
              <Badge v-if="volume.layerSumMatches" variant="outline">层内合计与总量一致</Badge>
              <Badge v-else variant="destructive">层内合计与总量不一致</Badge>
              <span v-if="volume.layerDsl" class="text-[11px] text-muted-foreground">表达式：{{ volume.layerDsl }}</span>
            </div>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead class="w-12 text-right">序</TableHead>
                  <TableHead class="text-right">自（m）</TableHead>
                  <TableHead class="text-right">至（m）</TableHead>
                  <TableHead class="text-right">挖方（m³）</TableHead>
                  <TableHead class="text-right">填方（m³）</TableHead>
                  <TableHead class="text-right">净方（m³）</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                <TableRow v-for="l in volume.layers" :key="l.seq">
                  <TableCell class="text-right text-xs tabular-nums">{{ l.seq }}</TableCell>
                  <TableCell class="text-right text-xs tabular-nums">{{ fmtDecimal(l.layerFrom) }}</TableCell>
                  <TableCell class="text-right text-xs tabular-nums">
                    {{ fmtDecimal(l.layerTo) }}<span v-if="l.isLastClosed" class="ml-1 text-[10px] text-muted-foreground">闭</span>
                  </TableCell>
                  <TableCell class="text-right text-xs tabular-nums">{{ fmtDecimal(l.clipVolume) }}</TableCell>
                  <TableCell class="text-right text-xs tabular-nums">{{ fmtDecimal(l.fillVolume) }}</TableCell>
                  <TableCell class="text-right text-xs tabular-nums">{{ fmtDecimal(l.netVolume) }}</TableCell>
                </TableRow>
              </TableBody>
            </Table>
          </div>
        </div>

        <div>
          <div class="mb-2 text-xs font-medium text-muted-foreground">最近计算结果</div>
          <EmptyState
            v-if="!history.length"
            title="还没有计算结果"
            description="填好上期与下期 DTM 后点「开始计算」，结果会出现在这里。"
          />
          <Table v-else>
            <TableHeader>
              <TableRow>
                <TableHead>编号</TableHead>
                <TableHead>方法</TableHead>
                <TableHead class="text-right">挖方（m³）</TableHead>
                <TableHead class="text-right">填方（m³）</TableHead>
                <TableHead class="text-right">净方（m³）</TableHead>
                <TableHead>状态</TableHead>
                <TableHead class="text-right">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="row in history" :key="row.id">
                <TableCell>
                  <button class="text-left text-xs font-medium hover:text-primary" @click="openHistory(row)">
                    {{ row.code }}
                  </button>
                </TableCell>
                <TableCell class="text-xs">{{ VOLUME_METHOD_LABEL[row.method] ?? row.method }}</TableCell>
                <TableCell class="text-right text-xs tabular-nums">{{ fmtVolume(row.clipVolume) }}</TableCell>
                <TableCell class="text-right text-xs tabular-nums">{{ fmtVolume(row.fillVolume) }}</TableCell>
                <TableCell class="text-right text-xs tabular-nums">{{ fmtVolume(row.netVolume) }}</TableCell>
                <TableCell>
                  <Badge :variant="row.isValid ? 'success' : 'outline'">{{ row.isValid ? '有效' : '已失效' }}</Badge>
                </TableCell>
                <TableCell class="text-right">
                  <div class="flex justify-end gap-1">
                    <Button variant="ghost" size="sm" @click="openHistory(row)">查看</Button>
                    <Button
                      v-if="canDelete"
                      variant="ghost"
                      size="sm"
                      class="text-red-600"
                      @click="pendingDelete = row"
                    >
                      <Trash2 class="size-3.5" />
                    </Button>
                  </div>
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
      </div>
    </PageSection>

    <DialogRoot :open="!!pendingDelete" @update:open="(v: boolean) => !v && (pendingDelete = null)">
      <DialogContent class="max-w-md">
        <DialogTitle>删除体积结果</DialogTitle>
        <DialogDescription>
          将删除结果 <span class="font-medium text-foreground">{{ pendingDelete?.code }}</span> 及其分层明细。
          这是一次硬删除（结果表没有软删列），无法恢复。如果只是想重算，直接再提交一次即可。
        </DialogDescription>
        <div class="mt-5 flex justify-end gap-2">
          <Button variant="outline" size="sm" :disabled="deleting" @click="pendingDelete = null">取消</Button>
          <Button variant="destructive" size="sm" :disabled="deleting" @click="confirmDelete">
            {{ deleting ? '删除中…' : '确认删除' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>
  </div>
</template>
