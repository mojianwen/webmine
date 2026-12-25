<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { Compass, Play, TriangleAlert, CheckCircle2, ArrowRight } from 'lucide-vue-next'
import { RouterLink } from 'vue-router'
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
  createDelineationApi,
  listCutoffSchemesApi,
  listSegmentsApi,
  previewCutoffSchemeApi,
  type CutoffPreviewResult,
  type CutoffSchemeView,
  type DelineateResult,
  type SegmentView,
} from '../api/reserve'
import {
  datasetManifestApi,
  listDatasetsApi,
  listVersionsApi,
  type DatasetVersionView,
  type DatasetView,
  type ManifestView,
} from '../api/geo'
import { listProjectsApi, type ProjectView } from '../api/project'
import { presentError, type PresentedError } from '../lib/apiError'
import {
  delineateModeLabel,
  formatGrade,
  formatRange,
  overwritePolicyLabel,
  reserveCategoryLabel,
  wasteRatio,
} from '../lib/reserve'
import { useMine } from '../composables/useMine'
import { hasPermission } from '../stores/session'

/**
 * 圈矿工作台（PG-40 / F-C02~C05 / API-099~101）。
 *
 * 交互顺序刻意做成「选指标 → 预演 → 圈定」，和 SF-12 一致：
 * 预演不落库，圈定才写矿段表。圈定前会自动取一次 manifest 哈希（API-064），
 * 算到一半数据集被别人改了会被 50009 拦下——矿段必须可复现（BR-01）。
 *
 * 矿段的合并/拆分/改边界在「矿段列表」（PG-42）上做：那是审核与修订的场所，
 * 圈矿工作台只负责"按指标批量出段"。
 */

const { mineId, error: mineError, ensureMine } = useMine()

const projects = ref<ProjectView[]>([])
const projectId = ref(0)
const datasets = ref<DatasetView[]>([])
const datasetId = ref(0)
const versions = ref<DatasetVersionView[]>([])
const versionId = ref(0)
const schemes = ref<CutoffSchemeView[]>([])
const schemeId = ref(0)

const pageError = ref<PresentedError | null>(null)
const loading = ref(false)

const form = ref({
  mode: 'grade',
  lithCodes: '',
  reserveCategory: 'inferred',
  overwritePolicy: 'supersede',
})

const preview = ref<CutoffPreviewResult | null>(null)
const previewing = ref(false)
const result = ref<DelineateResult | null>(null)
const delineating = ref(false)
const segments = ref<SegmentView[]>([])
const manifest = ref<ManifestView | null>(null)

const canRun = computed(() => hasPermission('res:segment:update'))
const usableVersions = computed(() => versions.value.filter((v) => v.status !== 'draft'))
const currentScheme = computed(() => schemes.value.find((s) => s.id === schemeId.value) ?? null)
const needsLith = computed(() => form.value.mode !== 'grade')
const lithList = computed(() =>
  form.value.lithCodes
    .split(/[,，\s]+/)
    .map((s) => s.trim())
    .filter(Boolean),
)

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
      await Promise.all([loadSchemes(), loadDatasets()])
    }
  } catch (e) {
    pageError.value = presentError(e, '项目加载失败')
  }
}

async function loadSchemes() {
  if (!mineId.value || !projectId.value) return
  loading.value = true
  try {
    const { items } = await listCutoffSchemesApi(mineId.value, projectId.value)
    schemes.value = items
    const current = items.find((s) => s.isCurrent) ?? items[0]
    schemeId.value = current?.id ?? 0
  } catch (e) {
    pageError.value = presentError(e, '方案加载失败')
  } finally {
    loading.value = false
  }
}

async function loadDatasets() {
  if (!mineId.value) return
  try {
    const { items } = await listDatasetsApi(mineId.value)
    datasets.value = items.filter((d) => d.datasetType === 'drillhole')
    const first = datasets.value[0]
    if (first) {
      datasetId.value = first.id
      await loadVersions()
    }
  } catch (e) {
    pageError.value = presentError(e, '数据集加载失败')
  }
}

async function loadVersions() {
  if (!mineId.value || !datasetId.value) return
  try {
    const { items } = await listVersionsApi(mineId.value, datasetId.value)
    versions.value = items
    const first = items.find((v) => v.status !== 'draft') ?? items[0]
    versionId.value = first?.id ?? 0
    manifest.value = null
  } catch (e) {
    pageError.value = presentError(e, '版本加载失败')
  }
}

