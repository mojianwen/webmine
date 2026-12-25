<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { DialogRoot } from 'reka-ui'
import { Archive, FolderKanban, Pencil, Plus, RefreshCw, TriangleAlert } from 'lucide-vue-next'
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
  Textarea,
  toast,
} from '@mo/components'
import {
  archiveProjectApi,
  listProjectsApi,
  updateProjectApi,
  type ProjectView,
} from '../api/project'
import ProjectWizardDialog from './ProjectWizardDialog.vue'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import {
  formatDate,
  projectStatusMeta,
  projectTypeLabel,
  projectTypes,
  statusFilters,
} from '../lib/project'
import { useMine } from '../composables/useMine'
import { hasPermission } from '../stores/session'

/**
 * 项目列表（PG-10 / API-036/038/039/040）。
 *
 * 三件事必须做对，否则现场会骂人：
 *   ① 归档后只读——按钮要按权限和状态同时禁用，不能只在点下去之后报错；
 *   ② 改项目要带 version 做乐观锁，别人先改了要给"刷新后重试"而不是静默覆盖；
 *   ③ 30001（三件套没绑）不是"请求失败"，要直接引导去对应配置页。
 *
 * 新建项目向导（PG-11）是本页的弹窗，不再是独立页面：
 * 建项目是"在列表上顺手加一条"，跳走再跳回来会丢掉筛选与页码。
 * 路由 /projects/new 仍保留，进入本页时自动开弹窗（见下方 watch/onMounted）。
 */

const route = useRoute()
const router = useRouter()
const { mineId, loading: mineLoading, error: mineError, ensureMine } = useMine()

const items = ref<ProjectView[]>([])
const total = ref(0)
const page = ref(1)
const size = ref(20)
const statusFilter = ref('')
const typeFilter = ref('')
const yearFilter = ref<number | ''>('')
const loading = ref(false)
const listError = ref<PresentedError | null>(null)

const editOpen = ref(false)
const editing = ref<ProjectView | null>(null)
const editName = ref('')
const editYear = ref(2026)
const editRemark = ref('')
const saving = ref(false)

const archiveOpen = ref(false)
const archiving = ref(false)

const canCreate = computed(() => hasPermission('project:project:create'))
const canUpdate = computed(() => hasPermission('project:project:update'))
const canArchive = computed(() => hasPermission('project:project:archive'))
const totalPages = computed(() => Math.max(1, Math.ceil(total.value / size.value)))

/** 新建项目弹窗（PG-11 已并入本页）。 */
const createOpen = ref(false)

onMounted(async () => {
  // 老链接 /projects/new 直达时自动开窗；没新建权限就不开，避免弹出一个点了必然 403 的表单
  if (route.name === 'project-new' && canCreate.value) createOpen.value = true
  if (await ensureMine()) await load()
})

// 光靠 onMounted 不够：/projects 与 /projects/new 映射的是同一个组件，
// 应用内从列表切到 /projects/new 时组件被复用、不会重新 mount，弹窗就打不开。
// 这里补上路由变化这一路，两种进入方式（整页加载 / 应用内跳转）都能开窗。
watch(
  () => route.name,
  (name) => {
    if (name === 'project-new' && canCreate.value) createOpen.value = true
  },
)

// 关窗后把 /projects/new 归位到 /projects：否则刷新页面又会弹一次，且地址与实际内容不符。
watch(createOpen, (open) => {
  if (!open && route.name === 'project-new') router.replace({ name: 'project-list' })
})

async function load() {
  if (!mineId.value) return
  loading.value = true
  listError.value = null
  try {
    const res = await listProjectsApi(mineId.value, {
      status: statusFilter.value,
      projectType: typeFilter.value,
      calcYear: yearFilter.value === '' ? undefined : Number(yearFilter.value),
      page: page.value,
      size: size.value,
    })
    items.value = res.items
    total.value = res.total
  } catch (e) {
    listError.value = presentError(e, '项目列表加载失败')
  } finally {
    loading.value = false
  }
}

function changeStatus(v: string) {
  statusFilter.value = v
  page.value = 1
  load()
}

function changeType(e: Event) {
  typeFilter.value = (e.target as HTMLSelectElement).value
  page.value = 1
  load()
}

function applyYear() {
  page.value = 1
  load()
}

function changePage(p: number) {
  page.value = p
  load()
}

function openEdit(p: ProjectView) {
  editing.value = p
  editName.value = p.name
  editYear.value = p.calcYear
  editRemark.value = p.remark ?? ''
  editOpen.value = true
}

