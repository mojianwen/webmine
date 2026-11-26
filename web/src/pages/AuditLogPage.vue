<script setup lang="ts">
/**
 * 审计日志（PG-17 / API-017）
 *
 * 这一页要回答的问题只有一个：**谁在什么时候对什么做了什么，改前改后是什么**。
 *
 * 三个不能让步的口径：
 *   1. **默认只看最近 7 天**。审计表按季度分区、设计预估 1000 万行，"打开就是全部"
 *      会让这一页慢到没人愿意用，而人真正关心的永远是最近几天。要看历史就改时间。
 *   2. **可见范围由后端算，前端只显示**。管理员能看到平台级记录（改账号、改角色，
 *      mine_id 为空），矿长只看到自己矿的。前端不猜也不过滤——猜错一次就是越权。
 *   3. **改前/改后要能点开看原始 JSON**。审计的价值在于"原样留痕"，
 *      把它渲染成"用户从 A 改成 B"这种摘要，等于用程序的理解替代了事实。
 */
import { computed, onMounted, ref } from 'vue'
import { ChevronDown, ChevronRight, FileClock, Search } from 'lucide-vue-next'
import { Badge, Button, EmptyState, Input, PageSection, toast } from '@mo/components'
import { listMinesApi, type MineOption } from '../api/admin'
import { listAuditApi, type AuditListResult } from '../api/ops'
import { presentError, toastText, type PresentedError } from '../lib/apiError'

const loading = ref(false)
const pageError = ref<PresentedError | null>(null)
const result = ref<AuditListResult | null>(null)

const rows = computed(() => result.value?.items ?? [])
const total = computed(() => result.value?.total ?? 0)
const objectTypes = computed(() => result.value?.objectTypes ?? [])
const actions = computed(() => result.value?.actions ?? [])

const page = ref(1)
const size = 20
const totalPages = computed(() => Math.max(1, Math.ceil(total.value / size)))
/** 后端把总数封顶在 1 万：到顶时不再给"下一页"，因为翻了也是空。 */
const capped = computed(() => total.value >= 10000)

const filters = ref({
  from: daysAgo(7),
  to: daysAgo(0),
  mineId: '',
  objectType: '',
  action: '',
  operator: '',
})

const mines = ref<MineOption[]>([])
/** 展开查看 before/after 的行 id。 */
const expanded = ref<Set<number>>(new Set())

function daysAgo(n: number): string {
  const d = new Date()
  d.setDate(d.getDate() - n)
  return d.toISOString().slice(0, 10)
}

function err(e: unknown, fallback: string) {
  pageError.value = presentError(e, fallback)
  toast({ variant: 'error', title: toastText(pageError.value) })
}

async function load() {
  loading.value = true
  pageError.value = null
  try {
    result.value = await listAuditApi({
      from: filters.value.from,
      to: filters.value.to,
      mineId: filters.value.mineId ? Number(filters.value.mineId) : undefined,
      objectType: filters.value.objectType,
      action: filters.value.action,
      operator: filters.value.operator.trim(),
      page: page.value,
      size,
    })
  } catch (e) {
    err(e, '读取审计日志失败')
  } finally {
    loading.value = false
  }
}

function search() {
  page.value = 1
  expanded.value = new Set()
  void load()
}

function reset() {
  filters.value = {
    from: daysAgo(7),
    to: daysAgo(0),
    mineId: '',
    objectType: '',
    action: '',
    operator: '',
  }
  search()
}

function go(p: number) {
  if (p < 1 || p > totalPages.value) return
  page.value = p
  void load()
}

function toggle(id: number) {
  const next = new Set(expanded.value)
  if (next.has(id)) next.delete(id)
  else next.add(id)
  expanded.value = next
}

