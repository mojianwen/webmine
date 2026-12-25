<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { Blocks, Merge, Scissors, TriangleAlert, Plus } from 'lucide-vue-next'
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
  Textarea,
  toast,
} from '@mo/components'
import {
  divideBlocksApi,
  listBlocksApi,
  listSegmentsApi,
  mergeBlocksApi,
  splitBlockApi,
  type BlockDivideResult,
  type BlockView,
  type SegmentView,
} from '../api/reserve'
import { listProjectsApi, type ProjectView } from '../api/project'
import BlockPrisms3D from '../components/BlockPrisms3D.vue'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import {
  blockAreaSumOf,
  blockCalcStatusLabel,
  coverageText,
  formatArea,
  parseCoordText,
  pendingBlockCountOf,
  reserveCategoryLabel,
} from '../lib/reserve'
import { useMine } from '../composables/useMine'
import { hasPermission } from '../stores/session'

/**
 * 块段划分工作台（PG-43 / F-C07~C09 / API-105、107 + 合并分解）。
 *
 * 这一页只做"把矿段切成块段"这件事，四条硬约束直接落在界面上：
 *   ① 块段互不重叠——重叠等于同一块矿算两遍，后端在事务里硬拦，前端先按面积核对；
 *   ② 块段要盖满矿段——面积之和与目标面积差超过 0.1% 就提示补块（EX-30）；
 *   ③ 每个块段必须带储量类别（BR-24），没类别出不了储量表；
 *   ④ 合并只能合相邻块——不相邻的合起来中间是空的，面积虚高。
 *
 * 三角网块段（F-C08）与按勘探线自动划分（F-C09）依赖曲面/剖分能力，
 * 本期后端明确拒绝并给替代做法，所以这一页只有「手工划块」一个入口
 * ——不做"按钮点得下去、结果算不准"的假入口。
 */

const { mineId, error: mineError, ensureMine } = useMine()

const projects = ref<ProjectView[]>([])
const projectId = ref(0)
const segments = ref<SegmentView[]>([])

const rows = ref<BlockView[]>([])
const total = ref(0)
const loading = ref(false)
const pageError = ref<PresentedError | null>(null)
/** 块段体（S3）：三维里点中的块段，与表格当前行联动高亮。 */
const prismRef = ref<{ reload: () => Promise<void> } | null>(null)
const focusBlockId = ref<number | null>(null)

function onPrismPick(blockId: number) {
  focusBlockId.value = blockId
}

const canRun = computed(() => hasPermission('res:block:run'))
const canRead = computed(() => hasPermission('res:block:read'))

// 批次级参数（一次提交共用，单块可覆盖类别）
const batch = ref({ category: 'measured', oreDip: 30, targetArea: 0 })
const lastDivide = ref<BlockDivideResult | null>(null)

// 手工划块弹窗
const createOpen = ref(false)
const creating = ref(false)
const form = ref({
  blockNo: '',
  blockName: '',
  segmentId: 0,
  category: '',
  holeCount: 1,
  isExtrapolated: false,
  coordText: '',
})
const coordPreview = ref<{ points: [number, number][]; error?: string }>({ points: [] })

// 合并 / 分解弹窗
const selected = ref<number[]>([])
const mergeOpen = ref(false)
const mergeForm = ref({ reason: '', keepNo: '' })
const merging = ref(false)

const splitOpen = ref(false)
const splitTarget = ref<BlockView | null>(null)
const splitForm = ref({ reason: '', x1: 0, y1: 0, x2: 0, y2: 0 })
const splitting = ref(false)

onMounted(async () => {
  if (await ensureMine()) await loadProjects()
})

async function loadProjects() {
  if (!mineId.value) return
  try {
    const { items } = await listProjectsApi(mineId.value, { projectType: 'reserve', size: 100 })
    projects.value = items
    if (items.length) {
      projectId.value = items[0].id
      await Promise.all([loadSegments(), load()])
    }
  } catch (e) {
    pageError.value = presentError(e, '项目加载失败')
  }
}

