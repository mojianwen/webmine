<script setup lang="ts">
/**
 * 巷道断面列表（PG-61 / API-138 检索、API-139 改断面、API-140 拱部实测点内插）
 *
 * 这一页解决的是"断面录进来了，怎么核对和修"：
 *   ① 列表跨导线展示，按巷道/类型/闭合/内插筛选；
 *   ② 选中一行就在右侧画剖面示意图——图是这一页的主体，不是装饰；
 *   ③ 三心拱这类无法参数化的断面，用**实测点内插**生成（老莫定的 C 方案：
 *      不拍院所系数，只认现场量到的点）。
 *
 * 三条不能让步的口径：
 *   - UI-69：中心偏移（center_offset）的输入框不得单独存在，旁边必须有随输入重绘的
 *     剖面图，且图上必须标中线 V=0、底板线 V=offset、偏移箭头与面积。只给输入框判不合格。
 *   - 面积永远以服务端返回值为准。前端不做"面积 = 宽×高"这类本地推算后回填——
 *     内插出的曲线面积没有解析式，本地凑一个数只会制造第二套真相。
 *   - pointsAvailable=false 的断面**不画图**。半圆拱用宽高反推矩形能画出一个"看着正常"
 *     的图，但形状是错的；宁可显示"该断面无点列，请重新生成"。
 */
import { computed, onMounted, reactive, ref } from 'vue'
import {
  Archive,
  CircleCheck,
  CircleSlash,
  Pencil,
  RefreshCw,
  Ruler,
  Search,
  Sparkles,
  TriangleAlert,
} from 'lucide-vue-next'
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
  interpolateArchApi,
  listTraversesApi,
  searchSectionsApi,
  updateSectionApi,
  type InterpolateArchResult,
  type SectionFilter,
  type SectionView,
  type TraverseView,
} from '../api/survey'
import { useMine } from '../composables/useMine'
import { presentError, type PresentedError } from '../lib/apiError'
import {
  ARCH_DEFAULT_SAMPLES,
  CENTER_OFFSET_LIMIT,
  SECTION_TYPE_LABEL,
  SECTION_TYPE_OPTIONS,
  SOURCE_MODE_LABEL,
  checkArchKeyPoints,
  fmt2,
  fmt3,
  fmtDist,
  frameSection,
} from '../lib/survey'
import { hasPermission } from '../stores/session'

const { mineId, error: mineError, ensureMine } = useMine()
const canWrite = computed(() => hasPermission('survey:section:update'))

/**
 * requireMine 取当前矿山 id；取不到返回 null 并让调用方直接退出。
 *
 * 不写成 `mineId.value ?? 0`：0 会被后端当成"没带矿山"，错误信息变成
 * "记录不存在或不属于该矿山"，而真实原因是"这个人一个矿山都没授权"。
 * 两种情况处置完全不同，不能糊成一个。
 */
async function requireMine(): Promise<number | null> {
  if (!(await ensureMine())) return null
  const id = mineId.value
  return id !== null && id > 0 ? id : null
}

// ===== 列表 =====

const keyword = ref('')
const typeFilter = ref('')
const closedFilter = ref('')
const interpFilter = ref('')
const page = ref(1)
const pageSize = 20
const items = ref<SectionView[]>([])
const total = ref(0)
const loading = ref(false)
const pageError = ref<PresentedError | null>(null)
const selectedId = ref<number | null>(null)

const totalPages = computed(() => Math.max(1, Math.ceil(total.value / pageSize)))
const selected = computed(() => items.value.find((s) => s.id === selectedId.value) ?? null)

/** 布尔筛选："不筛"要真的不传，不能拿 false 当默认（否则默认只显示未闭合断面）。 */
function triState(v: string): boolean | undefined {
  if (v === 'true') return true
  if (v === 'false') return false
  return undefined
}

async function load() {
  loading.value = true
  pageError.value = null
  try {
    const mid = await requireMine()
    if (mid === null) return
    const f: SectionFilter = {
      keyword: keyword.value,
      sectionType: typeFilter.value || undefined,
      isClosed: triState(closedFilter.value),
      isInterpolated: triState(interpFilter.value),
      limit: pageSize,
      offset: (page.value - 1) * pageSize,
    }
    const res = await searchSectionsApi(mid, f)
    items.value = res.items
    total.value = res.total
    // 选中项要跟着刷新后的列表走：只改中心偏移时返回的行会变，若还拿着旧对象，
    // 图上画的会是改之前的形状，用户会以为保存没生效。
    if (selectedId.value !== null) {
      const fresh = items.value.find((s) => s.id === selectedId.value)
      if (fresh) selectedId.value = fresh.id
      else selectedId.value = items.value[0]?.id ?? null
    } else if (items.value.length > 0) {
      selectedId.value = items.value[0].id
    }
  } catch (e) {
    pageError.value = presentError(e, '断面列表加载失败')
  } finally {
    loading.value = false
  }
}

