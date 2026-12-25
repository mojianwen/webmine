<script setup lang="ts">
/**
 * DTM 列表（PG-50 / API-125）
 *
 * 这一页只做三件事：看清"有哪些地形、各是什么状态"、进三维查看、删掉不要的。
 *
 * 构网本身不在这页实现，统一交给 PG-51 向导（点集选择 / 构网参数 / 分块），
 * 这里只放一个「新建 DTM」按钮跳过去——2026-11-29 起 PG-51 不再单列左侧菜单，
 * 本页按钮就是它唯一的菜单级入口，删掉这个按钮等于把向导藏起来。
 */
import { onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { Mountain, Plus, RefreshCw, Trash2, TriangleAlert } from 'lucide-vue-next'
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
  toast,
} from '@mo/components'
import { deleteDtmApi, listDtmsApi, type DtmView } from '../api/surface'
import { useMine } from '../composables/useMine'
import { presentError, toastText } from '../lib/apiError'
import { hasPermission } from '../stores/session'

const router = useRouter()
const { mineId, error: mineError, ensureMine } = useMine()

const rows = ref<DtmView[]>([])
const loading = ref(false)
const loadError = ref('')
const pendingDelete = ref<DtmView | null>(null)
const deleting = ref(false)
const canDelete = hasPermission('surface:dtm:delete')
const canRun = hasPermission('surface:dtm:run')

const STATUS: Record<
  string,
  { label: string; variant: 'success' | 'warning' | 'destructive' | 'outline' }
> = {
  ready: { label: '可用', variant: 'success' },
  building: { label: '构建中', variant: 'warning' },
  failed: { label: '构建失败', variant: 'destructive' },
  stale: { label: '已过期', variant: 'outline' },
}

function statusOf(s: string) {
  return STATUS[s] ?? { label: s || '未知', variant: 'outline' as const }
}

function fmtInt(n: number | null | undefined): string {
  return typeof n === 'number' ? n.toLocaleString('zh-CN') : '—'
}

/** 面积上万换单位：地质报表看的是"公顷/万 m²"，一长串 490000 反而要数零。 */
function fmtArea(m2: number | null | undefined): string {
  if (typeof m2 !== 'number' || !Number.isFinite(m2) || m2 <= 0) return '—'
  return m2 >= 10000 ? `${(m2 / 10000).toFixed(2)} 万 m²` : `${m2.toFixed(0)} m²`
}

function fmtZ(z: number | null): string {
  return typeof z === 'number' ? z.toFixed(2) : '—'
}

function zRange(row: DtmView): string {
  if (row.zMin === null || row.zMax === null) return '—'
  return `${fmtZ(row.zMin)} ~ ${fmtZ(row.zMax)}`
}

async function load() {
  if (!(await ensureMine())) return
  loading.value = true
  loadError.value = ''
  try {
    rows.value = await listDtmsApi(mineId.value!)
  } catch (e) {
    loadError.value = presentError(e, '读取 DTM 列表失败').message
  } finally {
    loading.value = false
  }
}

function openViewer(row: DtmView) {
  router.push({ name: 'surface-dtm-detail', params: { id: row.id } })
}

async function confirmDelete() {
  const row = pendingDelete.value
  if (!row || !mineId.value) return
  deleting.value = true
  try {
    await deleteDtmApi(mineId.value, row.id)
    toast({ title: `已删除 ${row.code}`, description: '引用它的体积结果会被置为失效', variant: 'success' })
    pendingDelete.value = null
    await load()
  } catch (e) {
    toast({ title: '删除失败', description: toastText(e, '删除失败'), variant: 'error' })
  } finally {
    deleting.value = false
  }
}

onMounted(load)
</script>

