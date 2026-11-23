<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { DialogRoot } from 'reka-ui'
import { ArrowLeft, ArrowRight, Check, FolderPlus, TriangleAlert } from 'lucide-vue-next'
import {
  Badge,
  Button,
  DialogContent,
  DialogDescription,
  DialogTitle,
  EmptyState,
  Input,
  Textarea,
  toast,
} from '@mo/components'
import {
  createProjectApi,
  listCrsApi,
  listUnitSchemesApi,
  listVdatumsApi,
  type CrsView,
  type ProjectView,
  type UnitSchemeView,
  type VdatumView,
} from '../api/project'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import {
  crsSummary,
  currentYear,
  projectTypeLabel,
  projectTypes,
  vdatumTypeLabel,
  validateBasics,
  validateBindings,
  type ProjectForm,
} from '../lib/project'
import { useMine } from '../composables/useMine'

/**
 * 新建项目向导弹窗（PG-11 / API-037）。
 *
 * 原来是一个独立页面（/projects/new），现在并入项目列表页：
 * 建项目是"在列表上顺手加一条"的动作，跳走再跳回来会丢掉列表的筛选与页码。
 * 路由 /projects/new 仍保留，进入列表页时自动打开本弹窗（老链接不失效）。
 *
 * 边界（都在下面代码里，不用猜）：
 *   - 每次打开都重置步骤与表单：弹窗关掉再打开必须是干净状态，
 *     否则上次填到第 3 步的半截数据会带进来；
 *   - 每次打开都重拉三件套列表：用户可能刚去别的页新建了一个坐标系，
 *     缓存旧列表会让他选不到刚建的那个；
 *   - 提交中禁止关闭（遮罩点击 / Esc），否则请求还在飞、窗口没了，
 *     成功与否用户无从判断；
 *   - 30001 不是"请求失败"，要指出缺哪一项并给跳转（跳转前先关窗）。
 */

const props = defineProps<{ open: boolean }>()
const emit = defineEmits<{
  'update:open': [value: boolean]
  created: [payload: { project: ProjectView; demotedProjectId?: number }]
}>()

const router = useRouter()
const { mineId, ensureMine, error: mineError } = useMine()

const step = ref(1)
const submitting = ref(false)
const formError = ref<PresentedError | null>(null)
const crsList = ref<CrsView[]>([])
const vdatumList = ref<VdatumView[]>([])
const unitList = ref<UnitSchemeView[]>([])
const loadingRefs = ref(false)

function blankForm(): ProjectForm {
  return {
    name: `${currentYear()} 年储量年报`,
    projectType: 'reserve',
    calcYear: currentYear(),
    startDate: `${currentYear()}-01-01`,
    crsId: null,
    vdatumId: null,
    unitSchemeId: null,
    remark: '',
  }
}

const form = ref<ProjectForm>(blankForm())

const selectedCrs = computed(() => crsList.value.find((c) => c.id === form.value.crsId) ?? null)
const selectedVdatum = computed(() => vdatumList.value.find((v) => v.id === form.value.vdatumId) ?? null)
const selectedUnit = computed(() => unitList.value.find((u) => u.id === form.value.unitSchemeId) ?? null)

const basicsResult = computed(() => validateBasics(form.value))
const bindingsResult = computed(() => validateBindings(form.value))
const canNext = computed(() => (step.value === 1 ? basicsResult.value.ok : true))
const canSubmit = computed(() => basicsResult.value.ok && bindingsResult.value.ok)
/** 三件套齐不齐，决定第 2 步要不要引导去配置页 */
const lacksCrs = computed(() => !loadingRefs.value && crsList.value.length === 0)

watch(
  () => props.open,
  async (open) => {
    if (!open) return
    step.value = 1
    form.value = blankForm()
    formError.value = null
    if (!(await ensureMine())) return
    await loadRefs()
  },
  { immediate: true },
)