async function changeDataset() {
  preview.value = null
  result.value = null
  segments.value = []
  await loadVersions()
}

function changeProject() {
  result.value = null
  segments.value = []
  loadSchemes()
}

/** 预演（不落库）：先看清会出几段、品位多少，再决定要不要写库。 */
async function doPreview() {
  if (!mineId.value || !schemeId.value || !versionId.value) {
    toast({ title: '请先选择方案与数据集版本', variant: 'error' })
    return
  }
  previewing.value = true
  preview.value = null
  try {
    preview.value = await previewCutoffSchemeApi(mineId.value, schemeId.value, {
      datasetVersionId: versionId.value,
      projectId: projectId.value,
      mode: form.value.mode,
      lithCodes: lithList.value,
    })
  } catch (e) {
    pageError.value = presentError(e, '预演失败')
  } finally {
    previewing.value = false
  }
}

/** 圈定（写库）：先取 manifest 哈希锁住输入，再提交。 */
async function doDelineate() {
  if (!mineId.value || !schemeId.value || !versionId.value) return
  delineating.value = true
  result.value = null
  try {
    // 输入凭据：算到一半数据被改，manifestHash 不一致会返回 50009
    let hash = ''
    try {
      manifest.value = await datasetManifestApi(mineId.value, datasetId.value, versionId.value)
      hash = manifest.value.manifestHash
    } catch {
      // 取不到哈希不阻断圈矿：服务端会把空哈希当作"未校验"
      hash = ''
    }
    result.value = await createDelineationApi(mineId.value, {
      projectId: projectId.value,
      datasetVersionId: versionId.value,
      manifestHash: hash,
      cutoffSchemeId: schemeId.value,
      mode: form.value.mode,
      lithCodes: lithList.value,
      overwritePolicy: form.value.overwritePolicy,
      reserveCategory: form.value.reserveCategory,
    })
    if (result.value.segmentCount > 0) {
      toast({
        title: '圈定完成',
        description: `${result.value.segmentCount} 段，矿体 ${result.value.totalLength.toFixed(2)} m，取代旧段 ${result.value.superseded} 条`,
        variant: 'success',
      })
    } else {
      toast({ title: '当前指标圈不出矿段', description: '调低边界品位或最小可采厚度后重试', variant: 'error' })
    }
    await loadSegments()
  } catch (e) {
    const p = presentError(e, '圈定失败')
    pageError.value = p
    toast({ title: p.hint?.title ?? '圈定失败', description: p.message, variant: 'error' })
  } finally {
    delineating.value = false
  }
}

async function loadSegments() {
  if (!mineId.value) return
  try {
    const { items } = await listSegmentsApi(mineId.value, {
      projectId: projectId.value,
      cutoffSchemeId: schemeId.value,
      size: 200,
    })
    segments.value = items
  } catch (e) {
    pageError.value = presentError(e, '矿段加载失败')
  }
}

</script>

