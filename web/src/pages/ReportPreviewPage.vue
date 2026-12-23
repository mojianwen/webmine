<script setup lang="ts">
/**
 * 报表预览导出（PG-71 / API-154 / API-155）
 *
 * 四条与出图不同的口径，都写在界面上：
 *   - **预览不落库、不打水印**。它只是"取数 + 试算"，用户改条件就再看一次。
 *   - **未审批不是错误**（BR-14 / EX-38）。成果版本没发布照样能导，只是文件带「草稿」水印；
 *     界面上是黄条提示，不是红条错误。拦住会逼现场绕过系统。
 *   - **每次导出都是新任务**（nonce）。连点两次会给两份文件，设计明确允许。
 *   - **页脚口径由后端生成**（BR-23：units.FooterText）。这一页只负责显示，
 *     绝不自己拼"品位单位 g/t"——两处拼法不同，客户对账时先炸的就是它。
 */
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { Download, FileSpreadsheet, Play, TriangleAlert } from 'lucide-vue-next'
import { Badge, Button, EmptyState, Input, PageSection, toast } from '@mo/components'
import {
  exportReportApi,
  getReportExportApi,
  listReportExportsApi,
  listTemplatesApi,
  previewReportApi,
  signFileUrlApi,
  type ReportExportRecord,
  type ReportPreview,
  type ReportQuery,
  type ReportTemplate,
} from '../api/output'
import { listLevelsApi, type LevelView } from '../api/project'
import { listReserveVersionsApi, type ReserveVersionListRow } from '../api/reserve'
import { getTaskApi } from '../api/task'
import { useMine } from '../composables/useMine'
import { hasPermission } from '../stores/session'
import { hintForCode, presentError, type PresentedError } from '../lib/apiError'

const { mineId, ensureMine } = useMine()

const loading = ref(false)
const previewing = ref(false)
const exporting = ref(false)
const canExport = computed(() => hasPermission('output:report:export'))
const templates = ref<ReportTemplate[]>([])
const levels = ref<LevelView[]>([])
const versions = ref<ReserveVersionListRow[]>([])
const exports = ref<ReportExportRecord[]>([])
const preview = ref<ReportPreview | null>(null)
const pageError = ref<PresentedError | null>(null)

const taskStage = ref('')
const taskPercent = ref(0)
const lastFileId = ref<number | null>(null)
const lastExportId = ref<number | null>(null)

const form = reactive({
  templateId: null as number | null,
  reserveVersionId: null as number | null,
  levelId: null as number | null,
  periodFrom: '',
  periodTo: '',
})

const currentTemplate = computed(
  () => templates.value.find((t) => t.id === form.templateId) ?? null,
)

/** block / section 必须选储量版本（设计 7.3.34 的必填项）。 */
const needVersion = computed(
  () => currentTemplate.value?.dataSource === 'block' || currentTemplate.value?.dataSource === 'section',
)

/** 缺必需列时不许导：后端会 80001，先在这里挡住并指向 PG-70。 */
const blockedByMapping = computed(() => (currentTemplate.value?.missingFields.length ?? 0) > 0)

const canPreview = computed(
  () => form.templateId !== null && (!needVersion.value || form.reserveVersionId !== null),
)

/** 模板按数据源分组（下拉里的 optgroup）。 */
const grouped = computed(() => {
  const out = new Map<string, ReportTemplate[]>()
  for (const t of templates.value) {
    const key = t.dataSourceLabel || t.dataSource
    if (!out.has(key)) out.set(key, [])
    out.get(key)!.push(t)
  }
  return [...out.entries()]
})

let timer: ReturnType<typeof setTimeout> | null = null

async function load() {
  loading.value = true
  pageError.value = null
  try {
    if (!(await ensureMine()) || !mineId.value) return
    const mid = mineId.value
    const [tpl, lvRes, vs, ex] = await Promise.all([
      listTemplatesApi(mid),
      listLevelsApi(mid).catch(() => ({ items: [] as LevelView[] })),
      listReserveVersionsApi(mid).catch(() => ({
        items: [] as ReserveVersionListRow[],
        total: 0,
      })),
      listReportExportsApi(mid, 10).catch(() => [] as ReportExportRecord[]),
    ])
    templates.value = tpl.items
    levels.value = lvRes.items ?? []
    versions.value = vs.items ?? []
    exports.value = ex
    if (form.templateId === null) form.templateId = templates.value[0]?.id ?? null
  } catch (e) {
    pageError.value = presentError(e, '加载报表配置失败')
  } finally {
    loading.value = false
  }
}

