<script setup lang="ts">
/**
 * 分层报量配置（PG-54 / ALG-16 / BR-27~29）
 *
 * 这一页要说明一个容易误解的事实：**分层报量不是一个独立存储的配置对象**。
 * 后端把它实现为体积计算的一个参数（`srf_volume_result.layer_dsl`，varchar(255)），
 * 因为现场的分层口径是"甲方说变就变"——今天 20 m 一层、明天 10 m 一层。
 * 做成固定表结构就要改前端改接口改库；做成表达式，前端一个文本框、后端一个解析器。
 *
 * 所以本页的定位是「口径配置 + 预览 + 生成表达式」：
 *   参数化生成 / 手写 → 本地预检 → 逐层预览 → 一键带到体积计算（格网法）。
 * 常用口径存在浏览器本地（localStorage），不落库、不影响别的用户。
 */
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { Calculator, Copy, Layers, Save, Trash2, TriangleAlert } from 'lucide-vue-next'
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
  buildLayerDsl,
  checkLayerDsl,
  fmtDecimal,
  LAYER_FIELD_LABEL,
  LAYER_FIELDS,
  layerPreview,
  MAX_LAYER_COUNT,
  MAX_LAYER_DSL_LENGTH,
  suggestLayerSegment,
  trimNum,
  type LayerField,
  type LayerSegment,
} from '../lib/surface'

const router = useRouter()

const STORAGE_KEY = 'webmine.surface.layerPresets'

interface SavedPreset {
  id: string
  name: string
  dsl: string
  savedAt: string
}

const form = ref<LayerSegment>({
  from: 1100,
  step: 20,
  to: 1300,
})
const field = ref<LayerField>('net_volume')
const dsl = ref('')
const presets = ref<SavedPreset[]>([])
const presetName = ref('')

/** 表达式与参数是两条输入路径：改参数会覆盖表达式，手改表达式则不再回写参数。 */
const lastEdit = ref<'segment' | 'dsl'>('segment')

const check = computed(() => checkLayerDsl(dsl.value))
const preview = computed(() => (check.value.spec ? layerPreview(check.value.spec.levels) : []))
const lengthBadge = computed(() => {
  const n = dsl.value.length
  return {
    label: `${n} / ${MAX_LAYER_DSL_LENGTH}`,
    over: n > MAX_LAYER_DSL_LENGTH,
  }
})

function regenerate() {
  const seg = form.value
  if (!(seg.step > 0)) {
    toast({ title: '步距必须大于 0', variant: 'error' })
    return
  }
  if (!(seg.to > seg.from)) {
    toast({ title: '终止标高必须大于起始标高', variant: 'error' })
    return
  }
  dsl.value = buildLayerDsl(seg, field.value)
  lastEdit.value = 'segment'
}

function onSegmentChange() {
  lastEdit.value = 'segment'
  if (form.value.step > 0 && form.value.to > form.value.from) regenerate()
}

function onFieldChange() {
  if (lastEdit.value === 'segment') regenerate()
}

function onDslInput() {
  lastEdit.value = 'dsl'
}

function applyPreset(p: SavedPreset) {
  dsl.value = p.dsl
  lastEdit.value = 'dsl'
  toast({ title: `已套用「${p.name}」`, variant: 'success' })
}

/** 从预览结果反推一组参数，让用户能在"手写表达式"和"参数化"之间来回切。 */
function adoptPreview() {
  const spec = check.value.spec
  if (!spec || spec.levels.length < 2) return
  const first = spec.levels[0]
  const second = spec.levels[1]
  form.value = {
    from: first,
    step: Number(trimNum(second - first)),
    to: spec.levels[spec.levels.length - 1],
  }
  field.value = spec.field
  lastEdit.value = 'segment'
  toast({ title: '已按当前预览回填参数', description: '多段表达式会被折叠成一段等步距', variant: 'success' })
}

/** 只有三角网是"逐三角积分"，没有格可分；分层只能走格网法。 */
function goVolume() {
  if (!check.value.spec) return
  router.push({
    name: 'surface-volume',
    query: { method: 'grid', layerDsl: dsl.value },
  })
}

async function copyDsl() {
  if (!dsl.value) return
  try {
    await navigator.clipboard.writeText(dsl.value)
    toast({ title: '表达式已复制', variant: 'success' })
  } catch {
    toast({ title: '复制失败', description: '浏览器未授权剪贴板，请手动选中复制', variant: 'error' })
  }
}

// ===== 本地模板（不进数据库）=====

function loadPresets() {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    presets.value = raw ? (JSON.parse(raw) as SavedPreset[]) : []
  } catch {
    presets.value = []
  }
}

function persist() {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(presets.value))
  } catch {
    toast({ title: '保存失败', description: '浏览器存储不可用（隐私模式？）', variant: 'error' })
  }
}

