<script setup lang="ts">
/**
 * 报表模板映射（PG-70 / API-152 / API-153）
 *
 * 这一页做的事只有一件：**把客户表样的格子对上字段**。
 * 三条不能让步的口径：
 *   - **保存即校验必需列**（EX-42 / 80001）。缺「吨位」「金属量」这种列的表，
 *     在信息意义上不是储量表；让它保存成功、等到出表时才报错，等于把问题
 *     推到"整个储量周期之后"。所以缺列时保存按钮直接不可用，并列出缺哪几列。
 *   - **列映射是"列"不是"格"**。{"D5":"blockNo"} 的含义是"D 列从第 5 行起放块段号"，
 *     行数由数据决定。所以界面上只让用户填"起始单元格 + 字段"，
 *     不让他一格一格填——那会得到一张数据一变就废掉的映射表。
 *   - **内置模板可以改，但改的是"这一矿的这份"**。它们是补种出来的（STD-*），
 *     所以列表里标"内置"，不给删除入口：删了下次打开又回来，用户会以为删除失效。
 */
import { computed, onMounted, reactive, ref } from 'vue'
import { FileSpreadsheet, Plus, Save, Trash2, TriangleAlert } from 'lucide-vue-next'
import { Badge, Button, EmptyState, Input, PageSection, toast } from '@mo/components'
import {
  deleteTemplateApi,
  listTemplatesApi,
  saveTemplateApi,
  type ReportDataSource,
  type ReportTemplate,
  type SummaryDim,
} from '../api/output'
import { useMine } from '../composables/useMine'
import { presentError, toastText, type PresentedError } from '../lib/apiError'

const { mineId, ensureMine } = useMine()

const loading = ref(false)
const saving = ref(false)
const templates = ref<ReportTemplate[]>([])
const sources = ref<ReportDataSource[]>([])
const dimensions = ref<SummaryDim[]>([])
const pageError = ref<PresentedError | null>(null)
/** 选中的模板 id；0 表示"正在新建"。 */
const selectedId = ref<number>(0)

/** 映射编辑行：一行 = 一列。 */
interface MapRow {
  cell: string
  field: string
}
const form = reactive({
  id: 0,
  code: '',
  name: '',
  dataSource: '',
  sheetName: '',
  isDefault: false,
  version: 0,
  builtin: false,
  rows: [] as MapRow[],
  dims: [] as string[],
  mineNameCell: '',
  reportNameCell: '',
  crsNameCell: '',
  footerCell: '',
})

const currentSource = computed(
  () => sources.value.find((s) => s.code === form.dataSource) ?? null,
)
const isNew = computed(() => form.id === 0)

/** 当前映射覆盖到的字段键。 */
const covered = computed(() => new Set(form.rows.map((r) => r.field).filter(Boolean)))

/** 缺的必需列（前端先挡一道，省一次 80001 往返）。 */
const missingRequired = computed(() => {
  const src = currentSource.value
  if (!src) return [] as string[]
  return src.fields.filter((f) => f.required && !covered.value.has(f.key)).map((f) => f.label)
})

/** 该数据源能用的汇总维度（后端只认字段字典里有的）。 */
const dimOptions = computed(() => {
  const src = currentSource.value
  if (!src) return [] as SummaryDim[]
  const keyByDim: Record<string, string> = {
    level: 'levelName',
    category: 'reserveCategory',
    checkType: 'checkType',
    period: 'period',
  }
  return dimensions.value.filter((d) => {
    const key = keyByDim[d.by]
    return key ? src.fields.some((f) => f.key === key) : false
  })
})

const canSave = computed(
  () =>
    !saving.value &&
    form.name.trim() !== '' &&
    form.dataSource !== '' &&
    form.rows.length > 0 &&
    missingRequired.value.length === 0 &&
    (!isNew.value || form.code.trim() !== ''),
)

