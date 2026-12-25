<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { SlidersHorizontal, Plus, Play, TriangleAlert, CheckCircle2, Save } from 'lucide-vue-next'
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
  createCutoffSchemeApi,
  listCutoffSchemesApi,
  previewCutoffDraftApi,
  previewCutoffSchemeApi,
  type CutoffPreviewResult,
  type CutoffSchemeCreatePayload,
  type CutoffSchemeView,
} from '../api/reserve'
import { listDatasetsApi, listVersionsApi, type DatasetVersionView, type DatasetView } from '../api/geo'
import { listProjectsApi, type ProjectView } from '../api/project'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import {
  cutoffSchemeIssues,
  densityModeLabel,
  formatGrade,
  projectionTypeLabel,
  thicknessTypeLabel,
} from '../lib/reserve'
import { useMine } from '../composables/useMine'
import { hasPermission } from '../stores/session'

/**
 * 工业指标方案（PG-41 / F-C01 / API-097~099）。
 *
 * 关键设计（SF-12）：**先在对话框里用未保存的指标预演，满意了再保存**。
 * 若只能对已保存方案预演，用户每试一组指标就要留一个废方案，
 * 几个月后方案列表就没法看了——所以后端补了 /cutoff-schemes/preview 这条入口。
 *
 * 另一条铁律：改指标的正确姿势是「新建方案」，不是改旧方案。
 * 旧方案已被已圈矿段引用（BR-01），改它等于让历史结果失去依据。
 */

const { mineId, error: mineError, ensureMine } = useMine()

const projects = ref<ProjectView[]>([])
const projectId = ref(0)
const datasets = ref<DatasetView[]>([])
const datasetId = ref(0)
const versions = ref<DatasetVersionView[]>([])
const versionId = ref(0)
const schemes = ref<CutoffSchemeView[]>([])
const pageError = ref<PresentedError | null>(null)
const loading = ref(false)

const canCreate = computed(() => hasPermission('res:cutoff:create'))
const usableVersions = computed(() => versions.value.filter((v) => v.status !== 'draft'))

const createOpen = ref(false)
const saving = ref(false)
const draftPreview = ref<CutoffPreviewResult | null>(null)
const draftIssues = ref<string[]>([])

const form = ref({
  code: '',
  name: '',
  elementCode: 'Au',
  cutoffGrade: 1,
  industrialGrade: 2,
  minMinableThickness: 1,
  wastePartingThickness: 2,
  maxInternalWasteThickness: 1,
  oreDip: 30,
  thicknessType: 'true',
  projectionType: 'horizontal',
  densityMode: 'lith_avg',
  densityValue: 2.7,
  setCurrent: true,
})

const preview = ref<CutoffPreviewResult | null>(null)
const previewScheme = ref<CutoffSchemeView | null>(null)
const previewing = ref(false)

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
  } catch (e) {
    pageError.value = presentError(e, '版本加载失败')
  }
}

async function changeDataset() {
  preview.value = null
  previewScheme.value = null
  await loadVersions()
}

function changeProject() {
  preview.value = null
  previewScheme.value = null
  loadSchemes()
}

function payloadOf(): CutoffSchemeCreatePayload {
  const f = form.value
  return {
    projectId: projectId.value,
    code: f.code.trim(),
    name: f.name.trim(),
    elementCode: f.elementCode.trim(),
    cutoffGrade: Number(f.cutoffGrade),
    industrialGrade: Number(f.industrialGrade) || null,
    minMinableThickness: Number(f.minMinableThickness),
    wastePartingThickness: Number(f.wastePartingThickness),
    maxInternalWasteThickness: Number(f.maxInternalWasteThickness),
    minableByMerge: true,
    oreDip: Number(f.oreDip),
    thicknessType: f.thicknessType,
    projectionType: f.projectionType,
    densityMode: f.densityMode,
    densityValue: f.densityMode === 'manual' ? Number(f.densityValue) : null,
    setCurrent: f.setCurrent,
  }
}