function applyFilter() {
  page.value = 1
  void load()
}

function resetFilter() {
  keyword.value = ''
  typeFilter.value = ''
  closedFilter.value = ''
  interpFilter.value = ''
  page.value = 1
  void load()
}

function goPage(p: number) {
  if (p < 1 || p > totalPages.value || p === page.value) return
  page.value = p
  void load()
}

// ===== 剖面示意图 =====

const frame = computed(() => {
  const s = selected.value
  if (!s || !s.pointsAvailable || !s.points || s.points.length < 3) return null
  return frameSection(s.points, { width: 360, height: 240, pad: 34 })
})

/** 底板线在屏幕上的 y（V = centerOffset 那条线）。 */
const floorY = computed(() => frame.value?.bottomY ?? 0)

/** 偏移箭头：从 V=0 指向底板。offset=0 时不画。 */
const offsetArrow = computed(() => {
  const f = frame.value
  const s = selected.value
  if (!f || !s) return null
  if (Math.abs(s.centerOffset) < 1e-9) return null
  // 箭头画在轮廓左侧外侧，避免压在图形上。
  const x = Math.max(f.centerX - 26, 10)
  return { x, fromY: f.zeroY, toY: floorY.value, down: s.centerOffset < 0 }
})

// ===== 内插三心拱 =====

const archOpen = ref(false)
const archTraverses = ref<TraverseView[]>([])
const archError = ref<PresentedError | null>(null)
const archResult = ref<InterpolateArchResult | null>(null)
const archBusy = ref(false)

const archForm = reactive({
  traverseId: '' as string,
  station: '',
  sectionNo: '',
  width: '',
  wallHeight: '',
  samples: String(ARCH_DEFAULT_SAMPLES),
  centerOffset: '',
})

/**
 * 实测点用**字符串**承接。
 *
 * <Input type="number"> 配 v-model 会被 Vue 强制转成 number（vModelText 见
 * type=number 即 castToNumber）：空值变 ''、写一半的 "-" 变 NaN，随后的 .trim()
 * 直接抛异常把整页打白。所以这些框一律 type="text" inputmode="decimal"。
 */
const archPoints = ref<Array<{ u: string; v: string }>>([
  { u: '', v: '' },
  { u: '', v: '' },
])

const archFrame = computed(() => {
  const pts = archResult.value?.section.points
  if (!pts || pts.length < 3) return null
  return frameSection(pts, { width: 360, height: 240, pad: 34 })
})

const archKeyError = computed(() => {
  const w = numOrNull(archForm.width)
  const h1 = numOrNull(archForm.wallHeight)
  if (w === null) return '请填净宽'
  if (h1 === null) return '请填直墙高'
  const pts = parseKeyPoints()
  if (typeof pts === 'string') return pts
  return checkArchKeyPoints(w, h1, pts)
})

/** 解析实测点：返回点列或错误文案。空行忽略。 */
function parseKeyPoints(): Array<[number, number]> | string {
  const out: Array<[number, number]> = []
  for (let i = 0; i < archPoints.value.length; i++) {
    const ru = String(archPoints.value[i].u ?? '').trim()
    const rv = String(archPoints.value[i].v ?? '').trim()
    if (ru === '' && rv === '') continue
    if (ru === '' || rv === '') return `第 ${i + 1} 行的 U 与 V 要同时填（缺一个就不是一个点）`
    const u = Number(ru)
    const v = Number(rv)
    if (!Number.isFinite(u) || !Number.isFinite(v)) return `第 ${i + 1} 行不是有效数字`
    out.push([u, v])
  }
  if (out.length === 0) return '至少填 1 个拱部实测点'
  return out
}

async function openArchDialog() {
  archOpen.value = true
  archError.value = null
  archResult.value = null
  archForm.traverseId = selected.value?.traverseId ? String(selected.value.traverseId) : ''
  archForm.station = selected.value?.station !== null && selected.value?.station !== undefined
    ? String(selected.value.station)
    : ''
  archForm.sectionNo = ''
  archForm.width = selected.value?.width ? String(selected.value.width) : ''
  archForm.wallHeight = ''
  archForm.samples = String(ARCH_DEFAULT_SAMPLES)
  archForm.centerOffset = ''
  archPoints.value = [
    { u: '', v: '' },
    { u: '', v: '' },
  ]
  const mid = await requireMine()
  if (mid === null) return
  try {
    archTraverses.value = await listTraversesApi(mid)
  } catch (e) {
    archError.value = presentError(e, '导线列表加载失败')
  }
}

