<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { Layers, RefreshCw, Scissors, TriangleAlert } from 'lucide-vue-next'
import {
  Badge,
  Button,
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
  createSectionSeriesApi,
  listSectionSeriesApi,
  listSectionsApi,
  listCutoffSchemesApi,
  type CutoffSchemeView,
  type SectionSeriesView,
  type SectionView,
} from '../api/reserve'
import { listDatasetsApi, listVersionsApi, type DatasetVersionView, type DatasetView } from '../api/geo'
import { listProjectsApi, type ProjectView } from '../api/project'
import { useMine } from '../composables/useMine'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import { hasPermission } from '../stores/session'
import {
  formatArea,
  formatDepth,
  sectionClosedText,
  sectionCountOf,
  sectionDirectionLabel,
} from '../lib/reserve'

/**
 * 断面系列管理（PG-46 / F-C13 / API-110、111）。
 *
 * 这一页真正要防的错不是"少填一个参数"，而是**断面线没切穿矿体**：
 * 线太短会切不到边部矿体，该断面面积偏小，两断面之间的体积就少一块——
 * 而面积、间距、公式全都"正确"，计算书上完全看不出来。所以：
 *   - 范围优先取块段边界（没有块段才退回钻孔孔口包络框），后者要显式提示；
 *   - 切完之后把每条断面的位置线段、面积、轮廓数摊开给用户核对；
 *   - 条数在提交前就先算出来（间距单位填错的典型表现是"将切出 30000 条"）。
 */

const { mineId, error: mineError, ensureMine } = useMine()

const projects = ref<ProjectView[]>([])
const projectId = ref(0)
const datasets = ref<DatasetView[]>([])
const versions = ref<DatasetVersionView[]>([])
const schemes = ref<CutoffSchemeView[]>([])

const series = ref<SectionSeriesView[]>([])
const activeSeriesId = ref(0)
const sections = ref<SectionView[]>([])

const loading = ref(false)
const creating = ref(false)
const pageError = ref<PresentedError | null>(null)
const warnings = ref<string[]>([])

const form = ref({
  name: '主断面系列',
  directionMode: 'azimuth',
  azimuth: 90,
  spacing: 50,
  startStation: 0,
  endStation: 1500,
  cutThickness: 3,
  datasetId: 0,
  datasetVersionId: 0,
})

const canWrite = computed(() => hasPermission('res:section:update'))

const usableVersions = computed(() => versions.value.filter((v) => v.status !== 'draft'))

/** 提交前就能算出会切出几条——间距单位填错（把 50 m 填成 0.5）时这里会是个天文数字。 */
const plannedCount = computed(() =>
  sectionCountOf(form.value.startStation, form.value.endStation, form.value.spacing),
)

const readyIssue = computed<string | null>(() => {
  if (!projectId.value) return '请先选储量项目'
  if (!form.value.name.trim()) return '请给系列起个名字（报告上会引用它）'
  if (!form.value.datasetVersionId) return '请锁定数据集版本——否则断面切的是哪一版数据说不清'
  if (form.value.azimuth < 0 || form.value.azimuth >= 360) return '方位角必须落在 [0, 360) 度'
  if (!(form.value.spacing > 0)) return '断面间距必须大于 0'
  if (!(form.value.endStation > form.value.startStation)) return '终止桩号必须大于起始桩号'
  if (plannedCount.value < 2) return '按当前参数只能切出 1 条断面，无法积分（至少 2 条）'
  if (plannedCount.value > 500) return `会切出 ${plannedCount.value} 条断面，超过单次上限 500 条——先确认间距单位是不是米`
  if (!(form.value.cutThickness > 0)) return '切图厚度必须大于 0（默认 3 m）'
  return null
})

const activeSeries = computed(() => series.value.find((s) => s.id === activeSeriesId.value) ?? null)
const closedCountOfActive = computed(() => sections.value.filter((s) => s.isClosed).length)

onMounted(async () => {
  if (await ensureMine()) await loadProjects()
})

async function loadProjects() {
  if (!mineId.value) return
  try {
    const { items } = await listProjectsApi(mineId.value, { projectType: 'reserve', size: 100 })
    projects.value = items
    const first = items[0]
    if (first) {
      projectId.value = first.id
      await loadProjectScope()
    }
  } catch (e) {
    pageError.value = presentError(e, '项目加载失败')
  }
}