async function saveEdit() {
  if (!mineId.value || !editing.value) return
  saving.value = true
  try {
    await updateProjectApi(mineId.value, editing.value.id, {
      name: editName.value.trim(),
      calcYear: editYear.value,
      remark: editRemark.value,
      version: editing.value.version,
    })
    toast({ title: '已保存', description: editing.value.code, variant: 'success' })
    editOpen.value = false
    await load()
  } catch (e) {
    toast({ title: '保存失败', description: toastText(e, '保存失败'), variant: 'error' })
  } finally {
    saving.value = false
  }
}

function openArchive(p: ProjectView) {
  editing.value = p
  archiveOpen.value = true
}

async function confirmArchive() {
  if (!mineId.value || !editing.value) return
  archiving.value = true
  try {
    await archiveProjectApi(mineId.value, editing.value.id)
    toast({ title: '已归档', description: '项目已转为只读', variant: 'success' })
    archiveOpen.value = false
    await load()
  } catch (e) {
    toast({ title: '归档失败', description: toastText(e, '归档失败'), variant: 'error' })
  } finally {
    archiving.value = false
  }
}

/** 新建成功后：回到第 1 页刷新，让新项目立刻可见（按创建时间倒序时它就在最上面）。 */
async function onProjectCreated() {
  page.value = 1
  await load()
}

function jumpTo(name?: string) {
  if (name) router.push({ name })
}
</script>

