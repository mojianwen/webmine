<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { PencilRuler, Plus, RefreshCw, Save, TriangleAlert, Trash2 } from 'lucide-vue-next'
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
  addSectionExtrapApi,
  addSectionTaperApi,
  getSectionApi,
  listSectionSeriesApi,
  listSectionsApi,
  saveSectionPolygonsApi,
  type SectionDetailView,
  type SectionPolygonInput,
  type SectionSeriesView,
  type SectionView,
} from '../api/reserve'
import { listProjectsApi, type ProjectView } from '../api/project'
import SectionWall3D from '../components/SectionWall3D.vue'
import { useMine } from '../composables/useMine'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import { hasPermission } from '../stores/session'
import {
  extrapTypeLabel,
  formatArea,
  formatDepth,
  netAreaOf,
  parsePolygonText,
  parsePolygonWKT,
  polygonAreaUV,
  sectionPolygonKindLabel,
  taperBasisLabel,
  taperBasisTypes,
  taperTypeLabel,
  taperTypes,
} from '../lib/reserve'

/**
 * 断面编辑（PG-47 / F-C14、F-C15 / API-112、113、114）。
 *
 * 轮廓是断面法唯一的计算输入，所以这一页的三道关都要在界面上说清：
 *   ① 顶点 ≥ 3 个不同点（否则构不成多边形，算出来面积是 0，整段体积消失）；
 *   ② 不能自交（自交时 ST_Area 仍返回一个残值，用它算储量会得到一个"看起来正常"的小值）；
 *   ③ 夹石面积必须小于矿体（扣完为负说明标反了）。
 * 前端每改一次就即时算面积并与后端口径对照（鞋带公式 vs ST_Area），
 * 这样"面积突然变成 0"能在提交前就被看见。
 */

const route = useRoute()
const { mineId, error: mineError, ensureMine } = useMine()

const projects = ref<ProjectView[]>([])
const projectId = ref(0)
const series = ref<SectionSeriesView[]>([])
const activeSeriesId = ref(0)
const sections = ref<SectionView[]>([])
const activeSectionId = ref(0)
const detail = ref<SectionDetailView | null>(null)

const loading = ref(false)
const saving = ref(false)
const pageError = ref<PresentedError | null>(null)
/** 切片墙（S2）：保存轮廓后重拉一次，保证"编辑完立刻能看连不连着"。 */
const wallRef = ref<{ reload: () => Promise<void> } | null>(null)

interface DraftPolygon {
  polygonNo: string
  kind: string
  /** 断面局部坐标 [U, V]，首尾不重复（后端自动闭合）。 */
  points: [number, number][]
  text: string
  /** 已在库里的轮廓 id（新加的为 0）。 */
  id: number
}

const draft = ref<DraftPolygon[]>([])

const taperForm = reactive({
  polygonId: 0,
  taperType: 'to_point',
  u: 0,
  v: 0,
  taperObjectId: 0,
  basisType: 'hole_boundary',
})

const extrapForm = reactive({
  extrapType: 'distance',
  distance: 25,
  scaleRatio: 1.5,
  azimuth: 90,
  dip: 0,
  basisType: 'manual',
})

const canWrite = computed(() => hasPermission('res:section:update'))

const areas = computed(() =>
  netAreaOf(draft.value.map((p) => ({ kind: p.kind, area: polygonAreaUV(p.points) }))),
)

const draftIssue = computed<string | null>(() => {
  if (!draft.value.length) return '还没有轮廓：至少画一条矿体轮廓，这一页保存后才能参与计算'
  for (const p of draft.value) {
    if (p.points.length < 3) return `轮廓 ${p.polygonNo} 只有 ${p.points.length} 个不同顶点，至少要 3 个`
    if (polygonAreaUV(p.points) <= 0) return `轮廓 ${p.polygonNo} 的面积为 0（顶点共线或顺序混乱）`
  }
  if (areas.value.waste >= areas.value.ore && areas.value.ore > 0) {
    return `夹石面积 ${areas.value.waste.toFixed(2)} m² 不小于矿体 ${areas.value.ore.toFixed(2)} m²——查一下是不是标反了`
  }
  return null
})