async function loadProjectScope() {
  warnings.value = []
  sections.value = []
  activeSeriesId.value = 0
  await Promise.all([loadDatasets(), loadSeries(), loadSchemes()])
}

async function loadSchemes() {
  if (!mineId.value || !projectId.value) return
  try {
    const { items } = await listCutoffSchemesApi(mineId.value, projectId.value)
    schemes.value = items
  } catch {
    schemes.value = []
  }
}

async function loadDatasets() {
  if (!mineId.value) return
  try {
    const { items } = await listDatasetsApi(mineId.value)
    datasets.value = items.filter((d) => d.datasetType === 'drillhole')
    const first = datasets.value[0]
    if (first) {
      form.value.datasetId = first.id
      await loadVersions()
    }
  } catch {
    datasets.value = []
  }
}

async function loadVersions() {
  if (!mineId.value || !form.value.datasetId) return
  form.value.datasetVersionId = 0
  try {
    const { items } = await listVersionsApi(mineId.value, form.value.datasetId)
    versions.value = items
    form.value.datasetVersionId = usableVersions.value[0]?.id ?? 0
  } catch {
    versions.value = []
  }
}

async function loadSeries() {
  if (!mineId.value || !projectId.value) return
  loading.value = true
  pageError.value = null
  try {
    const { items } = await listSectionSeriesApi(mineId.value, projectId.value)
    series.value = items
    if (items.length) {
      const keep = items.find((s) => s.id === activeSeriesId.value)
      await selectSeries(keep ?? items[0])
    }
  } catch (e) {
    pageError.value = presentError(e, '断面系列加载失败')
  } finally {
    loading.value = false
  }
}

async function selectSeries(s: SectionSeriesView) {
  activeSeriesId.value = s.id
  if (!mineId.value) return
  try {
    const { items } = await listSectionsApi(mineId.value, s.id)
    sections.value = items
  } catch (e) {
    sections.value = []
    toast({ title: '断面加载失败', description: toastText(e, '断面加载失败'), variant: 'error' })
  }
}

async function doCreate() {
  if (!mineId.value || readyIssue.value) {
    toast({ title: '还不能切制', description: readyIssue.value ?? '', variant: 'error' })
    return
  }
  creating.value = true
  warnings.value = []
  try {
    const res = await createSectionSeriesApi(mineId.value, {
      projectId: projectId.value,
      name: form.value.name.trim(),
      directionMode: form.value.directionMode,
      azimuth: form.value.azimuth,
      spacing: form.value.spacing,
      startStation: form.value.startStation,
      endStation: form.value.endStation,
      cutThickness: form.value.cutThickness,
      datasetVersionId: form.value.datasetVersionId,
    })
    warnings.value = res.warnings
    toast({
      title: `已切出 ${res.sections.length} 条断面`,
      description: `系列 ${res.series.code}，用时 ${res.elapsedMs} ms`,
      variant: 'success',
    })
    await loadSeries()
  } catch (e) {
    toast({ title: '切制失败', description: toastText(e, '切制失败'), variant: 'error' })
  } finally {
    creating.value = false
  }
}
</script>

