<script setup lang="ts">
/**
 * 测量数据导入（PG-60 / API-135 新建导线、API-136 单组支距成断面、API-137 批量导入）
 *
 * 这一页解决的是"外业本子上的数字怎么进系统"：
 *   ① 导线 = 巷道名 + 一串测站（三维坐标）。测站顺序就是导线走向，断面沿它定位；
 *   ② 一组支距 = 一个断面。步距是**累积桩号**，同一导线内必须严格递增（EX-52/70002）；
 *   ③ 断面落在哪儿由"沿导线插值 + 局部坐标转世界坐标"算出，所以先有测站才能录支距。
 *
 * UI-69 是硬约束：center_offset（中心偏移）的输入框不得单独存在，旁边必须有随输入
 * 实时重绘的剖面示意图，"只给输入框的页面判为不合格"。本页的右半部分就是这个图，
 * 且把中线、底板、拱顶、中心偏移量都标在图上——这几个量正是最容易搞反的。
 *
 * 前端预览面积只用于当场看形状；落库面积来自后端 pkg/calc（半圆拱用解析式），
 * 提交后以返回值为准。两处若差得明显，说明本地预览公式与服务端不一致，需要查而不是"信一个"。
 */
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import {
  CheckCircle2,
  LineChart,
  Plus,
  RefreshCw,
  Ruler,
  TriangleAlert,
  Trash2,
  Upload,
} from 'lucide-vue-next'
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
  addOffsetApi,
  createTraverseApi,
  deleteTraverseApi,
  getTraverseApi,
  listTraversesApi,
  startOffsetImportApi,
  type SectionView,
  type StationInput,
  type TraverseDetail,
  type TraverseView,
} from '../api/survey'
import { getTaskApi, type TaskView } from '../api/task'
import { uploadFileApi } from '../api/request'
import { useMine } from '../composables/useMine'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import {
  ADVANCE_MODE_LABEL,
  GENERATEABLE_TYPES,
  SECTION_TYPE_LABEL,
  TRAVERSE_TYPE_LABEL,
  checkOffsetInput,
  fmt2,
  fmt3,
  fmtDist,
  frameSection,
  previewSection,
  type OffsetInput,
} from '../lib/survey'
import { isActive, statusMeta } from '../lib/task'
import { hasPermission } from '../stores/session'

const { mineId, error: mineError, ensureMine } = useMine()
const route = useRoute()

const canWrite = hasPermission('survey:traverse:update')

// ===== 导线列表 =====

const traverses = ref<TraverseView[]>([])
const keyword = ref('')
const loading = ref(false)
const pageError = ref<PresentedError | null>(null)
const selectedId = ref<number | null>(null)
const detail = ref<TraverseDetail | null>(null)
const detailLoading = ref(false)

const selected = computed(() => detail.value?.traverse ?? null)
const stations = computed(() => detail.value?.stations ?? [])

async function loadTraverses(keepSelection = true) {
  if (!(await ensureMine())) return
  loading.value = true
  pageError.value = null
  try {
    const rows = await listTraversesApi(mineId.value!, keyword.value)
    traverses.value = rows
    // 选中项在刷新后仍存在就保持；否则自动选第一条（避免右侧空白造成"创建失败"的错觉）。
    if (keepSelection && selectedId.value) {
      if (!rows.some((r) => r.id === selectedId.value)) {
        selectedId.value = rows[0]?.id ?? null
      }
    } else {
      selectedId.value = rows[0]?.id ?? null
    }
    if (selectedId.value) await loadDetail(selectedId.value)
    else detail.value = null
  } catch (e) {
    pageError.value = presentError(e, '读取导线列表失败')
  } finally {
    loading.value = false
  }
}

async function loadDetail(id: number) {
  if (!mineId.value) return
  detailLoading.value = true
  try {
    detail.value = await getTraverseApi(mineId.value, id)
    offsets.value = detail.value.sections.map(sectionToOffsetRow)
    // 站序/桩号默认接在最后一组之后（现场是接着量的）。
    // 注意 last 可能是 undefined：空导线时不要写"last.stepDist"，那是运行期崩。
    const last = offsets.value[offsets.value.length - 1]
    form.stationSeq = offsets.value.length ? Math.max(...offsets.value.map((o) => o.seq)) + 1 : 1
    form.stepDist = last ? Number((last.stepDist + 5).toFixed(3)) : 5
  } catch (e) {
    pageError.value = presentError(e, '读取导线详情失败')
    detail.value = null
  } finally {
    detailLoading.value = false
  }
}

async function pick(id: number) {
  if (selectedId.value === id) return
  selectedId.value = id
  lastResult.value = null
  await loadDetail(id)
}

// ===== 新建导线 =====

const createOpen = ref(false)
const creating = ref(false)
const createError = ref<PresentedError | null>(null)

interface StationRow {
  stationNo: string
  stationName: string
  e: string
  n: string
  z: string
  roofElev: string
  floorElev: string
}

function blankStation(): StationRow {
  return { stationNo: '', stationName: '', e: '', n: '', z: '', roofElev: '', floorElev: '' }
}

