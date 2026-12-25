<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { Calculator, TriangleAlert, RefreshCw } from 'lucide-vue-next'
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
  calcBlocksApi,
  getBlockCalcApi,
  listBlocksApi,
  listCalcChainsApi,
  listCutoffSchemesApi,
  type BlockCalcResult,
  type BlockView,
  type CalcChainView,
  type CutoffSchemeView,
} from '../api/reserve'
import { listDatasetsApi, listVersionsApi, type DatasetVersionView, type DatasetView } from '../api/geo'
import { listProjectsApi, type ProjectView } from '../api/project'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import {
  blockAreaTypeLabel,
  blockThicknessSourceLabel,
  densityModeLabel,
  formatArea,
  formatGrade,
  formatMetal,
  formatTonnage,
  formatVolume,
  pairingIssue,
  reserveCategoryLabel,
  thicknessTypeLabel,
  blockCalcStatusLabel,
} from '../lib/reserve'
import { useMine } from '../composables/useMine'
import { hasPermission } from '../stores/session'

/**
 * 块段计算（PG-44 / F-C10 / ALG-10、ALG-15 / API-106、108）。
 *
 * 这一页的核心不是"点一下算出来"，而是**把口径写在界面上**：
 *   - 面积口径与厚度口径必须配对（水平面积×垂直厚度 / 垂直投影面积×水平厚度 / 真面积×真厚度），
 *     配错时体积会错 30%~200% 且数字看上去很正常，所以前端先拦、后端再硬拦；
 *   - 厚度来源决定这块储量"可不可信"，实测还是手填必须留痕（落 thickness_source）；
 *   - 计算前必须先选数据集版本——储量数字必须能回答"算的是哪个版本的数据"（BR-01）。
 */

const { mineId, error: mineError, ensureMine } = useMine()

const projects = ref<ProjectView[]>([])
const projectId = ref(0)
const schemes = ref<CutoffSchemeView[]>([])
const datasets = ref<DatasetView[]>([])
const versions = ref<DatasetVersionView[]>([])
const chains = ref<CalcChainView[]>([])

const blocks = ref<BlockView[]>([])
const selected = ref<number[]>([])
const loading = ref(false)
const pageError = ref<PresentedError | null>(null)

const calcForm = ref({
  cutoffSchemeId: 0,
  datasetId: 0,
  datasetVersionId: 0,
  elementCode: '',
  projectionType: 'horizontal',
  thicknessType: 'vertical',
  oreDip: 30,
  oreDipDirection: '' as number | '',
  densityMode: 'lith_avg',
  densityValue: 2.7,
  thicknessSource: 'measured_avg',
  manualThickness: 0,
  reuseChainId: 0,
})

const calculating = ref(false)
const result = ref<BlockCalcResult | null>(null)

const canRun = computed(() => hasPermission('res:block:run'))

/** 口径配对自检：这是本页最重要的一条前端护栏。 */
const pairIssue = computed(() => pairingIssue(calcForm.value.projectionType, calcForm.value.thicknessType))

const usableVersions = computed(() => versions.value.filter((v) => v.status !== 'draft'))

const selectedBlocks = computed(() => blocks.value.filter((b) => selected.value.includes(b.id)))
const selectedArea = computed(() =>
  selectedBlocks.value.reduce((s, b) => s + (b.areaHorizontal ?? 0), 0),
)

const readyIssue = computed<string | null>(() => {
  if (!projectId.value) return '请先选储量项目'
  if (!calcForm.value.cutoffSchemeId) return '请选圈矿方案'
  if (!calcForm.value.datasetVersionId) return '请选数据集版本'
  if (!selected.value.length) return '请勾选要计算的块段'
  if (pairIssue.value) return pairIssue.value
  if (!(calcForm.value.oreDip > 0 && calcForm.value.oreDip < 90)) return '矿体倾角必须严格介于 0° 与 90° 之间'
  const { oreDipDirection, thicknessSource } = calcForm.value
  if (thicknessSource !== 'manual' && oreDipDirection !== '' && !(oreDipDirection >= 0 && oreDipDirection < 360)) {
    return '矿体倾向必须在 0° 至 360° 之间，不含 360°'
  }
  if (calcForm.value.thicknessSource === 'manual' && !(calcForm.value.manualThickness > 0)) {
    return '厚度来源选了「手工填」，必须给出手工厚度'
  }
  if (calcForm.value.densityMode === 'manual' && !(calcForm.value.densityValue > 1 && calcForm.value.densityValue < 5)) {
    return '手工体重必须在 1.0~5.0 t/m³ 之间（填 2700 多半是 kg/m³）'
  }
  return null
})