function savePreset() {
  if (!check.value.spec) return
  const name = presetName.value.trim() || `${form.value.from}~${form.value.to} / ${form.value.step}m`
  if (presets.value.some((p) => p.name === name)) {
    toast({ title: '同名模板已存在', description: '换个名字，或先删掉旧的', variant: 'error' })
    return
  }
  presets.value = [
    { id: `${Date.now()}-${Math.random().toString(36).slice(2, 7)}`, name, dsl: dsl.value, savedAt: new Date().toISOString() },
    ...presets.value,
  ].slice(0, 12)
  persist()
  presetName.value = ''
  toast({ title: `已保存常用口径「${name}」`, description: '仅存在本机浏览器', variant: 'success' })
}

function removePreset(id: string) {
  presets.value = presets.value.filter((p) => p.id !== id)
  persist()
}

/** 用手册里最常见的三种口径做快捷入口，减少从零输入。 */
function quickFill(kind: '20m' | '10m' | '25m' | '50m') {
  const step = { '10m': 10, '20m': 20, '25m': 25, '50m': 50 }[kind]
  form.value = { from: 1100, step, to: 1200 + step }
  regenerate()
}

onMounted(() => {
  loadPresets()
  // 预置一个"看起来合理"的示例，空白页面无法判断该填什么
  const suggested = suggestLayerSegment(1100, 1300)
  if (suggested) form.value = suggested
  regenerate()
})
</script>