const createForm = reactive({
  code: '',
  tunnelName: '',
  traverseType: 'main',
  stations: [blankStation(), blankStation()] as StationRow[],
})

function resetCreate() {
  createForm.code = ''
  createForm.tunnelName = ''
  createForm.traverseType = 'main'
  createForm.stations = [blankStation(), blankStation()]
  createError.value = null
}

function addStationRow() {
  createForm.stations.push(blankStation())
}

function removeStationRow(i: number) {
  if (createForm.stations.length <= 2) {
    toast({ title: '导线至少需要 2 个测站', variant: 'error' })
    return
  }
  createForm.stations.splice(i, 1)
}

/**
 * 测站输入全部用**字符串**承接：坐标必须区分"没填"与"填了 0"，
 * 而 <input type="number"> 配 v-model 会被 Vue 强制转成 number，空值变 ''、
 * 写一半的 "-" 变 NaN，随后的 .trim() 直接抛异常把整页打白。
 */
function stationNumber(v: string, label: string, required: boolean): number | null {
  const s = String(v ?? '').trim()
  if (s === '') {
    if (required) throw new Error(`${label}不能为空`)
    return null
  }
  const n = Number(s)
  if (!Number.isFinite(n)) throw new Error(`${label} “${s}” 不是有效数字`)
  return n
}

const createIssue = computed<string | null>(() => {
  if (!createForm.code.trim()) return '导线编号必填'
  if (!createForm.tunnelName.trim()) return '巷道名称必填'
  if (createForm.stations.length < 2) return '至少需要 2 个测站'
  const seen = new Set<string>()
  for (let i = 0; i < createForm.stations.length; i++) {
    const s = createForm.stations[i]
    const no = s.stationNo.trim()
    if (!no) return `第 ${i + 1} 个测站缺测点号`
    if (seen.has(no)) return `测点号 ${no} 重复`
    seen.add(no)
    for (const [v, label] of [
      [s.e, '东坐标'],
      [s.n, '北坐标'],
      [s.z, '高程'],
    ] as const) {
      if (String(v).trim() === '') return `第 ${i + 1} 个测站（${no}）缺${label}`
      if (!Number.isFinite(Number(v))) return `第 ${i + 1} 个测站（${no}）的${label}不是数字`
    }
  }
  return null
})

async function submitCreate() {
  if (!mineId.value || createIssue.value) return
  creating.value = true
  createError.value = null
  try {
    const payload = {
      code: createForm.code.trim(),
      tunnelName: createForm.tunnelName.trim(),
      traverseType: createForm.traverseType,
      stations: createForm.stations.map((s, i): StationInput => {
        const roof = stationNumber(s.roofElev, `第 ${i + 1} 个测站的顶板高程`, false)
        const floor = stationNumber(s.floorElev, `第 ${i + 1} 个测站的底板高程`, false)
        return {
          stationNo: s.stationNo.trim(),
          stationName: s.stationName.trim(),
          e: stationNumber(s.e, `第 ${i + 1} 个测站的东坐标`, true)!,
          n: stationNumber(s.n, `第 ${i + 1} 个测站的北坐标`, true)!,
          z: stationNumber(s.z, `第 ${i + 1} 个测站的高程`, true)!,
          roofElev: roof,
          floorElev: floor,
        }
      }),
    }
    const res = await createTraverseApi(mineId.value, payload)
    toast({ title: `导线 ${res.traverse.code} 已创建`, description: `${res.stations.length} 个测站` })
    createOpen.value = false
    resetCreate()
    selectedId.value = res.traverse.id
    await loadTraverses(true)
    // 兜底：刷新没带回这条（分页/延迟）时至少右侧不为空
    if (!traverses.value.some((t) => t.id === res.traverse.id)) {
      traverses.value = [res.traverse, ...traverses.value]
      detail.value = res
    }
  } catch (e) {
    createError.value = presentError(e, '创建导线失败')
  } finally {
    creating.value = false
  }
}

// ===== 删除导线 =====

const pendingDelete = ref<TraverseView | null>(null)
const deleting = ref(false)

async function confirmDelete() {
  if (!mineId.value || !pendingDelete.value) return
  deleting.value = true
  try {
    await deleteTraverseApi(mineId.value, pendingDelete.value.id)
    toast({ title: `导线 ${pendingDelete.value.code} 已作废` })
    pendingDelete.value = null
    selectedId.value = null
    await loadTraverses(false)
  } catch (e) {
    toast({ title: '删除失败', description: toastText(e), variant: 'error' })
  } finally {
    deleting.value = false
  }
}

// ===== 支距录入 =====

interface OffsetRowView {
  seq: number
  stepDist: number
  leftDist: number
  rightDist: number
  upHeight: number
  downHeight: number
  sectionNo: string
  sectionType: string
  area: number | null
  perimeter: number | null
  sectionId: number | null
}

const offsets = ref<OffsetRowView[]>([])