async function loadRefs() {
  if (!mineId.value) return
  loadingRefs.value = true
  try {
    const [crs, vd, unit] = await Promise.all([
      listCrsApi(mineId.value),
      listVdatumsApi(mineId.value),
      listUnitSchemesApi(mineId.value),
    ])
    crsList.value = crs.items
    vdatumList.value = vd.items
    unitList.value = unit.items
    // 默认选"当前生效"的那一个：三件套在矿山级已经绑定时，用户通常不需要改。
    form.value.crsId = crs.items.find((c) => c.isCurrent)?.id ?? crs.items[0]?.id ?? null
    form.value.vdatumId = vd.items.find((v) => v.isCurrent)?.id ?? vd.items[0]?.id ?? null
    form.value.unitSchemeId = unit.items.find((u) => u.isCurrent)?.id ?? unit.items[0]?.id ?? null
  } catch (e) {
    formError.value = presentError(e, '读取坐标系/基准/单位方案失败')
  } finally {
    loadingRefs.value = false
  }
}

function close() {
  emit('update:open', false)
}

/** 提交中不许关：请求还在飞时窗口消失，用户无法判断到底建成没建成。 */
function guardClose(e: Event) {
  if (submitting.value) e.preventDefault()
}

function next() {
  if (!canNext.value) return
  step.value = Math.min(3, step.value + 1)
}

function prev() {
  step.value = Math.max(1, step.value - 1)
}

async function submit() {
  if (!mineId.value || !canSubmit.value || submitting.value) return
  submitting.value = true
  formError.value = null
  try {
    const res = await createProjectApi(mineId.value, {
      name: form.value.name.trim(),
      projectType: form.value.projectType,
      calcYear: form.value.calcYear,
      crsId: form.value.crsId,
      vdatumId: form.value.vdatumId,
      unitSchemeId: form.value.unitSchemeId,
      startDate: form.value.startDate || undefined,
      remark: form.value.remark || undefined,
    })
    toast({
      title: '项目已创建',
      description: res.demotedProjectId
        ? `${res.project.code}；同年度原在办项目 #${res.demotedProjectId} 已自动转为历史`
        : res.project.code,
      variant: 'success',
    })
    emit('created', { project: res.project, demotedProjectId: res.demotedProjectId })
    close()
  } catch (e) {
    // 30001 走 hint（含跳转），其余走通用提示；两种都留在弹窗里，别关掉让用户重填
    formError.value = presentError(e, '创建项目失败')
    toast({ title: '创建失败', description: toastText(e, '创建项目失败'), variant: 'error' })
  } finally {
    submitting.value = false
  }
}

/** 跳去配置页前先关窗：不然新页面下面还压着一层没关的弹窗。 */
function jumpTo(name?: string) {
  if (!name) return
  close()
  router.push({ name })
}
</script>

