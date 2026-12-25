<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { Layers, TriangleAlert, Merge, Scissors, PencilLine, FileText } from 'lucide-vue-next'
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
  getSegmentApi,
  listCutoffSchemesApi,
  listSegmentsApi,
  mergeSegmentsApi,
  patchSegmentApi,
  splitSegmentApi,
  type CutoffSchemeView,
  type SegmentDetail,
  type SegmentView,
} from '../api/reserve'
import { listProjectsApi, type ProjectView } from '../api/project'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import {
  delineateModeLabel,
  formatDepth,
  formatGrade,
  formatRange,
  manualCountOf,
  midDepth,
  reasonKindLabel,
  reserveCategoryLabel,
  segmentStatusLabel,
  totalLengthOf,
  wasteRatio,
} from '../lib/reserve'
import { useMine } from '../composables/useMine'
import { hasPermission } from '../stores/session'

/**
 * 矿段列表（PG-42 / F-C06 / API-101~104）。
 *
 * 这里是矿段的"修订场所"：审核专家看理由链、发现某段切错了就拆分/合并/改边界。
 * 三条硬规则在界面上直接体现：
 *   ① 手工操作一律要填理由（DB 有 ck_segment_manual_reason 兜底）；
 *   ② 只有 valid 状态能改（superseded 是历史，改它等于篡改历史）；
 *   ③ 改边界会撞排他约束（同方案同孔不重叠），撞了要能读懂 50023 该点哪里。
 */

const { mineId, error: mineError, ensureMine } = useMine()

const projects = ref<ProjectView[]>([])
const projectId = ref(0)
const schemes = ref<CutoffSchemeView[]>([])
const schemeId = ref(0)
const status = ref('valid')
const category = ref('')

const page = ref(1)
const size = ref(50)
const total = ref(0)
const rows = ref<SegmentView[]>([])
const loading = ref(false)
const pageError = ref<PresentedError | null>(null)

const selected = ref<number[]>([])
const canEdit = computed(() => hasPermission('res:segment:update'))

const detailOpen = ref(false)
const detail = ref<SegmentDetail | null>(null)
const detailLoading = ref(false)

const splitOpen = ref(false)
const splitTarget = ref<SegmentView | null>(null)
const splitForm = ref({ depth: 0, reason: '' })
const splitting = ref(false)

const patchOpen = ref(false)
const patchTarget = ref<SegmentView | null>(null)
const patchForm = ref({ depthFrom: 0, depthTo: 0, reason: '' })
const patching = ref(false)

const mergeOpen = ref(false)
const mergeForm = ref({ reason: '' })
const merging = ref(false)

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
      await Promise.all([loadSchemes(), load()])
    }
  } catch (e) {
    pageError.value = presentError(e, '项目加载失败')
  }
}

async function loadSchemes() {
  if (!mineId.value || !projectId.value) return
  try {
    const { items } = await listCutoffSchemesApi(mineId.value, projectId.value)
    schemes.value = items
  } catch {
    schemes.value = []
  }
}

async function load() {
  if (!mineId.value || !projectId.value) return
  loading.value = true
  pageError.value = null
  try {
    const res = await listSegmentsApi(mineId.value, {
      projectId: projectId.value,
      cutoffSchemeId: schemeId.value || undefined,
      reserveCategory: category.value || undefined,
      status: status.value || undefined,
      page: page.value,
      size: size.value,
    })
    // `?? []`：后端旧版本对零行结果回 items:null，直接赋给 rows 会让页脚汇总
    // 在渲染期炸掉（Cannot read properties of null）。空列表是正常状态，不是异常。
    rows.value = res.items ?? []
    total.value = res.total
    selected.value = []
  } catch (e) {
    pageError.value = presentError(e, '矿段加载失败')
  } finally {
    loading.value = false
  }
}

function changeProject() {
  schemeId.value = 0
  page.value = 1
  loadSchemes()
  load()
}

function changeFilter() {
  page.value = 1
  load()
}

// ===== 详情（理由链）=====

async function openDetail(s: SegmentView) {
  if (!mineId.value) return
  detailOpen.value = true
  detail.value = null
  detailLoading.value = true
  try {
    const d = await getSegmentApi(mineId.value, s.id)
    // 理由链为空时后端旧版本回 null，模板里 evidence.length 会崩在弹窗渲染阶段。
    detail.value = { ...d, evidence: d.evidence ?? [] }
  } catch (e) {
    toast({ title: '详情加载失败', description: toastText(e, '详情加载失败'), variant: 'error' })
    detailOpen.value = false
  } finally {
    detailLoading.value = false
  }
}

