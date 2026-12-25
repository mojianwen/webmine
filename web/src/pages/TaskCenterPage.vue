<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { DialogRoot } from 'reka-ui'
import {
  CircleAlert,
  Clock3,
  ListChecks,
  Play,
  RefreshCw,
  RotateCcw,
  ScrollText,
  X,
} from 'lucide-vue-next'
import {
  Badge,
  Button,
  DialogContent,
  DialogDescription,
  DialogTitle,
  EmptyState,
  PageSection,
  Pagination,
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
  batchTasksApi,
  cancelTaskApi,
  listTasksApi,
  retryTaskApi,
  submitDemoTaskApi,
  taskEventsApi,
  type TaskEvent,
  type TaskView,
} from '../api/task'
import { ApiError } from '../api/request'
import { useMine } from '../composables/useMine'
import { hasPermission } from '../stores/session'
import {
  canCancel,
  canRetry,
  elapsedSeconds,
  etaText,
  formatDuration,
  formatTime,
  isActive,
  progressPercent,
  shouldPoll,
  statusFilters,
  statusMeta,
  typeLabel,
} from '../lib/task'

/**
 * 任务中心（PG-03 / 设计 3.4.3）。
 *
 * 后端能力已在 M0-b 落地（提交/抢占/进度/取消/重试/死信/崩溃恢复），本页只做界面：
 *   - 列表分页 + 状态筛选；
 *   - 有未终结任务时 2s 轮询（全终结立刻停表，不让后台页面常驻打接口）；
 *   - 取消（协作式，非 cancelSafe 的 running 不给按钮）、重试（failed/dead）；
 *   - 详情抽屉展示分步事件流；
 *   - 演示任务入口（仅 dev 注册，生产返回 404，按提示降级）。
 */

const POLL_MS = 2000

const { mines, mineId, ensureMine, switchMine, error: mineError } = useMine()
const items = ref<TaskView[]>([])
const total = ref(0)
const page = ref(1)
const size = ref(20)
const statusFilter = ref('')
const loading = ref(false)
const listError = ref('')
const busyId = ref<number | null>(null)
const submitting = ref(false)

const detailOpen = ref(false)
const detailTask = ref<TaskView | null>(null)
const detailEvents = ref<TaskEvent[]>([])
const detailLoading = ref(false)
const lastSeq = ref(0)

const totalPages = computed(() => Math.max(1, Math.ceil(total.value / size.value)))
const activeCount = computed(() => items.value.filter((t) => isActive(t.status)).length)

/**
 * 写操作权限：取消/重试/演示任务在后端都挂 platform:task:update，
 * 而进这个页面只要 platform:task:read。0009 种子把 P 包 C 档只给了系统管理员，
 * 所以地测/测量/总工/矿长进来看得到列表但没有写权限——不做权限门就会点出 403。
 */
const canOperate = computed(() => hasPermission('platform:task:update'))

function messageOf(e: unknown, fallback: string): string {
  return e instanceof ApiError ? e.message : fallback
}

/** 首次进入：先拿授权矿山，再拉任务。没有授权矿山时给明确提示，不发无效请求。 */
async function bootstrap() {
  if (!await ensureMine()) {
    listError.value = mineError.value?.message ?? '读取矿山授权失败'
    return
  }
  await load()
}

async function load(opts: { silent?: boolean } = {}) {
  if (!mineId.value) return
  if (!opts.silent) loading.value = true
  listError.value = ''
  try {
    const res = await listTasksApi(mineId.value, {
      status: statusFilter.value,
      page: page.value,
      size: size.value,
    })
    items.value = res.items
    total.value = res.total
  } catch (e) {
    listError.value = messageOf(e, '任务列表加载失败')
  } finally {
    loading.value = false
    syncPoll()
  }
}

/**
 * 轮询：只拉当前页里还在执行的几条（批量接口一次拿全），
 * 原地替换，避免整表重绘导致滚动位置与按钮焦点丢失。
 */
async function pollActive() {
  if (!mineId.value) return
  const ids = items.value.filter((t) => isActive(t.status)).map((t) => t.id)
  if (ids.length === 0) {
    stopPoll()
    return
  }
  try {
    const { items: fresh } = await batchTasksApi(mineId.value, ids)
    const byId = new Map(fresh.map((t) => [t.id, t]))
    items.value = items.value.map((t) => byId.get(t.id) ?? t)
    if (detailTask.value) {
      const updated = byId.get(detailTask.value.id)
      if (updated) detailTask.value = updated
    }
    // 详情打开时同步增量拉事件
    if (detailOpen.value && detailTask.value) await pullEvents()
  } catch {
    // 轮询失败不打扰用户（网络抖动很常见），下一轮自然重试；列表本身的错误由 load() 展示
  } finally {
    if (!shouldPoll(items.value)) stopPoll()
  }
}