<template>
  <PageSection
    title="项目列表"
    description="一次建模 / 一次储量计算的容器。坐标系创建后不可更换，换系须新建项目。"
    bare
    class="flex min-h-0 flex-col overflow-hidden lg:h-full"
  >
    <template #icon>
      <FolderKanban class="h-5 w-5 text-primary" />
    </template>

    <template #actions>
      <div class="flex flex-wrap items-center gap-2">
        <Badge variant="outline">共 {{ total }} 个</Badge>
        <Button variant="outline" size="sm" :disabled="loading || mineLoading" @click="load()">
          <RefreshCw class="h-3.5 w-3.5" :class="loading ? 'animate-spin' : ''" />
          刷新
        </Button>
        <Button v-if="canCreate" size="sm" :disabled="!mineId" @click="createOpen = true">
          <Plus class="h-3.5 w-3.5" />
          新建项目
        </Button>
      </div>
    </template>

    <!-- 筛选条 -->
    <div class="flex shrink-0 flex-wrap items-center gap-2 border-b border-border px-6 py-2">
      <Button
        v-for="f in statusFilters"
        :key="f.value || 'all'"
        :variant="statusFilter === f.value ? 'default' : 'ghost'"
        size="sm"
        class="h-7 px-2.5 text-xs"
        @click="changeStatus(f.value)"
      >
        {{ f.label }}
      </Button>
      <span class="mx-1 h-4 w-px bg-border" />
      <select
        class="h-7 rounded-md border border-border bg-card px-2 text-xs"
        :value="typeFilter"
        @change="changeType"
      >
        <option value="">全部类型</option>
        <option v-for="t in projectTypes" :key="t" :value="t">{{ projectTypeLabel(t) }}</option>
      </select>
      <Input
        v-model.number="yearFilter"
        type="number"
        class="h-7 w-24 text-xs"
        placeholder="计算年度"
        @change="applyYear"
      />
      <span v-if="mineId" class="ml-auto text-xs text-muted-foreground">矿山 #{{ mineId }}</span>
    </div>

    <!-- 错误：区分"没有授权"与"业务错误"，并给出下一步 -->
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
      <Button
        v-if="(mineError || listError)?.hint?.jumpTo"
        variant="outline"
        size="sm"
        class="mt-2"
        @click="jumpTo((mineError || listError)?.hint?.jumpTo)"
      >
        {{ (mineError || listError)?.hint?.jumpLabel || '前往处理' }}
      </Button>
    </div>

    <div class="flex min-h-0 flex-1 flex-col overflow-hidden px-6 pb-2 pt-2">
      <div v-if="items.length" class="min-h-0 flex-1">
        <Table container-class="h-full">
          <TableHeader class="sticky top-0 z-10 bg-card">
            <TableRow>
              <TableHead class="w-28 whitespace-nowrap">编号</TableHead>
              <TableHead>项目</TableHead>
              <TableHead class="w-24 whitespace-nowrap">类型</TableHead>
              <TableHead class="w-20 whitespace-nowrap">年度</TableHead>
              <TableHead class="w-24 whitespace-nowrap">状态</TableHead>
              <TableHead class="w-28 whitespace-nowrap">开始日期</TableHead>
              <TableHead class="w-40 whitespace-nowrap text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow v-for="p in items" :key="p.id">
              <TableCell>
                <span class="font-mono text-xs">{{ p.code }}</span>
              </TableCell>
              <TableCell class="max-w-[26rem]">
                <p class="truncate text-sm font-medium" :title="p.name">{{ p.name }}</p>
                <p v-if="p.remark" class="truncate text-xs text-muted-foreground" :title="p.remark">
                  {{ p.remark }}
                </p>
              </TableCell>
              <TableCell>
                <span class="text-xs text-muted-foreground">{{ projectTypeLabel(p.projectType) }}</span>
              </TableCell>
              <TableCell class="tabular-nums">{{ p.calcYear }}</TableCell>
              <TableCell>
                <span
                  class="inline-flex items-center gap-1.5 whitespace-nowrap rounded-full border px-2 py-0.5 text-xs"
                  :class="{
                    'border-emerald-500/40 bg-emerald-500/10 text-emerald-600':
                      projectStatusMeta(p.status).tone === 'ok',
                    'border-amber-500/40 bg-amber-500/10 text-amber-600':
                      projectStatusMeta(p.status).tone === 'warn',
                    'border-border bg-muted text-muted-foreground':
                      projectStatusMeta(p.status).tone === 'muted',
                  }"
                  :title="projectStatusMeta(p.status).hint"
                >
                  {{ projectStatusMeta(p.status).label }}
                </span>
              </TableCell>
              <TableCell>
                <span class="text-xs tabular-nums text-muted-foreground">
                  {{ formatDate(p.startDate) }}
                </span>
              </TableCell>
              <TableCell class="text-right">
                <div class="flex justify-end gap-1">
                  <Button
                    v-if="canUpdate && p.status !== 'archived'"
                    variant="ghost"
                    size="sm"
                    class="h-7 px-2 text-xs"
                    @click="openEdit(p)"
                  >
                    <Pencil class="h-3.5 w-3.5" />
                    编辑
                  </Button>
                  <Button
                    v-if="canArchive && p.status !== 'archived'"
                    variant="ghost"
                    size="sm"
                    class="h-7 px-2 text-xs"
                    @click="openArchive(p)"
                  >
                    <Archive class="h-3.5 w-3.5" />
                    归档
                  </Button>
                  <span
                    v-if="p.status === 'archived' || (!canUpdate && !canArchive)"
                    class="text-xs text-muted-foreground"
                  >
                    {{ p.status === 'archived' ? '只读' : '无权限' }}
                  </span>
                </div>
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>

      <EmptyState
        v-else-if="!loading"
        title="还没有项目"
        :description="canCreate ? '点右上角「新建项目」建档；系统会自动按编号规则取号。' : '当前账号没有新建项目的权限。'"
      />

      <div v-if="totalPages > 1" class="flex shrink-0 justify-center border-t border-border py-3">
        <Pagination :page="page" :total-pages="totalPages" @update:page="changePage" />
      </div>
    </div>

    <!-- 新建项目向导（PG-11，原独立页面已并入本弹窗） -->
    <ProjectWizardDialog v-model:open="createOpen" @created="onProjectCreated" />

    <!-- 编辑 -->
    <DialogRoot v-model:open="editOpen">
      <DialogContent class="max-w-md">
        <DialogTitle>编辑项目</DialogTitle>
        <DialogDescription>
          只改名称 / 年度 / 备注。坐标系、基准、单位方案建项目时已锁定，改动须新建项目。
        </DialogDescription>
        <div class="mt-4 space-y-3">
          <label class="block text-sm">
            <span class="text-muted-foreground">项目名称</span>
            <Input v-model="editName" class="mt-1" maxlength="128" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">计算年度</span>
            <Input v-model.number="editYear" type="number" class="mt-1" :min="2000" :max="2100" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">备注</span>
            <Textarea v-model="editRemark" class="mt-1" :rows="3" maxlength="500" />
          </label>
          <p class="text-xs text-muted-foreground">
            当前版本 v{{ editing?.version ?? 1 }}：别人先改过时这里会提示刷新后重试，不会覆盖对方改动。
          </p>
        </div>
        <div class="mt-5 flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="editOpen = false">取消</Button>
          <Button size="sm" :disabled="saving || !editName.trim()" @click="saveEdit">
            {{ saving ? '保存中…' : '保存' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>

    <!-- 归档 -->
    <DialogRoot v-model:open="archiveOpen">
      <DialogContent class="max-w-sm">
        <DialogTitle>归档项目</DialogTitle>
        <DialogDescription>
          归档后 {{ editing?.name }} 变为只读：不能再改、不能再新增版本，历史成果仍可查询。
        </DialogDescription>
        <div class="mt-5 flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="archiveOpen = false">取消</Button>
          <Button variant="destructive" size="sm" :disabled="archiving" @click="confirmArchive">
            {{ archiving ? '归档中…' : '确认归档' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>
  </PageSection>
</template>
