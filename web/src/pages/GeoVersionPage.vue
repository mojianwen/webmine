<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  CheckCircle2,
  Download,
  GitBranch,
  GitCompare,
  Lock,
  Plus,
  TriangleAlert,
  Undo2,
} from 'lucide-vue-next'
import { DialogRoot } from 'reka-ui'
import {
  Badge,
  Button,
  DialogContent,
  DialogDescription,
  DialogTitle,
  EmptyState,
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
  createVersionApi,
  datasetManifestApi,
  diffVersionsApi,
  exportDatasetApi,
  exportTableOptions,
  listDatasetsApi,
  listVersionsApi,
  lockVersionApi,
  rollbackVersionApi,
  type DatasetVersionView,
  type DatasetView,
  type DiffItemView,
  type ManifestView,
  type VersionDiffView,
} from '../api/geo'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import {
  changeFieldLabel,
  changeOpLabel,
  changeTableLabel,
  diffValueText,
  versionStatusLabel,
} from '../lib/geo'
import { useMine } from '../composables/useMine'
import { hasPermission } from '../stores/session'

/**
 * 数据集版本（PG-32 / F-B17 版本留痕 + F-B18 导出）。
 *
 * 这一页要回答四个问题，缺一个都不算能用：
 *   ① 现在哪一版是当前版本、改到第几条变更（版本行 + manifest）；
 *   ② 两版之间到底改了什么（按 change_seq 重放 delta 的净差异，不是"谁点了几次保存"）；
 *   ③ 能不能退回去（回滚 = 生成新版本 + 反向应用，历史一条不删）；
 *   ④ 能不能把数据拿走（导出 xlsx，反向导出用源列名做表头）。
 */

const { mineId, error: mineError, ensureMine } = useMine()

const datasets = ref<DatasetView[]>([])
const datasetId = ref(0)
const versions = ref<DatasetVersionView[]>([])
const loading = ref(false)
const pageError = ref<PresentedError | null>(null)

const canCreate = computed(() => hasPermission('geo:version:create'))
const canEdit = computed(() => hasPermission('geo:version:update'))
const canExport = computed(() => hasPermission('geo:export:run'))
const currentDataset = computed(() => datasets.value.find((d) => d.id === datasetId.value))
const currentVersion = computed(
  () => versions.value.find((v) => v.id === currentDataset.value?.currentVersionId) ?? null,
)
const lockedCount = computed(() => versions.value.filter((v) => !!v.lockedAt).length)
const usedCount = computed(() => versions.value.filter((v) => v.isUsed).length)

// 提交新版本
const createOpen = ref(false)
const form = ref({ note: '', lock: false })
const creating = ref(false)

// 版本对比
const diffOpen = ref(false)
const diffFrom = ref(0)
const diffTo = ref(0)
const diff = ref<VersionDiffView | null>(null)
const diffing = ref(false)

// 回滚
const rollbackTarget = ref<DatasetVersionView | null>(null)
const rollbackNote = ref('')
const rolling = ref(false)

// 导出
const exportOpen = ref(false)
const exportTables = ref<string[]>(['collar', 'sample', 'grade'])
const reverseExport = ref(false)
const exporting = ref(false)

// manifest（计算输入凭据）
const manifest = ref<ManifestView | null>(null)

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
      await loadVersions()
    }
  } catch (e) {
    pageError.value = presentError(e, '数据集加载失败')
  }
}

async function loadVersions() {
  if (!mineId.value || !datasetId.value) return
  const requestedDataset = datasetId.value
  loading.value = true
  pageError.value = null
  try {
    const { items } = await listVersionsApi(mineId.value, requestedDataset)
    if (requestedDataset !== datasetId.value) return
    versions.value = [...items].sort((a, b) => b.versionNo - a.versionNo)
    // 默认对比：当前版本 vs 上一版（没有上一版就比空基线）
    diffTo.value = versions.value[0]?.id ?? 0
    diffFrom.value = versions.value[1]?.id ?? 0
    diff.value = null
    await loadManifest()
  } catch (e) {
    if (requestedDataset === datasetId.value) pageError.value = presentError(e, '版本列表加载失败')
  } finally {
    if (requestedDataset === datasetId.value) loading.value = false
  }
}

async function loadManifest() {
  if (!mineId.value || !datasetId.value) return
  try {
    manifest.value = await datasetManifestApi(mineId.value, datasetId.value)
  } catch {
    manifest.value = null // 还没有版本时取不到 manifest，属正常
  }
}

