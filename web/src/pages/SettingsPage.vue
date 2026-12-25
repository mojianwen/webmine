<script setup lang="ts">
/**
 * 系统参数（PG-80 / API-021·022）
 *
 * 设计里 PG-80 是"/settings/* 的页签容器"，本身没有独立路由。
 * 用户与角色（PG-16）、审计日志（PG-17）已经各自成页，剩下"参数"这一块
 * 落到 /settings/params，作为系统管理的第三个入口。
 *
 * 三条口径：
 *   1. **只读项必须看得见**。db.schema_version / app.version 显示出来但灰掉，
 *      并写明为什么不能改——直接隐藏会让人到处找"版本号在哪配"。
 *   2. **数值一律用文本输入框接**（type="text" inputmode="decimal"）。
 *      Vue 的 v-model 遇到 type="number" 会把输入强转成 number，
 *      用户敲一个"-"或"1." 的瞬间值变成 NaN，输入框直接清空——现场只会说"这破系统输入不了负数"。
 *   3. **版本号必须回传界面上的那个**。改成功后用响应里的新版本就地更新，
 *      否则连改两次一定第二次报"已被他人修改"。
 */
import { computed, onMounted, reactive, ref } from 'vue'
import { RefreshCw, Save, Settings2 } from 'lucide-vue-next'
import { Badge, Button, EmptyState, Input, PageSection, Textarea, toast } from '@mo/components'
import { listMinesApi, type MineOption } from '../api/admin'
import { getSettingsApi, updateSettingApi, type SettingRow, type SettingsResult } from '../api/ops'
import { useMine } from '../composables/useMine'
import { presentError, toastText, type PresentedError } from '../lib/apiError'

const { mineId } = useMine()

const loading = ref(false)
const pageError = ref<PresentedError | null>(null)
const data = ref<SettingsResult | null>(null)
const keyword = ref('')
const savingKey = ref('')
/** 矿山级覆盖开关：关掉就只看/只改全局默认值。 */
const useMineScope = ref(true)
const mines = ref<MineOption[]>([])

/** 草稿值（统一用字符串承接输入，保存时按 valueType 转换）。 */
const drafts = reactive<Record<string, string>>({})

const effectiveMineId = computed(() => (useMineScope.value ? (mineId.value ?? undefined) : undefined))

const groups = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  const all = data.value?.groups ?? []
  if (!kw) return all
  return all
    .map((g) => ({
      ...g,
      items: g.items.filter(
        (it) => it.key.toLowerCase().includes(kw) || it.note.toLowerCase().includes(kw),
      ),
    }))
    .filter((g) => g.items.length > 0)
})

const isEmpty = computed(() => !loading.value && groups.value.length === 0)

function toEdit(v: unknown): string {
  if (v === null || v === undefined) return ''
  if (typeof v === 'string') return v
  if (typeof v === 'object') return JSON.stringify(v, null, 2)
  return String(v)
}

function isDirty(it: SettingRow): boolean {
  const d = drafts[it.key]
  if (d === undefined) return false
  return d !== toEdit(it.value)
}

function err(e: unknown, fallback: string) {
  pageError.value = presentError(e, fallback)
  toast({ variant: 'error', title: toastText(pageError.value) })
}

async function load() {
  loading.value = true
  pageError.value = null
  try {
    data.value = await getSettingsApi(effectiveMineId.value)
    for (const g of data.value.groups) {
      for (const it of g.items) drafts[it.key] = toEdit(it.value)
    }
  } catch (e) {
    err(e, '读取系统参数失败')
  } finally {
    loading.value = false
  }
}

function parseValue(it: SettingRow, raw: string): unknown {
  const s = raw
  switch (it.valueType) {
    case 'number': {
      const t = s.trim()
      if (t === '' || Number.isNaN(Number(t))) {
        throw new Error('请输入数字')
      }
      return Number(t)
    }
    case 'boolean':
      return s === 'true'
    case 'string':
      return s
    default: {
      const t = s.trim()
      if (t === '') throw new Error('值不能为空')
      try {
        return JSON.parse(t)
      } catch {
        throw new Error('不是合法的 JSON')
      }
    }
  }
}

async function save(it: SettingRow) {
  savingKey.value = it.key
  pageError.value = null
  let value: unknown
  try {
    value = parseValue(it, drafts[it.key] ?? '')
  } catch (e) {
    savingKey.value = ''
    toast({ variant: 'error', title: `${it.key}：${(e as Error).message}` })
    return
  }
  try {
    // version 用界面上这一行的版本号，不做任何兜底：
    // 兜底成 1 等于关掉乐观锁，两个人同改会静默覆盖。
    const updated = await updateSettingApi(it.key, {
      value,
      version: it.version,
      mineId: effectiveMineId.value,
    })
    // 就地更新版本号与值，避免"连改两次第二次必报冲突"。
    it.version = updated.version
    it.value = updated.value
    it.mineId = updated.mineId
    it.updatedAt = updated.updatedAt
    it.updatedBy = updated.updatedBy
    drafts[it.key] = toEdit(updated.value)
    toast({ title: `已保存 ${it.key}` })
  } catch (e) {
    err(e, `保存 ${it.key} 失败`)
  } finally {
    savingKey.value = ''
  }
}

