<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { FileUp, Upload, CheckCircle2, AlertTriangle } from 'lucide-vue-next'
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
  createImportApi,
  importWorkbookApi,
  inspectExcelApi,
  listDatasetsApi,
  listFieldMappingsApi,
  listImportsApi,
  type DatasetView,
  type ExcelSheetInfo,
  type FieldMappingView,
  type ImportBatchView,
  type ImportResult,
  type WorkbookImportResult,
} from '../api/geo'
import {
  buildMapping as buildMappingContract,
  invertMapping,
  sameMapping,
} from '../lib/importMapping'
import { presentError, type PresentedError } from '../lib/apiError'
import {
  importSourceLabel,
  importStatusLabel,
  mappingTableTypeLabel,
} from '../lib/geo'
import { useMine } from '../composables/useMine'
import { hasPermission } from '../stores/session'

/**
 * 批量导入（PG-23 / F-B07 / F-B15 / F-B16）。
 *
 * 四步向导：① 选来源+上传 → ② 选页签+字段映射 → ③ 校验 → ④ 入库。
 *
 * 两种 Excel 模式：
 *   - 单表：先探测页签，选一个页签导到指定目标表，映射可逐字段微调；
 *   - 整簿：按页签表头自动识别目标表，按「孔口→测斜→样品→岩性→体重→内外检」
 *     的依赖顺序逐表导入，一次把整份原始表格落库。
 *
 * 映射方向约定：后端契约是 {源列名: 标准字段}，本页表单是「标准字段 → 源列名」，
 * 提交前统一反转（历史实现直接把两者混用，导致套用方案时一个字段都填不上）。
 */

type Step = 'upload' | 'mapping' | 'preview' | 'done'
type Source = 'excel' | 'cad' | 'cass'
type Mode = 'single' | 'workbook'

const { mineId, error: mineError, ensureMine } = useMine()
const route = useRoute()

const canImport = computed(() => hasPermission('geo:import:run'))

// 根据入口路由名预设来源：/geo/import/cad → cad，/geo/import/cass → cass
const source = ref<Source>(route.name === 'geo-import-cad' ? 'cad' : route.name === 'geo-import-cass' ? 'cass' : 'excel')
const mode = ref<Mode>('single')
const tableType = ref('collar')

const step = ref<Step>('upload')

const datasets = ref<DatasetView[]>([])
const mappings = ref<FieldMappingView[]>([])
const batches = ref<ImportBatchView[]>([])
const sheets = ref<ExcelSheetInfo[]>([])

const datasetId = ref<number>(0)
const mappingId = ref<number>(0)
const fileName = ref('')
const sheetName = ref('')
const fileContentB64 = ref('')
const fileContentText = ref('')
const allowSkip = ref(true)

/** 表单：标准字段 → 源列名（提交时反转） */
const fieldToHeader = ref<Record<string, string>>({})

const result = ref<ImportResult | null>(null)
const workbookResult = ref<WorkbookImportResult | null>(null)
/** 整簿导入末尾自动补全岩性代号时，映射不出代号的描述（描述 → 段数） */
const backfillUnmapped = computed(() =>
  Object.entries(workbookResult.value?.lithBackfill?.unmappedDesc ?? {}),
)
const submitting = ref(false)
const inspecting = ref(false)
const pageError = ref<PresentedError | null>(null)

// 导入支持的目标表（组合样是计算产物，不在导入下拉里）
const importableTables = ['collar', 'survey', 'sample', 'lithology', 'density', 'check']

const stdFieldsByTable: Record<string, string[]> = {
  collar: ['hole_no', 'collar_e', 'collar_n', 'collar_z', 'depth_max', 'azimuth', 'dip', 'trajectory_method', 'drilled_at'],
  survey: ['hole_no', 'depth', 'azimuth', 'dip'],
  sample: ['hole_no', 'sample_no', 'depth_from', 'depth_to', 'lith_code', 'assay_no'],
  lithology: ['hole_no', 'depth_from', 'depth_to', 'lith_desc', 'lith_code'],
  density: ['hole_no', 'sample_no', 'lith_code', 'density_value', 'moisture', 'method', 'value_mode'],
  check: ['sample_no', 'check_type', 'orig_grade', 'check_grade', 'abs_error', 'rel_error', 'check_lab', 'checked_at'],
}