/** 断面列表里含 params（原始支距），用来把"支距明细"与"断面"拼成一张表。 */
function sectionToOffsetRow(s: SectionView): OffsetRowView {
  const p = (s.params ?? {}) as Record<string, number>
  return {
    seq: Number(p.stationSeq ?? 0),
    stepDist: Number(p.stepDist ?? s.station ?? 0),
    leftDist: Number(p.leftDist ?? 0),
    rightDist: Number(p.rightDist ?? 0),
    upHeight: Number(p.upHeight ?? 0),
    downHeight: Number(p.downHeight ?? 0),
    sectionNo: s.sectionNo,
    sectionType: s.sectionType,
    area: s.area,
    perimeter: s.perimeter,
    sectionId: s.id,
  }
}

const form = reactive({
  stationSeq: 1,
  stepDist: 5,
  leftDist: 1.2,
  rightDist: 1.2,
  upHeight: 1.4,
  downHeight: 1.0,
  sectionType: 'rect' as string,
  advanceMode: 'centerline',
})

/** 表单 → 局部预览输入。数字输入可能被清空（NaN），统一兜 0，让预览显示"非法"而不是崩。 */
const previewInput = computed<OffsetInput>(() => ({
  stationSeq: Number(form.stationSeq) || 0,
  stepDist: Number(form.stepDist) || 0,
  leftDist: Number(form.leftDist) || 0,
  rightDist: Number(form.rightDist) || 0,
  upHeight: Number(form.upHeight) || 0,
  downHeight: Number(form.downHeight) || 0,
  sectionType: form.sectionType,
  advanceMode: form.advanceMode,
}))

const preview = computed(() => previewSection(previewInput.value))
const frame = computed(() =>
  preview.value.points.length ? frameSection(preview.value.points, { width: 320, height: 210, pad: 28 }) : null,
)

const submitIssue = computed<string | null>(() => {
  if (!selectedId.value) return '请先在左侧选择一条导线'
  if (selected.value && selected.value.stationCount < 2) return '该导线测站不足 2 个，无法定位断面'
  return checkOffsetInput(previewInput.value) ?? preview.value.error
})

const submitting = ref(false)
const lastResult = ref<{
  area: number | null
  perimeter: number | null
  warnings: string[]
  areaMatched: boolean
  sectionNo: string
} | null>(null)

async function submitOffset() {
  if (!mineId.value || !selectedId.value || submitIssue.value) return
  submitting.value = true
  try {
    const res = await addOffsetApi(mineId.value, selectedId.value, {
      stationSeq: previewInput.value.stationSeq,
      stepDist: previewInput.value.stepDist,
      leftDist: previewInput.value.leftDist,
      rightDist: previewInput.value.rightDist,
      upHeight: previewInput.value.upHeight,
      downHeight: previewInput.value.downHeight,
      sectionType: previewInput.value.sectionType,
      advanceMode: previewInput.value.advanceMode,
    })
    lastResult.value = {
      area: res.section.area,
      perimeter: res.section.perimeter,
      warnings: res.warnings ?? [],
      areaMatched: res.areaMatched,
      sectionNo: res.section.sectionNo,
    }
    toast({
      title: `断面 ${res.section.sectionNo} 已生成`,
      description: `面积 ${fmt2(res.section.area)} m²、周长 ${fmt2(res.section.perimeter)} m`,
    })
    // 站序/桩号顺延，方便连着录下一组
    form.stationSeq = previewInput.value.stationSeq + 1
    form.stepDist = Number((previewInput.value.stepDist + 5).toFixed(3))
    await loadDetail(selectedId.value)
    await loadTraverses(true)
  } catch (e) {
    toast({ title: '录入失败', description: toastText(e), variant: 'error' })
  } finally {
    submitting.value = false
  }
}

// ===== 批量导入 =====

const importFile = ref<File | null>(null)
const importFileId = ref(0)
const importUploading = ref(false)
const importType = ref('rect')
const importStarting = ref(false)
const importTaskId = ref<number | null>(null)
const importTask = ref<TaskView | null>(null)
let pollTimer: number | undefined

function onPickFile(e: Event) {
  const el = e.target as HTMLInputElement
  importFile.value = el.files?.[0] ?? null
  // 换文件必须作废旧 fileId：否则用户改完表重新选文件，提交的仍是上一份内容，
  // 界面上看"导入成功"，实际入的是旧数据。
  importFileId.value = 0
  importTaskId.value = null
  importTask.value = null
}

async function uploadImportFile(): Promise<number | null> {
  if (!mineId.value || !importFile.value) return null
  importUploading.value = true
  try {
    const f = await uploadFileApi(importFile.value, {
      purpose: 'geo_import',
      bizType: 'survey_offset',
      mineId: mineId.value,
    })
    importFileId.value = f.id
    toast({ title: '文件已上传', description: `${f.originalName}（${(f.sizeBytes / 1024).toFixed(1)} KB）` })
    return f.id
  } catch (e) {
    toast({ title: '上传失败', description: toastText(e), variant: 'error' })
    return null
  } finally {
    importUploading.value = false
  }
}

