<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ShieldCheck, RefreshCw, TriangleAlert, Play, EyeOff } from 'lucide-vue-next'
import { DialogRoot } from 'reka-ui'
import {
  Badge,
  Button,
  DialogContent,
  DialogDescription,
  DialogTitle,
  EmptyState,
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
  getCheckApi,
  ignoreIssueApi,
  listChecksApi,
  listDatasetsApi,
  runCheckApi,
  type CheckBatchView,
  type CheckIssueView,
  type DatasetView,
} from '../api/geo'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import { checkTriggerLabel, issueLevelLabel, issueTypeLabel } from '../lib/geo'
import { useMine } from '../composables/useMine'
import { hasPermission } from '../stores/session'

/**
 * 数据检查与清理（PG-24 / F-B09 / BR-17）。
 *
 * 三件事：① 选数据集跑体检；② 看批次的问题清单（按级别过滤）；
 * ③ 对确认不必修的问题填理由忽略（忽略不是删除，要能追溯）。
 * error 级问题未忽略时会阻断算量/出图，页面顶部明确警示。
 */

const { mineId, error: mineError, ensureMine } = useMine()

const datasets = ref<DatasetView[]>([])
const datasetId = ref(0)
const batches = ref<CheckBatchView[]>([])
const currentBatch = ref<CheckBatchView | null>(null)
const issues = ref<CheckIssueView[]>([])
const levelFilter = ref<string>('')
const loading = ref(false)
const running = ref(false)
const pageError = ref<PresentedError | null>(null)

const canRun = computed(() => hasPermission('geo:check:run'))
const canIgnore = computed(() => hasPermission('geo:check:update'))

const ignoring = ref<CheckIssueView | null>(null)
const ignoreReason = ref('')

const errorIssues = computed(() => issues.value.filter((i) => i.level === 'error' && !i.isIgnored))
const filteredIssues = computed(() =>
  levelFilter.value ? issues.value.filter((i) => i.level === levelFilter.value) : issues.value,
)

onMounted(async () => {
  if (await ensureMine()) await loadDatasets()
})

async function loadDatasets() {
  if (!mineId.value) return
  try {
    const { items } = await listDatasetsApi(mineId.value)
    datasets.value = items
    const first = items.find((d) => d.datasetType === 'drillhole') ?? items[0]
    if (first) {
      datasetId.value = first.id
      await loadBatches()
    }
  } catch (e) {
    pageError.value = presentError(e, '数据集加载失败')
  }
}

async function loadBatches() {
  if (!mineId.value || !datasetId.value) return
  try {
    const { items } = await listChecksApi(mineId.value, datasetId.value)
    batches.value = items
    if (items.length > 0) await openBatch(items[0].id)
    else {
      currentBatch.value = null
      issues.value = []
    }
  } catch (e) {
    pageError.value = presentError(e, '体检批次加载失败')
  }
}

async function openBatch(id: number) {
  if (!mineId.value) return
  loading.value = true
  try {
    const d = await getCheckApi(mineId.value, id)
    currentBatch.value = d.batch
    issues.value = d.issues
  } catch (e) {
    pageError.value = presentError(e, '体检详情加载失败')
  } finally {
    loading.value = false
  }
}

async function runCheck() {
  if (!mineId.value || !datasetId.value) return
  running.value = true
  pageError.value = null
  try {
    const res = await runCheckApi(mineId.value, datasetId.value)
    toast({
      title: '体检完成',
      description: `错误 ${res.errorCount} · 警告 ${res.warnCount} · 提示 ${res.infoCount}`,
      variant: res.errorCount > 0 ? 'error' : 'success',
    })
    await loadBatches()
  } catch (e) {
    pageError.value = presentError(e, '体检执行失败')
  } finally {
    running.value = false
  }
}

function changeDataset(v: number) {
  datasetId.value = v
  loadBatches()
}

function openIgnore(i: CheckIssueView) {
  ignoring.value = i
  ignoreReason.value = ''
}

async function confirmIgnore() {
  if (!mineId.value || !ignoring.value) return
  if (!ignoreReason.value.trim()) {
    toast({ title: '请填写忽略理由', variant: 'error' })
    return
  }
  try {
    await ignoreIssueApi(mineId.value, ignoring.value.id, ignoreReason.value.trim())
    toast({ title: '已忽略', description: '该问题不再阻断算量', variant: 'success' })
    ignoring.value = null
    if (currentBatch.value) await openBatch(currentBatch.value.id)
  } catch (e) {
    toast({ title: '忽略失败', description: toastText(e, '忽略失败'), variant: 'error' })
  }
}

