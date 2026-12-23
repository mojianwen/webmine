<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ListChecks, Settings } from 'lucide-vue-next'
import { Button } from '@mo/components'
import { monitorSummary, myMinesApi, type MonitorSummary } from '../api/system'
import { ApiError } from '../api/request'
import { formatToday, greeting, statText } from '../lib/portal'
import { hasPermission, roleLabel, useSession } from '../stores/session'
import FlowTabs from '../components/FlowTabs.vue'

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
    // items 元素是 id 或 MineOption 对象（两种后端形态都出现过），统一解出 id
    const first = items[0]
    const mineId = typeof first === 'number' ? first : first?.id
    if (!mineId) return
    summary.value = await monitorSummary(mineId)
  } catch (e) {
    statsError.value = e instanceof ApiError ? e.message : '监测数据暂不可用'
  } finally {
    statsLoading.value = false
  }
}

onMounted(loadSummary)
</script>

<template>
  <!-- 单屏工作台：横幅固定高，流程图解占满剩余高度（lg 起锁一屏不滚动） -->
  <div class="flex flex-col gap-2.5 lg:h-full lg:min-h-0">
    <!-- 欢迎横幅：渐变底 + 白字 + 操作按钮 + 指标徽章；
         指标仅宽屏(xl+)显示，窄视口不换行、横幅保持单行高度，给流程图解让出纵向空间 -->
    <div
      class="relative shrink-0 overflow-hidden rounded-xl bg-gradient-to-r from-primary to-emerald-600 p-3 text-white dark:from-cyan-800 dark:to-emerald-700"
    >
      <div class="flex flex-wrap items-center justify-between gap-x-6 gap-y-2">
        <div class="flex flex-wrap items-center gap-x-4 gap-y-1">
          <h1 class="text-lg font-semibold">{{ greetingText }}</h1>
          <p class="text-sm text-white/80">{{ today }} · 祝安全生产</p>
          <div class="flex flex-wrap gap-2">
            <Button
              v-if="canTasks"
              size="sm"
              class="border-0 bg-white/15 text-white hover:bg-white/25"
              @click="router.push('/tasks')"
            >
              <ListChecks class="h-4 w-4" />
              进入任务中心
            </Button>
            <Button
              v-if="canSystem"
              size="sm"
              variant="outline"
              class="border-white/40 bg-transparent text-white hover:bg-white/10 hover:text-white"
              @click="router.push(systemPath)"
            >
              <Settings class="h-4 w-4" />
              系统管理
            </Button>
          </div>
        </div>

        <div class="flex items-center gap-2">
          <span class="rounded-full bg-white/15 px-3 py-1 text-xs backdrop-blur">
            {{ roleLabel }}
          </span>
          <div v-if="canStats" class="hidden gap-2 xl:flex" :aria-busy="statsLoading" :title="statsHint">
            <div class="rounded-lg bg-white/10 px-3 py-1.5 text-center backdrop-blur">
              <p class="text-base font-semibold tabular-nums">{{ onlineText }}</p>
              <p class="text-xs text-white/80">在线监测点</p>
            </div>
            <div class="rounded-lg bg-white/10 px-3 py-1.5 text-center backdrop-blur">
              <p class="text-base font-semibold tabular-nums">{{ warningText }}</p>
              <p class="text-xs text-white/80">待处理预警</p>
            </div>
          </div>
          <p v-if="statsError" class="max-w-[16rem] text-right text-xs text-white/60">
            监测数据暂不可用
          </p>
        </div>
      </div>
    </div>

    <!-- 业务流程图解：占满剩余高度（对应 docs/ 流程图解文档） -->
    <div class="lg:min-h-0 lg:flex-1">
      <FlowTabs />
    </div>
  </div>
</template>
