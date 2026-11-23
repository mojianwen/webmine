<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { CheckCircle2, FileCheck2, Send, Stamp } from 'lucide-vue-next'
import { Badge, Button, EmptyState, Input } from '@mo/components'
import {
  approveReserveVersionApi,
  createReserveVersionApi,
  getReserveVersionApi,
  listCalcChainsApi,
  listReserveVersionsApi,
  publishReserveVersionApi,
  submitReserveVersionApi,
  type CalcChainView,
  type MethodSummaryView,
  type ReserveVersionListRow,
  type VersionDetailView,
} from '../api/reserve'
import { toastText } from '../lib/apiError'
import {
  calcMethodLabel,
  calcMethods,
  formatTonnage,
  formatVolume,
  reserveCategoryLabel,
  versionNextStepText,
  versionStatusLabel,
  versionStatusVariant,
  versionTwoMethodHint,
} from '../lib/reserve'
import { hasPermission } from '../stores/session'
import { toast } from '@mo/components'

/**
 * 储量成果版本（PG-45 / SF-18 / API-119~124）。
 *
 * 这个面板只做一件事：把一个计算结果"变成有审批痕迹的成果"。
 * 三条不能松的口径：
 *  ① 状态按钮只按后端返回的 canSubmit/canApprove/canPublish 显示，
 *     前端不自己推状态机——否则会出现"按钮能点、接口 409"；
 *  ② 未审批导出**不是错误**，只加水印（BR-14），所以这里提示而不是拦截；
 *  ③ 发布即只读。要改只能新建版本，页面不提供"撤销发布"，
 *     因为已对外发出去的 PDF 收不回来。
 */

const props = defineProps<{ mineId: number; projectId: number }>()
const emit = defineEmits<{ (e: 'changed', id: number): void }>()

const rows = ref<ReserveVersionListRow[]>([])
const chains = ref<CalcChainView[]>([])
const detail = ref<VersionDetailView | null>(null)
const loading = ref(false)
const busy = ref(false)
const errorMsg = ref('')
const formOpen = ref(false)
const comment = ref('')

const form = ref({
  code: '',
  name: '',
  calcMethod: 'block' as string,
  blockChainId: 0,
  sectionChainId: 0,
})

const blockChains = computed(() => chains.value.filter((c) => c.calcType === 'block'))
const sectionChains = computed(() => chains.value.filter((c) => c.calcType === 'section'))

const canApprove = computed(() => hasPermission('res:reserve:approve'))

/** 表单能不能提交：链要选对，编号不能空。 */
const formIssue = computed(() => {
  if (!form.value.code.trim()) return '成果编号不能为空'
  if (!/^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/.test(form.value.code.trim()))
    return '编号只能用字母、数字、下划线和短横线'
  if (!form.value.name.trim()) return '成果名称不能为空'
  if ((form.value.calcMethod === 'block' || form.value.calcMethod === 'both') && !form.value.blockChainId)
    return '请选择块段法计算链'
  if ((form.value.calcMethod === 'section' || form.value.calcMethod === 'both') && !form.value.sectionChainId)
    return '请选择断面法计算链'
  return ''
})

/** 两法差异提示（只在 both 且有两侧吨位时出现）。 */
const twoMethodHint = computed(() =>
  versionTwoMethodHint(
    detail.value?.blockSummary?.totalTonnage ?? null,
    detail.value?.sectionSummary?.totalTonnage ?? null,
  ),
)

watch(
  () => [props.mineId, props.projectId],
  () => {
    detail.value = null
    if (props.mineId && props.projectId) void reload()
  },
  { immediate: true },
)

async function reload(keepId = 0) {
  if (!props.mineId || !props.projectId) return
  loading.value = true
  errorMsg.value = ''
  try {
    const [list, chainRes] = await Promise.all([
      listReserveVersionsApi(props.mineId, props.projectId),
      listCalcChainsApi(props.mineId, props.projectId, 100),
    ])
    rows.value = list.items
    chains.value = chainRes.items
    prefillChains()
    const target = keepId || detail.value?.id || rows.value[0]?.id || 0
    if (target) await open(target)
  } catch (e) {
    errorMsg.value = toastText(e, '成果版本加载失败')
  } finally {
    loading.value = false
  }
}

