<script setup lang="ts">
/**
 * 土方平衡（PG-55 / B-05，设计未给 API，复用 surface:volume:*）
 *
 * 两种模式，结果含义完全不同，界面必须让人一眼分清：
 *   · balance   —— 求出来的平衡标高（挖方 = 填方），是解；
 *   · elevation —— 验算某个指定标高下的挖填差，是指定值。
 * 混着收下会让报表上分不清这个标高到底是谁给的，所以后端在 balance 模式下
 * 会拒绝 targetElevation，前端也严格不传。
 *
 * 一个容易踩的坑：标高 0 是合法值（海平面附近矿区），所以"没填"必须用 null
 * 表示，不能用 0。表单里用字符串承接 input，提交时再显式转换。
 */
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { RefreshCw, Scale, Trash2, TriangleAlert } from 'lucide-vue-next'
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
  createBalanceApi,
  deleteBalanceApi,
  getBalanceApi,
  listBalancesApi,
  listDtmsApi,
  type BalanceListItem,
  type BalanceTargetMode,
  type BalanceView,
  type DtmView,
} from '../api/surface'
import { getTaskApi, type TaskView } from '../api/task'
import { useMine } from '../composables/useMine'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import { BALANCE_MODE_LABEL, fmtArea, fmtDecimal, fmtPct, fmtVolume } from '../lib/surface'
import { isActive, statusMeta } from '../lib/task'
import { hasPermission } from '../stores/session'

const { mineId, error: mineError, ensureMine } = useMine()

const canRun = hasPermission('surface:volume:run')
const canDelete = hasPermission('surface:volume:delete')

const dtms = ref<DtmView[]>([])
const history = ref<BalanceListItem[]>([])
const loading = ref(false)
const pageError = ref<PresentedError | null>(null)

const form = ref({
  dtmId: 0,
  targetMode: 'balance' as BalanceTargetMode,
  /** 用字符串承接，空串 = 没填（0 是合法标高，不能用 0 表示空） */
  targetElevationText: '',
  tolerance: 0,
  code: '',
})

const submitting = ref(false)
const submittedTaskId = ref<number | null>(null)
const taskView = ref<TaskView | null>(null)
const balance = ref<BalanceView | null>(null)
const pendingDelete = ref<BalanceListItem | null>(null)
const deleting = ref(false)

const readyDtms = computed(() => dtms.value.filter((d) => d.status === 'ready'))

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

function parsedElevation(): number | null {
  // 这里必须 String() 兜一层：浏览器给的可能是数字。
  // 参考实现曾经写成 `form.targetElevationText.trim()`，而 Vue 的 v-model 挂在
  // `<input type="number">` 上会**自动转成 number**（vModelText 见到 type=number
  // 就强制 castToNumber），用户一敲字就 number.trim 崩，整页白屏。
  // 模板侧已改成 text + inputmode="decimal" 保住字符串契约，这层兜底防回归。
  const raw = String(form.value.targetElevationText ?? '').trim()
  if (raw === '') return null
  const n = Number(raw)
  return Number.isFinite(n) ? n : null
}