onMounted(async () => {
  if (await ensureMine()) await loadProjects()
})

async function loadProjects() {
  if (!mineId.value) return
  try {
    const { items } = await listProjectsApi(mineId.value, { projectType: 'reserve', size: 100 })
    projects.value = items
    if (items.length) {
      projectId.value = items[0].id
      await loadProjectScope()
    }
  } catch (e) {
    pageError.value = presentError(e, '项目加载失败')
  }
}

async function loadProjectScope() {
  calcForm.value.oreDipDirection = ''
  await Promise.all([loadSchemes(), loadDatasets(), loadChains(), load()])
}

async function loadSchemes() {
  if (!mineId.value || !projectId.value) return
  try {
    const { items } = await listCutoffSchemesApi(mineId.value, projectId.value)
    schemes.value = items
    const current = items.find((s) => s.isCurrent) ?? items[0]
    if (current) {
      calcForm.value.cutoffSchemeId = current.id
      calcForm.value.elementCode = current.elementCode
      calcForm.value.oreDip = current.oreDip
      calcForm.value.densityMode = current.densityMode || 'lith_avg'
      if (current.densityValue) calcForm.value.densityValue = current.densityValue
    }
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
      calcForm.value.datasetId = first.id
      await loadVersions()
    }
  } catch {
    datasets.value = []
  }
}

async function loadVersions() {
  if (!mineId.value || !calcForm.value.datasetId) return
  calcForm.value.datasetVersionId = 0
  try {
    const { items } = await listVersionsApi(mineId.value, calcForm.value.datasetId)
    versions.value = items
    calcForm.value.datasetVersionId = usableVersions.value[0]?.id ?? 0
  } catch {
    versions.value = []
  }
}

async function loadChains() {
  if (!mineId.value || !projectId.value) return
  try {
    const { items } = await listCalcChainsApi(mineId.value, projectId.value, 20, 'block')
    chains.value = items
  } catch {
    chains.value = []
  }
}

async function load() {
  if (!mineId.value || !projectId.value) return
  loading.value = true
  pageError.value = null
  try {
    const res = await listBlocksApi(mineId.value, { projectId: projectId.value, size: 500 })
    blocks.value = res.items ?? []
    // 默认全选「待计算」的块段：算过的再算一遍没有意义（除非用户手动勾）
    selected.value = blocks.value.filter((b) => b.calcStatus !== 'calculated').map((b) => b.id)
    if (!selected.value.length) selected.value = blocks.value.map((b) => b.id)
  } catch (e) {
    pageError.value = presentError(e, '块段加载失败')
  } finally {
    loading.value = false
  }
}

function changeProject() {
  result.value = null
  loadProjectScope()
}

function toggle(id: number) {
  const i = selected.value.indexOf(id)
  if (i >= 0) selected.value.splice(i, 1)
  else selected.value.push(id)
}

function toggleAll() {
  selected.value = selected.value.length === blocks.value.length ? [] : blocks.value.map((b) => b.id)
}

