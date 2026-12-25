<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ArrowLeft, Route, TriangleAlert } from 'lucide-vue-next'
import {
  Badge,
  Button,
  PageSection,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@mo/components'
import {
  getHoleDetailApi,
  getHoleTrajectoryApi,
  listDatasetsApi,
  type DatasetView,
  type HoleDetail,
  type TrajectoryResult,
} from '../api/geo'
import { presentError, type PresentedError } from '../lib/apiError'
import {
  formatCollar,
  formatDepth,
  formatGrade,
  holeTypeLabel,
  trajectoryMethodLabel,
} from '../lib/geo'
import { useMine } from '../composables/useMine'
import HoleFormDialog from './HoleFormDialog.vue'
import HoleTrajectory3D from '../components/HoleTrajectory3D.vue'

/**
 * 单孔详情（PG-22 / API 单孔详情 + 轨迹）。
 *
 * 版面顺序（自上而下）：轨迹三维 → 孔口信息 → 轨迹推算 → 测斜表 → 样品表。
 * 三维放头部是为了"先看空间形态、再读数"：孔口坐标、方位倾角这些数字，对着三维看
 * 比对着表格看快得多；反过来先读 8 个数字再看图，注意力已经被数字分散了。
 *
 * 路由 /geo/holes/:id，id 为 'new' 时是录入钻孔（本页内联表单）。
 */

const route = useRoute()
const router = useRouter()
const { mineId, error: mineError, ensureMine } = useMine()

const id = computed(() => String(route.params.id ?? ''))
const isNew = computed(() => id.value === 'new')

/**
 * 孔 ID 必须是正整数。
 *
 * 这不只是"防御脏输入"：PG-22 的 path 是 /geo/holes/:id，之前路由没标 hidden，
 * 侧边栏把这条详情页渲染成了菜单入口，点进来 id 就是字面量 ':id'，
 * 前端算出 NaN、后端按正整数解析直接回 400（"路径参数 id 必须是正整数"）。
 * 入口已修（routes.ts 标 hidden + menus.ts 过滤动态段），这层是最后一道兜底。
 */
const holeId = computed(() => {
  const n = Number(id.value)
  return Number.isInteger(n) && n > 0 ? n : 0
})
const invalidId = computed(() => !isNew.value && holeId.value === 0)

/** 页签：三维轨迹 / 孔口信息（页面锁一屏，两块内容不再上下堆叠） */
const TABS = [
  { key: 'scene', label: '三维轨迹' },
  { key: 'info', label: '孔口信息' },
] as const
type DetailTab = (typeof TABS)[number]['key']
const tab = ref<DetailTab>('scene')

const detail = ref<HoleDetail | null>(null)
const trajectory = ref<TrajectoryResult | null>(null)
const loading = ref(false)
const error = ref<PresentedError | null>(null)

// 推算测斜点：必须让用户一眼看出来，否则会把推算轨迹当成实测成果
const estimatedSurveyCount = computed(
  () => (detail.value?.surveys ?? []).filter((s) => s.source === 'estimated').length,
)

const datasets = ref<DatasetView[]>([])
const dataset = ref<DatasetView | null>(null)
const formRef = ref<InstanceType<typeof HoleFormDialog> | null>(null)

onMounted(async () => {
  if (await ensureMine()) {
    await loadDatasets()
    if (!isNew.value) await load()
  }
})

// 从「录入钻孔」跳到详情后（组件复用），id 变化要重新拉
watch(id, async (v) => {
  if (v !== 'new') {
    tab.value = 'scene'
    await load()
  }
})

async function loadDatasets() {
  if (!mineId.value) return
  try {
    const { items } = await listDatasetsApi(mineId.value)
    datasets.value = items
    dataset.value = items.find((d) => d.datasetType === 'drillhole') ?? items[0] ?? null
  } catch (e) {
    error.value = presentError(e, '数据集加载失败')
  }
}

async function load() {
  if (!mineId.value || isNew.value) return
  if (invalidId.value) {
    // 这种请求打出去必然是 400，不如就地拦下并告诉用户从哪儿进来
    detail.value = null
    trajectory.value = null
    error.value = {
      code: 0,
      message: `地址里的钻孔 ID「${id.value}」不是有效的正整数。`,
      hint: {
        title: '缺少钻孔 ID',
        hint: '请从「钻孔库总览」列表点开某个钻孔，或用该页右上角的「录入钻孔」新建。',
      },
    }
    return
  }
  loading.value = true
  error.value = null
  try {
    detail.value = await getHoleDetailApi(mineId.value, holeId.value)
    try {
      trajectory.value = await getHoleTrajectoryApi(mineId.value, holeId.value)
    } catch {
      trajectory.value = null // 轨迹失败不阻断详情展示
    }
  } catch (e) {
    error.value = presentError(e, '单孔详情加载失败')
  } finally {
    loading.value = false
  }
}

function onCreated(holeId: number) {
  router.replace({ name: 'geo-hole-detail', params: { id: String(holeId) } })
}
</script>

<template>
  <PageSection
    :title="isNew ? '录入钻孔' : `钻孔 ${detail?.hole.holeNo ?? ''}`"
    :description="isNew ? '录入孔口、测斜与样品。' : '孔口信息、测斜、样品与轨迹推算。'"
    bare
    class="flex min-h-0 flex-col overflow-hidden lg:h-full"
  >
    <template #icon>
      <Route class="h-5 w-5 text-primary" />
    </template>

    <template #actions>
      <Button variant="outline" size="sm" @click="router.push({ name: 'geo-holes' })">
        <ArrowLeft class="h-3.5 w-3.5" />
        返回列表
      </Button>
    </template>

    <!-- 录入钻孔 -->
    <div v-if="isNew" class="min-h-0 flex-1 overflow-y-auto px-6 py-4">
      <div
        v-if="mineError"
        class="rounded-lg border border-destructive/40 bg-destructive/5 px-3 py-2 text-sm text-destructive"
      >
        <p class="flex items-center gap-1.5 font-medium">
          <TriangleAlert class="h-4 w-4" />
          {{ mineError.hint?.title || '加载失败' }}
        </p>
        <p class="mt-1">{{ mineError.message }}</p>
      </div>
      <div v-else-if="dataset" class="space-y-3">
        <p class="text-sm text-muted-foreground">
          录入到钻孔库「{{ dataset.name }}」。直孔倾角固定 -90°，斜孔请在下方自填。
        </p>
        <Button @click="formRef?.open(true)">开始录入</Button>
      </div>
      <HoleFormDialog ref="formRef" :mine-id="mineId ?? 0" :dataset="dataset ?? datasets[0] ?? { id: 0, elementCodes: ['Au'] } as DatasetView" @created="onCreated" />
    </div>

    <!-- 错误 -->
    <div
      v-else-if="mineError || error"
      class="mx-6 mt-4 shrink-0 rounded-lg border border-destructive/40 bg-destructive/5 px-3 py-2 text-sm text-destructive"
    >
      <p class="flex items-center gap-1.5 font-medium">
        <TriangleAlert class="h-4 w-4" />
        {{ (mineError || error)?.hint?.title || '加载失败' }}
      </p>
      <p class="mt-1">{{ (mineError || error)?.message }}</p>
      <p v-if="(mineError || error)?.hint?.hint" class="mt-1 text-xs opacity-90">
        {{ (mineError || error)?.hint?.hint }}
      </p>
    </div>

    <!-- 详情：两个页签（三维轨迹 / 孔口信息），页面锁一屏、不出现上下滚动条 -->
    <div v-else-if="detail" class="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden px-6 py-4">
      <!-- 页签按钮 -->
      <div class="flex shrink-0 flex-wrap items-center gap-2" role="tablist" aria-label="钻孔详情视图">
        <button
          v-for="t in TABS"
          :key="t.key"
          type="button"
          role="tab"
          :aria-selected="tab === t.key"
          :class="
            tab === t.key
              ? 'bg-primary text-primary-foreground shadow-sm'
              : 'border border-border bg-muted/30 text-muted-foreground hover:border-primary/50 hover:text-foreground'
          "
          class="rounded-lg px-4 py-1.5 text-sm font-medium transition-colors"
          @click="tab = t.key"
        >
          {{ t.label }}
        </button>
      </div>

      <!-- ① 三维轨迹（S1）：放页面头部 —— 先给"这孔长什么样"，占满剩余高度。
           v-show 而非 v-if：切到「孔口信息」再切回来不重建 WebGL 场景。 -->
      <div v-show="tab === 'scene'" class="min-h-0 flex-1 overflow-hidden">
        <HoleTrajectory3D :detail="detail" :trajectory="trajectory" fill />
      </div>

      <!-- ② 孔口信息与明细（轨迹推算 / 测斜 / 样品）：页签内独立滚动，页面本身不滚 -->
      <div v-show="tab === 'info'" class="min-h-0 flex-1 space-y-4 overflow-y-auto pr-1">
      <!-- 孔口信息 -->
      <div class="rounded-lg border border-border p-4">
        <h3 class="text-sm font-medium">孔口信息</h3>
        <dl class="mt-3 grid grid-cols-2 gap-x-6 gap-y-2 text-sm sm:grid-cols-4">
          <div>
            <dt class="text-xs text-muted-foreground">孔号</dt>
            <dd class="font-mono">{{ detail.hole.holeNo }}</dd>
          </div>
          <div>
            <dt class="text-xs text-muted-foreground">孔别</dt>
            <dd>{{ holeTypeLabel(detail.hole.holeType) }}</dd>
          </div>
          <div>
            <dt class="text-xs text-muted-foreground">孔口坐标</dt>
            <dd class="font-mono text-xs">{{ formatCollar(detail.hole.collar) }}</dd>
          </div>
          <div>
            <dt class="text-xs text-muted-foreground">孔深</dt>
            <dd>{{ formatDepth(detail.hole.depthMax) }}</dd>
          </div>
          <div>
            <dt class="text-xs text-muted-foreground">方位角 / 倾角</dt>
            <dd>{{ detail.hole.azimuth.toFixed(1) }}° / {{ detail.hole.dip.toFixed(1) }}°</dd>
          </div>
          <div>
            <dt class="text-xs text-muted-foreground">轨迹方法</dt>
            <dd>{{ trajectoryMethodLabel(detail.hole.trajectoryMethod) }}</dd>
          </div>
          <div>
            <dt class="text-xs text-muted-foreground">开孔日期</dt>
            <dd>{{ detail.hole.drilledAt ? detail.hole.drilledAt.slice(0, 10) : '—' }}</dd>
          </div>
          <div v-if="detail.hole.finalLithCode">
            <dt class="text-xs text-muted-foreground">终孔岩性</dt>
            <dd>{{ detail.hole.finalLithCode }}</dd>
          </div>
        </dl>
      </div>

      <!-- 轨迹 -->
      <div v-if="trajectory && trajectory.points.length" class="rounded-lg border border-border p-4">
        <h3 class="text-sm font-medium">
          轨迹推算
          <Badge variant="outline" class="ml-2">
            {{ trajectoryMethodLabel(trajectory.method) }}
          </Badge>
        </h3>
        <p v-if="trajectory.doglegWarnings?.length" class="mt-2 text-xs text-amber-600">
          有 {{ trajectory.doglegWarnings.length }} 段狗腿角超 60°，请核对测斜数据。
        </p>
        <!-- 坐标表默认收起：三维视图已经给了空间形态，表格留作逐点核对 -->
        <details class="mt-3">
          <summary class="cursor-pointer text-xs text-muted-foreground hover:text-foreground">
            轨迹点坐标（{{ trajectory.points.length }} 点）
          </summary>
          <div class="mt-3 overflow-x-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead class="w-16">序号</TableHead>
                  <TableHead>E</TableHead>
                  <TableHead>N</TableHead>
                  <TableHead>Z</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                <TableRow v-for="(p, i) in trajectory.points" :key="i">
                  <TableCell class="text-xs text-muted-foreground">{{ i + 1 }}</TableCell>
                  <TableCell class="font-mono text-xs">{{ p.e.toFixed(3) }}</TableCell>
                  <TableCell class="font-mono text-xs">{{ p.n.toFixed(3) }}</TableCell>
                  <TableCell class="font-mono text-xs">{{ p.z.toFixed(3) }}</TableCell>
                </TableRow>
              </TableBody>
            </Table>
          </div>
        </details>
      </div>

      <!-- 测斜 -->
      <div class="rounded-lg border border-border p-4">
        <h3 class="text-sm font-medium">
          测斜（{{ detail.surveys.length }} 点）
          <span v-if="estimatedSurveyCount > 0" class="ml-2 text-xs font-normal text-amber-600">
            含 {{ estimatedSurveyCount }} 个推算点（按孔形推算，非实测）
          </span>
        </h3>
        <div class="mt-3 overflow-x-auto">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>深度</TableHead>
                <TableHead>方位角</TableHead>
                <TableHead>倾角</TableHead>
                <TableHead>来源</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="s in detail.surveys" :key="s.id">
                <TableCell class="tabular-nums">{{ formatDepth(s.depth) }}</TableCell>
                <TableCell class="tabular-nums">{{ s.azimuth.toFixed(1) }}°</TableCell>
                <TableCell class="tabular-nums">{{ s.dip.toFixed(1) }}°</TableCell>
                <TableCell>
                  <span
                    class="inline-flex items-center rounded px-1.5 py-0.5 text-xs"
                    :class="
                      s.source === 'estimated'
                        ? 'bg-amber-50 text-amber-700'
                        : 'bg-emerald-50 text-emerald-700'
                    "
                    :title="s.note ?? ''"
                  >
                    {{ s.source === 'estimated' ? '推算' : s.source === 'design' ? '设计' : '实测' }}
                  </span>
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
      </div>

      <!-- 样品 -->
      <div class="rounded-lg border border-border p-4">
        <h3 class="text-sm font-medium">样品（{{ detail.samples.length }} 段）</h3>
        <div class="mt-3 overflow-x-auto">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead class="w-24">样号</TableHead>
                <TableHead class="w-32">深度区间</TableHead>
                <TableHead>岩性</TableHead>
                <TableHead>品位</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="row in detail.samples" :key="row.sample.id">
                <TableCell class="font-mono text-xs">{{ row.sample.sampleNo }}</TableCell>
                <TableCell class="tabular-nums text-xs">
                  {{ row.sample.depthFrom.toFixed(2) }} ~ {{ row.sample.depthTo.toFixed(2) }}
                </TableCell>
                <TableCell>
                  <span class="text-xs text-muted-foreground">{{ row.sample.lithCode ?? '—' }}</span>
                </TableCell>
                <TableCell>
                  <span
                    v-for="g in row.grades"
                    :key="g.id"
                    class="mr-3 inline-flex items-center gap-1 text-xs tabular-nums"
                  >
                    <span class="text-muted-foreground">{{ g.elementCode }}</span>
                    {{ formatGrade(g.gradeValue) }}
                    <span class="text-muted-foreground">{{ g.gradeUnit }}</span>
                  </span>
                  <span v-if="!row.grades.length" class="text-xs text-muted-foreground">无品位</span>
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
      </div>
      </div>
    </div>

    <div v-else-if="!loading" class="px-6 py-4 text-sm text-muted-foreground">无数据</div>
  </PageSection>
</template>
