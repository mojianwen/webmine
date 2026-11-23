<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { DialogRoot } from 'reka-ui'
import {
  BadgeCheck,
  CircleSlash,
  Compass,
  GitBranchPlus,
  Plus,
  RefreshCw,
  Ruler,
  TriangleAlert,
} from 'lucide-vue-next'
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
  Textarea,
  toast,
} from '@mo/components'
import {
  createCrsApi,
  listCrsApi,
  newCrsVersionApi,
  validateKnownPointsApi,
  type CrsView,
  type KnownPointResult,
} from '../api/project'
import { presentError, toastText, type PresentedError } from '../lib/apiError'
import { crsSummary, parseKnownPoints } from '../lib/project'
import { useMine } from '../composables/useMine'
import { hasPermission } from '../stores/session'

/**
 * 坐标系配置（PG-12 / API-041~044）。
 *
 * 设计上这里最容易出问题的是"改坐标系"：BR-05 规定旧版本永不原地改，
 * 所以界面上**没有编辑按钮**，只有「新建版本」。想原地改的后果由后端 30002 兜住，
 * 这里只负责把那条提示讲清楚。
 */

const router = useRouter()
const { mineId, ensureMine, error: mineError } = useMine()

const items = ref<CrsView[]>([])
const loading = ref(false)
const pageError = ref<PresentedError | null>(null)

const createOpen = ref(false)
const creating = ref(false)
const form = ref({
  code: '',
  name: '',
  epsg: 4543,
  projString: '+proj=tmerc +lat_0=0 +lon_0=102 +k=1 +x_0=500000 +y_0=0 +ellps=GRS80 +units=m +no_defs',
  zoneNo: 34,
  zoneWidth: 3,
  yContainsZone: false,
  falseEasting: 500000,
  towgs84: '',
  activate: true,
})

/** 已知点校验面板 */
const checkCrsId = ref<number | null>(null)
const pointText = ref('')
const checking = ref(false)
const checkResult = ref<KnownPointResult | null>(null)
const checkError = ref<PresentedError | null>(null)

const canCreate = computed(() => hasPermission('project:crs:create'))
const canUpdate = computed(() => hasPermission('project:crs:update'))
const checkCrs = computed(() => items.value.find((c) => c.id === checkCrsId.value) ?? null)
const parsed = computed(() => parseKnownPoints(pointText.value))

onMounted(async () => {
  if (!(await ensureMine())) return
  await load()
})

async function load() {
  if (!mineId.value) return
  loading.value = true
  pageError.value = null
  try {
    const res = await listCrsApi(mineId.value)
    items.value = res.items
    if (!checkCrsId.value || !res.items.some((c) => c.id === checkCrsId.value)) {
      checkCrsId.value = res.items.find((c) => c.isCurrent)?.id ?? res.items[0]?.id ?? null
    }
  } catch (e) {
    pageError.value = presentError(e, '坐标系列表加载失败')
  } finally {
    loading.value = false
  }
}

async function create() {
  if (!mineId.value) return
  creating.value = true
  try {
    await createCrsApi(mineId.value, {
      ...form.value,
      // 空串不要发过去：后端会把空串当成"解析失败"
      towgs84: form.value.towgs84.trim() || undefined,
    })
    toast({ title: '坐标系已创建', description: form.value.code, variant: 'success' })
    createOpen.value = false
    await load()
  } catch (e) {
    toast({ title: '创建失败', description: toastText(e, '创建坐标系失败'), variant: 'error' })
  } finally {
    creating.value = false
  }
}

/** 升版：不改旧行，生成 code-vN 的新行（BR-05）。 */
async function newVersion(c: CrsView) {
  if (!mineId.value) return
  try {
    const v = await newCrsVersionApi(mineId.value, c.id)
    toast({
      title: '已新建版本',
      description: `${c.code} → ${v.code}（v${v.version}）。旧版本仍被历史项目引用。`,
      variant: 'success',
    })
    await load()
  } catch (e) {
    toast({ title: '升版失败', description: toastText(e, '新建版本失败'), variant: 'error' })
  }
}

