<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { Layers, Plus, Play, TriangleAlert, CheckCircle2 } from 'lucide-vue-next'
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
  createCompositeSchemeApi,
  listCompositeSamplesApi,
  listCompositeSchemesApi,
  listDatasetsApi,
  runCompositeApi,
  type CompositeRunResult,
  type CompositeSampleView,
  type CompositeSchemeView,
  type DatasetView,
} from '../api/geo'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import { compositeModeLabel, tailModeLabel } from '../lib/geo'
import { useMine } from '../composables/useMine'
import { hasPermission } from '../stores/session'

/**
 * 组合样品（PG-28 / F-B13 / ALG-06）。
 *
 * 核心不是"能算"，而是**金属量守恒**：页面把组合前/后的 Σ(L·g) 并排列出，
 * 差一点点都要能一眼看出来（设计 C1 是最硬的不变量）。
 */

const { mineId, error: mineError, ensureMine } = useMine()

const datasets = ref<DatasetView[]>([])
const datasetId = ref(0)
const schemes = ref<CompositeSchemeView[]>([])
const pageError = ref<PresentedError | null>(null)
const loading = ref(false)

const canRun = computed(() => hasPermission('geo:composite:run'))
const currentDataset = computed(() => datasets.value.find((d) => d.id === datasetId.value))

const createOpen = ref(false)
const form = ref({
  code: '',
  name: '',
  mode: 'fixed_length',
  compositeLength: 2,
  minValidLength: 1,
  allowCrossLith: false,
  allowCrossSegment: false,
  tailMode: 'merge_prev',
  elements: 'Au',
})
const creating = ref(false)

const runningId = ref(0)
const runResult = ref<CompositeRunResult | null>(null)
const samples = ref<CompositeSampleView[]>([])
const viewScheme = ref<CompositeSchemeView | null>(null)

onMounted(async () => {
  if (await ensureMine()) await loadDatasets()
})

async function loadDatasets() {
  if (!mineId.value) return
  try {
    const { items } = await listDatasetsApi(mineId.value)
    datasets.value = items
    const first = items.find((d) => d.datasetType === 'drillhole') ?? items[0]
    if (first) {
      datasetId.value = first.id
      form.value.elements = (first.elementCodes ?? ['Au']).slice(0, 2).join(',')
      await loadSchemes()
    }
  } catch (e) {
    pageError.value = presentError(e, '数据集加载失败')
  }
}

async function loadSchemes() {
  if (!mineId.value || !datasetId.value) return
  loading.value = true
  try {
    const { items } = await listCompositeSchemesApi(mineId.value, datasetId.value)
    schemes.value = items
  } catch (e) {
    pageError.value = presentError(e, '组合方案加载失败')
  } finally {
    loading.value = false
  }
}

function changeDataset() {
  form.value.elements = (currentDataset.value?.elementCodes ?? ['Au']).slice(0, 2).join(',')
  runResult.value = null
  samples.value = []
  loadSchemes()
}

async function confirmCreate() {
  if (!mineId.value || !datasetId.value) return
  if (!form.value.code.trim() || !form.value.name.trim()) {
    toast({ title: '请填写方案编码与名称', variant: 'error' })
    return
  }
  const elements = form.value.elements
    .split(/[,，\s]+/)
    .map((s) => s.trim())
    .filter(Boolean)
  if (!elements.length) {
    toast({ title: '请填写参与组合的元素', variant: 'error' })
    return
  }
  creating.value = true
  try {
    await createCompositeSchemeApi(mineId.value, {
      datasetId: datasetId.value,
      code: form.value.code.trim(),
      name: form.value.name.trim(),
      mode: form.value.mode,
      compositeLength: Number(form.value.compositeLength),
      minValidLength: Number(form.value.minValidLength),
      allowCrossLith: form.value.allowCrossLith,
      allowCrossSegment: form.value.allowCrossSegment,
      tailMode: form.value.tailMode,
      elementCodes: elements,
    })
    toast({ title: '方案已创建', variant: 'success' })
    createOpen.value = false
    form.value.code = ''
    form.value.name = ''
    await loadSchemes()
  } catch (e) {
    toast({ title: '建方案失败', description: toastText(e, '建方案失败'), variant: 'error' })
  } finally {
    creating.value = false
  }
}

async function doRun(s: CompositeSchemeView) {
  if (!mineId.value) return
  runningId.value = s.id
  runResult.value = null
  viewScheme.value = s
  try {
    runResult.value = await runCompositeApi(mineId.value, s.id)
    const { items } = await listCompositeSamplesApi(mineId.value, s.id)
    samples.value = items
    toast({
      title: '组合完成',
      description: `${runResult.value.totalCount} 段，${runResult.value.holeCount} 个孔`,
      variant: 'success',
    })
    await loadSchemes()
  } catch (e) {
    pageError.value = presentError(e, '组合失败')
  } finally {
    runningId.value = 0
  }
}