<template>
  <div class="flex min-h-0 flex-col gap-3 lg:h-full">
    <PageSection
      bare
      title="分层报量配置"
      description="配置按高程分层的报量口径，生成表达式后带到体积计算（格网法）使用。"
      class="flex min-h-0 flex-1 flex-col overflow-hidden"
    >
      <template #icon><Layers class="size-5 text-primary" /></template>

      <div class="min-h-0 flex-1 space-y-4 overflow-y-auto p-4">
        <div class="rounded-lg border border-amber-500/30 bg-amber-500/5 p-3 text-xs">
          <span class="font-medium">注意口径边界：</span>
          分层报量不是独立保存的配置对象，而是体积计算的一个参数（落
          <code class="rounded bg-muted px-1">layer_dsl</code>）。因此本页生成表达式后，需要到「体积计算」里执行；
          <span class="font-medium">且只对格网法生效</span>——三角网法是逐三角积分，没有"格"可分。
        </div>

        <div class="grid gap-4 lg:grid-cols-2">
          <div class="rounded-lg border border-border p-3">
            <div class="mb-2 flex items-center justify-between">
              <span class="text-xs font-medium">参数化生成</span>
              <div class="flex gap-1">
                <Button size="sm" variant="ghost" class="h-6 px-2 text-[11px]" @click="quickFill('10m')">10m</Button>
                <Button size="sm" variant="ghost" class="h-6 px-2 text-[11px]" @click="quickFill('20m')">20m</Button>
                <Button size="sm" variant="ghost" class="h-6 px-2 text-[11px]" @click="quickFill('25m')">25m</Button>
                <Button size="sm" variant="ghost" class="h-6 px-2 text-[11px]" @click="quickFill('50m')">50m</Button>
              </div>
            </div>
            <div class="grid gap-3 sm:grid-cols-3">
              <label class="block text-xs">
                <span class="text-muted-foreground">起始标高（m）</span>
                <Input v-model.number="form.from" type="number" step="1" class="mt-1 h-8 text-xs" @change="onSegmentChange" />
              </label>
              <label class="block text-xs">
                <span class="text-muted-foreground">步距（m）</span>
                <Input v-model.number="form.step" type="number" step="1" class="mt-1 h-8 text-xs" @change="onSegmentChange" />
              </label>
              <label class="block text-xs">
                <span class="text-muted-foreground">终止标高（m）</span>
                <Input v-model.number="form.to" type="number" step="1" class="mt-1 h-8 text-xs" @change="onSegmentChange" />
              </label>
            </div>
            <label class="mt-3 block text-xs">
              <span class="text-muted-foreground">聚合字段</span>
              <select
                v-model="field"
                class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
                @change="onFieldChange"
              >
                <option v-for="f in LAYER_FIELDS" :key="f" :value="f">{{ LAYER_FIELD_LABEL[f] }}（{{ f }}）</option>
              </select>
            </label>
            <p class="mt-2 text-[11px] text-muted-foreground">
              不能被步距整除时，最后一层短于步距并以闭区间计入（ALG-16 语义）。层数上限 {{ MAX_LAYER_COUNT }}。
            </p>
          </div>

          <div class="rounded-lg border border-border p-3">
            <div class="mb-2 flex items-center justify-between">
              <span class="text-xs font-medium">表达式</span>
              <Badge :variant="lengthBadge.over ? 'destructive' : 'outline'">{{ lengthBadge.label }}</Badge>
            </div>
            <textarea
              v-model="dsl"
              rows="4"
              class="w-full rounded-md border border-border bg-card p-2 font-mono text-[11px]"
              placeholder="1100 20 1200 ; sum(net_volume)"
              @input="onDslInput"
            />
            <p class="mt-1 text-[11px] text-muted-foreground">
              语法：<code>起点 步距 终点</code>，多段用 <code>;</code> 分隔，<code>#</code> 起注释，
              末尾可加 <code>sum(字段)</code>。
            </p>

            <div
              v-if="check.error"
              class="mt-2 rounded border border-amber-500/40 bg-amber-500/10 p-2 text-[11px] text-amber-700"
            >
              <TriangleAlert class="mr-1 inline size-3.5" />预检未通过：{{ check.error }}
            </div>
            <div v-else-if="check.spec" class="mt-2 rounded border border-emerald-500/40 bg-emerald-500/10 p-2 text-[11px] text-emerald-700">
              预检通过：{{ preview.length }} 层，{{ fmtDecimal(check.spec.levels[0], 2) }} ~
              {{ fmtDecimal(check.spec.levels[check.spec.levels.length - 1], 2) }} m，聚合
              {{ LAYER_FIELD_LABEL[check.spec.field] }}
              <span class="ml-1 text-muted-foreground">（本地预检，最终以后端解析为准）</span>
            </div>

            <div class="mt-3 flex flex-wrap gap-2">
              <Button size="sm" variant="outline" :disabled="!check.spec" @click="copyDsl">
                <Copy class="mr-1 size-3.5" />复制
              </Button>
              <Button size="sm" variant="outline" :disabled="!check.spec" @click="adoptPreview">回填为参数</Button>
              <Button size="sm" :disabled="!check.spec" @click="goVolume">
                <Calculator class="mr-1 size-3.5" />去体积计算
              </Button>
            </div>
          </div>
        </div>

        <div v-if="preview.length" class="rounded-lg border border-border">
          <div class="flex items-center gap-2 border-b border-border px-3 py-2">
            <span class="text-xs font-medium">分层预览</span>
            <span class="text-[11px] text-muted-foreground">共 {{ preview.length }} 层（仅结构预览，不含方量）</span>
          </div>
          <div class="max-h-72 overflow-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead class="w-12 text-right">序号</TableHead>
                  <TableHead class="text-right">自（m）</TableHead>
                  <TableHead class="text-right">至（m）</TableHead>
                  <TableHead class="text-right">层厚（m）</TableHead>
                  <TableHead>备注</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                <TableRow v-for="row in preview" :key="row.seq">
                  <TableCell class="text-right text-xs tabular-nums">{{ row.seq }}</TableCell>
                  <TableCell class="text-right text-xs tabular-nums">{{ fmtDecimal(row.from, 3) }}</TableCell>
                  <TableCell class="text-right text-xs tabular-nums">{{ fmtDecimal(row.to, 3) }}</TableCell>
                  <TableCell class="text-right text-xs tabular-nums">{{ fmtDecimal(row.thickness, 3) }}</TableCell>
                  <TableCell class="text-[11px] text-muted-foreground">
                    <span v-if="row.seq === preview.length">闭区间（含上界）</span>
                  </TableCell>
                </TableRow>
              </TableBody>
            </Table>
          </div>
        </div>

        <div class="rounded-lg border border-border p-3">
          <div class="mb-2 text-xs font-medium">常用口径（仅存本机浏览器）</div>
          <div class="mb-2 flex flex-wrap items-center gap-2">
            <Input v-model="presetName" class="h-8 max-w-xs text-xs" placeholder="给这套口径起个名字（可留空）" />
            <Button size="sm" variant="outline" :disabled="!check.spec" @click="savePreset">
              <Save class="mr-1 size-3.5" />保存当前
            </Button>
          </div>
          <EmptyState v-if="!presets.length" title="还没有常用口径" description="把上面调好的表达式存下来，下次一键套用。" />
          <div v-else class="space-y-1">
            <div
              v-for="p in presets"
              :key="p.id"
              class="flex flex-wrap items-center gap-2 rounded border border-border px-2 py-1.5 text-xs"
            >
              <span class="font-medium">{{ p.name }}</span>
              <code class="rounded bg-muted px-1 font-mono text-[11px] text-muted-foreground">{{ p.dsl }}</code>
              <div class="ml-auto flex gap-1">
                <Button size="sm" variant="ghost" class="h-6 px-2 text-[11px]" @click="applyPreset(p)">套用</Button>
                <Button size="sm" variant="ghost" class="h-6 px-2 text-[11px] text-red-600" @click="removePreset(p.id)">
                  <Trash2 class="size-3" />
                </Button>
              </div>
            </div>
          </div>
        </div>
      </div>
    </PageSection>
  </div>
</template>