const stdFields = computed(() => stdFieldsByTable[tableType.value] ?? [])

const stdFieldLabels: Record<string, string> = {
  hole_no: '孔号',
  collar_e: '孔口东坐标 E',
  collar_n: '孔口北坐标 N',
  collar_z: '孔口高程 Z',
  depth_max: '孔深',
  azimuth: '方位角',
  dip: '倾角',
  trajectory_method: '轨迹插值方法',
  drilled_at: '开孔日期',
  depth: '测点深度',
  sample_no: '样品号',
  depth_from: '自深度',
  depth_to: '至深度',
  lith_code: '岩性代号',
  lith_desc: '岩性描述',
  assay_no: '化验编号',
  density_value: '体重',
  moisture: '湿度',
  method: '测定方法',
  value_mode: '取值方式',
  check_type: '检查类型',
  orig_grade: '原分析结果',
  check_grade: '检查结果',
  abs_error: '绝对误差',
  rel_error: '相对误差',
  check_lab: '检查单位',
  checked_at: '检查日期',
}

const selectedSheet = computed(() => sheets.value.find((s) => s.name === sheetName.value) ?? null)

onMounted(async () => {
  if (await ensureMine()) {
    await Promise.all([loadDatasets(), loadMappings(), loadBatches()])
  }
})

async function loadDatasets() {
  if (!mineId.value) return
  try {
    const { items } = await listDatasetsApi(mineId.value)
    datasets.value = items
    const first = items.find((d) => d.datasetType === 'drillhole') ?? items[0]
    if (first) datasetId.value = first.id
  } catch (e) {
    pageError.value = presentError(e, '数据集加载失败')
  }
}

async function loadMappings() {
  if (!mineId.value) return
  try {
    const { items } = await listFieldMappingsApi(mineId.value)
    mappings.value = items
  } catch {
    /* 映射方案非关键，失败静默 */
  }
}

async function loadBatches() {
  if (!mineId.value) return
  try {
    const { items } = await listImportsApi(mineId.value)
    batches.value = items
  } catch {
    /* 批次列表非关键 */
  }
}

// ===== ① 上传：读文件 + 探测页签 =====

async function onFileChange(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  fileName.value = file.name
  pageError.value = null
  sheets.value = []
  sheetName.value = ''
  result.value = null
  workbookResult.value = null

  const bytes = new Uint8Array(await file.arrayBuffer())
  if (source.value === 'excel') {
    fileContentB64.value = bytesToBase64(bytes)
    await inspect(true)
    step.value = 'mapping'
  } else {
    fileContentText.value = new TextDecoder().decode(bytes)
    step.value = 'preview'
  }
}

function bytesToBase64(bytes: Uint8Array): string {
  let binary = ''
  const chunk = 0x8000
  for (let i = 0; i < bytes.length; i += chunk) {
    binary += String.fromCharCode(...bytes.subarray(i, i + chunk))
  }
  return btoa(binary)
}

/** 探测页签：失败时（加密、老 .xls、无表头）直接给出可执行的错误提示 */
async function inspect(autoPick: boolean) {
  if (!mineId.value || !fileContentB64.value) return
  inspecting.value = true
  try {
    const res = await inspectExcelApi(mineId.value, {
      fileName: fileName.value,
      contentB64: fileContentB64.value,
    })
    sheets.value = res.sheets
    if (!res.sheets.length) {
      toast({
        title: '文件里没有可导入的工作表',
        description: '请确认每个页签首行为列名且至少两列',
        variant: 'error',
      })
      return
    }
    if (autoPick) {
      const hit = res.sheets.find((s) => s.suggestedTableType === tableType.value) ?? res.sheets[0]
      pickSheet(hit)
    }
  } catch (e) {
    pageError.value = presentError(e, 'Excel 结构解析失败')
  } finally {
    inspecting.value = false
  }
}

