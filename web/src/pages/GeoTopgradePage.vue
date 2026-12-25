<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { SlidersHorizontal, Plus, Play, TriangleAlert, CheckCircle2 } from 'lucide-vue-next'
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
  applyTopgradeApi,
  createTopgradeSchemeApi,
  listDatasetsApi,
  listTopgradeSchemesApi,
  previewTopgradeApi,
  type DatasetView,
  type TopgradeApplyResult,
  type TopgradeSchemeCreatePayload,
  type TopgradePreviewResult,
  type TopgradeSchemeView,
} from '../api/geo'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import { topgradeMethodLabel, topgradeModeLabel, topgradeProcessLabel } from '../lib/geo'
import { useMine } from '../composables/useMine'
import { hasPermission } from '../stores/session'

/**
 * 特高品位处理（PG-25 / F-B10 / ALG-07）。
 *
 * 关键交互：**先预演、再应用**。预演给出 g_base / g_cap 与前后统计对照，
 * 用户确认后才落新版本——直接应用会让"上限设太低"把整批数据做废。
 */

const { mineId, error: mineError, ensureMine } = useMine()

const datasets = ref<DatasetView[]>([])
const datasetId = ref(0)
const schemes = ref<TopgradeSchemeView[]>([])
const pageError = ref<PresentedError | null>(null)
const loading = ref(false)

const canRun = computed(() => hasPermission('geo:topgrade:run'))

// 建方案
const createOpen = ref(false)
const form = ref({
  code: '',
  name: '',
  elementCode: 'Au',
  method: 'multiple',
  multiple: 6,
  percentile: 95,
  thresholdValue: 20,
  processMode: 'truncate',
})
const creating = ref(false)

// 预演结果
const preview = ref<TopgradePreviewResult | null>(null)
const previewScheme = ref<TopgradeSchemeView | null>(null)
const previewing = ref(false)
const applying = ref(false)
const applied = ref<TopgradeApplyResult | null>(null)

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
    const { items } = await listTopgradeSchemesApi(mineId.value, datasetId.value)
    schemes.value = items
  } catch (e) {
    pageError.value = presentError(e, '方案加载失败')
  } finally {
    loading.value = false
  }
}

function changeDataset() {
  preview.value = null
  applied.value = null
  loadSchemes()
}

