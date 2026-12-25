<script setup lang="ts">
/**
 * DTM 生成向导（PG-51 / API-126）
 *
 * 三步：选点集（或导入新点集）→ 构网参数 → 提交并等待构网任务。
 *
 * 几处刻意的设计：
 * ① **文件先上传、点集后导入**。上传拿 fileId，导入才建点集；导入失败（表头不对、
 *    坐标非法）时用户改完能直接重试，不用重传一个 3 MB 的文件。
 * ② dedupeDistance 的最小值是 0.001 m 而不是 0：后端把 0 视为"用默认 0.01"，
 *    界面上若允许填 0 会让人以为"不去重"，实际不是。
 * ③ inside 模式必须给 boundaryWkt，否则后端直接拒；前端先拦一道，省一次往返。
 * ④ 构网是异步任务，成功后**直接跳三维查看器**——构网的价值就是"看地形对不对"，
 *    停在向导页看一个进度条没有意义。
 */
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ArrowLeft, ArrowRight, Check, FileUp, Mountain, RefreshCw, Trash2, TriangleAlert } from 'lucide-vue-next'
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
  createDtmApi,
  deletePointSetApi,
  importPointSetApi,
  listPointSetsApi,
  type PointSetSource,
  type PointSetView,
  type DedupeRule,
  type BuildMode,
} from '../api/surface'
import { listDatasetsApi, type DatasetView } from '../api/geo'
import { getTaskApi, type TaskView } from '../api/task'
import { uploadFileApi } from '../api/request'
import { useMine } from '../composables/useMine'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import { fmtDecimal, POINT_SOURCE_LABEL, DEDUPE_RULE_LABEL } from '../lib/surface'
import { isActive, statusMeta } from '../lib/task'
import { hasPermission } from '../stores/session'

const router = useRouter()
const { mineId, error: mineError, ensureMine } = useMine()

const canRunDtm = hasPermission('surface:dtm:run')
const canCreatePoint = hasPermission('surface:point:create')
const canDeletePoint = hasPermission('surface:point:delete')

const step = ref<1 | 2 | 3>(1)
const pointSets = ref<PointSetView[]>([])
const datasets = ref<DatasetView[]>([])
const loading = ref(false)
const pageError = ref<PresentedError | null>(null)

const selectedId = ref(0)
const selected = computed(() => pointSets.value.find((p) => p.id === selectedId.value) ?? null)

// ===== ① 导入新点集 =====

const importOpen = ref(false)
const importForm = ref({
  sourceType: 'csv' as PointSetSource,
  code: '',
  name: '',
  datasetId: 0,
  dedupeRule: 'average' as DedupeRule,
  dedupeDist: 0.01,
  // CSV 表头映射（留空由后端自动识别"东坐标/北坐标/高程"）
  mapE: '',
  mapN: '',
  mapZ: '',
  mapNo: '',
})

const pickedFile = ref<File | null>(null)
const uploadedFileId = ref(0)
const uploadedName = ref('')
const uploading = ref(false)
const importing = ref(false)

const needFile = computed(() => importForm.value.sourceType === 'csv' || importForm.value.sourceType === 'cass')

const importIssue = computed<string | null>(() => {
  if (!importForm.value.code.trim()) return '点集编码必填'
  if (!/^[A-Za-z0-9_-]{1,32}$/.test(importForm.value.code.trim())) return '编码只允许字母、数字、下划线与连字符，1~32 位'
  if (needFile.value && !uploadedFileId.value) return '请先选择并上传文件（CSV 需 UTF-8，CASS 用 .dat）'
  if (!needFile.value && importForm.value.datasetId === 0) return '建议选择一个钻孔数据集（不选则取该矿区全部孔口）'
  if (!(importForm.value.dedupeDist >= 0.001 && importForm.value.dedupeDist <= 10)) {
    return '重复点判定距离必须在 0.001~10 米之间'
  }
  return null
})

