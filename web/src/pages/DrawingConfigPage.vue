<script setup lang="ts">
/**
 * 出图配置（PG-65 / API-147~149）
 *
 * 这一页决定"这张图上要有什么"，点「出图准备」之后拿到的是**一张 draft 图纸**
 * （有图号、有要素统计、有体检结论），真正的文件要到 PG-66 才生成。
 *
 * 五条不能让步的口径：
 *   - **准备 ≠ 出图**。prepare 只是把图纸记录建出来并体检一遍，可以反复点；
 *     用户改一次参数就重新准备一次，覆盖同一张 draft（后端按 status 校验）。
 *   - **图签九项缺一项都不给过**。缺的值（图名/制图/审核）在这一页补齐，
 *     不要等导出时才被 80001 拦住——那时候用户已经切到预览页了。
 *   - **图框的 scaleDenom 只是默认值**，改了比例不改图幅。所以两个控件并排放，
 *     选图框带出比例，比例还能自己改。
 *   - **80004 不是"比例不合法"**，而是"这张纸装不下"。后端会把建议比例写进
 *     错误文案（"建议改用 1:10000"），这里把它抠出来做成一个按钮——
 *     让用户照着改，比让他自己算一遍换算快得多。
 *   - **要素统计与预览必须一致**。所以统计数只信后端返回的 entityStats，
 *     这一页不自己数几何（数一遍就会看见"812 与 800"的经典漂移）。
 */
import { computed, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ArrowRight, Frame, ListChecks, Play, TriangleAlert } from 'lucide-vue-next'
import { Badge, Button, EmptyState, Input, PageSection, toast } from '@mo/components'
import {
  elementSpecs,
  listFramesApi,
  prepareDrawingApi,
  type ElementInput,
  type ElementType,
  type FrameView,
  type PrepareResult,
} from '../api/output'
import { listLevelsApi, listProjectsApi, type LevelView, type ProjectView } from '../api/project'
import { useMine } from '../composables/useMine'
import { presentError, type PresentedError } from '../lib/apiError'

const { mineId, ensureMine } = useMine()
const router = useRouter()

const loading = ref(false)
const submitting = ref(false)
const frames = ref<FrameView[]>([])
const levels = ref<LevelView[]>([])
const projects = ref<ProjectView[]>([])
const result = ref<PrepareResult | null>(null)
const pageError = ref<PresentedError | null>(null)
/** 80004 时后端给的建议比例分母（从错误文案里抠出来）；没有就是 null。 */
const suggestedScale = ref<number | null>(null)

/** 要素勾选表：key 与后端 elXxx 常量一致。 */
const picked = reactive<Record<string, boolean>>(
  Object.fromEntries(elementSpecs.map((s) => [s.type, s.defaultOn])),
)

const form = reactive({
  frameId: null as number | null,
  /** 比例分母（1:2000 就填 2000）。选图框会带出图框的默认值，之后可改。 */
  scaleDenom: 2000,
  levelId: null as number | null,
  projectId: null as number | null,
  name: '',
  drawer: '',
  checker: '',
  /** 坐标网间距（米）。同一矿不同图要求不同，允许按图覆盖图框默认值。 */
  netSpacing: 100,
  /** 自由注记。 */
  text: '',
  textX: 0,
  textY: 0,
  textHeight: 3.5,
})

const currentFrame = computed(() => frames.value.find((f) => f.id === form.frameId) ?? null)
const currentLevel = computed(() => levels.value.find((l) => l.id === form.levelId) ?? null)

/** 缺哪几项（值层面，不是锚点层面）。在前端先挡一道，省一次 80001 往返。 */
const missingInputs = computed(() => {
  const miss: string[] = []
  if (!form.frameId) miss.push('图框')
  if (!form.levelId) miss.push('中段')
  if (!form.name.trim()) miss.push('图名')
  if (!form.drawer.trim()) miss.push('制图')
  if (!form.checker.trim()) miss.push('审核')
  return miss
})