const taperIssue = computed<string | null>(() => {
  if (!detail.value?.polygons.length) return '这个断面还没有已保存的轮廓，尖灭要挂在轮廓上'
  if (!taperForm.polygonId) return '请选择要尖灭的轮廓'
  if (taperForm.taperType === 'to_line' && !(taperForm.taperObjectId > 0)) {
    return '尖灭到线必须指定界线对象 id（不允许随手画一条线当依据）'
  }
  return null
})

onMounted(async () => {
  if (!(await ensureMine())) return
  await loadProjects()
})

watch(
  () => route.query.sectionId,
  (v) => {
    const id = Number(v)
    if (id > 0) void focusSection(id)
  },
)

async function loadProjects() {
  if (!mineId.value) return
  try {
    const { items } = await listProjectsApi(mineId.value, { projectType: 'reserve', size: 100 })
    projects.value = items
    const first = items[0]
    if (first) {
      projectId.value = first.id
      await loadSeries()
    }
  } catch (e) {
    pageError.value = presentError(e, '项目加载失败')
  }
}

async function loadSeries() {
  if (!mineId.value || !projectId.value) return
  loading.value = true
  pageError.value = null
  try {
    const { items } = await listSectionSeriesApi(mineId.value, projectId.value)
    series.value = items
    const wanted = Number(route.query.seriesId)
    const pick = items.find((s) => s.id === wanted) ?? items[0]
    if (pick) {
      activeSeriesId.value = pick.id
      await loadSections()
      const secId = Number(route.query.sectionId)
      if (secId > 0) await focusSection(secId)
      else if (sections.value.length) await selectSection(sections.value[0])
    }
  } catch (e) {
    pageError.value = presentError(e, '断面系列加载失败')
  } finally {
    loading.value = false
  }
}

async function loadSections() {
  if (!mineId.value || !activeSeriesId.value) return
  try {
    const { items } = await listSectionsApi(mineId.value, activeSeriesId.value)
    sections.value = items
  } catch (e) {
    sections.value = []
    toast({ title: '断面加载失败', description: toastText(e, '断面加载失败'), variant: 'error' })
  }
}

async function focusSection(id: number) {
  const found = sections.value.find((s) => s.id === id)
  if (!found) return
  await selectSection(found)
}

/**
 * 三维墙里点中一片断面 → 选中它并加载详情。
 *
 * 比 `focusSection` 多一层守卫：墙上点中的正是当前断面时不做任何事，
 * 否则每次点同一片都会重新拉一次详情、把正在编辑的草稿冲掉。
 */
function selectSectionById(id: number) {
  if (id === activeSectionId.value) return
  const found = sections.value.find((s) => s.id === id)
  if (found) void selectSection(found)
}

async function selectSection(s: SectionView) {
  activeSectionId.value = s.id
  await loadDetail()
}

async function loadDetail() {
  if (!mineId.value || !activeSectionId.value) return
  try {
    const res = await getSectionApi(mineId.value, activeSectionId.value)
    detail.value = res
    draft.value = res.polygons.map((p) => {
      const points = parsePolygonWKT(p.geometry)
      return {
        id: p.id,
        polygonNo: p.polygonNo,
        kind: p.kind,
        points,
        text: points.map((pt) => `${pt[0]}, ${pt[1]}`).join('\n'),
      }
    })
    taperForm.polygonId = res.polygons[0]?.id ?? 0
  } catch (e) {
    detail.value = null
    draft.value = []
    pageError.value = presentError(e, '断面详情加载失败')
  }
}

function addPolygon() {
  const no = `P${draft.value.length + 1}`
  draft.value.push({
    id: 0,
    polygonNo: no,
    kind: draft.value.some((p) => p.kind === 'ore') ? 'waste' : 'ore',
    points: [],
    text: '',
  })
}

function removePolygon(i: number) {
  draft.value.splice(i, 1)
}

/** 文本 → 顶点：解析失败时保留原文并给出行号提示，不要静默清空用户输入。 */
function syncText(i: number) {
  const row = draft.value[i]
  const parsed = parsePolygonText(row.text)
  row.points = parsed.points
  if (parsed.error) {
    toast({ title: `轮廓 ${row.polygonNo} 坐标有问题`, description: parsed.error, variant: 'error' })
  }
}

