<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { FileBarChart, Printer, TriangleAlert } from 'lucide-vue-next'
import {
  Badge,
  Button,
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
import {
  getBlockCalcApi,
  listCalcChainsApi,
  type BlockCalcResult,
  type CalcChainView,
} from '../api/reserve'
import { listProjectsApi, type ProjectView } from '../api/project'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import {
  blockAreaTypeLabel,
  blockCalcStatusLabel,
  blockChainTypeLabel,
  densityModeLabel,
  formatGrade,
  formatMetal,
  formatTonnage,
  formatVolume,
  reserveCategoryLabel,
  thicknessTypeLabel,
  volumeFormulaLabel,
} from '../lib/reserve'
import { useMine } from '../composables/useMine'
import ReserveVersionPanel from '../components/ReserveVersionPanel.vue'

/**
 * 储量成果报告（PG-45）：上半段成果版本（SF-18 / API-119~124），下半段块段报告表
 * （F-C12 / API-108、109）。页面在 routes.ts 里的菜单名同步改成了「储量成果报告」，
 * 设计稿里 PG-45 原名「块段报告」——同页两件事，只叫后者会让人找不到成果版本。
 *
 * 报告只有两件事必须做到，其余都是排版：
 *   ① **每个数字都能追到口径**——所以"计算依据"不是附注而是正文：数据集版本、
 *      圈矿方案、面积/厚度口径、体积公式、倾角、体重取值方式与样本数、单位系数、软件版本；
 *   ② **外推块段单列**——ALG-15 要求外推量不进主表，混进去会让"已核实储量"虚高。
 *
 * 参考吨位一律用计算时落库的值（不在这里重算），否则报告和结果页会各说一套。
 */

const { mineId, error: mineError, ensureMine } = useMine()

const projects = ref<ProjectView[]>([])
const projectId = ref(0)
const chains = ref<CalcChainView[]>([])
const chainId = ref(0)

const result = ref<BlockCalcResult | null>(null)
const loading = ref(false)
const pageError = ref<PresentedError | null>(null)

const chain = computed<CalcChainView | null>(() => result.value?.chain ?? chains.value.find((c) => c.id === chainId.value) ?? null)
const project = computed(() => projects.value.find((p) => p.id === projectId.value) ?? null)

/** 合计行：直接用后端汇总，不在这里二次相加（避免与结果页对不上）。 */
const totals = computed(() => {
  const s = result.value?.summary
  if (!s) return null
  return {
    blockCount: s.blockCount,
    volume: s.totalVolume,
    tonnage: s.totalTonnage,
    avgGrade: s.avgGrade,
    metal: s.metalMass?.[s.elementCode] ?? 0,
    element: s.elementCode,
  }
})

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
      await loadChains()
    }
  } catch (e) {
    pageError.value = presentError(e, '项目加载失败')
  }
}

async function loadChains() {
  if (!mineId.value || !projectId.value) return
  loading.value = true
  pageError.value = null
  try {
    // 只取块段链：这一页下半段是块段结算表，断面法结果不在这个报表里
    const { items } = await listCalcChainsApi(mineId.value, projectId.value, 50, 'block')
    chains.value = items
    if (items.length) {
      // 默认取最新一条（列表按创建时间倒序），报告页打开就能看到东西
      chainId.value = items[0].id
      await loadResult()
    } else {
      result.value = null
      chainId.value = 0
    }
  } catch (e) {
    pageError.value = presentError(e, '计算链加载失败')
  } finally {
    loading.value = false
  }
}

async function loadResult() {
  if (!mineId.value || !chainId.value) return
  loading.value = true
  try {
    result.value = await getBlockCalcApi(mineId.value, chainId.value)
  } catch (e) {
    toast({ title: '载入报告失败', description: toastText(e, '载入报告失败'), variant: 'error' })
    result.value = null
  } finally {
    loading.value = false
  }
}

function changeChain() {
  loadResult()
}

function printReport() {
  window.print()
}