const mainPickedCount = computed(
  () => elementSpecs.filter((s) => !s.decorative && picked[s.type]).length,
)

async function loadBase() {
  loading.value = true
  pageError.value = null
  try {
    await ensureMine()
    if (!mineId.value) return
    const [fs, ls, ps] = await Promise.all([
      listFramesApi(mineId.value),
      listLevelsApi(mineId.value),
      // 项目是可选筛选项：读失败不该让整页不可用（出图按中段走，项目只是收窄范围）。
      listProjectsApi(mineId.value, { size: 50 }).catch(() => ({ items: [] as ProjectView[] })),
    ])
    frames.value = fs
    levels.value = ls.items ?? []
    projects.value = ps.items ?? []
    applyDefaultFrame()
    applyDefaultLevel()
    syncDefaultName()
  } catch (e) {
    pageError.value = presentError(e, '读取图框与中段失败')
  } finally {
    loading.value = false
  }
}

/**
 * 默认图框：优先 isDefault，否则第一条。
 *
 * 抽成函数而不是写在 loadBase 里，是因为"图框可能被别处刷新"——
 * 只要有第二条入场路径，默认值填充就得只有一个出处（M4 分层报量踩过：
 * 两条入场路径只有一条填了默认值，另一条进来按钮永远是灰的）。
 */
function applyDefaultFrame() {
  if (form.frameId && frames.value.some((f) => f.id === form.frameId)) return
  const f = frames.value.find((x) => x.isDefault) ?? frames.value[0]
  if (f) pickFrame(f)
}

function applyDefaultLevel() {
  if (form.levelId && levels.value.some((l) => l.id === form.levelId)) return
  const l = levels.value[0]
  if (l) form.levelId = l.id
}

/** 图名默认"XX 中段平面图"。用户改过就不再覆盖（否则一改中段名字就丢了）。 */
let nameTouched = false
function syncDefaultName() {
  if (nameTouched) return
  form.name = currentLevel.value ? `${currentLevel.value.name}中段平面图` : ''
}

function pickFrame(f: FrameView) {
  form.frameId = f.id
  form.scaleDenom = f.scaleDenom || form.scaleDenom
  suggestedScale.value = null
}

/**
 * 下拉框切换图框。
 *
 * 不写成 `pickFrame(frames.find(...)!)`：find 可能返回 undefined（选项被并发刷新掉，
 * 或用户点了一个已删除的图框），`!` 只是骗过类型检查，运行时会抛 "Cannot read
 * properties of undefined"，整页白屏而控制台只给一行堆栈。
 */
function onFrameChange(e: Event) {
  const id = Number((e.target as HTMLSelectElement).value)
  const f = frames.value.find((x) => x.id === id)
  if (f) pickFrame(f)
}

function pickLevel(id: number) {
  form.levelId = id
  syncDefaultName()
}

/** 用户手工改图名后打标，配合 syncDefaultName 的"不再覆盖"。 */
function onNameInput(v: string | number | undefined) {
  form.name = String(v ?? '')
  nameTouched = form.name.trim() !== ''
}

/** 组装要素清单。注记内容为空时跳过（否则图上会出现一个空文本实体）。 */
function buildElements(): ElementInput[] {
  const out: ElementInput[] = []
  for (const spec of elementSpecs) {
    if (!picked[spec.type]) continue
    const el: ElementInput = { type: spec.type as ElementType }
    if (spec.type === 'coord_net') {
      el.options = { spacing: form.netSpacing }
    }
    if (spec.type === 'text') {
      const t = form.text.trim()
      if (!t) continue
      el.options = { text: t, x: form.textX, y: form.textY, height: form.textHeight }
    }
    out.push(el)
  }
  return out
}

