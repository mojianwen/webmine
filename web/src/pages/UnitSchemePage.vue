<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { DialogRoot } from 'reka-ui'
import { GitBranchPlus, Plus, RefreshCw, Scale, Table2, TriangleAlert } from 'lucide-vue-next'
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
import {
  createUnitSchemeApi,
  listUnitSchemesApi,
  newUnitSchemeVersionApi,
  unitFactorsApi,
  type UnitFactorView,
  type UnitSchemeView,
} from '../api/project'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import {
  densityUnits,
  formatFactor,
  gradeUnits,
  metalUnits,
  oreUnits,
  unitComboIssue,
} from '../lib/project'
import { useMine } from '../composables/useMine'
import { hasPermission } from '../stores/session'

/**
 * 单位制配置（PG-15 / API-048~051，ALG-04 / BR-09 / BR-21~23）。
 *
 * 这个页面存在的意义是**让用户看得见系数从哪来**：
 *   - 三单位组合 → 系数矩阵查一行 → 得到 factor 与推导式；
 *   - 缺行就是 30004，不许"猜一个系数"；
 *   - 页脚口径文本由服务端统一生成，页面只展示，不自己拼字符串。
 */

const { mineId, ensureMine, error: mineError } = useMine()

const items = ref<UnitSchemeView[]>([])
const loading = ref(false)
const pageError = ref<PresentedError | null>(null)

const activeId = ref<number | null>(null)
const factors = ref<UnitFactorView[]>([])
const factorFooter = ref('')
const factorText = ref('')
const tableVersion = ref(1)
const factorsLoading = ref(false)
const factorsError = ref<PresentedError | null>(null)

const createOpen = ref(false)
const creating = ref(false)
const form = ref({
  code: '',
  name: '',
  gradeUnit: 'g/t',
  oreUnit: 't',
  metalUnit: 't',
  densityUnit: 't/m3',
  setCurrent: true,
})

const canCreate = computed(() => hasPermission('project:unit:create'))
const canUpdate = computed(() => hasPermission('project:unit:update'))
const activeScheme = computed(() => items.value.find((u) => u.id === activeId.value) ?? null)
const comboIssue = computed(() => unitComboIssue(form.value.gradeUnit, form.value.metalUnit))

onMounted(async () => {
  if (!(await ensureMine())) return
  await load()
})

watch(activeId, (id) => {
  if (id) loadFactors(id)
})

async function load() {
  if (!mineId.value) return
  loading.value = true
  pageError.value = null
  try {
    const res = await listUnitSchemesApi(mineId.value)
    items.value = res.items
    if (!activeId.value || !res.items.some((u) => u.id === activeId.value)) {
      activeId.value = res.items.find((u) => u.isCurrent)?.id ?? res.items[0]?.id ?? null
    }
  } catch (e) {
    pageError.value = presentError(e, '单位方案列表加载失败')
  } finally {
    loading.value = false
  }
}

async function loadFactors(id: number) {
  if (!mineId.value) return
  factorsLoading.value = true
  factorsError.value = null
  try {
    const res = await unitFactorsApi(mineId.value, id)
    factors.value = res.items
    factorFooter.value = res.footerText
    factorText.value = res.factorText
    tableVersion.value = res.tableVersion
  } catch (e) {
    factorsError.value = presentError(e, '系数矩阵加载失败')
  } finally {
    factorsLoading.value = false
  }
}

async function create() {
  if (!mineId.value || comboIssue.value) return
  creating.value = true
  try {
    const created = await createUnitSchemeApi(mineId.value, {
      code: form.value.code.trim() || undefined,
      name: form.value.name.trim() || undefined,
      gradeUnit: form.value.gradeUnit,
      oreUnit: form.value.oreUnit,
      metalUnit: form.value.metalUnit,
      densityUnit: form.value.densityUnit,
      setCurrent: form.value.setCurrent,
    })
    toast({ title: '方案已创建', description: created.code, variant: 'success' })
    createOpen.value = false
    await load()
    activeId.value = created.id
  } catch (e) {
    toast({ title: '创建失败', description: toastText(e, '创建单位方案失败'), variant: 'error' })
  } finally {
    creating.value = false
  }
}