/** 落库时间显示：只到分钟，报告不需要秒。 */
function fmtTime(v: string | undefined | null): string {
  if (!v) return '—'
  const d = new Date(v)
  if (Number.isNaN(d.getTime())) return v
  return d.toLocaleString('zh-CN', { hour12: false })
}
</script>

<template>
  <PageSection class="flex min-h-0 flex-col overflow-hidden lg:h-full"
    title="储量成果报告"
    description="上半段管成果版本：汇总两法结果、提交审批、审批通过后发布为只读，未审批导出带「草稿」水印；下半段按一条计算链出储量汇总表，每个吨位都能追到口径与数据版本。"
    bare
  >
    <template #icon>
      <FileBarChart class="h-5 w-5 text-primary" />
    </template>

    <template #actions>
      <div class="flex flex-wrap items-center gap-2">
        <select
          v-model.number="projectId"
          class="h-8 rounded-md border border-border bg-card px-2 text-xs"
          @change="loadChains"
        >
          <option v-if="!projects.length" :value="0">暂无储量项目</option>
          <option v-for="p in projects" :key="p.id" :value="p.id">{{ p.name }}</option>
        </select>
        <select
          v-model.number="chainId"
          class="h-8 rounded-md border border-border bg-card px-2 text-xs"
          @change="changeChain"
        >
          <option v-if="!chains.length" :value="0">暂无计算链</option>
          <option v-for="c in chains" :key="c.id" :value="c.id">
            {{ c.code }} · v{{ c.datasetVersionId }} · {{ blockChainTypeLabel(c.calcType) }}
          </option>
        </select>
        <Button size="sm" :disabled="!result" @click="printReport">
          <Printer class="h-3.5 w-3.5" />
          打印 / 存 PDF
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
      <!-- 成果版本（PG-45 上半段，API-119~124）：汇总 → 提交 → 审批 → 发布只读 -->
      <ReserveVersionPanel :mine-id="mineId ?? 0" :project-id="projectId" />

      <EmptyState
        v-if="!result && !loading"
        title="还没有可出的报告"
        :description="chains.length
          ? '这条计算链没有结果行，换一条试试。'
          : '报告来自「块段计算」的结果。先到块段计算页算一次，再回来出报告。'"
      />

      <template v-else-if="result">
        <!-- 报告头 -->
        <div class="rounded-lg border border-border p-3">
          <div class="flex flex-wrap items-baseline justify-between gap-2">
            <h2 class="text-base font-semibold">
              块段储量计算表
              <span class="ml-1 text-xs font-normal text-muted-foreground">（{{ project?.name ?? '—' }}）</span>
            </h2>
            <p class="text-xs text-muted-foreground">
              计算链 <span class="font-mono text-foreground">{{ chain?.code ?? `#${result.chainId}` }}</span>
              · 出表时间 {{ fmtTime(chain?.createdAt) }}
            </p>
          </div>
          <div class="mt-2 flex flex-wrap gap-1.5">
            <Badge variant="outline" class="text-[10px]">
              {{ blockAreaTypeLabel(chain?.projectionType ?? '') }}
            </Badge>
            <Badge variant="outline" class="text-[10px]">{{ thicknessTypeLabel(chain?.thicknessType ?? '') }}</Badge>
            <Badge variant="outline" class="text-[10px]">{{ volumeFormulaLabel(chain?.volumeFormula) }}</Badge>
            <Badge variant="outline" class="text-[10px]">{{ densityModeLabel(chain?.densityMode ?? '') }}</Badge>
            <Badge variant="outline" class="text-[10px]">元素 {{ result.summary.elementCode || '—' }}</Badge>
            <Badge v-if="chain?.moistureEnabled" variant="secondary" class="text-[10px]">已启用湿度修正</Badge>
          </div>
        </div>

        <!-- 主表：分类别 -->
        <div>
          <p class="mb-1 text-xs font-medium">一、按储量类别汇总（ALG-15，只统计有效块段）</p>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead class="w-28">储量类别</TableHead>
                <TableHead class="w-20 text-right">块段数</TableHead>
                <TableHead class="w-36 text-right">体积（m³）</TableHead>
                <TableHead class="w-36 text-right">矿石量（t）</TableHead>
                <TableHead class="w-28 text-right">平均品位</TableHead>
                <TableHead class="w-32 text-right">金属量</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="c in result.summary.byCategory" :key="c.reserveCategory">
                <TableCell class="text-xs">{{ reserveCategoryLabel(c.reserveCategory) }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ c.blockCount }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ formatVolume(c.volume) }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ formatTonnage(c.tonnage) }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ formatGrade(c.avgGrade) }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ formatMetal(c.metalMass) }}</TableCell>
              </TableRow>
              <TableRow v-if="totals" class="bg-muted/50 font-medium">
                <TableCell class="text-xs">合计</TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ totals.blockCount }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ formatVolume(totals.volume) }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ formatTonnage(totals.tonnage) }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ formatGrade(totals.avgGrade) }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ formatMetal(totals.metal) }}</TableCell>
              </TableRow>
            </TableBody>
          </Table>
          <p class="mt-1 text-[11px] text-muted-foreground">
            平均品位按金属量加权（Σ(Qᵢ·Cᵢ)/ΣQᵢ），不是各块品位的算术平均——后者会把大块和小块等权，
            矿体品位会被小块拉偏。
          </p>
        </div>

        <!-- 外推单列 -->
        <div v-if="result.summary.extrapolatedCount" class="rounded-lg border border-amber-500/40 bg-amber-500/5 p-3">
          <p class="text-xs font-medium">二、外推块段（不计入上表，单列报出）</p>
          <p class="mt-1 text-xs">
            共 {{ result.summary.extrapolatedCount }} 个块段，矿石量
            <span class="tabular-nums font-medium">{{ formatTonnage(result.summary.extrapolatedTonnage) }}</span>。
            外推量是对无工程控制地段的推断，不能与已核实储量相加后对外引用。
          </p>
        </div>

        <!-- 分中段 -->
        <div>
          <p class="mb-1 text-xs font-medium">
            {{ result.summary.extrapolatedCount ? '三' : '二' }}、按中段汇总
          </p>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead class="w-32">中段</TableHead>
                <TableHead class="w-20 text-right">块段数</TableHead>
                <TableHead class="w-36 text-right">体积（m³）</TableHead>
                <TableHead class="w-36 text-right">矿石量（t）</TableHead>
                <TableHead class="w-28 text-right">平均品位</TableHead>
                <TableHead class="w-32 text-right">金属量</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="l in result.summary.byLevel" :key="l.levelCode || 'none'">
                <TableCell class="text-xs">{{ l.levelCode || '未分中段' }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ l.blockCount }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ formatVolume(l.volume) }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ formatTonnage(l.tonnage) }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ formatGrade(l.avgGrade) }}</TableCell>
                <TableCell class="text-right tabular-nums text-xs">{{ formatMetal(l.metalMass) }}</TableCell>
              </TableRow>
              <TableRow v-if="!result.summary.byLevel?.length">
                <TableCell colspan="6" class="text-xs text-muted-foreground">
                  没有中段小计：块段划分时未挂中段。若报告需要按中段分列，请给块段补中段后再算一次。
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>

        <!-- 计算依据（BR-01） -->
        <div>
          <p class="mb-1 text-xs font-medium">
            {{ result.summary.extrapolatedCount ? '四' : '三' }}、计算依据（BR-01：缺一项结果不合法）
          </p>
          <div class="grid grid-cols-2 gap-x-6 gap-y-1 rounded-lg border border-border p-3 text-xs md:grid-cols-3">
            <p><span class="text-muted-foreground">计算链：</span><span class="font-mono">{{ chain?.code ?? '—' }}</span></p>
            <p><span class="text-muted-foreground">计算方法：</span>{{ blockChainTypeLabel(chain?.calcType ?? '') }}</p>
            <p><span class="text-muted-foreground">数据集版本：</span>#{{ chain?.datasetVersionId ?? '—' }}</p>
            <p><span class="text-muted-foreground">圈矿方案：</span>#{{ chain?.cutoffSchemeId ?? '—' }}</p>
            <p><span class="text-muted-foreground">面积口径：</span>{{ blockAreaTypeLabel(chain?.projectionType ?? '') }}</p>
            <p><span class="text-muted-foreground">厚度口径：</span>{{ thicknessTypeLabel(chain?.thicknessType ?? '') }}</p>
            <p><span class="text-muted-foreground">体积公式：</span>{{ volumeFormulaLabel(chain?.volumeFormula) }}</p>
            <p>
              <span class="text-muted-foreground">矿体倾角：</span>
              {{ chain?.oreDip === null || chain?.oreDip === undefined ? '—' : `${chain.oreDip}°` }}
            </p>
            <p><span class="text-muted-foreground">体重方式：</span>{{ densityModeLabel(chain?.densityMode ?? '') }}</p>
            <p>
              <span class="text-muted-foreground">采用体重：</span>
              {{ chain?.densityValue === null || chain?.densityValue === undefined ? '—' : `${chain.densityValue} t/m³` }}
            </p>
            <p>
              <span class="text-muted-foreground">体重样本数：</span>
              {{ chain?.densitySampleCount ?? '—' }}
            </p>
            <p><span class="text-muted-foreground">单位方案：</span>#{{ chain?.unitSchemeId ?? '—' }} / 系数 #{{ chain?.unitFactorId ?? '—' }}</p>
            <p><span class="text-muted-foreground">软件版本：</span>{{ chain?.softwareVersion ?? '—' }}</p>
            <p><span class="text-muted-foreground">湿度修正：</span>{{ chain?.moistureEnabled ? '已启用' : '未启用' }}</p>
            <p><span class="text-muted-foreground">计算时间：</span>{{ fmtTime(chain?.createdAt) }}</p>
          </div>
          <p class="mt-1 text-[11px] text-muted-foreground">
            报告里的吨位与品位一律取自计算时落库的值（res_block_calc），不在出表时重算——
            否则同一份数据在结果页与报告页会各说一套。
          </p>
        </div>

        <!-- 明细（可折叠的核对用） -->
        <details class="rounded-lg border border-border p-3">
          <summary class="cursor-pointer text-xs font-medium">
            四、块段明细（核对用，共 {{ result.items.length }} 行）
          </summary>
          <Table class="mt-2">
            <TableHeader>
              <TableRow>
                <TableHead class="w-28">块段</TableHead>
                <TableHead class="w-20">类别</TableHead>
                <TableHead class="w-24 text-right">面积（m²）</TableHead>
                <TableHead class="w-24 text-right">厚度（m）</TableHead>
                <TableHead class="w-32 text-right">体积（m³）</TableHead>
                <TableHead class="w-16 text-right">体重</TableHead>
                <TableHead class="w-32 text-right">矿石量（t）</TableHead>
                <TableHead class="w-20 text-right">品位</TableHead>
                <TableHead class="w-28 text-right">金属量</TableHead>
                <TableHead class="w-20">状态</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="it in result.items" :key="it.blockId">
                <TableCell class="font-mono text-[11px]">{{ it.blockNo }}</TableCell>
                <TableCell class="text-xs">{{ reserveCategoryLabel(it.reserveCategory) }}</TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">{{ it.areaValue.toFixed(2) }}</TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">{{ it.thicknessUsed.toFixed(3) }}</TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">{{ it.volume.toFixed(2) }}</TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">{{ it.density.toFixed(3) }}</TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">{{ formatTonnage(it.tonnage) }}</TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">
                  {{ formatGrade(it.grades?.[result.summary.elementCode]) }}
                </TableCell>
                <TableCell class="text-right tabular-nums text-[11px]">
                  {{ formatMetal(it.metalMass?.[result.summary.elementCode]) }}
                </TableCell>
                <TableCell class="text-[10px]">
                  <Badge v-if="it.isExtrapolated" variant="secondary" class="text-[9px]">外推</Badge>
                  <span v-else-if="!it.isValid" class="text-muted-foreground">不计入</span>
                  <span v-else class="text-muted-foreground">{{ blockCalcStatusLabel('calculated') }}</span>
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </details>
      </template>
    </div>
  </PageSection>
</template>