async function load() {
  loading.value = true
  pageError.value = null
  try {
    if (!(await ensureMine()) || !mineId.value) return
    const mid = mineId.value
    const res = await listTemplatesApi(mid)
    templates.value = res.items
    sources.value = res.dataSources
    dimensions.value = res.dimensions
    // 保持当前选中；首次进入选第一套。
    if (!templates.value.some((t) => t.id === selectedId.value)) {
      selectedId.value = templates.value[0]?.id ?? 0
    }
    if (selectedId.value) pick(selectedId.value)
  } catch (e) {
    pageError.value = presentError(e, '加载报表模板失败')
  } finally {
    loading.value = false
  }
}

function pick(id: number) {
  const t = templates.value.find((x) => x.id === id)
  if (!t) return
  selectedId.value = id
  form.id = t.id
  form.code = t.code
  form.name = t.name
  form.dataSource = t.dataSource
  form.sheetName = t.sheetName
  form.isDefault = t.isDefault
  form.version = t.version
  form.builtin = t.builtin
  // 按列号排序，保证编辑区的顺序与表样上的左右顺序一致。
  form.rows = [...t.columns]
    .sort((a, b) => a.col - b.col)
    .map((c) => ({ cell: c.cell, field: c.field }))
  form.dims = t.summaryDims.map((d) => d.by)
  form.mineNameCell = t.headerFields.mineName ?? 'A1'
  form.reportNameCell = t.headerFields.reportName ?? 'A2'
  form.crsNameCell = t.headerFields.crsName ?? 'A3'
  form.footerCell = t.headerFields.footer ?? ''
}

function startNew() {
  selectedId.value = 0
  form.id = 0
  form.code = ''
  form.name = ''
  form.dataSource = sources.value[0]?.code ?? ''
  form.sheetName = ''
  form.isDefault = false
  form.version = 0
  form.builtin = false
  form.rows = [{ cell: 'A5', field: '' }]
  form.dims = []
  form.mineNameCell = 'A1'
  form.reportNameCell = 'A2'
  form.crsNameCell = 'A3'
  form.footerCell = ''
}

/** 换数据源：字段键全变，旧的行必须清掉，否则保存时报一堆"字段不属于该数据源"。 */
function onSourceChange(code: string) {
  if (form.dataSource === code) return
  form.dataSource = code
  form.rows = [{ cell: 'A5', field: '' }]
  form.dims = []
}

/** 按字段字典的顺序一键铺满所有列（新建模板时最省事）。 */
function fillAll() {
  const src = currentSource.value
  if (!src) return
  form.rows = src.fields.map((f, i) => ({ cell: colName(i + 1) + '5', field: f.key }))
}

/** 列号 → 列字母（1 → A）。 */
function colName(col: number): string {
  let s = ''
  let n = col
  while (n > 0) {
    const r = (n - 1) % 26
    s = String.fromCharCode(65 + r) + s
    n = Math.floor((n - 1) / 26)
  }
  return s
}

/** 地址 → 列号，用于"下一个空列"。解析失败按最后一列算。 */
function colOf(cell: string): number {
  const m = /^([A-Za-z]+)\d+$/.exec(cell.trim())
  if (!m) return 0
  let n = 0
  for (const ch of m[1].toUpperCase()) n = n * 26 + (ch.charCodeAt(0) - 64)
  return n
}

function addRow() {
  const last = form.rows[form.rows.length - 1]
  const row = /(\d+)$/.exec(last?.cell ?? '5')?.[1] ?? '5'
  const next = last ? colName(colOf(last.cell) + 1) + row : 'A' + row
  form.rows.push({ cell: next, field: '' })
}

function removeRow(i: number) {
  form.rows.splice(i, 1)
}

function toggleDim(by: string) {
  const i = form.dims.indexOf(by)
  if (i >= 0) form.dims.splice(i, 1)
  else form.dims.push(by)
}