function addArchPoint() {
  if (archPoints.value.length >= 8) return
  archPoints.value.push({ u: '', v: '' })
}

function removeArchPoint(i: number) {
  if (archPoints.value.length <= 1) return
  archPoints.value.splice(i, 1)
}

/** 把实测点按"拱顶 + 一侧拱腰"的常见形状快速填入（只是省打字，不改任何系数）。 */
function fillSampleShape() {
  const w = numOrNull(archForm.width)
  if (w === null || w <= 0) {
    archError.value = { message: '先填净宽，再套用示例点位', code: -1 }
    return
  }
  const h1 = numOrNull(archForm.wallHeight) ?? 0
  // 示例只是"常见的量测位置"：拱顶 + 两侧拱腰（U=±B/4）。
  // 高度给的是占位值，必须由用户改成实测值——否则就成了本页最反对的"拍系数"。
  archPoints.value = [
    { u: '0', v: fmt3(h1 + w / 3) },
    { u: fmt3(w / 4), v: fmt3(h1 + w / 4) },
    { u: fmt3(-w / 4), v: fmt3(h1 + w / 4) },
  ]
  archResult.value = null
}

function archBody(dryRun: boolean) {
  const pts = parseKeyPoints()
  if (typeof pts === 'string') throw new Error(pts)
  const w = numOrNull(archForm.width)
  const h1 = numOrNull(archForm.wallHeight)
  const station = numOrNull(archForm.station)
  if (w === null) throw new Error('请填净宽')
  if (h1 === null) throw new Error('请填直墙高')
  if (station === null) throw new Error('请填桩号（断面沿导线定位用）')
  const tid = Number(archForm.traverseId)
  if (!Number.isFinite(tid) || tid <= 0) throw new Error('请选择导线')
  const off = numOrNull(archForm.centerOffset)
  return {
    traverseId: tid,
    station,
    sectionNo: archForm.sectionNo.trim() || undefined,
    width: w,
    wallHeight: h1,
    keyPoints: pts,
    samples: Number(archForm.samples) || ARCH_DEFAULT_SAMPLES,
    centerOffset: off ?? undefined,
    dryRun,
  }
}

async function previewArch() {
  archError.value = null
  archBusy.value = true
  try {
    const mid = await requireMine()
    if (mid === null) return
    const body = archBody(true)
    // 预览走**服务端同一段代码**，只是 dryRun 不落库。
    // 前端自己再实现一遍 Hermite 只会得到"两套实现互相印证"的假通过。
    archResult.value = await interpolateArchApi(mid, body)
  } catch (e) {
    archResult.value = null
    archError.value = presentError(e, '预览失败')
  } finally {
    archBusy.value = false
  }
}

async function saveArch() {
  archError.value = null
  archBusy.value = true
  try {
    const mid = await requireMine()
    if (mid === null) return
    const body = archBody(false)
    const res = await interpolateArchApi(mid, body)
    toast({
      title: `断面 ${res.section.sectionNo} 已生成`,
      description: `面积 ${fmt2(res.section.area)} m²，拱顶升高 ${fmt3(res.crownRise)} m`,
    })
    archOpen.value = false
    await load()
    selectedId.value = res.section.id
  } catch (e) {
    archError.value = presentError(e, '保存失败')
  } finally {
    archBusy.value = false
  }
}

// ===== 改中心偏移（UI-69）=====

const editOpen = ref(false)
const editTarget = ref<SectionView | null>(null)
const editOffset = ref('')
const editError = ref<PresentedError | null>(null)
const editBusy = ref(false)

const editFrame = computed(() => {
  const t = editTarget.value
  if (!t || !t.pointsAvailable || !t.points || t.points.length < 3) return null
  const nv = numOrNull(editOffset.value)
  // 平移预览：localPoints 里存的是**已含旧偏移**的坐标，所以按差值平移，
  // 不是把新值再叠加一次（叠加会让断面在图上跳两倍距离）。
  const dv = nv === null ? 0 : nv - t.centerOffset
  const shifted = t.points.map(([u, v]) => [u, v + dv] as [number, number])
  return frameSection(shifted, { width: 360, height: 240, pad: 34 })
})

const editOffsetError = computed(() => {
  const nv = numOrNull(editOffset.value)
  if (nv === null) return '中心偏移必须是数字（0 表示中线即底板）'
  const t = editTarget.value
  if (t && t.width > 0 && Math.abs(nv) >= t.width / 2) {
    return `|${fmt3(nv)}| 必须小于净宽的一半（${fmt3(t.width / 2)} m），否则断面已经移出巷道`
  }
  if (Math.abs(nv) > CENTER_OFFSET_LIMIT) {
    return `中心偏移不得超出 ±${CENTER_OFFSET_LIMIT} m`
  }
  return null
})