function onPickFile(e: Event) {
  const input = e.target as HTMLInputElement
  pickedFile.value = input.files?.[0] ?? null
  // 换文件就要作废旧 fileId，否则会拿上一次的文件建点集
  uploadedFileId.value = 0
  uploadedName.value = ''
}

async function uploadPicked() {
  if (!pickedFile.value || !mineId.value) return
  uploading.value = true
  pageError.value = null
  try {
    const f = await uploadFileApi(pickedFile.value, {
      purpose: 'geo_import',
      bizType: 'surface_pointset',
      mineId: mineId.value,
    })
    uploadedFileId.value = f.id
    uploadedName.value = f.originalName || pickedFile.value.name
    toast({ title: '文件已上传', description: uploadedName.value, variant: 'success' })
  } catch (e) {
    pageError.value = presentError(e, '文件上传失败')
  } finally {
    uploading.value = false
  }
}

async function doImport() {
  if (!mineId.value || importIssue.value) return
  importing.value = true
  pageError.value = null
  try {
    const mapping =
      importForm.value.mapE || importForm.value.mapN || importForm.value.mapZ || importForm.value.mapNo
        ? {
            e: importForm.value.mapE || undefined,
            n: importForm.value.mapN || undefined,
            z: importForm.value.mapZ || undefined,
            no: importForm.value.mapNo || undefined,
          }
        : undefined
    const res = await importPointSetApi(mineId.value, {
      code: importForm.value.code.trim(),
      name: importForm.value.name.trim() || undefined,
      sourceType: importForm.value.sourceType,
      fileId: needFile.value ? uploadedFileId.value : undefined,
      datasetId: !needFile.value ? importForm.value.datasetId : undefined,
      mapping,
      dedupeRule: importForm.value.dedupeRule,
      dedupeDist: importForm.value.dedupeDist,
    })
    toast({
      title: `点集 ${res.pointSet.code} 已创建`,
      description: `读入 ${res.dedupe.input} 点，去重合并 ${res.dedupe.merged}，异常 ${res.anomalyCount}，跳过 ${res.skippedLines} 行`,
      variant: 'success',
    })
    await loadPointSets()
    // 刷新回来的列表未必包含刚建的点集（分页、主从延迟、刷新请求失败都会这样）。
    // 这时如果只写 selectedId 而不在列表里补一条，第二步的 `selected` 就是 null：
    // 页面显示"请先选择一个点集"、按钮变灰，用户会以为导入失败了。
    // 用接口返回值兜底，让"导入成功"这条路径不依赖第二次请求。
    if (!pointSets.value.some((p) => p.id === res.pointSet.id)) {
      pointSets.value = [res.pointSet, ...pointSets.value]
    }
    selectedId.value = res.pointSet.id
    importOpen.value = false
    resetImportForm()
    // 导入也是进入第二步的路径之一，默认编码同样要补上
    ensureBuildDefaults()
    step.value = 2
  } catch (e) {
    pageError.value = presentError(e, '点集导入失败')
  } finally {
    importing.value = false
  }
}

function resetImportForm() {
  importForm.value = {
    sourceType: 'csv',
    code: '',
    name: '',
    datasetId: 0,
    dedupeRule: 'average',
    dedupeDist: 0.01,
    mapE: '',
    mapN: '',
    mapZ: '',
    mapNo: '',
  }
  pickedFile.value = null
  uploadedFileId.value = 0
  uploadedName.value = ''
}

async function removePointSet(row: PointSetView) {
  if (!mineId.value) return
  try {
    await deletePointSetApi(mineId.value, row.id)
    toast({ title: `已删除点集 ${row.code}`, variant: 'success' })
    if (selectedId.value === row.id) selectedId.value = 0
    await loadPointSets()
  } catch (e) {
    toast({ title: '删除失败', description: toastText(e, '删除失败'), variant: 'error' })
  }
}