async function save() {
  if (!canSave.value) return
  saving.value = true
  pageError.value = null
  try {
    if (!(await ensureMine()) || !mineId.value) return
    const mid = mineId.value
    const mapping: Record<string, string> = {}
    for (const r of form.rows) {
      if (r.cell.trim() && r.field) mapping[r.cell.trim().toUpperCase()] = r.field
    }
    const headerFields: Record<string, string> = {}
    if (form.mineNameCell.trim()) headerFields.mineName = form.mineNameCell.trim().toUpperCase()
    if (form.reportNameCell.trim())
      headerFields.reportName = form.reportNameCell.trim().toUpperCase()
    if (form.crsNameCell.trim()) headerFields.crsName = form.crsNameCell.trim().toUpperCase()
    if (form.footerCell.trim()) headerFields.footer = form.footerCell.trim().toUpperCase()

    const saved = await saveTemplateApi(mid, {
      id: form.id || undefined,
      code: form.code.trim(),
      name: form.name.trim(),
      dataSource: form.dataSource,
      sheetName: form.sheetName.trim() || undefined,
      mapping,
      summaryDims: form.dims.map((by) => ({
        by,
        label: dimensions.value.find((d) => d.by === by)?.label ?? by,
      })),
      headerFields,
      isDefault: form.isDefault,
      version: form.version,
    })
    toast({ title: isNew.value ? '模板已创建' : '模板已保存', description: saved.name })
    // 新建后把新模板补进列表并选中：刷新若没带回它，右侧会显示成空表单，
    // 用户会以为"没保存成功"（PG-51 踩过的同一个坑）。
    const idx = templates.value.findIndex((t) => t.id === saved.id)
    if (idx >= 0) templates.value[idx] = saved
    else templates.value.unshift(saved)
    pick(saved.id)
  } catch (e) {
    pageError.value = presentError(e, '保存模板失败')
    toast({ title: '保存失败', description: toastText(e, '请检查列映射') })
  } finally {
    saving.value = false
  }
}

async function remove(id: number) {
  if (!(await ensureMine()) || !mineId.value) return
  const mid = mineId.value
  try {
    await deleteTemplateApi(mid, id)
    toast({ title: '模板已停用' })
    await load()
  } catch (e) {
    toast({ title: '停用失败', description: toastText(e) })
  }
}

onMounted(load)
</script>