function buildQuery(): ReportQuery {
  const filters: Record<string, unknown> = {}
  if (form.levelId) filters.levelId = form.levelId
  if (form.periodFrom.trim()) filters.periodFrom = form.periodFrom.trim()
  if (form.periodTo.trim()) filters.periodTo = form.periodTo.trim()
  return {
    templateId: form.templateId ?? undefined,
    dataSource: currentTemplate.value?.dataSource,
    reserveVersionId: needVersion.value ? form.reserveVersionId : null,
    filters: Object.keys(filters).length ? filters : undefined,
    maxRows: 200,
  }
}

async function doPreview() {
  if (!canPreview.value) return
  previewing.value = true
  pageError.value = null
  try {
    if (!(await ensureMine()) || !mineId.value) return
    const mid = mineId.value
    preview.value = await previewReportApi(mid, buildQuery())
  } catch (e) {
    preview.value = null
    pageError.value = presentError(e, '预览失败')
  } finally {
    previewing.value = false
  }
}

async function doExport() {
  if (!canExport.value || exporting.value || !canPreview.value || blockedByMapping.value) return
  exporting.value = true
  pageError.value = null
  lastFileId.value = null
  lastExportId.value = null
  taskStage.value = '已提交'
  taskPercent.value = 0
  try {
    if (!(await ensureMine()) || !mineId.value) return
    const mid = mineId.value
    const res = await exportReportApi(mid, {
      ...buildQuery(),
      fileName: currentTemplate.value ? `${currentTemplate.value.name}` : undefined,
    })
    lastExportId.value = res.exportId
    pollTask(res.taskId, res.exportId)
  } catch (e) {
    pageError.value = presentError(e, '提交导出失败')
    exporting.value = false
  }
}

function pollTask(taskId: number, exportId: number) {
  if (timer) clearTimeout(timer)
  const tick = async () => {
    if (!mineId.value) return
    try {
      const t = await getTaskApi(mineId.value, taskId)
      taskStage.value = t.stage || statusLabel(t.status)
      taskPercent.value = t.progress
      if (t.status === 'succeeded') {
        exporting.value = false
        taskStage.value = '完成'
        taskPercent.value = 100
        const rec = await getReportExportApi(mineId.value, exportId).catch(() => null)
        lastFileId.value = rec?.fileId ?? null
        if (rec) {
          const i = exports.value.findIndex((x) => x.id === rec.id)
          if (i >= 0) exports.value[i] = rec
          else exports.value.unshift(rec)
        }
        toast({
          title: '报表已生成',
          description: rec?.withWatermark ? '文件带「草稿」水印（成果未发布）' : '可以下载了',
        })
        return
      }
      if (t.status === 'failed' || t.status === 'dead' || t.status === 'canceled') {
        exporting.value = false
        const code = t.errorCode ?? -1
        pageError.value = {
          message: t.errorMessage || `报表导出${statusLabel(t.status)}`,
          code,
          hint: hintForCode(code),
        }
        return
      }
      timer = setTimeout(tick, 1500)
    } catch {
      timer = setTimeout(tick, 3000)
    }
  }
  timer = setTimeout(tick, 800)
}

function statusLabel(s: string): string {
  return s === 'queued' ? '排队中' : s === 'running' ? '生成中' : s
}

async function download(fileId: number) {
  if (!(await ensureMine()) || !mineId.value) return
  const mid = mineId.value
  try {
    const { url } = await signFileUrlApi(mid, fileId)
    window.open(url, '_blank', 'noopener')
  } catch (e) {
    toast({ title: '取下载链接失败', description: presentError(e, '请稍后重试').message })
  }
}

function onTemplateChange(id: number) {
  form.templateId = id || null
  form.reserveVersionId = null
  // 换模板后旧预览立刻作废：留着会让用户以为"这就是新模板的数据"。
  preview.value = null
}

onMounted(load)
onUnmounted(() => {
  if (timer) clearTimeout(timer)
})
</script>

