<script setup lang="ts">
import { computed, onMounted, watch } from 'vue'
import { ref } from 'vue'
import { useRoute } from 'vue-router'
import { BarChart3, Play, TriangleAlert } from 'lucide-vue-next'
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
  listDatasetsApi,
  listStatsApi,
  runStatsApi,
  type DatasetView,
  type StatItemView,
} from '../api/geo'
import { presentError, type PresentedError } from '../lib/apiError'
import { statFieldLabels, zoneDimLabel } from '../lib/geo'
import { useMine } from '../composables/useMine'
import { hasPermission } from '../stores/session'

/**
 * 基本统计 / 分区统计（PG-26 / PG-27，F-B11 / F-B12）。
 *
 * 同一组件两个路由：
 *   - /geo/stats        → 基本统计（全数据集按元素）
 *   - /geo/stats/zones  → 分区统计（岩性/中段/孔别）
 *
 * 口径提示必须露在页面上：空品位单独计数（不当 0）、只统计参与平均的样品
 * （topgrade_mode NULL 或 cap）。这两条不写清楚，用户会怀疑"均值不对"。
 */

const route = useRoute()
const isZone = computed(() => route.name === 'geo-stats-zones')

const { mineId, error: mineError, ensureMine } = useMine()

const datasets = ref<DatasetView[]>([])
const datasetId = ref(0)
const selectedElements = ref<string[]>([])
const weighted = ref(false)
const zoneDim = ref('lithology')
const items = ref<StatItemView[]>([])
const loading = ref(false)
const running = ref(false)
const pageError = ref<PresentedError | null>(null)

const canRun = computed(() => hasPermission('geo:stat:run'))
const statType = computed(() => (isZone.value ? 'zone' : 'basic'))

const currentDataset = computed(() => datasets.value.find((d) => d.id === datasetId.value))

onMounted(async () => {
  if (await ensureMine()) await loadDatasets()
})

watch(isZone, () => {
  items.value = []
  loadStats()
})

async function loadDatasets() {
  if (!mineId.value) return
  try {
    const { items: ds } = await listDatasetsApi(mineId.value)
    datasets.value = ds
    const first = ds.find((d) => d.datasetType === 'drillhole') ?? ds[0]
    if (first) {
      datasetId.value = first.id
      selectedElements.value = (first.elementCodes ?? []).slice(0, 3)
      await loadStats()
    }
  } catch (e) {
    pageError.value = presentError(e, '数据集加载失败')
  }
}

async function loadStats() {
  if (!mineId.value || !datasetId.value) return
  loading.value = true
  try {
    const { items: list } = await listStatsApi(mineId.value, datasetId.value, statType.value)
    items.value = list
  } catch (e) {
    pageError.value = presentError(e, '统计结果加载失败')
  } finally {
    loading.value = false
  }
}

function changeDataset() {
  selectedElements.value = (currentDataset.value?.elementCodes ?? []).slice(0, 3)
  items.value = []
  loadStats()
}

function toggleElement(code: string) {
  const i = selectedElements.value.indexOf(code)
  if (i >= 0) selectedElements.value.splice(i, 1)
  else selectedElements.value.push(code)
}

async function runStats() {
  if (!mineId.value || !datasetId.value) return
  if (!selectedElements.value.length) {
    toast({ title: '请至少选择一个元素', variant: 'error' })
    return
  }
  running.value = true
  pageError.value = null
  try {
    const res = await runStatsApi(mineId.value, {
      datasetId: datasetId.value,
      elementCodes: selectedElements.value,
      weighted: weighted.value,
      zoneDim: isZone.value ? zoneDim.value : undefined,
    })
    items.value = res.items
    toast({ title: '统计完成', description: `共 ${res.items.length} 组结果`, variant: 'success' })
  } catch (e) {
    pageError.value = presentError(e, '统计失败')
  } finally {
    running.value = false
  }
}

const statKeys = Object.keys(statFieldLabels)

/** 直方图最大值，用于条形高度归一。 */
function maxCount(h: { counts: number[] }): number {
  return Math.max(1, ...h.counts)
}
</script>