function changeDataset() {
  versions.value = []
  manifest.value = null
  loadVersions()
}

function openCreate() {
  form.value.note = ''
  form.value.lock = false
  createOpen.value = true
}

async function confirmCreate() {
  if (!mineId.value || !datasetId.value) return
  const note = form.value.note.trim()
  if (!note) {
    toast({ title: '请填写变更说明', variant: 'error' })
    return
  }
  creating.value = true
  try {
    const target = currentDataset.value
    const v = await createVersionApi(mineId.value, datasetId.value, note)
    if (target) target.currentVersionId = v.id
    toast({
      title: '版本已提交',
      description: `v${v.versionNo} 已设为当前版本，历史质量报告标记为过期`,
      variant: 'success',
    })
    createOpen.value = false
    await loadVersions()
  } catch (e) {
    toast({ title: '提交失败', description: toastText(e, '提交失败'), variant: 'error' })
  } finally {
    creating.value = false
  }
}

async function runDiff() {
  if (!mineId.value || !datasetId.value) return
  diffing.value = true
  pageError.value = null
  try {
    diff.value = await diffVersionsApi(mineId.value, datasetId.value, diffFrom.value, diffTo.value)
  } catch (e) {
    pageError.value = presentError(e, '版本对比失败')
  } finally {
    diffing.value = false
  }
}

function openRollback(v: DatasetVersionView) {
  rollbackTarget.value = v
  rollbackNote.value = ''
}

async function confirmRollback() {
  if (!mineId.value || !rollbackTarget.value) return
  const note = rollbackNote.value.trim()
  if (note.length < 5) {
    toast({
      title: '回滚说明至少 5 个字',
      description: '要能解释"为什么回滚"，否则半年后没人看得懂',
      variant: 'error',
    })
    return
  }
  rolling.value = true
  try {
    const target = currentDataset.value
    const res = await rollbackVersionApi(mineId.value, rollbackTarget.value.id, note)
    if (target) target.currentVersionId = res.versionId
    toast({
      title: `已回滚为 v${res.versionNo}`,
      description: `反向应用 ${res.revertedChanges} 条变更，${res.obsoletedVersions} 个版本被置为已作废`,
      variant: 'success',
    })
    rollbackTarget.value = null
    rollbackNote.value = ''
    await loadVersions()
  } catch (e) {
    toast({ title: '回滚失败', description: toastText(e, '回滚失败'), variant: 'error' })
  } finally {
    rolling.value = false
  }
}

async function doLock(v: DatasetVersionView) {
  if (!mineId.value) return
  try {
    await lockVersionApi(mineId.value, v.id)
    toast({
      title: `v${v.versionNo} 已锁定`,
      description: '锁定后禁止写入，也不能再作为回滚目标',
      variant: 'success',
    })
    await loadVersions()
  } catch (e) {
    toast({ title: '锁定失败', description: toastText(e, '锁定失败'), variant: 'error' })
  }
}

function toggleExportTable(t: string) {
  const i = exportTables.value.indexOf(t)
  if (i >= 0) exportTables.value.splice(i, 1)
  else exportTables.value.push(t)
}

async function doExport() {
  if (!mineId.value || !datasetId.value) return
  if (!exportTables.value.length) {
    toast({ title: '请至少选一张表', variant: 'error' })
    return
  }
  exporting.value = true
  try {
    const { blob, filename } = await exportDatasetApi(mineId.value, {
      datasetId: datasetId.value,
      datasetVersionId: currentDataset.value?.currentVersionId ?? undefined,
      tables: exportTables.value,
      reverseExport: reverseExport.value,
    })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = filename
    a.click()
    URL.revokeObjectURL(url)
    toast({ title: '导出完成', description: filename, variant: 'success' })
    exportOpen.value = false
  } catch (e) {
    toast({ title: '导出失败', description: toastText(e, '导出失败'), variant: 'error' })
  } finally {
    exporting.value = false
  }
}

/** 变更摘要里的键值对转成一行人类可读文本（summary 是自由 jsonb，结构不固定）。 */
function summaryText(v: DatasetVersionView): string {
  const s = v.summary
  if (!s || typeof s !== 'object') return ''
  const entries = Object.entries(s as Record<string, unknown>).filter(
    ([, val]) => val !== null && val !== '',
  )
  if (!entries.length) return ''
  return entries.map(([k, val]) => `${k}=${JSON.stringify(val)}`).join(' · ')
}