/** 选中页签：按推荐表类型切目标表，并用后端预填的映射回填表单 */
function pickSheet(sh: ExcelSheetInfo) {
  sheetName.value = sh.name
  if (sh.suggestedTableType && importableTables.includes(sh.suggestedTableType)) {
    tableType.value = sh.suggestedTableType
  }
  fieldToHeader.value = invertMapping(sh.suggestedMapping ?? {})
}

function switchSource(s: Source) {
  source.value = s
  step.value = 'upload'
  fileName.value = ''
  sheetName.value = ''
  sheets.value = []
  fileContentB64.value = ''
  fileContentText.value = ''
  mappingId.value = 0
  appliedSchemeId.value = 0
  appliedSchemeForm.value = {}
  result.value = null
  workbookResult.value = null
}

function switchMode(m: Mode) {
  mode.value = m
}

// ===== ② 映射：套用已有方案或手填 =====

/**
 * 已套用方案的「快照」。
 *
 * 作用只有一个：决定本次导入要不要把 mappingId 报给后端。批次上的 mapping_id
 * 是审计证据（「这批数据按哪套方案对列的」），如果用户在套用后又改了某一格，
 * 再记这个 id 就是在说谎——所以只报「表单内容与方案逐字段一致」的那一种情况。
 */
const appliedSchemeId = ref(0)
const appliedSchemeForm = ref<Record<string, string>>({})

/** 把方案内容回填到表单；返回是否成功（方案不存在/内容为空时返回 false）。 */
function applyScheme(id: number): boolean {
  const m = mappings.value.find((x) => x.id === id)
  if (!m || typeof m.mapping !== 'object' || !m.mapping) return false
  const form = invertMapping(m.mapping as Record<string, string>)
  if (!Object.keys(form).length) return false
  fieldToHeader.value = form
  appliedSchemeId.value = m.id
  appliedSchemeForm.value = { ...form }
  return true
}

function useMappingPreset() {
  applyScheme(mappingId.value)
}

/** 选方案即套用：留着「选了但要再点一次套用」的旧交互，等于给审计留了个说谎的口子。 */
function onMappingChange() {
  if (!mappingId.value) {
    appliedSchemeId.value = 0
    appliedSchemeForm.value = {}
    return
  }
  if (!applyScheme(mappingId.value)) {
    toast({
      title: '该方案没有可用的字段对应关系',
      description: '请到「钻孔库总览 → 建库与字段映射」把方案 JSON 补齐，或改用自动映射',
      variant: 'error',
    })
  }
}

/** 表单是否仍与套用的方案逐字段一致。 */
function schemeStillApplied(): boolean {
  if (!appliedSchemeId.value || appliedSchemeId.value !== mappingId.value) return false
  return sameMapping(appliedSchemeForm.value, fieldToHeader.value)
}

/** 把表单里填的源列名去空后反转成后端契约 */
function buildMapping(): Record<string, string> {
  return buildMappingContract(fieldToHeader.value)
}

// ===== ③ 提交导入 =====

async function submit() {
  if (!mineId.value) return
  if (!datasetId.value) {
    toast({ title: '请先选择目标数据集', variant: 'error' })
    return
  }
  submitting.value = true
  pageError.value = null
  try {
    if (source.value === 'excel' && mode.value === 'workbook') {
      workbookResult.value = await importWorkbookApi(mineId.value, {
        datasetId: datasetId.value,
        allowSkip: allowSkip.value,
        fileName: fileName.value,
        contentB64: fileContentB64.value,
      })
      result.value = null
    } else {
      // 套用未改 → 只传方案 ID，由后端读方案内容（顺带把「方案真的生效」这条路走通）；
      // 改过任何一格 → 传完整映射、并在批次上把 mapping_id 置空，避免审计记录失真。
      const schemeApplied = source.value === 'excel' && schemeStillApplied()
      const mapping = schemeApplied ? {} : buildMapping()
      result.value = await createImportApi(mineId.value, {
        datasetId: datasetId.value,
        mappingId: schemeApplied ? mappingId.value : null,
        tableType: tableType.value,
        source: source.value,
        allowSkip: allowSkip.value,
        fileName: fileName.value,
        sheetName: source.value === 'excel' ? sheetName.value || undefined : undefined,
        contentB64: fileContentB64.value || undefined,
        contentText: fileContentText.value || undefined,
        mapping: Object.keys(mapping).length ? mapping : undefined,
      })
      workbookResult.value = null
    }
    step.value = 'done'
    await loadBatches()
  } catch (e) {
    pageError.value = presentError(e, '导入失败')
  } finally {
    submitting.value = false
  }
}

