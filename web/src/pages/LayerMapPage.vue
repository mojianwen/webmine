<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { DialogRoot, TabsRoot } from 'reka-ui'
import { Hash, Layers3, Mountain, Palette as PaletteIcon, Pencil, Plus, RefreshCw, TriangleAlert } from 'lucide-vue-next'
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
  TabsContent,
  TabsList,
  TabsTrigger,
  toast,
} from '@mo/components'
import {
  createLayerApi,
  createLevelApi,
  listCodeRulesApi,
  listLayerMapsApi,
  listLayersApi,
  listLevelsApi,
  saveLayerMapApi,
  updateLayerMapApi,
  updateLevelApi,
  updateCodeRuleApi,
  updateLayerApi,
  type CodeRuleView,
  type LayerMapView,
  type LayerView,
  type LevelView,
} from '../api/project'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import {
  codeTemplateIssue,
  disciplineLabel,
  hexColorToInt,
  intToHexColor,
  layerCodeIssue,
  levelTypeLabel,
  levelTypes,
  lineTypeLabel,
  lineTypes,
  lineWeightIssue,
  mapDirectionLabel,
  mapDirections,
  previewCode,
  resetScopeLabel,
  resetScopes,
  ruleTypeLabel,
} from '../lib/project'
import { useMine } from '../composables/useMine'
import { hasPermission } from '../stores/session'

/**
 * 图层与工程号（PG-14 / API-052~060）。
 *
 * 四块内容挤一页，是因为它们服务同一件事：**让 CAD 与系统用同一套语言**。
 *   ① 图层字典——标准图层的唯一真源（代号、颜色、线型、线宽）
 *   ② 图层映射——外部图纸的源图层怎么归并到标准图层
 *   ③ 中段——标高命名，兼作编号模板里的 {level} 变量
 *   ④ 编号规则——各类业务编号的模板与流水水位
 *
 * 页面里所有"能不能填"的判断都走 lib/project.ts 的纯函数，
 * 保证与后端报错口径一致，且能单测（见 lib/project.test.ts）。
 */

const router = useRouter()
const { mineId, ensureMine, error: mineError } = useMine()

const tab = ref('layers')
const loading = ref(false)
const pageError = ref<PresentedError | null>(null)

const layers = ref<LayerView[]>([])
const layerMaps = ref<LayerMapView[]>([])
const levels = ref<LevelView[]>([])
const codeRules = ref<CodeRuleView[]>([])

const disciplineFilter = ref('')
const mapCodeFilter = ref('')
const saving = ref(false)

const canCreate = computed(() => hasPermission('project:layer:create'))
const canUpdate = computed(() => hasPermission('project:layer:update'))

// ===== 加载 =====

onMounted(async () => {
  if (!(await ensureMine())) return
  await load()
})

async function load() {
  if (!mineId.value) return
  loading.value = true
  pageError.value = null
  try {
    const [l, m, lv, c] = await Promise.all([
      listLayersApi(mineId.value),
      listLayerMapsApi(mineId.value),
      listLevelsApi(mineId.value),
      listCodeRulesApi(mineId.value),
    ])
    layers.value = l.items
    layerMaps.value = m.items
    levels.value = lv.items
    codeRules.value = c.items
  } catch (e) {
    pageError.value = presentError(e, '配置加载失败')
  } finally {
    loading.value = false
  }
}

// ===== ① 图层字典 =====

const layerGroups = computed(() => {
  const out: { discipline: string; items: LayerView[] }[] = []
  const idx = new Map<string, number>()
  for (const l of layers.value) {
    if (disciplineFilter.value && l.discipline !== disciplineFilter.value) continue
    const key = l.discipline || 'general'
    let at = idx.get(key)
    if (at === undefined) {
      at = out.length
      idx.set(key, at)
      out.push({ discipline: key, items: [] })
    }
    out[at].items.push(l)
  }
  return out
})

const disciplines = computed(() => {
  const s = new Set<string>()
  for (const l of layers.value) s.add(l.discipline || 'general')
  return [...s]
})

interface LayerForm {
  layerCode: string
  layerName: string
  discipline: string
  colorHex: string
  lineType: string
  lineWeight: number
  sortNo: number
  inLegend: boolean
  isActive: boolean
}

const layerOpen = ref(false)
const editingLayer = ref<LayerView | null>(null)
const layerForm = ref<LayerForm>(blankLayer())

function blankLayer(): LayerForm {
  return {
    layerCode: '',
    layerName: '',
    discipline: 'general',
    colorHex: '#ffffff',
    lineType: 'CONTINUOUS',
    lineWeight: 25,
    sortNo: 0,
    inLegend: true,
    isActive: true,
  }
}