let timer: number | undefined

function syncPoll() {
  if (shouldPoll(items.value) && mineId.value) {
    if (timer === undefined) timer = window.setInterval(pollActive, POLL_MS)
  } else {
    stopPoll()
  }
}

function stopPoll() {
  if (timer !== undefined) {
    window.clearInterval(timer)
    timer = undefined
  }
}

async function changeStatus(value: string) {
  statusFilter.value = value
  page.value = 1
  await load()
}

async function changePage(next: number) {
  page.value = next
  await load()
}

async function cancelTask(task: TaskView) {
  if (!mineId.value) return
  busyId.value = task.id
  try {
    const { state } = await cancelTaskApi(mineId.value, task.id)
    toast({
      variant: 'default',
      title: state === 'canceled' ? `任务 #${task.id} 已取消` : `已请求取消任务 #${task.id}`,
      description: state === 'canceled' ? undefined : '执行中的任务会在下一个阶段边界退出',
    })
    await load({ silent: true })
  } catch (e) {
    toast({ variant: 'destructive', title: '取消失败', description: messageOf(e, '请稍后重试') })
  } finally {
    busyId.value = null
  }
}

async function retryTask(task: TaskView) {
  if (!mineId.value) return
  busyId.value = task.id
  try {
    const { taskId } = await retryTaskApi(mineId.value, task.id)
    toast({
      variant: 'default',
      title: `已提交重试，新任务 #${taskId}`,
      description: '原任务保留作为历史记录',
    })
    await load({ silent: true })
  } catch (e) {
    toast({ variant: 'destructive', title: '重试失败', description: messageOf(e, '请稍后重试') })
  } finally {
    busyId.value = null
  }
}

/** 演示任务：dev 环境才有该路由；生产返回 404 时给出人话提示而不是报错弹窗 */
async function submitDemo(failAt: number) {
  if (!mineId.value) return
  submitting.value = true
  try {
    const { taskId } = await submitDemoTaskApi(mineId.value, { seconds: 30, failAt })
    toast({ variant: 'default', title: `已提交演示任务 #${taskId}` })
    await load({ silent: true })
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) {
      toast({
        variant: 'default',
        title: '演示接口未启用',
        description: 'POST /demo/tasks 只在 dev 环境注册，生产环境不开放',
      })
    } else {
      toast({ variant: 'destructive', title: '提交失败', description: messageOf(e, '请稍后重试') })
    }
  } finally {
    submitting.value = false
  }
}

async function pullEvents() {
  if (!mineId.value || !detailTask.value) return
  try {
    const { items: fresh } = await taskEventsApi(mineId.value, detailTask.value.id, lastSeq.value)
    if (fresh.length > 0) {
      detailEvents.value = [...detailEvents.value, ...fresh]
      lastSeq.value = fresh[fresh.length - 1].seq
    }
  } catch {
    // 事件流失败不影响主列表
  }
}

async function openDetail(task: TaskView) {
  detailTask.value = task
  detailEvents.value = []
  lastSeq.value = 0
  detailOpen.value = true
  detailLoading.value = true
  await pullEvents()
  detailLoading.value = false
}

function closeDetail() {
  detailOpen.value = false
  detailTask.value = null
  detailEvents.value = []
  lastSeq.value = 0
}

function eventTone(level: string): string {
  if (level === 'error') return 'text-destructive'
  if (level === 'warn') return 'text-amber-600 dark:text-amber-400'
  return 'text-muted-foreground'
}

onMounted(bootstrap)
onUnmounted(stopPoll)
</script>

