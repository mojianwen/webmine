<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { DialogRoot } from 'reka-ui'
import { ArrowLeft, Database, Pencil, Plus, RefreshCw, TriangleAlert } from 'lucide-vue-next'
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
  Textarea,
  toast,
} from '@mo/components'
import {
  createDatasetApi,
  createFieldMappingApi,
  listDatasetsApi,
  listFieldMappingsApi,
  updateFieldMappingApi,
  type DatasetView,
  type FieldMappingView,
} from '../api/geo'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import { datasetTypeLabel, mappingTableTypeLabel } from '../lib/geo'
import { useMine } from '../composables/useMine'

/**
 * 建库与字段映射（PG-21 / API 数据集 + 字段映射）。
 *
 * 两块：数据集（钻孔库）列表 + 字段映射方案列表。
 * 字段映射支持新建与编辑：直接粘贴 JSON，后端原样存 jsonb；
 * 编辑走 PUT 并带乐观锁版本号，撞车时提示刷新重试。
 *
 * 2026-11-29 起本页退出左侧菜单，入口收敛到「钻孔库总览」右上角按钮
 * 与 40007 错误提示的跳转，所以页头补一个「返回钻孔库总览」——
 * 菜单里那一项没了之后，用户在这儿唯一顺手的退路不能只有浏览器后退。
 */

const router = useRouter()
const { mineId, loading: mineLoading, error: mineError, ensureMine } = useMine()

const datasets = ref<DatasetView[]>([])
const mappings = ref<FieldMappingView[]>([])
const loading = ref(false)
const error = ref<PresentedError | null>(null)

const dsOpen = ref(false)
const dsCode = ref('')
const dsName = ref('')
const dsElements = ref('Au,Ag,Cu,TFe')
const dsSaving = ref(false)

const mapOpen = ref(false)
/** null = 新建；有值 = 编辑该方案。 */
const editingId = ref<number | null>(null)
const mapCode = ref('')
const mapName = ref('')
const mapTable = ref('collar')
const mapJson = ref('{}')
const mapSaving = ref(false)
/** 编辑时原样带回：本页不提供这两项编辑，但全量覆盖不能把它们清成 {}。 */
const mapTypeMap = ref<unknown>({})
const mapUnitMap = ref<unknown>({})
/** 乐观锁版本号：列表里带回来的 version，保存时原样提交，0 表示不校验。 */
const mapVersion = ref(0)

const tableTypes = ['collar', 'survey', 'sample', 'lithology', 'density', 'check', 'composite']

onMounted(async () => {
  if (await ensureMine()) await load()
})

async function load() {
  if (!mineId.value) return
  loading.value = true
  error.value = null
  try {
    const [ds, mp] = await Promise.all([
      listDatasetsApi(mineId.value),
      listFieldMappingsApi(mineId.value),
    ])
    datasets.value = ds.items
    mappings.value = mp.items
  } catch (e) {
    error.value = presentError(e, '加载失败')
  } finally {
    loading.value = false
  }
}

async function confirmCreateDataset() {
  if (!mineId.value) return
  const elements = dsElements.value
    .split(/[,，、\s]+/)
    .map((s) => s.trim())
    .filter(Boolean)
  if (!dsCode.value.trim() || !dsName.value.trim()) {
    toast({ title: '请填写编码和名称', variant: 'error' })
    return
  }
  if (!elements.length) {
    toast({ title: '元素清单不能为空', variant: 'error' })
    return
  }
  dsSaving.value = true
  try {
    const d = await createDatasetApi(mineId.value, {
      code: dsCode.value.trim(),
      name: dsName.value.trim(),
      datasetType: 'drillhole',
      elementCodes: elements,
    })
    toast({ title: '已建库', description: d.code, variant: 'success' })
    dsOpen.value = false
    dsCode.value = ''
    dsName.value = ''
    await load()
  } catch (e) {
    toast({ title: '建库失败', description: toastText(e, '建库失败'), variant: 'error' })
  } finally {
    dsSaving.value = false
  }
}

/**
 * 映射 JSON 样例：{"源列名":"标准字段名"}。
 *
 * 标准字段名必须与导入解析器读取的键一致——少一个字母，这一列就当"没导进来"，
 * 不会报错。品位列写成 grade:元素代号（可加 @单位），导入时会展开成
 * geo_sample_grade 的多行记录（一元素一行），这是「化验表支持多元素」的入口。
 * 组合样（composite）是组合计算的产物，不给样例——给了也导不进去。
 */