async function doCalc() {
  if (!mineId.value || readyIssue.value) {
    toast({ title: '还不能计算', description: readyIssue.value ?? '', variant: 'error' })
    return
  }
  calculating.value = true
  try {
    const res = await calcBlocksApi(mineId.value, {
      projectId: projectId.value,
      blockIds: selected.value,
      datasetVersionId: calcForm.value.datasetVersionId,
      cutoffSchemeId: calcForm.value.cutoffSchemeId,
      thicknessType: calcForm.value.thicknessType,
      projectionType: calcForm.value.projectionType,
      oreDip: calcForm.value.oreDip,
      oreDipDirection: calcForm.value.thicknessSource === 'manual' || calcForm.value.oreDipDirection === ''
        ? undefined : calcForm.value.oreDipDirection,
      densityMode: calcForm.value.densityMode,
      densityValue: calcForm.value.densityMode === 'manual' ? calcForm.value.densityValue : undefined,
      elementCode: calcForm.value.elementCode || undefined,
      thicknessSource: calcForm.value.thicknessSource,
      manualThickness: calcForm.value.thicknessSource === 'manual' ? calcForm.value.manualThickness : undefined,
    })
    result.value = { ...res, items: res.items ?? [], warnings: res.warnings ?? [] }
    toast({
      title: `已计算 ${res.summary.blockCount} 个块段`,
      description: `吨位 ${formatTonnage(res.summary.totalTonnage)}，计算链 ${res.chainId}`,
      variant: 'success',
    })
    await Promise.all([load(), loadChains()])
  } catch (e) {
    toast({ title: '计算失败', description: toastText(e, '计算失败'), variant: 'error' })
  } finally {
    calculating.value = false
  }
}

/** 载入历史计算链的结果（API-108），用于对比"改了参数后再算一遍"。 */
async function loadChainResult(c: CalcChainView) {
  if (!mineId.value) return
  try {
    const res = await getBlockCalcApi(mineId.value, c.id)
    result.value = res
    toast({ title: `已载入计算链 ${c.code}`, description: `共 ${res.items.length} 条块段结果`, variant: 'success' })
  } catch (e) {
    toast({ title: '载入失败', description: toastText(e, '载入失败'), variant: 'error' })
  }
}
</script>