async function doSave() {
  if (!mineId.value || !detail.value || draftIssue.value) {
    toast({ title: '还不能保存', description: draftIssue.value ?? '', variant: 'error' })
    return
  }
  saving.value = true
  try {
    const polygons: SectionPolygonInput[] = draft.value.map((p) => ({
      polygonNo: p.polygonNo,
      kind: p.kind,
      coordinates: p.points,
    }))
    const res = await saveSectionPolygonsApi(mineId.value, activeSectionId.value, {
      version: detail.value.section.version,
      polygons,
    })
    toast({
      title: '轮廓已保存',
      description: `净面积 ${formatArea(res.totalArea)}，${res.polygonCount} 条轮廓`,
      variant: 'success',
    })
    await Promise.all([loadDetail(), loadSections()])
    // 保存后墙必须跟着变：这正是三维要解决的问题——"这条轮廓改完，相邻两片连上了没"
    await wallRef.value?.reload()
  } catch (e) {
    toast({ title: '保存失败', description: toastText(e, '保存失败'), variant: 'error' })
  } finally {
    saving.value = false
  }
}

async function doTaper() {
  if (!mineId.value || taperIssue.value) {
    toast({ title: '还不能提交尖灭', description: taperIssue.value ?? '', variant: 'error' })
    return
  }
  try {
    await addSectionTaperApi(mineId.value, activeSectionId.value, {
      polygonId: taperForm.polygonId,
      taperType: taperForm.taperType,
      taperPoint: taperForm.taperType === 'to_point' ? [taperForm.u, taperForm.v] : null,
      taperObjectId: taperForm.taperType === 'to_line' ? taperForm.taperObjectId : null,
      basisType: taperForm.basisType,
    })
    toast({ title: '已记录尖灭', description: taperTypeLabel(taperForm.taperType), variant: 'success' })
    await loadDetail()
  } catch (e) {
    toast({ title: '记录尖灭失败', description: toastText(e, '记录尖灭失败'), variant: 'error' })
  }
}

async function doExtrap() {
  if (!mineId.value) return
  try {
    await addSectionExtrapApi(mineId.value, activeSectionId.value, {
      extrapType: extrapForm.extrapType,
      distance: extrapForm.extrapType === 'distance' ? extrapForm.distance : null,
      scaleRatio: extrapForm.extrapType === 'scale_area' ? extrapForm.scaleRatio : null,
      azimuth: extrapForm.extrapType === 'azimuth_dip' ? extrapForm.azimuth : null,
      dip: extrapForm.extrapType === 'azimuth_dip' ? extrapForm.dip : null,
      basisType: extrapForm.basisType,
    })
    toast({ title: '已记录外推', description: extrapTypeLabel(extrapForm.extrapType), variant: 'success' })
    await Promise.all([loadDetail(), loadSections()])
  } catch (e) {
    toast({ title: '记录外推失败', description: toastText(e, '记录外推失败'), variant: 'error' })
  }
}
</script>