const mappingSamples: Record<string, Record<string, string>> = {
  collar: {
    钻孔号: 'hole_no',
    东坐标: 'collar_e',
    北坐标: 'collar_n',
    孔口标高: 'collar_z',
    孔深: 'depth_max',
    开孔方位角: 'azimuth',
    开孔倾角: 'dip',
    轨迹计算方法: 'trajectory_method',
    开孔日期: 'drilled_at',
  },
  survey: {
    钻孔号: 'hole_no',
    测点深度: 'depth',
    方位角: 'azimuth',
    倾角: 'dip',
  },
  sample: {
    钻孔号: 'hole_no',
    起始深度: 'depth_from',
    终止深度: 'depth_to',
    // 现场化验表常没有样品号：留空则由系统按「孔号_自深_至深」生成
    TFe: 'grade:TFe@%',
    Au: 'grade:Au@g/t',
    化验编号: 'assay_no',
  },
  lithology: {
    钻孔号: 'hole_no',
    起始深度: 'depth_from',
    终止深度: 'depth_to',
    岩性描述: 'lith_desc',
    岩性代号: 'lith_code',
  },
  density: {
    钻孔号: 'hole_no',
    岩性代号: 'lith_code',
    体重: 'density_value',
    湿度: 'moisture',
    测定方法: 'method',
    取值方式: 'value_mode',
  },
  check: {
    样品号: 'sample_no',
    检查类型: 'check_type',
    原分析结果: 'orig_grade',
    检查结果: 'check_grade',
    绝对误差: 'abs_error',
    相对误差: 'rel_error',
    检查单位: 'check_lab',
    检查日期: 'checked_at',
  },
}

/** 把 jsonb 字段排成可读文本；历史数据可能是被二次编码的字符串，能解就解。 */
function prettyJson(v: unknown): string {
  let val = v
  if (typeof val === 'string') {
    try {
      val = JSON.parse(val)
    } catch {
      return '{}'
    }
  }
  if (val === null || val === undefined) return '{}'
  try {
    return JSON.stringify(val, null, 2)
  } catch {
    return '{}'
  }
}

function resetMapForm() {
  editingId.value = null
  mapCode.value = ''
  mapName.value = ''
  mapTable.value = 'collar'
  mapJson.value = '{}'
  mapTypeMap.value = {}
  mapUnitMap.value = {}
  mapVersion.value = 0
}

function openCreateMapping() {
  resetMapForm()
  mapOpen.value = true
}

function openEditMapping(m: FieldMappingView) {
  editingId.value = m.id
  mapCode.value = m.code
  mapName.value = m.name
  mapTable.value = m.tableType
  mapJson.value = prettyJson(m.mapping)
  mapTypeMap.value = m.typeMap ?? {}
  mapUnitMap.value = m.unitMap ?? {}
  mapVersion.value = m.version ?? 0
  mapOpen.value = true
}

function fillMappingSample() {
  const sample = mappingSamples[mapTable.value]
  if (!sample) {
    toast({
      title: '该目标表暂无样例',
      description: '组合样表由组合计算生成，不需要导入映射',
      variant: 'error',
    })
    return
  }
  mapJson.value = JSON.stringify(sample, null, 2)
}

async function saveMapping() {
  if (!mineId.value) return
  if (!mapCode.value.trim() || !mapName.value.trim()) {
    toast({ title: '请填写编码和名称', variant: 'error' })
    return
  }
  let parsed: unknown
  try {
    parsed = JSON.parse(mapJson.value || '{}')
  } catch {
    toast({ title: '映射 JSON 格式错误', description: '请检查括号与逗号', variant: 'error' })
    return
  }
  // 后端三列都是 jsonb 对象（源列名 → 目标），数组/标量存进去导入解析器读不出来；
  // 在本地先拦一句，省掉一次 400 往返。
  if (parsed === null || typeof parsed !== 'object' || Array.isArray(parsed)) {
    toast({
      title: '映射必须是 JSON 对象',
      description: '形如 {"源列名":"标准字段名"}',
      variant: 'error',
    })
    return
  }
  mapSaving.value = true
  const base = {
    code: mapCode.value.trim(),
    name: mapName.value.trim(),
    tableType: mapTable.value,
    mapping: parsed,
    typeMap: mapTypeMap.value,
    unitMap: mapUnitMap.value,
  }
  try {
    const m = editingId.value
      ? await updateFieldMappingApi(mineId.value, editingId.value, {
          ...base,
          version: mapVersion.value,
        })
      : await createFieldMappingApi(mineId.value, base)
    toast({
      title: editingId.value ? '已保存修改' : '已保存',
      description: m.code,
      variant: 'success',
    })
    mapOpen.value = false
    resetMapForm()
    await load()
  } catch (e) {
    toast({ title: '保存失败', description: toastText(e, '保存失败'), variant: 'error' })
  } finally {
    mapSaving.value = false
  }
}
</script>