// ===== ② 构网参数 =====

const buildForm = ref({
  code: '',
  name: '',
  mode: 'scatter' as BuildMode,
  boundaryWkt: '',
  maxEdge: 0,
  minAngle: 0,
})

const buildIssue = computed<string | null>(() => {
  if (!selected.value) return '请先选择一个点集'
  if (!buildForm.value.code.trim()) return 'DTM 编码必填'
  if (!/^[A-Za-z0-9_-]{1,32}$/.test(buildForm.value.code.trim())) return '编码只允许字母、数字、下划线与连字符，1~32 位'
  if (buildForm.value.mode === 'inside' && !buildForm.value.boundaryWkt.trim()) {
    return '闭合线内构网必须提供边界 WKT（POLYGON）'
  }
  if (buildForm.value.maxEdge < 0 || buildForm.value.maxEdge > 5000) return '最大边长过滤应在 0~5000 米之间（0 表示不过滤）'
  if (buildForm.value.minAngle < 0 || buildForm.value.minAngle >= 90) return '最小角应在 0~89.9 度之间'
  return null
})

// ===== ③ 提交与进度 =====

const submitting = ref(false)
const submittedTaskId = ref<number | null>(null)
const taskView = ref<TaskView | null>(null)
const builtDtmId = ref(0)

const taskInfo = computed(() => {
  if (taskView.value) {
    return {
      status: taskView.value.status,
      progress: taskView.value.progress ?? 0,
      stage: taskView.value.stage || '执行中',
    }
  }
  if (submittedTaskId.value) return { status: 'queued', progress: 0, stage: '已提交，等待调度' }
  return null
})

let pollTimer: number | undefined

function stopPoll() {
  if (pollTimer !== undefined) {
    window.clearInterval(pollTimer)
    pollTimer = undefined
  }
}

async function submitBuild() {
  if (!mineId.value || buildIssue.value) return
  submitting.value = true
  pageError.value = null
  submittedTaskId.value = null
  taskView.value = null
  builtDtmId.value = 0
  step.value = 3
  try {
    const res = await createDtmApi(mineId.value, {
      code: buildForm.value.code.trim(),
      name: buildForm.value.name.trim() || undefined,
      pointSetId: selectedId.value,
      mode: buildForm.value.mode,
      boundaryWkt: buildForm.value.mode === 'inside' ? buildForm.value.boundaryWkt.trim() : undefined,
      maxEdge: buildForm.value.maxEdge || undefined,
      minAngle: buildForm.value.minAngle || undefined,
    })
    builtDtmId.value = res.dtmId
    submittedTaskId.value = res.taskId
    pollTask(res.taskId, res.dtmId)
  } catch (e) {
    pageError.value = presentError(e, '提交构网任务失败')
    step.value = 2
  } finally {
    submitting.value = false
  }
}

function pollTask(taskId: number, dtmId: number) {
  stopPoll()
  const tick = async () => {
    if (!mineId.value) return
    try {
      const t = await getTaskApi(mineId.value, taskId)
      taskView.value = t
      if (!isActive(t.status)) {
        stopPoll()
        if (t.status === 'succeeded') {
          toast({ title: '地形构建完成', description: '正在打开三维查看器', variant: 'success' })
          router.push({ name: 'surface-dtm-detail', params: { id: String(dtmId) } })
        } else if (t.status === 'failed' || t.status === 'dead') {
          pageError.value = { message: t.errorMessage || '构网任务失败', code: t.errorCode ?? -1 }
          step.value = 2
        }
      }
    } catch (e) {
      stopPoll()
      pageError.value = presentError(e, '查询构网进度失败')
    }
  }
  void tick()
  pollTimer = window.setInterval(tick, 1500)
}

// ===== 载入 =====

async function loadPointSets() {
  if (!mineId.value) return
  try {
    pointSets.value = await listPointSetsApi(mineId.value)
  } catch (e) {
    pageError.value = presentError(e, '读取点集失败')
  }
}

