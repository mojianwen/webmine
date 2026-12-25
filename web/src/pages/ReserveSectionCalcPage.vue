<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { Calculator, RefreshCw, TriangleAlert } from 'lucide-vue-next'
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
  calcSectionApi,
  getSectionCalcApi,
  listCutoffSchemesApi,
  listSectionCalcsApi,
  listSectionSeriesApi,
  type CutoffSchemeView,
  type SectionCalcResultView,
  type SectionCalcRow,
  type SectionSeriesView,
} from '../api/reserve'
import { listDatasetsApi, listVersionsApi, type DatasetVersionView, type DatasetView } from '../api/geo'
import { listProjectsApi, type ProjectView } from '../api/project'
import { useMine } from '../composables/useMine'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import { hasPermission } from '../stores/session'
import {
  formatArea,
  formatGrade,
  formatMetal,
  formatTonnage,
  formatVolume,
  gradePolicyLabel,
  gradePolicies,
  reserveCategoryLabel,
  sectionFormulaLabel,
  sectionFormulaPolicies,
} from '../lib/reserve'

/**
 * 断面法计算（PG-48 / F-C16 / ALG-12 / API-115、116）。
 *
 * 三条口径必须在界面上写清，否则算出来的数字没法复核：
 *   ① 公式策略：auto 按「夹角 > 5° → 分段梯形；面积比 > 1.4 → 截锥；否则梯形」自动判，
 *      尖灭按锥形（S·L/3，低估侧）。人工锁定必须写理由（50026）——把锥形改成楔形
 *      会让那一段大 33%，而报告上只显示"楔形 N 段"。
 *   ② 品位口径：断面没有逐面品位存储，section_avg / hole_weighted 都会回落成
 *      「矿段长度加权平均」，后端会把 gradeFallback 标出来。别把它当成逐面算的。
 *   ③ 整批拒绝：只要有一条断面"画了一半"，整批不算。跳过坏断面的后果是总量少一块，
 *      而计算书上每一行都"正确"。
 */

const { mineId, error: mineError, ensureMine } = useMine()

const projects = ref<ProjectView[]>([])
const projectId = ref(0)
const series = ref<SectionSeriesView[]>([])
const schemes = ref<CutoffSchemeView[]>([])
const datasets = ref<DatasetView[]>([])
const versions = ref<DatasetVersionView[]>([])
const history = ref<SectionCalcRow[]>([])

const loading = ref(false)
const calculating = ref(false)
const pageError = ref<PresentedError | null>(null)
const result = ref<SectionCalcResultView | null>(null)

const form = ref({
  seriesId: 0,
  formulaPolicy: 'auto',
  overrideReason: '',
  densityMode: 'manual',
  densityValue: 2.7,
  gradePolicy: 'block_avg',
  elementCode: 'Au',
  cutoffSchemeId: 0,
  datasetId: 0,
  datasetVersionId: 0,
})

const canRun = computed(() => hasPermission('res:section:run'))
const usableVersions = computed(() => versions.value.filter((v) => v.status !== 'draft'))
const activeSeries = computed(() => series.value.find((s) => s.id === form.value.seriesId) ?? null)