<template>
  <PageSection
    title="建库与字段映射"
    description="管理钻孔库（数据集）与导入用的字段映射方案。"
    bare
    class="flex min-h-0 flex-col overflow-hidden lg:h-full"
  >
    <template #icon>
      <Database class="h-5 w-5 text-primary" />
    </template>

    <template #actions>
      <Button
        variant="ghost"
        size="sm"
        @click="router.push({ name: 'geo-holes' })"
      >
        <ArrowLeft class="h-3.5 w-3.5" />
        返回钻孔库总览
      </Button>
      <Button variant="outline" size="sm" :disabled="loading || mineLoading" @click="load()">
        <RefreshCw class="h-3.5 w-3.5" :class="loading ? 'animate-spin' : ''" />
        刷新
      </Button>
    </template>

    <div
      v-if="mineError || error"
      class="mx-6 mt-4 shrink-0 rounded-lg border border-destructive/40 bg-destructive/5 px-3 py-2 text-sm text-destructive"
    >
      <p class="flex items-center gap-1.5 font-medium">
        <TriangleAlert class="h-4 w-4" />
        {{ (mineError || error)?.hint?.title || '加载失败' }}
      </p>
      <p class="mt-1">{{ (mineError || error)?.message }}</p>
    </div>

    <div class="flex min-h-0 flex-1 flex-col gap-5 overflow-hidden px-6 py-4">
      <!-- 数据集 -->
      <section class="flex min-h-0 flex-1 flex-col">
        <div class="flex items-center justify-between">
          <h3 class="text-sm font-medium">
            钻孔库
            <Badge variant="outline" class="ml-2">共 {{ datasets.length }} 个</Badge>
          </h3>
          <Button size="sm" @click="dsOpen = true">
            <Plus class="h-3.5 w-3.5" />
            新建钻孔库
          </Button>
        </div>
        <div v-if="datasets.length" class="mt-3 min-h-0 flex-1 overflow-hidden">
          <Table container-class="h-full">
            <TableHeader class="sticky top-0 z-10 bg-card">
              <TableRow>
                <TableHead class="w-28 whitespace-nowrap">编码</TableHead>
                <TableHead>名称</TableHead>
                <TableHead class="w-24 whitespace-nowrap">类型</TableHead>
                <TableHead>元素</TableHead>
                <TableHead class="w-20 whitespace-nowrap">孔数</TableHead>
                <TableHead class="w-20 whitespace-nowrap">样品数</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="d in datasets" :key="d.id">
                <TableCell class="font-mono text-xs">{{ d.code }}</TableCell>
                <TableCell class="text-sm">{{ d.name }}</TableCell>
                <TableCell>
                  <span class="text-xs text-muted-foreground">{{ datasetTypeLabel(d.datasetType) }}</span>
                </TableCell>
                <TableCell>
                  <span class="font-mono text-xs text-muted-foreground">
                    {{ d.elementCodes.join(' / ') }}
                  </span>
                </TableCell>
                <TableCell class="tabular-nums">{{ d.collarCount }}</TableCell>
                <TableCell class="tabular-nums">{{ d.sampleCount }}</TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
        <EmptyState v-else-if="!loading" title="还没有钻孔库" description="点右上角「新建钻孔库」建档。" />
      </section>

      <!-- 字段映射 -->
      <section class="flex min-h-0 flex-1 flex-col">
        <div class="flex items-center justify-between">
          <h3 class="text-sm font-medium">
            字段映射方案
            <Badge variant="outline" class="ml-2">共 {{ mappings.length }} 个</Badge>
          </h3>
          <Button size="sm" @click="openCreateMapping">
            <Plus class="h-3.5 w-3.5" />
            新建映射方案
          </Button>
        </div>
        <p class="mt-1 text-xs text-muted-foreground">
          可选。导入时默认按内置别名表自动对齐表头，这里只用来复用「列名特殊」的那几套。
        </p>
        <div v-if="mappings.length" class="mt-3 min-h-0 flex-1 overflow-hidden">
          <Table container-class="h-full">
            <TableHeader class="sticky top-0 z-10 bg-card">
              <TableRow>
                <TableHead class="w-28 whitespace-nowrap">编码</TableHead>
                <TableHead>名称</TableHead>
                <TableHead class="w-24 whitespace-nowrap">目标表</TableHead>
                <TableHead class="w-20 whitespace-nowrap">可复用</TableHead>
                <TableHead class="w-16 whitespace-nowrap text-right">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="m in mappings" :key="m.id">
                <TableCell class="font-mono text-xs">{{ m.code }}</TableCell>
                <TableCell class="text-sm">{{ m.name }}</TableCell>
                <TableCell>
                  <span class="text-xs text-muted-foreground">{{ mappingTableTypeLabel(m.tableType) }}</span>
                </TableCell>
                <TableCell>
                  <span class="text-xs text-muted-foreground">{{ m.isReusable ? '是' : '否' }}</span>
                </TableCell>
                <TableCell class="text-right">
                  <Button variant="ghost" size="sm" class="h-7 px-2 text-xs" @click="openEditMapping(m)">
                    <Pencil class="h-3.5 w-3.5" />
                    编辑
                  </Button>
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
        <EmptyState
          v-else-if="!loading"
          title="还没有映射方案（不影响导入）"
          description="标准与 3DMine 风格表头会按内置别名表自动对齐，映射方案只在列名特殊或要固定口径时才需要。"
        />
      </section>
    </div>

    <!-- 建库弹窗 -->
    <DialogRoot v-model:open="dsOpen">
      <DialogContent class="max-w-sm">
        <DialogTitle>新建钻孔库</DialogTitle>
        <DialogDescription>一矿一个钻孔库，元素清单用逗号分隔。</DialogDescription>
        <div class="mt-4 space-y-3">
          <label class="block text-sm">
            <span class="text-muted-foreground">库编码</span>
            <Input v-model="dsCode" class="mt-1" maxlength="32" placeholder="DB-01" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">库名称</span>
            <Input v-model="dsName" class="mt-1" maxlength="128" placeholder="主矿钻孔库" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">元素清单（逗号分隔）</span>
            <Input v-model="dsElements" class="mt-1" placeholder="Au,Ag,Cu,TFe" />
          </label>
        </div>
        <div class="mt-5 flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="dsOpen = false">取消</Button>
          <Button size="sm" :disabled="dsSaving || !dsCode.trim() || !dsName.trim()" @click="confirmCreateDataset">
            {{ dsSaving ? '建库中…' : '确认建库' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>

    <!-- 映射弹窗（新建 / 编辑共用） -->
    <DialogRoot v-model:open="mapOpen">
      <DialogContent class="max-w-lg">
        <DialogTitle>{{ editingId ? '编辑字段映射方案' : '新建字段映射方案' }}</DialogTitle>
        <DialogDescription>
          {{
            editingId
              ? '改完直接保存：映射 JSON 会整体覆盖原内容。'
              : '可选。列名已在内置别名表里时不必建；建了可在导入页一键套用，JSON 原样存库。'
          }}
        </DialogDescription>
        <div class="mt-4 space-y-3">
          <label class="block text-sm">
            <span class="text-muted-foreground">方案编码</span>
            <Input v-model="mapCode" class="mt-1" maxlength="64" placeholder="MAP-COLLAR-01" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">方案名称</span>
            <Input v-model="mapName" class="mt-1" maxlength="128" placeholder="孔口表映射" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">目标表</span>
            <select v-model="mapTable" class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm">
              <option v-for="t in tableTypes" :key="t" :value="t">{{ mappingTableTypeLabel(t) }}</option>
            </select>
          </label>
          <div class="block text-sm">
            <div class="flex items-center justify-between gap-2">
              <span class="text-muted-foreground">映射 JSON</span>
              <Button variant="outline" size="sm" class="h-7 px-2 text-xs" @click="fillMappingSample">
                填入「{{ mappingTableTypeLabel(mapTable) }}」样例
              </Button>
            </div>
            <Textarea
              v-model="mapJson"
              class="mt-1 font-mono text-xs"
              :rows="12"
              placeholder='{"钻孔号":"hole_no","东坐标":"collar_e"}'
            />
            <p class="mt-1 text-xs text-muted-foreground">
              格式为「源列名 → 标准字段名」的 JSON 对象，源列名要与 Excel 表头一字不差；
              品位列写成 <code class="font-mono">grade:TFe@%</code> 或 <code class="font-mono">grade:Au@g/t</code>。
            </p>
          </div>
        </div>
        <div class="mt-5 flex items-end justify-between gap-2">
          <span v-if="editingId" class="text-xs text-muted-foreground">版本 v{{ mapVersion }}</span>
          <span v-else />
          <div class="flex gap-2">
            <Button variant="outline" size="sm" @click="mapOpen = false">取消</Button>
            <Button size="sm" :disabled="mapSaving || !mapCode.trim() || !mapName.trim()" @click="saveMapping">
              {{ mapSaving ? '保存中…' : editingId ? '保存修改' : '保存' }}
            </Button>
          </div>
        </div>
      </DialogContent>
    </DialogRoot>
  </PageSection>
</template>