/** scope 的中文说明：不写这句，矿长会以为系统丢了别矿的记录。 */
const scopeHint = computed(() => {
  const s = result.value?.scope
  if (s === 'all') return '当前账号可见全部矿山的记录，含不属于任何矿山的平台级操作（改账号、改角色）。'
  if (s === 'mines') return '当前账号只能看到自己所属矿山的记录，看不到其他矿山与平台级操作。'
  if (s === 'none') return '当前账号还没有被授权任何矿山，因此没有可查看的审计记录。'
  return ''
})

function fmtTime(s: string): string {
  if (!s) return ''
  const d = new Date(s)
  if (Number.isNaN(d.getTime())) return s
  return d.toLocaleString('zh-CN', { hour12: false })
}

function fmtJSON(v: unknown): string {
  if (v === null || v === undefined) return '—'
  try {
    return JSON.stringify(v, null, 2)
  } catch {
    return String(v)
  }
}

onMounted(async () => {
  void load()
  // 矿山下拉只是筛选便利，取不到不影响审计本身（有些角色没有 mine:read）。
  try {
    const res = await listMinesApi()
    mines.value = res.items
  } catch {
    mines.value = []
  }
})
</script>

<template>
  <PageSection title="审计日志" description="登录、导出、变更等关键动作的留痕检索。">
    <div class="mb-3 flex flex-wrap items-end gap-2">
      <label class="text-xs text-muted-foreground">
        开始
        <Input v-model="filters.from" type="date" class="mt-1 w-36" data-test="audit-from" />
      </label>
      <label class="text-xs text-muted-foreground">
        结束
        <Input v-model="filters.to" type="date" class="mt-1 w-36" data-test="audit-to" />
      </label>
      <label v-if="mines.length" class="text-xs text-muted-foreground">
        矿山
        <select
          v-model="filters.mineId"
          class="mt-1 block h-9 rounded-md border bg-background px-2 text-sm"
          data-test="audit-mine"
        >
          <option value="">全部（按权限）</option>
          <option v-for="m in mines" :key="m.id" :value="String(m.id)">{{ m.name }}</option>
        </select>
      </label>
      <label class="text-xs text-muted-foreground">
        对象
        <select
          v-model="filters.objectType"
          class="mt-1 block h-9 w-44 rounded-md border bg-background px-2 text-sm"
          data-test="audit-object"
        >
          <option value="">全部对象</option>
          <option v-for="t in objectTypes" :key="t" :value="t">{{ t }}</option>
        </select>
      </label>
      <label class="text-xs text-muted-foreground">
        动作
        <select
          v-model="filters.action"
          class="mt-1 block h-9 w-48 rounded-md border bg-background px-2 text-sm"
          data-test="audit-action"
        >
          <option value="">全部动作</option>
          <option v-for="a in actions" :key="a" :value="a">{{ a }}</option>
        </select>
      </label>
      <label class="text-xs text-muted-foreground">
        操作人
        <div class="relative mt-1">
          <Search class="absolute top-2.5 left-2 h-4 w-4 text-muted-foreground" />
          <Input
            v-model="filters.operator"
            class="w-40 pl-7"
            placeholder="用户名"
            data-test="audit-operator"
            @keyup.enter="search"
          />
        </div>
      </label>
      <Button size="sm" data-test="audit-search" @click="search">查询</Button>
      <Button size="sm" variant="ghost" data-test="audit-reset" @click="reset">最近 7 天</Button>
    </div>

    <p v-if="scopeHint" class="mb-2 text-xs text-muted-foreground" data-test="audit-scope">
      {{ scopeHint }}
    </p>

    <div
      v-if="pageError"
      class="mb-3 rounded-md border border-destructive/40 bg-destructive/5 px-3 py-2 text-sm text-destructive"
      data-test="page-error"
    >
      {{ pageError.hint?.title ?? '操作失败' }}：{{ pageError.message }}
    </div>

    <EmptyState
      v-if="!loading && rows.length === 0"
      title="这段时间没有审计记录"
      description="换个时间范围或放宽筛选条件试试。审计默认只查最近 7 天。"
      data-test="audit-empty"
    >
      <template #icon><FileClock class="h-6 w-6" /></template>
    </EmptyState>

    <div v-else class="overflow-hidden rounded-lg border">
      <table class="w-full text-sm">
        <thead class="bg-muted/50 text-left text-xs text-muted-foreground">
          <tr>
            <th class="w-8 px-2 py-2" />
            <th class="px-3 py-2">时间</th>
            <th class="px-3 py-2">操作人</th>
            <th class="px-3 py-2">动作</th>
            <th class="px-3 py-2">对象</th>
            <th class="px-3 py-2">矿山</th>
            <th class="px-3 py-2">来源</th>
          </tr>
        </thead>
        <tbody>
          <template v-for="r in rows" :key="r.id">
            <tr class="border-t hover:bg-muted/30" data-test="audit-row">
              <td class="px-2 py-2">
                <button
                  type="button"
                  class="flex h-5 w-5 items-center justify-center rounded hover:bg-muted"
                  :aria-label="expanded.has(r.id) ? '收起明细' : '展开明细'"
                  @click="toggle(r.id)"
                >
                  <ChevronDown v-if="expanded.has(r.id)" class="h-3.5 w-3.5" />
                  <ChevronRight v-else class="h-3.5 w-3.5" />
                </button>
              </td>
              <td class="px-3 py-2 whitespace-nowrap text-muted-foreground">
                {{ fmtTime(r.createdAt) }}
              </td>
              <td class="px-3 py-2">{{ r.userName }}</td>
              <td class="px-3 py-2">
                <Badge variant="outline" class="font-mono text-[11px]">{{ r.action }}</Badge>
              </td>
              <td class="px-3 py-2">
                <span class="font-mono text-xs text-muted-foreground">{{ r.objectType }}</span>
                <span v-if="r.objectId" class="ml-1 text-xs">#{{ r.objectId }}</span>
              </td>
              <td class="px-3 py-2">
                <span v-if="r.mineName">{{ r.mineName }}</span>
                <span v-else class="text-xs text-muted-foreground">平台级</span>
              </td>
              <td class="px-3 py-2 text-xs text-muted-foreground">{{ r.source }}</td>
            </tr>
            <tr v-if="expanded.has(r.id)" class="border-t bg-muted/20">
              <td />
              <td colspan="6" class="px-3 py-3">
                <div class="grid gap-3 lg:grid-cols-2">
                  <div>
                    <p class="mb-1 text-xs font-medium text-muted-foreground">改前</p>
                    <pre
                      class="max-h-56 overflow-auto rounded bg-background p-2 text-[11px] leading-relaxed"
                      data-test="audit-before"
                    >{{ fmtJSON(r.before) }}</pre>
                  </div>
                  <div>
                    <p class="mb-1 text-xs font-medium text-muted-foreground">改后</p>
                    <pre
                      class="max-h-56 overflow-auto rounded bg-background p-2 text-[11px] leading-relaxed"
                      data-test="audit-after"
                    >{{ fmtJSON(r.after) }}</pre>
                  </div>
                </div>
                <p class="mt-2 text-[11px] text-muted-foreground">
                  IP {{ r.ip || '—' }} · 轨迹 {{ r.traceId || '—' }}
                </p>
              </td>
            </tr>
          </template>
        </tbody>
      </table>
    </div>

    <div class="mt-3 flex items-center justify-between text-sm">
      <span class="text-muted-foreground" data-test="audit-total">
        共 {{ total }}{{ capped ? '+' : '' }} 条
      </span>
      <div class="flex items-center gap-2">
        <Button
          size="sm"
          variant="outline"
          :disabled="page <= 1 || loading"
          data-test="audit-prev"
          @click="go(page - 1)"
        >
          上一页
        </Button>
        <span class="text-xs text-muted-foreground">{{ page }} / {{ totalPages }}</span>
        <Button
          size="sm"
          variant="outline"
          :disabled="page >= totalPages || capped || loading"
          data-test="audit-next"
          @click="go(page + 1)"
        >
          下一页
        </Button>
      </div>
    </div>
  </PageSection>
</template>