const readyIssue = computed<string | null>(() => {
  if (!readyDtms.value.length) return '还没有可用的 DTM，请先在「DTM 生成向导」构建地形'
  if (!form.value.dtmId) return '请选择要平衡的 DTM'
  if (form.value.targetMode === 'elevation') {
    const e = parsedElevation()
    if (e === null) return '验算模式必须填写目标标高（0 也是合法标高，但必须显式填）'
    if (e < -500 || e > 9000) return '目标标高应在 -500~9000 米之间（填成毫米了？）'
  }
  if (form.value.tolerance < 0 || form.value.tolerance > 0.2) return '容差应在 0~0.2 之间（0 表示用服务端默认）'
  if (form.value.tolerance > 0 && form.value.tolerance < 1e-6) return '容差过小（下限 1e-6），双精度下无法分辨'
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
    const [dtmRows, balRows] = await Promise.all([
      listDtmsApi(mineId.value!),
      listBalancesApi(mineId.value!, { limit: 30 }),
    ])
    dtms.value = dtmRows
    history.value = balRows
    const ready = dtmRows.filter((d) => d.status === 'ready')
    if (!form.value.dtmId && ready[0]) form.value.dtmId = ready[0].id
  } catch (e) {
    pageError.value = presentError(e, '读取 DTM / 平衡结果失败')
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
  balance.value = null
  try {
    const res = await createBalanceApi(mineId.value, {
      dtmId: form.value.dtmId,
      targetMode: form.value.targetMode,
      // 求平衡模式绝对不能带 targetElevation（后端会当参数矛盾拒掉）
      targetElevation: form.value.targetMode === 'elevation' ? parsedElevation() : null,
      tolerance: form.value.tolerance,
      code: form.value.code.trim() || undefined,
    })
    if (res.balanceId) {
      await loadBalance(res.balanceId)
      await refreshHistory()
      return
    }
    submittedTaskId.value = res.taskId
    pollTask(res.taskId, res.code)
  } catch (e) {
    pageError.value = presentError(e, '提交土方平衡失败')
  } finally {
    submitting.value = false
  }
}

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
          pageError.value = { message: t.errorMessage || '土方平衡任务失败', code: t.errorCode ?? -1 }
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

async function loadResultFromTask(t: TaskView, code: string) {
  const ref = t.resultRef as { id?: number } | null | undefined
  let id = typeof ref?.id === 'number' && ref.id > 0 ? ref.id : 0
  if (!id && mineId.value) {
    const list = await listBalancesApi(mineId.value, { limit: 30 })
    id = list.find((v) => v.code === code)?.id ?? 0
  }
  if (id) {
    await loadBalance(id)
  } else {
    pageError.value = { message: '任务已完成，但未能定位到结果记录，请刷新历史列表查看', code: -1 }
  }
}

async function loadBalance(id: number) {
  if (!mineId.value) return
  try {
    balance.value = await getBalanceApi(mineId.value, id)
  } catch (e) {
    pageError.value = presentError(e, '读取平衡结果失败')
  }
}

async function refreshHistory() {
  if (!mineId.value) return
  try {
    history.value = await listBalancesApi(mineId.value, { limit: 30 })
  } catch {
    /* 历史列表非关键路径 */
  }
}

async function confirmDelete() {
  const row = pendingDelete.value
  if (!row || !mineId.value) return
  deleting.value = true
  try {
    await deleteBalanceApi(mineId.value, row.id)
    toast({ title: `已删除 ${row.code}`, variant: 'success' })
    pendingDelete.value = null
    if (balance.value?.id === row.id) balance.value = null
    await refreshHistory()
  } catch (e) {
    toast({ title: '删除失败', description: toastText(e, '删除失败'), variant: 'error' })
  } finally {
    deleting.value = false
  }
}

function openHistory(row: BalanceListItem) {
  void loadBalance(row.id)
}

onMounted(loadBase)
onBeforeUnmount(stopPoll)
</script>

<template>
  <div class="flex min-h-0 flex-col gap-3 lg:h-full">
    <div v-if="mineError" class="shrink-0 rounded-lg border border-amber-500/40 bg-amber-500/10 p-4 text-sm">
      <TriangleAlert class="mr-1 inline size-4" />{{ mineError.message }}
    </div>

    <PageSection
      bare
      title="土方平衡"
      description="在单期地形上求挖填相等的平衡标高，或验算某个指定标高下的挖填差与残差。"
      class="flex min-h-0 flex-1 flex-col overflow-hidden"
    >
      <template #icon><Scale class="size-5 text-primary" /></template>
      <template #actions>
        <Button variant="outline" size="sm" :disabled="loading" @click="loadBase">
          <RefreshCw class="mr-1 size-3.5" :class="{ 'animate-spin': loading }" />刷新
        </Button>
      </template>

      <div v-if="pageError" class="m-4 shrink-0 rounded-lg border border-red-500/40 bg-red-500/10 p-3 text-sm">
        {{ pageError.message }}
      </div>

      <EmptyState
        v-if="!loading && !readyDtms.length"
        title="还没有可用的 DTM"
        description="土方平衡需要一期已就绪的地形。请先在「DTM 生成向导」里用点集构建地形。"
      />

      <div v-else class="min-h-0 flex-1 space-y-4 overflow-y-auto p-4">
        <div class="rounded-lg border border-border p-3">
          <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <label class="block text-xs">
              <span class="text-muted-foreground">地形（DTM）</span>
              <select
                v-model.number="form.dtmId"
                class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
              >
                <option :value="0">请选择</option>
                <option v-for="d in readyDtms" :key="d.id" :value="d.id">
                  {{ d.code }}（v{{ d.versionNo }}，{{ fmtDecimal(d.zMin, 1) }} ~ {{ fmtDecimal(d.zMax, 1) }} m）
                </option>
              </select>
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">目标模式</span>
              <select
                v-model="form.targetMode"
                class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
              >
                <option value="balance">求平衡标高（挖 = 填）</option>
                <option value="elevation">验算指定标高</option>
              </select>
            </label>
            <label v-if="form.targetMode === 'elevation'" class="block text-xs">
              <span class="text-muted-foreground">目标标高（m，0 合法）</span>
              <!--
                刻意用 text + inputmode 而不是 type="number"：type=number 的 v-model
                会被 Vue 自动转成 number，上面"空串 = 没填"的字符串契约就断了
                （0 与"没填"再也分不开），移动端键盘照样弹数字键。
              -->
              <Input
                v-model="form.targetElevationText"
                type="text"
                inputmode="decimal"
                class="mt-1 h-8 text-xs"
                placeholder="如 1004.68"
              />
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">容差（0 = 默认 0.005）</span>
              <Input v-model.number="form.tolerance" type="number" step="0.0005" class="mt-1 h-8 text-xs" />
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">结果编号（可留空自动生成）</span>
              <Input v-model="form.code" class="mt-1 h-8 text-xs" placeholder="如 NP-BAL-2026-01" />
            </label>
          </div>

          <div class="mt-3 flex flex-wrap items-center gap-3">
            <Button v-if="canRun" size="sm" :disabled="submitting || !!readyIssue" @click="submit">
              <Scale class="mr-1 size-3.5" />{{ submitting ? '提交中…' : form.targetMode === 'balance' ? '求平衡标高' : '验算该标高' }}
            </Button>
            <span v-if="readyIssue" class="text-[11px] text-amber-600">{{ readyIssue }}</span>
            <span v-else class="text-[11px] text-muted-foreground">
              平衡点由二分迭代求得；收敛后挖填差相对误差应小于容差
            </span>
          </div>
        </div>

        <div v-if="taskInfo && !balance" class="rounded-lg border border-border p-3 text-xs">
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

        <div v-if="balance" class="rounded-lg border border-border p-4">
          <div class="mb-3 flex flex-wrap items-center gap-2">
            <span class="text-sm font-medium">{{ balance.code }}</span>
            <Badge variant="outline">{{ BALANCE_MODE_LABEL[balance.targetMode] ?? balance.targetMode }}</Badge>
            <Badge :variant="balance.isConverged ? 'success' : 'warning'">
              {{ balance.isConverged ? '已收敛' : '未收敛' }}
            </Badge>
            <Badge v-if="!balance.isValid" variant="destructive">已失效</Badge>
            <span class="text-xs text-muted-foreground">{{ balance.dtmCode }}（v{{ balance.dtmVersion }}）</span>
          </div>

          <p v-if="!balance.isValid && balance.invalidReason" class="mb-3 rounded border border-amber-500/40 bg-amber-500/10 p-2 text-xs">
            {{ balance.invalidReason }}
          </p>

          <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <div class="rounded-md border border-border p-3">
              <div class="text-xs text-muted-foreground">
                {{ balance.targetMode === 'balance' ? '平衡标高' : '验算标高' }}
              </div>
              <div class="mt-1 text-lg font-medium tabular-nums">{{ fmtDecimal(balance.balanceElevation, 3) }}</div>
              <div class="text-[11px] text-muted-foreground">m</div>
            </div>
            <div class="rounded-md border border-border p-3">
              <div class="text-xs text-muted-foreground">挖方量</div>
              <div class="mt-1 text-lg font-medium tabular-nums">{{ fmtVolume(balance.clipVolume) }}</div>
              <div class="text-[11px] text-muted-foreground">m³</div>
            </div>
            <div class="rounded-md border border-border p-3">
              <div class="text-xs text-muted-foreground">填方量</div>
              <div class="mt-1 text-lg font-medium tabular-nums">{{ fmtVolume(balance.fillVolume) }}</div>
              <div class="text-[11px] text-muted-foreground">m³</div>
            </div>
            <div class="rounded-md border border-border p-3">
              <div class="text-xs text-muted-foreground">残差（挖 − 填）</div>
              <div class="mt-1 text-lg font-medium tabular-nums">{{ fmtVolume(balance.netVolume) }}</div>
              <div class="text-[11px] text-muted-foreground">
                相对误差 {{ fmtPct(balance.balanceErrorPct) }} · 迭代 {{ balance.iterations }} 轮
              </div>
            </div>
          </div>

          <div class="mt-3 grid gap-2 text-[11px] text-muted-foreground sm:grid-cols-2">
            <div>计算范围：{{ fmtArea(balance.boundaryArea) }}（{{ balance.boundarySource || '—' }}）</div>
            <div>容差：{{ balance.tolerance }}（0 表示服务端默认 0.005）</div>
          </div>

          <p v-if="!balance.isConverged" class="mt-3 rounded border border-amber-500/40 bg-amber-500/10 p-2 text-xs text-amber-700">
            未达到请求的容差。结果仍然可用，但「已平衡」的结论要谨慎——建议放宽容差或核对地形是否本身有异常。
          </p>
        </div>

        <div>
          <div class="mb-2 text-xs font-medium text-muted-foreground">最近平衡结果</div>
          <EmptyState
            v-if="!history.length"
            title="还没有平衡结果"
            description="选好地形后点「求平衡标高」，结果会出现在这里。"
          />
          <Table v-else>
            <TableHeader>
              <TableRow>
                <TableHead>编号</TableHead>
                <TableHead>地形</TableHead>
                <TableHead>模式</TableHead>
                <TableHead class="text-right">平衡标高（m）</TableHead>
                <TableHead class="text-right">挖方（m³）</TableHead>
                <TableHead class="text-right">填方（m³）</TableHead>
                <TableHead class="text-right">误差</TableHead>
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
                <TableCell class="text-xs">{{ row.dtmCode || `#${row.dtmId}` }}</TableCell>
                <TableCell class="text-xs">{{ BALANCE_MODE_LABEL[row.targetMode] ?? row.targetMode }}</TableCell>
                <TableCell class="text-right text-xs tabular-nums">{{ fmtDecimal(row.balanceElevation) }}</TableCell>
                <TableCell class="text-right text-xs tabular-nums">{{ fmtVolume(row.clipVolume) }}</TableCell>
                <TableCell class="text-right text-xs tabular-nums">{{ fmtVolume(row.fillVolume) }}</TableCell>
                <TableCell class="text-right text-xs tabular-nums">{{ fmtPct(row.balanceErrorPct) }}</TableCell>
                <TableCell>
                  <Badge :variant="row.isValid ? (row.isConverged ? 'success' : 'warning') : 'outline'">
                    {{ row.isValid ? (row.isConverged ? '已收敛' : '未收敛') : '已失效' }}
                  </Badge>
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
        <DialogTitle>删除平衡结果</DialogTitle>
        <DialogDescription>
          将删除结果 <span class="font-medium text-foreground">{{ pendingDelete?.code }}</span>。
          硬删除不可恢复；需要重算请直接再提交一次。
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