/** 金属量相对误差（守恒校验的直观呈现）。 */
function metalDrift(el: string): number {
  const b = runResult.value?.metalBefore?.[el] ?? 0
  const a = runResult.value?.metalAfter?.[el] ?? 0
  if (b === 0) return 0
  return Math.abs(a - b) / b
}

const elements = computed(() => Object.keys(runResult.value?.metalBefore ?? {}))
</script>

<template>
  <PageSection class="flex min-h-0 flex-col overflow-hidden lg:h-full"
    title="组合样品"
    description="按固定长度把不等长样品按累计金属量守恒切分为组合样；残段可并入、单独成段或丢弃。"
    bare
  >
    <template #icon>
      <Layers class="h-5 w-5 text-primary" />
    </template>

    <template #actions>
      <div class="flex flex-wrap items-center gap-2">
        <select
          v-model.number="datasetId"
          class="h-8 rounded-md border border-border bg-card px-2 text-xs"
          @change="changeDataset"
        >
          <option v-if="!datasets.length" :value="0">暂无数据集</option>
          <option v-for="d in datasets" :key="d.id" :value="d.id">{{ d.name }}</option>
        </select>
        <Button v-if="canRun" size="sm" :disabled="!datasetId" @click="createOpen = true">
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
        v-if="!schemes.length && !loading"
        title="还没有组合方案"
        :description="canRun ? '点右上角「新建方案」。组合长度一般 1~4 m，最小有效长度取组合长度的一半。' : '当前账号没有组合权限，请联系管理员。'"
      />

      <Table v-else>
        <TableHeader>
          <TableRow>
            <TableHead class="w-24">编码</TableHead>
            <TableHead>名称</TableHead>
            <TableHead class="w-28">组合方式</TableHead>
            <TableHead class="w-24 text-right">组合长度</TableHead>
            <TableHead class="w-28 text-right">最小有效</TableHead>
            <TableHead class="w-28">残段处理</TableHead>
            <TableHead class="w-32">元素</TableHead>
            <TableHead class="w-28">结果版本</TableHead>
            <TableHead class="w-24">操作</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="s in schemes" :key="s.id">
            <TableCell class="font-mono text-xs">{{ s.code }}</TableCell>
            <TableCell class="text-sm">{{ s.name }}</TableCell>
            <TableCell class="text-xs">{{ compositeModeLabel(s.mode) }}</TableCell>
            <TableCell class="text-right tabular-nums text-xs">{{ s.compositeLength.toFixed(2) }} m</TableCell>
            <TableCell class="text-right tabular-nums text-xs">{{ s.minValidLength.toFixed(2) }} m</TableCell>
            <TableCell class="text-xs">{{ tailModeLabel(s.tailMode) }}</TableCell>
            <TableCell class="text-xs">{{ (s.elementCodes ?? []).join('、') }}</TableCell>
            <TableCell class="tabular-nums text-xs">
              {{ s.resultVersionId ? `#${s.resultVersionId}` : '—' }}
            </TableCell>
            <TableCell>
              <Button
                v-if="canRun"
                size="sm"
                variant="outline"
                class="h-7 px-2 text-xs"
                :disabled="runningId === s.id"
                @click="doRun(s)"
              >
                <Play class="h-3 w-3" />
                {{ runningId === s.id ? '计算中…' : '运行' }}
              </Button>
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>

      <!-- 运行结果 -->
      <div v-if="runResult" class="rounded-lg border border-border p-4">
        <div class="flex items-center gap-2">
          <CheckCircle2 class="h-4 w-4 text-primary" />
          <span class="text-sm font-medium">组合结果：{{ viewScheme?.name }}</span>
        </div>

        <div class="mt-3 grid grid-cols-4 gap-3">
          <div class="rounded-md bg-muted p-2 text-center">
            <div class="text-xs text-muted-foreground">组合段数</div>
            <div class="text-base font-semibold tabular-nums">{{ runResult.totalCount }}</div>
          </div>
          <div class="rounded-md bg-muted p-2 text-center">
            <div class="text-xs text-muted-foreground">涉及孔数</div>
            <div class="text-base font-semibold tabular-nums">{{ runResult.holeCount }}</div>
          </div>
          <div class="rounded-md bg-muted p-2 text-center">
            <div class="text-xs text-muted-foreground">短残段</div>
            <div class="text-base font-semibold tabular-nums">{{ runResult.shortTailCount }}</div>
          </div>
          <div class="rounded-md bg-muted p-2 text-center">
            <div class="text-xs text-muted-foreground">丢弃长度</div>
            <div class="text-base font-semibold tabular-nums">{{ runResult.droppedLength.toFixed(2) }} m</div>
          </div>
        </div>

        <!-- 金属量守恒（ALG-06 C1） -->
        <div class="mt-4">
          <p class="text-xs font-medium text-muted-foreground">金属量守恒校验</p>
          <Table class="mt-2">
            <TableHeader>
              <TableRow>
                <TableHead class="w-24">元素</TableHead>
                <TableHead class="text-right">组合前 Σ(L·g)</TableHead>
                <TableHead class="text-right">组合后 Σ(L·g)</TableHead>
                <TableHead class="w-32 text-right">相对误差</TableHead>
                <TableHead class="w-24">判定</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="el in elements" :key="el">
                <TableCell class="font-mono text-xs">{{ el }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">
                  {{ runResult.metalBefore[el]?.toFixed(4) }}
                </TableCell>
                <TableCell class="text-right tabular-nums text-xs">
                  {{ runResult.metalAfter[el]?.toFixed(4) }}
                </TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ metalDrift(el).toExponential(2) }}</TableCell>
                <TableCell>
                  <Badge :variant="metalDrift(el) <= 1e-9 ? 'default' : 'destructive'" class="text-[10px]">
                    {{ metalDrift(el) <= 1e-9 ? '守恒' : '偏差' }}
                  </Badge>
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
          <p v-if="runResult.droppedLength > 0" class="mt-1 text-[11px] text-muted-foreground">
            残段处理为「丢弃」时，组合后金属量会略低于组合前——差值应等于被丢弃段落的金属量。
          </p>
        </div>

        <!-- 组合样明细 -->
        <div v-if="samples.length" class="mt-4">
          <p class="text-xs font-medium text-muted-foreground">
            组合样明细（前 {{ Math.min(samples.length, 50) }} 条，共 {{ samples.length }} 条）
          </p>
          <Table class="mt-2">
            <TableHeader>
              <TableRow>
                <TableHead class="w-32">组合样号</TableHead>
                <TableHead class="w-20">孔</TableHead>
                <TableHead class="w-32">区间</TableHead>
                <TableHead class="w-24 text-right">组合长度</TableHead>
                <TableHead class="w-32">品位</TableHead>
                <TableHead class="w-20 text-right">样品数</TableHead>
                <TableHead class="w-20">残段</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="sm in samples.slice(0, 50)" :key="sm.id">
                <TableCell class="font-mono text-xs">{{ sm.compositeNo }}</TableCell>
                <TableCell class="text-xs">#{{ sm.holeId }}</TableCell>
                <TableCell class="tabular-nums text-xs">
                  {{ sm.depthFrom.toFixed(2) }}~{{ sm.depthTo.toFixed(2) }}
                </TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ sm.compLength.toFixed(2) }}</TableCell>
                <TableCell class="font-mono text-[11px]">
                  {{ Object.entries(sm.grades).map(([k, v]) => `${k}=${Number(v).toFixed(4)}`).join(' ') }}
                </TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ sm.sampleCount }}</TableCell>
                <TableCell>
                  <Badge v-if="sm.isTail" variant="outline" class="text-[10px]">残段</Badge>
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
      </div>
    </div>

    <!-- 建方案 -->
    <DialogRoot v-model:open="createOpen">
      <DialogContent class="max-w-md">
        <DialogTitle>新建组合方案</DialogTitle>
        <DialogDescription>
          组合长度与最小有效长度是两个参数，不能填反：残段短于「最小有效长度」时才按残段规则处理。
        </DialogDescription>
        <div class="mt-3 space-y-2">
          <label class="block text-sm">
            <span class="text-muted-foreground">方案编码</span>
            <Input v-model="form.code" class="mt-1" maxlength="32" placeholder="CMP-2m" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">方案名称</span>
            <Input v-model="form.name" class="mt-1" maxlength="128" placeholder="2 米组合样" />
          </label>
          <div class="grid grid-cols-2 gap-2">
            <label class="block text-sm">
              <span class="text-muted-foreground">组合长度（m）</span>
              <Input v-model.number="form.compositeLength" type="number" step="0.5" min="0.1" class="mt-1" />
            </label>
            <label class="block text-sm">
              <span class="text-muted-foreground">最小有效长度（m）</span>
              <Input v-model.number="form.minValidLength" type="number" step="0.1" min="0.1" class="mt-1" />
            </label>
          </div>
          <label class="block text-sm">
            <span class="text-muted-foreground">残段处理</span>
            <select v-model="form.tailMode" class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm">
              <option value="merge_prev">并入上一段（推荐）</option>
              <option value="separate">单独成段</option>
              <option value="discard">丢弃</option>
            </select>
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">参与元素（逗号分隔）</span>
            <Input v-model="form.elements" class="mt-1" placeholder="Au,Ag" />
          </label>
          <label class="flex items-center gap-1.5 text-sm">
            <input v-model="form.allowCrossLith" type="checkbox" />
            <span>允许跨岩性组合</span>
          </label>
          <p class="text-[11px] text-muted-foreground">
            不勾选时，岩性变化处强制断段（可能产生短于组合长度的段，属正常现象）。
          </p>
        </div>
        <div class="mt-4 flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="createOpen = false">取消</Button>
          <Button size="sm" :disabled="creating" @click="confirmCreate">
            {{ creating ? '创建中…' : '创建方案' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>
  </PageSection>
</template>
