<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { GitCompareArrows, RefreshCw, Save, TriangleAlert } from 'lucide-vue-next'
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
  createCompareApi,
  getCompareApi,
  listCalcChainsApi,
  listSectionCalcsApi,
  listSectionSeriesApi,
  saveCompareNoteApi,
  type CalcChainView,
  type CompareResultView,
  type SectionCalcRow,
  type SectionSeriesView,
} from '../api/reserve'
import { listProjectsApi, type ProjectView } from '../api/project'
import { useMine } from '../composables/useMine'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import { hasPermission } from '../stores/session'
import {
  blockChainTypeLabel,
  compareNoteIssue,
  formatMetal,
  formatRate,
  formatTonnage,
  reserveCategoryLabel,
  sectionFormulaLabel,
  volumeFormulaLabel,
} from '../lib/reserve'

/**
 * 两法对比（PG-49 / F-C17 / ALG-14 / API-117、118）。
 *
 * 这一页的价值全在"口径可比"四个字上：
 *   数据集版本、工业指标方案、单位换算系数、体重口径（方式 + 数值/样数）
 *   必须完全一致，否则比的是口径不是方法，差异率毫无意义（50030）。
 *
 * 差异率定义： (块段法 − 断面法) / 断面法
 *   —— 分母固定断面法、保留符号。"+"= 块段法偏大，"-"= 块段法偏小。
 *   res_compare 的列注释曾写成「(断面−块段)/块段」，与 ALG-14 相反，
 *   已由 0015 迁移把注释纠正（数据口径按 ALG-14 实现）。
 *
 * 超差（默认 5%）必须写差异说明：这不是"提醒"，是数据库 CHECK 约束，
 * 未解释的超差既插不进去、也不允许进报告。
 */

const { mineId, error: mineError, ensureMine } = useMine()

const projects = ref<ProjectView[]>([])
const projectId = ref(0)
const blockChains = ref<CalcChainView[]>([])
const series = ref<SectionSeriesView[]>([])
const seriesId = ref(0)
const sectionCalcs = ref<SectionCalcRow[]>([])

const form = ref({
  blockChainId: 0,
  sectionCalcId: 0,
  diffNote: '',
})

const loading = ref(false)
const submitting = ref(false)
const savingNote = ref(false)
const pageError = ref<PresentedError | null>(null)
const compareError = ref<PresentedError | null>(null)
const result = ref<CompareResultView | null>(null)

const canRead = computed(() => hasPermission('res:compare:read'))

const readyIssue = computed<string | null>(() => {
  if (!projectId.value) return '请先选储量项目'
  if (!form.value.blockChainId) return '请选块段法计算链'
  if (!form.value.sectionCalcId) return '请选断面法计算结果'
  return null
})

/** 提交前自检差异说明（超差且不足 20 字就别白跑一次 50012）。 */
const noteIssue = computed<string | null>(() => {
  if (!result.value) return null
  return compareNoteIssue(result.value.tonnageDiffRate, result.value.tonnageTolerance, form.value.diffNote)
})