/** 新建表单的链默认值：取每组最新一条。列表按创建时间倒序。 */
function prefillChains() {
  if (!form.value.blockChainId && blockChains.value.length) form.value.blockChainId = blockChains.value[0].id
  if (!form.value.sectionChainId && sectionChains.value.length)
    form.value.sectionChainId = sectionChains.value[0].id
  if (!form.value.code || !form.value.name) {
    const d = new Date()
    const ymd = `${d.getFullYear()}${String(d.getMonth() + 1).padStart(2, '0')}${String(d.getDate()).padStart(2, '0')}`
    if (!form.value.code) form.value.code = `RV-${ymd}`
    if (!form.value.name) form.value.name = `${d.getFullYear()} 年度储量成果`
  }
}

async function open(id: number) {
  if (!id) return
  try {
    detail.value = await getReserveVersionApi(props.mineId, id)
    comment.value = ''
    emit('changed', id)
  } catch (e) {
    errorMsg.value = toastText(e, '成果详情加载失败')
  }
}

async function doCreate() {
  if (formIssue.value) return
  busy.value = true
  try {
    const res = await createReserveVersionApi(props.mineId, {
      projectId: props.projectId,
      code: form.value.code.trim(),
      name: form.value.name.trim(),
      calcMethod: form.value.calcMethod,
      blockChainId: form.value.blockChainId || undefined,
      sectionChainId: form.value.sectionChainId || undefined,
    })
    formOpen.value = false
    toast({ title: '成果版本已汇总', description: `${res.code} · ${res.name}` })
    await reload(res.id)
  } catch (e) {
    toast({ title: '汇总失败', description: toastText(e, '汇总失败'), variant: 'error' })
  } finally {
    busy.value = false
  }
}

async function doSubmit() {
  if (!detail.value) return
  busy.value = true
  try {
    const res = await submitReserveVersionApi(props.mineId, detail.value.id, {
      version: detail.value.version,
      comment: comment.value.trim() || undefined,
    })
    detail.value = res
    toast({ title: '已提交审批', description: '等待总工程师处理' })
    await reload(res.id)
  } catch (e) {
    toast({ title: '提交失败', description: toastText(e, '提交失败'), variant: 'error' })
    await reload(detail.value.id)
  } finally {
    busy.value = false
  }
}

async function doApprove(approve: boolean) {
  if (!detail.value) return
  if (!approve && comment.value.trim().length < 5) {
    toast({ title: '驳回需要理由', description: '至少 5 个字，否则提交人不知道要改什么', variant: 'error' })
    return
  }
  busy.value = true
  try {
    const res = await approveReserveVersionApi(props.mineId, detail.value.id, {
      version: detail.value.version,
      approve,
      comment: comment.value.trim() || undefined,
    })
    detail.value = res
    comment.value = ''
    toast({ title: approve ? '审批通过' : '已驳回', description: approve ? '可以发布了' : '已退回草稿' })
    await reload(res.id)
  } catch (e) {
    toast({ title: '审批失败', description: toastText(e, '审批失败'), variant: 'error' })
    await reload(detail.value.id)
  } finally {
    busy.value = false
  }
}

async function doPublish() {
  if (!detail.value) return
  busy.value = true
  try {
    const res = await publishReserveVersionApi(props.mineId, detail.value.id, {
      version: detail.value.version,
    })
    detail.value = res
    toast({ title: '已发布', description: '成果转为只读，导出不再带水印' })
    await reload(res.id)
  } catch (e) {
    toast({ title: '发布失败', description: toastText(e, '发布失败'), variant: 'error' })
    await reload(detail.value.id)
  } finally {
    busy.value = false
  }
}