<template>
  <PageSection class="flex min-h-0 flex-col overflow-hidden lg:h-full"
    title="块段计算"
    description="面积 × 配套厚度 = 体积，× 体重 = 吨位，× 品位 × 系数 = 金属量。口径必须配对，配错的体积会错 30%~200% 却看不出来。"
    bare
  >
    <template #icon>
      <Calculator class="h-5 w-5 text-primary" />
    </template>

    <template #actions>
      <div class="flex flex-wrap items-center gap-2">
        <select
          v-model.number="projectId"
          class="h-8 rounded-md border border-border bg-card px-2 text-xs"
          @change="changeProject"
        >
          <option v-if="!projects.length" :value="0">暂无储量项目</option>
          <option v-for="p in projects" :key="p.id" :value="p.id">{{ p.name }}</option>
        </select>
        <Button v-if="canRun" size="sm" :disabled="calculating || !!readyIssue" @click="doCalc">
          <Calculator class="h-3.5 w-3.5" />
          {{ calculating ? '计算中…' : '开始计算' }}
        </Button>
        <Button variant="outline" size="sm" :disabled="loading" @click="load">
          <RefreshCw class="h-3.5 w-3.5" />
          刷新块段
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

    <div v-else class="grid min-h-0 flex-1 grid-cols-1 gap-4 overflow-y-auto px-6 py-4 lg:grid-cols-[320px_1fr]">
      <!-- 左：口径 -->
      <div class="space-y-3">
        <div class="rounded-lg border border-border p-3">
          <p class="text-xs font-medium">计算口径</p>

          <label class="mt-2 block text-xs">
            <span class="text-muted-foreground">圈矿方案</span>
            <select
              v-model.number="calcForm.cutoffSchemeId"
              @change="calcForm.oreDipDirection = ''"
              class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
            >
              <option v-if="!schemes.length" :value="0">暂无方案</option>
              <option v-for="s in schemes" :key="s.id" :value="s.id">
                {{ s.code }}{{ s.isCurrent ? '（当前）' : '' }}
              </option>
            </select>
          </label>

          <div class="mt-2 grid grid-cols-2 gap-2">
            <label class="block text-xs">
              <span class="text-muted-foreground">数据集</span>
              <select
                v-model.number="calcForm.datasetId"
                class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
                @change="loadVersions"
              >
                <option v-if="!datasets.length" :value="0">暂无钻孔库</option>
                <option v-for="d in datasets" :key="d.id" :value="d.id">{{ d.name }}</option>
              </select>
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">版本</span>
              <select
                v-model.number="calcForm.datasetVersionId"
                class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
              >
                <option v-if="!usableVersions.length" :value="0">暂无已提交版本</option>
                <option v-for="v in usableVersions" :key="v.id" :value="v.id">v{{ v.versionNo }}</option>
              </select>
            </label>
          </div>

          <div class="mt-2 grid grid-cols-2 gap-2">
            <label class="block text-xs">
              <span class="text-muted-foreground">面积口径</span>
              <select
                v-model="calcForm.projectionType"
                class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
              >
                <option value="horizontal">水平投影</option>
                <option value="vertical_long">垂直纵投影</option>
                <option value="vertical_cross">垂直横投影</option>
              </select>
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">厚度口径</span>
              <select
                v-model="calcForm.thicknessType"
                class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
              >
                <option value="vertical">垂直厚度</option>
                <option value="horizontal">水平厚度</option>
                <option value="true">真厚度</option>
              </select>
            </label>
          </div>
          <p v-if="pairIssue" class="mt-1 rounded-md border border-destructive/40 bg-destructive/5 px-2 py-1 text-[11px] text-destructive">
            {{ pairIssue }}
          </p>
          <p v-else class="mt-1 text-[11px] text-muted-foreground">
            {{ blockAreaTypeLabel(calcForm.projectionType) }} × {{ thicknessTypeLabel(calcForm.thicknessType) }}，配套正确
          </p>

          <div class="mt-2 grid grid-cols-2 gap-2">
            <label class="block text-xs">
              <span class="text-muted-foreground">矿体倾角（°）</span>
              <Input v-model.number="calcForm.oreDip" type="number" step="0.5" class="mt-1 h-8 text-xs" />
            </label>
            <label v-if="calcForm.thicknessSource !== 'manual'" class="block text-xs">
              <span class="text-muted-foreground">矿体倾向（°，斜孔必填）</span>
              <Input v-model.number="calcForm.oreDipDirection" type="number" min="0" step="any" placeholder="正北 0°，正东 90°" class="mt-1 h-8 text-xs" />
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">品位元素</span>
              <Input v-model="calcForm.elementCode" class="mt-1 h-8 text-xs" placeholder="Au" />
            </label>
          </div>

          <div class="mt-2 grid grid-cols-2 gap-2">
            <label class="block text-xs">
              <span class="text-muted-foreground">厚度来源</span>
              <select
                v-model="calcForm.thicknessSource"
                class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
              >
                <option value="measured_avg">矿段实测平均</option>
                <option value="manual">手工填写</option>
                <option value="extrapolated">外推借用邻块</option>
              </select>
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">
                {{ calcForm.thicknessSource === 'manual' ? '手工厚度（m，必填）' : '手工厚度（备用）' }}
              </span>
              <Input v-model.number="calcForm.manualThickness" type="number" step="0.01" class="mt-1 h-8 text-xs" />
            </label>
          </div>

          <div class="mt-2 grid grid-cols-2 gap-2">
            <label class="block text-xs">
              <span class="text-muted-foreground">体重方式</span>
              <select
                v-model="calcForm.densityMode"
                class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
              >
                <option value="sample">按样品实测</option>
                <option value="lith_avg">按岩性平均</option>
                <option value="mine_avg">按矿山平均</option>
                <option value="manual">手工指定</option>
              </select>
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">
                {{ calcForm.densityMode === 'manual' ? '体重（t/m³，必填）' : '体重（仅手工用）' }}
              </span>
              <Input v-model.number="calcForm.densityValue" type="number" step="0.01" class="mt-1 h-8 text-xs" />
            </label>
          </div>

          <p v-if="readyIssue" class="mt-2 text-[11px] text-amber-600">{{ readyIssue }}</p>
        </div>

        <div class="rounded-lg border border-border p-3">
          <p class="text-xs font-medium">
            参与计算的块段（{{ selected.length }}/{{ blocks.length }}，面积 {{ formatArea(selectedArea) }}）
          </p>
          <div class="mt-2 max-h-56 space-y-1 overflow-auto">
            <label v-if="blocks.length" class="flex items-center gap-2 text-[11px]">
              <input
                type="checkbox"
                :checked="selected.length === blocks.length"
                @change="toggleAll"
              />
              <span class="text-muted-foreground">全选</span>
            </label>
            <label v-for="b in blocks" :key="b.id" class="flex items-center gap-2 text-[11px]">
              <input type="checkbox" :checked="selected.includes(b.id)" @change="toggle(b.id)" />
              <span class="font-mono">{{ b.blockNo }}</span>
              <span class="text-muted-foreground">{{ formatArea(b.areaHorizontal) }}</span>
              <Badge :variant="b.calcStatus === 'calculated' ? 'default' : 'outline'" class="text-[9px]">
                {{ blockCalcStatusLabel(b.calcStatus) }}
              </Badge>
            </label>
            <p v-if="!blocks.length" class="text-[11px] text-muted-foreground">
              还没有块段，请先到「块段划分工作台」划块。
            </p>
          </div>
        </div>

        <div v-if="chains.length" class="rounded-lg border border-border p-3">
          <p class="text-xs font-medium">历史计算链（点一下载入结果）</p>
          <div class="mt-2 space-y-1">
            <button
              v-for="c in chains"
              :key="c.id"
              class="flex w-full items-center justify-between rounded px-1 py-1 text-[11px] hover:bg-muted"
              @click="loadChainResult(c)"
            >
              <span class="font-mono">{{ c.code }}</span>
              <span class="text-muted-foreground">
                {{ thicknessTypeLabel(c.thicknessType) }}/{{ densityModeLabel(c.densityMode) }}
              </span>
            </button>
          </div>
        </div>
      </div>

      <!-- 右：结果 -->
      <div class="space-y-3">
        <EmptyState
          v-if="!result"
          title="还没有计算结果"
          description="左侧选好口径与块段后点「开始计算」。算完这里会给出总吨位、平均品位、分类别/分中段小计，以及每块的五步推导。"
        />

        <template v-else>
          <div class="grid grid-cols-2 gap-2 md:grid-cols-4">
            <div class="rounded-lg border border-border p-2">
              <p class="text-[11px] text-muted-foreground">块段数</p>
              <p class="text-lg font-semibold tabular-nums">{{ result.summary.blockCount }}</p>
            </div>
            <div class="rounded-lg border border-border p-2">
              <p class="text-[11px] text-muted-foreground">总体积</p>
              <p class="text-lg font-semibold tabular-nums">{{ formatVolume(result.summary.totalVolume) }}</p>
            </div>
            <div class="rounded-lg border border-border p-2">
              <p class="text-[11px] text-muted-foreground">总吨位</p>
              <p class="text-lg font-semibold tabular-nums">{{ formatTonnage(result.summary.totalTonnage) }}</p>
            </div>
            <div class="rounded-lg border border-border p-2">
              <p class="text-[11px] text-muted-foreground">
                平均品位（{{ result.summary.elementCode || calcForm.elementCode || '元素' }}）
              </p>
              <p class="text-lg font-semibold tabular-nums">{{ formatGrade(result.summary.avgGrade) }}</p>
            </div>
          </div>

          <div
            v-for="(w, i) in result.warnings ?? []"
            :key="i"
            class="rounded-lg border border-amber-500/40 bg-amber-500/5 px-3 py-1.5 text-xs"
          >
            {{ w }}
          </div>

          <div v-if="result.summary.extrapolatedCount" class="rounded-lg border border-border px-3 py-1.5 text-xs">
            外推块段 {{ result.summary.extrapolatedCount }} 个，吨位
            {{ formatTonnage(result.summary.extrapolatedTonnage) }}——按 ALG-15 单独列出，不计入上面的主表。
          </div>

          <!-- 分类别 / 分中段 -->
          <div class="grid grid-cols-1 gap-3 md:grid-cols-2">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>类别</TableHead>
                  <TableHead class="w-14 text-right">块数</TableHead>
                  <TableHead class="w-28 text-right">吨位</TableHead>
                  <TableHead class="w-20 text-right">平均品位</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                <TableRow v-for="c in result.summary.byCategory" :key="c.reserveCategory">
                  <TableCell class="text-xs">{{ reserveCategoryLabel(c.reserveCategory) }}</TableCell>
                  <TableCell class="text-right tabular-nums text-xs">{{ c.blockCount }}</TableCell>
                  <TableCell class="text-right tabular-nums text-xs">{{ formatTonnage(c.tonnage) }}</TableCell>
                  <TableCell class="text-right tabular-nums text-xs">{{ formatGrade(c.avgGrade) }}</TableCell>
                </TableRow>
                <TableRow v-if="!result.summary.byCategory?.length">
                  <TableCell colspan="4" class="text-xs text-muted-foreground">无分类别小计</TableCell>
                </TableRow>
              </TableBody>
            </Table>

            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>中段</TableHead>
                  <TableHead class="w-14 text-right">块数</TableHead>
                  <TableHead class="w-28 text-right">吨位</TableHead>
                  <TableHead class="w-20 text-right">平均品位</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                <TableRow v-for="l in result.summary.byLevel" :key="l.levelCode || 'none'">
                  <TableCell class="text-xs">{{ l.levelCode || '未分中段' }}</TableCell>
                  <TableCell class="text-right tabular-nums text-xs">{{ l.blockCount }}</TableCell>
                  <TableCell class="text-right tabular-nums text-xs">{{ formatTonnage(l.tonnage) }}</TableCell>
                  <TableCell class="text-right tabular-nums text-xs">{{ formatGrade(l.avgGrade) }}</TableCell>
                </TableRow>
                <TableRow v-if="!result.summary.byLevel?.length">
                  <TableCell colspan="4" class="text-xs text-muted-foreground">无中段小计（块段未挂中段）</TableCell>
                </TableRow>
              </TableBody>
            </Table>
          </div>

          <!-- 逐块五步推导 -->
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead class="w-28">块段</TableHead>
                <TableHead class="w-20">类别</TableHead>
                <TableHead class="w-24 text-right">面积</TableHead>
                <TableHead class="w-24 text-right">采用的厚度</TableHead>
                <TableHead class="w-20">厚度来源</TableHead>
                <TableHead class="w-28 text-right">体积</TableHead>
                <TableHead class="w-16 text-right">体重</TableHead>
                <TableHead class="w-28 text-right">吨位</TableHead>
                <TableHead class="w-20 text-right">品位</TableHead>
                <TableHead class="w-24 text-right">金属量</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="it in result.items" :key="it.blockId">
                <TableCell class="font-mono text-[11px]">{{ it.blockNo }}</TableCell>
                <TableCell>
                  <Badge variant="outline" class="text-[10px]">{{ reserveCategoryLabel(it.reserveCategory) }}</Badge>
                </TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">
                  {{ it.areaValue.toFixed(2) }}
                  <span class="block text-[9px] text-muted-foreground">{{ blockAreaTypeLabel(it.areaType) }}</span>
                </TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">
                  {{ it.thicknessUsed.toFixed(3) }} m
                  <span class="block text-[9px] text-muted-foreground">
                    Tm {{ it.thicknessTrue.toFixed(3) }} / Tv {{ it.thicknessVertical.toFixed(3) }} / Th {{ it.thicknessHorizontal.toFixed(3) }}
                  </span>
                </TableCell>
                <TableCell class="text-[10px] text-muted-foreground">
                  {{ blockThicknessSourceLabel(it.thicknessSource) }}
                </TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">{{ it.volume.toFixed(2) }}</TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">{{ it.density.toFixed(3) }}</TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">{{ formatTonnage(it.tonnage) }}</TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">
                  {{ formatGrade(it.grades?.[result.summary.elementCode]) }}
                </TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">
                  {{ formatMetal(it.metalMass?.[result.summary.elementCode]) }}
                </TableCell>
              </TableRow>
              <TableRow v-if="!result.items.length">
                <TableCell colspan="10" class="text-xs text-muted-foreground">这次计算没有产出块段结果</TableCell>
              </TableRow>
            </TableBody>
          </Table>

          <p class="text-[11px] text-muted-foreground">
            计算链 #{{ result.chainId }}
            <span v-if="result.chain">（{{ result.chain.code }}，软件版本 {{ result.chain.softwareVersion }}）</span>
            ——口径、版本、系数、体重全部记录在这条链上，报告页按它出「计算依据」。
          </p>
        </template>
      </div>
    </div>
  </PageSection>
</template>