// ===== 选择（合并用）=====

function toggle(id: number) {
  const i = selected.value.indexOf(id)
  if (i >= 0) selected.value.splice(i, 1)
  else selected.value.push(id)
}

const selectedSegments = computed(() => rows.value.filter((r) => selected.value.includes(r.id)))

/** 合并前置检查：同孔、同方案、首尾相接——和后端 MergeSegments 的判定口径一致。 */
const mergeBlocker = computed<string | null>(() => {
  const list = selectedSegments.value
  if (list.length < 2) return '至少选择 2 条矿段'
  const sorted = [...list].sort((a, b) => a.depthFrom - b.depthFrom)
  const base = sorted[0]
  for (const s of sorted.slice(1)) {
    if (s.holeId !== base.holeId) return '只能合并同一钻孔的矿段'
    if (s.cutoffSchemeId !== base.cutoffSchemeId) return '只能合并同一圈矿方案的矿段'
  }
  for (let i = 1; i < sorted.length; i++) {
    if (Math.abs(sorted[i].depthFrom - sorted[i - 1].depthTo) > 1e-6) {
      return '只能合并首尾相接的矿段（中间不能有间隔）'
    }
  }
  return null
})

function openMerge() {
  mergeForm.value.reason = ''
  mergeOpen.value = true
}

async function doMerge() {
  if (!mineId.value) return
  if (mergeForm.value.reason.trim().length < 2) {
    toast({ title: '请填写合并理由', description: '审核时要能说清为什么合并', variant: 'error' })
    return
  }
  const ids = selectedSegments.value.map((s) => s.id)
  const sorted = [...selectedSegments.value].sort((a, b) => a.depthFrom - b.depthFrom)
  merging.value = true
  try {
    await mergeSegmentsApi(mineId.value, sorted[0].id, ids, mergeForm.value.reason.trim())
    toast({ title: '已合并', description: '原段置为「已被取代」，历史可追溯', variant: 'success' })
    mergeOpen.value = false
    await load()
  } catch (e) {
    toast({ title: '合并失败', description: toastText(e, '合并失败'), variant: 'error' })
  } finally {
    merging.value = false
  }
}

// ===== 拆分 =====

function openSplit(s: SegmentView) {
  splitTarget.value = s
  splitForm.value = { depth: midDepth(s.depthFrom, s.depthTo), reason: '' }
  splitOpen.value = true
}

async function doSplit() {
  if (!mineId.value || !splitTarget.value) return
  const t = splitTarget.value
  if (splitForm.value.depth <= t.depthFrom || splitForm.value.depth >= t.depthTo) {
    toast({
      title: '拆分深度不在段内',
      description: `必须落在 ${formatRange(t.depthFrom, t.depthTo)} 之间（不含端点）`,
      variant: 'error',
    })
    return
  }
  if (splitForm.value.reason.trim().length < 2) {
    toast({ title: '请填写拆分理由', variant: 'error' })
    return
  }
  splitting.value = true
  try {
    await splitSegmentApi(mineId.value, t.id, splitForm.value.depth, splitForm.value.reason.trim())
    toast({ title: '已拆分', description: '两段均标为手工段并记录理由', variant: 'success' })
    splitOpen.value = false
    await load()
  } catch (e) {
    toast({ title: '拆分失败', description: toastText(e, '拆分失败'), variant: 'error' })
  } finally {
    splitting.value = false
  }
}

// ===== 改边界 =====

function openPatch(s: SegmentView) {
  patchTarget.value = s
  patchForm.value = { depthFrom: s.depthFrom, depthTo: s.depthTo, reason: '' }
  patchOpen.value = true
}

async function doPatch() {
  if (!mineId.value || !patchTarget.value) return
  if (patchForm.value.depthTo <= patchForm.value.depthFrom) {
    toast({ title: '终止深度必须大于起始深度', variant: 'error' })
    return
  }
  if (patchForm.value.reason.trim().length < 2) {
    toast({ title: '请填写调整理由', description: '报告要标注手工处数，理由不能空', variant: 'error' })
    return
  }
  patching.value = true
  try {
    await patchSegmentApi(mineId.value, patchTarget.value.id, {
      depthFrom: patchForm.value.depthFrom,
      depthTo: patchForm.value.depthTo,
      manualReason: patchForm.value.reason.trim(),
      version: patchTarget.value.version,
    })
    toast({ title: '边界已调整', variant: 'success' })
    patchOpen.value = false
    await load()
  } catch (e) {
    toast({ title: '调整失败', description: toastText(e, '调整失败'), variant: 'error' })
  } finally {
    patching.value = false
  }
}