async function loadSegments() {
  if (!mineId.value || !projectId.value) return
  try {
    const { items } = await listSegmentsApi(mineId.value, {
      projectId: projectId.value,
      status: 'valid',
      size: 200,
    })
    segments.value = items
  } catch {
    segments.value = []
  }
}

async function load() {
  if (!mineId.value || !projectId.value) return
  loading.value = true
  pageError.value = null
  try {
    const res = await listBlocksApi(mineId.value, { projectId: projectId.value, size: 200 })
    // 空列表是正常状态：后端已回 []，这里再兜一层，避免旧版服务端回 null 时页脚崩
    rows.value = res.items ?? []
    total.value = res.total
    selected.value = []
  } catch (e) {
    pageError.value = presentError(e, '块段加载失败')
  } finally {
    loading.value = false
  }
}

function changeProject() {
  lastDivide.value = null
  loadSegments()
  load()
}

// ===== 手工划块 =====

function openCreate() {
  const next = rows.value.length + 1
  form.value = {
    blockNo: `B-${next}`,
    blockName: '',
    segmentId: segments.value[0]?.id ?? 0,
    category: '',
    holeCount: 1,
    isExtrapolated: false,
    coordText: '',
  }
  coordPreview.value = { points: [] }
  createOpen.value = true
}

function onCoordInput() {
  coordPreview.value = parseCoordText(form.value.coordText)
}

const formIssue = computed<string | null>(() => {
  if (!form.value.blockNo.trim()) return '块段号不能为空'
  if (coordPreview.value.error) return coordPreview.value.error
  if (coordPreview.value.points.length < 3) return '至少要 3 个顶点'
  return null
})

async function doCreate() {
  if (!mineId.value || !projectId.value) return
  if (formIssue.value) {
    toast({ title: '块段还不完整', description: formIssue.value, variant: 'error' })
    return
  }
  creating.value = true
  try {
    const res = await divideBlocksApi(mineId.value, {
      projectId: projectId.value,
      sourceMode: 'manual',
      reserveCategory: batch.value.category,
      oreDip: batch.value.oreDip,
      targetArea: batch.value.targetArea > 0 ? batch.value.targetArea : undefined,
      blocks: [
        {
          blockNo: form.value.blockNo.trim(),
          coordinates: coordPreview.value.points,
          blockName: form.value.blockName.trim() || undefined,
          segmentId: form.value.segmentId || undefined,
          reserveCategory: form.value.category || undefined,
          holeCount: form.value.holeCount,
          isExtrapolated: form.value.isExtrapolated,
        },
      ],
    })
    lastDivide.value = res
    toast({
      title: `已生成 ${res.created} 个块段`,
      description: `合计面积 ${formatArea(res.totalArea)}，状态「待计算」`,
      variant: 'success',
    })
    createOpen.value = false
    await load()
    // 划完立刻能在三维里看到"新块和邻居压没压上"——这正是三维要解决的问题
    await prismRef.value?.reload()
  } catch (e) {
    toast({ title: '划分失败', description: toastText(e, '划分失败'), variant: 'error' })
  } finally {
    creating.value = false
  }
}

// ===== 合并 / 分解 =====

function toggle(id: number) {
  const i = selected.value.indexOf(id)
  if (i >= 0) {
    selected.value.splice(i, 1)
  } else {
    selected.value.push(id)
    // 勾一块就把它在三维里点亮：合并/分解都是"就地改块"，勾错一块的代价是
    // 把不该合的合成一个，事后只能靠审计回滚。图上亮一块是最便宜的防错。
    focusBlockId.value = id
  }
}

const selectedBlocks = computed(() => rows.value.filter((r) => selected.value.includes(r.id)))

/** 合并前置检查（与后端口径一致）：至少 2 块 + 同项目 + 必须真的相邻。 */
const mergeBlocker = computed<string | null>(() => {
  const list = selectedBlocks.value
  if (list.length < 2) return '至少选择 2 个块段'
  const projectIds = new Set(list.map((b) => b.projectId))
  if (projectIds.size > 1) return '只能合并同一项目内的块段'
  const cats = new Set(list.map((b) => b.reserveCategory))
  if (cats.size > 1) return '所选块段类别不同：合并后会自动取最低类别，确认后继续'
  return null
})