<template>
  <PageSection class="flex min-h-0 flex-col overflow-hidden lg:h-full"
    title="断面编辑"
    description="逐条断面画矿体轮廓（矿体减去夹石 = 净面积），必要时记录尖灭与外推。轮廓是断面法唯一的计算输入，自交或面积为 0 会被硬拦。"
    bare
  >
    <template #icon>
      <PencilRuler class="h-5 w-5 text-primary" />
    </template>

    <template #actions>
      <div class="flex flex-wrap items-center gap-2">
        <select
          v-model.number="projectId"
          class="h-8 rounded-md border border-border bg-card px-2 text-xs"
          @change="loadSeries"
        >
          <option v-if="!projects.length" :value="0">暂无储量项目</option>
          <option v-for="p in projects" :key="p.id" :value="p.id">{{ p.name }}</option>
        </select>
        <select
          v-model.number="activeSeriesId"
          class="h-8 rounded-md border border-border bg-card px-2 text-xs"
          @change="loadSections"
        >
          <option v-if="!series.length" :value="0">暂无断面系列</option>
          <option v-for="s in series" :key="s.id" :value="s.id">{{ s.code }} · {{ s.name }}</option>
        </select>
        <Button variant="outline" size="sm" :disabled="loading" @click="loadDetail">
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

    <div v-else class="grid min-h-0 flex-1 grid-cols-1 gap-4 overflow-y-auto px-6 py-4 lg:grid-cols-[260px_1fr]">
      <!-- 左：断面清单 -->
      <div class="space-y-2">
        <p class="text-xs font-medium">断面（{{ sections.length }} 条）</p>
        <div class="max-h-[70vh] space-y-1 overflow-auto">
          <button
            v-for="s in sections"
            :key="s.id"
            class="w-full rounded px-2 py-1.5 text-left text-[11px] hover:bg-muted"
            :class="s.id === activeSectionId ? 'bg-muted' : ''"
            @click="selectSection(s)"
          >
            <span class="flex items-center justify-between">
              <span class="font-mono font-medium">{{ s.sectionNo }}</span>
              <Badge :variant="s.polygonCount ? 'default' : 'outline'" class="text-[9px]">
                {{ s.polygonCount ? formatArea(s.areaTotal) : '无矿' }}
              </Badge>
            </span>
            <span class="mt-0.5 block text-muted-foreground">
              桩号 {{ formatDepth(s.station) }} · {{ s.polygonCount }} 条轮廓
            </span>
          </button>
          <p v-if="!sections.length" class="text-[11px] text-muted-foreground">
            这个系列还没有断面，请先到「断面系列管理」切制。
          </p>
        </div>
      </div>

      <!-- 右：编辑区 -->
      <div class="space-y-3">
        <EmptyState
          v-if="!detail"
          title="还没有选中断面"
          description="左侧点一条断面，这里会列出它的轮廓、尖灭与外推记录，并可以粘贴坐标快速录入。"
        />

        <template v-else>
          <!--
            切片墙（S2）：放右栏顶部而不是页面最上方——这样左侧清单、墙上高亮、
            右侧轮廓编辑三者同屏，点一片看一条，不需要来回滚。
          -->
          <SectionWall3D
            v-if="activeSeriesId > 0"
            ref="wallRef"
            :mine-id="mineId ?? 0"
            :series-id="activeSeriesId"
            :focus-section-id="activeSectionId"
            :height="400"
            @pick="selectSectionById"
          />

          <div class="grid grid-cols-2 gap-2 md:grid-cols-4">
            <div class="rounded-lg border border-border p-2">
              <p class="text-[11px] text-muted-foreground">矿体面积</p>
              <p class="text-lg font-semibold tabular-nums">{{ formatArea(areas.ore) }}</p>
            </div>
            <div class="rounded-lg border border-border p-2">
              <p class="text-[11px] text-muted-foreground">夹石面积</p>
              <p class="text-lg font-semibold tabular-nums">{{ formatArea(areas.waste) }}</p>
            </div>
            <div class="rounded-lg border border-border p-2">
              <p class="text-[11px] text-muted-foreground">净面积（参与计算）</p>
              <p class="text-lg font-semibold tabular-nums">{{ formatArea(areas.net) }}</p>
            </div>
            <div class="rounded-lg border border-border p-2">
              <p class="text-[11px] text-muted-foreground">断面版本</p>
              <p class="text-lg font-semibold tabular-nums">v{{ detail.section.version }}</p>
            </div>
          </div>

          <div
            v-if="draftIssue"
            class="rounded-lg border border-amber-500/40 bg-amber-500/5 px-3 py-1.5 text-[11px]"
          >
            {{ draftIssue }}
          </div>

          <!-- 轮廓 -->
          <div class="space-y-2">
            <div class="flex items-center justify-between">
              <p class="text-xs font-medium">轮廓（{{ draft.length }} 条，坐标是 [水平距基线 U, 高程 V]）</p>
              <div class="flex gap-1">
                <Button v-if="canWrite" variant="outline" size="sm" @click="addPolygon">
                  <Plus class="h-3.5 w-3.5" />
                  添加轮廓
                </Button>
                <Button v-if="canWrite" size="sm" :disabled="saving || !!draftIssue" @click="doSave">
                  <Save class="h-3.5 w-3.5" />
                  {{ saving ? '保存中…' : '保存轮廓' }}
                </Button>
              </div>
            </div>

            <div v-for="(p, i) in draft" :key="i" class="rounded-lg border border-border p-2">
              <div class="flex flex-wrap items-center gap-2 text-[11px]">
                <span class="font-mono font-medium">{{ p.polygonNo }}</span>
                <select
                  v-model="p.kind"
                  class="h-7 rounded-md border border-border bg-card px-1 text-[11px]"
                >
                  <option value="ore">矿体</option>
                  <option value="waste">夹石（扣减）</option>
                  <option value="hole">空洞（不参与面积）</option>
                </select>
                <Badge variant="outline" class="text-[9px]">{{ sectionPolygonKindLabel(p.kind) }}</Badge>
                <span class="tabular-nums text-muted-foreground">
                  {{ formatArea(polygonAreaUV(p.points)) }} / {{ p.points.length }} 点
                </span>
                <Button
                  v-if="canWrite"
                  variant="ghost"
                  size="sm"
                  class="ml-auto h-7 px-2 text-[11px]"
                  @click="removePolygon(i)"
                >
                  <Trash2 class="h-3 w-3" />
                  删除
                </Button>
              </div>
              <textarea
                v-model="p.text"
                rows="4"
                placeholder="每行一个点：U, V（可从 CAD 剖面或 Excel 整列粘贴）"
                class="mt-1 w-full rounded-md border border-border bg-card p-2 font-mono text-[11px]"
                :readonly="!canWrite"
                @change="syncText(i)"
              />
            </div>

            <p v-if="!draft.length" class="text-[11px] text-muted-foreground">
              还没有轮廓。点「添加轮廓」，把矿体边界的坐标粘进去（首尾不用重复，服务端自动闭合）。
            </p>
          </div>

          <!-- 尖灭 / 外推 -->
          <div class="grid grid-cols-1 gap-3 md:grid-cols-2">
            <div class="rounded-lg border border-border p-3">
              <p class="text-xs font-medium">记录尖灭（API-113）</p>
              <p class="mt-1 text-[11px] text-muted-foreground">
                尖灭挂在<strong>轮廓</strong>上而不是断面上：同一断面可能有两块矿体，只有其中一块在端部尖灭。
              </p>
              <label class="mt-2 block text-xs">
                <span class="text-muted-foreground">轮廓</span>
                <select
                  v-model.number="taperForm.polygonId"
                  class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
                >
                  <option v-for="p in detail.polygons" :key="p.id" :value="p.id">
                    {{ p.polygonNo }} · {{ sectionPolygonKindLabel(p.kind) }} · {{ formatArea(p.areaValue) }}
                  </option>
                  <option v-if="!detail.polygons.length" :value="0">请先保存轮廓</option>
                </select>
              </label>
              <div class="mt-2 grid grid-cols-2 gap-2">
                <label class="block text-xs">
                  <span class="text-muted-foreground">尖灭方式</span>
                  <select
                    v-model="taperForm.taperType"
                    class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
                  >
                    <option v-for="t in taperTypes" :key="t" :value="t">{{ taperTypeLabel(t) }}</option>
                  </select>
                </label>
                <label class="block text-xs">
                  <span class="text-muted-foreground">依据</span>
                  <select
                    v-model="taperForm.basisType"
                    class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
                  >
                    <option v-for="b in taperBasisTypes" :key="b" :value="b">{{ taperBasisLabel(b) }}</option>
                  </select>
                </label>
              </div>
              <div v-if="taperForm.taperType === 'to_point'" class="mt-2 grid grid-cols-2 gap-2">
                <label class="block text-xs">
                  <span class="text-muted-foreground">尖灭点 U</span>
                  <Input v-model.number="taperForm.u" type="number" step="0.1" class="mt-1 h-8 text-xs" />
                </label>
                <label class="block text-xs">
                  <span class="text-muted-foreground">尖灭点 V</span>
                  <Input v-model.number="taperForm.v" type="number" step="0.1" class="mt-1 h-8 text-xs" />
                </label>
              </div>
              <label v-else class="mt-2 block text-xs">
                <span class="text-muted-foreground">界线对象 id（必填，不允许随手画线）</span>
                <Input v-model.number="taperForm.taperObjectId" type="number" class="mt-1 h-8 text-xs" />
              </label>
              <p v-if="taperIssue" class="mt-1 text-[11px] text-amber-600">{{ taperIssue }}</p>
              <Button
                v-if="canWrite"
                class="mt-2 w-full"
                variant="outline"
                size="sm"
                :disabled="!!taperIssue"
                @click="doTaper"
              >
                记录尖灭
              </Button>
            </div>

            <div class="rounded-lg border border-border p-3">
              <p class="text-xs font-medium">记录外推（API-114）</p>
              <p class="mt-1 text-[11px] text-muted-foreground">
                外推距离上限 = 工程间距 × 允许倍数（默认 2 倍），超了会被 50005 拦下。
              </p>
              <div class="mt-2 grid grid-cols-2 gap-2">
                <label class="block text-xs">
                  <span class="text-muted-foreground">外推方式</span>
                  <select
                    v-model="extrapForm.extrapType"
                    class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
                  >
                    <option value="distance">按距离外推</option>
                    <option value="scale_area">按面积缩放</option>
                    <option value="azimuth_dip">按方位倾角</option>
                  </select>
                </label>
                <label class="block text-xs">
                  <span class="text-muted-foreground">依据</span>
                  <select
                    v-model="extrapForm.basisType"
                    class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
                  >
                    <option v-for="b in taperBasisTypes" :key="b" :value="b">{{ taperBasisLabel(b) }}</option>
                  </select>
                </label>
              </div>
              <div v-if="extrapForm.extrapType === 'distance'" class="mt-2">
                <label class="block text-xs">
                  <span class="text-muted-foreground">外推距离（m）</span>
                  <Input v-model.number="extrapForm.distance" type="number" step="1" class="mt-1 h-8 text-xs" />
                </label>
              </div>
              <div v-else-if="extrapForm.extrapType === 'scale_area'" class="mt-2">
                <label class="block text-xs">
                  <span class="text-muted-foreground">面积缩放比例（≤ 3）</span>
                  <Input v-model.number="extrapForm.scaleRatio" type="number" step="0.1" class="mt-1 h-8 text-xs" />
                </label>
              </div>
              <div v-else class="mt-2 grid grid-cols-2 gap-2">
                <label class="block text-xs">
                  <span class="text-muted-foreground">方位角（°）</span>
                  <Input v-model.number="extrapForm.azimuth" type="number" step="1" class="mt-1 h-8 text-xs" />
                </label>
                <label class="block text-xs">
                  <span class="text-muted-foreground">倾角（°）</span>
                  <Input v-model.number="extrapForm.dip" type="number" step="1" class="mt-1 h-8 text-xs" />
                </label>
              </div>
              <Button v-if="canWrite" class="mt-2 w-full" variant="outline" size="sm" @click="doExtrap">
                记录外推
              </Button>
              <Button v-else class="mt-2 w-full" variant="outline" size="sm" disabled>
                需要 res:section:update 权限
              </Button>
            </div>
          </div>

          <!-- 已记录的尖灭与外推 -->
          <div class="grid grid-cols-1 gap-3 md:grid-cols-2">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>尖灭记录</TableHead>
                  <TableHead class="w-24">方式</TableHead>
                  <TableHead class="w-24">依据</TableHead>
                  <TableHead class="w-24 text-right">面积（前→后）</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                <TableRow v-for="t in detail.tapers" :key="t.id">
                  <TableCell class="font-mono text-[11px]">#{{ t.sectionPolygonId }}</TableCell>
                  <TableCell class="text-[10px]">{{ taperTypeLabel(t.taperType) }}</TableCell>
                  <TableCell class="text-[10px]">{{ taperBasisLabel(t.basisType) }}</TableCell>
                  <TableCell class="text-right tabular-nums text-[11px]">
                    {{ t.areaBefore?.toFixed(2) ?? '—' }} → {{ t.areaAfter?.toFixed(2) ?? '—' }}
                  </TableCell>
                </TableRow>
                <TableRow v-if="!detail.tapers.length">
                  <TableCell colspan="4" class="text-xs text-muted-foreground">没有尖灭记录</TableCell>
                </TableRow>
              </TableBody>
            </Table>

            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>外推记录</TableHead>
                  <TableHead class="w-28">方式</TableHead>
                  <TableHead class="w-20 text-right">距离/比例</TableHead>
                  <TableHead class="w-24">依据</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                <TableRow v-for="e in detail.extreps" :key="e.id">
                  <TableCell class="font-mono text-[11px]">#{{ e.id }}</TableCell>
                  <TableCell class="text-[10px]">{{ extrapTypeLabel(e.extrapType) }}</TableCell>
                  <TableCell class="text-right tabular-nums text-[11px]">
                    {{ e.distance !== null ? `${e.distance} m` : e.scaleRatio !== null ? `×${e.scaleRatio}` : '—' }}
                  </TableCell>
                  <TableCell class="text-[10px]">{{ e.basisType ? taperBasisLabel(e.basisType) : '—' }}</TableCell>
                </TableRow>
                <TableRow v-if="!detail.extreps.length">
                  <TableCell colspan="4" class="text-xs text-muted-foreground">没有外推记录</TableCell>
                </TableRow>
              </TableBody>
            </Table>
          </div>
        </template>
      </div>
    </div>
  </PageSection>
</template>