<template>
  <PageSection
    title="报表模板映射"
    description="上传客户 xlsx 表样后配置列映射；缺必需列时保存会被拒绝。"
    class="flex min-h-0 flex-col overflow-hidden lg:h-full"
  >
    <div
      v-if="pageError"
      class="mb-3 flex shrink-0 items-start gap-2 rounded-md border border-destructive/40 bg-destructive/5 px-3 py-2 text-xs"
    >
      <TriangleAlert class="mt-0.5 h-3.5 w-3.5 shrink-0 text-destructive" />
      <div>
        <p class="font-medium text-destructive">{{ pageError.hint?.title ?? '操作失败' }}</p>
        <p class="mt-0.5 text-muted-foreground">{{ pageError.message }}</p>
      </div>
    </div>

    <div
      class="grid min-h-0 flex-1 grid-cols-1 gap-4 overflow-hidden lg:grid-cols-[300px_1fr] lg:grid-rows-1"
    >
      <!-- 模板列表 -->
      <div class="flex min-h-0 flex-col overflow-hidden rounded-lg border bg-card">
        <div
          class="flex shrink-0 items-center justify-between gap-2 border-b px-3 py-1.5"
        >
          <span class="text-xs font-medium text-muted-foreground">
            模板（{{ templates.length }}）
          </span>
          <Button size="sm" class="whitespace-nowrap" :disabled="loading" @click="startNew">
            <Plus class="mr-1 h-3.5 w-3.5" />新建模板
          </Button>
        </div>
        <div v-if="loading" class="shrink-0 p-4 text-xs text-muted-foreground">加载中…</div>
        <EmptyState
          v-else-if="templates.length === 0"
          title="还没有报表模板"
          description="点上面的「新建模板」，或刷新页面让系统补种内置模板。"
        />
        <ul v-else class="min-h-0 flex-1 divide-y overflow-auto">
          <li v-for="t in templates" :key="t.id">
            <button
              type="button"
              class="flex w-full flex-col gap-1 px-3 py-2.5 text-left transition-colors hover:bg-accent"
              :class="t.id === selectedId ? 'bg-accent' : ''"
              @click="pick(t.id)"
            >
              <div class="flex items-center gap-1.5">
                <FileSpreadsheet class="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                <span class="truncate text-xs font-medium">{{ t.name }}</span>
                <Badge v-if="t.isDefault" variant="secondary" class="shrink-0">默认</Badge>
              </div>
              <div class="flex items-center gap-1.5 pl-5 text-[11px] text-muted-foreground">
                <span>{{ t.dataSourceLabel }}</span>
                <span>·</span>
                <span>{{ t.columnCount }} 列</span>
                <span v-if="t.missingFields.length" class="text-destructive">
                  · 缺 {{ t.missingFields.length }} 必需列
                </span>
              </div>
            </button>
          </li>
        </ul>
      </div>

      <!-- 编辑区 -->
      <div class="flex min-h-0 flex-col overflow-hidden rounded-lg border bg-card">
        <div class="flex shrink-0 items-center justify-between border-b px-4 py-2">
          <div class="text-xs font-medium">
            {{ isNew ? '新建模板' : form.name || '未命名模板' }}
            <Badge v-if="form.builtin" variant="outline" class="ml-1">内置</Badge>
          </div>
          <div class="flex items-center gap-2">
            <Button
              v-if="!isNew && !form.builtin"
              size="sm"
              variant="ghost"
              @click="remove(form.id)"
            >
              <Trash2 class="mr-1 h-3.5 w-3.5" />停用
            </Button>
            <Button size="sm" :disabled="!canSave" @click="save">
              <Save class="mr-1 h-3.5 w-3.5" />{{ saving ? '保存中…' : '保存' }}
            </Button>
          </div>
        </div>

        <div class="min-h-0 flex-1 space-y-4 overflow-y-auto p-4">
          <div class="grid grid-cols-1 gap-3 sm:grid-cols-3">
            <div class="space-y-1.5">
              <label class="text-xs font-medium text-muted-foreground" for="tpl-code">模板编码</label>
              <Input
                id="tpl-code"
                v-model="form.code"
                type="text"
                class="h-8"
                :disabled="!isNew"
                placeholder="BLOCK-2026"
              />
            </div>
            <div class="space-y-1.5">
              <label class="text-xs font-medium text-muted-foreground" for="tpl-name">模板名称</label>
              <Input
                id="tpl-name"
                v-model="form.name"
                type="text"
                class="h-8"
                placeholder="块段法储量表（客户表样）"
              />
            </div>
            <div class="space-y-1.5">
              <label class="text-xs font-medium text-muted-foreground" for="tpl-src">数据源</label>
              <select
                id="tpl-src"
                :value="form.dataSource"
                class="h-8 w-full rounded-md border bg-background px-2 text-xs outline-none focus:ring-1 focus:ring-ring"
                :disabled="!isNew"
                @change="onSourceChange(($event.target as HTMLSelectElement).value)"
              >
                <option v-for="s in sources" :key="s.code" :value="s.code">{{ s.label }}</option>
              </select>
            </div>
          </div>

          <div class="flex flex-wrap items-center gap-4 text-xs">
            <label class="flex items-center gap-1.5">
              <input v-model="form.isDefault" type="checkbox" class="h-3.5 w-3.5" />
              设为该数据源的默认模板
            </label>
            <div class="flex items-center gap-2">
              <span class="text-muted-foreground">工作表名（留空取第一张）</span>
              <Input v-model="form.sheetName" type="text" class="h-7 w-40" placeholder="如：储量表" />
            </div>
          </div>

          <!-- 必需列检查 -->
          <div
            v-if="missingRequired.length"
            class="flex items-start gap-2 rounded-md border border-amber-500/40 bg-amber-500/5 px-3 py-2 text-xs"
          >
            <TriangleAlert class="mt-0.5 h-3.5 w-3.5 shrink-0 text-amber-600" />
            <div>
              <p class="font-medium text-amber-700">还缺必需列：{{ missingRequired.join('、') }}</p>
              <p class="mt-0.5 text-muted-foreground">
                这几列缺了这张表就不成立（80001）。补齐后才能保存，也才能在 PG-71 导出。
              </p>
            </div>
          </div>

          <!-- 列映射 -->
          <div>
            <div class="mb-2 flex items-center justify-between">
              <div class="text-xs font-medium">列映射（{{ form.rows.length }} 列）</div>
              <div class="flex items-center gap-2">
                <Button size="sm" variant="outline" @click="fillAll">按字段顺序铺满</Button>
                <Button size="sm" variant="outline" @click="addRow">
                  <Plus class="mr-1 h-3.5 w-3.5" />加一列
                </Button>
              </div>
            </div>
            <p class="mb-2 text-[11px] leading-relaxed text-muted-foreground">
              单元格填「数据区第一行的起始格」（如 D5），行数由数据决定；表头请在模板里自己写，
              这一页只管哪一列放哪个字段。
            </p>
            <div class="space-y-1.5 pr-1">
              <div
                v-for="(r, i) in form.rows"
                :key="i"
                class="flex items-center gap-2 rounded-md border px-2 py-1.5"
              >
                <Input
                  v-model="r.cell"
                  type="text"
                  class="h-7 w-20 font-mono text-xs"
                  placeholder="D5"
                />
                <select
                  v-model="r.field"
                  class="h-7 flex-1 rounded-md border bg-background px-2 text-xs outline-none focus:ring-1 focus:ring-ring"
                >
                  <option value="">— 选择字段 —</option>
                  <option v-for="f in currentSource?.fields ?? []" :key="f.key" :value="f.key">
                    {{ f.label }}{{ f.required ? ' *' : '' }}
                  </option>
                </select>
                <Button size="sm" variant="ghost" @click="removeRow(i)">
                  <Trash2 class="h-3.5 w-3.5" />
                </Button>
              </div>
              <EmptyState
                v-if="form.rows.length === 0"
                title="还没有列映射"
                description="点「按字段顺序铺满」一键生成全部列，再按客户表样调整。"
              />
            </div>
            <p class="mt-1.5 text-[11px] text-muted-foreground">
              带 <span class="text-destructive">*</span> 的是必需列。字段顺序不影响出表——
              出表的列顺序由这里的单元格地址决定。
            </p>
          </div>

          <!-- 汇总维度 -->
          <div>
            <div class="mb-1.5 text-xs font-medium">汇总维度</div>
            <div class="flex flex-wrap gap-3">
              <label
                v-for="d in dimOptions"
                :key="d.by"
                class="flex items-center gap-1.5 text-xs"
              >
                <input
                  type="checkbox"
                  class="h-3.5 w-3.5"
                  :checked="form.dims.includes(d.by)"
                  @change="toggleDim(d.by)"
                />
                按{{ d.label }}小计
              </label>
              <span v-if="dimOptions.length === 0" class="text-[11px] text-muted-foreground">
                该数据源没有可汇总的维度
              </span>
            </div>
            <p class="mt-1 text-[11px] text-muted-foreground">
              小计只累加"量"（体积/吨位/金属量/长度），品位与合格率是强度量，不参与相加。
            </p>
          </div>

          <!-- 表头字段 -->
          <div>
            <div class="mb-1.5 text-xs font-medium">表头字段落位</div>
            <div class="grid grid-cols-2 gap-2 sm:grid-cols-4">
              <div class="space-y-1">
                <label class="text-[11px] text-muted-foreground" for="h-mine">矿山名</label>
                <Input id="h-mine" v-model="form.mineNameCell" type="text" class="h-7 font-mono text-xs" placeholder="A1" />
              </div>
              <div class="space-y-1">
                <label class="text-[11px] text-muted-foreground" for="h-rep">报表名</label>
                <Input id="h-rep" v-model="form.reportNameCell" type="text" class="h-7 font-mono text-xs" placeholder="A2" />
              </div>
              <div class="space-y-1">
                <label class="text-[11px] text-muted-foreground" for="h-crs">坐标系</label>
                <Input id="h-crs" v-model="form.crsNameCell" type="text" class="h-7 font-mono text-xs" placeholder="A3" />
              </div>
              <div class="space-y-1">
                <label class="text-[11px] text-muted-foreground" for="h-foot">页脚口径</label>
                <Input id="h-foot" v-model="form.footerCell" type="text" class="h-7 font-mono text-xs" placeholder="留空=自动追加" />
              </div>
            </div>
            <p class="mt-1 text-[11px] text-muted-foreground">
              页脚口径文本由后端按单位换算方案生成（BR-23），这里只配"写在哪一格"。
            </p>
          </div>
        </div>
      </div>
    </div>
  </PageSection>
</template>