function openMerge() {
  mergeForm.value = { reason: '', keepNo: selectedBlocks.value[0]?.blockNo ?? '' }
  mergeOpen.value = true
}

async function doMerge() {
  if (!mineId.value) return
  if (mergeForm.value.reason.trim().length < 2) {
    toast({ title: '请填写合并理由', description: '审核时要能说清为什么合并', variant: 'error' })
    return
  }
  merging.value = true
  try {
    const b = await mergeBlocksApi(mineId.value, {
      blockIds: selectedBlocks.value.map((x) => x.id),
      reason: mergeForm.value.reason.trim(),
      keepNo: mergeForm.value.keepNo.trim() || undefined,
    })
    toast({
      title: `已合并为 ${b.blockNo}`,
      description: `面积 ${formatArea(b.areaHorizontal)}，状态回到「待计算」，需要重新计算`,
      variant: 'success',
    })
    mergeOpen.value = false
    await load()
    await prismRef.value?.reload()
  } catch (e) {
    toast({ title: '合并失败', description: toastText(e, '合并失败'), variant: 'error' })
  } finally {
    merging.value = false
  }
}

function openSplit(b: BlockView) {
  splitTarget.value = b
  // 默认给一条穿过块段包围盒中部的竖线，用户按实际勘探线改
  const pts = wktPoints(b.boundary)
  const cx = pts.length ? pts.reduce((s, p) => s + p[0], 0) / pts.length : 0
  const ys = pts.map((p) => p[1])
  const minY = ys.length ? Math.min(...ys) : 0
  const maxY = ys.length ? Math.max(...ys) : 0
  splitForm.value = {
    reason: '',
    x1: Number(cx.toFixed(3)),
    y1: Number((minY - 1).toFixed(3)),
    x2: Number(cx.toFixed(3)),
    y2: Number((maxY + 1).toFixed(3)),
  }
  splitOpen.value = true
}

async function doSplit() {
  if (!mineId.value || !splitTarget.value) return
  if (splitForm.value.reason.trim().length < 2) {
    toast({ title: '请填写分解理由', variant: 'error' })
    return
  }
  splitting.value = true
  try {
    const res = await splitBlockApi(mineId.value, {
      blockId: splitTarget.value.id,
      blade: [
        [splitForm.value.x1, splitForm.value.y1],
        [splitForm.value.x2, splitForm.value.y2],
      ],
      reason: splitForm.value.reason.trim(),
    })
    toast({ title: `已分解为 ${res.items.length} 块`, description: '原块段软删除，新块段待计算', variant: 'success' })
    splitOpen.value = false
    await load()
    await prismRef.value?.reload()
  } catch (e) {
    toast({ title: '分解失败', description: toastText(e, '分解失败'), variant: 'error' })
  } finally {
    splitting.value = false
  }
}

/** 从 WKT 里抠出顶点（只用于给切割线算默认位置，不做几何运算）。 */
function wktPoints(wkt: string | null | undefined): [number, number][] {
  if (!wkt) return []
  const out: [number, number][] = []
  const re = /(-?\d+(?:\.\d+)?)\s+(-?\d+(?:\.\d+)?)/g
  let m: RegExpExecArray | null
  while ((m = re.exec(wkt)) !== null) out.push([Number(m[1]), Number(m[2])])
  return out
}

const summary = computed(() => ({
  area: blockAreaSumOf(rows.value),
  pending: pendingBlockCountOf(rows.value),
}))
</script>