/** 图层表单的前端问题（代号、线宽）；返回 undefined 表示可以提交。 */
const layerFormIssue = computed(() => {
  const f = layerForm.value
  if (!editingLayer.value) {
    const codeIssue = layerCodeIssue(f.layerCode)
    if (codeIssue) return codeIssue
  }
  if (!f.layerName.trim()) return '图层名称必填'
  const wIssue = lineWeightIssue(f.lineWeight)
  if (wIssue) return wIssue
  return undefined
})

function openLayerCreate() {
  editingLayer.value = null
  layerForm.value = blankLayer()
  // 默认值取自当前存在的最小 sortNo 之前，避免新建图层总是排到末尾
  const maxSort = layers.value.reduce((m, l) => Math.max(m, l.sortNo), 0)
  layerForm.value.sortNo = maxSort + 10
  layerOpen.value = true
}

function openLayerEdit(l: LayerView) {
  editingLayer.value = l
  layerForm.value = {
    layerCode: l.layerCode,
    layerName: l.layerName,
    discipline: l.discipline || 'general',
    colorHex: intToHexColor(l.colorRgb),
    lineType: l.lineType,
    lineWeight: l.lineWeight,
    sortNo: l.sortNo,
    inLegend: l.inLegend,
    isActive: l.isActive,
  }
  layerOpen.value = true
}

async function saveLayer() {
  if (!mineId.value || layerFormIssue.value) return
  const f = layerForm.value
  const body = {
    layerName: f.layerName.trim(),
    discipline: f.discipline,
    colorRgb: hexColorToInt(f.colorHex),
    lineType: f.lineType,
    lineWeight: Math.trunc(f.lineWeight),
    sortNo: Math.trunc(f.sortNo),
    inLegend: f.inLegend,
    isActive: f.isActive,
  }
  saving.value = true
  try {
    if (editingLayer.value) {
      await updateLayerApi(mineId.value, editingLayer.value.id, body)
      toast({ title: '图层已更新', description: f.layerCode, variant: 'success' })
    } else {
      await createLayerApi(mineId.value, { layerCode: f.layerCode.trim(), ...body })
      toast({ title: '图层已新增', description: f.layerCode, variant: 'success' })
    }
    layerOpen.value = false
    await load()
  } catch (e) {
    toast({ title: '保存失败', description: toastText(e, '保存图层失败'), variant: 'error' })
  } finally {
    saving.value = false
  }
}

// ===== ② 图层映射 =====

const filteredMaps = computed(() => {
  const kw = mapCodeFilter.value.trim().toLowerCase()
  if (!kw) return layerMaps.value
  return layerMaps.value.filter(
    (m) => m.code.toLowerCase().includes(kw) || m.name.toLowerCase().includes(kw) || m.srcLayer.toLowerCase().includes(kw),
  )
})

const layerNameOf = computed(() => {
  const map = new Map<number, string>()
  for (const l of layers.value) map.set(l.id, `${l.layerCode} ${l.layerName}`)
  return map
})

const mapOpen = ref(false)
const editingMap = ref<LayerMapView | null>(null)

function editMap(item: LayerMapView) {
  editingMap.value = item
  mapForm.value = { code: item.code, name: item.name, direction: item.direction, srcLayer: item.srcLayer, layerId: item.layerId, entityTypes: item.entityTypes ?? '', unitScale: item.unitScale }
  mapOpen.value = true
}
const mapForm = ref({
  code: '',
  name: '',
  direction: 'in',
  srcLayer: '',
  layerId: 0,
  entityTypes: '',
  unitScale: 0.001,
})

const mapFormIssue = computed(() => {
  const f = mapForm.value
  if (!f.code.trim()) return '方案编码必填（一套图纸一个方案，例如 TOPO-2026）'
  if (!f.name.trim()) return '方案名称必填'
  if (!f.srcLayer.trim()) return '源图层名必填（照抄 CAD 原图层的字符串）'
  if (!f.layerId) return '请选择目标标准图层'
  if (!Number.isFinite(f.unitScale) || f.unitScale <= 0) return '单位换算系数必须大于 0（mm→m 填 0.001）'
  return undefined
})

function openMapCreate() {
  editingMap.value = null
  mapForm.value = {
    code: mapCodeFilter.value.trim(),
    name: '',
    direction: 'in',
    srcLayer: '',
    layerId: layers.value.find((l) => l.isActive)?.id ?? 0,
    entityTypes: '',
    unitScale: 0.001,
  }
  mapOpen.value = true
}

async function saveMap() {
  if (!mineId.value || !canUpdate.value || saving.value || mapFormIssue.value) return
  const f = mapForm.value
  saving.value = true
  try {
    const payload = {
      code: f.code.trim(),
      name: f.name.trim(),
      direction: f.direction,
      srcLayer: f.srcLayer.trim(),
      layerId: f.layerId,
      entityTypes: f.entityTypes.trim() || null,
      unitScale: f.unitScale,
    }
    const target = editingMap.value
    if (target) await updateLayerMapApi(mineId.value, target.id, { ...payload, version: target.version })
    else await saveLayerMapApi(mineId.value, payload)
    toast({ title: '映射已保存', description: `${f.code} · ${f.srcLayer}`, variant: 'success' })
    mapOpen.value = false
    await load()
  } catch (e) {
    // 同一方案下源图层唯一（uq_prj_layer_map），撞了就是"这条已经映射过了"
    toast({ title: '保存失败', description: toastText(e, '保存映射失败'), variant: 'error' })
  } finally {
    saving.value = false
  }
}