<template>
  <PageSection class="flex min-h-0 flex-col overflow-hidden lg:h-full"
    title="断面系列管理"
    description="按方位与间距批量切制断面线。切完每条断面都要画矿体轮廓才能积分；范围优先取块段边界，避免断面线太短切不到边部矿体。"
    bare
  >
    <template #icon>
      <Layers class="h-5 w-5 text-primary" />
    </template>

    <template #actions>
      <div class="flex flex-wrap items-center gap-2">
        <select
          v-model.number="projectId"
          class="h-8 rounded-md border border-border bg-card px-2 text-xs"
          @change="loadProjectScope"
        >
          <option v-if="!projects.length" :value="0">暂无储量项目</option>
          <option v-for="p in projects" :key="p.id" :value="p.id">{{ p.name }}</option>
        </select>
        <Button variant="outline" size="sm" :disabled="loading" @click="loadSeries">
          <RefreshCw class="h-3.5 w-3.5" />
          刷新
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

    <div v-else class="grid min-h-0 flex-1 grid-cols-1 gap-4 overflow-y-auto px-6 py-4 lg:grid-cols-[340px_1fr]">
      <!-- 左：切制参数 -->
      <div class="space-y-3">
        <div class="rounded-lg border border-border p-3">
          <p class="text-xs font-medium">切制参数</p>

          <label class="mt-2 block text-xs">
            <span class="text-muted-foreground">系列名称</span>
            <Input v-model="form.name" class="mt-1 h-8 text-xs" placeholder="主断面系列" />
          </label>

          <div class="mt-2 grid grid-cols-2 gap-2">
            <label class="block text-xs">
              <span class="text-muted-foreground">定位方式</span>
              <select
                v-model="form.directionMode"
                class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
              >
                <option value="azimuth">按方位等间距</option>
                <option value="explore_line">沿勘探线</option>
                <option value="manual">手工布设</option>
              </select>
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">方位角（°）</span>
              <Input v-model.number="form.azimuth" type="number" step="1" class="mt-1 h-8 text-xs" />
            </label>
          </div>

          <div class="mt-2 grid grid-cols-3 gap-2">
            <label class="block text-xs">
              <span class="text-muted-foreground">间距（m）</span>
              <Input v-model.number="form.spacing" type="number" step="1" class="mt-1 h-8 text-xs" />
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">起始桩号</span>
              <Input v-model.number="form.startStation" type="number" step="10" class="mt-1 h-8 text-xs" />
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">终止桩号</span>
              <Input v-model.number="form.endStation" type="number" step="10" class="mt-1 h-8 text-xs" />
            </label>
          </div>

          <label class="mt-2 block text-xs">
            <span class="text-muted-foreground">切图厚度（m，纳入工程的带宽）</span>
            <Input v-model.number="form.cutThickness" type="number" step="0.5" class="mt-1 h-8 text-xs" />
          </label>

          <div class="mt-2 grid grid-cols-2 gap-2">
            <label class="block text-xs">
              <span class="text-muted-foreground">数据集</span>
              <select
                v-model.number="form.datasetId"
                class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
                @change="loadVersions"
              >
                <option v-if="!datasets.length" :value="0">暂无钻孔库</option>
                <option v-for="d in datasets" :key="d.id" :value="d.id">{{ d.name }}</option>
              </select>
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">数据版本</span>
              <select
                v-model.number="form.datasetVersionId"
                class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
              >
                <option v-if="!usableVersions.length" :value="0">暂无已提交版本</option>
                <option v-for="v in usableVersions" :key="v.id" :value="v.id">v{{ v.versionNo }}</option>
              </select>
            </label>
          </div>

          <div class="mt-2 rounded-md border border-border/70 bg-muted/30 px-2 py-1.5 text-[11px]">
            将切出 <span class="font-semibold tabular-nums">{{ plannedCount }}</span> 条断面，
            断面号 {{ form.startStation }}线 ~ {{ form.endStation }}线，
            共 {{ schemes.length }} 个指标方案可选。
          </div>

          <p v-if="readyIssue" class="mt-1 text-[11px] text-amber-600">{{ readyIssue }}</p>
          <div v-else class="mt-1 text-[11px] text-emerald-600">参数检查通过</div>

          <Button
            v-if="canWrite"
            class="mt-2 w-full"
            size="sm"
            :disabled="creating || !!readyIssue"
            @click="doCreate"
          >
            <Scissors class="h-3.5 w-3.5" />
            {{ creating ? '切制中…' : '切制断面' }}
          </Button>
          <p v-else class="mt-2 text-[11px] text-muted-foreground">
            当前账号只有查看权限（res:section:read），切制需要 res:section:update。
          </p>
        </div>

        <div
          v-for="(w, i) in warnings"
          :key="i"
          class="rounded-lg border border-amber-500/40 bg-amber-500/5 px-3 py-1.5 text-[11px]"
        >
          {{ w }}
        </div>

        <div class="rounded-lg border border-border p-3">
          <p class="text-xs font-medium">已有系列（{{ series.length }}）</p>
          <div class="mt-2 space-y-1">
            <button
              v-for="s in series"
              :key="s.id"
              class="w-full rounded px-2 py-1.5 text-left text-[11px] hover:bg-muted"
              :class="s.id === activeSeriesId ? 'bg-muted' : ''"
              @click="selectSeries(s)"
            >
              <span class="flex items-center justify-between">
                <span class="font-mono font-medium">{{ s.code }}</span>
                <Badge variant="outline" class="text-[9px]">{{ sectionDirectionLabel(s.directionMode) }}</Badge>
              </span>
              <span class="mt-0.5 block text-muted-foreground">
                {{ s.name }} · 方位 {{ s.azimuth }}° · 间距 {{ s.spacing }} m · {{ s.sectionCount }} 条
              </span>
            </button>
            <p v-if="!series.length" class="text-[11px] text-muted-foreground">
              这个项目还没有断面系列。左侧填好参数点「切制断面」。
            </p>
          </div>
        </div>
      </div>

      <!-- 右：断面清单 -->
      <div class="space-y-3">
        <EmptyState
          v-if="!activeSeries"
          title="还没有选中系列"
          description="左侧切制一个新系列，或点选已有系列，这里会列出每条断面的桩号、面积、轮廓数与闭合状态。"
        />

        <template v-else>
          <div class="grid grid-cols-2 gap-2 md:grid-cols-4">
            <div class="rounded-lg border border-border p-2">
              <p class="text-[11px] text-muted-foreground">断面条数</p>
              <p class="text-lg font-semibold tabular-nums">{{ activeSeries.sectionCount }}</p>
            </div>
            <div class="rounded-lg border border-border p-2">
              <p class="text-[11px] text-muted-foreground">已画轮廓</p>
              <p class="text-lg font-semibold tabular-nums">{{ closedCountOfActive }}</p>
            </div>
            <div class="rounded-lg border border-border p-2">
              <p class="text-[11px] text-muted-foreground">净面积合计</p>
              <p class="text-lg font-semibold tabular-nums">{{ formatArea(activeSeries.areaTotal) }}</p>
            </div>
            <div class="rounded-lg border border-border p-2">
              <p class="text-[11px] text-muted-foreground">切图厚度</p>
              <p class="text-lg font-semibold tabular-nums">{{ activeSeries.cutThickness }} m</p>
            </div>
          </div>

          <p class="rounded-lg border border-border px-3 py-1.5 text-[11px] text-muted-foreground">
            {{ sectionClosedText({ ...activeSeries, closedCount: closedCountOfActive }) }}
          </p>

          <Table>
            <TableHeader>
              <TableRow>
                <TableHead class="w-24">断面号</TableHead>
                <TableHead class="w-20 text-right">桩号</TableHead>
                <TableHead class="w-28 text-right">净面积</TableHead>
                <TableHead class="w-16 text-right">轮廓</TableHead>
                <TableHead class="w-20">状态</TableHead>
                <TableHead class="w-20">方位</TableHead>
                <TableHead>位置线</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="s in sections" :key="s.id">
                <TableCell class="font-mono text-[11px]">{{ s.sectionNo }}</TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">{{ formatDepth(s.station) }}</TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">
                  {{ s.polygonCount ? formatArea(s.areaTotal) : '无矿' }}
                </TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">{{ s.polygonCount }}</TableCell>
                <TableCell>
                  <Badge :variant="s.isClosed ? 'default' : 'outline'" class="text-[9px]">
                    {{ s.polygonCount === 0 ? '未画（按无矿）' : s.isClosed ? '已闭合' : '未闭合' }}
                  </Badge>
                  <Badge v-if="s.isExtrapolated" variant="outline" class="ml-1 text-[9px]">外推</Badge>
                </TableCell>
                <TableCell class="text-[10px] text-muted-foreground">{{ s.azimuth }}°</TableCell>
                <TableCell class="truncate font-mono text-[9px] text-muted-foreground" :title="s.trace">
                  {{ s.trace }}
                </TableCell>
              </TableRow>
              <TableRow v-if="!sections.length">
                <TableCell colspan="7" class="text-xs text-muted-foreground">该系列下没有断面</TableCell>
              </TableRow>
            </TableBody>
          </Table>

          <p class="text-[11px] text-muted-foreground">
            下一步：到「断面编辑」（PG-47）逐条画矿体轮廓 → 到「断面法计算」（PG-48）逐段积分。
          </p>
        </template>
      </div>
    </div>
  </PageSection>
</template>
