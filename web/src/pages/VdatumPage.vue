<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { DialogRoot } from 'reka-ui'
import { Layers3, Plus, RefreshCw, TriangleAlert } from 'lucide-vue-next'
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
import { createVdatumApi, listVdatumsApi, setCurrentVdatumApi, type VdatumView } from '../api/project'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import { vdatumTypeLabel, vdatumTypes } from '../lib/project'
import { useMine } from '../composables/useMine'
import { hasPermission } from '../stores/session'

/**
 * 高程基准（PG-13 / API-046~047）。
 *
 * 高程基准与平面坐标系**解耦**（F-A03）：换坐标系不一定换基准，
 * 所以这是独立一页而不是坐标系页里的一个字段。
 * 唯一容易填错的字段是「与 1985 国家高程的差值」——现场常把高程值填进来，
 * 后端按 ±500 m 拦，前端在这里先解释清楚。
 */

const router = useRouter()
const { mineId, ensureMine, error: mineError } = useMine()

const items = ref<VdatumView[]>([])
const loading = ref(false)
const pageError = ref<PresentedError | null>(null)

const createOpen = ref(false)
const creating = ref(false)
const form = ref({ code: '', name: '', vdatumType: '1985_national', offsetToNational: 0, setCurrent: true })

const canCreate = computed(() => hasPermission('project:datum:create'))
const canSwitch = computed(() => hasPermission('project:datum:update'))
const switching = ref(false)

async function setCurrent(datum: VdatumView) {
  if (!mineId.value || !canSwitch.value || switching.value || datum.isCurrent) return
  if (!window.confirm(`将「${datum.name}」设为矿山默认高程基准？已有项目的基准不变。`)) return
  switching.value = true
  try {
    await setCurrentVdatumApi(mineId.value, datum.id)
    await load()
    toast({ title: '默认高程基准已切换', description: datum.name, variant: 'success' })
  } catch (error) {
    toast({ title: '切换失败', description: toastText(error, '请刷新后重试'), variant: 'error' })
  } finally {
    switching.value = false
  }
}

onMounted(async () => {
  if (!(await ensureMine())) return
  await load()
})

async function load() {
  if (!mineId.value) return
  loading.value = true
  pageError.value = null
  try {
    const res = await listVdatumsApi(mineId.value)
    items.value = res.items
  } catch (e) {
    pageError.value = presentError(e, '高程基准列表加载失败')
  } finally {
    loading.value = false
  }
}

async function create() {
  if (!mineId.value) return
  creating.value = true
  try {
    await createVdatumApi(mineId.value, { ...form.value })
    toast({ title: '基准已创建', description: form.value.code, variant: 'success' })
    createOpen.value = false
    await load()
  } catch (e) {
    toast({ title: '创建失败', description: toastText(e, '创建基准失败'), variant: 'error' })
  } finally {
    creating.value = false
  }
}

function jumpTo(name?: string) {
  if (name) router.push({ name })
}
</script>

<template>
  <div class="flex min-h-0 flex-col gap-3 lg:h-full">
    <PageSection
      title="高程基准"
      description="高程基准与平面坐标系独立配置、可任意组合。每个数据集都必须带基准标识，图签与报表页脚会打印它。"
      bare
      class="flex min-h-0 flex-1 flex-col overflow-hidden"
    >
      <template #icon>
        <Layers3 class="h-5 w-5 text-primary" />
      </template>
      <template #actions>
        <div class="flex items-center gap-2">
          <Badge variant="outline">共 {{ items.length }} 个</Badge>
          <Button variant="outline" size="sm" :disabled="loading" @click="load()">
            <RefreshCw class="h-3.5 w-3.5" :class="loading ? 'animate-spin' : ''" />
            刷新
          </Button>
          <Button v-if="canCreate" size="sm" @click="createOpen = true">
            <Plus class="h-3.5 w-3.5" />
            新建基准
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

      <div class="flex min-h-0 flex-1 flex-col overflow-hidden px-6 pb-4 pt-2">
        <div v-if="items.length" class="min-h-0 flex-1">
          <Table container-class="h-full">
            <TableHeader class="sticky top-0 z-10 bg-card">
              <TableRow>
                <TableHead class="w-40 whitespace-nowrap">编码</TableHead>
                <TableHead>名称</TableHead>
                <TableHead class="w-40 whitespace-nowrap">类型</TableHead>
                <TableHead class="w-40 whitespace-nowrap">与 1985 高程差值</TableHead>
                <TableHead class="w-24 whitespace-nowrap">生效</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="v in items" :key="v.id">
                <TableCell><span class="font-mono text-xs">{{ v.code }}</span></TableCell>
                <TableCell class="text-sm">{{ v.name }}</TableCell>
                <TableCell class="text-xs">{{ vdatumTypeLabel(v.vdatumType) }}</TableCell>
                <TableCell class="tabular-nums text-xs">{{ v.offsetToNational.toFixed(4) }} m</TableCell>
                <TableCell>
                  <Badge v-if="v.isCurrent" variant="outline" class="whitespace-nowrap border-emerald-500/40 text-emerald-600">
                    当前
                  </Badge>
                  <Button v-else-if="canSwitch" size="sm" variant="outline" class="whitespace-nowrap" :disabled="switching || loading || creating" @click="setCurrent(v)">设为当前</Button>
                  <span v-else class="text-xs text-muted-foreground">—</span>
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
        <EmptyState
          v-else-if="!loading"
          class="my-4"
          title="还没有高程基准"
          description="至少需要一个基准（通常是 1985 国家高程）才能建项目。"
        />
      </div>
    </PageSection>

    <DialogRoot v-model:open="createOpen">
      <DialogContent class="max-w-md">
        <DialogTitle>新建高程基准</DialogTitle>
        <DialogDescription>
          「与 1985 国家高程的差值」填 **差值**，不是高程值。例如地方独立高程比国家高程高 0.35 m，就填 0.35。
        </DialogDescription>
        <div class="mt-4 space-y-3">
          <label class="block text-sm">
            <span class="text-muted-foreground">编码 *</span>
            <Input v-model="form.code" class="mt-1" placeholder="1985" maxlength="32" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">名称 *</span>
            <Input v-model="form.name" class="mt-1" placeholder="1985 国家高程" maxlength="64" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">类型 *</span>
            <select
              v-model="form.vdatumType"
              class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm"
            >
              <option v-for="t in vdatumTypes" :key="t" :value="t">{{ vdatumTypeLabel(t) }}</option>
            </select>
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">与 1985 国家高程差值（m）</span>
            <Input v-model.number="form.offsetToNational" type="number" step="0.0001" class="mt-1" />
          </label>
          <label class="flex items-center gap-2 text-sm">
            <input v-model="form.setCurrent" type="checkbox" class="h-4 w-4" />
            <span class="text-muted-foreground">设为矿山当前基准</span>
          </label>
        </div>
        <div class="mt-5 flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="createOpen = false">取消</Button>
          <Button size="sm" :disabled="creating || !form.code || !form.name" @click="create">
            {{ creating ? '创建中…' : '创建' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>

    <p class="text-xs text-muted-foreground">
      下一步：<button class="underline" @click="jumpTo('settings-units')">配置单位制与换算系数</button>
    </p>
  </div>
</template>