/** 未保存预演：先自检口径，再走后端同一套算法。 */
async function doDraftPreview() {
  if (!mineId.value || !versionId.value) {
    toast({ title: '请先选择数据集版本', description: '预演必须绑定一个正式版本（草稿版本不能圈矿）', variant: 'error' })
    return
  }
  draftIssues.value = cutoffSchemeIssues({
    cutoffGrade: Number(form.value.cutoffGrade),
    industrialGrade: Number(form.value.industrialGrade) || null,
    minMinableThickness: Number(form.value.minMinableThickness),
    wastePartingThickness: Number(form.value.wastePartingThickness),
    maxInternalWasteThickness: Number(form.value.maxInternalWasteThickness),
    oreDip: Number(form.value.oreDip),
    densityValue: form.value.densityMode === 'manual' ? Number(form.value.densityValue) : null,
  })
  if (draftIssues.value.length) {
    draftPreview.value = null
    return
  }
  previewing.value = true
  draftPreview.value = null
  try {
    draftPreview.value = await previewCutoffDraftApi(mineId.value, {
      ...payloadOf(),
      datasetVersionId: versionId.value,
    })
  } catch (e) {
    const p = presentError(e, '预演失败')
    toast({ title: p.hint?.title ?? '预演失败', description: p.message, variant: 'error' })
  } finally {
    previewing.value = false
  }
}

async function save() {
  if (!mineId.value || !projectId.value) return
  if (!form.value.code.trim() || !form.value.name.trim()) {
    toast({ title: '请填写方案编号与名称', variant: 'error' })
    return
  }
  saving.value = true
  try {
    await createCutoffSchemeApi(mineId.value, payloadOf())
    toast({ title: '方案已保存', variant: 'success' })
    createOpen.value = false
    draftPreview.value = null
    form.value.code = ''
    form.value.name = ''
    await loadSchemes()
  } catch (e) {
    toast({ title: '保存失败', description: toastText(e, '保存失败'), variant: 'error' })
  } finally {
    saving.value = false
  }
}

async function doPreview(s: CutoffSchemeView) {
  if (!mineId.value) return
  if (!versionId.value) {
    toast({ title: '请先选择数据集版本', variant: 'error' })
    return
  }
  previewing.value = true
  preview.value = null
  previewScheme.value = s
  try {
    preview.value = await previewCutoffSchemeApi(mineId.value, s.id, {
      datasetVersionId: versionId.value,
      projectId: projectId.value,
    })
  } catch (e) {
    pageError.value = presentError(e, '预演失败')
  } finally {
    previewing.value = false
  }
}

/** 圈得出矿段 vs 圈不出：预演结果该用哪种语气展示。 */
const previewEmpty = computed(() => preview.value !== null && preview.value.segmentCount === 0)
</script>