async function submit() {
  if (!mineId.value || !form.frameId) return
  if (missingInputs.value.length > 0) return
  if (mainPickedCount.value === 0) {
    pageError.value = {
      message: '至少勾选一类主图要素（导线 / 巷道断面 / 腰线 / 测量点 / 注记），否则出来的是一张只有图框的空图。',
      code: -1,
    }
    return
  }
  submitting.value = true
  pageError.value = null
  suggestedScale.value = null
  try {
    const res = await prepareDrawingApi(mineId.value, {
      frameId: form.frameId,
      levelId: form.levelId,
      projectId: form.projectId,
      scaleDenom: form.scaleDenom,
      elements: buildElements(),
      name: form.name.trim(),
      drawer: form.drawer.trim(),
      checker: form.checker.trim(),
    })
    result.value = res
    // 只有"勾了注记但内容为空"才提醒：没勾注记本来就不该有注记，不必打扰。
    if (picked.text && !form.text.trim()) {
      toast({ title: '注记内容为空，已跳过', description: '填了文字再准备一次才会写进图里。' })
    }
    if (res.warnings.length > 0) {
      toast({ title: `图纸已准备（${res.code}），有告警`, description: res.warnings[0] })
    } else {
      toast({ title: `图纸已准备：${res.code}`, description: '去「图纸预览」看成图并导出 DXF' })
    }
  } catch (e) {
    const p = presentError(e, '出图准备失败')
    pageError.value = p
    // 80004：把后端算好的建议比例做成一个可点的动作
    if (p.code === 80004) {
      const m = /建议改用 1[:：]\s*(\d+)/.exec(p.message)
      suggestedScale.value = m ? Number(m[1]) : null
    }
  } finally {
    submitting.value = false
  }
}

function useSuggestedScale() {
  if (!suggestedScale.value) return
  form.scaleDenom = suggestedScale.value
  suggestedScale.value = null
  pageError.value = null
  toast({ title: `比例已改为 1:${form.scaleDenom}`, description: '再点一次「出图准备」' })
}

function goPreview() {
  if (!result.value) return
  void router.push({ name: 'drawing-preview', query: { drawingId: String(result.value.drawingId) } })
}

/** 要素统计展示顺序：主图要素按 elementSpecs 顺序，最后 total。 */
const statRows = computed(() => {
  const s = result.value?.entityStats ?? {}
  const rows = elementSpecs
    .filter((e) => !e.decorative)
    .map((e) => ({ label: e.label, value: s[e.type] ?? 0 }))
  rows.push({ label: '合计', value: s.total ?? 0 })
  return rows
})

const blockingChecks = computed(() => (result.value?.checks ?? []).filter((c) => c.blocking))
const softChecks = computed(() =>
  (result.value?.checks ?? []).filter((c) => !c.blocking),
)

const scaleText = computed(() => `1:${form.scaleDenom}`)

onMounted(loadBase)
</script>