const readyIssue = computed<string | null>(() => {
  if (!projectId.value) return '请先选储量项目'
  if (!form.value.seriesId) return '请选断面系列'
  if (!form.value.cutoffSchemeId) return '请选圈矿方案'
  if (!form.value.datasetVersionId) return '请锁定数据集版本'
  if (form.value.formulaPolicy !== 'auto' && form.value.overrideReason.trim().length < 10) {
    return '人工指定公式必须写理由（不少于 10 字），否则会被 50026 拦下'
  }
  if (form.value.densityMode === 'manual' && !(form.value.densityValue > 1 && form.value.densityValue < 5)) {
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
  result.value = null
  await Promise.all([loadSeries(), loadSchemes(), loadDatasets()])
}

async function loadSeries() {
  if (!mineId.value || !projectId.value) return
  loading.value = true
  pageError.value = null
  try {
    const { items } = await listSectionSeriesApi(mineId.value, projectId.value)
    series.value = items
    if (items.length && !items.some((s) => s.id === form.value.seriesId)) {
      form.value.seriesId = items[0].id
    }
    if (form.value.seriesId) await loadHistory()
  } catch (e) {
    pageError.value = presentError(e, '断面系列加载失败')
  } finally {
    loading.value = false
  }
}

async function loadSchemes() {
  if (!mineId.value || !projectId.value) return
  try {
    const { items } = await listCutoffSchemesApi(mineId.value, projectId.value)
    schemes.value = items
    const current = items.find((s) => s.isCurrent) ?? items[0]
    if (current) {
      form.value.cutoffSchemeId = current.id
      form.value.elementCode = current.elementCode
      if (current.densityMode === 'manual' && current.densityValue) {
        form.value.densityValue = current.densityValue
      }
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

async function loadHistory() {
  if (!mineId.value || !form.value.seriesId) return
  try {
    const { items } = await listSectionCalcsApi(mineId.value, form.value.seriesId, 20)
    history.value = items
  } catch {
    history.value = []
  }
}

async function doCalc() {
  if (!mineId.value || readyIssue.value) {
    toast({ title: '还不能计算', description: readyIssue.value ?? '', variant: 'error' })
    return
  }
  calculating.value = true
  try {
    const res = await calcSectionApi(mineId.value, {
      seriesId: form.value.seriesId,
      projectId: projectId.value,
      formulaPolicy: form.value.formulaPolicy,
      overrideReason: form.value.formulaPolicy === 'auto' ? undefined : form.value.overrideReason.trim(),
      densityMode: form.value.densityMode,
      densityValue: form.value.densityMode === 'manual' ? form.value.densityValue : undefined,
      gradePolicy: form.value.gradePolicy,
      elementCode: form.value.elementCode || undefined,
      datasetVersionId: form.value.datasetVersionId,
      cutoffSchemeId: form.value.cutoffSchemeId,
    })
    result.value = res
    toast({
      title: `已算 ${res.summary.segmentCount} 段`,
      description: `总体积 ${formatVolume(res.summary.totalVolume)}，计算链 ${res.summary.chainId}`,
      variant: 'success',
    })
    await loadHistory()
  } catch (e) {
    toast({ title: '计算失败', description: toastText(e, '计算失败'), variant: 'error' })
  } finally {
    calculating.value = false
  }
}

/** 载入历史结果（PG-48 下半部分：同一系列算过好几版，要能对比）。 */
async function loadCalc(row: SectionCalcRow) {
  if (!mineId.value) return
  try {
    result.value = await getSectionCalcApi(mineId.value, row.id)
    toast({ title: `已载入计算结果 #${row.id}`, description: `计算链 ${row.chainId}`, variant: 'success' })
  } catch (e) {
    toast({ title: '载入失败', description: toastText(e, '载入失败'), variant: 'error' })
  }
}
</script>

<template>
  <PageSection class="flex min-h-0 flex-col overflow-hidden lg:h-full"
    title="断面法计算"
    description="相邻断面按公式逐段积分 → 累加体积 → × 体重 → 吨位 → × 品位 × 系数 → 金属量。一条断面只画了一半，整批拒算。"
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
          @change="loadProjectScope"
        >
          <option v-if="!projects.length" :value="0">暂无储量项目</option>
          <option v-for="p in projects" :key="p.id" :value="p.id">{{ p.name }}</option>
        </select>
        <Button v-if="canRun" size="sm" :disabled="calculating || !!readyIssue" @click="doCalc">
          <Calculator class="h-3.5 w-3.5" />
          {{ calculating ? '计算中…' : '开始计算' }}
        </Button>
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

    <div v-else class="grid min-h-0 flex-1 grid-cols-1 gap-4 overflow-y-auto px-6 py-4 lg:grid-cols-[320px_1fr]">
      <!-- 左：口径 -->
      <div class="space-y-3">
        <div class="rounded-lg border border-border p-3">
          <p class="text-xs font-medium">计算口径</p>

          <label class="mt-2 block text-xs">
            <span class="text-muted-foreground">断面系列</span>
            <select
              v-model.number="form.seriesId"
              class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
              @change="loadHistory"
            >
              <option v-if="!series.length" :value="0">暂无系列</option>
              <option v-for="s in series" :key="s.id" :value="s.id">
                {{ s.code }} · {{ s.sectionCount }} 条 · 间距 {{ s.spacing }} m
              </option>
            </select>
          </label>
          <p v-if="activeSeries" class="mt-1 text-[11px] text-muted-foreground">
            方位 {{ activeSeries.azimuth }}° · 净面积合计 {{ formatArea(activeSeries.areaTotal) }}
          </p>

          <label class="mt-2 block text-xs">
            <span class="text-muted-foreground">公式策略</span>
            <select
              v-model="form.formulaPolicy"
              class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
            >
              <option v-for="f in sectionFormulaPolicies" :key="f" :value="f">{{ sectionFormulaLabel(f) }}</option>
            </select>
          </label>
          <p class="mt-1 text-[11px] text-muted-foreground">
            auto：夹角 &gt; 5° 走分段梯形，面积比 &gt; 1.4 走截锥，否则梯形；尖灭按锥形（低估侧）。
          </p>
          <label v-if="form.formulaPolicy !== 'auto'" class="mt-2 block text-xs">
            <span class="text-muted-foreground">覆盖理由（不少于 10 字，报告会引用）</span>
            <textarea
              v-model="form.overrideReason"
              rows="2"
              class="mt-1 w-full rounded-md border border-border bg-card p-2 text-[11px]"
              placeholder="例：两断面间有沿脉坑道控制，矿体形态按线性变化取梯形"
            />
          </label>

          <div class="mt-2 grid grid-cols-2 gap-2">
            <label class="block text-xs">
              <span class="text-muted-foreground">圈矿方案</span>
              <select
                v-model.number="form.cutoffSchemeId"
                class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
              >
                <option v-if="!schemes.length" :value="0">暂无方案</option>
                <option v-for="s in schemes" :key="s.id" :value="s.id">
                  {{ s.code }}{{ s.isCurrent ? '（当前）' : '' }}
                </option>
              </select>
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">品位元素</span>
              <Input v-model="form.elementCode" class="mt-1 h-8 text-xs" placeholder="Au" />
            </label>
          </div>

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

          <div class="mt-2 grid grid-cols-2 gap-2">
            <label class="block text-xs">
              <span class="text-muted-foreground">品位口径</span>
              <select
                v-model="form.gradePolicy"
                class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
              >
                <option v-for="g in gradePolicies" :key="g" :value="g">{{ gradePolicyLabel(g) }}</option>
              </select>
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">体重方式</span>
              <select
                v-model="form.densityMode"
                class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
              >
                <option value="manual">手工指定</option>
                <option value="mine_avg">按矿山平均</option>
                <option value="lith_avg">按岩性平均</option>
              </select>
            </label>
          </div>
          <label class="mt-2 block text-xs">
            <span class="text-muted-foreground">
              {{ form.densityMode === 'manual' ? '体重（t/m³，必填）' : '体重（仅手工用）' }}
            </span>
            <Input v-model.number="form.densityValue" type="number" step="0.01" class="mt-1 h-8 text-xs" />
          </label>

          <p v-if="readyIssue" class="mt-2 text-[11px] text-amber-600">{{ readyIssue }}</p>
        </div>

        <div v-if="history.length" class="rounded-lg border border-border p-3">
          <p class="text-xs font-medium">历史计算结果（点一下载入）</p>
          <div class="mt-2 space-y-1">
            <button
              v-for="h in history"
              :key="h.id"
              class="flex w-full items-center justify-between rounded px-1 py-1 text-[11px] hover:bg-muted"
              @click="loadCalc(h)"
            >
              <span class="font-mono">#{{ h.id }}</span>
              <span class="text-muted-foreground">
                {{ h.segmentCount }} 段 · {{ formatTonnage(h.totalTonnage) }}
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
          description="左侧选好系列与口径后点「开始计算」。算完这里给出总体积、吨位、金属量、公式分布，以及每一段的面积、间距、公式与累计体积。"
        />

        <template v-else>
          <div class="grid grid-cols-2 gap-2 md:grid-cols-5">
            <div class="rounded-lg border border-border p-2">
              <p class="text-[11px] text-muted-foreground">积分段数</p>
              <p class="text-lg font-semibold tabular-nums">{{ result.summary.segmentCount }}</p>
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
                平均品位（{{ result.summary.elementCode || form.elementCode }}）
              </p>
              <p class="text-lg font-semibold tabular-nums">{{ formatGrade(result.summary.avgGrade) }}</p>
            </div>
            <div class="rounded-lg border border-border p-2">
              <p class="text-[11px] text-muted-foreground">金属量</p>
              <p class="text-lg font-semibold tabular-nums">{{ formatMetal(result.summary.metalMass) }}</p>
            </div>
          </div>

          <div
            v-for="(w, i) in result.warnings"
            :key="i"
            class="rounded-lg border border-amber-500/40 bg-amber-500/5 px-3 py-1.5 text-[11px]"
          >
            {{ w }}
          </div>

          <div class="rounded-lg border border-border px-3 py-1.5 text-[11px]">
            <p>
              公式分布：{{ result.summary.formulaUsageText || sectionFormulaLabel(result.summary.formulaPolicy) }}
              <span v-if="result.summary.gradeFallback" class="ml-2 text-amber-600">
                · 品位已回落为「矿段长度加权平均」（断面无逐面品位）
              </span>
            </p>
            <p class="mt-1 text-muted-foreground">
              体重 {{ result.summary.density }} t/m³（{{ result.summary.densitySamples }} 个样）·
              换算 {{ result.summary.unitFormula || '—' }} ·
              外推体积 {{ formatVolume(result.summary.extrapVolume) }}（{{ (result.summary.extrapRatio * 100).toFixed(2) }}%）
            </p>
          </div>

          <Table>
            <TableHeader>
              <TableRow>
                <TableHead class="w-24">类别</TableHead>
                <TableHead class="w-14 text-right">段数</TableHead>
                <TableHead class="w-32 text-right">体积</TableHead>
                <TableHead class="w-32 text-right">吨位</TableHead>
                <TableHead class="w-28 text-right">金属量</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="c in result.summary.categorySummary" :key="c.category">
                <TableCell class="text-xs">{{ reserveCategoryLabel(c.category) }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ c.segments }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ formatVolume(c.volume) }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ formatTonnage(c.tonnage) }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ formatMetal(c.metalMass) }}</TableCell>
              </TableRow>
              <TableRow v-if="!result.summary.categorySummary?.length">
                <TableCell colspan="5" class="text-xs text-muted-foreground">无分类别小计</TableCell>
              </TableRow>
            </TableBody>
          </Table>

          <Table>
            <TableHeader>
              <TableRow>
                <TableHead class="w-10">#</TableHead>
                <TableHead class="w-32">断面段</TableHead>
                <TableHead class="w-24 text-right">S₁ / S₂</TableHead>
                <TableHead class="w-16 text-right">面积比</TableHead>
                <TableHead class="w-16 text-right">间距 L</TableHead>
                <TableHead class="w-28">公式</TableHead>
                <TableHead class="w-28 text-right">本段体积</TableHead>
                <TableHead class="w-28 text-right">累计</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="it in result.items" :key="it.seq">
                <TableCell class="text-[11px] tabular-nums">{{ it.seq }}</TableCell>
                <TableCell class="font-mono text-[11px]">{{ it.fromSectionNo }} → {{ it.toSectionNo }}</TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">
                  {{ it.area1.toFixed(2) }} / {{ it.area2.toFixed(2) }}
                </TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">
                  {{ it.areaRatio ? it.areaRatio.toFixed(3) : '—' }}
                </TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">{{ it.distance.toFixed(2) }} m</TableCell>
                <TableCell>
                  <Badge variant="outline" class="text-[10px]">{{ sectionFormulaLabel(it.formula) }}</Badge>
                  <Badge v-if="it.isExtrapolated" variant="outline" class="ml-1 text-[9px]">外推</Badge>
                </TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">{{ it.itemVolume.toFixed(2) }}</TableCell>
                <TableCell class="text-right tabular-nums text-[11px] text-muted-foreground">
                  {{ it.cumVolume.toFixed(2) }}
                </TableCell>
              </TableRow>
              <TableRow v-if="!result.items.length">
                <TableCell colspan="8" class="text-xs text-muted-foreground">这次计算没有产出积分段</TableCell>
              </TableRow>
            </TableBody>
          </Table>

          <p class="text-[11px] text-muted-foreground">
            计算链 #{{ result.summary.chainId }}（结果 #{{ result.summary.calcId }}）
            <span v-if="result.chain">· {{ result.chain.code }} · 软件版本 {{ result.chain.softwareVersion }}</span>
            ——口径、版本、系数、体重与公式分布全部记录在这条链上，报告按它出「计算依据」。
          </p>
        </template>
      </div>
    </div>
  </PageSection>
</template>