<template>
  <PageSection class="flex min-h-0 flex-col overflow-hidden lg:h-full"
    :title="isZone ? '分区统计' : '基本统计'"
    :description="isZone
      ? '按岩性 / 中段 / 孔别分区统计品位分布，用于分区品位对比与圈矿参考。'
      : '全数据集按元素统计均值、中位数、标准差、变化系数与分位数，并给出分布直方图。'"
    bare
  >
    <template #icon>
      <BarChart3 class="h-5 w-5 text-primary" />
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
        <select
          v-if="isZone"
          v-model="zoneDim"
          class="h-8 rounded-md border border-border bg-card px-2 text-xs"
        >
          <option value="lithology">按岩性</option>
          <option value="level">按中段</option>
          <option value="hole_type">按孔别</option>
        </select>
        <label class="flex items-center gap-1 text-xs text-muted-foreground">
          <input v-model="weighted" type="checkbox" />
          按长度加权
        </label>
        <Button v-if="canRun" size="sm" :disabled="running || !datasetId" @click="runStats">
          <Play class="h-3.5 w-3.5" />
          {{ running ? '计算中…' : '重新统计' }}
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
      <p v-if="(mineError || pageError)?.hint?.hint" class="mt-1 text-xs opacity-90">
        {{ (mineError || pageError)?.hint?.hint }}
      </p>
    </div>

    <div v-else class="space-y-4 min-h-0 flex-1 overflow-y-auto px-6 py-4">
      <!-- 元素选择 -->
      <div class="flex flex-wrap items-center gap-1.5">
        <span class="text-xs text-muted-foreground">统计元素</span>
        <Button
          v-for="e in currentDataset?.elementCodes ?? []"
          :key="e"
          size="sm"
          class="h-7 px-2 text-xs"
          :variant="selectedElements.includes(e) ? 'default' : 'outline'"
          @click="toggleElement(e)"
        >
          {{ e }}
        </Button>
        <span v-if="!(currentDataset?.elementCodes ?? []).length" class="text-xs text-muted-foreground">
          该数据集没有配置元素清单
        </span>
      </div>

      <p class="rounded-md bg-muted px-3 py-2 text-[11px] leading-relaxed text-muted-foreground">
        统计口径：① 空品位单独计入「空值数」，<span class="font-medium">不当作 0</span> 参与统计；
        ② 仅统计参与平均的样品（特高品位按 cap 处理后的值，separate/exclude 的不参与）；
        ③ 分位数采用线性插值（等同 PostgreSQL percentile_cont）。
      </p>

      <EmptyState
        v-if="!items.length && !loading"
        title="还没有统计结果"
        :description="canRun ? '选好元素后点右上角「重新统计」。' : '当前账号没有统计权限，请联系管理员。'"
      />

      <div v-else class="space-y-4">
        <!-- 指标总表 -->
        <div class="overflow-x-auto">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead class="w-20">元素</TableHead>
                <TableHead v-if="isZone" class="w-24">分区</TableHead>
                <TableHead v-for="k in statKeys" :key="k" class="text-right">
                  {{ statFieldLabels[k] }}
                </TableHead>
                <TableHead class="w-20 text-right">样本数</TableHead>
                <TableHead class="w-20 text-right">空值数</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="it in items" :key="`${it.elementCode}-${it.zoneCode ?? ''}`">
                <TableCell class="font-mono text-xs font-medium">{{ it.elementCode }}</TableCell>
                <TableCell v-if="isZone" class="text-xs">
                  {{ it.zoneCode || '（未填）' }}
                </TableCell>
                <TableCell
                  v-for="k in statKeys"
                  :key="k"
                  class="text-right tabular-nums text-xs"
                  :class="k === 'mean' ? 'font-medium' : ''"
                >
                  {{ Number((it.stats as any)[k]).toFixed(4) }}
                </TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ it.sampleCount }}</TableCell>
                <TableCell
                  class="text-right tabular-nums text-xs"
                  :class="it.nullCount > 0 ? 'text-destructive' : 'text-muted-foreground'"
                >
                  {{ it.nullCount }}
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>

        <!-- 直方图（基本统计前 3 组） -->
        <div v-if="!isZone" class="grid gap-4 lg:grid-cols-3">
          <div v-for="it in items.slice(0, 3)" :key="it.elementCode" class="rounded-lg border border-border p-3">
            <div class="flex items-center justify-between">
              <span class="font-mono text-sm font-medium">{{ it.elementCode }}</span>
              <Badge variant="outline" class="text-[10px]">
                均值 {{ it.stats.mean.toFixed(3) }}
              </Badge>
            </div>
            <div class="mt-3 flex h-24 items-end gap-[2px]">
              <div
                v-for="(c, i) in it.histogram.counts"
                :key="i"
                class="flex-1 rounded-t bg-primary/70"
                :style="{ height: `${(c / maxCount(it.histogram)) * 100}%` }"
                :title="`≤ ${it.histogram.bins[i].toFixed(3)}：${c} 个`"
              />
            </div>
            <p class="mt-1 flex justify-between text-[10px] text-muted-foreground">
              <span>{{ it.stats.min.toFixed(2) }}</span>
              <span>{{ it.stats.max.toFixed(2) }}</span>
            </p>
          </div>
        </div>

        <p v-if="isZone && items.length" class="text-[11px] text-muted-foreground">
          分区维度：{{ zoneDimLabel(zoneDim) }}。分段品位差异常大时，先回体检页确认岩性/中段编码是否录错。
        </p>
      </div>
    </div>
  </PageSection>
</template>