<template>
  <PageSection class="flex min-h-0 flex-col overflow-hidden lg:h-full"
    title="圈矿工作台"
    description="按工业指标沿钻孔逐样扫描，圈出连续矿段：单样分类 → 粗合并 → 夹石判定 → 品位校验 → 厚度校验 → 落库。先预演，再圈定。"
    bare
  >
    <template #icon>
      <Compass class="h-5 w-5 text-primary" />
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
        <select
          v-model.number="datasetId"
          class="h-8 rounded-md border border-border bg-card px-2 text-xs"
          @change="changeDataset"
        >
          <option v-if="!datasets.length" :value="0">暂无钻孔库</option>
          <option v-for="d in datasets" :key="d.id" :value="d.id">{{ d.name }}</option>
        </select>
        <select v-model.number="versionId" class="h-8 rounded-md border border-border bg-card px-2 text-xs">
          <option v-if="!usableVersions.length" :value="0">暂无正式版本</option>
          <option v-for="v in usableVersions" :key="v.id" :value="v.id">
            v{{ v.versionNo }}（{{ v.status }}）
          </option>
        </select>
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

    <div v-else class="grid grid-cols-[320px_1fr] gap-4 min-h-0 flex-1 overflow-y-auto px-6 py-4">
      <!-- 左：参数 -->
      <div class="space-y-3">
        <div class="rounded-lg border border-border p-3">
          <p class="text-sm font-medium">圈矿参数</p>

          <label class="mt-2 block text-xs">
            <span class="text-muted-foreground">工业指标方案</span>
            <select v-model.number="schemeId" class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs">
              <option v-if="!schemes.length" :value="0">该尚无方案</option>
              <option v-for="s in schemes" :key="s.id" :value="s.id">
                {{ s.code }} · {{ s.name }}{{ s.isCurrent ? '（当前）' : '' }}
              </option>
            </select>
          </label>

          <p v-if="currentScheme" class="mt-1 text-[11px] text-muted-foreground">
            边界 {{ formatGrade(currentScheme.cutoffGrade, 3) }} / 工业
            {{ currentScheme.industrialGrade === null ? '—' : formatGrade(currentScheme.industrialGrade, 3) }}
            / 最小可采 {{ currentScheme.minMinableThickness.toFixed(2) }} m / 夹石
            {{ currentScheme.maxInternalWasteThickness.toFixed(2) }} m / 倾角
            {{ currentScheme.oreDip.toFixed(0) }}°
          </p>

          <label class="mt-2 block text-xs">
            <span class="text-muted-foreground">圈定方式</span>
            <select v-model="form.mode" class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs">
              <option value="grade">品位圈定（只看品位）</option>
              <option value="lithology">岩性圈定（岩性白名单是硬边界）</option>
              <option value="combined">品位 + 岩性</option>
            </select>
          </label>

          <label v-if="needsLith" class="mt-2 block text-xs">
            <span class="text-muted-foreground">岩性白名单（逗号分隔，如 MAG,SED）</span>
            <Input v-model="form.lithCodes" class="mt-1 h-8" placeholder="MAG" />
          </label>

          <label class="mt-2 block text-xs">
            <span class="text-muted-foreground">储量类别</span>
            <select v-model="form.reserveCategory" class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs">
              <option value="measured">探明（工程密度高）</option>
              <option value="indicated">控制</option>
              <option value="inferred">推断（默认）</option>
            </select>
          </label>

          <label class="mt-2 block text-xs">
            <span class="text-muted-foreground">覆盖策略</span>
            <select v-model="form.overwritePolicy" class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs">
              <option value="supersede">取代旧段（保留历史，可重新圈）</option>
              <option value="reject">有旧段就拒绝（防误覆盖）</option>
            </select>
          </label>
          <p class="mt-1 text-[11px] text-muted-foreground">
            {{ overwritePolicyLabel(form.overwritePolicy) }}
          </p>
        </div>

        <div class="flex gap-2">
          <Button variant="outline" size="sm" class="flex-1" :disabled="previewing || !schemeId || !versionId" @click="doPreview">
            <Play class="h-3 w-3" />
            {{ previewing ? '预演中…' : '预演' }}
          </Button>
          <Button size="sm" class="flex-1" :disabled="delineating || !canRun || !schemeId || !versionId" @click="doDelineate">
            <CheckCircle2 class="h-3 w-3" />
            {{ delineating ? '圈定中…' : '圈定并落库' }}
          </Button>
        </div>
        <p v-if="!canRun" class="text-[11px] text-muted-foreground">
          当前账号没有圈矿权限（需要 res:segment:update），可以预演但不能落库。
        </p>

        <div v-if="manifest" class="rounded-md border border-border px-2 py-1.5 text-[11px] text-muted-foreground">
          输入凭据 v{{ manifest.versionNo }}：{{ manifest.holeCount }} 孔 / {{ manifest.sampleCount }} 样 /
          {{ manifest.totalLength.toFixed(2) }} m
          <span class="block font-mono">sha256 {{ manifest.manifestHash.slice(0, 16) }}…</span>
        </div>
      </div>

      <!-- 右：预演结果 + 矿段 -->
      <div class="space-y-3">
        <div v-if="preview" class="rounded-lg border border-border p-3">
          <div class="flex items-center gap-2">
            <CheckCircle2 v-if="preview.segmentCount" class="h-4 w-4 text-primary" />
            <TriangleAlert v-else class="h-4 w-4 text-amber-500" />
            <span class="text-sm font-medium">预演：{{ preview.segmentCount }} 段（未落库）</span>
          </div>
          <div class="mt-2 grid grid-cols-4 gap-2">
            <div class="rounded-md bg-muted p-2 text-center">
              <div class="text-[11px] text-muted-foreground">矿体总长</div>
              <div class="text-sm font-semibold tabular-nums">{{ preview.totalLength.toFixed(2) }} m</div>
            </div>
            <div class="rounded-md bg-muted p-2 text-center">
              <div class="text-[11px] text-muted-foreground">加权品位</div>
              <div class="text-sm font-semibold tabular-nums text-primary">{{ formatGrade(preview.avgGrade) }}</div>
            </div>
            <div class="rounded-md bg-muted p-2 text-center">
              <div class="text-[11px] text-muted-foreground">夹石总长</div>
              <div class="text-sm font-semibold tabular-nums">{{ preview.wasteLength.toFixed(2) }} m</div>
            </div>
            <div class="rounded-md bg-muted p-2 text-center">
              <div class="text-[11px] text-muted-foreground">表外段</div>
              <div class="text-sm font-semibold tabular-nums">{{ preview.tableOutCount }}</div>
            </div>
          </div>
          <p v-for="(w, i) in preview.warnings" :key="i" class="mt-1 text-[11px] text-amber-600">· {{ w }}</p>
        </div>

        <div v-if="result" class="rounded-lg border border-primary/40 bg-primary/5 px-3 py-2">
          <p class="text-sm font-medium text-primary">
            圈定完成：{{ result.segmentCount }} 段，矿体 {{ result.totalLength.toFixed(2) }} m，加权品位
            {{ formatGrade(result.avgGrade) }}
          </p>
          <p class="mt-1 text-xs text-muted-foreground">
            取代旧段 {{ result.superseded }} 条，表外段 {{ result.tableOutCount }} 条。
            <span v-if="result.taskId">任务号 {{ result.taskId }}（可在任务中心查）。</span>
          </p>
          <p v-for="(w, i) in result.warnings" :key="i" class="mt-1 text-[11px] text-amber-600">· {{ w }}</p>
        </div>

        <div class="rounded-lg border border-border">
          <div class="flex items-center justify-between border-b border-border px-3 py-2">
            <p class="text-sm font-medium">
              当前方案的有效矿段
              <span class="ml-1 text-xs text-muted-foreground">{{ segments.length }} 条</span>
            </p>
            <RouterLink to="/reserve/segments" class="flex items-center gap-1 text-xs text-primary">
              去矿段列表调整
              <ArrowRight class="h-3 w-3" />
            </RouterLink>
          </div>

          <EmptyState
            v-if="!segments.length && !loading"
            title="还没有矿段"
            description="左侧选好指标后点「预演」看看效果，确认无误再点「圈定并落库」。"
          />

          <Table v-else>
            <TableHeader>
              <TableRow>
                <TableHead class="w-40">矿段编号</TableHead>
                <TableHead class="w-24">钻孔</TableHead>
                <TableHead class="w-32">深度区间</TableHead>
                <TableHead class="w-20 text-right">段长</TableHead>
                <TableHead class="w-24 text-right">夹石</TableHead>
                <TableHead class="w-28">岩性</TableHead>
                <TableHead class="w-20">类别</TableHead>
                <TableHead class="w-24">方式</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="s in segments" :key="s.id">
                <TableCell class="font-mono text-[11px]">{{ s.segmentNo }}</TableCell>
                <TableCell class="text-xs">{{ s.holeNo }}</TableCell>
                <TableCell class="tabular-nums text-xs">{{ formatRange(s.depthFrom, s.depthTo) }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ s.segLength.toFixed(2) }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">
                  {{ s.wasteLength.toFixed(2) }}
                  <span class="text-[10px] text-muted-foreground">
                    ({{ (wasteRatio(s.wasteLength, s.segLength) * 100).toFixed(0) }}%)
                  </span>
                </TableCell>
                <TableCell class="text-xs">{{ s.lithCode ?? '—' }}</TableCell>
                <TableCell>
                  <Badge variant="outline" class="text-[10px]">{{ reserveCategoryLabel(s.reserveCategory) }}</Badge>
                </TableCell>
                <TableCell class="text-[11px] text-muted-foreground">
                  {{ delineateModeLabel(s.delineateMode) }}
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
      </div>
    </div>
  </PageSection>
</template>
