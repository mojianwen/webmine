<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { DialogRoot } from 'reka-ui'
import { Boxes, Drill, List, Plus, RefreshCw, TriangleAlert } from 'lucide-vue-next'
import {
  Badge,
  Button,
  DialogContent,
  DialogDescription,
  DialogTitle,
  EmptyState,
  Input,
  PageSection,
  Pagination,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  toast,
} from '@mo/components'
import {
  createDatasetApi,
  listDatasetsApi,
  listHolesApi,
  type DatasetView,
  type HoleView,
} from '../api/geo'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import { datasetTypeLabel, formatCollar, formatDepth, holeTypeLabel } from '../lib/geo'
import { useMine } from '../composables/useMine'
import { hasPermission } from '../stores/session'
import { supportsWebGL } from '../three/webgl'

/**
 * 钻孔库总览（PG-20 / API 钻孔列表）—— **双视图**：三维总览（默认） / 列表。
 *
 * 三件事：
 *   ① 先列数据集（钻孔库），选中后按 datasetId 拉钻孔；
 *   ② 没有钻孔库时给"建库"引导（PG-21 的入口，或本页内联建库）；
 *   ③ 列表里点钻孔行进详情页（PG-22）；三维里点孔也能进。
 *
 * 为什么三维是**异步组件**：它内部会动态 import three（约 700 kB）。
 * 用 defineAsyncComponent 让"只来看列表"的机器完全不下载三维代码。
 *
 * 为什么默认视图不是写死的 '3d'：没有 WebGL 的机器（远程桌面、禁用硬件加速、
 * 老显卡）会得到一个打不开的黑框。这里先探测，探不到就直接给列表 —— 用户仍可手动
 * 切到三维看那句"当前环境不支持 WebGL"的说明，而不是以为系统坏了。
 */
const HoleOverview3D = defineAsyncComponent(() => import('../components/HoleOverview3D.vue'))

type ViewMode = '3d' | 'list'

const router = useRouter()
const route = useRoute()
const { mineId, loading: mineLoading, error: mineError, ensureMine } = useMine()

/** 视图状态：URL 里的 ?view=list|3d 是唯一真源（刷新/分享都保持同一视图）。 */
function initialView(): ViewMode {
  const q = route.query.view
  if (q === 'list' || q === '3d') return q
  return supportsWebGL() ? '3d' : 'list'
}
const view = ref<ViewMode>(initialView())

function switchView(v: ViewMode) {
  if (view.value === v) return
  view.value = v
  // replace 而不是 push：视图切换不该在浏览器后退栈里堆一堆记录
  router.replace({ query: { ...route.query, view: v } })
  // 列表数据只在需要时拉：三维视图下不预先拉一份用不上的分页数据
  if (v === 'list') void load()
}

/** 三维里点"进详情"：与列表点行同一个去处。 */
function openHoleDetail(id: number) {
  router.push({ name: 'geo-hole-detail', params: { id: String(id) } })
}

const datasets = ref<DatasetView[]>([])
const datasetId = ref<number>(0)
const holes = ref<HoleView[]>([])
const total = ref(0)
const page = ref(1)
const size = ref(20)
const keyword = ref('')
const loading = ref(false)
const listError = ref<PresentedError | null>(null)

const canCreateHole = computed(() => hasPermission('geo:hole:create'))
const canUpdateMapping = computed(() => hasPermission('geo:mapping:update'))
const totalPages = computed(() => Math.max(1, Math.ceil(total.value / size.value)))

// 建库弹窗（PG-21 的入口之一：总览页无库时内联建库）
const createOpen = ref(false)
const newCode = ref('')
const newName = ref('')
const creating = ref(false)

onMounted(async () => {
  if (await ensureMine()) await loadDatasets()
})

async function loadDatasets() {
  if (!mineId.value) return
  try {
    const { items } = await listDatasetsApi(mineId.value)
    datasets.value = items
    // 默认选中第一个钻孔库
    const first = items.find((d) => d.datasetType === 'drillhole') ?? items[0]
    if (first) {
      datasetId.value = first.id
      // 三维视图自带取数（一次取全库），列表分页请求等切到列表再发
      if (view.value === 'list') await load()
    }
  } catch (e) {
    listError.value = presentError(e, '数据集加载失败')
  }
}

async function load() {
  if (!mineId.value || !datasetId.value) return
  loading.value = true
  listError.value = null
  try {
    const res = await listHolesApi(mineId.value, {
      datasetId: datasetId.value,
      keyword: keyword.value || undefined,
      page: page.value,
      size: size.value,
    })
    holes.value = res.items
    total.value = res.total
  } catch (e) {
    listError.value = presentError(e, '钻孔列表加载失败')
  } finally {
    loading.value = false
  }
}

function changeDataset(id: number) {
  datasetId.value = id
  page.value = 1
  if (view.value === 'list') load()
}

function search() {
  page.value = 1
  load()
}

function changePage(p: number) {
  page.value = p
  load()
}