function openEdit(s: SectionView) {
  editTarget.value = s
  editOffset.value = String(s.centerOffset)
  editError.value = null
  editOpen.value = true
}

async function saveEdit() {
  const t = editTarget.value
  if (!t) return
  if (editOffsetError.value) return
  editBusy.value = true
  editError.value = null
  try {
    const mid = await requireMine()
    if (mid === null) return
    const off = numOrNull(editOffset.value)
    const res = await updateSectionApi(mid, t.id, {
      version: t.version,
      centerOffset: off ?? undefined,
    })
    toast({ title: `${res.sectionNo} 已更新`, description: `面积 ${fmt2(res.area)} m²（服务端重算）` })
    editOpen.value = false
    await load()
    selectedId.value = res.id
  } catch (e) {
    editError.value = presentError(e, '保存失败')
  } finally {
    editBusy.value = false
  }
}

// ===== 工具 =====

/** 字符串转数字：空串/非数字返回 null（"没填"与"填了 0"必须分开）。 */
function numOrNull(v: string | number | null | undefined): number | null {
  const s = String(v ?? '').trim()
  if (s === '') return null
  const n = Number(s)
  return Number.isFinite(n) ? n : null
}

function statusOf(s: SectionView) {
  if (!s.isClosed) return { text: '未闭合', cls: 'text-red-600' }
  if (s.isInterpolated) return { text: '内插', cls: 'text-amber-600' }
  if (s.isActual) return { text: '实测', cls: 'text-emerald-600' }
  return { text: '设计', cls: 'text-muted-foreground' }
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
      title="巷道断面"
      description="断面按巷道归集；三心拱等无法参数化的类型用实测点内插生成。面积一律由服务端重算。"
      class="flex min-h-0 flex-1 flex-col overflow-hidden"
    >
      <template #icon><Ruler class="size-5 text-primary" /></template>
      <template #actions>
        <Button v-if="canWrite" size="sm" @click="openArchDialog">
          <Sparkles class="mr-1 size-3.5" />内插三心拱
        </Button>
        <Button variant="outline" size="sm" :disabled="loading" @click="load">
          <RefreshCw class="mr-1 size-3.5" :class="{ 'animate-spin': loading }" />刷新
        </Button>
      </template>

      <div v-if="pageError" class="m-4 shrink-0 rounded-lg border border-red-500/40 bg-red-500/10 p-3 text-sm">
        {{ pageError.message }}
      </div>

      <!-- 筛选条 -->
      <div class="flex shrink-0 flex-wrap items-end gap-2 border-b border-border p-3">
        <div class="relative">
          <Search class="pointer-events-none absolute top-2 left-2 size-3.5 text-muted-foreground" />
          <Input
            v-model="keyword"
            class="h-8 w-56 pl-7 text-xs"
            placeholder="断面编号 / 巷道名 / 导线编号"
            @keyup.enter="applyFilter"
          />
        </div>
        <select
          v-model="typeFilter"
          class="h-8 rounded-md border border-border bg-background px-2 text-xs"
          @change="applyFilter"
        >
          <option v-for="o in SECTION_TYPE_OPTIONS" :key="o.value" :value="o.value">{{ o.label }}</option>
        </select>
        <select
          v-model="closedFilter"
          class="h-8 rounded-md border border-border bg-background px-2 text-xs"
          @change="applyFilter"
        >
          <option value="">闭合性：全部</option>
          <option value="true">仅已闭合</option>
          <option value="false">仅未闭合</option>
        </select>
        <select
          v-model="interpFilter"
          class="h-8 rounded-md border border-border bg-background px-2 text-xs"
          @change="applyFilter"
        >
          <option value="">生成方式：全部</option>
          <option value="false">仅实测/支距</option>
          <option value="true">仅内插</option>
        </select>
        <Button variant="outline" size="sm" @click="applyFilter">查询</Button>
        <Button variant="ghost" size="sm" @click="resetFilter">重置</Button>
        <span class="ml-auto text-xs text-muted-foreground">共 {{ total }} 条</span>
      </div>

      <div class="grid min-h-0 flex-1 gap-4 overflow-hidden p-3 lg:grid-cols-12 lg:grid-rows-1">
        <!-- ===== 左：断面表 ===== -->
        <div class="flex min-h-0 flex-col lg:col-span-8">
          <EmptyState
            v-if="!loading && items.length === 0"
            title="还没有断面"
            description="断面的来源有三条：PG-60 录支距自动生成、本页内插三心拱、或批量导入支距表。"
            class="my-6"
          />
          <div v-else class="min-h-0 flex-1 overflow-hidden rounded-lg border border-border">
            <Table container-class="h-full">
              <TableHeader class="sticky top-0 z-10 bg-card">
                <TableRow>
                  <TableHead class="h-9 whitespace-nowrap text-xs">断面编号</TableHead>
                  <TableHead class="h-9 whitespace-nowrap text-xs">巷道</TableHead>
                  <TableHead class="h-9 whitespace-nowrap text-right text-xs">桩号 m</TableHead>
                  <TableHead class="h-9 whitespace-nowrap text-xs">类型</TableHead>
                  <TableHead class="h-9 whitespace-nowrap text-right text-xs">面积 m²</TableHead>
                  <TableHead class="h-9 whitespace-nowrap text-right text-xs">周长 m</TableHead>
                  <TableHead class="h-9 whitespace-nowrap text-xs">状态</TableHead>
                  <TableHead class="h-9 w-16 whitespace-nowrap text-xs">操作</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                <TableRow
                  v-for="s in items"
                  :key="s.id"
                  class="cursor-pointer text-xs"
                  :class="s.id === selectedId ? 'bg-primary/10' : ''"
                  @click="selectedId = s.id"
                >
                  <TableCell class="py-1.5 font-medium">{{ s.sectionNo }}</TableCell>
                  <TableCell class="py-1.5 text-muted-foreground">{{ s.tunnelName || '—' }}</TableCell>
                  <TableCell class="py-1.5 text-right tabular-nums">{{ fmtDist(s.station) }}</TableCell>
                  <TableCell class="py-1.5">
                    <Badge variant="outline">{{ SECTION_TYPE_LABEL[s.sectionType] ?? s.sectionType }}</Badge>
                  </TableCell>
                  <TableCell class="py-1.5 text-right tabular-nums">{{ fmt2(s.area) }}</TableCell>
                  <TableCell class="py-1.5 text-right tabular-nums">{{ fmt2(s.perimeter) }}</TableCell>
                  <TableCell class="py-1.5">
                    <span :class="statusOf(s).cls">{{ statusOf(s).text }}</span>
                  </TableCell>
                  <TableCell class="py-1.5">
                    <Button
                      v-if="canWrite"
                      variant="ghost"
                      size="sm"
                      class="h-7 px-1.5"
                      title="改中心偏移"
                      :disabled="!s.pointsAvailable"
                      @click.stop="openEdit(s)"
                    >
                      <Pencil class="size-3.5" />
                    </Button>
                  </TableCell>
                </TableRow>
              </TableBody>
            </Table>
          </div>

          <div v-if="totalPages > 1" class="mt-3 flex shrink-0 justify-end">
            <Pagination :page="page" :total-pages="totalPages" @update:page="goPage" />
          </div>
        </div>

        <!-- ===== 右：剖面示意图（UI-69 四要素）===== -->
        <div class="min-h-0 overflow-y-auto lg:col-span-4">
          <div class="rounded-lg border border-border">
            <div class="flex items-center justify-between border-b border-border px-3 py-2 text-xs">
              <span class="font-medium">剖面示意图</span>
              <span v-if="selected" class="text-muted-foreground">{{ selected.sectionNo }}</span>
            </div>

            <div v-if="!selected" class="p-6 text-center text-xs text-muted-foreground">
              在左侧选一条断面
            </div>

            <div v-else-if="!frame" class="p-5 text-xs text-muted-foreground">
              <Archive class="mb-2 size-5" />
              <p class="font-medium text-foreground">该断面没有存轮廓点列</p>
              <p class="mt-1 leading-relaxed">
                这是 M5-3 之前生成的历史数据，只记了支距与面积。为避免用宽高凑出一个"看着对、
                其实形状错"的图，这里不画。请到 PG-60 重新录一组支距，或用内插三心拱重建。
              </p>
            </div>

            <div v-else class="p-3">
              <svg :viewBox="`0 0 360 240`" class="w-full" role="img" aria-label="断面剖面示意图">
                <!-- ① 中线 V=0（水平虚线） -->
                <line
                  :x1="10"
                  :y1="frame.zeroY"
                  :x2="350"
                  :y2="frame.zeroY"
                  stroke="currentColor"
                  stroke-dasharray="4 3"
                  class="text-sky-500"
                  stroke-width="1"
                />
                <text :x="12" :y="frame.zeroY - 4" class="fill-sky-600 text-[9px]">中线 V=0</text>

                <!-- ② 底板线 V=centerOffset（实线） -->
                <line
                  :x1="10"
                  :y1="floorY"
                  :x2="350"
                  :y2="floorY"
                  stroke="currentColor"
                  class="text-amber-600"
                  stroke-width="1.5"
                />
                <text :x="12" :y="floorY + 11" class="fill-amber-700 text-[9px]">
                  底板 V={{ fmt3(selected.centerOffset) }} m
                </text>

                <!-- ③ 偏移箭头（0 时不画） -->
                <g v-if="offsetArrow" stroke="currentColor" class="text-amber-600" stroke-width="1.5">
                  <line
                    :x1="offsetArrow.x"
                    :y1="offsetArrow.fromY"
                    :x2="offsetArrow.x"
                    :y2="offsetArrow.toY"
                    marker-end="url(#arrowDown)"
                  />
                </g>
                <defs>
                  <marker id="arrowDown" markerWidth="7" markerHeight="7" refX="3.5" refY="6" orient="auto">
                    <path d="M0,0 L7,0 L3.5,7 z" fill="currentColor" class="text-amber-600" />
                  </marker>
                </defs>
                <text
                  v-if="offsetArrow"
                  :x="offsetArrow.x - 4"
                  :y="(offsetArrow.fromY + offsetArrow.toY) / 2"
                  text-anchor="end"
                  class="fill-amber-700 text-[9px]"
                >
                  {{ selected.centerOffset < 0 ? '下移' : '上移' }} {{ fmt3(Math.abs(selected.centerOffset)) }} m
                </text>

                <!-- ④ 断面轮廓（随偏移整体平移） -->
                <path :d="frame.path" class="fill-primary/15 stroke-primary" stroke-width="1.6" />
                <text
                  :x="frame.centerX"
                  :y="(frame.topY + floorY) / 2"
                  text-anchor="middle"
                  class="fill-foreground text-[10px] font-medium"
                >
                  {{ fmt2(selected.area) }} m²
                </text>
              </svg>

              <!-- UI-69 要求的恒显读数行（3 位小数） -->
              <div class="mt-1 grid grid-cols-2 gap-x-3 gap-y-0.5 border-t border-border pt-2 text-[11px]">
                <span class="text-muted-foreground">
                  底板 V=<span class="tabular-nums text-foreground">{{ fmt3(selected.centerOffset) }}</span> m
                </span>
                <span class="text-muted-foreground">
                  拱顶 V=<span class="tabular-nums text-foreground">{{ fmt3((selected.points?.reduce((m, p) => Math.max(m, p[1]), -Infinity) ?? 0)) }}</span> m
                </span>
                <span class="text-muted-foreground">
                  净宽 <span class="tabular-nums text-foreground">{{ fmt3(selected.width) }}</span> m
                </span>
                <span class="text-muted-foreground">
                  全高 <span class="tabular-nums text-foreground">{{ fmt3(selected.height) }}</span> m
                </span>
                <span class="text-muted-foreground">
                  面积 <span class="tabular-nums text-foreground">{{ fmt2(selected.area) }}</span> m²
                </span>
                <span class="text-muted-foreground">
                  周长 <span class="tabular-nums text-foreground">{{ fmt2(selected.perimeter) }}</span> m
                </span>
              </div>

              <div class="mt-2 flex flex-wrap items-center gap-1.5 text-[11px]">
                <Badge variant="outline">
                  {{ SOURCE_MODE_LABEL[selected.sourceMode] ?? selected.sourceMode }}
                </Badge>
                <span v-if="selected.isClosed" class="inline-flex items-center gap-0.5 text-emerald-600">
                  <CircleCheck class="size-3" />已闭合
                </span>
                <span v-else class="inline-flex items-center gap-0.5 text-red-600">
                  <CircleSlash class="size-3" />未闭合
                </span>
                <span v-if="!selected.traverseCode" class="text-muted-foreground">无关联导线</span>
              </div>
            </div>
          </div>
        </div>
      </div>
    </PageSection>

    <!-- ===== 内插三心拱 ===== -->
    <DialogRoot v-model:open="archOpen">
      <DialogContent class="max-w-3xl">
        <DialogTitle>拱部实测点内插</DialogTitle>
        <DialogDescription class="text-xs">
          只认现场量到的点：系统在相邻实测点之间按"拱顶水平切线 + 拱脚竖直切线"补曲线，
          不套用任何院所系数。三心拱、四心拱等无法参数化的类型都走这条路。
        </DialogDescription>

        <div class="mt-3 grid gap-4 md:grid-cols-2">
          <div class="space-y-2">
            <label class="block text-xs font-medium">导线</label>
            <select
              v-model="archForm.traverseId"
              class="h-8 w-full rounded-md border border-border bg-background px-2 text-xs"
            >
              <option value="">请选择导线</option>
              <option v-for="t in archTraverses" :key="t.id" :value="String(t.id)">
                {{ t.code }} · {{ t.tunnelName }}
              </option>
            </select>

            <div class="grid grid-cols-2 gap-2">
              <div>
                <label class="block text-xs font-medium">桩号 m</label>
                <Input v-model="archForm.station" type="text" inputmode="decimal" class="h-8 text-xs" placeholder="如 50" />
              </div>
              <div>
                <label class="block text-xs font-medium">断面编号（可空）</label>
                <Input v-model="archForm.sectionNo" class="h-8 text-xs" placeholder="自动生成" />
              </div>
              <div>
                <label class="block text-xs font-medium">净宽 B m</label>
                <Input v-model="archForm.width" type="text" inputmode="decimal" class="h-8 text-xs" placeholder="1.0 ~ 12.0" />
              </div>
              <div>
                <label class="block text-xs font-medium">直墙高 h₁ m</label>
                <Input v-model="archForm.wallHeight" type="text" inputmode="decimal" class="h-8 text-xs" placeholder="拱脚高程" />
              </div>
              <div>
                <label class="block text-xs font-medium">中心偏移 m</label>
                <Input v-model="archForm.centerOffset" type="text" inputmode="decimal" class="h-8 text-xs" placeholder="默认 0" />
              </div>
              <div>
                <label class="block text-xs font-medium">每段细分数</label>
                <Input v-model="archForm.samples" type="text" inputmode="numeric" class="h-8 text-xs" />
              </div>
            </div>

            <div class="flex items-center justify-between pt-1">
              <label class="text-xs font-medium">拱部实测点（U 向右为正 / V 向上为正）</label>
              <div class="flex gap-1">
                <Button variant="ghost" size="sm" class="h-6 px-1.5 text-[11px]" @click="fillSampleShape">
                  套用示例点位
                </Button>
                <Button variant="outline" size="sm" class="h-6 px-1.5 text-[11px]" @click="addArchPoint">
                  + 添加
                </Button>
              </div>
            </div>
            <div class="max-h-40 space-y-1 overflow-auto">
              <div v-for="(p, i) in archPoints" :key="i" class="flex items-center gap-1.5">
                <span class="w-6 text-[11px] text-muted-foreground">{{ i + 1 }}</span>
                <Input v-model="p.u" type="text" inputmode="decimal" class="h-7 text-xs" placeholder="U" />
                <Input v-model="p.v" type="text" inputmode="decimal" class="h-7 text-xs" placeholder="V" />
                <Button variant="ghost" size="sm" class="h-7 px-1" @click="removeArchPoint(i)">
                  <CircleSlash class="size-3.5" />
                </Button>
              </div>
            </div>
            <p class="text-[11px] leading-relaxed text-muted-foreground">
              典型填法：拱顶填 U=0 一行；拱腰填 U=±B/4 两行。只填单侧时系统按对称镜像补全并给出提示。
            </p>
          </div>

          <div class="space-y-2">
            <div class="flex items-center justify-between">
              <span class="text-xs font-medium">预览</span>
              <Button size="sm" variant="outline" :disabled="archBusy || !!archKeyError" @click="previewArch">
                <RefreshCw class="mr-1 size-3.5" :class="{ 'animate-spin': archBusy }" />计算预览
              </Button>
            </div>

            <div v-if="archError" class="rounded-md border border-red-500/40 bg-red-500/10 p-2 text-[11px]">
              {{ archError.message }}
            </div>
            <div v-else-if="archKeyError" class="rounded-md border border-border bg-muted/40 p-2 text-[11px] text-muted-foreground">
              {{ archKeyError }}
            </div>

            <div class="rounded-lg border border-border p-2">
              <svg v-if="archFrame" viewBox="0 0 360 240" class="w-full" role="img" aria-label="内插预览">
                <line :x1="10" :y1="archFrame.zeroY" :x2="350" :y2="archFrame.zeroY"
                      stroke="currentColor" stroke-dasharray="4 3" class="text-sky-500" stroke-width="1" />
                <line :x1="10" :y1="archFrame.bottomY" :x2="350" :y2="archFrame.bottomY"
                      stroke="currentColor" class="text-amber-600" stroke-width="1.5" />
                <path :d="archFrame.path" class="fill-primary/15 stroke-primary" stroke-width="1.6" />
                <text :x="archFrame.centerX" :y="(archFrame.topY + archFrame.bottomY) / 2"
                      text-anchor="middle" class="fill-foreground text-[10px] font-medium">
                  {{ fmt2(archResult?.section.area) }} m²
                </text>
              </svg>
              <div v-else class="flex h-[240px] items-center justify-center text-xs text-muted-foreground">
                填好参数后点「计算预览」
              </div>
            </div>

            <div v-if="archResult" class="grid grid-cols-2 gap-x-3 gap-y-0.5 text-[11px]">
              <span class="text-muted-foreground">
                拱顶升高 <span class="tabular-nums text-foreground">{{ fmt3(archResult.crownRise) }}</span> m
              </span>
              <span class="text-muted-foreground">
                拱腰升高 <span class="tabular-nums text-foreground">{{ fmt3(archResult.haunchRise) }}</span> m
              </span>
              <span class="text-muted-foreground">
                面积 <span class="tabular-nums text-foreground">{{ fmt2(archResult.section.area) }}</span> m²
              </span>
              <span class="text-muted-foreground">
                周长 <span class="tabular-nums text-foreground">{{ fmt2(archResult.section.perimeter) }}</span> m
              </span>
            </div>

            <ul v-if="archResult?.warnings?.length" class="space-y-1">
              <li v-for="(w, i) in archResult.warnings" :key="i"
                  class="rounded-md border border-amber-500/40 bg-amber-500/10 p-2 text-[11px]">
                {{ w }}
              </li>
            </ul>
            <p v-if="archResult" class="text-[11px] text-muted-foreground">
              预览不落库；面积以保存后返回值为准（两者同源，正常情况完全一致）。
            </p>
          </div>
        </div>

        <div class="mt-4 flex justify-end gap-2">
          <Button variant="outline" @click="archOpen = false">取消</Button>
          <Button :disabled="archBusy || !!archKeyError || !archResult" @click="saveArch">
            保存断面
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>

    <!-- ===== 改中心偏移（UI-69）===== -->
    <DialogRoot v-model:open="editOpen">
      <DialogContent class="max-w-2xl">
        <DialogTitle>改断面中心偏移</DialogTitle>
        <DialogDescription class="text-xs">
          BR-35：center_offset 不是"平移图形"，而是移动坐标原点。−1 表示中线在底板以上 1 m。
          改完服务端会重算面积并重写世界坐标。
        </DialogDescription>

        <div class="mt-3 grid gap-4 md:grid-cols-2">
          <div class="space-y-2">
            <div class="text-xs text-muted-foreground">
              断面 <span class="font-medium text-foreground">{{ editTarget?.sectionNo }}</span>
              ｜类型 {{ SECTION_TYPE_LABEL[editTarget?.sectionType ?? ''] ?? editTarget?.sectionType }}
            </div>
            <label class="block text-xs font-medium">中心偏移 m（−3.000 ~ +3.000）</label>
            <Input v-model="editOffset" type="text" inputmode="decimal" class="h-8 text-xs" />
            <p v-if="editOffsetError" class="text-[11px] text-red-600">{{ editOffsetError }}</p>
            <div class="rounded-md border border-border bg-muted/40 p-2 text-[11px] leading-relaxed text-muted-foreground">
              负数 = 中线在底板以上（最常见）；正数 = 中线在底板以下；0 = 中线即底板。
              默认值是 −1.000 而不是 0——默认 0 会让第一批数据全部漏偏移。
            </div>
            <div v-if="editError" class="rounded-md border border-red-500/40 bg-red-500/10 p-2 text-[11px]">
              {{ editError.message }}
            </div>
          </div>

          <div class="rounded-lg border border-border p-2">
            <svg v-if="editFrame" viewBox="0 0 360 240" class="w-full" role="img" aria-label="偏移预览">
              <line :x1="10" :y1="editFrame.zeroY" :x2="350" :y2="editFrame.zeroY"
                    stroke="currentColor" stroke-dasharray="4 3" class="text-sky-500" stroke-width="1" />
              <text :x="12" :y="editFrame.zeroY - 4" class="fill-sky-600 text-[9px]">中线 V=0</text>
              <line :x1="10" :y1="editFrame.bottomY" :x2="350" :y2="editFrame.bottomY"
                    stroke="currentColor" class="text-amber-600" stroke-width="1.5" />
              <text :x="12" :y="editFrame.bottomY + 11" class="fill-amber-700 text-[9px]">
                底板 V={{ fmt3(numOrNull(editOffset)) }} m
              </text>
              <path :d="editFrame.path" class="fill-primary/15 stroke-primary" stroke-width="1.6" />
              <text :x="editFrame.centerX" :y="(editFrame.topY + editFrame.bottomY) / 2"
                    text-anchor="middle" class="fill-foreground text-[10px] font-medium">
                {{ fmt2(editTarget?.area) }} m²（平移不改面积）
              </text>
            </svg>
            <div v-else class="flex h-[240px] items-center justify-center p-3 text-center text-xs text-muted-foreground">
              该断面没有轮廓点列，无法预览偏移效果
            </div>
          </div>
        </div>

        <div class="mt-4 flex justify-end gap-2">
          <Button variant="outline" @click="editOpen = false">取消</Button>
          <Button :disabled="editBusy || !!editOffsetError" @click="saveEdit">保存</Button>
        </div>
      </DialogContent>
    </DialogRoot>
  </div>
</template>