<template>
  <PageSection class="flex min-h-0 flex-col overflow-hidden lg:h-full"
    title="工业指标方案"
    description="一套指标定一套圈矿规则：边界品位、最低工业品位、最小可采厚度、夹石厚度、矿体倾角。改指标请新建方案，旧方案仍被已圈矿段引用。"
    bare
  >
    <template #icon>
      <SlidersHorizontal class="h-5 w-5 text-primary" />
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
            v{{ v.versionNo }}（{{ v.status === 'committed' ? '正式' : v.status }}）
          </option>
        </select>
        <Button v-if="canCreate" size="sm" :disabled="!projectId" @click="createOpen = true">
          <Plus class="h-3.5 w-3.5" />
          新建方案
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
      <EmptyState
        v-if="!projects.length"
        title="还没有储量项目"
        description="圈矿必须挂在储量项目下（方案与矿段都按项目隔离）。请先到「项目列表」新建一个储量类项目。"
      />

      <EmptyState
        v-else-if="!schemes.length && !loading"
        title="还没有工业指标方案"
        :description="canCreate ? '点右上角「新建方案」，先按矿山实际指标填一遍，未保存也能预演。' : '当前账号没有建方案权限，请联系管理员。'"
      />

      <Table v-else>
        <TableHeader>
          <TableRow>
            <TableHead class="w-28">编号</TableHead>
            <TableHead>名称</TableHead>
            <TableHead class="w-16">元素</TableHead>
            <TableHead class="w-24 text-right">边界品位</TableHead>
            <TableHead class="w-24 text-right">工业品位</TableHead>
            <TableHead class="w-24 text-right">最小可采</TableHead>
            <TableHead class="w-24 text-right">夹石并入</TableHead>
            <TableHead class="w-20 text-right">倾角</TableHead>
            <TableHead class="w-28">厚度/投影</TableHead>
            <TableHead class="w-24">体重</TableHead>
            <TableHead class="w-20">状态</TableHead>
            <TableHead class="w-24">操作</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="s in schemes" :key="s.id">
            <TableCell class="font-mono text-xs">{{ s.code }}</TableCell>
            <TableCell class="text-sm">{{ s.name }}</TableCell>
            <TableCell class="text-xs">{{ s.elementCode }}</TableCell>
            <TableCell class="text-right tabular-nums text-xs">{{ formatGrade(s.cutoffGrade, 3) }}</TableCell>
            <TableCell class="text-right tabular-nums text-xs">
              {{ s.industrialGrade === null ? '—' : formatGrade(s.industrialGrade, 3) }}
            </TableCell>
            <TableCell class="text-right tabular-nums text-xs">{{ s.minMinableThickness.toFixed(2) }} m</TableCell>
            <TableCell class="text-right tabular-nums text-xs">
              {{ s.maxInternalWasteThickness.toFixed(2) }} m
            </TableCell>
            <TableCell class="text-right tabular-nums text-xs">{{ s.oreDip.toFixed(0) }}°</TableCell>
            <TableCell class="text-[11px] text-muted-foreground">
              {{ thicknessTypeLabel(s.thicknessType) }} / {{ projectionTypeLabel(s.projectionType) }}
            </TableCell>
            <TableCell class="text-[11px] text-muted-foreground">
              {{ densityModeLabel(s.densityMode) }}
              <span v-if="s.densityValue"> {{ s.densityValue.toFixed(2) }}</span>
            </TableCell>
            <TableCell>
              <Badge v-if="s.isCurrent" variant="default" class="text-[10px]">当前</Badge>
              <span v-else class="text-xs text-muted-foreground">—</span>
            </TableCell>
            <TableCell>
              <Button
                size="sm"
                variant="outline"
                class="h-7 px-2 text-xs"
                :disabled="previewing || !versionId"
                @click="doPreview(s)"
              >
                <Play class="h-3 w-3" />
                预演
              </Button>
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>

      <!-- 预演结果 -->
      <div v-if="preview" class="rounded-lg border border-border p-4">
        <div class="flex items-center gap-2">
          <CheckCircle2 v-if="!previewEmpty" class="h-4 w-4 text-primary" />
          <TriangleAlert v-else class="h-4 w-4 text-amber-500" />
          <span class="text-sm font-medium">
            预演结果：{{ previewScheme?.name }}（未写入矿段表）
          </span>
        </div>

        <div class="mt-3 grid grid-cols-5 gap-3">
          <div class="rounded-md bg-muted p-2 text-center">
            <div class="text-xs text-muted-foreground">矿段数</div>
            <div class="text-base font-semibold tabular-nums">{{ preview.segmentCount }}</div>
          </div>
          <div class="rounded-md bg-muted p-2 text-center">
            <div class="text-xs text-muted-foreground">矿体总长</div>
            <div class="text-base font-semibold tabular-nums">{{ preview.totalLength.toFixed(2) }} m</div>
          </div>
          <div class="rounded-md bg-muted p-2 text-center">
            <div class="text-xs text-muted-foreground">加权品位</div>
            <div class="text-base font-semibold tabular-nums text-primary">
              {{ formatGrade(preview.avgGrade) }}
            </div>
          </div>
          <div class="rounded-md bg-muted p-2 text-center">
            <div class="text-xs text-muted-foreground">段内夹石</div>
            <div class="text-base font-semibold tabular-nums">{{ preview.wasteLength.toFixed(2) }} m</div>
          </div>
          <div class="rounded-md bg-muted p-2 text-center">
            <div class="text-xs text-muted-foreground">表外段</div>
            <div class="text-base font-semibold tabular-nums">{{ preview.tableOutCount }}</div>
          </div>
        </div>

        <div v-if="preview.warnings.length" class="mt-3 space-y-1">
          <p v-for="(w, i) in preview.warnings" :key="i" class="text-xs text-amber-600">
            · {{ w }}
          </p>
        </div>

        <Table v-if="preview.perHole.length" class="mt-4">
          <TableHeader>
            <TableRow>
              <TableHead class="w-32">钻孔</TableHead>
              <TableHead class="w-20 text-right">段数</TableHead>
              <TableHead class="w-28 text-right">矿体长</TableHead>
              <TableHead class="w-28 text-right">加权品位</TableHead>
              <TableHead class="w-20 text-right">表外</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow v-for="h in preview.perHole" :key="h.holeId">
              <TableCell class="font-mono text-xs">{{ h.holeNo }}</TableCell>
              <TableCell class="text-right tabular-nums text-xs">{{ h.segments }}</TableCell>
              <TableCell class="text-right tabular-nums text-xs">{{ h.length.toFixed(2) }} m</TableCell>
              <TableCell class="text-right tabular-nums text-xs">{{ formatGrade(h.avgGrade) }}</TableCell>
              <TableCell class="text-right tabular-nums text-xs">{{ h.tableOut }}</TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>

      <p class="text-xs text-muted-foreground">
        预演与圈矿共用同一套算法（ALG-08）：预演看到的段数就是落库的段数，不会出现「预演 18 段、落库 17 段」。
      </p>
    </div>

    <!-- 新建方案（含未保存预演） -->
    <DialogRoot v-model:open="createOpen">
      <DialogContent class="max-w-2xl">
        <DialogTitle>新建工业指标方案</DialogTitle>
        <DialogDescription>
          填完先点「预演」看效果，不满意直接改数值再预演，不用留废方案。满意后再保存。
        </DialogDescription>

        <div class="mt-3 grid grid-cols-2 gap-2">
          <label class="block text-sm">
            <span class="text-muted-foreground">方案编号</span>
            <Input v-model="form.code" class="mt-1" maxlength="32" placeholder="IND-Au-2026" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">方案名称</span>
            <Input v-model="form.name" class="mt-1" maxlength="128" placeholder="2026 年 Au 工业指标" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">目标元素</span>
            <Input v-model="form.elementCode" class="mt-1" maxlength="16" placeholder="Au" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">边界品位（单样入选下限）</span>
            <Input v-model.number="form.cutoffGrade" type="number" step="0.1" class="mt-1" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">最低工业品位（段平均下限）</span>
            <Input v-model.number="form.industrialGrade" type="number" step="0.1" class="mt-1" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">最小可采厚度（m）</span>
            <Input v-model.number="form.minMinableThickness" type="number" step="0.1" class="mt-1" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">夹石最大并入厚度（m）</span>
            <Input v-model.number="form.maxInternalWasteThickness" type="number" step="0.1" class="mt-1" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">夹石剔除厚度（m，≥ 并入厚度）</span>
            <Input v-model.number="form.wastePartingThickness" type="number" step="0.1" class="mt-1" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">矿体倾角（°，0~90 开区间）</span>
            <Input v-model.number="form.oreDip" type="number" step="1" class="mt-1" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">厚度口径</span>
            <select v-model="form.thicknessType" class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm">
              <option value="true">真厚度</option>
              <option value="vertical">垂直厚度</option>
              <option value="horizontal">水平厚度</option>
            </select>
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">投影方式</span>
            <select v-model="form.projectionType" class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm">
              <option value="horizontal">水平投影</option>
              <option value="vertical_long">垂直纵投影</option>
              <option value="vertical_cross">垂直横投影</option>
            </select>
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">体重取值</span>
            <select v-model="form.densityMode" class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm">
              <option value="lith_avg">按岩性平均</option>
              <option value="sample">按样品实测</option>
              <option value="mine_avg">按矿山平均</option>
              <option value="manual">手工指定</option>
            </select>
          </label>
          <label v-if="form.densityMode === 'manual'" class="block text-sm">
            <span class="text-muted-foreground">体重值（t/m³，1.0~5.0）</span>
            <Input v-model.number="form.densityValue" type="number" step="0.01" class="mt-1" />
          </label>
        </div>

        <!-- 口径自检 -->
        <div v-if="draftIssues.length" class="mt-3 rounded-md border border-destructive/40 bg-destructive/5 px-3 py-2">
          <p class="text-xs font-medium text-destructive">指标自检未通过</p>
          <ul class="mt-1 space-y-0.5">
            <li v-for="(m, i) in draftIssues" :key="i" class="text-xs text-destructive">· {{ m }}</li>
          </ul>
        </div>

        <!-- 未保存预演结果 -->
        <div v-if="draftPreview" class="mt-3 rounded-md border border-border p-3">
          <div class="flex items-center gap-2">
            <CheckCircle2 v-if="draftPreview.segmentCount" class="h-4 w-4 text-primary" />
            <TriangleAlert v-else class="h-4 w-4 text-amber-500" />
            <span class="text-xs font-medium">
              预演：{{ draftPreview.segmentCount }} 段，矿体 {{ draftPreview.totalLength.toFixed(2) }} m，
              加权品位 {{ formatGrade(draftPreview.avgGrade) }}
            </span>
          </div>
          <p v-for="(w, i) in draftPreview.warnings" :key="i" class="mt-1 text-[11px] text-amber-600">· {{ w }}</p>
        </div>

        <div class="mt-4 flex items-center justify-end gap-2">
          <label class="mr-auto flex items-center gap-1.5 text-xs text-muted-foreground">
            <input v-model="form.setCurrent" type="checkbox" />
            设为该项目当前方案
          </label>
          <Button variant="outline" size="sm" :disabled="previewing" @click="doDraftPreview">
            <Play class="h-3 w-3" />
            {{ previewing ? '预演中…' : '预演' }}
          </Button>
          <Button variant="outline" size="sm" @click="createOpen = false">取消</Button>
          <Button size="sm" :disabled="saving" @click="save">
            <Save class="h-3 w-3" />
            {{ saving ? '保存中…' : '保存方案' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>
  </PageSection>
</template>