<template>
  <DialogRoot :open="open" @update:open="(v) => emit('update:open', v)">
    <DialogContent
      class="max-h-[88vh] max-w-2xl overflow-y-auto"
      @escape-key-down="guardClose"
      @pointer-down-outside="guardClose"
    >
      <DialogTitle class="flex items-center gap-2">
        <FolderPlus class="h-5 w-5 text-primary" />
        新建项目
      </DialogTitle>
      <DialogDescription>
        三步确定项目的身份：基本信息 → 坐标系与高程基准 → 单位方案。三件套在建项目时锁定，事后不可更换。
      </DialogDescription>

      <!-- 步骤条 -->
      <ol class="mt-4 flex flex-wrap items-center gap-3 text-sm">
        <li
          v-for="(label, i) in ['基本信息', '坐标系与基准', '单位方案']"
          :key="label"
          class="flex items-center gap-2"
        >
          <span
            class="flex h-6 w-6 items-center justify-center rounded-full border text-xs"
            :class="
              step === i + 1
                ? 'border-primary bg-primary text-primary-foreground'
                : step > i + 1
                  ? 'border-emerald-500/50 bg-emerald-500/10 text-emerald-600'
                  : 'border-border text-muted-foreground'
            "
          >
            <Check v-if="step > i + 1" class="h-3.5 w-3.5" />
            <template v-else>{{ i + 1 }}</template>
          </span>
          <span :class="step === i + 1 ? 'font-medium' : 'text-muted-foreground'">{{ label }}</span>
          <span v-if="i < 2" class="mx-1 h-px w-6 bg-border" />
        </li>
      </ol>

      <div
        v-if="mineError || formError"
        class="mt-4 rounded-lg border border-destructive/40 bg-destructive/5 px-3 py-2 text-sm text-destructive"
      >
        <p class="flex items-center gap-1.5 font-medium">
          <TriangleAlert class="h-4 w-4" />
          {{ (mineError || formError)?.hint?.title || '操作失败' }}
        </p>
        <p class="mt-1">{{ (mineError || formError)?.message }}</p>
        <p v-if="(mineError || formError)?.hint?.hint" class="mt-1 text-xs opacity-90">
          {{ (mineError || formError)?.hint?.hint }}
        </p>
        <Button
          v-if="(mineError || formError)?.hint?.jumpTo"
          variant="outline"
          size="sm"
          class="mt-2"
          @click="jumpTo((mineError || formError)?.hint?.jumpTo)"
        >
          {{ (mineError || formError)?.hint?.jumpLabel || '前往处理' }}
        </Button>
      </div>

      <!-- 第 1 步 -->
      <div v-if="step === 1" class="mt-4 grid gap-4 sm:grid-cols-2">
        <label class="block text-sm sm:col-span-2">
          <span class="text-muted-foreground">项目名称 *</span>
          <Input v-model="form.name" class="mt-1" maxlength="128" placeholder="如 2026 年储量年报" />
        </label>
        <label class="block text-sm">
          <span class="text-muted-foreground">项目类型 *</span>
          <select
            v-model="form.projectType"
            class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm"
          >
            <option v-for="t in projectTypes" :key="t" :value="t">{{ projectTypeLabel(t) }}</option>
          </select>
        </label>
        <label class="block text-sm">
          <span class="text-muted-foreground">计算年度 *</span>
          <Input v-model.number="form.calcYear" type="number" class="mt-1" :min="2000" :max="2100" />
        </label>
        <label class="block text-sm">
          <span class="text-muted-foreground">开始日期</span>
          <Input v-model="form.startDate" type="date" class="mt-1" />
        </label>
        <label class="block text-sm sm:col-span-2">
          <span class="text-muted-foreground">备注</span>
          <Textarea
            v-model="form.remark"
            class="mt-1"
            :rows="2"
            maxlength="500"
            placeholder="如：年报口径，垂直纵投影 + 水平厚度"
          />
        </label>
        <p class="text-xs text-muted-foreground sm:col-span-2">
          项目编号留空即按矿山「工程号」规则自动取号（如 P2026001）；同矿同类型同年度只允许一个在办项目，
          新建时旧的会自动转为历史。
        </p>
        <ul v-if="!basicsResult.ok" class="space-y-1 text-xs text-destructive sm:col-span-2">
          <li v-for="e in basicsResult.errors" :key="e">· {{ e }}</li>
        </ul>
      </div>

      <!-- 第 2 步 -->
      <div v-else-if="step === 2" class="mt-4 space-y-4">
        <div v-if="loadingRefs" class="text-sm text-muted-foreground">正在读取坐标系与高程基准…</div>
        <template v-else-if="lacksCrs">
          <EmptyState
            title="矿山还没有配置坐标系"
            description="坐标系是坐标转换的唯一依据，必须先建好（或从模板导入）才能建项目。"
          />
          <Button variant="outline" size="sm" @click="jumpTo('settings-crs')">去配置坐标系</Button>
        </template>
        <template v-else>
          <label class="block text-sm">
            <span class="text-muted-foreground">坐标系 *</span>
            <select
              v-model.number="form.crsId"
              class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm"
            >
              <option v-for="c in crsList" :key="c.id" :value="c.id">
                {{ c.name }}（{{ c.code }}）{{ c.isCurrent ? ' · 当前' : '' }}
              </option>
            </select>
            <span v-if="selectedCrs" class="mt-1 block text-xs text-muted-foreground">
              {{ crsSummary(selectedCrs) }} · EPSG {{ selectedCrs.epsg || '手工定义' }} · 版本 v{{ selectedCrs.version }}
            </span>
          </label>

          <label class="block text-sm">
            <span class="text-muted-foreground">高程基准 *</span>
            <select
              v-model.number="form.vdatumId"
              class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm"
            >
              <option v-for="v in vdatumList" :key="v.id" :value="v.id">
                {{ v.name }}（{{ vdatumTypeLabel(v.vdatumType) }}）{{ v.isCurrent ? ' · 当前' : '' }}
              </option>
            </select>
            <span v-if="selectedVdatum" class="mt-1 block text-xs text-muted-foreground">
              与 1985 国家高程差值 {{ selectedVdatum.offsetToNational }} m
            </span>
          </label>

          <p class="rounded-lg border border-border bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
            这两项在建项目时锁定：之后想换坐标系只能新建项目，不允许就地改——否则历史成果无法复现。
          </p>
        </template>
      </div>

      <!-- 第 3 步 -->
      <div v-else class="mt-4 space-y-4">
        <label class="block text-sm">
          <span class="text-muted-foreground">单位方案 *</span>
          <select
            v-model.number="form.unitSchemeId"
            class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm"
          >
            <option v-for="u in unitList" :key="u.id" :value="u.id">
              {{ u.name }}（{{ u.code }}）{{ u.isCurrent ? ' · 当前' : '' }}
            </option>
          </select>
        </label>

        <div v-if="selectedUnit" class="rounded-lg border border-border bg-muted/30 px-3 py-2 text-sm">
          <p class="text-xs text-muted-foreground">报表页脚口径（由系数矩阵生成，出图出表原样打印）</p>
          <p class="mt-1">{{ selectedUnit.footerText }}</p>
        </div>

        <EmptyState
          v-if="unitList.length === 0"
          title="矿山还没有单位方案"
          description="没有单位方案就算不了金属量，请先在「单位制配置」里按标准组合建一个。"
        />

        <div class="rounded-lg border border-border px-3 py-3 text-sm">
          <p class="mb-2 text-xs text-muted-foreground">确认信息</p>
          <dl class="grid gap-1.5 sm:grid-cols-2">
            <div><dt class="inline text-muted-foreground">项目：</dt><dd class="inline">{{ form.name || '—' }}</dd></div>
            <div><dt class="inline text-muted-foreground">类型：</dt><dd class="inline">{{ projectTypeLabel(form.projectType) }}</dd></div>
            <div><dt class="inline text-muted-foreground">年度：</dt><dd class="inline">{{ form.calcYear }}</dd></div>
            <div><dt class="inline text-muted-foreground">开始：</dt><dd class="inline">{{ form.startDate || '—' }}</dd></div>
            <div class="sm:col-span-2"><dt class="inline text-muted-foreground">坐标系：</dt><dd class="inline">{{ selectedCrs?.name || '—' }}</dd></div>
            <div class="sm:col-span-2"><dt class="inline text-muted-foreground">高程基准：</dt><dd class="inline">{{ selectedVdatum?.name || '—' }}</dd></div>
          </dl>
        </div>

        <ul v-if="!bindingsResult.ok" class="space-y-1 text-xs text-destructive">
          <li v-for="e in bindingsResult.errors" :key="e">· {{ e }}</li>
        </ul>
      </div>

      <div class="mt-5 flex flex-wrap items-center gap-2">
        <Button variant="outline" size="sm" :disabled="step === 1 || submitting" @click="prev">
          <ArrowLeft class="h-3.5 w-3.5" />
          上一步
        </Button>
        <Button v-if="step < 3" size="sm" :disabled="!canNext" @click="next">
          下一步
          <ArrowRight class="h-3.5 w-3.5" />
        </Button>
        <Button v-else size="sm" :disabled="!canSubmit || submitting" @click="submit">
          <Check class="h-3.5 w-3.5" />
          {{ submitting ? '创建中…' : '创建项目' }}
        </Button>
        <Button variant="ghost" size="sm" :disabled="submitting" @click="close">取消</Button>
        <Badge variant="outline" class="ml-auto">第 {{ step }} / 3 步</Badge>
      </div>
    </DialogContent>
  </DialogRoot>
</template>