// ===== ③ 中段 =====

const levelOpen = ref(false)
const editingLevel = ref<LevelView | null>(null)

function editLevel(item: LevelView) {
  editingLevel.value = item
  levelForm.value = { code: item.code, name: item.name, elevation: item.elevation, levelType: item.levelType, sortNo: item.sortNo }
  levelOpen.value = true
}
const levelForm = ref({ code: '', name: '', elevation: 0, levelType: 'level', sortNo: 0 })

const levelFormIssue = computed(() => {
  const f = levelForm.value
  if (!f.code.trim()) return '中段代号必填'
  if (!f.name.trim()) return '中段名称必填'
  if (!Number.isFinite(f.elevation)) return '标高必须是数字'
  if (f.elevation < -5000 || f.elevation > 9000) return '标高超出合理范围（-5000 ~ 9000 m）'
  return undefined
})

function openLevelCreate() {
  editingLevel.value = null
  const minE = levels.value.reduce((m, l) => Math.min(m, l.elevation), Number.POSITIVE_INFINITY)
  levelForm.value = {
    code: '',
    name: '',
    elevation: Number.isFinite(minE) ? minE - 50 : 0,
    levelType: 'level',
    sortNo: levels.value.length + 1,
  }
  levelOpen.value = true
}

async function saveLevel() {
  if (!mineId.value || !canUpdate.value || saving.value || levelFormIssue.value) return
  const f = levelForm.value
  saving.value = true
  try {
    const payload = {
      code: f.code.trim(),
      name: f.name.trim(),
      elevation: f.elevation,
      levelType: f.levelType,
      sortNo: Math.trunc(f.sortNo),
    }
    const target = editingLevel.value
    if (target) await updateLevelApi(mineId.value, target.id, { ...payload, version: target.version })
    else await createLevelApi(mineId.value, payload)
    toast({ title: target ? '中段已更新' : '中段已新增', description: f.code, variant: 'success' })
    levelOpen.value = false
    await load()
  } catch (e) {
    toast({ title: '保存失败', description: toastText(e, '保存中段失败'), variant: 'error' })
  } finally {
    saving.value = false
  }
}

// ===== ④ 编号规则 =====

const ruleOpen = ref(false)
const editingRule = ref<CodeRuleView | null>(null)
const ruleForm = ref({ template: '', seqWidth: 3, resetScope: 'mine', currentSeq: 0, confirmReset: false })

const ruleFormIssue = computed(() => {
  const tIssue = codeTemplateIssue(ruleForm.value.template)
  if (tIssue) return tIssue
  const w = ruleForm.value.seqWidth
  if (!Number.isInteger(w) || w < 1 || w > 8) return '流水号位数应在 1~8 之间'
  const s = ruleForm.value.currentSeq
  if (!Number.isInteger(s) || s < 0) return '流水水位必须是不小于 0 的整数'
  if (editingRule.value && s < editingRule.value.currentSeq && !ruleForm.value.confirmReset) {
    return `把水位从 ${editingRule.value.currentSeq} 调到 ${s} 可能产生重号，需要勾选「确认重置」`
  }
  return undefined
})

/** 模板改动后的示例编号（实时预览，省得用户改完再去建一条记录试）。 */
const rulePreview = computed(() => {
  const f = ruleForm.value
  if (!f.template.trim() || !f.template.includes('{seq}')) return '—'
  try {
    return previewCode(f.template, Math.max(f.currentSeq, 1), f.seqWidth, { type: 'KC', level: '1400' })
  } catch {
    return '—'
  }
})

/** 水位是否被下调（决定是否必须勾确认）。 */
const loweringSeq = computed(
  () => !!editingRule.value && ruleForm.value.currentSeq < editingRule.value.currentSeq,
)

watch(loweringSeq, (v) => {
  if (!v) ruleForm.value.confirmReset = false
})

function openRuleEdit(r: CodeRuleView) {
  editingRule.value = r
  ruleForm.value = {
    template: r.template,
    seqWidth: r.seqWidth,
    resetScope: r.resetScope,
    currentSeq: r.currentSeq,
    confirmReset: false,
  }
  ruleOpen.value = true
}