<template>
  <PageSection
    title="报表预览导出"
    description="预览只取数不落盘；导出会按模板回填 xlsx，未审批的成果打草稿水印。"
  >
    <template #actions>
      <Badge v-if="currentTemplate?.builtin" variant="outline">内置模板</Badge>
    </template>

    <div
      v-if="pageError"
      class="mb-3 flex items-start gap-2 rounded-md border border-destructive/40 bg-destructive/5 px-3 py-2 text-xs"
    >
      <TriangleAlert class="mt-0.5 h-3.5 w-3.5 shrink-0 text-destructive" />
      <div>
        <p class="font-medium text-destructive">{{ pageError.hint?.title ?? '操作失败' }}</p>
        <p class="mt-0.5 text-muted-foreground">{{ pageError.message }}</p>
        <p v-if="pageError.hint" class="mt-1 text-muted-foreground">{{ pageError.hint.hint }}</p>
      </div>
    </div>

    <!-- 条件栏 -->
    <div class="mb-4 rounded-lg border bg-card p-3">
      <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <div class="space-y-1.5">
          <label class="text-xs font-medium text-muted-foreground" for="rpt-tpl">报表模板</label>
          <select
            id="rpt-tpl"
            :value="form.templateId ?? ''"
            class="h-8 w-full rounded-md border bg-background px-2 text-xs outline-none focus:ring-1 focus:ring-ring"
            @change="onTemplateChange(Number(($event.target as HTMLSelectElement).value))"
          >
            <option value="">— 请选择 —</option>
            <optgroup v-for="[label, list] in grouped" :key="label" :label="label">
              <option v-for="t in list" :key="t.id" :value="t.id">
                {{ t.name }}{{ t.isDefault ? '（默认）' : '' }}
              </option>
            </optgroup>
          </select>
        </div>

        <div v-if="needVersion" class="space-y-1.5">
          <label class="text-xs font-medium text-muted-foreground" for="rpt-ver">
            储量成果版本 <span class="text-destructive">*</span>
          </label>
          <select
            id="rpt-ver"
            v-model="form.reserveVersionId"
            class="h-8 w-full rounded-md border bg-background px-2 text-xs outline-none focus:ring-1 focus:ring-ring"
          >
            <option :value="null">— 请选择 —</option>
            <option v-for="v in versions" :key="v.id" :value="v.id">
              {{ v.name }}（{{ v.code }} · {{ v.status }}）
            </option>
          </select>
        </div>

        <div class="space-y-1.5">
          <label class="text-xs font-medium text-muted-foreground" for="rpt-level">中段</label>
          <select
            id="rpt-level"
            v-model="form.levelId"
            class="h-8 w-full rounded-md border bg-background px-2 text-xs outline-none focus:ring-1 focus:ring-ring"
          >
            <option :value="null">全部中段</option>
            <option v-for="l in levels" :key="l.id" :value="l.id">{{ l.name }}</option>
          </select>
        </div>

        <div class="space-y-1.5">
          <label class="text-xs font-medium text-muted-foreground">期间（工程量报表用）</label>
          <div class="flex items-center gap-1">
            <Input v-model="form.periodFrom" type="text" class="h-8" placeholder="2026-01" />
            <span class="text-xs text-muted-foreground">至</span>
            <Input v-model="form.periodTo" type="text" class="h-8" placeholder="2026-12" />
          </div>
        </div>
      </div>

      <div class="mt-3 flex items-center gap-2">
        <Button size="sm" :disabled="!canPreview || previewing" @click="doPreview">
          <Play class="mr-1 h-3.5 w-3.5" />{{ previewing ? '取数中…' : '预览' }}
        </Button>
        <Button
          size="sm"
          variant="outline"
          :disabled="!canExport || !canPreview || exporting || blockedByMapping"
          @click="doExport"
        >
          <FileSpreadsheet class="mr-1 h-3.5 w-3.5" />{{ exporting ? '导出中…' : '导出 xlsx' }}
        </Button>
        <span v-if="needVersion && !form.reserveVersionId" class="text-[11px] text-muted-foreground">
          块段法/断面法报表必须选一个成果版本——报表要能回答「这是哪一版的数」。
        </span>
        <span v-if="blockedByMapping" class="text-[11px] text-destructive">
          模板缺必需列，请先到「报表模板映射」补齐。
        </span>
      </div>

      <!-- 导出进度 -->
      <p v-if="!canExport" class="mt-2 text-xs text-muted-foreground">当前账号没有报表导出权限，可预览。请联系有权限的地质技术员导出。</p>
      <div v-if="exporting || taskPercent > 0" class="mt-3">
        <div class="mb-1 flex items-center justify-between text-[11px] text-muted-foreground">
          <span>{{ taskStage }}</span>
          <span>{{ taskPercent }}%</span>
        </div>
        <div class="h-1.5 w-full overflow-hidden rounded-full bg-muted">
          <div class="h-full rounded-full bg-primary transition-all" :style="{ width: `${taskPercent}%` }" />
        </div>
      </div>
      <div v-if="lastFileId" class="mt-2 flex items-center gap-2">
        <Button size="sm" @click="download(lastFileId)">
          <Download class="mr-1 h-3.5 w-3.5" />下载 xlsx
        </Button>
        <span class="text-[11px] text-muted-foreground">
          导出记录 #{{ lastExportId }}：模板回填 + 页脚口径已写入
        </span>
      </div>
    </div>

    <!-- 预览结果 -->
    <div v-if="preview" class="rounded-lg border bg-card">
      <!-- 水印提示（黄条，不是错误） -->
      <div
        v-if="preview.watermark"
        class="flex items-start gap-2 border-b border-amber-500/40 bg-amber-500/5 px-3 py-2 text-xs"
      >
        <TriangleAlert class="mt-0.5 h-3.5 w-3.5 shrink-0 text-amber-600" />
        <div>
          <p class="font-medium text-amber-700">
            {{ preview.watermark }}：导出会带水印，这是降级不是报错
          </p>
          <p class="mt-0.5 text-muted-foreground">
            {{ preview.reserveTitle || '成果版本未发布' }}。发布后重新导出即可去掉水印（BR-14）。
          </p>
        </div>
      </div>

      <div class="flex flex-wrap items-center justify-between gap-2 border-b px-3 py-2">
        <div class="text-xs font-medium">
          {{ preview.templateName }}
          <span class="ml-1 text-muted-foreground">{{ preview.dataSource }}</span>
          <Badge v-if="preview.element" variant="secondary" class="ml-1">元素 {{ preview.element }}</Badge>
        </div>
        <div class="text-[11px] text-muted-foreground">
          共 {{ preview.totalRows }} 行{{ preview.truncated ? `（预览前 ${preview.rows.length} 行）` : '' }}
          · 数据从第 {{ preview.rowStart }} 行起
        </div>
      </div>

      <div v-if="preview.checks.length" class="space-y-1 border-b px-3 py-2">
        <p
          v-for="(c, i) in preview.checks"
          :key="i"
          class="text-[11px]"
          :class="c.blocking ? 'text-destructive' : 'text-amber-700'"
        >
          · {{ c.message }}
        </p>
      </div>

      <div class="max-h-[520px] overflow-auto">
        <table class="w-full border-collapse text-xs">
          <thead class="sticky top-0 bg-muted/80 backdrop-blur">
            <tr>
              <th class="border-b px-2 py-1.5 text-left font-medium text-muted-foreground">#</th>
              <th
                v-for="(h, i) in preview.headers"
                :key="i"
                class="whitespace-nowrap border-b px-2 py-1.5 text-left font-medium"
              >
                {{ h }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="(row, ri) in preview.rows" :key="ri" class="hover:bg-accent/40">
              <td class="border-b px-2 py-1 text-muted-foreground">{{ ri + 1 }}</td>
              <td
                v-for="(cell, ci) in row"
                :key="ci"
                class="whitespace-nowrap border-b px-2 py-1"
                :class="ci === 0 ? 'font-medium' : 'text-right tabular-nums'"
              >
                {{ cell }}
              </td>
            </tr>
            <tr v-if="preview.rows.length === 0">
              <td :colspan="preview.headers.length + 1" class="px-3 py-6 text-center text-muted-foreground">
                当前条件下没有数据
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <div class="border-t bg-muted/30 px-3 py-2 text-[11px] leading-relaxed text-muted-foreground">
        {{ preview.footerText }}
      </div>
    </div>

    <EmptyState
      v-else-if="!loading"
      title="还没有预览"
      description="选好模板与条件后点「预览」：取数与统计都在服务端算，预览与导出用同一份取数逻辑。"
    />

    <!-- 最近导出 -->
    <div v-if="exports.length" class="mt-4 rounded-lg border bg-card">
      <div class="border-b px-3 py-2 text-xs font-medium text-muted-foreground">最近导出</div>
      <table class="w-full border-collapse text-xs">
        <tbody>
          <tr v-for="e in exports" :key="e.id" class="hover:bg-accent/40">
            <td class="border-b px-3 py-1.5">
              {{ e.templateName || `模板 #${e.templateId}` }}
              <Badge v-if="e.withWatermark" variant="outline" class="ml-1">草稿水印</Badge>
            </td>
            <td class="border-b px-3 py-1.5 text-muted-foreground">{{ e.createdAt }}</td>
            <td class="border-b px-3 py-1.5 text-right">
              <Button v-if="e.fileId" size="sm" variant="ghost" @click="download(e.fileId!)">
                <Download class="h-3.5 w-3.5" />
              </Button>
              <span v-else class="text-muted-foreground">无产物</span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </PageSection>
</template>