async function loadAll() {
  if (!(await ensureMine())) return
  loading.value = true
  pageError.value = null
  try {
    const [ps, ds] = await Promise.all([listPointSetsApi(mineId.value!), listDatasetsApi(mineId.value!)])
    pointSets.value = ps
    datasets.value = ds.items
  } catch (e) {
    pageError.value = presentError(e, '读取点集与数据集失败')
  } finally {
    loading.value = false
  }
}

function pick(row: PointSetView) {
  selectedId.value = row.id
}

/**
 * 填 DTM 编码/名称的默认值。
 *
 * 必须抽成函数：进入第二步有**两条路**——选一个现成点集，或者导入新点集后直接跳。
 * 原来只在 `goBuild()` 里填默认值，导入这条路上第二步的编码是空的，
 * 提交按钮直接变灰（提示"DTM 编码必填"），用户得自己意识到要去补一个编码。
 */
function ensureBuildDefaults() {
  if (!buildForm.value.code) {
    buildForm.value.code = `DTM-${new Date().toISOString().slice(0, 10).replace(/-/g, '')}`
  }
  if (!buildForm.value.name && selected.value) {
    buildForm.value.name = `${selected.value.name} 地形`
  }
}

function goBuild() {
  if (!selected.value) return
  ensureBuildDefaults()
  step.value = 2
}

onMounted(loadAll)
onBeforeUnmount(stopPoll)
</script>