async function switchScope() {
  await load()
}

onMounted(async () => {
  void load()
  try {
    const res = await listMinesApi()
    mines.value = res.items
  } catch {
    mines.value = []
  }
})
</script>

<template>
  <PageSection title="系统参数" description="阈值、开关与默认值的集中维护入口。" fill>
    <div class="mb-3 flex flex-wrap items-center gap-2">
      <Input
        v-model="keyword"
        class="w-56"
        placeholder="按键名或说明搜索，如 survey."
        data-test="setting-search"
      />
      <label class="flex items-center gap-1 text-sm">
        <input
          v-model="useMineScope"
          type="checkbox"
          class="h-4 w-4"
          data-test="setting-mine-scope"
          @change="switchScope"
        />
        只看当前矿山（否则看全局默认值）
      </label>
      <Button size="sm" variant="outline" :disabled="loading" data-test="setting-reload" @click="load">
        <RefreshCw class="mr-1 h-3.5 w-3.5" />刷新
      </Button>
      <Badge v-if="data?.mineId" variant="secondary">
        矿山级：{{ mines.find((m) => m.id === data?.mineId)?.name ?? data.mineId }}
      </Badge>
      <Badge v-else variant="outline">全局默认</Badge>
    </div>

    <p class="mb-2 text-xs text-muted-foreground">
      修改后立即对后续运算生效；与服务器配置文件同名的项（如 <code>geo.maxDtmPoints</code>）需重启服务。
      带「系统维护」的项不可修改。
    </p>

    <div
      v-if="pageError"
      class="mb-3 rounded-md border border-destructive/40 bg-destructive/5 px-3 py-2 text-sm text-destructive"
      data-test="page-error"
    >
      {{ pageError.hint?.title ?? '操作失败' }}：{{ pageError.message }}
    </div>

    <EmptyState
      v-if="isEmpty"
      title="没有匹配的参数"
      description="换个关键字试试，或取消「只看当前矿山」看全局默认值。"
      data-test="setting-empty"
    >
      <template #icon><Settings2 class="h-6 w-6" /></template>
    </EmptyState>

    <div v-else class="space-y-4">
      <section v-for="g in groups" :key="g.key" class="overflow-hidden rounded-lg border">
        <header class="flex items-center gap-2 border-b bg-muted/40 px-3 py-2">
          <h3 class="text-sm font-medium">{{ g.label }}</h3>
          <span class="text-xs text-muted-foreground">{{ g.items.length }} 项</span>
        </header>
        <div class="divide-y">
          <div
            v-for="it in g.items"
            :key="it.key"
            class="grid items-start gap-2 px-3 py-2.5 lg:grid-cols-12"
            data-test="setting-row"
          >
            <div class="lg:col-span-5">
              <p class="font-mono text-xs break-all">{{ it.key }}</p>
              <p v-if="it.note" class="mt-0.5 text-[11px] text-muted-foreground">{{ it.note }}</p>
            </div>

            <div class="lg:col-span-4">
              <label v-if="it.valueType === 'boolean'" class="flex items-center gap-2 text-sm">
                <input
                  v-model="drafts[it.key]"
                  type="checkbox"
                  class="h-4 w-4"
                  :disabled="!it.editable"
                  :true-value="'true'"
                  :false-value="'false'"
                />
                <span class="text-xs">{{ drafts[it.key] === 'true' ? '启用' : '关闭' }}</span>
              </label>
              <Textarea
                v-else-if="it.valueType === 'json'"
                v-model="drafts[it.key]"
                :rows="2"
                class="font-mono text-xs"
                :disabled="!it.editable"
              />
              <!-- 数值走 text + inputmode：type="number" 会被 Vue 强转 number，
                   用户敲 "-" 或 "1." 的瞬间值变 NaN、输入框清空。 -->
              <Input
                v-else
                v-model="drafts[it.key]"
                type="text"
                :inputmode="it.valueType === 'number' ? 'decimal' : undefined"
                class="font-mono text-xs"
                :disabled="!it.editable"
              />
            </div>

            <div class="flex items-center justify-between gap-2 lg:col-span-3">
              <div class="min-w-0 text-[11px] text-muted-foreground">
                <p>
                  {{ it.valueType }} · v{{ it.version }}
                  <span v-if="it.mineId" class="text-primary">· 矿山级</span>
                </p>
                <p v-if="it.updatedBy" class="truncate">{{ it.updatedBy }}</p>
              </div>
              <Badge v-if="!it.editable" variant="outline" class="shrink-0 text-[10px]">
                系统维护
              </Badge>
              <Button
                v-else
                size="sm"
                variant="outline"
                class="shrink-0"
                :disabled="!isDirty(it) || savingKey === it.key"
                data-test="setting-save"
                @click="save(it)"
              >
                <Save class="mr-1 h-3.5 w-3.5" />保存
              </Button>
            </div>
          </div>
        </div>
      </section>
    </div>
  </PageSection>
</template>