/** 50030 的 detail.mismatchedFields：逐项列出"哪一条口径不同"。 */
const mismatchedFields = computed<string[]>(() => {
  const d = compareError.value?.detail as { mismatchedFields?: unknown } | undefined
  const arr = d?.mismatchedFields
  return Array.isArray(arr) ? arr.map((x) => String(x)) : []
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
  compareError.value = null
  await Promise.all([loadChains(), loadSeries()])
}

async function loadChains() {
  if (!mineId.value || !projectId.value) return
  loading.value = true
  pageError.value = null
  try {
    const { items } = await listCalcChainsApi(mineId.value, projectId.value, 50, 'block')
    blockChains.value = items.filter((c) => c.calcType === 'block')
    if (blockChains.value.length && !blockChains.value.some((c) => c.id === form.value.blockChainId)) {
      form.value.blockChainId = blockChains.value[0].id
    }
  } catch (e) {
    pageError.value = presentError(e, '计算链加载失败')
  } finally {
    loading.value = false
  }
}

async function loadSeries() {
  if (!mineId.value || !projectId.value) return
  try {
    const { items } = await listSectionSeriesApi(mineId.value, projectId.value)
    series.value = items
    const pick = items[0]
    if (pick) {
      seriesId.value = pick.id
      await loadSectionCalcs()
    }
  } catch {
    series.value = []
  }
}

async function loadSectionCalcs() {
  if (!mineId.value || !seriesId.value) return
  try {
    const { items } = await listSectionCalcsApi(mineId.value, seriesId.value, 20)
    sectionCalcs.value = items
    if (items.length && !items.some((c) => c.id === form.value.sectionCalcId)) {
      form.value.sectionCalcId = items[0].id
    }
  } catch {
    sectionCalcs.value = []
  }
}

async function doCompare() {
  if (!mineId.value || readyIssue.value) {
    toast({ title: '还不能对比', description: readyIssue.value ?? '', variant: 'error' })
    return
  }
  submitting.value = true
  compareError.value = null
  try {
    const res = await createCompareApi(mineId.value, {
      projectId: projectId.value,
      blockChainId: form.value.blockChainId,
      sectionCalcId: form.value.sectionCalcId,
      diffNote: form.value.diffNote.trim() || undefined,
    })
    result.value = res
    toast({
      title: '对比完成',
      description: `吨位差异 ${formatRate(res.tonnageDiffRate)}`,
      variant: res.requiresNote ? 'default' : 'success',
    })
  } catch (e) {
    // 超差未写说明 / 口径不一致都会走到这里：保留表单，让用户补完再提交
    compareError.value = presentError(e, '两法对比失败')
    toast({ title: compareError.value.hint?.title ?? '对比失败', description: toastText(e), variant: 'error' })
  } finally {
    submitting.value = false
  }
}

async function reload() {
  if (!mineId.value || !result.value) return
  try {
    result.value = await getCompareApi(mineId.value, result.value.compareId)
  } catch (e) {
    toast({ title: '刷新失败', description: toastText(e, '刷新失败'), variant: 'error' })
  }
}

async function doSaveNote() {
  if (!mineId.value || !result.value || noteIssue.value) {
    toast({ title: '说明还不合格', description: noteIssue.value ?? '', variant: 'error' })
    return
  }
  savingNote.value = true
  try {
    result.value = await saveCompareNoteApi(mineId.value, result.value.compareId, {
      version: result.value.version,
      diffNote: form.value.diffNote.trim(),
    })
    toast({ title: '差异说明已保存', description: '报告会引用这段说明', variant: 'success' })
  } catch (e) {
    toast({ title: '保存说明失败', description: toastText(e, '保存说明失败'), variant: 'error' })
  } finally {
    savingNote.value = false
  }
}
</script>

<template>
  <PageSection class="flex min-h-0 flex-col overflow-hidden lg:h-full"
    title="两法对比"
    description="块段法与断面法交叉验证：口径必须完全一致（版本/指标/系数/体重），差异率以断面法为分母并保留符号。超差（默认 5%）必须写差异说明。"
    bare
  >
    <template #icon>
      <GitCompareArrows class="h-5 w-5 text-primary" />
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
        <Button v-if="canRead" size="sm" :disabled="submitting || !!readyIssue" @click="doCompare">
          <GitCompareArrows class="h-3.5 w-3.5" />
          {{ submitting ? '对比中…' : '开始对比' }}
        </Button>
        <Button variant="outline" size="sm" :disabled="loading" @click="loadProjectScope">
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
      <!-- 左：选两侧结果 -->
      <div class="space-y-3">
        <div class="rounded-lg border border-border p-3">
          <p class="text-xs font-medium">对比对象</p>

          <label class="mt-2 block text-xs">
            <span class="text-muted-foreground">块段法计算链</span>
            <select
              v-model.number="form.blockChainId"
              class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
            >
              <option v-if="!blockChains.length" :value="0">还没有块段法计算链</option>
              <option v-for="c in blockChains" :key="c.id" :value="c.id">
                {{ c.code }} · 版本 {{ c.datasetVersionId }} · {{ blockChainTypeLabel(c.calcType) }}
              </option>
            </select>
          </label>

          <label class="mt-2 block text-xs">
            <span class="text-muted-foreground">断面系列</span>
            <select
              v-model.number="seriesId"
              class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
              @change="loadSectionCalcs"
            >
              <option v-if="!series.length" :value="0">还没有断面系列</option>
              <option v-for="s in series" :key="s.id" :value="s.id">{{ s.code }} · {{ s.name }}</option>
            </select>
          </label>

          <label class="mt-2 block text-xs">
            <span class="text-muted-foreground">断面法计算结果</span>
            <select
              v-model.number="form.sectionCalcId"
              class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
            >
              <option v-if="!sectionCalcs.length" :value="0">这个系列还没算过</option>
              <option v-for="c in sectionCalcs" :key="c.id" :value="c.id">
                #{{ c.id }} · {{ c.segmentCount }} 段 · {{ sectionFormulaLabel(c.formulaPolicy) }}
              </option>
            </select>
          </label>

          <label class="mt-2 block text-xs">
            <span class="text-muted-foreground">
              差异说明{{ result?.requiresNote ? '（超差，必填，不少于 20 字）' : '（超差时才需要）' }}
            </span>
            <textarea
              v-model="form.diffNote"
              rows="3"
              class="mt-1 w-full rounded-md border border-border bg-card p-2 text-[11px]"
              placeholder="例：块段边界按见方外扩到无矿边界，断面法两端只到首末断面，差异主要来自外扩，已按勘查线核实"
            />
          </label>
          <p v-if="noteIssue" class="mt-1 text-[11px] text-amber-600">{{ noteIssue }}</p>
          <p v-if="readyIssue" class="mt-1 text-[11px] text-amber-600">{{ readyIssue }}</p>
        </div>

        <div
          v-if="compareError"
          class="rounded-lg border border-destructive/40 bg-destructive/5 px-3 py-2 text-[11px] text-destructive"
        >
          <p class="font-medium">{{ compareError.hint?.title || '对比失败' }}</p>
          <p class="mt-1">{{ compareError.message }}</p>
          <p v-if="compareError.hint?.hint" class="mt-1 opacity-90">{{ compareError.hint.hint }}</p>
          <ul v-if="mismatchedFields.length" class="mt-1 list-disc pl-4">
            <li v-for="(f, i) in mismatchedFields" :key="i">{{ f }}</li>
          </ul>
        </div>
      </div>

      <!-- 右：对比结果 -->
      <div class="space-y-3">
        <EmptyState
          v-if="!result"
          title="还没有对比结果"
          description="左侧选好块段法计算链与断面法结果后点「开始对比」。口径不一致会被 50030 拦下并逐项列出差异字段——差异率只有在口径一致时才有意义。"
        />

        <template v-else>
          <div class="grid grid-cols-2 gap-2 md:grid-cols-4">
            <div class="rounded-lg border border-border p-2">
              <p class="text-[11px] text-muted-foreground">块段法吨位</p>
              <p class="text-lg font-semibold tabular-nums">{{ formatTonnage(result.blockTonnage) }}</p>
            </div>
            <div class="rounded-lg border border-border p-2">
              <p class="text-[11px] text-muted-foreground">断面法吨位</p>
              <p class="text-lg font-semibold tabular-nums">{{ formatTonnage(result.sectionTonnage) }}</p>
            </div>
            <div class="rounded-lg border border-border p-2">
              <p class="text-[11px] text-muted-foreground">吨位差异率</p>
              <p
                class="text-lg font-semibold tabular-nums"
                :class="result.overTonnage ? 'text-destructive' : 'text-emerald-600'"
              >
                {{ formatRate(result.tonnageDiffRate) }}
              </p>
              <p class="text-[10px] text-muted-foreground">容差 ±{{ (result.tonnageTolerance * 100).toFixed(1) }}%</p>
            </div>
            <div class="rounded-lg border border-border p-2">
              <p class="text-[11px] text-muted-foreground">说明状态</p>
              <p class="text-lg font-semibold">
                <Badge :variant="result.requiresNote ? 'default' : 'outline'" class="text-[11px]">
                  {{ result.isExplained ? '已解释' : result.requiresNote ? '待填写' : '无需说明' }}
                </Badge>
              </p>
              <p class="text-[10px] text-muted-foreground">对比 #{{ result.compareId }} · v{{ result.version }}</p>
            </div>
          </div>

          <div class="rounded-lg border border-border px-3 py-2 text-[11px]">
            <p>{{ result.summaryText }}</p>
            <p class="mt-1 text-muted-foreground">
              差异率 =(块段法 − 断面法) / 断面法：正数表示块段法偏大，负数表示块段法偏小。
              金属量容差 ±{{ (result.metalTolerance * 100).toFixed(1) }}%。
            </p>
          </div>

          <div
            v-if="result.requiresNote && !result.isExplained"
            class="rounded-lg border border-amber-500/40 bg-amber-500/5 px-3 py-2 text-[11px]"
          >
            <p class="font-medium">差异超过容差，必须写差异说明（不少于 20 字）才能存档。</p>
            <p class="mt-1 text-muted-foreground">
              说明会写进报告：未解释的超差既不允许进报告，也不允许留在库里（数据库 CHECK 强制）。
            </p>
            <Button
              v-if="canRead"
              class="mt-2"
              size="sm"
              :disabled="savingNote || !!noteIssue"
              @click="doSaveNote"
            >
              <Save class="h-3.5 w-3.5" />
              {{ savingNote ? '保存中…' : '保存差异说明' }}
            </Button>
          </div>

          <div v-else-if="result.diffNote" class="rounded-lg border border-border px-3 py-2 text-[11px]">
            <p class="font-medium">差异说明</p>
            <p class="mt-1 text-muted-foreground">{{ result.diffNote }}</p>
            <Button v-if="canRead" class="mt-2" variant="outline" size="sm" :disabled="savingNote || !!noteIssue" @click="doSaveNote">
              更新说明
            </Button>
          </div>

          <div class="grid grid-cols-1 gap-3 md:grid-cols-2">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>分类别吨位对比</TableHead>
                  <TableHead class="w-28 text-right">块段法</TableHead>
                  <TableHead class="w-28 text-right">断面法</TableHead>
                  <TableHead class="w-24 text-right">差异率</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                <TableRow v-for="c in result.categories" :key="c.category">
                  <TableCell class="text-xs">{{ reserveCategoryLabel(c.category) }}</TableCell>
                  <TableCell class="text-right tabular-nums text-xs">{{ formatTonnage(c.blockTonnage) }}</TableCell>
                  <TableCell class="text-right tabular-nums text-xs">{{ formatTonnage(c.sectionTonnage) }}</TableCell>
                  <TableCell
                    class="text-right tabular-nums text-xs"
                    :class="c.overTolerance ? 'text-destructive' : ''"
                  >
                    {{ formatRate(c.tonnageDiffRate) }}
                  </TableCell>
                </TableRow>
                <TableRow v-if="!result.categories?.length">
                  <TableCell colspan="4" class="text-xs text-muted-foreground">无分类别对比结果</TableCell>
                </TableRow>
              </TableBody>
            </Table>

            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>元素</TableHead>
                  <TableHead class="w-28 text-right">块段法</TableHead>
                  <TableHead class="w-28 text-right">断面法</TableHead>
                  <TableHead class="w-24 text-right">差异率</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                <TableRow v-for="(v, el) in result.metalDiffRate" :key="el">
                  <TableCell class="text-xs">
                    {{ el }}
                    <Badge v-if="result.overMetal?.includes(el)" variant="outline" class="ml-1 text-[9px]">超差</Badge>
                  </TableCell>
                  <TableCell class="text-right tabular-nums text-xs">{{ formatMetal(result.blockMetal?.[el]) }}</TableCell>
                  <TableCell class="text-right tabular-nums text-xs">{{ formatMetal(result.sectionMetal?.[el]) }}</TableCell>
                  <TableCell
                    class="text-right tabular-nums text-xs"
                    :class="result.overMetal?.includes(el) ? 'text-destructive' : ''"
                  >
                    {{ formatRate(v) }}
                  </TableCell>
                </TableRow>
                <TableRow v-if="!Object.keys(result.metalDiffRate ?? {}).length">
                  <TableCell colspan="4" class="text-xs text-muted-foreground">无金属量对比结果</TableCell>
                </TableRow>
              </TableBody>
            </Table>
          </div>

          <p class="text-[11px] text-muted-foreground">
            体积公式：块段法 {{ volumeFormulaLabel('A_h*Tv') }}、断面法按段选择（见「断面法计算」的公式分布）。
            同一成果版本只保留一条对比记录（uq_res_compare），重复提交会覆盖并返回同一个 compareId。
          </p>
          <Button variant="outline" size="sm" @click="reload">
            <RefreshCw class="h-3.5 w-3.5" />
            重新读取
          </Button>
        </template>
      </div>
    </div>
  </PageSection>
</template>