async function startImport() {
  if (!mineId.value || !selectedId.value) return
  importStarting.value = true
  try {
    let fileId = importFileId.value
    if (!fileId) {
      const uploaded = await uploadImportFile()
      if (!uploaded) return
      fileId = uploaded
    }
    const res = await startOffsetImportApi(mineId.value, {
      traverseId: selectedId.value,
      fileId,
      sectionType: importType.value,
    })
    importTaskId.value = res.taskId
    importTask.value = null
    startPoll()
  } catch (e) {
    toast({ title: '提交导入失败', description: toastText(e), variant: 'error' })
  } finally {
    importStarting.value = false
  }
}

function stopPoll() {
  if (pollTimer !== undefined) {
    window.clearInterval(pollTimer)
    pollTimer = undefined
  }
}

function startPoll() {
  stopPoll()
  pollTimer = window.setInterval(async () => {
    if (!mineId.value || !importTaskId.value) {
      stopPoll()
      return
    }
    try {
      const t = await getTaskApi(mineId.value, importTaskId.value)
      importTask.value = t
      if (!isActive(t.status)) {
        stopPoll()
        if (t.status === 'succeeded') {
          toast({ title: '批量导入完成', description: '明细已刷新' })
        } else {
          toast({ title: '批量导入未成功', description: t.errorMessage || statusMeta(t.status).label, variant: 'error' })
        }
        if (selectedId.value) await loadDetail(selectedId.value)
        await loadTraverses(true)
      }
    } catch {
      stopPoll()
    }
  }, 1500)
}

// ===== 生命周期 =====

onMounted(async () => {
  await loadTraverses(false)
  // 从任务中心/别处跳转过来时带 traverseId，直接打开那条
  const qid = Number(route.query.traverseId)
  if (Number.isFinite(qid) && qid > 0) {
    selectedId.value = qid
    await loadDetail(qid)
  }
})

onBeforeUnmount(stopPoll)

watch(keyword, () => {
  void loadTraverses(false)
})

/** 剖面图上的标注：中线、底板、拱顶相对中线的高差。 */
const marks = computed(() => {
  if (!frame.value) return null
  return {
    floor: -previewInput.value.downHeight,
    ceil: previewInput.value.upHeight,
    center: preview.value.centerOffset,
  }
})
</script>