async function saveRule() {
  if (!mineId.value || !editingRule.value || ruleFormIssue.value) return
  const f = ruleForm.value
  saving.value = true
  try {
    await updateCodeRuleApi(mineId.value, editingRule.value.id, {
      template: f.template.trim(),
      seqWidth: Math.trunc(f.seqWidth),
      resetScope: f.resetScope,
      currentSeq: Math.trunc(f.currentSeq),
      ...(f.confirmReset ? { confirmReset: true } : {}),
    })
    toast({ title: '编号规则已保存', description: ruleTypeLabel(editingRule.value.ruleType), variant: 'success' })
    ruleOpen.value = false
    await load()
  } catch (e) {
    toast({ title: '保存失败', description: toastText(e, '保存编号规则失败'), variant: 'error' })
  } finally {
    saving.value = false
  }
}

// ===== 通用 =====

function jumpTo(name?: string) {
  if (name) router.push({ name })
}
</script>

<template>
  <div class="flex flex-col gap-3 lg:h-full">
    <PageSection
      title="图层与工程号"
      description="让 CAD 与系统使用同一套语言：标准图层是唯一真源，映射方案负责把外部图纸归并进来，编号规则决定工程号怎么长。"
      bare
      class="flex min-h-0 flex-1 flex-col overflow-hidden"
    >
      <template #icon>
        <Layers3 class="h-5 w-5 text-primary" />
      </template>
      <template #actions>
        <div class="flex items-center gap-2">
          <Badge variant="outline">{{ layers.length }} 图层</Badge>
          <Badge variant="outline">{{ layerMaps.length }} 映射</Badge>
          <Badge variant="outline">{{ levels.length }} 中段</Badge>
          <Button variant="outline" size="sm" :disabled="loading" @click="load()">
            <RefreshCw class="h-3.5 w-3.5" :class="loading ? 'animate-spin' : ''" />
            刷新
          </Button>
        </div>
      </template>

      <div
        v-if="mineError || pageError"
        class="mx-6 mt-4 rounded-lg border border-destructive/40 bg-destructive/5 px-3 py-2 text-sm text-destructive"
      >
        <p class="flex items-center gap-1.5 font-medium">
          <TriangleAlert class="h-4 w-4" />
          {{ (mineError || pageError)?.hint?.title || '加载失败' }}
        </p>
        <p class="mt-1">{{ (mineError || pageError)?.message }}</p>
      </div>

      <!--
        满屏布局：桌面端锁一屏（100dvh 减内容区 p-5 的上下 2.5rem），页面本身不出纵向滚动条。
        Tabs 里的滚动要沿「卡片 → 内容区 → Tabs 根 → TabsContent → 表格滚动容器」一路传高度，
        断一层都滚不动：高度传不到时滚动容器 clientHeight 会等于内容高度，多出来的行被裁掉。
        移动端（<lg）不锁高，仍按文档流滚动——小屏锁死会把内容压成一条缝。
      -->
      <div class="flex min-h-0 flex-1 flex-col overflow-hidden px-6 pb-4 pt-2">
        <TabsRoot v-model="tab" class="flex min-h-0 flex-1 flex-col">
          <TabsList class="shrink-0 self-start">
            <TabsTrigger value="layers">
              <PaletteIcon class="h-3.5 w-3.5" />
              图层字典
            </TabsTrigger>
            <TabsTrigger value="maps">
              <Layers3 class="h-3.5 w-3.5" />
              图层映射
            </TabsTrigger>
            <TabsTrigger value="levels">
              <Mountain class="h-3.5 w-3.5" />
              中段
            </TabsTrigger>
            <TabsTrigger value="rules">
              <Hash class="h-3.5 w-3.5" />
              编号规则
            </TabsTrigger>
          </TabsList>

          <!-- ① 图层字典 -->
          <TabsContent value="layers" class="flex min-h-0 flex-1 flex-col">
            <div class="mb-3 flex shrink-0 items-center justify-between gap-2">
              <div class="flex items-center gap-2">
                <select
                  v-model="disciplineFilter"
                  class="h-9 rounded-md border border-border bg-card px-2 text-sm"
                >
                  <option value="">全部专业</option>
                  <option v-for="d in disciplines" :key="d" :value="d">{{ disciplineLabel(d) }}</option>
                </select>
                <span class="text-xs text-muted-foreground">图层代号必须 ASCII，中文名放「图层名称」列</span>
              </div>
              <Button v-if="canCreate" size="sm" @click="openLayerCreate">
                <Plus class="h-3.5 w-3.5" />
                新增图层
              </Button>
            </div>

            <div v-if="layers.length" class="min-h-0 flex-1 overflow-hidden">
              <Table container-class="h-full">
                <TableHeader class="sticky top-0 z-10 bg-card">
                  <TableRow>
                    <TableHead class="w-48">图层代号</TableHead>
                    <TableHead>图层名称</TableHead>
                    <TableHead class="w-28">颜色</TableHead>
                    <TableHead class="w-28">线型</TableHead>
                    <TableHead class="w-24">线宽</TableHead>
                    <TableHead class="w-20">图例</TableHead>
                    <TableHead class="w-20">启用</TableHead>
                    <TableHead class="w-16"></TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  <template v-for="g in layerGroups" :key="g.discipline">
                    <TableRow class="bg-muted/40 hover:bg-muted/40">
                      <TableCell colspan="8" class="py-1.5 text-xs font-medium text-muted-foreground">
                        {{ disciplineLabel(g.discipline) }}（{{ g.items.length }}）
                      </TableCell>
                    </TableRow>
                    <TableRow v-for="l in g.items" :key="l.id">
                      <TableCell><span class="font-mono text-xs">{{ l.layerCode }}</span></TableCell>
                      <TableCell class="text-sm">{{ l.layerName }}</TableCell>
                      <TableCell>
                        <span class="flex items-center gap-1.5">
                          <span
                            class="inline-block h-3.5 w-3.5 rounded border border-border"
                            :style="{ backgroundColor: intToHexColor(l.colorRgb) }"
                          />
                          <span class="font-mono text-[11px] text-muted-foreground">{{
                            intToHexColor(l.colorRgb)
                          }}</span>
                        </span>
                      </TableCell>
                      <TableCell class="text-xs text-muted-foreground">{{ lineTypeLabel(l.lineType) }}</TableCell>
                      <TableCell class="tabular-nums text-xs">{{ l.lineWeight }}</TableCell>
                      <TableCell>
                        <span class="text-xs" :class="l.inLegend ? 'text-foreground' : 'text-muted-foreground'">
                          {{ l.inLegend ? '显示' : '不显示' }}
                        </span>
                      </TableCell>
                      <TableCell>
                        <Badge
                          v-if="l.isActive"
                          variant="outline"
                          class="border-emerald-500/40 text-emerald-600"
                        >
                          启用
                        </Badge>
                        <span v-else class="text-xs text-muted-foreground">停用</span>
                      </TableCell>
                      <TableCell>
                        <Button v-if="canUpdate" variant="ghost" size="sm" @click="openLayerEdit(l)">
                          <Pencil class="h-3.5 w-3.5" />
                        </Button>
                      </TableCell>
                    </TableRow>
                  </template>
                </TableBody>
              </Table>
            </div>
            <EmptyState
              v-else-if="!loading"
              title="还没有标准图层"
              description="图层字典来自矿山初始化模板；如果这里是空的，说明迁移 0010 未执行。"
            />
          </TabsContent>

          <!-- ② 图层映射 -->
          <TabsContent value="maps" class="flex min-h-0 flex-1 flex-col">
            <div class="mb-3 flex shrink-0 items-center justify-between gap-2">
              <div class="flex items-center gap-2">
                <Input v-model="mapCodeFilter" class="h-9 w-56" placeholder="按方案编码 / 源图层筛选" />
                <span class="text-xs text-muted-foreground">
                  同一方案下源图层唯一；单位系数 mm→m 填 0.001
                </span>
              </div>
              <Button v-if="canUpdate" size="sm" @click="openMapCreate">
                <Plus class="h-3.5 w-3.5" />
                新增映射
              </Button>
            </div>

            <div v-if="filteredMaps.length" class="min-h-0 flex-1 overflow-hidden">
              <Table container-class="h-full">
                <TableHeader class="sticky top-0 z-10 bg-card">
                  <TableRow>
                    <TableHead class="w-40">方案编码</TableHead>
                    <TableHead class="w-48">方案名称</TableHead>
                    <TableHead class="w-24">方向</TableHead>
                    <TableHead>源图层</TableHead>
                    <TableHead>目标标准图层</TableHead>
                    <TableHead class="w-40">实体类型</TableHead>
                    <TableHead class="w-24">单位系数</TableHead>
                    <TableHead v-if="canUpdate">操作</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  <TableRow v-for="m in filteredMaps" :key="m.id">
                    <TableCell><span class="font-mono text-xs">{{ m.code }}</span></TableCell>
                    <TableCell class="text-sm">{{ m.name }}</TableCell>
                    <TableCell class="text-xs text-muted-foreground">{{ mapDirectionLabel(m.direction) }}</TableCell>
                    <TableCell class="font-mono text-xs">{{ m.srcLayer }}</TableCell>
                    <TableCell class="font-mono text-xs text-muted-foreground">
                      {{ layerNameOf.get(m.layerId) ?? `#${m.layerId}` }}
                    </TableCell>
                    <TableCell class="text-xs text-muted-foreground">{{ m.entityTypes || '全部' }}</TableCell>
                    <TableCell class="tabular-nums text-xs">{{ m.unitScale }}</TableCell>
                    <TableCell v-if="canUpdate"><Button size="sm" variant="ghost" :aria-label="`编辑图层映射 ${m.srcLayer}`" @click="editMap(m)">编辑</Button></TableCell>
                  </TableRow>
                </TableBody>
              </Table>
            </div>
            <EmptyState
              v-else-if="!loading"
              title="还没有映射方案"
              description="导入外部图纸前先建一套映射：源图层 → 标准图层，一套图纸一个方案。"
            />
          </TabsContent>

          <!-- ③ 中段 -->
          <TabsContent value="levels" class="flex min-h-0 flex-1 flex-col">
            <div class="mb-3 flex shrink-0 items-center justify-between gap-2">
              <span class="text-xs text-muted-foreground">
                中段代号同时是编号模板里的 {level} 变量，改代号会影响新建编号
              </span>
              <Button v-if="canUpdate" size="sm" @click="openLevelCreate">
                <Plus class="h-3.5 w-3.5" />
                新增中段
              </Button>
            </div>

            <div v-if="levels.length" class="min-h-0 flex-1 overflow-hidden">
              <Table container-class="h-full">
                <TableHeader class="sticky top-0 z-10 bg-card">
                  <TableRow>
                    <TableHead class="w-32">代号</TableHead>
                    <TableHead>名称</TableHead>
                    <TableHead class="w-40">标高</TableHead>
                    <TableHead class="w-24">类型</TableHead>
                    <TableHead class="w-20">排序</TableHead>
                    <TableHead class="w-20">启用</TableHead>
                    <TableHead v-if="canUpdate">操作</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  <TableRow v-for="l in levels" :key="l.id">
                    <TableCell><span class="font-mono text-xs">{{ l.code }}</span></TableCell>
                    <TableCell class="text-sm">{{ l.name }}</TableCell>
                    <TableCell class="tabular-nums text-xs">{{ l.elevation.toFixed(3) }} m</TableCell>
                    <TableCell class="text-xs text-muted-foreground">{{ levelTypeLabel(l.levelType) }}</TableCell>
                    <TableCell class="tabular-nums text-xs">{{ l.sortNo }}</TableCell>
                    <TableCell>
                      <Badge
                        v-if="l.isActive"
                        variant="outline"
                        class="border-emerald-500/40 text-emerald-600"
                      >
                        启用
                      </Badge>
                      <span v-else class="text-xs text-muted-foreground">停用</span>
                    </TableCell>
                    <TableCell v-if="canUpdate"><Button size="sm" variant="ghost" :aria-label="`编辑中段 ${l.code}`" @click="editLevel(l)">编辑</Button></TableCell>
                  </TableRow>
                </TableBody>
              </Table>
            </div>
            <EmptyState
              v-else-if="!loading"
              title="还没有中段"
              description="中段用于按标高归集数据；没有中段时编号模板里的 {level} 会退化为空串。"
            />
          </TabsContent>

          <!-- ④ 编号规则 -->
          <TabsContent value="rules" class="flex min-h-0 flex-1 flex-col">
            <div class="mb-3 flex shrink-0 items-center justify-between gap-2">
              <span class="text-xs text-muted-foreground">
                模板必须含 {seq}；水位只增不减（下调需勾选确认，防止重号）
              </span>
            </div>

            <div v-if="codeRules.length" class="min-h-0 flex-1 overflow-hidden">
              <Table container-class="h-full">
                <TableHeader class="sticky top-0 z-10 bg-card">
                  <TableRow>
                    <TableHead class="w-32">规则</TableHead>
                    <TableHead>模板</TableHead>
                    <TableHead class="w-24">流水位数</TableHead>
                    <TableHead class="w-24">当前水位</TableHead>
                    <TableHead class="w-32">重置粒度</TableHead>
                    <TableHead class="w-48">示例</TableHead>
                    <TableHead class="w-16"></TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  <TableRow v-for="r in codeRules" :key="r.id">
                    <TableCell class="text-sm">{{ ruleTypeLabel(r.ruleType) }}</TableCell>
                    <TableCell><span class="font-mono text-xs">{{ r.template }}</span></TableCell>
                    <TableCell class="tabular-nums text-xs">{{ r.seqWidth }}</TableCell>
                    <TableCell class="tabular-nums text-xs">{{ r.currentSeq }}</TableCell>
                    <TableCell class="text-xs text-muted-foreground">{{ resetScopeLabel(r.resetScope) }}</TableCell>
                    <TableCell class="font-mono text-xs text-muted-foreground">
                      {{ r.sample || previewCode(r.template, r.currentSeq + 1, r.seqWidth) }}
                    </TableCell>
                    <TableCell>
                      <Button v-if="canUpdate" variant="ghost" size="sm" @click="openRuleEdit(r)">
                        <Pencil class="h-3.5 w-3.5" />
                      </Button>
                    </TableCell>
                  </TableRow>
                </TableBody>
              </Table>
            </div>
            <EmptyState
              v-else-if="!loading"
              title="还没有编号规则"
              description="编号规则决定工程号/块段号/断面号的格式，缺规则时建项目会报 30607。"
            />
          </TabsContent>
        </TabsRoot>
      </div>
    </PageSection>

    <!-- 图层弹窗 -->
    <DialogRoot v-model:open="layerOpen">
      <DialogContent class="max-w-lg">
        <DialogTitle>{{ editingLayer ? '编辑图层' : '新增图层' }}</DialogTitle>
        <DialogDescription>
          图层代号写进 DXF 的 LAYER 表，只能是 ASCII 字母、数字与 _ - $；中文名单独存。
        </DialogDescription>
        <div class="mt-4 grid grid-cols-2 gap-3">
          <label class="block text-sm">
            <span class="text-muted-foreground">图层代号 *</span>
            <Input
              v-model="layerForm.layerCode"
              class="mt-1 font-mono"
              placeholder="KZ-1400"
              maxlength="64"
              :disabled="!!editingLayer"
            />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">图层名称 *</span>
            <Input v-model="layerForm.layerName" class="mt-1" placeholder="开采中段轮廓" maxlength="128" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">专业</span>
            <select
              v-model="layerForm.discipline"
              class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm"
            >
              <option v-for="d in disciplines.length ? disciplines : ['general']" :key="d" :value="d">
                {{ disciplineLabel(d) }}
              </option>
            </select>
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">颜色</span>
            <span class="mt-1 flex items-center gap-2">
              <input v-model="layerForm.colorHex" type="color" class="h-9 w-12 rounded border border-border" />
              <Input v-model="layerForm.colorHex" class="font-mono" maxlength="7" />
            </span>
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">线型</span>
            <select
              v-model="layerForm.lineType"
              class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm"
            >
              <option v-for="t in lineTypes" :key="t" :value="t">{{ lineTypeLabel(t) }}（{{ t }}）</option>
            </select>
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">线宽（1/100 mm）</span>
            <Input v-model.number="layerForm.lineWeight" type="number" min="0" max="211" step="5" class="mt-1" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">排序号</span>
            <Input v-model.number="layerForm.sortNo" type="number" class="mt-1" />
          </label>
          <div class="flex items-end gap-4 pb-1">
            <label class="flex items-center gap-2 text-sm">
              <input v-model="layerForm.inLegend" type="checkbox" class="h-4 w-4" />
              <span class="text-muted-foreground">进图例</span>
            </label>
            <label class="flex items-center gap-2 text-sm">
              <input v-model="layerForm.isActive" type="checkbox" class="h-4 w-4" />
              <span class="text-muted-foreground">启用</span>
            </label>
          </div>
        </div>
        <p v-if="layerFormIssue" class="mt-3 text-xs text-destructive">{{ layerFormIssue }}</p>
        <div class="mt-5 flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="layerOpen = false">取消</Button>
          <Button size="sm" :disabled="saving || !!layerFormIssue" @click="saveLayer">
            {{ saving ? '保存中…' : '保存' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>

    <!-- 映射弹窗 -->
    <DialogRoot v-model:open="mapOpen">
      <DialogContent class="max-w-lg">
        <DialogTitle>{{ editingMap ? '编辑图层映射' : '新增图层映射' }}</DialogTitle>
        <DialogDescription>
          一条记录管一个源图层：CAD 里的「开采中段-1400」归并到标准图层「KZ-1400」。
        </DialogDescription>
        <div class="mt-4 grid grid-cols-2 gap-3">
          <label class="block text-sm">
            <span class="text-muted-foreground">方案编码 *</span>
            <Input v-model="mapForm.code" class="mt-1 font-mono" placeholder="TOPO-2026" maxlength="64" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">方案名称 *</span>
            <Input v-model="mapForm.name" class="mt-1" placeholder="2026 地形图导入" maxlength="128" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">方向</span>
            <select
              v-model="mapForm.direction"
              class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm"
            >
              <option v-for="d in mapDirections" :key="d" :value="d">{{ mapDirectionLabel(d) }}</option>
            </select>
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">源图层名 *</span>
            <Input v-model="mapForm.srcLayer" class="mt-1" placeholder="开采中段-1400" maxlength="128" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">目标标准图层 *</span>
            <select
              v-model.number="mapForm.layerId"
              class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm"
            >
              <option :value="0" disabled>请选择</option>
              <option v-for="l in layers" :key="l.id" :value="l.id">{{ l.layerCode }} · {{ l.layerName }}</option>
            </select>
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">单位系数 *</span>
            <Input v-model.number="mapForm.unitScale" type="number" step="0.001" class="mt-1" />
          </label>
          <label class="col-span-2 block text-sm">
            <span class="text-muted-foreground">限定实体类型（逗号分隔，留空为全部）</span>
            <Input v-model="mapForm.entityTypes" class="mt-1 font-mono" placeholder="LINE,LWPOLYLINE,TEXT" />
          </label>
        </div>
        <p v-if="mapFormIssue" class="mt-3 text-xs text-destructive">{{ mapFormIssue }}</p>
        <div class="mt-5 flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="mapOpen = false">取消</Button>
          <Button size="sm" :disabled="saving || !!mapFormIssue" @click="saveMap">
            {{ saving ? '保存中…' : '保存' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>

    <!-- 中段弹窗 -->
    <DialogRoot v-model:open="levelOpen">
      <DialogContent class="max-w-md">
        <DialogTitle>{{ editingLevel ? '编辑中段' : '新增中段' }}</DialogTitle>
        <DialogDescription>标高建议按 −50 m 递减，与图纸上的中段名保持一致。</DialogDescription>
        <div class="mt-4 space-y-3">
          <label class="block text-sm">
            <span class="text-muted-foreground">代号 *</span>
            <Input v-model="levelForm.code" class="mt-1 font-mono" placeholder="1400" maxlength="32" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">名称 *</span>
            <Input v-model="levelForm.name" class="mt-1" placeholder="1400 中段" maxlength="64" />
          </label>
          <div class="grid grid-cols-2 gap-3">
            <label class="block text-sm">
              <span class="text-muted-foreground">标高（m）*</span>
              <Input v-model.number="levelForm.elevation" type="number" step="0.001" class="mt-1" />
            </label>
            <label class="block text-sm">
              <span class="text-muted-foreground">类型</span>
              <select
                v-model="levelForm.levelType"
                class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm"
              >
                <option v-for="t in levelTypes" :key="t" :value="t">{{ levelTypeLabel(t) }}</option>
              </select>
            </label>
          </div>
          <label class="block text-sm">
            <span class="text-muted-foreground">排序号</span>
            <Input v-model.number="levelForm.sortNo" type="number" class="mt-1" />
          </label>
        </div>
        <p v-if="levelFormIssue" class="mt-3 text-xs text-destructive">{{ levelFormIssue }}</p>
        <div class="mt-5 flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="levelOpen = false">取消</Button>
          <Button size="sm" :disabled="saving || !!levelFormIssue" @click="saveLevel">
            {{ saving ? '保存中…' : '保存' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>

    <!-- 编号规则弹窗 -->
    <DialogRoot v-model:open="ruleOpen">
      <DialogContent class="max-w-lg">
        <DialogTitle>编辑编号规则 · {{ editingRule ? ruleTypeLabel(editingRule.ruleType) : '' }}</DialogTitle>
        <DialogDescription>
          可用变量：{level} 中段 · {year} 年度 · {type} 类型 · {seq} 流水号 · {mine} 矿山代号
        </DialogDescription>
        <div class="mt-4 space-y-3">
          <label class="block text-sm">
            <span class="text-muted-foreground">模板 *</span>
            <Input v-model="ruleForm.template" class="mt-1 font-mono" placeholder="{mine}-{type}-{year}-{seq}" />
          </label>
          <div class="grid grid-cols-2 gap-3">
            <label class="block text-sm">
              <span class="text-muted-foreground">流水位数</span>
              <Input v-model.number="ruleForm.seqWidth" type="number" min="1" max="8" class="mt-1" />
            </label>
            <label class="block text-sm">
              <span class="text-muted-foreground">重置粒度</span>
              <select
                v-model="ruleForm.resetScope"
                class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm"
              >
                <option v-for="s in resetScopes" :key="s" :value="s">{{ resetScopeLabel(s) }}</option>
              </select>
            </label>
          </div>
          <label class="block text-sm">
            <span class="text-muted-foreground">当前水位</span>
            <Input v-model.number="ruleForm.currentSeq" type="number" min="0" class="mt-1" />
          </label>
          <label v-if="loweringSeq" class="flex items-start gap-2 text-sm">
            <input v-model="ruleForm.confirmReset" type="checkbox" class="mt-0.5 h-4 w-4" />
            <span class="text-destructive">
              确认把水位从 {{ editingRule?.currentSeq }} 下调到 {{ ruleForm.currentSeq }}（可能产生重号）
            </span>
          </label>
          <div class="rounded-md border border-border bg-muted/40 px-3 py-2 text-xs">
            <span class="text-muted-foreground">预览下一个编号：</span>
            <span class="ml-1 font-mono">{{ rulePreview }}</span>
          </div>
        </div>
        <p v-if="ruleFormIssue" class="mt-3 text-xs text-destructive">{{ ruleFormIssue }}</p>
        <div class="mt-5 flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="ruleOpen = false">取消</Button>
          <Button size="sm" :disabled="saving || !!ruleFormIssue" @click="saveRule">
            {{ saving ? '保存中…' : '保存' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>

    <p class="text-xs text-muted-foreground">
      下一步：<button class="underline" @click="jumpTo('settings-units')">确认单位制与换算系数</button>
      ·
      <button class="underline" @click="jumpTo('project-new')">新建项目</button>
    </p>
  </div>
</template>