/** 已知点校验：不通过也是 200，看 passed。 */
async function runCheck() {
  if (!mineId.value || !checkCrsId.value) return
  if (parsed.value.errors.length > 0) {
    toast({ title: '粘贴内容有误', description: parsed.value.errors[0].message, variant: 'error' })
    return
  }
  if (parsed.value.points.length < 5) {
    toast({ title: '点数不足', description: '至少需要 5 个已知点才能发现粗差', variant: 'error' })
    return
  }
  checking.value = true
  checkResult.value = null
  checkError.value = null
  try {
    checkResult.value = await validateKnownPointsApi(mineId.value, {
      crsId: checkCrsId.value,
      knownPoints: parsed.value.points,
    })
  } catch (e) {
    checkError.value = presentError(e, '已知点校验失败')
  } finally {
    checking.value = false
  }
}

function jumpTo(name?: string) {
  if (name) router.push({ name })
}
</script>

<template>
  <!--
    满屏布局：桌面端锁成一屏（100dvh 减去内容区 p-5 的上下 2.5rem），
    页面本身不出现纵向滚动条；两栏各自在内部滚动。
    移动端（<lg）不锁高度，仍按普通文档流滚动——小屏强行锁高会把内容压成一条缝。
  -->
  <div class="flex flex-col gap-3 lg:h-[calc(100dvh-2.5rem)]">
    <PageSection
      title="坐标系配置"
      description="平面坐标系与投影参数。被项目引用后只能「新建版本」，不允许原地修改，否则历史成果无法复现。"
      bare
      class="flex min-h-0 flex-[3] flex-col overflow-hidden"
    >
      <template #icon>
        <Compass class="h-5 w-5 text-primary" />
      </template>
      <template #actions>
        <div class="flex items-center gap-2">
          <Badge variant="outline">共 {{ items.length }} 个版本</Badge>
          <Button variant="outline" size="sm" :disabled="loading" @click="load()">
            <RefreshCw class="h-3.5 w-3.5" :class="loading ? 'animate-spin' : ''" />
            刷新
          </Button>
          <Button v-if="canCreate" size="sm" @click="createOpen = true">
            <Plus class="h-3.5 w-3.5" />
            新建坐标系
          </Button>
        </div>
      </template>

      <div
        v-if="mineError || pageError"
        class="mx-6 mt-4 shrink-0 rounded-lg border border-destructive/40 bg-destructive/5 px-3 py-2 text-sm text-destructive"
      >
        <p class="font-medium">{{ (mineError || pageError)?.hint?.title || '加载失败' }}</p>
        <p class="mt-1">{{ (mineError || pageError)?.message }}</p>
      </div>

      <!--
        列表容器：min-h-0 + flex-1 让它在卡片里占满剩余高度，滚动发生在表格内部、表头 sticky 钉住。
        高度要连传两层，缺一层都不滚：
          ① 包裹 div 给 h-full —— 让下一层有百分比参照；
          ② Table 的 containerClass="h-full" —— 把高度交给它自带的 div.overflow-auto。
        早先只用了 [&>div]:h-full 传一层，结果滚动容器高度仍是 auto（= 内容高度），
        scrollHeight 恒等于 clientHeight，永远滚不动，超出的行被外层 overflow-hidden 直接裁掉。
      -->
      <div class="min-h-0 flex-1 overflow-hidden px-6 pb-4 pt-2">
        <div v-if="items.length" class="h-full">
          <Table container-class="h-full">
            <TableHeader class="sticky top-0 z-10 bg-card">
              <TableRow>
                <TableHead class="w-44">编码</TableHead>
                <TableHead>名称</TableHead>
                <TableHead class="w-32">投影</TableHead>
                <TableHead class="w-20">EPSG</TableHead>
                <TableHead class="w-16">版本</TableHead>
                <TableHead class="w-24">生效</TableHead>
                <TableHead class="w-32 text-right">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="c in items" :key="c.id">
                <TableCell><span class="font-mono text-xs">{{ c.code }}</span></TableCell>
                <TableCell class="max-w-[20rem]">
                  <p class="truncate text-sm">{{ c.name }}</p>
                  <p class="truncate text-xs text-muted-foreground">{{ crsSummary(c) }}</p>
                </TableCell>
                <TableCell>
                  <span class="text-xs text-muted-foreground">
                    {{ c.zoneWidth ? `${c.zoneWidth}° 带` : '—' }}
                  </span>
                </TableCell>
                <TableCell class="tabular-nums text-xs">{{ c.epsg || '手工' }}</TableCell>
                <TableCell class="tabular-nums text-xs">v{{ c.version }}</TableCell>
                <TableCell>
                  <Badge v-if="c.isCurrent" variant="outline" class="border-emerald-500/40 text-emerald-600">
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
                    title="新建版本（不改旧版）"
                    @click="newVersion(c)"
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
          title="还没有坐标系"
          description="坐标系是坐标转换的唯一依据，请先新建一个（可从 CGCS2000 3 度带模板改）。"
        />
      </div>
    </PageSection>

    <!-- 已知点校验 -->
    <PageSection
      title="已知点残差校验"
      description="启用坐标系前用实测已知点验一遍：n ≥ 5、单点 ≤ 0.05 m、中误差 ≤ 0.03 m，三条同时满足才算通过。"
      class="flex min-h-0 flex-[2] flex-col overflow-hidden"
    >
      <template #icon>
        <Ruler class="h-5 w-5 text-primary" />
      </template>

      <div class="min-h-0 flex-1 overflow-auto">
        <div class="grid gap-4 lg:grid-cols-2">
        <div class="space-y-3">
          <label class="block text-sm">
            <span class="text-muted-foreground">校验对象</span>
            <select
              v-model.number="checkCrsId"
              class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm"
            >
              <option v-for="c in items" :key="c.id" :value="c.id">
                {{ c.name }}（{{ c.code }} · v{{ c.version }}）
              </option>
            </select>
          </label>
          <p v-if="checkCrs" class="text-xs text-muted-foreground">
            当前校验对象：{{ crsSummary(checkCrs) }}
          </p>
          <label class="block text-sm">
            <span class="text-muted-foreground">
              已知点（每行 5 列：点名, 源E, 源N, 目标E, 目标N；支持从 Excel 直接粘贴）
            </span>
            <Textarea
              v-model="pointText"
              class="mt-1 font-mono text-xs"
              :rows="8"
              placeholder="G01, 412345.120, 3123456.780, 412345.090, 3123456.750"
            />
          </label>
          <div class="flex flex-wrap items-center gap-2">
            <Button size="sm" :disabled="checking || !checkCrsId" @click="runCheck">
              <BadgeCheck class="h-3.5 w-3.5" />
              {{ checking ? '校验中…' : '校验残差' }}
            </Button>
            <span class="text-xs text-muted-foreground">
              已识别 {{ parsed.points.length }} 个点{{ parsed.errors.length ? `，${parsed.errors.length} 行有误` : '' }}
            </span>
          </div>
          <ul v-if="parsed.errors.length" class="space-y-0.5 text-xs text-destructive">
            <li v-for="e in parsed.errors.slice(0, 5)" :key="e.line">第 {{ e.line }} 行：{{ e.message }}</li>
          </ul>
        </div>

        <div class="space-y-2">
          <div
            v-if="checkError"
            class="rounded-lg border border-destructive/40 bg-destructive/5 px-3 py-2 text-sm text-destructive"
          >
            <p class="flex items-center gap-1.5 font-medium">
              <TriangleAlert class="h-4 w-4" />
              {{ checkError.hint?.title || '校验失败' }}
            </p>
            <p class="mt-1">{{ checkError.message }}</p>
            <p v-if="checkError.hint?.hint" class="mt-1 text-xs">{{ checkError.hint.hint }}</p>
          </div>

          <template v-if="checkResult">
            <div
              class="flex flex-wrap items-center gap-2 rounded-lg border px-3 py-2 text-sm"
              :class="
                checkResult.passed
                  ? 'border-emerald-500/40 bg-emerald-500/10 text-emerald-700'
                  : 'border-destructive/40 bg-destructive/5 text-destructive'
              "
            >
              <CircleSlash v-if="!checkResult.passed" class="h-4 w-4" />
              <BadgeCheck v-else class="h-4 w-4" />
              <span class="font-medium">{{ checkResult.passed ? '校验通过' : '校验不通过' }}</span>
              <span class="text-xs">
                最大点位 {{ checkResult.maxPlanResidual }} m · 中误差 {{ checkResult.rms }} m · 最差点
                {{ checkResult.worstPoint || '—' }}
              </span>
            </div>
            <ul v-if="checkResult.reasons.length" class="space-y-0.5 text-xs text-destructive">
              <li v-for="r in checkResult.reasons" :key="r">· {{ r }}</li>
            </ul>
            <div class="max-h-64 overflow-auto rounded-lg border border-border">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead class="w-20">点号</TableHead>
                    <TableHead class="w-24">ΔE (m)</TableHead>
                    <TableHead class="w-24">ΔN (m)</TableHead>
                    <TableHead class="w-24">点位 (m)</TableHead>
                    <TableHead>结论</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  <TableRow v-for="p in checkResult.points" :key="p.name">
                    <TableCell class="font-mono text-xs">{{ p.name }}</TableCell>
                    <TableCell class="tabular-nums text-xs">{{ p.dE }}</TableCell>
                    <TableCell class="tabular-nums text-xs">{{ p.dN }}</TableCell>
                    <TableCell class="tabular-nums text-xs">{{ p.d }}</TableCell>
                    <TableCell class="text-xs">
                      <span :class="p.passed ? 'text-emerald-600' : 'text-destructive'">
                        {{ p.passed ? '通过' : p.reason || '超限' }}
                      </span>
                    </TableCell>
                  </TableRow>
                </TableBody>
              </Table>
            </div>
          </template>
          <EmptyState
            v-else-if="!checkError"
            title="还没有校验结果"
            description="粘贴至少 5 个已知点后点「校验残差」。结果只用于评审，不会改动坐标系本身。"
          />
          </div>
        </div>
      </div>
    </PageSection>

    <!-- 新建 -->
    <DialogRoot v-model:open="createOpen">
      <DialogContent class="max-w-lg">
        <DialogTitle>新建坐标系</DialogTitle>
        <DialogDescription>
          编码必须唯一；想改已有坐标系请用列表里的「升版」。假东通常 500000，为 0 会被拒绝。
        </DialogDescription>
        <div class="mt-4 grid gap-3 sm:grid-cols-2">
          <label class="block text-sm">
            <span class="text-muted-foreground">编码 *</span>
            <Input v-model="form.code" class="mt-1" placeholder="CGCS2000-3-34" maxlength="32" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">名称 *</span>
            <Input v-model="form.name" class="mt-1" placeholder="CGCS2000 3度带 第34带" maxlength="64" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">EPSG</span>
            <Input v-model.number="form.epsg" type="number" class="mt-1" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">假东</span>
            <Input v-model.number="form.falseEasting" type="number" class="mt-1" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">带号</span>
            <Input v-model.number="form.zoneNo" type="number" class="mt-1" :min="1" :max="60" />
          </label>
          <label class="block text-sm">
            <span class="text-muted-foreground">带宽</span>
            <select
              v-model.number="form.zoneWidth"
              class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm"
            >
              <option :value="3">3 度带</option>
              <option :value="6">6 度带</option>
            </select>
          </label>
          <label class="flex items-center gap-2 text-sm sm:col-span-2">
            <input v-model="form.yContainsZone" type="checkbox" class="h-4 w-4" />
            <span class="text-muted-foreground">Y 值里已含带号（7 位）</span>
          </label>
          <label class="block text-sm sm:col-span-2">
            <span class="text-muted-foreground">proj 参数 *</span>
            <Textarea v-model="form.projString" class="mt-1 font-mono text-xs" :rows="3" />
          </label>
          <label class="block text-sm sm:col-span-2">
            <span class="text-muted-foreground">towgs84（可选，一期只支持平面四参数：dz/rx/ry 必须为 0）</span>
            <Input v-model="form.towgs84" class="mt-1 font-mono text-xs" placeholder="0,0,0,0,0,0,0" />
          </label>
          <label class="flex items-center gap-2 text-sm sm:col-span-2">
            <input v-model="form.activate" type="checkbox" class="h-4 w-4" />
            <span class="text-muted-foreground">创建后立即启用为矿山当前坐标系</span>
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

    <p class="shrink-0 text-xs text-muted-foreground">
      需要先建高程基准？<button class="underline" @click="jumpTo('settings-datum')">去高程基准</button>
    </p>
  </div>
</template>
