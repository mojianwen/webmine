<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import {
  ArrowRight,
  Bell,
  Link2,
  ListChecks,
  Megaphone,
  Settings,
  ShieldCheck,
} from 'lucide-vue-next'
import { Button, PageSection, toast } from '@mo/components'
import { monitorSummary, myMinesApi, type MonitorSummary } from '../api/system'
import { ApiError } from '../api/request'
import { portalEntries, portalNotices, portalShortcuts, type PortalEntry } from '../config/portal'
import { formatToday, greeting, statText } from '../lib/portal'
import { hasPermission, roleLabel, useSession } from '../stores/session'

const router = useRouter()
const session = useSession()

const today = formatToday(new Date())
const greetingText = computed(() => greeting(session.user?.name))

/**
 * 预警指标与工作台同权限（platform:dashboard:read）：
 * 能进这个页面的人必然有该权限，所以指标不会因为权限缺失而变成死块。
 * 早期用的是不存在的 monitor:view，导致指标永远不显示。
 */
const canStats = computed(() => hasPermission('platform:dashboard:read'))
/** 任务中心入口（PG-03） */
const canTasks = computed(() => hasPermission('platform:task:read'))
/** 系统管理入口指向第一个有权限的子页，避免只有审计权限时被带去 403 */
const systemPath = computed(() => {
  if (hasPermission('platform:user:read')) return '/settings/users'
  if (hasPermission('platform:audit:read')) return '/settings/audit'
  return ''
})
const canSystem = computed(() => Boolean(systemPath.value))

/** 入口按权限过滤：无权访问的模块不出现，避免点进去撞 403 */
const entries = computed(() =>
  portalEntries.filter((entry) => !entry.permission || hasPermission(entry.permission)),
)

const summary = ref<MonitorSummary | null>(null)
const statsLoading = ref(false)
const statsError = ref('')

const onlineText = computed(() => statText(summary.value?.online))
const warningText = computed(() => statText(summary.value?.warning))
const statsHint = computed(() => statsError.value || '在线监测点 / 待处理预警（示例接口）')

/**
 * 右上角指标：取当前账号第一个授权矿山，再查监测汇总。
 * 无授权矿山、无权限或接口异常时保持「—」占位，不阻塞门户其余内容。
 */
async function loadSummary() {
  if (!canStats.value) return
  statsLoading.value = true
  statsError.value = ''
  try {
    const { items } = await myMinesApi()
    const mineId = items[0]
    if (!mineId) return
    summary.value = await monitorSummary(mineId)
  } catch (e) {
    statsError.value = e instanceof ApiError ? e.message : '监测数据暂不可用'
  } finally {
    statsLoading.value = false
  }
}

onMounted(loadSummary)

function openEntry(entry: PortalEntry) {
  router.push(entry.path)
}

function openNoticeCenter() {
  toast({
    variant: 'default',
    title: '公告中心建设中',
    description: '公告发布与订阅将在后续里程碑接入',
  })
}

function openShortcut(label: string) {
  toast({
    variant: 'default',
    title: `「${label}」为演示入口`,
    description: '文档中心上线后可直达',
  })
}
</script>