function fmtTime(t: string | null): string {
  if (!t || t.startsWith('0001-')) return '—'
  return t.slice(0, 16).replace('T', ' ')
}

/** 差异行摘要：修改看字段级对照，新增/删除看快照前几列。 */
function diffSummary(it: DiffItemView): string {
  if (it.changes?.length) {
    return it.changes
      .map((c) => `${changeFieldLabel(c.field)}: ${diffValueText(c.before)} → ${diffValueText(c.after)}`)
      .join('；')
  }
  const snap = it.op === 'delete' ? it.before : it.after
  if (!snap) return '—'
  return Object.entries(snap)
    .slice(0, 4)
    .map(([k, v]) => `${changeFieldLabel(k)}=${diffValueText(v)}`)
    .join(' · ')
}
</script>

<template>
  <PageSection class="flex min-h-0 flex-col overflow-hidden lg:h-full"
    title="数据集版本"
    description="版本链是统计与质量报告的锚点：改一次数据留一条痕，提交一次生成一版。对比看净差异，回滚生成新版本、不删历史。"
    bare
  >
    <template #icon>
      <GitBranch class="h-5 w-5 text-primary" />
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
        <Button size="sm" variant="outline" :disabled="!versions.length" @click="diffOpen = !diffOpen">
          <GitCompare class="h-3.5 w-3.5" />
          版本对比
        </Button>
        <Button v-if="canExport" size="sm" variant="outline" :disabled="!datasetId" @click="exportOpen = true">
          <Download class="h-3.5 w-3.5" />
          导出
        </Button>
        <Button v-if="canCreate" size="sm" :disabled="!datasetId" @click="openCreate">
          <Plus class="h-3.5 w-3.5" />
          提交新版本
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
    </div>

    <div v-else class="space-y-4 min-h-0 flex-1 overflow-y-auto px-6 py-4">
      <!-- 概览 -->
      <div class="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <div class="rounded-lg border border-border p-3">
          <p class="text-xs text-muted-foreground">当前版本</p>
          <p class="mt-1 text-2xl font-semibold tabular-nums">
            {{ currentVersion ? `v${currentVersion.versionNo}` : '—' }}
          </p>
          <p class="mt-0.5 text-[11px] text-muted-foreground">
            {{ currentVersion ? fmtTime(currentVersion.committedAt) : '尚无版本，录入数据时自动建 v1' }}
          </p>
        </div>
        <div class="rounded-lg border border-border p-3">
          <p class="text-xs text-muted-foreground">变更水位</p>
          <p class="mt-1 text-2xl font-semibold tabular-nums">{{ manifest?.changeSeq ?? '—' }}</p>
          <p class="mt-0.5 text-[11px] text-muted-foreground">改到第几条变更</p>
        </div>
        <div class="rounded-lg border border-border p-3">
          <p class="text-xs text-muted-foreground">版本总数</p>
          <p class="mt-1 text-2xl font-semibold tabular-nums">{{ versions.length }}</p>
          <p class="mt-0.5 text-[11px] text-muted-foreground">
            已锁定 {{ lockedCount }} · 被引用 {{ usedCount }}
          </p>
        </div>
        <div class="rounded-lg border border-border p-3">
          <p class="text-xs text-muted-foreground">输入凭据（manifest）</p>
          <p class="mt-1 truncate font-mono text-xs" :title="manifest?.manifestHash">
            {{ manifest?.manifestHash ? `${manifest.manifestHash.slice(0, 16)}…` : '—' }}
          </p>
          <p class="mt-0.5 text-[11px] text-muted-foreground">算量/统计据此锁定输入</p>
        </div>
      </div>

      <!-- 版本对比面板 -->
      <div v-if="diffOpen" class="rounded-lg border border-border p-4">
        <div class="flex flex-wrap items-center gap-2">
          <span class="text-xs font-medium text-muted-foreground">版本对比</span>
          <select v-model.number="diffFrom" class="h-8 rounded-md border border-border bg-card px-2 text-xs">
            <option :value="0">空基线（看全量留痕）</option>
            <option v-for="v in versions" :key="v.id" :value="v.id">v{{ v.versionNo }}</option>
          </select>
          <span class="text-xs text-muted-foreground">→</span>
          <select v-model.number="diffTo" class="h-8 rounded-md border border-border bg-card px-2 text-xs">
            <option :value="0">当前版本</option>
            <option v-for="v in versions" :key="v.id" :value="v.id">v{{ v.versionNo }}</option>
          </select>
          <Button size="sm" :disabled="diffing" @click="runDiff">
            {{ diffing ? '对比中…' : '开始对比' }}
          </Button>
        </div>

        <div v-if="diff" class="mt-3 space-y-3">
          <div class="flex flex-wrap items-center gap-3 text-xs text-muted-foreground">
            <span>变更水位 {{ diff.fromSeq }} → {{ diff.toSeq }}</span>
            <span v-if="diff.truncated" class="text-amber-600">
              差异过多已截断，仅显示前 5000 条变更
            </span>
          </div>

          <div class="flex flex-wrap gap-2">
            <Badge v-for="(s, t) in diff.summary" :key="t" variant="outline" class="text-[11px]">
              {{ changeTableLabel(String(t)) }}：+{{ s.added }} / ~{{ s.modified }} / -{{ s.removed }}
            </Badge>
          </div>

          <EmptyState
            v-if="!diff.items.length"
            title="两个版本之间没有净差异"
            description="可能只发生了「新增后又删除」或「改了又改回」，这类变更不算净变化。"
          />

          <Table v-else>
            <TableHeader>
              <TableRow>
                <TableHead class="w-24">表</TableHead>
                <TableHead class="w-40">业务键</TableHead>
                <TableHead class="w-20">操作</TableHead>
                <TableHead>变化内容</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="(it, i) in diff.items.slice(0, 200)" :key="i">
                <TableCell class="text-xs">{{ changeTableLabel(it.tableName) }}</TableCell>
                <TableCell class="font-mono text-xs">{{ it.rowKey }}</TableCell>
                <TableCell>
                  <Badge
                    class="text-[11px]"
                    :variant="it.op === 'delete' ? 'destructive' : it.op === 'insert' ? 'default' : 'secondary'"
                  >
                    {{ changeOpLabel(it.op) }}
                  </Badge>
                </TableCell>
                <TableCell class="text-xs text-muted-foreground">{{ diffSummary(it) }}</TableCell>
              </TableRow>
            </TableBody>
          </Table>
          <p v-if="diff.items.length > 200" class="text-[11px] text-muted-foreground">
            仅显示前 200 条差异（共 {{ diff.items.length }} 条），完整差异请缩小区间后再对比。
          </p>
        </div>
      </div>

      <EmptyState
        v-if="!versions.length && !loading"
        title="还没有版本"
        description="录入数据时会自动创建 v1；也可以点右上角「提交新版本」把当前状态固化为一个版本。"
      />

      <div v-else class="rounded-lg border border-border">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead class="w-24">版本</TableHead>
              <TableHead class="w-20">状态</TableHead>
              <TableHead class="w-20 text-right">水位</TableHead>
              <TableHead>变更说明</TableHead>
              <TableHead class="w-32">提交时间</TableHead>
              <TableHead class="w-40">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow v-for="v in versions" :key="v.id">
              <TableCell class="text-xs font-medium tabular-nums">
                v{{ v.versionNo }}
                <Badge
                  v-if="v.id === currentDataset?.currentVersionId"
                  class="ml-1 px-1 py-0 text-[10px]"
                  variant="outline"
                >
                  当前
                </Badge>
              </TableCell>
              <TableCell>
                <Badge :variant="v.status === 'locked' ? 'outline' : 'secondary'" class="text-[11px]">
                  {{ versionStatusLabel(v.status) }}
                </Badge>
              </TableCell>
              <TableCell class="text-right text-xs tabular-nums">{{ v.changeSeq }}</TableCell>
              <TableCell class="text-xs">
                <p>{{ v.note || '—' }}</p>
                <p v-if="summaryText(v)" class="mt-0.5 font-mono text-[10px] text-muted-foreground">
                  {{ summaryText(v) }}
                </p>
              </TableCell>
              <TableCell class="text-xs tabular-nums text-muted-foreground">
                {{ fmtTime(v.committedAt) }}
              </TableCell>
              <TableCell>
                <div class="flex flex-wrap items-center gap-1">
                  <Button
                    v-if="canCreate && v.status !== 'obsolete' && v.id !== currentDataset?.currentVersionId"
                    size="sm"
                    variant="outline"
                    class="h-7 px-2 text-[11px]"
                    @click="openRollback(v)"
                  >
                    <Undo2 class="h-3 w-3" />
                    回滚到此
                  </Button>
                  <Button
                    v-if="canEdit && v.status === 'committed'"
                    size="sm"
                    variant="outline"
                    class="h-7 px-2 text-[11px]"
                    @click="doLock(v)"
                  >
                    <Lock class="h-3 w-3" />
                    锁定
                  </Button>
                  <span v-if="v.isUsed" class="flex items-center gap-0.5 text-[11px] text-primary">
                    <CheckCircle2 class="h-3 w-3" />
                    引用
                  </span>
                </div>
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>

      <p class="text-[11px] text-muted-foreground">
        说明：版本号由系统按最大值 +1 生成，不跳号、不复用；回滚会生成新版本并把被取代的版本置为「已作废」（历史不删，仍可查）。
        提交新版本后，本数据集历史质量报告自动标记「已过期」。
      </p>
    </div>

    <!-- 提交新版本 -->
    <DialogRoot v-model:open="createOpen">
      <DialogContent class="max-w-md">
        <DialogTitle>提交新版本</DialogTitle>
        <DialogDescription>
          版本号由系统按最大值 +1 生成，不跳号、不复用。提交后本数据集即切到新版本。
        </DialogDescription>
        <div class="mt-3 space-y-2">
          <label class="block text-sm">
            <span class="text-muted-foreground">变更说明（必填，≤500 字）</span>
            <Textarea
              v-model="form.note"
              class="mt-1"
              :rows="3"
              maxlength="500"
              placeholder="例如：补充 ZK1203 测斜数据，修正 ZK1105 孔深"
            />
          </label>
          <label class="flex items-center gap-1.5 text-sm">
            <input v-model="form.lock" type="checkbox" />
            <span>提交后立即锁定（不可再写入、不可作为回滚目标）</span>
          </label>
        </div>
        <div class="mt-4 flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="createOpen = false">取消</Button>
          <Button size="sm" :disabled="creating" @click="confirmCreate">
            {{ creating ? '提交中…' : '提交版本' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>

    <!-- 回滚 -->
    <DialogRoot :open="!!rollbackTarget" @update:open="(v: boolean) => { if (!v) rollbackTarget = null }">
      <DialogContent class="max-w-md">
        <DialogTitle>回滚到 v{{ rollbackTarget?.versionNo }}</DialogTitle>
        <DialogDescription>
          回滚会按变更明细反向应用数据，<b>生成一个新版本</b>（版本号继续递增），并把 v{{ rollbackTarget?.versionNo }}
          之后的版本置为「已作废」。历史一条都不会删除。
        </DialogDescription>
        <label class="mt-3 block text-sm">
          <span class="text-muted-foreground">回滚说明（必填，≥5 字）</span>
          <Textarea
            v-model="rollbackNote"
            class="mt-1"
            :rows="3"
            maxlength="500"
            placeholder="例如：v3 的孔深录错，回滚到 v2 后重新录入"
          />
        </label>
        <div class="mt-4 flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="rollbackTarget = null">取消</Button>
          <Button variant="destructive" size="sm" :disabled="rolling" @click="confirmRollback">
            {{ rolling ? '回滚中…' : '确认回滚' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>

    <!-- 导出 -->
    <DialogRoot v-model:open="exportOpen">
      <DialogContent class="max-w-md">
        <DialogTitle>导出数据</DialogTitle>
        <DialogDescription>
          导出为 xlsx，每张表一个工作表。反向导出会用字段映射里的<b>源列名</b>做表头，导出的文件能原样再导回来。
        </DialogDescription>
        <div class="mt-3 space-y-2">
          <p class="text-xs text-muted-foreground">表清单</p>
          <div class="flex flex-wrap gap-2">
            <Button
              v-for="t in exportTableOptions"
              :key="t.value"
              size="sm"
              class="h-7 px-2 text-xs"
              :variant="exportTables.includes(t.value) ? 'default' : 'outline'"
              @click="toggleExportTable(t.value)"
            >
              {{ t.label }}
            </Button>
          </div>
          <label class="flex items-center gap-1.5 text-sm">
            <input v-model="reverseExport" type="checkbox" />
            <span>反向导出（表头用源列名）</span>
          </label>
          <p class="text-[11px] text-muted-foreground">
            导出版本：{{ currentVersion ? `v${currentVersion.versionNo}` : '尚未提交版本（按当前数据导出）' }}
          </p>
        </div>
        <div class="mt-4 flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="exportOpen = false">取消</Button>
          <Button size="sm" :disabled="exporting" @click="doExport">
            {{ exporting ? '导出中…' : '开始导出' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>
  </PageSection>
</template>