function fmtTime(v: string | null | undefined): string {
  if (!v) return '—'
  const d = new Date(v)
  if (Number.isNaN(d.getTime())) return v
  return d.toLocaleString('zh-CN', { hour12: false })
}

function gradeOf(m: MethodSummaryView | null, key: string): number {
  return m?.avgGrades?.[key] ?? 0
}
function metalOf(m: MethodSummaryView | null, key: string): number {
  return m?.metalMass?.[key] ?? 0
}
/** 汇总里主元素的键（后端存的是 {元素: 值}，一般只有一个）。 */
function elementKeys(m: MethodSummaryView | null): string[] {
  return Object.keys(m?.avgGrades ?? {})
}
</script>

<template>
  <section class="rounded-lg border border-border bg-card">
    <header class="flex items-center justify-between border-b border-border px-4 py-2.5">
      <div class="flex items-center gap-2">
        <FileCheck2 class="h-4 w-4 text-primary" />
        <h2 class="text-sm font-medium">储量成果版本</h2>
        <span class="text-xs text-muted-foreground">
          汇总 → 提交 → 审批（R-CHIEF）→ 发布只读；未审批导出带「草稿」水印
        </span>
      </div>
      <Button size="sm" variant="outline" class="h-7 text-xs" @click="formOpen = !formOpen">
        {{ formOpen ? '收起' : '汇总成果版本' }}
      </Button>
    </header>

    <p v-if="errorMsg" class="mx-4 mt-3 rounded-md bg-destructive/10 px-3 py-2 text-xs text-destructive">
      {{ errorMsg }}
    </p>

    <!-- 汇总表单 -->
    <div v-if="formOpen" class="mx-4 mt-3 rounded-lg border border-border p-3">
      <div class="grid grid-cols-2 gap-2">
        <label class="block text-xs">
          <span class="text-muted-foreground">成果编号</span>
          <Input v-model="form.code" class="mt-1 h-8 text-xs" placeholder="RV-20261109" />
        </label>
        <label class="block text-xs">
          <span class="text-muted-foreground">成果名称</span>
          <Input v-model="form.name" class="mt-1 h-8 text-xs" placeholder="2026 年度储量年报" />
        </label>
      </div>

      <div class="mt-2 grid grid-cols-3 gap-2">
        <label class="block text-xs">
          <span class="text-muted-foreground">计算路径</span>
          <select
            v-model="form.calcMethod"
            class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
          >
            <option v-for="m in calcMethods" :key="m" :value="m">{{ calcMethodLabel(m) }}</option>
          </select>
        </label>
        <label class="block text-xs">
          <span class="text-muted-foreground">块段法计算链</span>
          <select
            v-model.number="form.blockChainId"
            class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
            :disabled="form.calcMethod === 'section'"
          >
            <option :value="0">未选择</option>
            <option v-for="c in blockChains" :key="c.id" :value="c.id">{{ c.code }}</option>
          </select>
        </label>
        <label class="block text-xs">
          <span class="text-muted-foreground">断面法计算链</span>
          <select
            v-model.number="form.sectionChainId"
            class="mt-1 h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
            :disabled="form.calcMethod === 'block'"
          >
            <option :value="0">未选择</option>
            <option v-for="c in sectionChains" :key="c.id" :value="c.id">{{ c.code }}</option>
          </select>
        </label>
      </div>

      <div class="mt-2 flex items-center justify-between">
        <p class="text-xs text-muted-foreground">
          {{ formIssue || '同项目已有草稿会被直接覆盖，不会越积越多' }}
        </p>
        <Button size="sm" class="h-7 text-xs" :disabled="!!formIssue || busy" @click="doCreate">汇总</Button>
      </div>
    </div>

    <!-- 列表 -->
    <div class="mt-3 px-4">
      <EmptyState v-if="!rows.length && !loading" title="还没有成果版本" description="先完成块段法或断面法计算，再汇总成成果版本" />
      <div v-else class="divide-y divide-border rounded-md border border-border">
        <button
          v-for="r in rows"
          :key="r.id"
          class="flex w-full items-center gap-3 px-3 py-2 text-left text-xs hover:bg-muted/40"
          :class="detail?.id === r.id ? 'bg-muted/60' : ''"
          @click="open(r.id)"
        >
          <Badge :variant="versionStatusVariant(r.status)">
            {{ versionStatusLabel(r.status) }}
          </Badge>
          <span class="w-40 shrink-0 truncate font-medium">{{ r.code }}</span>
          <span class="flex-1 truncate text-muted-foreground">{{ r.name }}</span>
          <span class="w-16 shrink-0 text-muted-foreground">{{ calcMethodLabel(r.calcMethod) }}</span>
          <span class="w-28 shrink-0 text-right tabular-nums">
            {{ r.totalTonnage == null ? '—' : formatTonnage(r.totalTonnage) }}
          </span>
          <span class="w-32 shrink-0 text-right text-muted-foreground">{{ fmtTime(r.createdAt) }}</span>
        </button>
      </div>
    </div>

    <!-- 详情 -->
    <div v-if="detail" class="mx-4 my-3 rounded-lg border border-border">
      <div class="flex flex-wrap items-center gap-2 border-b border-border px-3 py-2">
        <Badge :variant="versionStatusVariant(detail.status)">
          {{ versionStatusLabel(detail.status) }}
        </Badge>
        <span class="text-sm font-medium">{{ detail.code }}</span>
        <span class="text-xs text-muted-foreground">{{ detail.name }}</span>
        <span class="text-xs text-muted-foreground">· {{ calcMethodLabel(detail.calcMethod) }}</span>
        <span v-if="detail.isReadonly" class="text-xs text-amber-600">只读</span>
        <span class="ml-auto text-xs text-muted-foreground">{{ versionNextStepText(detail.status) }}</span>
      </div>

      <!-- 汇总卡 -->
      <div class="grid grid-cols-4 gap-2 px-3 py-3">
        <div class="rounded-md border border-border px-3 py-2">
          <p class="text-xs text-muted-foreground">总体积</p>
          <p class="mt-0.5 text-sm font-medium tabular-nums">
            {{ detail.totalVolume == null ? '—' : formatVolume(detail.totalVolume) }}
          </p>
        </div>
        <div class="rounded-md border border-border px-3 py-2">
          <p class="text-xs text-muted-foreground">总吨位</p>
          <p class="mt-0.5 text-sm font-medium tabular-nums">
            {{ detail.totalTonnage == null ? '—' : formatTonnage(detail.totalTonnage) }}
          </p>
        </div>
        <div class="rounded-md border border-border px-3 py-2">
          <p class="text-xs text-muted-foreground">平均品位</p>
          <p class="mt-0.5 text-sm font-medium tabular-nums">
            <template v-if="elementKeys(detail.blockSummary).length">
              <span v-for="k in elementKeys(detail.blockSummary)" :key="k" class="mr-2">
                {{ k }} {{ gradeOf(detail.blockSummary, k).toFixed(3) }}
              </span>
            </template>
            <template v-else>—</template>
          </p>
        </div>
        <div class="rounded-md border border-border px-3 py-2">
          <p class="text-xs text-muted-foreground">金属量</p>
          <p class="mt-0.5 text-sm font-medium tabular-nums">
            <template v-if="elementKeys(detail.blockSummary).length">
              <span v-for="k in elementKeys(detail.blockSummary)" :key="k" class="mr-2">
                {{ k }} {{ metalOf(detail.blockSummary, k).toFixed(2) }}
              </span>
            </template>
            <template v-else>—</template>
          </p>
        </div>
      </div>

      <!-- 两法对照 -->
      <div v-if="detail.sectionSummary" class="px-3 pb-2">
        <p class="text-xs text-muted-foreground">
          块段法 {{ detail.blockSummary?.totalTonnage == null ? '—' : formatTonnage(detail.blockSummary.totalTonnage) }}
          ｜ 断面法 {{ detail.sectionSummary.totalTonnage == null ? '—' : formatTonnage(detail.sectionSummary.totalTonnage) }}
          ｜ {{ twoMethodHint || '两法吨位不完整，暂不比较' }}
        </p>
        <p v-if="detail.sectionSummary.gradeFallback" class="mt-1 text-xs text-amber-600">
          断面法品位采用「矿段长度加权」回落口径（断面表无品位列），报告中会标注该口径。
        </p>
      </div>

      <!-- 分类别 -->
      <div class="px-3 pb-3">
        <table class="w-full text-xs">
          <thead class="text-muted-foreground">
            <tr class="border-b border-border">
              <th class="py-1 text-left font-normal">储量类别</th>
              <th class="py-1 text-right font-normal">体积（m³）</th>
              <th class="py-1 text-right font-normal">吨位（t）</th>
              <th class="py-1 text-right font-normal">段数</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="c in detail.categorySummary" :key="c.category" class="border-b border-border/60">
              <td class="py-1">{{ reserveCategoryLabel(c.category) }}</td>
              <td class="py-1 text-right tabular-nums">{{ formatVolume(c.volume) }}</td>
              <td class="py-1 text-right tabular-nums">{{ formatTonnage(c.tonnage) }}</td>
              <td class="py-1 text-right tabular-nums">{{ c.segments }}</td>
            </tr>
            <tr v-if="!detail.categorySummary.length">
              <td colspan="4" class="py-2 text-center text-muted-foreground">无分类别数据</td>
            </tr>
          </tbody>
        </table>
      </div>

      <!-- 审批留痕 -->
      <div class="border-t border-border px-3 py-2 text-xs text-muted-foreground">
        <p>
          提交：{{ detail.approval.submittedByName || '—' }} {{ fmtTime(detail.approval.submittedAt) }}
          ｜ 审批：{{ detail.approval.approvedByName || '—' }} {{ fmtTime(detail.approval.approvedAt) }}
          ｜ 发布：{{ fmtTime(detail.approval.publishedAt) }}
        </p>
        <p v-if="detail.approval.approveComment" class="mt-1">
          意见：<span class="text-foreground">{{ detail.approval.approveComment }}</span>
        </p>
      </div>

      <!-- 导出判定 + 操作 -->
      <div class="flex flex-wrap items-center gap-2 border-t border-border px-3 py-2">
        <Badge :variant="detail.export.withWatermark ? 'warning' : 'success'">
          {{ detail.export.exportable ? (detail.export.withWatermark ? '可导出（带草稿水印）' : '可导出（无水印）') : '不可导出' }}
        </Badge>
        <span class="text-xs text-muted-foreground">{{ detail.export.reason }}</span>

        <div class="ml-auto flex items-center gap-2">
          <Input
            v-if="detail.canSubmit || (canApprove && detail.canApprove)"
            v-model="comment"
            class="h-7 w-56 text-xs"
            :placeholder="detail.canApprove ? '审批意见（驳回必填，≥5 字）' : '提交说明（可空）'"
          />
          <Button
            v-if="detail.canSubmit"
            size="sm"
            class="h-7 gap-1 text-xs"
            :disabled="busy"
            @click="doSubmit"
          >
            <Send class="h-3.5 w-3.5" />提交审批
          </Button>
          <template v-if="canApprove && detail.canApprove">
            <Button size="sm" class="h-7 gap-1 text-xs" :disabled="busy" @click="doApprove(true)">
              <CheckCircle2 class="h-3.5 w-3.5" />通过
            </Button>
            <Button size="sm" variant="outline" class="h-7 text-xs" :disabled="busy" @click="doApprove(false)">
              驳回
            </Button>
          </template>
          <Button
            v-if="detail.canPublish"
            size="sm"
            class="h-7 gap-1 text-xs"
            :disabled="busy"
            @click="doPublish"
          >
            <Stamp class="h-3.5 w-3.5" />发布
          </Button>
        </div>
      </div>
    </div>
  </section>
</template>