<template>
  <!-- 欢迎横幅：渐变底 + 白字 + 操作按钮 + 指标徽章 -->
  <div
    class="relative overflow-hidden rounded-xl bg-gradient-to-r from-primary to-emerald-600 p-6 text-white dark:from-cyan-800 dark:to-emerald-700"
  >
    <div class="flex flex-wrap items-center justify-between gap-4">
      <div>
        <h1 class="text-xl font-semibold">{{ greetingText }}</h1>
        <p class="mt-1 text-sm text-white/80">{{ today }} · 祝安全生产</p>
        <div class="mt-4 flex flex-wrap gap-2">
          <Button
            v-if="canTasks"
            class="border-0 bg-white/15 text-white hover:bg-white/25"
            @click="router.push('/tasks')"
          >
            <ListChecks class="h-4 w-4" />
            进入任务中心
          </Button>
          <Button
            v-if="canSystem"
            variant="outline"
            class="border-white/40 bg-transparent text-white hover:bg-white/10 hover:text-white"
            @click="router.push(systemPath)"
          >
            <Settings class="h-4 w-4" />
            系统管理
          </Button>
        </div>
      </div>

      <div class="flex flex-col items-start gap-2 sm:items-end">
        <span class="rounded-full bg-white/15 px-3 py-1 text-xs backdrop-blur">
          {{ roleLabel }}
        </span>
        <div v-if="canStats" class="flex gap-2" :aria-busy="statsLoading" :title="statsHint">
          <div class="rounded-lg bg-white/10 px-3 py-2 text-center backdrop-blur">
            <p class="text-lg font-semibold tabular-nums">{{ onlineText }}</p>
            <p class="text-xs text-white/80">在线监测点</p>
          </div>
          <div class="rounded-lg bg-white/10 px-3 py-2 text-center backdrop-blur">
            <p class="text-lg font-semibold tabular-nums">{{ warningText }}</p>
            <p class="text-xs text-white/80">待处理预警</p>
          </div>
        </div>
        <p v-if="statsError" class="max-w-[16rem] text-right text-xs text-white/60">
          监测数据暂不可用
        </p>
      </div>
    </div>
  </div>

  <!-- 应用入口 -->
  <PageSection title="应用入口" description="各业务模块统一入口，点击直达。">
    <template #icon>
      <ShieldCheck class="h-5 w-5 text-primary" />
    </template>

    <div v-if="entries.length" class="grid grid-cols-2 gap-3 sm:grid-cols-4">
      <button
        v-for="app in entries"
        :key="app.path"
        type="button"
        class="group flex flex-col items-start gap-2 rounded-lg border border-border bg-muted/30 p-4 text-left transition-colors hover:border-primary/50 hover:bg-primary/5"
        @click="openEntry(app)"
      >
        <div
          class="flex h-10 w-10 items-center justify-center rounded-lg bg-primary/10 text-primary transition-colors group-hover:bg-primary group-hover:text-primary-foreground"
        >
          <component :is="app.icon" class="h-5 w-5" />
        </div>
        <div>
          <p class="flex items-center gap-1 text-sm font-medium">
            {{ app.title }}
            <ArrowRight class="h-3.5 w-3.5 opacity-0 transition-opacity group-hover:opacity-100" />
          </p>
          <p class="mt-0.5 text-xs text-muted-foreground">{{ app.desc }}</p>
        </div>
      </button>
    </div>
    <p
      v-else
      class="rounded-lg border border-dashed border-border px-4 py-6 text-center text-sm text-muted-foreground"
    >
      暂无可访问的业务模块，请联系管理员开通权限。
    </p>
  </PageSection>

  <!-- 通知公告 -->
  <PageSection title="通知公告">
    <template #icon>
      <Megaphone class="h-5 w-5 text-primary" />
    </template>
    <template #description>
      <span>平台动态与矿山安全提醒。</span>
      <button
        type="button"
        class="mt-2 flex items-center gap-1 text-sm text-foreground transition-colors hover:text-primary"
        @click="openNoticeCenter"
      >
        查看全部
        <Bell class="h-3.5 w-3.5" />
      </button>
    </template>

    <div class="space-y-2">
      <div
        v-for="notice in portalNotices"
        :key="notice.title"
        class="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border px-3 py-2.5 transition-colors hover:bg-muted/40"
      >
        <div class="flex min-w-0 items-center gap-2">
          <span
            class="inline-flex shrink-0 rounded-full border px-2 py-0.5 text-xs"
            :class="
              notice.tag === '公告'
                ? 'border-primary/40 bg-primary/10 text-primary'
                : 'border-emerald-600/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400'
            "
          >
            {{ notice.tag }}
          </span>
          <span class="truncate text-sm">{{ notice.title }}</span>
        </div>
        <span class="shrink-0 text-xs tabular-nums text-muted-foreground">{{ notice.date }}</span>
      </div>
    </div>
  </PageSection>

  <!-- 快捷链接 -->
  <PageSection title="快捷链接" description="常用资料一键直达。">
    <template #icon>
      <Link2 class="h-5 w-5 text-primary" />
    </template>

    <div class="flex flex-wrap gap-2">
      <Button
        v-for="shortcut in portalShortcuts"
        :key="shortcut"
        variant="outline"
        size="sm"
        @click="openShortcut(shortcut)"
      >
        {{ shortcut }}
      </Button>
    </div>
  </PageSection>
</template>