<template>
  <div class="flex min-h-0 flex-col gap-3 lg:h-full">
    <div v-if="mineError" class="shrink-0 rounded-lg border border-amber-500/40 bg-amber-500/10 p-4 text-sm">
      <TriangleAlert class="mr-1 inline size-4" />{{ mineError.message }}
    </div>

    <PageSection
      bare
      title="测量数据导入"
      description="导线（巷道名 + 测站）是骨架，支距是断面的原始数据。一组支距即刻生成一个断面。"
      class="flex min-h-0 flex-1 flex-col overflow-hidden"
    >
      <template #icon><Ruler class="size-5 text-primary" /></template>
      <template #actions>
        <Button variant="outline" size="sm" :disabled="loading" @click="loadTraverses(true)">
          <RefreshCw class="mr-1 size-3.5" :class="{ 'animate-spin': loading }" />刷新
        </Button>
      </template>

      <div v-if="pageError" class="m-4 shrink-0 rounded-lg border border-red-500/40 bg-red-500/10 p-3 text-sm">
        {{ pageError.message }}
      </div>

      <div class="grid min-h-0 flex-1 gap-4 overflow-hidden p-4 lg:grid-cols-12 lg:grid-rows-1">
        <!-- ===== 左：导线列表 ===== -->
        <div class="flex min-h-0 flex-col lg:col-span-4">
          <div class="flex min-h-0 flex-1 flex-col rounded-lg border border-border">
            <div class="flex items-center gap-2 border-b border-border p-2">
              <Input v-model="keyword" class="h-8 text-xs" placeholder="按编号/巷道名搜索" />
              <Button v-if="canWrite" size="sm" class="shrink-0" @click="createOpen = true; resetCreate()">
                <Plus class="mr-1 size-3.5" />新建
              </Button>
            </div>

            <EmptyState
              v-if="!loading && traverses.length === 0"
              title="还没有导线"
              description="外业数据的第一步是建导线：填巷道名与测站坐标，之后才能录支距生成断面。"
              class="m-3"
            />

            <ul v-else class="min-h-0 flex-1 divide-y divide-border overflow-auto">
              <li
                v-for="t in traverses"
                :key="t.id"
                class="cursor-pointer px-3 py-2 text-xs transition-colors hover:bg-muted/60"
                :class="t.id === selectedId ? 'bg-primary/10' : ''"
                @click="pick(t.id)"
              >
                <div class="flex items-center gap-2">
                  <span class="font-medium">{{ t.code }}</span>
                  <Badge variant="outline">{{ TRAVERSE_TYPE_LABEL[t.traverseType] ?? t.traverseType }}</Badge>
                  <button
                    v-if="canWrite"
                    class="ml-auto text-muted-foreground hover:text-red-600"
                    title="作废导线"
                    @click.stop="pendingDelete = t"
                  >
                    <Trash2 class="size-3.5" />
                  </button>
                </div>
                <div class="mt-1 text-muted-foreground">{{ t.tunnelName }}</div>
                <div class="mt-1 flex flex-wrap gap-x-3 text-[11px] text-muted-foreground">
                  <span>长 {{ fmt3(t.totalLength) }} m</span>
                  <span>测站 {{ t.stationCount }}</span>
                  <span>支距 {{ t.offsetCount }}</span>
                  <span>断面 {{ t.sectionCount }}</span>
                </div>
              </li>
            </ul>
          </div>
        </div>

        <!-- ===== 右：录入与明细 ===== -->
        <div class="min-h-0 overflow-y-auto pr-1 lg:col-span-8">
          <EmptyState
            v-if="!selectedId"
            title="请选择一条导线"
            description="左侧选一条导线后，这里可以录入支距、看实时剖面示意图，也可以批量导入支距表。"
          />

          <div v-else class="space-y-4">
            <div v-if="detailLoading" class="rounded-lg border border-border p-4 text-xs text-muted-foreground">
              正在读取导线…
            </div>

            <template v-else-if="selected">
              <!-- 测站摘要 -->
              <div class="rounded-lg border border-border p-3">
                <div class="flex flex-wrap items-center gap-2 text-xs">
                  <span class="text-sm font-medium">{{ selected.code }} · {{ selected.tunnelName }}</span>
                  <Badge variant="outline">{{ TRAVERSE_TYPE_LABEL[selected.traverseType] ?? selected.traverseType }}</Badge>
                  <span class="text-muted-foreground">
                    {{ selected.fromPoint }} → {{ selected.toPoint }}，总长 {{ fmt3(selected.totalLength) }} m
                  </span>
                </div>
                <div class="mt-2 overflow-x-auto">
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead class="h-7 text-[11px]">序</TableHead>
                        <TableHead class="h-7 text-[11px]">测点号</TableHead>
                        <TableHead class="h-7 text-[11px]">东 E</TableHead>
                        <TableHead class="h-7 text-[11px]">北 N</TableHead>
                        <TableHead class="h-7 text-[11px]">高程 Z</TableHead>
                        <TableHead class="h-7 text-[11px]">顶/底板</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      <TableRow v-for="s in stations" :key="s.id">
                        <TableCell class="py-1 text-[11px]">{{ s.seq }}</TableCell>
                        <TableCell class="py-1 text-[11px]">
                          {{ s.stationNo }}
                          <span v-if="s.stationName" class="text-muted-foreground">（{{ s.stationName }}）</span>
                        </TableCell>
                        <TableCell class="py-1 text-[11px] tabular-nums">{{ fmt3(s.e) }}</TableCell>
                        <TableCell class="py-1 text-[11px] tabular-nums">{{ fmt3(s.n) }}</TableCell>
                        <TableCell class="py-1 text-[11px] tabular-nums">{{ fmt3(s.z) }}</TableCell>
                        <TableCell class="py-1 text-[11px] tabular-nums">
                          {{ fmt3(s.roofElev) }} / {{ fmt3(s.floorElev) }}
                        </TableCell>
                      </TableRow>
                    </TableBody>
                  </Table>
                </div>
              </div>

              <!-- 支距录入 + 实时剖面 -->
              <div class="grid gap-4 rounded-lg border border-border p-3 xl:grid-cols-2">
                <div class="space-y-2">
                  <div class="text-xs font-medium">录入一组支距</div>
                  <div class="grid grid-cols-2 gap-2 sm:grid-cols-3">
                    <label class="block text-xs">
                      <span class="text-muted-foreground">站序</span>
                      <Input v-model.number="form.stationSeq" type="number" min="1" class="mt-1 h-8 text-xs" />
                    </label>
                    <label class="block text-xs">
                      <span class="text-muted-foreground">步距（m）</span>
                      <Input v-model.number="form.stepDist" type="number" step="0.001" class="mt-1 h-8 text-xs" />
                    </label>
                    <label class="block text-xs">
                      <span class="text-muted-foreground">断面类型</span>
                      <select
                        v-model="form.sectionType"
                        class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
                      >
                        <option v-for="t in GENERATEABLE_TYPES" :key="t" :value="t">
                          {{ SECTION_TYPE_LABEL[t] }}
                        </option>
                      </select>
                    </label>
                    <label class="block text-xs">
                      <span class="text-muted-foreground">左距（m）</span>
                      <Input v-model.number="form.leftDist" type="number" step="0.001" class="mt-1 h-8 text-xs" />
                    </label>
                    <label class="block text-xs">
                      <span class="text-muted-foreground">右距（m）</span>
                      <Input v-model.number="form.rightDist" type="number" step="0.001" class="mt-1 h-8 text-xs" />
                    </label>
                    <label class="block text-xs">
                      <span class="text-muted-foreground">上高 Z1（m）</span>
                      <Input v-model.number="form.upHeight" type="number" step="0.001" class="mt-1 h-8 text-xs" />
                    </label>
                    <label class="block text-xs">
                      <span class="text-muted-foreground">下高 Z2（m）</span>
                      <Input v-model.number="form.downHeight" type="number" step="0.001" class="mt-1 h-8 text-xs" />
                    </label>
                    <label class="block text-xs">
                      <span class="text-muted-foreground">推进方式</span>
                      <select
                        v-model="form.advanceMode"
                        class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
                      >
                        <option value="centerline">{{ ADVANCE_MODE_LABEL.centerline }}</option>
                        <option value="direction">{{ ADVANCE_MODE_LABEL.direction }}</option>
                      </select>
                    </label>
                  </div>

                  <div class="flex flex-wrap items-center gap-2 pt-1">
                    <Button v-if="canWrite" size="sm" :disabled="submitting || !!submitIssue" @click="submitOffset">
                      <Plus class="mr-1 size-3.5" />{{ submitting ? '生成中…' : '成断面并保存' }}
                    </Button>
                    <span v-if="submitIssue" class="text-[11px] text-amber-600">{{ submitIssue }}</span>
                  </div>

                  <div v-if="lastResult" class="rounded-md border border-border p-2 text-[11px]">
                    <div class="flex items-center gap-2">
                      <CheckCircle2 class="size-3.5 text-emerald-600" />
                      <span>{{ lastResult.sectionNo }}</span>
                      <span class="text-muted-foreground">
                        面积 {{ fmt2(lastResult.area) }} m² / 周长 {{ fmt2(lastResult.perimeter) }} m
                      </span>
                      <Badge v-if="!lastResult.areaMatched" variant="destructive">面积互校超差</Badge>
                    </div>
                    <div v-for="(w, i) in lastResult.warnings" :key="i" class="mt-1 text-amber-600">{{ w }}</div>
                  </div>
                </div>

                <!-- 剖面示意图（UI-69 硬要求：有 center_offset 的地方必须有图） -->
                <div class="rounded-md border border-border p-2">
                  <div class="mb-1 flex items-center gap-2 text-[11px] text-muted-foreground">
                    <LineChart class="size-3.5" />剖面示意图（局部坐标，U 向右、V 向上）
                  </div>
                  <div v-if="preview.error" class="p-3 text-[11px] text-amber-600">{{ preview.error }}</div>
                  <svg
                    v-else-if="frame"
                    viewBox="0 0 320 210"
                    class="h-[210px] w-full"
                    role="img"
                    aria-label="断面剖面示意图"
                  >
                    <!-- 中线（V=0）：中心偏移的参照系，标出来用户才看得出"中线在底板以上多少" -->
                    <line
                      :x1="0"
                      :y1="frame.zeroY"
                      :x2="320"
                      :y2="frame.zeroY"
                      stroke="currentColor"
                      class="text-muted-foreground"
                      stroke-dasharray="4 3"
                      stroke-width="1"
                      opacity="0.7"
                    />
                    <!-- 轮廓 -->
                    <path
                      :d="frame.path"
                      fill="currentColor"
                      class="text-primary/10"
                      stroke="currentColor"
                      stroke-width="1.5"
                      stroke-linejoin="round"
                    />
                    <!-- 中线竖线 -->
                    <line
                      :x1="frame.centerX"
                      :y1="frame.topY - 8"
                      :x2="frame.centerX"
                      :y2="frame.bottomY + 8"
                      stroke="currentColor"
                      class="text-muted-foreground"
                      stroke-dasharray="2 3"
                      stroke-width="1"
                      opacity="0.5"
                    />
                    <!-- 底板标注 -->
                    <text :x="8" :y="frame.bottomY + 12" class="fill-current text-[10px] text-muted-foreground">
                      底板 V = {{ fmt3(marks?.floor) }}
                    </text>
                    <!-- 拱顶标注 -->
                    <text :x="8" :y="frame.topY - 4" class="fill-current text-[10px] text-muted-foreground">
                      顶板 V = +{{ fmt3(marks?.ceil) }}
                    </text>
                    <!-- 中线标注 -->
                    <text :x="8" :y="frame.zeroY - 4" class="fill-current text-[10px] text-primary">
                      中线 V = 0
                    </text>
                  </svg>

                  <div class="mt-1 grid grid-cols-2 gap-x-3 gap-y-1 text-[11px] text-muted-foreground">
                    <span>净宽 {{ fmt3(preview.width) }} m</span>
                    <span>全高 {{ fmt3(preview.height) }} m</span>
                    <span>预览面积 {{ fmt2(preview.area) }} m²</span>
                    <span>预览周长 {{ fmt2(preview.perimeter) }} m</span>
                    <span class="col-span-2 text-primary">
                      中心偏移 = −下高 = {{ fmt3(preview.centerOffset) }} m（中线在底板以上
                      {{ fmt3(previewInput.downHeight) }} m）
                    </span>
                    <span class="col-span-2 text-[10px]">
                      预览仅供看形状；落库面积以服务端 pkg/calc 为准（半圆拱用解析式，内接多边形偏小约 0.3%）。
                    </span>
                  </div>
                </div>
              </div>

              <!-- 已录入的支距与断面 -->
              <div class="rounded-lg border border-border">
                <div class="flex items-center gap-2 border-b border-border px-3 py-2 text-xs font-medium">
                  已录入 {{ offsets.length }} 组
                  <span class="text-muted-foreground">（一组支距 = 一个断面）</span>
                </div>
                <div v-if="offsets.length === 0" class="p-4 text-xs text-muted-foreground">
                  还没有支距。录一组试试，或从下面的批量导入上传支距表。
                </div>
                <div v-else class="max-h-[280px] overflow-auto">
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead class="h-7 text-[11px]">站序</TableHead>
                        <TableHead class="h-7 text-[11px]">桩号</TableHead>
                        <TableHead class="h-7 text-[11px]">左/右</TableHead>
                        <TableHead class="h-7 text-[11px]">上/下</TableHead>
                        <TableHead class="h-7 text-[11px]">断面</TableHead>
                        <TableHead class="h-7 text-[11px]">面积 m²</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      <TableRow v-for="o in offsets" :key="o.sectionNo">
                        <TableCell class="py-1 text-[11px]">{{ o.seq }}</TableCell>
                        <TableCell class="py-1 text-[11px] tabular-nums">{{ fmtDist(o.stepDist) }}</TableCell>
                        <TableCell class="py-1 text-[11px] tabular-nums">
                          {{ fmt3(o.leftDist) }} / {{ fmt3(o.rightDist) }}
                        </TableCell>
                        <TableCell class="py-1 text-[11px] tabular-nums">
                          {{ fmt3(o.upHeight) }} / {{ fmt3(o.downHeight) }}
                        </TableCell>
                        <TableCell class="py-1 text-[11px]">
                          {{ o.sectionNo }}
                          <Badge variant="outline" class="ml-1">{{ SECTION_TYPE_LABEL[o.sectionType] ?? o.sectionType }}</Badge>
                        </TableCell>
                        <TableCell class="py-1 text-[11px] tabular-nums">{{ fmt2(o.area) }}</TableCell>
                      </TableRow>
                    </TableBody>
                  </Table>
                </div>
              </div>

              <!-- 批量导入 -->
              <div class="rounded-lg border border-border p-3">
                <div class="text-xs font-medium">批量支距导入</div>
                <p class="mt-1 text-[11px] text-muted-foreground">
                  CSV/TSV，列名可用「站序,步距,左距,右距,上高,下高」（无表头时按此顺序）。
                  坏行会被跳过并列出行号，好行照常入库；整批先校验再写库，不会写一半。
                </p>
                <div class="mt-2 flex flex-wrap items-center gap-2">
                  <input
                    type="file"
                    accept=".csv,.txt,.tsv,text/csv,text/plain"
                    class="text-[11px] file:mr-2 file:rounded file:border file:border-border file:bg-card file:px-2 file:py-1 file:text-[11px]"
                    @change="onPickFile"
                  />
                  <select v-model="importType" class="h-8 rounded-md border border-border bg-card px-2 text-xs">
                    <option v-for="t in GENERATEABLE_TYPES" :key="t" :value="t">
                      {{ SECTION_TYPE_LABEL[t] }}
                    </option>
                  </select>
                  <Button
                    v-if="canWrite"
                    size="sm"
                    variant="outline"
                    :disabled="!importFile || importStarting || importUploading"
                    @click="startImport"
                  >
                    <Upload class="mr-1 size-3.5" />{{ importStarting || importUploading ? '提交中…' : '开始导入' }}
                  </Button>
                  <span v-if="importFile" class="text-[11px] text-muted-foreground">
                    {{ importFile.name }}（{{ (importFile.size / 1024).toFixed(1) }} KB）
                  </span>
                </div>

                <div v-if="importTask" class="mt-2 text-[11px]">
                  <div class="flex items-center gap-2">
                    <Badge :variant="importTask.status === 'running' ? 'secondary' : 'outline'">
                      {{ statusMeta(importTask.status).label }}
                    </Badge>
                    <span class="text-muted-foreground">{{ importTask.stage || '执行中' }}</span>
                    <span class="ml-auto tabular-nums">{{ importTask.progress ?? 0 }}%</span>
                  </div>
                  <div class="mt-1 h-1.5 overflow-hidden rounded-full bg-muted">
                    <div class="h-full bg-primary transition-all" :style="{ width: `${importTask.progress ?? 0}%` }" />
                  </div>
                  <div v-if="importTask.errorMessage" class="mt-1 text-red-600">{{ importTask.errorMessage }}</div>
                </div>
              </div>
            </template>
          </div>
        </div>
      </div>
    </PageSection>

    <!-- 新建导线弹窗 -->
    <DialogRoot :open="createOpen" @update:open="(v) => { createOpen = v; if (!v) resetCreate() }">
      <DialogContent class="max-h-[88vh] w-[860px] max-w-[95vw] overflow-auto">
        <DialogTitle class="text-sm font-medium">新建导线</DialogTitle>
        <DialogDescription class="mt-1 text-xs text-muted-foreground">
          测站按录入顺序连成导线，断面就沿这条折线定位。至少 2 个测站。
        </DialogDescription>

        <div class="mt-3 grid gap-2 sm:grid-cols-3">
          <label class="block text-xs">
            <span class="text-muted-foreground">导线编号</span>
            <Input v-model="createForm.code" class="mt-1 h-8 text-xs" placeholder="如 K1-2026-11" />
          </label>
          <label class="block text-xs">
            <span class="text-muted-foreground">巷道名称</span>
            <Input v-model="createForm.tunnelName" class="mt-1 h-8 text-xs" placeholder="如 1# 沿脉" />
          </label>
          <label class="block text-xs">
            <span class="text-muted-foreground">导线类型</span>
            <select v-model="createForm.traverseType" class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs">
              <option v-for="(label, code) in TRAVERSE_TYPE_LABEL" :key="code" :value="code">{{ label }}</option>
            </select>
          </label>
        </div>

        <div class="mt-3">
          <div class="flex items-center gap-2 text-xs font-medium">
            测站
            <Button size="sm" variant="outline" class="h-7" @click="addStationRow">
              <Plus class="mr-1 size-3" />加一行
            </Button>
          </div>
          <div class="mt-1 overflow-x-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead class="h-7 text-[11px]">测点号</TableHead>
                  <TableHead class="h-7 text-[11px]">名称</TableHead>
                  <TableHead class="h-7 text-[11px]">东 E</TableHead>
                  <TableHead class="h-7 text-[11px]">北 N</TableHead>
                  <TableHead class="h-7 text-[11px]">高程 Z</TableHead>
                  <TableHead class="h-7 text-[11px]">顶板</TableHead>
                  <TableHead class="h-7 text-[11px]">底板</TableHead>
                  <TableHead class="h-7" />
                </TableRow>
              </TableHeader>
              <TableBody>
                <TableRow v-for="(s, i) in createForm.stations" :key="i">
                  <TableCell class="p-1">
                    <Input v-model="s.stationNo" class="h-7 w-20 text-[11px]" placeholder="K1" />
                  </TableCell>
                  <TableCell class="p-1">
                    <Input v-model="s.stationName" class="h-7 w-24 text-[11px]" />
                  </TableCell>
                  <TableCell class="p-1">
                    <Input v-model="s.e" type="text" inputmode="decimal" class="h-7 w-24 text-[11px]" />
                  </TableCell>
                  <TableCell class="p-1">
                    <Input v-model="s.n" type="text" inputmode="decimal" class="h-7 w-24 text-[11px]" />
                  </TableCell>
                  <TableCell class="p-1">
                    <Input v-model="s.z" type="text" inputmode="decimal" class="h-7 w-24 text-[11px]" />
                  </TableCell>
                  <TableCell class="p-1">
                    <Input v-model="s.roofElev" type="text" inputmode="decimal" class="h-7 w-20 text-[11px]" />
                  </TableCell>
                  <TableCell class="p-1">
                    <Input v-model="s.floorElev" type="text" inputmode="decimal" class="h-7 w-20 text-[11px]" />
                  </TableCell>
                  <TableCell class="p-1">
                    <button class="text-muted-foreground hover:text-red-600" title="删除该行" @click="removeStationRow(i)">
                      <Trash2 class="size-3.5" />
                    </button>
                  </TableCell>
                </TableRow>
              </TableBody>
            </Table>
          </div>
        </div>

        <div v-if="createError" class="mt-2 rounded-md border border-red-500/40 bg-red-500/10 p-2 text-[11px]">
          {{ createError.message }}
        </div>

        <div class="mt-3 flex items-center gap-2">
          <Button size="sm" :disabled="creating || !!createIssue" @click="submitCreate">
            {{ creating ? '创建中…' : '创建导线' }}
          </Button>
          <span v-if="createIssue" class="text-[11px] text-amber-600">{{ createIssue }}</span>
        </div>
      </DialogContent>
    </DialogRoot>

    <!-- 删除确认 -->
    <DialogRoot :open="!!pendingDelete" @update:open="(v) => { if (!v) pendingDelete = null }">
      <DialogContent class="w-[420px] max-w-[92vw]">
        <DialogTitle class="text-sm font-medium">作废导线 {{ pendingDelete?.code }}？</DialogTitle>
        <DialogDescription class="mt-1 text-xs text-muted-foreground">
          该导线下的测站与支距会被一并删除，已生成的 {{ pendingDelete?.sectionCount ?? 0 }} 个断面也会作废。
          此操作不可撤销。
        </DialogDescription>
        <div class="mt-3 flex gap-2">
          <Button size="sm" variant="destructive" :disabled="deleting" @click="confirmDelete">
            {{ deleting ? '删除中…' : '确认作废' }}
          </Button>
          <Button size="sm" variant="outline" @click="pendingDelete = null">取消</Button>
        </div>
      </DialogContent>
    </DialogRoot>
  </div>
</template>