// ===== 页脚汇总 =====

const summary = computed(() => ({
  length: totalLengthOf(rows.value),
  manual: manualCountOf(rows.value),
}))
</script>

<template>
  <PageSection class="flex min-h-0 flex-col overflow-hidden lg:h-full"
    title="矿段列表"
    description="按方案与孔查看圈出的矿段，逐段核对理由链；切错的地方可以拆分、合并或手工改边界——每次手工操作都会留理由。"
    bare
  >
    <template #icon>
      <Layers class="h-5 w-5 text-primary" />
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
        <select v-model.number="schemeId" class="h-8 rounded-md border border-border bg-card px-2 text-xs" @change="changeFilter">
          <option :value="0">全部方案</option>
          <option v-for="s in schemes" :key="s.id" :value="s.id">{{ s.code }}</option>
        </select>
        <select v-model="category" class="h-8 rounded-md border border-border bg-card px-2 text-xs" @change="changeFilter">
          <option value="">全部类别</option>
          <option value="measured">探明</option>
          <option value="indicated">控制</option>
          <option value="inferred">推断</option>
        </select>
        <select v-model="status" class="h-8 rounded-md border border-border bg-card px-2 text-xs" @change="changeFilter">
          <option value="valid">有效</option>
          <option value="superseded">已被取代（历史）</option>
          <option value="obsolete">已作废</option>
        </select>
        <Button v-if="canEdit" size="sm" :disabled="!!mergeBlocker" @click="openMerge">
          <Merge class="h-3.5 w-3.5" />
          合并所选（{{ selected.length }}）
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
      <p v-if="selected.length" class="text-xs text-muted-foreground">
        已选 {{ selected.length }} 条：{{ mergeBlocker ?? '可以合并' }}
      </p>

      <EmptyState
        v-if="!rows.length && !loading"
        title="没有符合条件的矿段"
        :description="status === 'valid' ? '可能是还没圈矿。请到「圈矿工作台」按指标圈一次，或换一个方案看看。' : '该状态下没有记录，切回「有效」看看。'"
      />

      <Table v-else>
        <TableHeader>
          <TableRow>
            <TableHead class="w-10"></TableHead>
            <TableHead class="w-44">矿段编号</TableHead>
            <TableHead class="w-24">钻孔</TableHead>
            <TableHead class="w-32">深度区间</TableHead>
            <TableHead class="w-20 text-right">段长</TableHead>
            <TableHead class="w-24 text-right">夹石</TableHead>
            <TableHead class="w-20">岩性</TableHead>
            <TableHead class="w-20">类别</TableHead>
            <TableHead class="w-24">方式</TableHead>
            <TableHead class="w-20">状态</TableHead>
            <TableHead class="w-40">操作</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="s in rows" :key="s.id" :class="selected.includes(s.id) ? 'bg-primary/5' : ''">
            <TableCell>
              <input
                type="checkbox"
                :checked="selected.includes(s.id)"
                :disabled="s.status !== 'valid'"
                @change="toggle(s.id)"
              />
            </TableCell>
            <TableCell>
              <button class="font-mono text-[11px] text-primary hover:underline" @click="openDetail(s)">
                {{ s.segmentNo }}
              </button>
            </TableCell>
            <TableCell class="text-xs">{{ s.holeNo }}</TableCell>
            <TableCell class="tabular-nums text-xs">{{ formatRange(s.depthFrom, s.depthTo) }}</TableCell>
            <TableCell class="text-right tabular-nums text-xs">{{ s.segLength.toFixed(2) }}</TableCell>
            <TableCell class="text-right tabular-nums text-xs">
              {{ s.wasteLength.toFixed(2) }}
              <span class="text-[10px] text-muted-foreground">
                ({{ (wasteRatio(s.wasteLength, s.segLength) * 100).toFixed(0) }}%)
              </span>
            </TableCell>
            <TableCell class="text-xs">{{ s.lithCode ?? '—' }}</TableCell>
            <TableCell>
              <Badge variant="outline" class="text-[10px]">{{ reserveCategoryLabel(s.reserveCategory) }}</Badge>
            </TableCell>
            <TableCell class="text-[11px] text-muted-foreground">
              {{ delineateModeLabel(s.delineateMode) }}
              <Badge v-if="s.isManual" variant="secondary" class="ml-1 text-[10px]">手工</Badge>
            </TableCell>
            <TableCell>
              <Badge :variant="s.status === 'valid' ? 'default' : 'outline'" class="text-[10px]">
                {{ segmentStatusLabel(s.status) }}
              </Badge>
            </TableCell>
            <TableCell>
              <div v-if="canEdit && s.status === 'valid'" class="flex gap-1">
                <Button variant="outline" size="sm" class="h-7 px-1.5 text-[11px]" @click="openSplit(s)">
                  <Scissors class="h-3 w-3" />
                  拆分
                </Button>
                <Button variant="outline" size="sm" class="h-7 px-1.5 text-[11px]" @click="openPatch(s)">
                  <PencilLine class="h-3 w-3" />
                  改边界
                </Button>
              </div>
              <Button v-else variant="ghost" size="sm" class="h-7 px-1.5 text-[11px]" @click="openDetail(s)">
                <FileText class="h-3 w-3" />
                详情
              </Button>
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>

      <div class="flex items-center justify-between border-t border-border pt-2 text-xs text-muted-foreground">
        <span>
          本页 {{ rows.length }} 条 / 合计 {{ total }} 条；矿体总长
          <span class="tabular-nums text-foreground">{{ summary.length.toFixed(2) }} m</span>，
          手工段 <span class="tabular-nums text-foreground">{{ summary.manual }}</span> 条
        </span>
        <div class="flex items-center gap-2">
          <Button variant="outline" size="sm" class="h-7 px-2 text-xs" :disabled="page <= 1" @click="page--; load()">
            上一页
          </Button>
          <span>第 {{ page }} 页</span>
          <Button
            variant="outline"
            size="sm"
            class="h-7 px-2 text-xs"
            :disabled="page * size >= total"
            @click="page++; load()"
          >
            下一页
          </Button>
        </div>
      </div>
    </div>

    <!-- 详情 + 理由链 -->
    <DialogRoot v-model:open="detailOpen">
      <DialogContent class="max-w-2xl">
        <DialogTitle>矿段详情</DialogTitle>
        <DialogDescription>
          理由链回答「为什么起点在这里、尾端夹石为什么被剔回」——审核要点三次以内看到触发样品。
        </DialogDescription>

        <p v-if="detailLoading" class="mt-3 text-sm text-muted-foreground">加载中…</p>

        <div v-else-if="detail" class="mt-3">
          <div class="grid grid-cols-3 gap-2">
            <div class="rounded-md bg-muted p-2">
              <div class="text-[11px] text-muted-foreground">编号</div>
              <div class="font-mono text-xs">{{ detail.segmentNo }}</div>
            </div>
            <div class="rounded-md bg-muted p-2">
              <div class="text-[11px] text-muted-foreground">钻孔 / 区间</div>
              <div class="text-xs">{{ detail.holeNo }} {{ formatRange(detail.depthFrom, detail.depthTo) }}</div>
            </div>
            <div class="rounded-md bg-muted p-2">
              <div class="text-[11px] text-muted-foreground">段长 / 夹石</div>
              <div class="text-xs tabular-nums">
                {{ formatDepth(detail.segLength) }} / {{ formatDepth(detail.wasteLength) }}
              </div>
            </div>
          </div>

          <p v-if="detail.manualReason" class="mt-2 rounded-md border border-amber-500/40 bg-amber-500/5 px-2 py-1 text-xs">
            手工理由：{{ detail.manualReason }}
          </p>

          <p class="mt-3 text-xs font-medium text-muted-foreground">判定理由链（{{ detail.evidence.length }} 条）</p>
          <Table class="mt-1">
            <TableHeader>
              <TableRow>
                <TableHead class="w-10">序</TableHead>
                <TableHead class="w-24">类型</TableHead>
                <TableHead class="w-24">样品</TableHead>
                <TableHead class="w-32">区间</TableHead>
                <TableHead class="w-20 text-right">品位</TableHead>
                <TableHead class="w-20 text-right">对照值</TableHead>
                <TableHead>说明</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="e in detail.evidence" :key="e.id">
                <TableCell class="text-xs">{{ e.seq }}</TableCell>
                <TableCell class="text-xs">{{ reasonKindLabel(e.kind) }}</TableCell>
                <TableCell class="font-mono text-[11px]">{{ e.sampleNo ?? '—' }}</TableCell>
                <TableCell class="tabular-nums text-[11px]">
                  {{ e.depthFrom === null ? '—' : formatRange(e.depthFrom, e.depthTo ?? e.depthFrom) }}
                </TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">{{ formatGrade(e.gradeValue) }}</TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">{{ formatGrade(e.ruleValue, 3) }}</TableCell>
                <TableCell class="text-[11px]">{{ e.reason }}</TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>

        <div class="mt-4 flex justify-end">
          <Button variant="outline" size="sm" @click="detailOpen = false">关闭</Button>
        </div>
      </DialogContent>
    </DialogRoot>

    <!-- 合并 -->
    <DialogRoot v-model:open="mergeOpen">
      <DialogContent class="max-w-md">
        <DialogTitle>合并矿段</DialogTitle>
        <DialogDescription>
          把 {{ selected.length }} 条首尾相接的矿段合成一条。原段置为「已被取代」保留历史，新段标为手工段。
        </DialogDescription>
        <p class="mt-2 rounded-md bg-muted px-2 py-1 text-xs">
          区间：{{ selectedSegments.length ? formatRange(Math.min(...selectedSegments.map((s) => s.depthFrom)), Math.max(...selectedSegments.map((s) => s.depthTo))) : '—' }}
        </p>
        <label class="mt-3 block text-sm">
          <span class="text-muted-foreground">合并理由（必填）</span>
          <Input v-model="mergeForm.reason" class="mt-1" maxlength="500" placeholder="岩性界线经复核不成立，并回一段" />
        </label>
        <div class="mt-4 flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="mergeOpen = false">取消</Button>
          <Button size="sm" :disabled="merging || !!mergeBlocker" @click="doMerge">
            {{ merging ? '合并中…' : '确认合并' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>

    <!-- 拆分 -->
    <DialogRoot v-model:open="splitOpen">
      <DialogContent class="max-w-md">
        <DialogTitle>拆分矿段</DialogTitle>
        <DialogDescription>
          {{ splitTarget?.segmentNo }}：{{ splitTarget ? formatRange(splitTarget.depthFrom, splitTarget.depthTo) : '' }}
        </DialogDescription>
        <label class="mt-3 block text-sm">
          <span class="text-muted-foreground">拆分深度（m，必须落在段内）</span>
          <Input v-model.number="splitForm.depth" type="number" step="0.01" class="mt-1" />
        </label>
        <label class="mt-2 block text-sm">
          <span class="text-muted-foreground">拆分理由（必填）</span>
          <Input v-model="splitForm.reason" class="mt-1" maxlength="500" placeholder="按岩性界线拆开" />
        </label>
        <div class="mt-4 flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="splitOpen = false">取消</Button>
          <Button size="sm" :disabled="splitting" @click="doSplit">
            {{ splitting ? '拆分中…' : '确认拆分' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>

    <!-- 改边界 -->
    <DialogRoot v-model:open="patchOpen">
      <DialogContent class="max-w-md">
        <DialogTitle>手工调整边界</DialogTitle>
        <DialogDescription>
          {{ patchTarget?.segmentNo }}：调整后会标为手工段，报告里会单列手工处数。
        </DialogDescription>
        <div class="mt-3 grid grid-cols-2 gap-2">
          <label class="block text-sm">
            <span class="text-muted-foreground">起始深度（m）</span>
            <Input v-model.number="patchForm.depthFrom" type="number" step="0.01" class="mt-1" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">终止深度（m）</span>
            <Input v-model.number="patchForm.depthTo" type="number" step="0.01" class="mt-1" />
          </label>
        </div>
        <label class="mt-2 block text-sm">
          <span class="text-muted-foreground">调整理由（必填）</span>
          <Input v-model="patchForm.reason" class="mt-1" maxlength="500" placeholder="尾端高品位样按边界品位重新核对后收紧" />
        </label>
        <div class="mt-4 flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="patchOpen = false">取消</Button>
          <Button size="sm" :disabled="patching" @click="doPatch">
            {{ patching ? '保存中…' : '保存边界' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>
  </PageSection>
</template>