async function newVersion(u: UnitSchemeView) {
  if (!mineId.value) return
  try {
    const v = await newUnitSchemeVersionApi(mineId.value, u.id)
    toast({ title: '已新建版本', description: `${u.code} → ${v.code}`, variant: 'success' })
    await load()
    activeId.value = v.id
  } catch (e) {
    toast({ title: '升版失败', description: toastText(e, '新建版本失败'), variant: 'error' })
  }
}
</script>

<template>
  <div class="flex min-h-0 flex-col gap-3 lg:h-full">
    <PageSection
      title="单位方案"
      description="品位 / 矿石量 / 金属量三件套决定金属量怎么算。页脚口径文本由系数矩阵生成，出图出表原样打印。"
      bare
      class="flex min-h-0 flex-[3] flex-col overflow-hidden"
    >
      <template #icon>
        <Scale class="h-5 w-5 text-primary" />
      </template>
      <template #actions>
        <div class="flex items-center gap-2">
          <Badge variant="outline">共 {{ items.length }} 个方案</Badge>
          <Button variant="outline" size="sm" :disabled="loading" @click="load()">
            <RefreshCw class="h-3.5 w-3.5" :class="loading ? 'animate-spin' : ''" />
            刷新
          </Button>
          <Button v-if="canCreate" size="sm" @click="createOpen = true">
            <Plus class="h-3.5 w-3.5" />
            新建方案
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
                <TableHead class="w-36 whitespace-nowrap">编码</TableHead>
                <TableHead>方案</TableHead>
                <TableHead class="w-40 whitespace-nowrap">组合</TableHead>
                <TableHead class="w-20 whitespace-nowrap">版本</TableHead>
                <TableHead class="w-24 whitespace-nowrap">生效</TableHead>
                <TableHead class="w-36 whitespace-nowrap text-right">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow
                v-for="u in items"
                :key="u.id"
                class="cursor-pointer"
                :class="activeId === u.id ? 'bg-muted/50' : ''"
                @click="activeId = u.id"
              >
                <TableCell><span class="font-mono text-xs">{{ u.code }}</span></TableCell>
                <TableCell class="max-w-[24rem]">
                  <p class="truncate text-sm">{{ u.name }}</p>
                  <p class="truncate text-xs text-muted-foreground" :title="u.footerText">
                    {{ u.footerText }}
                  </p>
                </TableCell>
                <TableCell class="text-xs text-muted-foreground">
                  {{ u.gradeUnit }} × {{ u.oreUnit }} → {{ u.metalUnit }}
                </TableCell>
                <TableCell class="tabular-nums text-xs">v{{ u.version }}</TableCell>
                <TableCell>
                  <Badge v-if="u.isCurrent" variant="outline" class="border-emerald-500/40 text-emerald-600">
                    当前
                  </Badge>
                  <span v-else class="text-xs text-muted-foreground">—</span>
                </TableCell>
                <TableCell class="text-right">
                  <Button
                    v-if="canUpdate"
                    variant="ghost"
                    size="sm"
                    class="h-7 px-2 text-xs"
                    title="已被引用时只能新建版本"
                    @click.stop="newVersion(u)"
                  >
                    <GitBranchPlus class="h-3.5 w-3.5" />
                    升版
                  </Button>
                  <span v-else class="text-xs text-muted-foreground">无权限</span>
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
        <EmptyState
          v-else-if="!loading"
          title="还没有单位方案"
          description="标准组合是「g/t + t → t」，建一个即可开始算金属量。"
        />
      </div>
    </PageSection>

    <!-- 系数矩阵 -->
    <PageSection
      title="换算系数矩阵"
      :description="
        activeScheme
          ? `${activeScheme.code}：金属量 = 矿石量 × 品位 × 系数；系数表 v${tableVersion}`
          : '选择上方任一方案查看其系数行'
      "
      bare
      class="flex min-h-0 flex-[2] flex-col overflow-hidden"
    >
      <template #icon>
        <Table2 class="h-5 w-5 text-primary" />
      </template>
      <template #actions>
        <Badge v-if="factorText" variant="outline">本方案系数 {{ factorText }}</Badge>
      </template>

      <div class="flex min-h-0 flex-1 flex-col overflow-hidden px-6 pb-4 pt-2">
        <div
          v-if="factorsError"
          class="mb-3 shrink-0 rounded-lg border border-destructive/40 bg-destructive/5 px-3 py-2 text-sm text-destructive"
        >
          <p class="font-medium">{{ factorsError.hint?.title || '加载失败' }}</p>
          <p class="mt-1">{{ factorsError.message }}</p>
          <p v-if="factorsError.hint?.hint" class="mt-1 text-xs">{{ factorsError.hint.hint }}</p>
        </div>

        <p v-if="factorFooter" class="mb-3 shrink-0 rounded-lg border border-border bg-muted/30 px-3 py-2 text-xs">
          页脚口径：{{ factorFooter }}
        </p>

        <div v-if="factors.length" class="min-h-0 flex-1">
          <Table container-class="h-full">
            <TableHeader class="sticky top-0 z-10 bg-card">
              <TableRow>
                <TableHead class="w-24 whitespace-nowrap">品位</TableHead>
                <TableHead class="w-24 whitespace-nowrap">矿石量</TableHead>
                <TableHead class="w-24 whitespace-nowrap">金属量</TableHead>
                <TableHead class="w-28 whitespace-nowrap">系数</TableHead>
                <TableHead>推导式</TableHead>
                <TableHead class="w-24 whitespace-nowrap">表版本</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow
                v-for="f in factors"
                :key="f.id"
                :class="
                  activeScheme &&
                  f.gradeUnit === activeScheme.gradeUnit &&
                  f.oreUnit === activeScheme.oreUnit &&
                  f.metalUnit === activeScheme.metalUnit
                    ? 'bg-primary/5'
                    : ''
                "
              >
                <TableCell class="text-xs">{{ f.gradeUnit }}</TableCell>
                <TableCell class="text-xs">{{ f.oreUnit }}</TableCell>
                <TableCell class="text-xs">{{ f.metalUnit }}</TableCell>
                <TableCell class="font-mono text-xs">{{ formatFactor(f.factor) }}</TableCell>
                <TableCell class="text-xs">
                  {{ f.formulaText }}
                  <span v-if="f.isOverride" class="ml-1 text-amber-600" :title="f.overrideNote || ''">
                    （人工覆盖）
                  </span>
                </TableCell>
                <TableCell class="tabular-nums text-xs">v{{ f.tableVersion }}</TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
        <EmptyState
          v-else-if="!factorsLoading && !factorsError"
          title="没有系数行"
          description="该矿山还没有配置换算系数；建方案时会因为「缺系数行」被拒绝（30004）。"
        />
      </div>
    </PageSection>

    <DialogRoot v-model:open="createOpen">
      <DialogContent class="max-w-md">
        <DialogTitle>新建单位方案</DialogTitle>
        <DialogDescription>
          三单位组合必须有对应的系数行，否则会被拒绝（30004）。种子自带 6 组标准组合。
        </DialogDescription>
        <div class="mt-4 grid gap-3 sm:grid-cols-2">
          <label class="block text-sm">
            <span class="text-muted-foreground">编码</span>
            <Input v-model="form.code" class="mt-1" placeholder="留空自动生成" maxlength="32" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">名称</span>
            <Input v-model="form.name" class="mt-1" placeholder="留空自动生成" maxlength="64" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">品位单位 *</span>
            <select v-model="form.gradeUnit" class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm">
              <option v-for="g in gradeUnits" :key="g" :value="g">{{ g }}</option>
            </select>
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">矿石量单位 *</span>
            <select v-model="form.oreUnit" class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm">
              <option v-for="o in oreUnits" :key="o" :value="o">{{ o }}</option>
            </select>
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">金属量单位 *</span>
            <select v-model="form.metalUnit" class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm">
              <option v-for="m in metalUnits" :key="m" :value="m">{{ m }}</option>
            </select>
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">体重单位</span>
            <select v-model="form.densityUnit" class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm">
              <option v-for="d in densityUnits" :key="d" :value="d">{{ d }}</option>
            </select>
          </label>
          <p v-if="comboIssue" class="sm:col-span-2 rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-amber-700">
            {{ comboIssue }}
          </p>
          <label class="flex items-center gap-2 text-sm sm:col-span-2">
            <input v-model="form.setCurrent" type="checkbox" class="h-4 w-4" />
            <span class="text-muted-foreground">设为矿山当前方案</span>
          </label>
        </div>
        <div class="mt-5 flex justify-end gap-2">
          <Button variant="outline" size="sm" @click="createOpen = false">取消</Button>
          <Button size="sm" :disabled="creating || Boolean(comboIssue)" @click="create">
            {{ creating ? '创建中…' : '创建' }}
          </Button>
        </div>
      </DialogContent>
    </DialogRoot>
  </div>
</template>