<template>
  <div class="flex min-h-0 flex-col gap-3 lg:h-full">
    <div v-if="mineError" class="shrink-0 rounded-lg border border-amber-500/40 bg-amber-500/10 p-4 text-sm">
      <TriangleAlert class="mr-1 inline size-4" />{{ mineError.message }}
    </div>

    <PageSection
      bare
      title="DTM 生成向导"
      description="点集 → 构网参数 → 生成三角网地形。构网完成后直接进入三维查看器。"
      class="flex min-h-0 flex-1 flex-col overflow-hidden"
    >
      <template #icon><Mountain class="size-5 text-primary" /></template>
      <template #actions>
        <Button variant="outline" size="sm" :disabled="loading" @click="loadAll">
          <RefreshCw class="mr-1 size-3.5" :class="{ 'animate-spin': loading }" />刷新
        </Button>
      </template>

      <div class="shrink-0 border-b border-border px-4 py-3">
        <div class="flex items-center gap-2 text-xs">
          <span
            v-for="(label, i) in ['选择点集', '构网参数', '生成地形']"
            :key="label"
            class="flex items-center gap-1.5"
            :class="step === i + 1 ? 'font-medium text-primary' : step > i + 1 ? 'text-muted-foreground' : 'text-muted-foreground/60'"
          >
            <span
              class="flex size-5 items-center justify-center rounded-full border text-[10px]"
              :class="step === i + 1 ? 'border-primary bg-primary/10' : step > i + 1 ? 'border-emerald-500 text-emerald-600' : 'border-border'"
            >
              <Check v-if="step > i + 1" class="size-3" />
              <template v-else>{{ i + 1 }}</template>
            </span>
            {{ label }}
            <span v-if="i < 2" class="mx-1 text-border">→</span>
          </span>
        </div>
      </div>

      <div v-if="pageError" class="m-4 shrink-0 rounded-lg border border-red-500/40 bg-red-500/10 p-3 text-sm">
        {{ pageError.message }}
      </div>

      <!-- ① 选择点集 -->
      <div v-if="step === 1" class="min-h-0 flex-1 space-y-4 overflow-y-auto p-4">
        <div class="flex flex-wrap items-center gap-2">
          <Button v-if="canCreatePoint" size="sm" variant="outline" @click="importOpen = !importOpen">
            <FileUp class="mr-1 size-3.5" />{{ importOpen ? '收起导入' : '导入新点集' }}
          </Button>
          <span class="text-xs text-muted-foreground">
            点集是构网的输入：地表散点（CSV/CASS）或钻孔孔口。已有合格点集可直接进入下一步。
          </span>
        </div>

        <div v-if="importOpen" class="rounded-lg border border-primary/30 bg-primary/5 p-3">
          <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <label class="block text-xs">
              <span class="text-muted-foreground">来源类型</span>
              <select
                v-model="importForm.sourceType"
                class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
              >
                <option value="csv">CSV 文本（UTF-8）</option>
                <option value="cass">CASS .dat</option>
                <option value="hole_collar">钻孔孔口</option>
              </select>
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">点集编码</span>
              <Input v-model="importForm.code" class="mt-1 h-8 text-xs" placeholder="如 NP-SURF-01" />
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">名称</span>
              <Input v-model="importForm.name" class="mt-1 h-8 text-xs" placeholder="留空则用编码" />
            </label>
            <label v-if="!needFile" class="block text-xs">
              <span class="text-muted-foreground">钻孔数据集（可不选）</span>
              <select
                v-model.number="importForm.datasetId"
                class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
              >
                <option :value="0">全部孔口</option>
                <option v-for="d in datasets" :key="d.id" :value="d.id">{{ d.name }}</option>
              </select>
            </label>
          </div>

          <div v-if="needFile" class="mt-3 flex flex-wrap items-center gap-2">
            <input
              type="file"
              accept=".csv,.dat,.txt"
              class="block text-xs file:mr-2 file:rounded-md file:border file:border-border file:bg-card file:px-2 file:py-1 file:text-xs"
              @change="onPickFile"
            />
            <Button size="sm" variant="outline" :disabled="!pickedFile || uploading" @click="uploadPicked">
              {{ uploading ? '上传中…' : '上传' }}
            </Button>
            <span v-if="uploadedFileId" class="text-[11px] text-emerald-600">
              已上传：{{ uploadedName }}（fileId={{ uploadedFileId }}）
            </span>
            <span v-else-if="pickedFile" class="text-[11px] text-muted-foreground">{{ pickedFile.name }}（未上传）</span>
          </div>

          <div class="mt-3 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <label class="block text-xs">
              <span class="text-muted-foreground">去重规则</span>
              <select
                v-model="importForm.dedupeRule"
                class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
              >
                <option v-for="(label, k) in DEDUPE_RULE_LABEL" :key="k" :value="k">{{ label }}</option>
              </select>
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">重复点距离（m）</span>
              <Input v-model.number="importForm.dedupeDist" type="number" step="0.001" class="mt-1 h-8 text-xs" />
            </label>
          </div>

          <details class="mt-3 text-xs">
            <summary class="cursor-pointer text-muted-foreground">CSV 表头映射（表头是 X/Y/Z 时必须填）</summary>
            <div class="mt-2 grid gap-2 sm:grid-cols-4">
              <Input v-model="importForm.mapE" class="h-8 text-xs" placeholder="东坐标列名" />
              <Input v-model="importForm.mapN" class="h-8 text-xs" placeholder="北坐标列名" />
              <Input v-model="importForm.mapZ" class="h-8 text-xs" placeholder="高程列名" />
              <Input v-model="importForm.mapNo" class="h-8 text-xs" placeholder="点号列名（可选）" />
            </div>
            <p class="mt-1 text-[11px] text-muted-foreground">
              值是表头文字而不是列序号——插一列备注也不会静默错位。
            </p>
          </details>

          <div class="mt-3 flex items-center gap-2">
            <Button size="sm" :disabled="importing || !!importIssue" @click="doImport">
              {{ importing ? '导入中…' : '导入并继续' }}
            </Button>
            <span v-if="importIssue" class="text-[11px] text-amber-600">{{ importIssue }}</span>
          </div>
        </div>

        <EmptyState
          v-if="!loading && !pointSets.length"
          title="还没有点集"
          description="点集是地形的原始散点。导入一份 CSV（东坐标/北坐标/高程）或直接从钻孔孔口生成，就能开始构网。"
        />

        <Table v-else-if="pointSets.length">
          <TableHeader>
            <TableRow>
              <TableHead class="w-10" />
              <TableHead>编码 / 名称</TableHead>
              <TableHead>来源</TableHead>
              <TableHead class="text-right">读入点</TableHead>
              <TableHead class="text-right">有效点</TableHead>
              <TableHead class="text-right">异常</TableHead>
              <TableHead class="text-right">高程范围（m）</TableHead>
              <TableHead class="text-right">去重</TableHead>
              <TableHead class="text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow
              v-for="row in pointSets"
              :key="row.id"
              class="cursor-pointer"
              :class="selectedId === row.id ? 'bg-primary/5' : ''"
              @click="pick(row)"
            >
              <TableCell>
                <input type="radio" :checked="selectedId === row.id" class="size-3.5" @change="pick(row)" />
              </TableCell>
              <TableCell>
                <span class="text-xs font-medium">{{ row.code }}</span>
                <span class="mt-0.5 block text-[11px] text-muted-foreground">{{ row.name }}</span>
              </TableCell>
              <TableCell class="text-xs">{{ POINT_SOURCE_LABEL[row.sourceType] ?? row.sourceType }}</TableCell>
              <TableCell class="text-right text-xs tabular-nums">{{ row.pointCount.toLocaleString('zh-CN') }}</TableCell>
              <TableCell class="text-right text-xs tabular-nums">{{ row.validCount.toLocaleString('zh-CN') }}</TableCell>
              <TableCell class="text-right text-xs tabular-nums">
                <span :class="row.anomalyCount > 0 ? 'text-amber-600' : ''">{{ row.anomalyCount }}</span>
              </TableCell>
              <TableCell class="text-right text-xs tabular-nums">
                {{ fmtDecimal(row.zMin, 2) }} ~ {{ fmtDecimal(row.zMax, 2) }}
              </TableCell>
              <TableCell class="text-right text-[11px] text-muted-foreground">
                {{ DEDUPE_RULE_LABEL[row.dedupeRule] ?? row.dedupeRule }} · {{ row.dedupeDist }} m
              </TableCell>
              <TableCell class="text-right">
                <Button
                  v-if="canDeletePoint"
                  variant="ghost"
                  size="sm"
                  class="text-red-600"
                  @click.stop="removePointSet(row)"
                >
                  <Trash2 class="size-3.5" />
                </Button>
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>

        <div class="flex justify-end">
          <Button size="sm" :disabled="!selected" @click="goBuild">
            下一步：构网参数<ArrowRight class="ml-1 size-3.5" />
          </Button>
        </div>
      </div>

      <!-- ② 构网参数 -->
      <div v-else-if="step === 2" class="min-h-0 flex-1 space-y-4 overflow-y-auto p-4">
        <div class="rounded-lg border border-border p-3">
          <div class="mb-2 text-xs text-muted-foreground">
            输入点集：<span class="font-medium text-foreground">{{ selected?.code }}</span>
            （有效点 {{ selected?.validCount.toLocaleString('zh-CN') }}，
            高程 {{ fmtDecimal(selected?.zMin, 2) }} ~ {{ fmtDecimal(selected?.zMax, 2) }} m）
          </div>
          <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <label class="block text-xs">
              <span class="text-muted-foreground">DTM 编码</span>
              <Input v-model="buildForm.code" class="mt-1 h-8 text-xs" placeholder="如 NP-DTM-20260101" />
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">名称</span>
              <Input v-model="buildForm.name" class="mt-1 h-8 text-xs" placeholder="留空则用编码" />
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">构网方式</span>
              <select v-model="buildForm.mode" class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs">
                <option value="scatter">散点构网（取凸包）</option>
                <option value="inside">闭合线内构网（需边界 WKT）</option>
              </select>
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">最大边长过滤（m，0 = 不过滤）</span>
              <Input v-model.number="buildForm.maxEdge" type="number" step="1" class="mt-1 h-8 text-xs" />
            </label>
            <label class="block text-xs">
              <span class="text-muted-foreground">最小角（°，仅质量统计）</span>
              <Input v-model.number="buildForm.minAngle" type="number" step="0.5" class="mt-1 h-8 text-xs" />
            </label>
            <label v-if="buildForm.mode === 'inside'" class="block text-xs sm:col-span-2 lg:col-span-3">
              <span class="text-muted-foreground">边界 WKT（POLYGON 或 MULTIPOLYGON）</span>
              <textarea
                v-model="buildForm.boundaryWkt"
                rows="3"
                class="mt-1 w-full rounded-md border border-border bg-card p-2 font-mono text-[11px]"
                placeholder="POLYGON((500000 3200000, 500500 3200000, 500500 3200500, 500000 3200500, 500000 3200000))"
              />
            </label>
          </div>

          <p v-if="buildForm.mode === 'inside'" class="mt-2 text-[11px] text-muted-foreground">
            闭合线内构网会用这块边界裁剪三角网：边界外的点不参与、边被截断。散点构网则取全部点的凸包。
          </p>
          <p class="mt-2 text-[11px] text-muted-foreground">
            构网完成后面数、高程范围由服务端统计；超过 50 万面的整网在三维查看时会被拒绝，需要先缩小范围。
          </p>

          <div class="mt-3 flex flex-wrap items-center gap-3">
            <Button v-if="canRunDtm" size="sm" :disabled="!!buildIssue" @click="submitBuild">
              <Mountain class="mr-1 size-3.5" />开始构网
            </Button>
            <span v-if="buildIssue" class="text-[11px] text-amber-600">{{ buildIssue }}</span>
          </div>
        </div>

        <div class="flex justify-start">
          <Button variant="outline" size="sm" @click="step = 1">
            <ArrowLeft class="mr-1 size-3.5" />上一步
          </Button>
        </div>
      </div>

      <!-- ③ 生成中 -->
      <div v-else class="min-h-0 flex-1 space-y-4 overflow-y-auto p-4">
        <div v-if="taskInfo" class="rounded-lg border border-border p-4">
          <div class="flex items-center gap-2 text-xs">
            <Badge :variant="taskInfo.status === 'running' ? 'secondary' : 'outline'">
              {{ statusMeta(taskInfo.status).label }}
            </Badge>
            <span class="text-muted-foreground">{{ taskInfo.stage }}</span>
            <span class="ml-auto tabular-nums">{{ taskInfo.progress }}%</span>
          </div>
          <div class="mt-2 h-1.5 overflow-hidden rounded-full bg-muted">
            <div class="h-full bg-primary transition-all" :style="{ width: `${taskInfo.progress}%` }" />
          </div>
          <p class="mt-3 text-[11px] text-muted-foreground">
            构网是后台任务，成功后会自动跳到三维查看器。可以离开本页，任务中心里能看到进度。
          </p>
        </div>

        <div v-if="builtDtmId" class="flex flex-wrap gap-2">
          <Button variant="outline" size="sm" @click="router.push({ name: 'surface-dtm-detail', params: { id: String(builtDtmId) } })">
            直接打开查看器
          </Button>
          <Button variant="outline" size="sm" @click="router.push({ name: 'surface-dtm' })">返回 DTM 列表</Button>
        </div>

        <div class="flex justify-start">
          <Button variant="outline" size="sm" @click="step = 2">
            <ArrowLeft class="mr-1 size-3.5" />上一步
          </Button>
        </div>
      </div>
    </PageSection>
  </div>
</template>
