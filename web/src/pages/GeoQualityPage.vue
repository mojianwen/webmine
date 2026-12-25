<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ClipboardCheck, Play, TriangleAlert } from 'lucide-vue-next'
import {
  Badge,
  Button,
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
  getQualityApi,
  listDatasetsApi,
  listQualityApi,
  runQualityApi,
  type DatasetView,
  type QualityDetail,
  type QualityReportView,
} from '../api/geo'
import { presentError, type PresentedError } from '../lib/apiError'
import { qualityGrade } from '../lib/geo'
import { useMine } from '../composables/useMine'
import { hasPermission } from '../stores/session'

/**
 * 数据质量报告（PG-29 / F-B14）。
 *
 * 百分制 + 六维指标 + 扣分明细。评分绑数据集版本：
 * 报告标记「已过期」说明版本变过，需要重新生成。
 */

const { mineId, error: mineError, ensureMine } = useMine()

const datasets = ref<DatasetView[]>([])
const datasetId = ref(0)
const reports = ref<QualityReportView[]>([])
const detail = ref<QualityDetail | null>(null)
const loading = ref(false)
const running = ref(false)
const pageError = ref<PresentedError | null>(null)

const canRun = computed(() => hasPermission('geo:quality:run'))

const toneClass: Record<string, string> = {
  good: 'text-primary',
  ok: 'text-foreground',
  warn: 'text-amber-600',
  bad: 'text-destructive',
}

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
      await loadReports()
    }
  } catch (e) {
    pageError.value = presentError(e, '数据集加载失败')
  }
}

async function loadReports() {
  if (!mineId.value || !datasetId.value) return
  loading.value = true
  try {
    const { items } = await listQualityApi(mineId.value, datasetId.value)
    reports.value = items
    if (items.length > 0) await openReport(items[0].id)
    else detail.value = null
  } catch (e) {
    pageError.value = presentError(e, '质量报告加载失败')
  } finally {
    loading.value = false
  }
}

async function openReport(id: number) {
  if (!mineId.value) return
  try {
    detail.value = await getQualityApi(mineId.value, id)
  } catch (e) {
    pageError.value = presentError(e, '报告详情加载失败')
  }
}

function changeDataset() {
  detail.value = null
  loadReports()
}

async function generate() {
  if (!mineId.value || !datasetId.value) return
  running.value = true
  pageError.value = null
  try {
    const res = await runQualityApi(mineId.value, datasetId.value)
    toast({ title: '报告已生成', description: `质量评分 ${res.score.toFixed(1)} 分`, variant: 'success' })
    await loadReports()
  } catch (e) {
    pageError.value = presentError(e, '生成失败')
  } finally {
    running.value = false
  }
}

const dimEntries = computed(() => Object.entries(detail.value?.dims ?? {}))
</script>

<template>
  <PageSection class="flex min-h-0 flex-col overflow-hidden lg:h-full"
    title="数据质量报告"
    description="百分制评分 + 六维指标 + 扣分明细，报告绑定数据集版本，版本变更后自动标记过期。"
    bare
  >
    <template #icon>
      <ClipboardCheck class="h-5 w-5 text-primary" />
    </template>

    <template #actions>
      <div class="flex flex-wrap items-center gap-2">
        <select
          v-model.number="datasetId"
          class="h-8 rounded-md border border-border bg-card px-2 text-xs"
          @change="changeDataset"
        >
          <option v-if="!datasets.length" :value="0">暂无数据集</option>
          <option v-for="d in datasets" :key="d.id" :value="d.id">{{ d.name }}</option>
        </select>
        <Button v-if="canRun" size="sm" :disabled="running || !datasetId" @click="generate">
          <Play class="h-3.5 w-3.5" />
          {{ running ? '生成中…' : '生成报告' }}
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

    <div v-else class="space-y-4 min-h-0 flex-1 overflow-y-auto px-6 py-4">
      <EmptyState
        v-if="!reports.length && !loading"
        title="还没有质量报告"
        :description="canRun ? '点右上角「生成报告」，系统会按六维指标打分。' : '当前账号没有生成权限，请联系管理员。'"
      />

      <template v-else>
        <!-- 报告列表 -->
        <div class="flex flex-wrap items-center gap-2">
          <span class="text-xs text-muted-foreground">历史报告</span>
          <Button
            v-for="r in reports.slice(0, 8)"
            :key="r.id"
            size="sm"
            class="h-7 px-2 text-xs"
            :variant="detail?.report.id === r.id ? 'default' : 'outline'"
            @click="openReport(r.id)"
          >
            #{{ r.id }} · {{ r.score.toFixed(1) }} 分
            <span v-if="r.isStale" class="ml-1 text-[10px] text-destructive">已过期</span>
          </Button>
        </div>

        <!-- 详情 -->
        <div v-if="detail" class="grid gap-4 lg:grid-cols-3">
          <!-- 总分 -->
          <div class="rounded-lg border border-border p-4 text-center">
            <p class="text-xs text-muted-foreground">综合质量评分</p>
            <p class="mt-2 text-5xl font-semibold tabular-nums" :class="toneClass[qualityGrade(detail.report.score).tone]">
              {{ detail.report.score.toFixed(1) }}
            </p>
            <Badge class="mt-2" variant="outline">{{ qualityGrade(detail.report.score).label }}</Badge>
            <p class="mt-3 text-[11px] text-muted-foreground">
              版本 #{{ detail.report.datasetVersionId }} ·
              {{ detail.report.createdAt.slice(0, 16).replace('T', ' ') }}
            </p>
            <p v-if="detail.report.isStale" class="mt-1 text-[11px] text-destructive">
              数据集版本已变更，本报告已过期，请重新生成
            </p>
          </div>

          <!-- 六维 -->
          <div class="rounded-lg border border-border p-4 lg:col-span-2">
            <p class="text-xs font-medium text-muted-foreground">六维指标</p>
            <div class="mt-3 space-y-2.5">
              <div v-for="[dim, val] in dimEntries" :key="dim">
                <div class="flex items-center justify-between text-xs">
                  <span>{{ dim }}</span>
                  <span class="tabular-nums font-medium">{{ Number(val).toFixed(1) }}</span>
                </div>
                <div class="mt-1 h-2 w-full overflow-hidden rounded-full bg-muted">
                  <div
                    class="h-full rounded-full"
                    :class="val >= 85 ? 'bg-primary' : val >= 60 ? 'bg-amber-500' : 'bg-destructive'"
                    :style="{ width: `${Math.max(2, Number(val))}%` }"
                  />
                </div>
              </div>
            </div>
          </div>
        </div>

        <!-- 扣分明细 -->
        <div v-if="detail?.deductions?.length" class="rounded-lg border border-border p-4">
          <p class="text-xs font-medium text-muted-foreground">扣分明细（做了什么扣多少分）</p>
          <Table class="mt-2">
            <TableHeader>
              <TableRow>
                <TableHead class="w-36">维度</TableHead>
                <TableHead class="w-48">问题</TableHead>
                <TableHead>说明</TableHead>
                <TableHead class="w-24 text-right">扣分</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="(d, i) in detail.deductions" :key="i">
                <TableCell class="text-xs">{{ d.dim }}</TableCell>
                <TableCell class="text-xs">{{ d.item }}</TableCell>
                <TableCell class="text-xs text-muted-foreground">{{ d.reason }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs text-destructive">-{{ d.points.toFixed(2) }}</TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
      </template>
    </div>
  </PageSection>
</template>