function reset() {
  step.value = 'upload'
  result.value = null
  workbookResult.value = null
  fileName.value = ''
  sheetName.value = ''
  sheets.value = []
  fileContentB64.value = ''
  fileContentText.value = ''
  fieldToHeader.value = {}
  mappingId.value = 0
  appliedSchemeId.value = 0
  appliedSchemeForm.value = {}
  pageError.value = null
}

/** 结果统计条的颜色：有失败就不显示成"全绿" */
function statusVariant(s: string): 'default' | 'outline' | 'destructive' {
  if (s === 'succeeded') return 'default'
  if (s === 'failed') return 'destructive'
  return 'outline'
}
</script>

<template>
  <PageSection class="flex min-h-0 flex-col overflow-hidden lg:h-full" title="批量导入" description="Excel / CAD / CASS 数据导入四步向导：上传 → 映射 → 校验 → 入库。" bare>
    <template #icon>
      <Upload class="h-5 w-5 text-primary" />
    </template>

    <template #actions>
      <div class="flex items-center gap-2">
        <Badge variant="outline">最近 {{ batches.length }} 批</Badge>
      </div>
    </template>

    <!-- 权限不足 -->
    <EmptyState
      v-if="!canImport"
      title="没有导入权限"
      description="当前账号没有批量导入权限，请联系管理员开通 geo:import:run 权限。"
    />

    <!-- 错误提示 -->
    <div
      v-else-if="mineError || pageError"
      class="mx-6 mt-4 shrink-0 rounded-lg border border-destructive/40 bg-destructive/5 px-3 py-2 text-sm text-destructive"
    >
      <p class="flex items-center gap-1.5 font-medium">
        <AlertTriangle class="h-4 w-4" />
        {{ (mineError || pageError)?.hint?.title || '导入失败' }}
      </p>
      <p class="mt-1">{{ (mineError || pageError)?.message }}</p>
      <p v-if="(mineError || pageError)?.hint?.hint" class="mt-1 text-xs opacity-90">
        {{ (mineError || pageError)?.hint?.hint }}
      </p>
    </div>

    <div v-else class="space-y-4 min-h-0 flex-1 overflow-y-auto px-6 py-4">
      <!-- 步骤条 -->
      <div class="flex items-center gap-2 text-xs">
        <span v-for="(s, i) in (['upload', 'mapping', 'preview', 'done'] as Step[])" :key="s" class="flex items-center gap-1.5">
          <span
            class="flex h-5 w-5 items-center justify-center rounded-full text-[11px] font-semibold"
            :class="step === s ? 'bg-primary text-primary-foreground' : 'bg-muted text-muted-foreground'"
          >
            {{ i + 1 }}
          </span>
          <span :class="step === s ? 'font-medium' : 'text-muted-foreground'">
            {{ ['上传', '映射', '校验', '完成'][i] }}
          </span>
          <span v-if="i < 3" class="text-muted-foreground">→</span>
        </span>
      </div>

      <!-- ① 上传 -->
      <div v-if="step === 'upload'" class="space-y-4">
        <div class="flex items-center gap-2">
          <span class="text-xs text-muted-foreground">数据来源</span>
          <div class="flex gap-1">
            <Button
              v-for="s in (['excel', 'cad', 'cass'] as Source[])"
              :key="s"
              size="sm"
              :variant="source === s ? 'default' : 'outline'"
              @click="switchSource(s)"
            >
              {{ importSourceLabel(s) }}
            </Button>
          </div>
        </div>

        <div v-if="source === 'excel'" class="flex items-center gap-2">
          <span class="text-xs text-muted-foreground">导入模式</span>
          <div class="flex gap-1">
            <Button size="sm" :variant="mode === 'single' ? 'default' : 'outline'" @click="switchMode('single')">
              单表导入
            </Button>
            <Button size="sm" :variant="mode === 'workbook' ? 'default' : 'outline'" @click="switchMode('workbook')">
              整簿一键导入
            </Button>
          </div>
          <span class="text-xs text-muted-foreground">
            {{ mode === 'single' ? '选一个页签导到指定目标表，可逐字段微调映射' : '按页签自动识别目标表，整份表格一次落库' }}
          </span>
        </div>

        <div v-if="source !== 'excel' || mode === 'single'" class="flex items-center gap-2">
          <span class="text-xs text-muted-foreground">目标表</span>
          <select
            v-model="tableType"
            class="h-8 rounded-md border border-border bg-card px-2 text-xs"
          >
            <option v-for="t in importableTables" :key="t" :value="t">
              {{ mappingTableTypeLabel(t) }}
            </option>
          </select>
        </div>

        <div class="flex items-center gap-2">
          <span class="text-xs text-muted-foreground">目标数据集</span>
          <select
            v-model="datasetId"
            class="h-8 rounded-md border border-border bg-card px-2 text-xs"
          >
            <option v-if="!datasets.length" :value="0">暂无数据集</option>
            <option v-for="d in datasets" :key="d.id" :value="d.id">
              {{ d.name }}
            </option>
          </select>
        </div>

        <label
          class="flex cursor-pointer flex-col items-center justify-center gap-2 rounded-lg border-2 border-dashed border-border py-10 hover:border-primary"
        >
          <FileUp class="h-8 w-8 text-muted-foreground" />
          <span class="text-sm">{{ fileName || (source === 'excel' ? '点击选择 .xlsx 文件' : source === 'cad' ? '点击选择 ASCII DXF 文件' : '点击选择 CASS 点位文本') }}</span>
          <span class="text-xs text-muted-foreground">
            {{ source === 'excel' ? '首行为列名；化验列请注明单位，如 Au(g/t)、Cu(%)' : source === 'cad' ? '仅支持 POINT / LINE 图元' : '无表头：点号,编码,N,E[,Z]（北在前）。东在前请加表头：点号,编码,E,N,Z' }}
          </span>
          <input type="file" class="hidden" :accept="source === 'excel' ? '.xlsx,.xlsm' : '.dxf,.dat,.txt,.csv'" @change="onFileChange" />
        </label>
      </div>

      <!-- ② 映射（仅 Excel） -->
      <div v-else-if="step === 'mapping'" class="space-y-4">
        <!-- 页签列表 -->
        <div>
          <div class="mb-2 flex items-center justify-between">
            <p class="text-xs font-medium text-muted-foreground">
              文件里的页签（{{ sheets.length }} 个）{{ mode === 'workbook' ? '：整簿模式会全部导入' : '：点一行选择要导的页签' }}
            </p>
            <span v-if="inspecting" class="text-xs text-muted-foreground">解析中…</span>
          </div>
          <div class="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
            <button
              v-for="sh in sheets"
              :key="sh.name"
              type="button"
              class="rounded-lg border px-3 py-2 text-left transition"
              :class="sheetName === sh.name ? 'border-primary bg-primary/5' : 'border-border hover:border-primary/60'"
              @click="pickSheet(sh)"
            >
              <div class="flex items-center justify-between gap-2">
                <span class="text-sm font-medium">{{ sh.name }}</span>
                <Badge variant="outline" class="shrink-0">
                  {{ sh.suggestedTableType ? mappingTableTypeLabel(sh.suggestedTableType) : '未识别' }}
                </Badge>
              </div>
              <p class="mt-1 text-xs text-muted-foreground">
                {{ sh.rowCount }} 行 · 表头第 {{ sh.headerRow }} 行
              </p>
              <p class="mt-0.5 truncate text-[11px] text-muted-foreground">{{ sh.headers.join(' / ') }}</p>
            </button>
          </div>
        </div>

        <!-- 整簿模式：不需要逐字段映射 -->
        <div v-if="mode === 'workbook'" class="rounded-lg border border-border bg-muted/30 px-3 py-2 text-xs text-muted-foreground">
          整簿导入会按每个页签的表头自动匹配标准字段，并按「孔口 → 测斜 → 样品 → 岩性 → 体重 → 内外检」的依赖顺序逐表落库。
          需要逐字段修正时，切回「单表导入」。
        </div>

        <!-- 单表模式：字段映射 -->
        <template v-else>
          <div class="flex items-center gap-2">
            <span class="text-xs text-muted-foreground">字段映射方案</span>
            <select
              v-model="mappingId"
              class="h-8 rounded-md border border-border bg-card px-2 text-xs"
              @change="onMappingChange"
            >
              <option :value="0">自动映射（内置别名表）</option>
              <option v-for="m in mappings.filter((x) => x.tableType === tableType)" :key="m.id" :value="m.id">
                {{ m.name }}
              </option>
            </select>
            <Button size="sm" variant="outline" :disabled="!mappingId" @click="useMappingPreset">重新套用</Button>
          </div>

          <p class="text-xs text-muted-foreground">
            已按表头自动预填，一般不用动。留空表示该字段不从文件取；品位列写成
            <code class="font-mono">grade:Au@g/t</code>；单位不明时请在表头或映射方案中明确指定。
          </p>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>标准字段</TableHead>
                <TableHead>源列名</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="f in stdFields" :key="f">
                <TableCell>
                  <span class="text-xs font-medium">{{ stdFieldLabels[f] ?? f }}</span>
                  <span class="ml-1 font-mono text-[10px] text-muted-foreground">{{ f }}</span>
                </TableCell>
                <TableCell>
                  <input
                    v-model="fieldToHeader[f]"
                    class="h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
                    :placeholder="`源文件列名，如「${stdFieldLabels[f] ?? f}」`"
                  />
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </template>

        <div class="flex items-center gap-2">
          <label class="flex items-center gap-1.5 text-xs">
            <input v-model="allowSkip" type="checkbox" />
            允许跳过错误行（不勾选则遇错整批回滚）
          </label>
        </div>

        <div class="flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="step = 'upload'">上一步</Button>
          <Button size="sm" @click="step = 'preview'">下一步：校验</Button>
        </div>
      </div>

      <!-- ③ 校验预览 -->
      <div v-else-if="step === 'preview'" class="space-y-4">
        <p class="text-sm text-muted-foreground">
          文件 <span class="font-medium">{{ fileName }}</span> 将导入到数据集
          <span class="font-medium">{{ datasets.find((d) => d.id === datasetId)?.name ?? datasetId }}</span>。
        </p>
        <div class="grid gap-2 text-xs sm:grid-cols-3">
          <div class="rounded-md border border-border px-3 py-2">
            <div class="text-muted-foreground">导入模式</div>
            <div class="mt-1 font-medium">{{ source === 'excel' ? (mode === 'workbook' ? '整簿一键导入' : '单表导入') : importSourceLabel(source) }}</div>
          </div>
          <div class="rounded-md border border-border px-3 py-2">
            <div class="text-muted-foreground">目标表</div>
            <div class="mt-1 font-medium">{{ mode === 'workbook' ? '按页签自动识别' : mappingTableTypeLabel(tableType) }}</div>
          </div>
          <div class="rounded-md border border-border px-3 py-2">
            <div class="text-muted-foreground">页签 / 行数</div>
            <div class="mt-1 font-medium">
              {{ selectedSheet ? `${selectedSheet.name} · ${selectedSheet.rowCount} 行` : '—' }}
            </div>
          </div>
        </div>
        <div class="flex items-center gap-2">
          <label class="flex items-center gap-1.5 text-xs">
            <input v-model="allowSkip" type="checkbox" />
            允许跳过错误行（不勾选则遇错整批回滚）
          </label>
        </div>
        <div class="flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="step = source === 'excel' ? 'mapping' : 'upload'">上一步</Button>
          <Button size="sm" :disabled="submitting" @click="submit">
            <CheckCircle2 v-if="!submitting" class="h-3.5 w-3.5" />
            {{ submitting ? '导入中…' : '确认入库' }}
          </Button>
        </div>
      </div>

      <!-- ④ 结果 -->
      <div v-else-if="step === 'done'" class="space-y-4">
        <!-- 整簿结果 -->
        <template v-if="workbookResult">
          <div class="rounded-lg border border-border p-4">
            <div class="flex items-center gap-2">
              <CheckCircle2 class="h-5 w-5 text-primary" />
              <span class="font-medium">整簿导入完成</span>
              <Badge :variant="workbookResult.totalFail ? 'outline' : 'default'">
                成功 {{ workbookResult.totalOk }} / 失败 {{ workbookResult.totalFail }}
              </Badge>
            </div>
          </div>

          <!-- 岩性代号：导入时已按岩性分层自动回填，不再需要单独修补 -->
          <div
            v-if="workbookResult.lithBackfill"
            class="rounded-lg border border-border bg-muted/30 px-4 py-3 text-xs"
          >
            <p class="font-medium">岩性代号已自动补全</p>
            <p class="mt-1 text-muted-foreground">
              岩性段 {{ workbookResult.lithBackfill.intervalFilled }} /
              {{ workbookResult.lithBackfill.intervalTotal }} 条补代号 · 样品
              {{ workbookResult.lithBackfill.sampleFilled }} 条回填
              <template v-if="workbookResult.lithBackfill.sampleStraddle">
                · 跨段 {{ workbookResult.lithBackfill.sampleStraddle }} 条（按最长段取值）
              </template>
              <template v-if="workbookResult.lithBackfill.sampleTie">
                · 并列 {{ workbookResult.lithBackfill.sampleTie }} 条（已取浅段，建议复核）
              </template>
              <template v-if="workbookResult.lithBackfill.sampleNoSegment">
                · 无岩性段覆盖 {{ workbookResult.lithBackfill.sampleNoSegment }} 条
              </template>
            </p>
            <p v-if="backfillUnmapped.length" class="mt-1 text-amber-600">
              以下描述对不上岩性字典，未补：{{ backfillUnmapped.map(([d, n]) => `${d}（${n} 段）`).join('、') }}
            </p>
          </div>
          <p
            v-else-if="workbookResult.lithBackfillError"
            class="rounded-lg border border-destructive/40 bg-destructive/5 px-4 py-3 text-xs text-destructive"
          >
            岩性代号未能自动补全（导入的数据已保存）：{{ workbookResult.lithBackfillError }}
          </p>

          <div
            v-for="s in workbookResult.sheets"
            :key="s.sheetName"
            class="rounded-lg border border-border p-3"
          >
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="flex items-center gap-2">
                <span class="text-sm font-medium">{{ s.sheetName }}</span>
                <Badge v-if="s.tableType" variant="outline">{{ mappingTableTypeLabel(s.tableType) }}</Badge>
                <Badge :variant="s.skipped ? 'outline' : statusVariant(s.status)">
                  {{ s.skipped ? '已跳过' : importStatusLabel(s.status) }}
                </Badge>
              </div>
              <span class="text-xs tabular-nums text-muted-foreground">
                成功 {{ s.okRows }} / 共 {{ s.totalRows }}
              </span>
            </div>
            <p v-if="s.skipped" class="mt-1 text-xs text-muted-foreground">{{ s.skipReason }}</p>
            <div v-if="s.rowErrors?.length" class="mt-2">
              <p class="text-xs font-medium text-destructive">
                逐行错误（前 {{ Math.min(s.rowErrors.length, 10) }} 条，共 {{ s.rowErrors.length }} 条）
              </p>
              <Table class="mt-1">
                <TableHeader>
                  <TableRow>
                    <TableHead class="w-16">行号</TableHead>
                    <TableHead>原因</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  <TableRow v-for="e in s.rowErrors.slice(0, 10)" :key="`${s.sheetName}-${e.rowNo}-${e.field ?? ''}`">
                    <TableCell class="tabular-nums">{{ e.rowNo }}</TableCell>
                    <TableCell class="text-xs">{{ e.reason }}</TableCell>
                  </TableRow>
                </TableBody>
              </Table>
            </div>
          </div>
        </template>

        <!-- 单表结果 -->
        <div v-else-if="result" class="rounded-lg border border-border p-4">
          <div class="flex items-center gap-2">
            <CheckCircle2 class="h-5 w-5" :class="result.status === 'succeeded' ? 'text-primary' : 'text-muted-foreground'" />
            <span class="font-medium">导入完成</span>
            <Badge :variant="statusVariant(result.status)">
              {{ importStatusLabel(result.status) }}
            </Badge>
            <span v-if="result.sheetName" class="text-xs text-muted-foreground">页签：{{ result.sheetName }}</span>
          </div>
          <div class="mt-3 grid grid-cols-4 gap-3 text-center">
            <div class="rounded-md bg-muted p-2">
              <div class="text-lg font-semibold tabular-nums">{{ result.totalRows }}</div>
              <div class="text-xs text-muted-foreground">总行数</div>
            </div>
            <div class="rounded-md bg-muted p-2">
              <div class="text-lg font-semibold tabular-nums text-primary">{{ result.okRows }}</div>
              <div class="text-xs text-muted-foreground">成功</div>
            </div>
            <div class="rounded-md bg-muted p-2">
              <div class="text-lg font-semibold tabular-nums text-destructive">{{ result.failRows }}</div>
              <div class="text-xs text-muted-foreground">失败</div>
            </div>
            <div class="rounded-md bg-muted p-2">
              <div class="text-lg font-semibold tabular-nums">{{ result.skipRows }}</div>
              <div class="text-xs text-muted-foreground">跳过</div>
            </div>
          </div>

          <div v-if="result.rowErrors?.length" class="mt-4">
            <p class="text-xs font-medium text-muted-foreground">
              逐行错误（前 {{ Math.min(result.rowErrors.length, 20) }} 条，共 {{ result.rowErrors.length }} 条）
            </p>
            <Table class="mt-2">
              <TableHeader>
                <TableRow>
                  <TableHead class="w-16">行号</TableHead>
                  <TableHead class="w-32">字段</TableHead>
                  <TableHead>原因</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                <TableRow v-for="e in result.rowErrors.slice(0, 20)" :key="`${e.rowNo}-${e.field ?? ''}`">
                  <TableCell class="tabular-nums">{{ e.rowNo }}</TableCell>
                  <TableCell class="font-mono text-[11px]">{{ e.field || '—' }}</TableCell>
                  <TableCell class="text-xs">{{ e.reason }}</TableCell>
                </TableRow>
              </TableBody>
            </Table>
          </div>
        </div>

        <div class="flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="reset">再导一批</Button>
        </div>
      </div>
    </div>

    <!-- 最近导入批次 -->
    <div v-if="batches.length && canImport" class="border-t border-border px-6 py-4">
      <p class="mb-2 text-xs font-medium text-muted-foreground">最近导入批次</p>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead class="w-16">批次</TableHead>
            <TableHead>表类型</TableHead>
            <TableHead>状态</TableHead>
            <TableHead class="w-24 text-right">成功/总</TableHead>
            <TableHead class="w-32">时间</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="b in batches" :key="b.id">
            <TableCell class="font-mono text-xs">#{{ b.id }}</TableCell>
            <TableCell class="text-xs">{{ mappingTableTypeLabel(b.tableType) }}</TableCell>
            <TableCell>
              <Badge :variant="b.status === 'succeeded' ? 'default' : b.status === 'failed' ? 'destructive' : 'outline'">
                {{ importStatusLabel(b.status) }}
              </Badge>
            </TableCell>
            <TableCell class="text-right tabular-nums text-xs">{{ b.okRows }}/{{ b.totalRows }}</TableCell>
            <TableCell class="text-xs text-muted-foreground">
              {{ b.createdAt.slice(0, 16).replace('T', ' ') }}
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
  </PageSection>
</template>