function openDetail(h: HoleView) {
  router.push({ name: 'geo-hole-detail', params: { id: String(h.id) } })
}

async function confirmCreateDataset() {
  if (!mineId.value) return
  if (!newCode.value.trim() || !newName.value.trim()) {
    toast({ title: '请填写编码和名称', variant: 'error' })
    return
  }
  creating.value = true
  try {
    const d = await createDatasetApi(mineId.value, {
      code: newCode.value.trim(),
      name: newName.value.trim(),
      datasetType: 'drillhole',
      elementCodes: ['Au', 'Ag', 'Cu', 'TFe'],
    })
    toast({ title: '已建库', description: d.code, variant: 'success' })
    createOpen.value = false
    newCode.value = ''
    newName.value = ''
    await loadDatasets()
  } catch (e) {
    toast({ title: '建库失败', description: toastText(e, '建库失败'), variant: 'error' })
  } finally {
    creating.value = false
  }
}
</script>

<template>
  <!--
    满屏布局：三维/列表两种视图都锁一屏（lg:h-full 参照布局层剩余高度），
    三维画布撑满卡片、列表表格在卡片内滚动且分页固定在底部；移动端仍按文档流自然高度。
  -->
  <PageSection
    title="钻孔库总览"
    description="默认三维总览：整库钻孔的空间分布、孔深与偏移一眼看清，可量距离/面积/体积；切到列表做逐孔检索与录入。"
    bare
    class="flex min-h-0 flex-col overflow-hidden lg:h-full"
  >
    <template #icon>
      <Drill class="h-5 w-5 text-primary" />
    </template>

    <template #actions>
      <div class="flex flex-wrap items-center gap-2">
        <!-- 视图切换：三维总览（默认）/ 列表。两侧都能一键互切，入口只有一个，不藏在菜单里 -->
        <div class="flex overflow-hidden rounded-md border border-border">
          <button
            class="flex h-7 items-center gap-1 px-2 text-xs transition-colors"
            :class="view === '3d' ? 'bg-primary text-primary-foreground' : 'bg-card text-muted-foreground hover:bg-muted'"
            :aria-pressed="view === '3d'"
            @click="switchView('3d')"
          >
            <Boxes class="h-3.5 w-3.5" />
            三维总览
          </button>
          <button
            class="flex h-7 items-center gap-1 border-l border-border px-2 text-xs transition-colors"
            :class="view === 'list' ? 'bg-primary text-primary-foreground' : 'bg-card text-muted-foreground hover:bg-muted'"
            :aria-pressed="view === 'list'"
            @click="switchView('list')"
          >
            <List class="h-3.5 w-3.5" />
            列表
          </button>
        </div>
        <Badge v-if="view === 'list'" variant="outline">共 {{ total }} 孔</Badge>
        <Button
          v-if="view === 'list'"
          variant="outline"
          size="sm"
          :disabled="loading || mineLoading"
          @click="load()"
        >
          <RefreshCw class="h-3.5 w-3.5" :class="loading ? 'animate-spin' : ''" />
          刷新
        </Button>
        <Button
          v-if="canUpdateMapping"
          size="sm"
          @click="router.push({ name: 'geo-hole-mapping' })"
        >
          建库与字段映射
        </Button>
      </div>
    </template>

    <!-- 错误提示 -->
    <div
      v-if="mineError || listError"
      class="mx-6 mt-4 shrink-0 rounded-lg border border-destructive/40 bg-destructive/5 px-3 py-2 text-sm text-destructive"
    >
      <p class="flex items-center gap-1.5 font-medium">
        <TriangleAlert class="h-4 w-4" />
        {{ (mineError || listError)?.hint?.title || '加载失败' }}
      </p>
      <p class="mt-1">{{ (mineError || listError)?.message }}</p>
      <p v-if="(mineError || listError)?.hint?.hint" class="mt-1 text-xs opacity-90">
        {{ (mineError || listError)?.hint?.hint }}
      </p>
    </div>

    <!-- 数据集选择条：三维定高时属于固定栏，别被 flex 压扁 -->
    <div class="flex shrink-0 flex-wrap items-center gap-2 border-b border-border px-6 py-3">
      <span class="text-xs text-muted-foreground">钻孔库</span>
      <select
        class="h-7 rounded-md border border-border bg-card px-2 text-xs"
        :value="datasetId"
        :disabled="!datasets.length"
        @change="changeDataset(Number(($event.target as HTMLSelectElement).value))"
      >
        <option v-if="!datasets.length" :value="0">暂无钻孔库</option>
        <option v-for="d in datasets" :key="d.id" :value="d.id">
          {{ d.name }}（{{ datasetTypeLabel(d.datasetType) }}）
        </option>
      </select>
      <template v-if="view === 'list'">
        <Input
          v-model="keyword"
          class="h-7 w-40 text-xs"
          placeholder="搜索孔号"
          @keyup.enter="search"
        />
        <Button size="sm" variant="ghost" class="h-7 px-2 text-xs" @click="search">搜索</Button>
      </template>
      <span v-else class="text-xs text-muted-foreground">
        三维视图 · 孔号搜索与定位在右侧面板（支持吸附孔口/孔底的测量）
      </span>

      <div class="ml-auto flex items-center gap-2">
        <span v-if="mineId" class="text-xs text-muted-foreground">矿山 #{{ mineId }}</span>
        <Button
          v-if="canCreateHole && datasetId"
          size="sm"
          @click="router.push({ name: 'geo-hole-detail', params: { id: 'new' } })"
        >
          <Plus class="h-3.5 w-3.5" />
          录入钻孔
        </Button>
      </div>
    </div>

    <!-- 内容区：两种视图都占满剩余高度；三维画布撑满、列表表格内部滚动 -->
    <div class="flex min-h-0 flex-1 flex-col overflow-hidden px-6 pb-3 pt-2">
      <!-- 无库时引导建库 -->
      <EmptyState
        v-if="!datasets.length && !loading"
        title="还没有钻孔库"
        :description="canUpdateMapping ? '点下方按钮新建一个钻孔库，之后即可录入钻孔。' : '当前账号没有建库权限，请联系管理员。'"
      >
        <template #action>
          <Button v-if="canUpdateMapping" size="sm" @click="createOpen = true">
            <Plus class="h-3.5 w-3.5" />
            新建钻孔库
          </Button>
        </template>
      </EmptyState>

      <!-- 三维总览（默认视图）：一次取全库，自带搜索定位与测量；fill 让它撑满剩余高度 -->
      <HoleOverview3D
        v-else-if="view === '3d'"
        fill
        class="min-h-0 flex-1"
        :mine-id="mineId"
        :dataset-id="datasetId"
        @open-hole="openHoleDetail"
      />

      <div v-else-if="holes.length" class="min-h-0 flex-1 overflow-hidden">
        <Table container-class="h-full">
          <TableHeader class="sticky top-0 z-10 bg-card">
            <TableRow>
              <TableHead class="w-28 whitespace-nowrap">孔号</TableHead>
              <TableHead class="w-20 whitespace-nowrap">孔别</TableHead>
              <TableHead class="whitespace-nowrap">孔口坐标</TableHead>
              <TableHead class="w-24 whitespace-nowrap">孔深</TableHead>
              <TableHead class="w-24 whitespace-nowrap">方位角</TableHead>
              <TableHead class="w-24 whitespace-nowrap">倾角</TableHead>
              <TableHead class="w-32 whitespace-nowrap">开孔日期</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow
              v-for="h in holes"
              :key="h.id"
              class="cursor-pointer"
              @click="openDetail(h)"
            >
              <TableCell>
                <span class="font-mono text-xs font-medium">{{ h.holeNo }}</span>
              </TableCell>
              <TableCell>
                <span class="text-xs text-muted-foreground">{{ holeTypeLabel(h.holeType) }}</span>
              </TableCell>
              <TableCell>
                <span class="font-mono text-xs text-muted-foreground">{{
                  formatCollar(h.collar)
                }}</span>
              </TableCell>
              <TableCell class="tabular-nums">{{ formatDepth(h.depthMax) }}</TableCell>
              <TableCell class="tabular-nums">{{ h.azimuth.toFixed(1) }}°</TableCell>
              <TableCell class="tabular-nums">{{ h.dip.toFixed(1) }}°</TableCell>
              <TableCell>
                <span class="text-xs tabular-nums text-muted-foreground">
                  {{ h.drilledAt ? h.drilledAt.slice(0, 10) : '—' }}
                </span>
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>

      <EmptyState v-else-if="!loading" title="没有钻孔" description="当前钻孔库还没有钻孔，点右上角「录入钻孔」开始。" />

      <div v-if="view === 'list' && totalPages > 1" class="flex shrink-0 justify-center border-t border-border py-3">
        <Pagination :page="page" :total-pages="totalPages" @update:page="changePage" />
      </div>
    </div>

    <!-- 内联建库 -->
    <DialogRoot v-model:open="createOpen">
      <DialogContent class="max-w-sm">
        <DialogTitle>新建钻孔库</DialogTitle>
        <DialogDescription>
          一矿一个钻孔库。元素清单先用常见组合（Au/Ag/Cu/TFe），后续可在字段映射里补充。
        </DialogDescription>
        <div class="mt-4 space-y-3">
          <label class="block text-sm">
            <span class="text-muted-foreground">库编码</span>
            <Input v-model="newCode" class="mt-1" maxlength="32" placeholder="DB-01" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">库名称</span>
            <Input v-model="newName" class="mt-1" maxlength="128" placeholder="主矿钻孔库" />
          </label>
        </div>
        <div class="mt-5 flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="createOpen = false">取消</Button>
          <Button size="sm" :disabled="creating || !newCode.trim() || !newName.trim()" @click="confirmCreateDataset">
            {{ creating ? '建库中…' : '确认建库' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>
  </PageSection>
</template>