<template>
  <div class="grid h-full grid-cols-1 gap-3 lg:grid-cols-[340px_1fr]">
    <!-- 左栏：图框 / 比例 / 中段 / 要素 -->
    <PageSection class="flex min-h-0 flex-col gap-3 overflow-y-auto">
      <div class="flex items-center gap-2">
        <Frame class="size-4 text-muted-foreground" />
        <h2 class="text-sm font-semibold">出图参数</h2>
      </div>

      <p v-if="loading" class="text-xs text-muted-foreground">加载中…</p>

      <!-- 图框 -->
      <div class="space-y-1.5">
        <label class="text-xs font-medium text-muted-foreground" for="frame">图框模板</label>
        <p
          v-if="frames.length === 0 && !loading"
          class="rounded-md border border-dashed p-3 text-xs leading-relaxed text-muted-foreground"
        >
          还没有图框。系统会为新矿山自动补种 A1/A0/A3 三套标准图框——若这里为空，多半是首次打开时接口没跑通，刷新一次即可。
        </p>
        <select
          v-else
          id="frame"
          :value="form.frameId ?? ''"
          class="h-8 w-full rounded-md border bg-background px-2 text-xs outline-none focus:ring-1 focus:ring-ring"
          @change="onFrameChange"
        >
          <option v-for="f in frames" :key="f.id" :value="f.id">
            {{ f.name }} · {{ f.paperSize }} · 1:{{ f.scaleDenom }}{{ f.isDefault ? ' · 默认' : '' }}
          </option>
        </select>
        <p v-if="currentFrame" class="text-[11px] leading-relaxed text-muted-foreground">
          图幅 {{ currentFrame.paperW }}×{{ currentFrame.paperH }} mm，去边框后可画
          {{ Math.round(currentFrame.paperW - currentFrame.margin * 2) }}×{{
            Math.round(currentFrame.paperH - currentFrame.margin * 2)
          }}
          mm。
        </p>
        <p
          v-if="currentFrame && currentFrame.missingFields.length > 0"
          class="text-[11px] leading-relaxed text-amber-600"
        >
          该图框模板缺图签锚点：{{ currentFrame.missingFields.join('、') }}。缺锚点会被 80001
          拦下，请换一个图框或在模板里补齐九项版式。
        </p>
      </div>

      <!-- 比例 -->
      <div class="grid grid-cols-2 gap-2">
        <div class="space-y-1.5">
          <label class="text-xs font-medium text-muted-foreground" for="scale">比例分母</label>
          <Input id="scale" v-model.number="form.scaleDenom" type="number" step="500" min="1" class="h-8" />
        </div>
        <div class="space-y-1.5">
          <label class="text-xs font-medium text-muted-foreground" for="net">坐标网间距 (m)</label>
          <Input id="net" v-model.number="form.netSpacing" type="number" step="50" min="10" class="h-8" />
        </div>
      </div>
      <p class="text-[11px] leading-relaxed text-muted-foreground">
        当前 <span class="font-medium">{{ scaleText }}</span>：1 米地面距离画成
        {{ (1000 / (form.scaleDenom || 1)).toFixed(2) }} mm。改比例不改图幅——
        装不下就把分母调大，或换更大的图框。
      </p>

      <!-- 中段 / 项目 -->
      <div class="grid grid-cols-2 gap-2">
        <div class="space-y-1.5">
          <label class="text-xs font-medium text-muted-foreground" for="level">中段</label>
          <select
            id="level"
            :value="form.levelId ?? ''"
            class="h-8 w-full rounded-md border bg-background px-2 text-xs outline-none focus:ring-1 focus:ring-ring"
            @change="pickLevel(Number(($event.target as HTMLSelectElement).value))"
          >
            <option v-for="l in levels" :key="l.id" :value="l.id">{{ l.name }}</option>
          </select>
        </div>
        <div class="space-y-1.5">
          <label class="text-xs font-medium text-muted-foreground" for="proj">项目（可选）</label>
          <select
            id="proj"
            v-model="form.projectId"
            class="h-8 w-full rounded-md border bg-background px-2 text-xs outline-none focus:ring-1 focus:ring-ring"
          >
            <option :value="null">不限</option>
            <option v-for="p in projects" :key="p.id" :value="p.id">{{ p.name }}</option>
          </select>
        </div>
      </div>

      <!-- 图签三项（其余六项由后端按图框与当前数据自动填） -->
      <div class="space-y-1.5">
        <label class="text-xs font-medium text-muted-foreground" for="dname">图名</label>
        <Input
          id="dname"
          :model-value="form.name"
          type="text"
          class="h-8"
          placeholder="如：500 中段平面图"
          @update:model-value="onNameInput"
        />
      </div>
      <div class="grid grid-cols-2 gap-2">
        <div class="space-y-1.5">
          <label class="text-xs font-medium text-muted-foreground" for="drawer">制图</label>
          <Input id="drawer" v-model="form.drawer" type="text" class="h-8" placeholder="制图人" />
        </div>
        <div class="space-y-1.5">
          <label class="text-xs font-medium text-muted-foreground" for="checker">审核</label>
          <Input id="checker" v-model="form.checker" type="text" class="h-8" placeholder="审核人" />
        </div>
      </div>

      <!-- 要素 -->
      <div class="space-y-1.5">
        <div class="flex items-center gap-2">
          <ListChecks class="size-3.5 text-muted-foreground" />
          <p class="text-xs font-medium text-muted-foreground">图上要素</p>
        </div>
        <label
          v-for="s in elementSpecs"
          :key="s.type"
          class="flex items-center gap-2 rounded px-1 py-1 text-xs hover:bg-accent"
        >
          <input v-model="picked[s.type]" type="checkbox" />
          <span class="flex-1">{{ s.label }}</span>
          <span v-if="s.decorative" class="text-[10px] text-muted-foreground">不计入统计</span>
        </label>
      </div>

      <div v-if="picked.text" class="space-y-2 rounded-md border border-dashed p-2">
        <div class="space-y-1.5">
          <label class="text-xs font-medium text-muted-foreground" for="txt">注记文字</label>
          <Input id="txt" v-model="form.text" type="text" class="h-8" placeholder="如：回风巷（未施工）" />
        </div>
        <div class="grid grid-cols-3 gap-2">
          <div class="space-y-1.5">
            <label class="text-[11px] text-muted-foreground" for="tx">E (m)</label>
            <Input id="tx" v-model.number="form.textX" type="number" step="10" class="h-8" />
          </div>
          <div class="space-y-1.5">
            <label class="text-[11px] text-muted-foreground" for="ty">N (m)</label>
            <Input id="ty" v-model.number="form.textY" type="number" step="10" class="h-8" />
          </div>
          <div class="space-y-1.5">
            <label class="text-[11px] text-muted-foreground" for="th">字高 (mm)</label>
            <Input id="th" v-model.number="form.textHeight" type="number" step="0.5" min="1" class="h-8" />
          </div>
        </div>
        <p class="text-[11px] leading-relaxed text-muted-foreground">
          坐标是世界坐标（米）。落在窗口外的注记不会出现在图里。
        </p>
      </div>

      <p v-if="missingInputs.length > 0" class="text-[11px] leading-relaxed text-muted-foreground">
        还差：{{ missingInputs.join('、') }}
      </p>

      <Button class="w-full" :disabled="missingInputs.length > 0 || submitting" @click="submit">
        <Play class="mr-1.5 size-4" />
        {{ submitting ? '准备中…' : '出图准备' }}
      </Button>

      <div
        v-if="pageError"
        class="space-y-2 rounded-md border border-destructive/40 bg-destructive/5 p-2 text-[11px] leading-relaxed text-destructive"
      >
        <p>{{ pageError.message }}</p>
        <p v-if="pageError.hint" class="text-destructive/80">
          {{ pageError.hint.hint }}
        </p>
        <Button v-if="suggestedScale" size="sm" variant="outline" @click="useSuggestedScale">
          改为 1:{{ suggestedScale }}
        </Button>
      </div>
    </PageSection>

    <!-- 右栏：准备结果 -->
    <div class="flex min-h-0 flex-col gap-3 overflow-y-auto">
      <PageSection v-if="!result" class="flex flex-1 items-center justify-center">
        <EmptyState
          title="还没有准备好的图纸"
          description="左侧选图框、中段，补上图名/制图/审核，勾好要素后点「出图准备」：系统会建一张 draft 图纸，体检一遍几何，并给出这张图上的要素统计。"
        />
      </PageSection>

      <template v-else>
        <PageSection class="space-y-3">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex items-center gap-2">
              <h2 class="text-sm font-semibold">{{ result.code }} · {{ form.name }}</h2>
              <Badge variant="secondary">{{ result.status === 'draft' ? '草稿' : result.status }}</Badge>
            </div>
            <Button size="sm" @click="goPreview">
              去预览并导出
              <ArrowRight class="ml-1 size-3.5" />
            </Button>
          </div>

          <div class="grid grid-cols-2 gap-2 md:grid-cols-4">
            <div class="rounded-md border p-2">
              <p class="text-[11px] text-muted-foreground">图幅 / 比例</p>
              <p class="font-mono text-sm">
                {{ result.frame.paperSize }} · 1:{{ form.scaleDenom }}
              </p>
            </div>
            <div class="rounded-md border p-2">
              <p class="text-[11px] text-muted-foreground">世界窗口（米）</p>
              <p class="font-mono text-[11px] leading-tight">
                E {{ Math.round(result.window.minE) }}–{{ Math.round(result.window.maxE) }}<br />
                N {{ Math.round(result.window.minN) }}–{{ Math.round(result.window.maxN) }}
              </p>
            </div>
            <div class="rounded-md border p-2">
              <p class="text-[11px] text-muted-foreground">预计耗时</p>
              <p class="font-mono text-sm">{{ result.estimatedSeconds }} s</p>
            </div>
            <div class="rounded-md border p-2">
              <p class="text-[11px] text-muted-foreground">阻断项</p>
              <p class="font-mono text-sm" :class="blockingChecks.length > 0 ? 'text-destructive' : ''">
                {{ blockingChecks.length }}
              </p>
            </div>
          </div>

          <!-- 体检 -->
          <div class="space-y-1">
            <p class="text-xs font-medium text-muted-foreground">出图体检（BR-17）</p>
            <p v-if="result.checks.length === 0" class="text-[11px] text-muted-foreground">
              体检通过：没有阻断项，也没有告警。
            </p>
            <p
              v-for="(c, i) in blockingChecks"
              :key="`b${i}`"
              class="flex items-start gap-1.5 text-[11px] leading-relaxed text-destructive"
            >
              <TriangleAlert class="mt-0.5 size-3.5 shrink-0" />
              <span>[{{ c.code }}] {{ c.message }}</span>
            </p>
            <p
              v-for="(c, i) in softChecks"
              :key="`s${i}`"
              class="flex items-start gap-1.5 text-[11px] leading-relaxed text-amber-600"
            >
              <TriangleAlert class="mt-0.5 size-3.5 shrink-0" />
              <span>[{{ c.code }}] {{ c.message }}</span>
            </p>
          </div>

          <div v-if="result.warnings.length > 0" class="space-y-1">
            <p
              v-for="(w, i) in result.warnings"
              :key="i"
              class="text-[11px] leading-relaxed text-muted-foreground"
            >
              · {{ w }}
            </p>
          </div>
        </PageSection>

        <!-- 要素统计 -->
        <PageSection class="space-y-2">
          <h3 class="text-xs font-semibold">要素统计</h3>
          <div class="grid grid-cols-3 gap-2 md:grid-cols-6">
            <div v-for="r in statRows" :key="r.label" class="rounded-md border p-2">
              <p class="text-[11px] text-muted-foreground">{{ r.label }}</p>
              <p class="font-mono text-sm">{{ r.value }}</p>
            </div>
          </div>
        </PageSection>

        <!-- 图签九项 -->
        <PageSection class="space-y-2">
          <div class="flex items-center justify-between">
            <h3 class="text-xs font-semibold">图签九项</h3>
            <span class="text-[11px] text-muted-foreground">缺任一项即不许导出（80001）</span>
          </div>
          <div class="grid grid-cols-2 gap-x-4 gap-y-1 md:grid-cols-3">
            <div v-for="t in result.titleBlock" :key="t.key" class="flex items-baseline justify-between gap-2 text-[11px]">
              <span class="text-muted-foreground">{{ t.label }}</span>
              <span class="truncate font-medium" :class="t.missing ? 'text-destructive' : ''">
                {{ t.value || '（缺）' }}
              </span>
            </div>
          </div>
        </PageSection>
      </template>
    </div>
  </div>
</template>