async function confirmCreate() {
  if (!mineId.value || !datasetId.value) return
  if (!form.value.code.trim() || !form.value.name.trim()) {
    toast({ title: '请填写方案编码与名称', variant: 'error' })
    return
  }
  creating.value = true
  try {
    const payload: TopgradeSchemeCreatePayload = {
      datasetId: datasetId.value,
      code: form.value.code.trim(),
      name: form.value.name.trim(),
      elementCode: form.value.elementCode.trim(),
      method: form.value.method,
      processMode: form.value.processMode,
    }
    if (form.value.method === 'multiple') payload.multiple = Number(form.value.multiple)
    if (form.value.method === 'percentile') payload.percentile = Number(form.value.percentile)
    if (form.value.method === 'fixed') payload.thresholdValue = Number(form.value.thresholdValue)
    await createTopgradeSchemeApi(mineId.value, payload)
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

async function doPreview(s: TopgradeSchemeView) {
  if (!mineId.value) return
  previewing.value = true
  preview.value = null
  applied.value = null
  previewScheme.value = s
  try {
    preview.value = await previewTopgradeApi(mineId.value, s.id)
  } catch (e) {
    pageError.value = presentError(e, '预演失败')
  } finally {
    previewing.value = false
  }
}

async function doApply() {
  if (!mineId.value || !previewScheme.value) return
  applying.value = true
  try {
    applied.value = await applyTopgradeApi(mineId.value, previewScheme.value.id)
    toast({
      title: '处理已应用',
      description: `影响 ${applied.value.affectedCount} 个样品，已生成新版本 v${applied.value.versionId}`,
      variant: 'success',
    })
    await loadSchemes()
  } catch (e) {
    toast({ title: '应用失败', description: toastText(e, '应用失败'), variant: 'error' })
  } finally {
    applying.value = false
  }
}

const affectedItems = computed(() =>
  (preview.value?.items ?? []).filter((i) => i.topgradeMode !== null),
)
</script>

<template>
  <PageSection class="flex min-h-0 flex-col overflow-hidden lg:h-full"
    title="特高品位处理"
    description="按倍数/分位数识别特高品位，用 cap、separate、exclude 三种口径处理。先预演看前后对照，确认后再应用。"
    bare
  >
    <template #icon>
      <SlidersHorizontal class="h-5 w-5 text-primary" />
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
        title="还没有特高品位方案"
        :description="canRun ? '点右上角「新建方案」，一般先用均值倍数法 × 6 预演看看。' : '当前账号没有处理权限，请联系管理员。'"
      />

      <Table v-else>
        <TableHeader>
          <TableRow>
            <TableHead class="w-24">编码</TableHead>
            <TableHead>名称</TableHead>
            <TableHead class="w-20">元素</TableHead>
            <TableHead class="w-28">识别方法</TableHead>
            <TableHead class="w-48">处理手法</TableHead>
            <TableHead class="w-28">上限阈值</TableHead>
            <TableHead class="w-24">已影响</TableHead>
            <TableHead class="w-32">操作</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="s in schemes" :key="s.id">
            <TableCell class="font-mono text-xs">{{ s.code }}</TableCell>
            <TableCell class="text-sm">{{ s.name }}</TableCell>
            <TableCell class="text-xs">{{ s.elementCode }}</TableCell>
            <TableCell class="text-xs">{{ topgradeMethodLabel(s.method) }}</TableCell>
            <TableCell class="text-xs">{{ topgradeProcessLabel(s.processMode) }}</TableCell>
            <TableCell class="tabular-nums text-xs">
              {{ s.thresholdValue > 0 ? s.thresholdValue.toFixed(4) : '—' }}
            </TableCell>
            <TableCell class="tabular-nums text-xs">{{ s.affectedCount }} 个</TableCell>
            <TableCell>
              <Button
                v-if="canRun"
                size="sm"
                variant="outline"
                class="h-7 px-2 text-xs"
                :disabled="previewing"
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
          <CheckCircle2 class="h-4 w-4 text-primary" />
          <span class="text-sm font-medium">
            预演结果：{{ previewScheme?.name }}（未写入数据库）
          </span>
        </div>

        <div class="mt-3 grid grid-cols-4 gap-3">
          <div class="rounded-md bg-muted p-2 text-center">
            <div class="text-xs text-muted-foreground">基准均值 g_base</div>
            <div class="text-base font-semibold tabular-nums">{{ preview.gBase.toFixed(4) }}</div>
          </div>
          <div class="rounded-md bg-muted p-2 text-center">
            <div class="text-xs text-muted-foreground">上限 g_cap</div>
            <div class="text-base font-semibold tabular-nums text-primary">{{ preview.gCap.toFixed(4) }}</div>
          </div>
          <div class="rounded-md bg-muted p-2 text-center">
            <div class="text-xs text-muted-foreground">受影响样品</div>
            <div class="text-base font-semibold tabular-nums">
              {{ preview.affectedCount }} / {{ preview.totalCount }}
            </div>
          </div>
          <div class="rounded-md bg-muted p-2 text-center">
            <div class="text-xs text-muted-foreground">受影响比例</div>
            <div class="text-base font-semibold tabular-nums"
                 :class="preview.affectedCount / Math.max(preview.totalCount, 1) > 0.1 ? 'text-destructive' : ''">
              {{ ((preview.affectedCount / Math.max(preview.totalCount, 1)) * 100).toFixed(1) }}%
            </div>
          </div>
        </div>

        <!-- 前后对照（审计必看两列） -->
        <Table class="mt-4">
          <TableHeader>
            <TableRow>
              <TableHead>统计量</TableHead>
              <TableHead class="w-32 text-right">处理前</TableHead>
              <TableHead class="w-32 text-right">处理后</TableHead>
              <TableHead class="w-32 text-right">变化</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow>
              <TableCell class="text-xs">加权均值</TableCell>
              <TableCell class="text-right tabular-nums text-xs">{{ preview.beforeStats.mean.toFixed(4) }}</TableCell>
              <TableCell class="text-right tabular-nums text-xs">{{ preview.afterStats.mean.toFixed(4) }}</TableCell>
              <TableCell class="text-right tabular-nums text-xs text-primary">
                {{ (((preview.afterStats.mean - preview.beforeStats.mean) / Math.max(preview.beforeStats.mean, 1e-9)) * 100).toFixed(1) }}%
              </TableCell>
            </TableRow>
            <TableRow>
              <TableCell class="text-xs">最大品位</TableCell>
              <TableCell class="text-right tabular-nums text-xs">{{ preview.beforeStats.max.toFixed(4) }}</TableCell>
              <TableCell class="text-right tabular-nums text-xs">{{ preview.afterStats.max.toFixed(4) }}</TableCell>
              <TableCell class="text-right text-xs text-muted-foreground">—</TableCell>
            </TableRow>
            <TableRow>
              <TableCell class="text-xs">参与平均样品数</TableCell>
              <TableCell class="text-right tabular-nums text-xs">{{ preview.beforeStats.count }}</TableCell>
              <TableCell class="text-right tabular-nums text-xs">{{ preview.afterStats.count }}</TableCell>
              <TableCell class="text-right tabular-nums text-xs">
                {{ preview.afterStats.count - preview.beforeStats.count }}
              </TableCell>
            </TableRow>
            <TableRow>
              <TableCell class="text-xs">金属量 Σ(L·g)</TableCell>
              <TableCell class="text-right tabular-nums text-xs">{{ preview.beforeStats.metal.toFixed(4) }}</TableCell>
              <TableCell class="text-right tabular-nums text-xs">{{ preview.afterStats.metal.toFixed(4) }}</TableCell>
              <TableCell class="text-right tabular-nums text-xs">
                {{ (((preview.afterStats.metal - preview.beforeStats.metal) / Math.max(preview.beforeStats.metal, 1e-9)) * 100).toFixed(1) }}%
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>

        <div v-if="affectedItems.length" class="mt-4">
          <p class="text-xs font-medium text-muted-foreground">
            受影响样品（前 {{ Math.min(affectedItems.length, 20) }} 条）
          </p>
          <Table class="mt-2">
            <TableHeader>
              <TableRow>
                <TableHead class="w-24">品位行 ID</TableHead>
                <TableHead class="w-28 text-right">原始值</TableHead>
                <TableHead class="w-28 text-right">处理后值</TableHead>
                <TableHead class="w-40">口径</TableHead>
                <TableHead>说明</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="it in affectedItems.slice(0, 20)" :key="it.sampleId">
                <TableCell class="font-mono text-xs">{{ it.sampleId }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ it.gradeRaw?.toFixed(4) ?? '—' }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ it.gradeValue?.toFixed(4) ?? '—' }}</TableCell>
                <TableCell>
                  <Badge v-if="it.topgradeMode" variant="outline" class="text-[10px]">
                    {{ topgradeModeLabel(it.topgradeMode) }}
                  </Badge>
                  <span v-else class="text-xs text-muted-foreground">—</span>
                </TableCell>
                <TableCell class="font-mono text-[11px] text-muted-foreground">{{ it.processNote }}</TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>

        <div class="mt-4 flex items-center justify-end gap-2">
          <p class="mr-auto text-xs text-muted-foreground">
            应用后会生成新的数据集版本，原值保留在 grade_raw 可随时回溯。
          </p>
          <Button v-if="canRun" size="sm" :disabled="applying" @click="doApply">
            {{ applying ? '应用中…' : '确认应用' }}
          </Button>
        </div>
      </div>

      <!-- 应用结果 -->
      <div v-if="applied" class="rounded-lg border border-primary/40 bg-primary/5 px-3 py-2 text-sm">
        <p class="font-medium text-primary">已应用到新版本</p>
        <p class="mt-1 text-xs text-muted-foreground">
          影响 {{ applied.affectedCount }} 个样品，上限 g_cap = {{ applied.gCap.toFixed(4) }}，
          新版本 ID = {{ applied.versionId }}。下一步建议重跑组合样（ALG-07 C4：特高品位必须早于组合）。
        </p>
      </div>
    </div>

    <!-- 建方案 -->
    <DialogRoot v-model:open="createOpen">
      <DialogContent class="max-w-md">
        <DialogTitle>新建特高品位方案</DialogTitle>
        <DialogDescription>
          一个元素一个方案。首次建议用均值倍数法 × 6 预演，看受影响比例是否在 10% 以内。
        </DialogDescription>
        <div class="mt-3 space-y-2">
          <label class="block text-sm">
            <span class="text-muted-foreground">方案编码</span>
            <Input v-model="form.code" class="mt-1" maxlength="32" placeholder="TOP-Au-01" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">方案名称</span>
            <Input v-model="form.name" class="mt-1" maxlength="128" placeholder="Au 特高品位（6 倍截断）" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">目标元素</span>
            <Input v-model="form.elementCode" class="mt-1" maxlength="16" placeholder="Au" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">识别方法</span>
            <select v-model="form.method" class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm">
              <option value="multiple">均值倍数法（推荐）</option>
              <option value="percentile">分位数法</option>
              <option value="fixed">固定阈值法</option>
            </select>
          </label>
          <label v-if="form.method === 'multiple'" class="block text-sm">
            <span class="text-muted-foreground">均值倍数（2~20，典型 4~8）</span>
            <Input v-model.number="form.multiple" type="number" step="0.5" class="mt-1" />
          </label>
          <label v-if="form.method === 'percentile'" class="block text-sm">
            <span class="text-muted-foreground">分位数（90~99.9，默认 95）</span>
            <Input v-model.number="form.percentile" type="number" step="0.5" class="mt-1" />
          </label>
          <label v-if="form.method === 'fixed'" class="block text-sm">
            <span class="text-muted-foreground">固定阈值</span>
            <Input v-model.number="form.thresholdValue" type="number" step="0.1" class="mt-1" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">处理手法</span>
            <select v-model="form.processMode" class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm">
              <option value="truncate">截断到上限（cap，最常用）</option>
              <option value="separate">单独处理不计平均（separate）</option>
              <option value="exclude">整条剔除（exclude，仅用于数据可疑）</option>
              <option value="replace_neighbor">邻近样品替代（cap）</option>
              <option value="distance_weighted">距离反比折算（cap）</option>
              <option value="none">不处理（只统计）</option>
            </select>
          </label>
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