// ===== 补全岩性代号 =====
//
// 该能力已并入「整簿一键导入」的收尾步骤（导入时即补），页面上不再单独提供按钮；
// 后端 POST /geo/datasets/:id/lith-backfill 仍保留，供历史数据修复与脚本调用。
</script>

<template>
  <PageSection
    title="数据检查与清理"
    description="体检数据的完整性、一致性与区间合规性；错误级问题未处理前会阻断算量与出图。"
    bare
    class="flex min-h-0 flex-col overflow-hidden lg:h-full"
  >
    <template #icon>
      <ShieldCheck class="h-5 w-5 text-primary" />
    </template>

    <template #actions>
      <div class="flex flex-wrap items-center gap-2">
        <select
          v-model.number="datasetId"
          class="h-8 rounded-md border border-border bg-card px-2 text-xs"
          @change="changeDataset(Number(($event.target as HTMLSelectElement).value))"
        >
          <option v-if="!datasets.length" :value="0">暂无数据集</option>
          <option v-for="d in datasets" :key="d.id" :value="d.id">{{ d.name }}</option>
        </select>
        <Button variant="outline" size="sm" :disabled="loading" @click="loadBatches()">
          <RefreshCw class="h-3.5 w-3.5" :class="loading ? 'animate-spin' : ''" />
          刷新
        </Button>
        <Button v-if="canRun" size="sm" :disabled="running || !datasetId" @click="runCheck">
          <Play class="h-3.5 w-3.5" />
          {{ running ? '体检中…' : '执行体检' }}
        </Button>
      </div>
    </template>

    <div
      v-if="mineError || pageError"
      class="mx-6 mt-4 shrink-0 rounded-lg border border-destructive/40 bg-destructive/5 px-3 py-2 text-sm text-destructive"
    >
      <p class="flex items-center gap-1.5 font-medium">
        <TriangleAlert class="h-4 w-4" />
        {{ (mineError || pageError)?.hint?.title || '加载失败' }}
      </p>
      <p class="mt-1">{{ (mineError || pageError)?.message }}</p>
    </div>

    <div v-else class="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden px-6 py-4">
      <!-- 阻断警示 -->
      <div
        v-if="errorIssues.length"
        class="shrink-0 rounded-lg border border-destructive/50 bg-destructive/5 px-3 py-2 text-sm"
      >
        <p class="flex items-center gap-1.5 font-medium text-destructive">
          <TriangleAlert class="h-4 w-4" />
          有 {{ errorIssues.length }} 条错误级问题未处理，算量与出图将被阻断
        </p>
        <p class="mt-1 text-xs text-muted-foreground">
          请在下方逐条修正数据，或对确认可接受的问题填理由后忽略。
        </p>
      </div>

      <EmptyState
        v-if="!datasets.length && !loading"
        title="还没有数据集"
        description="请先到「钻孔库总览」建库并导入数据，再回来体检。"
      />

      <div v-else class="flex min-h-0 flex-1 flex-col gap-3">
        <!-- 批次条 -->
        <div v-if="batches.length" class="flex shrink-0 flex-wrap items-center gap-2">
          <span class="text-xs text-muted-foreground">体检批次</span>
          <select
            :value="currentBatch?.id ?? 0"
            class="h-7 rounded-md border border-border bg-card px-2 text-xs"
            @change="openBatch(Number(($event.target as HTMLSelectElement).value))"
          >
            <option v-for="b in batches" :key="b.id" :value="b.id">
              #{{ b.id }} · {{ checkTriggerLabel(b.triggerAction) }} ·
              {{ b.createdAt.slice(5, 16).replace('T', ' ') }}
            </option>
          </select>
          <Badge variant="outline">错误 {{ currentBatch?.errorCount ?? 0 }}</Badge>
          <Badge variant="outline">警告 {{ currentBatch?.warnCount ?? 0 }}</Badge>
          <Badge variant="outline">提示 {{ currentBatch?.infoCount ?? 0 }}</Badge>

          <div class="ml-auto flex items-center gap-1">
            <Button
              v-for="l in ['', 'error', 'warn', 'info']"
              :key="l || 'all'"
              size="sm"
              :variant="levelFilter === l ? 'default' : 'ghost'"
              class="h-7 px-2 text-xs"
              @click="levelFilter = l"
            >
              {{ l === '' ? '全部' : issueLevelLabel(l).slice(0, 2) }}
            </Button>
          </div>
        </div>

        <!-- 问题表：在卡片内滚动，表头吸顶 -->
        <div v-if="filteredIssues.length" class="min-h-0 flex-1 overflow-hidden">
          <Table container-class="h-full">
            <TableHeader class="sticky top-0 z-10 bg-card">
              <TableRow>
                <TableHead class="w-24 whitespace-nowrap">级别</TableHead>
                <TableHead class="w-32 whitespace-nowrap">问题类型</TableHead>
                <TableHead class="w-32 whitespace-nowrap">对象</TableHead>
                <TableHead class="w-24 whitespace-nowrap">位置</TableHead>
                <TableHead>详情</TableHead>
                <TableHead class="w-56 whitespace-nowrap">建议处理</TableHead>
                <TableHead class="w-24 whitespace-nowrap">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="i in filteredIssues" :key="i.id" :class="i.isIgnored ? 'opacity-50' : ''">
                <TableCell>
                  <Badge
                    :variant="i.level === 'error' ? 'destructive' : i.level === 'warn' ? 'outline' : 'secondary'"
                  >
                    {{ i.level === 'error' ? '错误' : i.level === 'warn' ? '警告' : '提示' }}
                  </Badge>
                </TableCell>
                <TableCell class="text-xs">{{ issueTypeLabel(i.issueType) }}</TableCell>
                <TableCell class="font-mono text-xs">{{ i.objectId }}</TableCell>
                <TableCell class="text-xs text-muted-foreground">{{ i.location ?? '—' }}</TableCell>
                <TableCell class="text-xs">{{ i.detail ?? '—' }}</TableCell>
                <TableCell class="text-xs text-muted-foreground">{{ i.suggest ?? '—' }}</TableCell>
                <TableCell>
                  <span v-if="i.isIgnored" class="text-[11px] text-muted-foreground">
                    已忽略：{{ i.ignoreReason }}
                  </span>
                  <Button v-else-if="canIgnore" size="sm" variant="ghost" class="h-6 px-1.5 text-xs" @click="openIgnore(i)">
                    <EyeOff class="h-3 w-3" />
                    忽略
                  </Button>
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>

        <EmptyState
          v-else-if="currentBatch"
          title="本次体检没有发现问题"
          description="数据完整性、区间合规与品位范围检查全部通过。"
        />
        <EmptyState
          v-else
          title="还没有体检记录"
          :description="canRun ? '点右上角「执行体检」开始第一次检查。' : '当前账号没有体检权限，请联系管理员。'"
        />
      </div>
    </div>

    <!-- 忽略理由 -->
    <DialogRoot :open="!!ignoring" @update:open="(v: boolean) => { if (!v) ignoring = null }">
      <DialogContent class="max-w-md">
        <DialogTitle>忽略这条问题</DialogTitle>
        <DialogDescription>
          忽略后该问题不再阻断算量与出图，但记录会保留。请写清为什么可以不管它（审计会查）。
        </DialogDescription>
        <div class="mt-3 rounded-md bg-muted px-3 py-2 text-xs">
          <p class="font-medium">{{ ignoring ? issueTypeLabel(ignoring.issueType) : '' }} · {{ ignoring?.objectId }}</p>
          <p class="mt-1 text-muted-foreground">{{ ignoring?.detail }}</p>
        </div>
        <textarea
          v-model="ignoreReason"
          class="mt-3 h-20 w-full rounded-md border border-border bg-card px-2 py-1.5 text-sm"
          placeholder="如：该样品为矿体边界样，超孔深 0.05 m 属测量误差，已现场复核"
        />
        <div class="mt-4 flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="ignoring = null">取消</Button>
          <Button size="sm" :disabled="!ignoreReason.trim()" @click="confirmIgnore">确认忽略</Button>
        </div>
      </DialogContent>
    </DialogRoot>
  </PageSection>
</template>