<template>
  <div class="flex min-h-0 flex-col gap-3 lg:h-full">
    <div v-if="mineError" class="shrink-0 rounded-lg border border-amber-500/40 bg-amber-500/10 p-4 text-sm">
      <TriangleAlert class="mr-1 inline size-4" />{{ mineError.message }}
    </div>

    <PageSection
      bare
      title="数字地形模型"
      description="三角网地表（DTM）：点集构网的产物，是体积算量、剖面与三维查看的底座。"
      class="flex min-h-0 flex-1 flex-col overflow-hidden"
    >
      <template #icon><Mountain class="size-5 text-primary" /></template>
      <template #actions>
        <Button v-if="canRun" size="sm" @click="router.push({ name: 'surface-dtm-new' })">
          <Plus class="mr-1 size-3.5" />新建 DTM
        </Button>
        <Button variant="outline" size="sm" :disabled="loading" @click="load">
          <RefreshCw class="mr-1 size-3.5" :class="{ 'animate-spin': loading }" />刷新
        </Button>
      </template>

      <div v-if="loadError" class="m-4 shrink-0 rounded-lg border border-red-500/40 bg-red-500/10 p-3 text-sm">
        {{ loadError }}
      </div>

      <EmptyState
        v-else-if="!loading && rows.length === 0"
        title="还没有可用的 DTM"
        description="DTM 由点集构网生成。点「新建 DTM」进入生成向导：先导入地表散点（CSV/CASS）或直接用钻孔孔口，再设置构网参数。"
      />

      <div v-else class="min-h-0 flex-1 overflow-hidden px-6 pb-4 pt-2">
        <Table container-class="h-full">
          <TableHeader class="sticky top-0 z-10 bg-card">
            <TableRow>
              <TableHead class="whitespace-nowrap">编码 / 名称</TableHead>
              <TableHead class="whitespace-nowrap">状态</TableHead>
              <TableHead class="whitespace-nowrap text-right">点数</TableHead>
              <TableHead class="whitespace-nowrap text-right">三角面</TableHead>
              <TableHead class="whitespace-nowrap text-right">分块</TableHead>
              <TableHead class="whitespace-nowrap text-right">高程范围（m）</TableHead>
              <TableHead class="whitespace-nowrap text-right">投影面积</TableHead>
              <TableHead class="whitespace-nowrap text-right">版本</TableHead>
              <TableHead class="whitespace-nowrap text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
        <TableBody>
          <TableRow v-for="row in rows" :key="row.id">
            <TableCell>
              <button class="text-left font-medium hover:text-primary" @click="openViewer(row)">
                {{ row.code }}
              </button>
              <span class="mt-0.5 block text-xs text-muted-foreground">
                {{ row.name }}
                <span v-if="row.hasHole" class="ml-1 text-amber-600">· 有空洞</span>
              </span>
            </TableCell>
            <TableCell>
              <Badge :variant="statusOf(row.status).variant">{{ statusOf(row.status).label }}</Badge>
            </TableCell>
            <TableCell class="text-right text-xs tabular-nums">{{ fmtInt(row.pointCount) }}</TableCell>
            <TableCell class="text-right text-xs tabular-nums">{{ fmtInt(row.faceCount) }}</TableCell>
            <TableCell class="text-right text-xs tabular-nums">{{ fmtInt(row.chunkCount) }}</TableCell>
            <TableCell class="text-right text-xs tabular-nums">{{ zRange(row) }}</TableCell>
            <TableCell class="text-right text-xs tabular-nums">{{ fmtArea(row.area) }}</TableCell>
            <TableCell class="text-right text-xs tabular-nums">v{{ row.versionNo }}</TableCell>
            <TableCell class="text-right">
              <div class="flex justify-end gap-1">
                <Button variant="ghost" size="sm" @click="openViewer(row)">三维查看</Button>
                <Button
                  v-if="canDelete"
                  variant="ghost"
                  size="sm"
                  class="text-red-600"
                  @click="pendingDelete = row"
                >
                  <Trash2 class="size-3.5" />
                </Button>
              </div>
            </TableCell>
          </TableRow>
        </TableBody>
        </Table>
      </div>
    </PageSection>

    <DialogRoot :open="!!pendingDelete" @update:open="(v: boolean) => !v && (pendingDelete = null)">
      <DialogContent class="max-w-md">
        <DialogTitle>删除 DTM</DialogTitle>
        <DialogDescription>
          将删除 <span class="font-medium text-foreground">{{ pendingDelete?.code }}</span>
          （v{{ pendingDelete?.versionNo }}）及其全部三角网分块。
          引用它的体积结果会被标记为失效而不是删除——历史算量要留痕。
          正在跑的构网任务会被取消。
        </DialogDescription>
        <div class="mt-5 flex justify-end gap-2">
          <Button variant="outline" size="sm" :disabled="deleting" @click="pendingDelete = null">
            取消
          </Button>
          <Button variant="destructive" size="sm" :disabled="deleting" @click="confirmDelete">
            {{ deleting ? '删除中…' : '确认删除' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>
  </div>
</template>