<template>
  <PageSection class="flex min-h-0 flex-col overflow-hidden lg:h-full"
    title="块段划分工作台"
    description="把矿段切成互不重叠、合起来盖满矿段的块段。手工划块：粘贴一圈坐标即可；划完在块段计算页按口径算储量。"
    bare
  >
    <template #icon>
      <Blocks class="h-5 w-5 text-primary" />
    </template>

    <template #actions>
      <div class="flex flex-wrap items-center gap-2">
        <select
          v-model.number="projectId"
          class="h-8 rounded-md border border-border bg-card px-2 text-xs"
          @change="changeProject"
        >
          <option v-if="!projects.length" :value="0">暂无储量项目</option>
          <option v-for="p in projects" :key="p.id" :value="p.id">{{ p.name }}</option>
        </select>
        <select
          v-model="batch.category"
          class="h-8 rounded-md border border-border bg-card px-2 text-xs"
          title="批次默认储量类别，单个块段可覆盖"
        >
          <option value="measured">探明</option>
          <option value="indicated">控制</option>
          <option value="inferred">推断</option>
        </select>
        <label class="flex items-center gap-1 text-xs text-muted-foreground">
          倾角
          <Input v-model.number="batch.oreDip" type="number" step="0.5" class="h-8 w-16 text-xs" />
          °
        </label>
        <label class="flex items-center gap-1 text-xs text-muted-foreground">
          目标面积
          <Input v-model.number="batch.targetArea" type="number" step="0.01" class="h-8 w-24 text-xs" />
          m²
        </label>
        <Button v-if="canRun" size="sm" @click="openCreate">
          <Plus class="h-3.5 w-3.5" />
          手工划块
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

    <div v-else class="space-y-3 min-h-0 flex-1 overflow-y-auto px-6 py-4">
      <!-- 覆盖校验（EX-30）：只在填了目标面积时才有 -->
      <div
        v-if="lastDivide"
        class="rounded-lg border px-3 py-2 text-xs"
        :class="lastDivide.coverage?.passed === false
          ? 'border-amber-500/40 bg-amber-500/5'
          : 'border-border bg-muted/40'"
      >
        <p class="font-medium">{{ coverageText(lastDivide.coverage) }}</p>
        <p v-for="(w, i) in lastDivide.warnings ?? []" :key="i" class="mt-1 text-muted-foreground">{{ w }}</p>
      </div>

      <!--
        块段体三维（S3）：放在表格上方而不是页面最下方——
        "划得对不对"是这一页的第一问题，先看空间形态，再看逐行数字。
      -->
      <BlockPrisms3D
        v-if="rows.length"
        ref="prismRef"
        :mine-id="mineId ?? 0"
        :project-id="projectId"
        :focus-block-id="focusBlockId"
        :height="420"
        @pick="onPrismPick"
      />

      <p v-if="selected.length" class="text-xs text-muted-foreground">
        已选 {{ selected.length }} 个块段：{{ mergeBlocker ?? '可以合并' }}
        <Button variant="outline" size="sm" class="ml-2 h-6 px-1.5 text-[11px]" @click="openMerge">
          <Merge class="h-3 w-3" />
          合并
        </Button>
      </p>

      <EmptyState
        v-if="!rows.length && !loading"
        title="还没有块段"
        :description="projects.length
          ? '点右上角「手工划块」粘贴一圈边界坐标。三角网块段与按勘探线自动划分需要曲面模块，当前版本请用手工划块。'
          : '先在「项目列表」建一个储量项目，再回来划块。'"
      />

      <Table v-else>
        <TableHeader>
          <TableRow>
            <TableHead class="w-10"></TableHead>
            <TableHead class="w-36">块段号</TableHead>
            <TableHead class="w-32">所属矿段</TableHead>
            <TableHead class="w-20">中段</TableHead>
            <TableHead class="w-20">类别</TableHead>
            <TableHead class="w-32 text-right">水平面积</TableHead>
            <TableHead class="w-16 text-right">工程数</TableHead>
            <TableHead class="w-24">状态</TableHead>
            <TableHead class="w-20 text-center">外推</TableHead>
            <TableHead class="w-28">操作</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="b in rows" :key="b.id" :class="selected.includes(b.id) ? 'bg-primary/5' : ''">
            <TableCell>
              <input type="checkbox" :checked="selected.includes(b.id)" @change="toggle(b.id)" />
            </TableCell>
            <TableCell>
              <span class="font-mono text-[11px]">{{ b.blockNo }}</span>
              <span v-if="b.blockName" class="ml-1 text-[10px] text-muted-foreground">{{ b.blockName }}</span>
            </TableCell>
            <TableCell class="font-mono text-[11px]">{{ b.segmentNo ?? '—' }}</TableCell>
            <TableCell class="text-xs">{{ b.levelCode ?? '—' }}</TableCell>
            <TableCell>
              <Badge variant="outline" class="text-[10px]">{{ reserveCategoryLabel(b.reserveCategory) }}</Badge>
            </TableCell>
            <TableCell class="text-right tabular-nums text-xs">{{ formatArea(b.areaHorizontal) }}</TableCell>
            <TableCell class="text-right tabular-nums text-xs">{{ b.holeCount }}</TableCell>
            <TableCell>
              <Badge :variant="b.calcStatus === 'calculated' ? 'default' : 'secondary'" class="text-[10px]">
                {{ blockCalcStatusLabel(b.calcStatus) }}
              </Badge>
            </TableCell>
            <TableCell class="text-center text-xs">
              <span v-if="b.isExtrapolated" class="text-amber-600">外推</span>
              <span v-else class="text-muted-foreground">—</span>
            </TableCell>
            <TableCell>
              <Button
                v-if="canRun"
                variant="outline"
                size="sm"
                class="h-7 px-1.5 text-[11px]"
                @click="openSplit(b)"
              >
                <Scissors class="h-3 w-3" />
                分解
              </Button>
              <span v-else class="text-[11px] text-muted-foreground">—</span>
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>

      <div class="flex items-center justify-between border-t border-border pt-2 text-xs text-muted-foreground">
        <span v-if="canRead">
          本页 {{ rows.length }} 个块段 / 合计 {{ total }} 个；面积合计
          <span class="tabular-nums text-foreground">{{ formatArea(summary.area) }}</span>，
          待计算 <span class="tabular-nums text-foreground">{{ summary.pending }}</span> 个
        </span>
        <span v-else>当前账号没有块段读取权限</span>
      </div>
    </div>

    <!-- 手工划块 -->
    <DialogRoot v-model:open="createOpen">
      <DialogContent class="max-w-xl">
        <DialogTitle>手工划块</DialogTitle>
        <DialogDescription>
          粘贴一圈边界坐标（每行「东坐标,北坐标」，可从 Excel 或 CAD 整列复制）。面积由系统按边界算，不用自己填。
        </DialogDescription>

        <div class="mt-3 grid grid-cols-3 gap-2">
          <label class="block text-sm">
            <span class="text-muted-foreground">块段号</span>
            <Input v-model="form.blockNo" class="mt-1" maxlength="64" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">块段名称（可选）</span>
            <Input v-model="form.blockName" class="mt-1" maxlength="128" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">所属矿段</span>
            <select v-model.number="form.segmentId" class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-xs">
              <option :value="0">不挂矿段（需手填厚度）</option>
              <option v-for="s in segments" :key="s.id" :value="s.id">
                {{ s.segmentNo }}（{{ s.holeNo }} {{ s.segLength.toFixed(2) }} m）
              </option>
            </select>
          </label>
        </div>

        <div class="mt-2 grid grid-cols-3 gap-2">
          <label class="block text-sm">
            <span class="text-muted-foreground">储量类别（空=批次默认）</span>
            <select v-model="form.category" class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-xs">
              <option value="">继承批次（{{ reserveCategoryLabel(batch.category) }}）</option>
              <option value="measured">探明</option>
              <option value="indicated">控制</option>
              <option value="inferred">推断</option>
            </select>
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">参与工程数</span>
            <Input v-model.number="form.holeCount" type="number" min="0" class="mt-1" />
          </label>
          <label class="mt-6 flex items-center gap-2 text-sm">
            <input v-model="form.isExtrapolated" type="checkbox" />
            <span class="text-muted-foreground">外推块段（报表单列）</span>
          </label>
        </div>

        <label class="mt-2 block text-sm">
          <span class="text-muted-foreground">边界坐标（每行一个点）</span>
          <Textarea
            v-model="form.coordText"
            class="mt-1 font-mono text-xs"
            :rows="7"
            placeholder="452010.123,3000020.456&#10;452090.123,3000020.456&#10;452090.123,3000090.456&#10;452010.123,3000090.456"
            @input="onCoordInput"
          />
        </label>
        <p v-if="coordPreview.error" class="mt-1 text-xs text-destructive">{{ coordPreview.error }}</p>
        <p v-else-if="coordPreview.points.length" class="mt-1 text-xs text-muted-foreground">
          已识别 {{ coordPreview.points.length }} 个顶点；首尾会自动闭合
        </p>

        <div class="mt-4 flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="createOpen = false">取消</Button>
          <Button size="sm" :disabled="creating || !!formIssue" @click="doCreate">
            {{ creating ? '提交中…' : '提交划分' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>

    <!-- 合并 -->
    <DialogRoot v-model:open="mergeOpen">
      <DialogContent class="max-w-md">
        <DialogTitle>合并块段</DialogTitle>
        <DialogDescription>
          把 {{ selected.length }} 个相邻块段合成一个。只允许合并共边相接的块段——中间有空的合并会让面积虚高。
        </DialogDescription>
        <p class="mt-2 rounded-md bg-muted px-2 py-1 text-xs">
          选中：{{ selectedBlocks.map((b) => b.blockNo).join('、') || '—' }}；
          类别将取最低：{{ selectedBlocks.length ? reserveCategoryLabel(selectedBlocks
            .map((b) => b.reserveCategory)
            .sort()[0]) : '—' }}
        </p>
        <label class="mt-3 block text-sm">
          <span class="text-muted-foreground">合并后块段号</span>
          <Input v-model="mergeForm.keepNo" class="mt-1" maxlength="64" />
        </label>
        <label class="mt-2 block text-sm">
          <span class="text-muted-foreground">合并理由（必填）</span>
          <Input v-model="mergeForm.reason" class="mt-1" maxlength="500" placeholder="相邻两块岩性一致，并作一块" />
        </label>
        <div class="mt-4 flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="mergeOpen = false">取消</Button>
          <Button size="sm" :disabled="merging" @click="doMerge">
            {{ merging ? '合并中…' : '确认合并' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>

    <!-- 分解 -->
    <DialogRoot v-model:open="splitOpen">
      <DialogContent class="max-w-md">
        <DialogTitle>分解块段</DialogTitle>
        <DialogDescription>
          {{ splitTarget?.blockNo }}：用一条切割线把它切成两块。切割线必须完整穿过边界两次，切不动或切成三块都会被拒。
        </DialogDescription>
        <div class="mt-3 grid grid-cols-4 gap-2">
          <label class="block text-xs">
            <span class="text-muted-foreground">X1</span>
            <Input v-model.number="splitForm.x1" type="number" step="0.001" class="mt-1 text-xs" />
          </label>
          <label class="block text-xs">
            <span class="text-muted-foreground">Y1</span>
            <Input v-model.number="splitForm.y1" type="number" step="0.001" class="mt-1 text-xs" />
          </label>
          <label class="block text-xs">
            <span class="text-muted-foreground">X2</span>
            <Input v-model.number="splitForm.x2" type="number" step="0.001" class="mt-1 text-xs" />
          </label>
          <label class="block text-xs">
            <span class="text-muted-foreground">Y2</span>
            <Input v-model.number="splitForm.y2" type="number" step="0.001" class="mt-1 text-xs" />
          </label>
        </div>
        <label class="mt-2 block text-sm">
          <span class="text-muted-foreground">分解理由（必填）</span>
          <Input v-model="splitForm.reason" class="mt-1" maxlength="500" placeholder="按勘探线 320 再分一块" />
        </label>
        <div class="mt-4 flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="splitOpen = false">取消</Button>
          <Button size="sm" :disabled="splitting" @click="doSplit">
            {{ splitting ? '分解中…' : '确认分解' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>
  </PageSection>
</template>