<template>
  <PageSection
    title="任务中心"
    description="异步任务列表、进度追踪与一键重试。执行中的任务每 2 秒自动刷新。"
    bare
    class="flex min-h-0 flex-col overflow-hidden lg:h-full"
  >
    <template #icon>
      <ListChecks class="h-5 w-5 text-primary" />
    </template>

    <template #actions>
      <div class="flex flex-wrap items-center gap-2">
        <Badge variant="outline">
          <Clock3 class="mr-1 h-3 w-3" />
          执行中 {{ activeCount }} · 共 {{ total }}
        </Badge>
        <Badge
          v-if="!canOperate"
          variant="outline"
          title="当前账号没有 platform:task:update 权限，只能查看"
        >
          只读
        </Badge>
        <Button size="sm" :disabled="loading" @click="load()">
          <RefreshCw class="h-3.5 w-3.5" :class="loading ? 'animate-spin' : ''" />
          刷新
        </Button>
        <Button
          v-if="canOperate"
          size="sm"
          :disabled="submitting || !mineId"
          @click="submitDemo(0)"
        >
          <Play class="h-3.5 w-3.5" />
          演示任务
        </Button>
        <Button
          v-if="canOperate"
          size="sm"
          :disabled="submitting || !mineId"
          title="跑到 60% 时失败，用于演示失败与重试"
          @click="submitDemo(60)"
        >
          <CircleAlert class="h-3.5 w-3.5" />
          必失败任务
        </Button>
      </div>
    </template>

    <div class="flex shrink-0 flex-wrap items-center gap-1.5 border-b border-border px-6 py-2">
      <Button
        v-for="f in statusFilters"
        :key="f.value || 'all'"
        :variant="statusFilter === f.value ? 'default' : 'ghost'"
        size="sm"
        class="h-7 px-2.5 text-xs"
        @click="changeStatus(f.value)"
      >
        {{ f.label }}
      </Button>
      <span v-if="mines.length > 1" class="ml-auto flex items-center gap-1.5 text-xs text-muted-foreground">
        矿山
        <select
          :value="mineId"
          class="h-7 rounded-md border border-border bg-card px-2 text-xs text-foreground"
          @change="switchMine(Number(($event.target as HTMLSelectElement).value))"
        >
          <option v-for="mine in mines" :key="mine.id" :value="mine.id">{{ mine.name || `#${mine.id}` }}</option>
        </select>
      </span>
      <span v-else-if="mineId" class="ml-auto text-xs text-muted-foreground">
        矿山 #{{ mineId }}
      </span>
    </div>

    <div v-if="listError" class="mx-6 mt-4 shrink-0 rounded-lg border border-destructive/40 bg-destructive/5 px-3 py-2 text-sm text-destructive">
      {{ listError }}
    </div>

    <!--
      表格区占满剩余高度后在卡片内部滚动（页面本身不出滚动条）：
      外层 min-h-0 + flex-1 给出确定高度，内层 h-full + Table container-class="h-full"
      把高度交给表格自带的 overflow-auto 容器，表头 sticky 钉住。
    -->
    <div class="min-h-0 flex-1 overflow-hidden px-6 pb-2 pt-1">
      <div v-if="items.length" class="h-full">
        <Table container-class="h-full">
          <TableHeader class="sticky top-0 z-10 bg-card">
            <TableRow>
              <TableHead class="w-24 whitespace-nowrap">状态</TableHead>
              <TableHead>任务</TableHead>
              <TableHead class="w-28 whitespace-nowrap">类型</TableHead>
              <TableHead class="w-56 whitespace-nowrap">进度</TableHead>
              <TableHead class="w-36 whitespace-nowrap">创建时间</TableHead>
              <TableHead class="w-20 whitespace-nowrap">耗时</TableHead>
              <TableHead class="w-44 whitespace-nowrap text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow v-for="task in items" :key="task.id">
              <TableCell>
                <span
                  class="inline-flex items-center gap-1.5 whitespace-nowrap rounded-full border px-2 py-0.5 text-xs"
                  :class="statusMeta(task.status).badge"
                >
                  <span class="h-1.5 w-1.5 rounded-full" :class="statusMeta(task.status).dot" />
                  {{ statusMeta(task.status).label }}
                </span>
              </TableCell>
              <TableCell class="max-w-[22rem]">
                <p class="truncate text-sm font-medium" :title="task.title">
                  #{{ task.id }} {{ task.title }}
                </p>
                <p
                  v-if="task.errorMessage"
                  class="truncate text-xs text-destructive"
                  :title="task.errorMessage"
                >
                  {{ task.errorMessage }}
                </p>
              </TableCell>
              <TableCell>
                <span class="whitespace-nowrap text-xs text-muted-foreground">{{ typeLabel(task.type) }}</span>
              </TableCell>
              <TableCell>
                <Progress :model-value="progressPercent(task.progress)" class="h-1.5" />
                <p class="mt-1 flex items-center justify-between text-xs text-muted-foreground">
                  <span class="truncate">{{ task.stage || statusMeta(task.status).label }}</span>
                  <span class="tabular-nums">{{ progressPercent(task.progress) }}%</span>
                </p>
              </TableCell>
              <TableCell>
                <span class="whitespace-nowrap text-xs tabular-nums text-muted-foreground">
                  {{ formatTime(task.createdAt) }}
                </span>
              </TableCell>
              <TableCell>
                <span class="whitespace-nowrap text-xs tabular-nums text-muted-foreground">
                  {{ formatDuration(elapsedSeconds(task)) }}
                </span>
              </TableCell>
              <TableCell class="text-right">
                <div class="flex items-center justify-end gap-1">
                  <Button variant="ghost" size="sm" class="h-7 px-2 text-xs" @click="openDetail(task)">
                    <ScrollText class="h-3.5 w-3.5" />
                    详情
                  </Button>
                  <Button
                    v-if="canOperate && canCancel(task)"
                    variant="ghost"
                    size="sm"
                    class="h-7 px-2 text-xs text-destructive"
                    :disabled="busyId === task.id"
                    @click="cancelTask(task)"
                  >
                    <X class="h-3.5 w-3.5" />
                    取消
                  </Button>
                  <Button
                    v-if="canOperate && canRetry(task.status)"
                    variant="ghost"
                    size="sm"
                    class="h-7 px-2 text-xs"
                    :disabled="busyId === task.id"
                    @click="retryTask(task)"
                  >
                    <RotateCcw class="h-3.5 w-3.5" />
                    重试
                  </Button>
                </div>
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>

      <EmptyState
        v-else-if="!loading && !listError"
        class="my-6"
        title="没有符合条件的任务"
        description="当前筛选下暂无任务。可以点右上角「演示任务」提交一条，观察进度、取消与重试。"
      >
        <template #icon>
          <ListChecks class="h-6 w-6 text-muted-foreground" />
        </template>
      </EmptyState>

      <div v-else class="py-10 text-center text-sm text-muted-foreground">加载中…</div>
    </div>

    <div v-if="totalPages > 1" class="flex shrink-0 items-center justify-between border-t border-border px-6 py-2">
      <span class="text-xs text-muted-foreground">
        第 {{ page }} / {{ totalPages }} 页，共 {{ total }} 条
      </span>
      <Pagination :page="page" :total-pages="totalPages" @update:page="changePage" />
    </div>
  </PageSection>

  <!-- 详情：分步事件流 -->
  <DialogRoot :open="detailOpen" @update:open="(v: boolean) => (v ? undefined : closeDetail())">
    <DialogContent class="max-w-2xl">
      <DialogTitle class="flex items-center gap-2 text-base font-semibold">
        <ScrollText class="h-4 w-4 text-primary" />
        任务详情 #{{ detailTask?.id }}
      </DialogTitle>
      <DialogDescription class="text-xs text-muted-foreground">
        {{ detailTask?.title }} · {{ detailTask ? typeLabel(detailTask.type) : '' }} ·
        {{ detailTask ? statusMeta(detailTask.status).label : '' }}
      </DialogDescription>

      <div v-if="detailTask" class="grid grid-cols-2 gap-2 text-xs sm:grid-cols-4">
        <div class="rounded-md border border-border px-2 py-1.5">
          <p class="text-muted-foreground">进度</p>
          <p class="font-medium tabular-nums">{{ progressPercent(detailTask.progress) }}%</p>
        </div>
        <div class="rounded-md border border-border px-2 py-1.5">
          <p class="text-muted-foreground">尝试次数</p>
          <p class="font-medium tabular-nums">{{ detailTask.attempt }} / {{ detailTask.maxAttempts }}</p>
        </div>
        <div class="rounded-md border border-border px-2 py-1.5">
          <p class="text-muted-foreground">已用时</p>
          <p class="font-medium tabular-nums">{{ formatDuration(elapsedSeconds(detailTask)) }}</p>
        </div>
        <div class="rounded-md border border-border px-2 py-1.5">
          <p class="text-muted-foreground">剩余</p>
          <p class="font-medium">{{ etaText(detailTask) || '—' }}</p>
        </div>
      </div>

      <div class="max-h-64 overflow-y-auto rounded-md border border-border">
        <div v-if="detailEvents.length === 0" class="px-3 py-6 text-center text-xs text-muted-foreground">
          {{ detailLoading ? '加载中…' : '暂无事件记录' }}
        </div>
        <ul v-else class="divide-y divide-border">
          <li
            v-for="ev in detailEvents"
            :key="ev.id"
            class="flex items-start gap-2 px-3 py-2 text-xs"
          >
            <span class="w-12 shrink-0 tabular-nums text-muted-foreground">#{{ ev.seq }}</span>
            <span class="w-14 shrink-0 tabular-nums text-muted-foreground">
              {{ formatTime(ev.createdAt) }}
            </span>
            <span class="flex-1" :class="eventTone(ev.level)">
              {{ ev.stage || '—' }}
              <span v-if="ev.percent !== null" class="ml-1 tabular-nums">({{ ev.percent }}%)</span>
            </span>
          </li>
        </ul>
      </div>

      <p v-if="detailTask?.resultUrl" class="text-xs">
        产物：
        <a class="text-primary underline" :href="detailTask.resultUrl">{{ detailTask.resultUrl }}</a>
      </p>
    </DialogContent>
  </DialogRoot>
</template>
