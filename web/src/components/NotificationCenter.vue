<script setup lang="ts">
/**
 * 通知中心（PG-05 / API-018·019）
 *
 * 设计把它定为"右侧抽屉，由顶栏铃铛触发"，不占路由。
 *
 * 三个口径：
 *   1. **角标数字是"全部未读"**，不是"当前筛选结果里的未读"。点开只显示未读时，
 *      角标若跟着变，用户会以为还有其他地方能看——数据源只有一个，数就该只有一个。
 *   2. **点一条即已读**，并跳转到 linkRoute。不跳转的"已读"等于让用户自己去菜单里找，
 *      那他就不会点，通知也就白发了。
 *   3. **跨矿的通知都要看到**。通知是"我的事"（我的任务跑完了），
 *      按当前矿山过滤会让"在 A 矿干活时收不到 B 矿的任务结果"，而那个任务是他自己提的。
 */
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { AlertTriangle, Bell, CheckCheck, ClipboardCheck, Info, ListChecks } from 'lucide-vue-next'
import { Button, EmptyState, Sheet, toast } from '@mo/components'
import {
  listNotificationsApi,
  markAllNotificationsReadApi,
  markNotificationReadApi,
  type NotifyRow,
} from '../api/ops'
import { hasPermission } from '../stores/session'

const router = useRouter()

const open = ref(false)
const loading = ref(false)
const items = ref<NotifyRow[]>([])
const unread = ref(0)
const total = ref(0)
const unreadOnly = ref(false)

/** 没有通知权限的角色（理论上六个内置角色都有，但自建角色可能没有）不显示铃铛。 */
const allowed = computed(() => hasPermission('platform:notice:read'))

const badge = computed(() => (unread.value > 99 ? '99+' : String(unread.value)))

const catMeta: Record<string, { icon: unknown; label: string; cls: string }> = {
  task: { icon: ListChecks, label: '任务', cls: 'text-sky-600 dark:text-sky-400' },
  approval: { icon: ClipboardCheck, label: '审批', cls: 'text-amber-600 dark:text-amber-400' },
  alert: { icon: AlertTriangle, label: '告警', cls: 'text-rose-600 dark:text-rose-400' },
  system: { icon: Info, label: '系统', cls: 'text-muted-foreground' },
}

function meta(cat: string) {
  return catMeta[cat] ?? catMeta.system
}

async function loadUnread() {
  if (!allowed.value) return
  try {
    const res = await listNotificationsApi({ size: 1 })
    unread.value = res.unreadCount
  } catch {
    // 轮询失败静默：角标不更新比弹一串红条好，下次成功会自己补上。
  }
}

async function load() {
  if (!allowed.value) return
  loading.value = true
  try {
    const res = await listNotificationsApi({ unreadOnly: unreadOnly.value, size: 20 })
    items.value = res.items
    total.value = res.total
    unread.value = res.unreadCount
  } catch (e) {
    items.value = []
    toast({ variant: 'error', title: e instanceof Error ? e.message : '读取通知失败' })
  } finally {
    loading.value = false
  }
}

async function openChanged(v: boolean) {
  if (v) await load()
}

async function onItem(n: NotifyRow) {
  if (!n.isRead) {
    try {
      await markNotificationReadApi(n.id)
      n.isRead = true
      unread.value = Math.max(0, unread.value - 1)
    } catch {
      // 标记失败不挡跳转：用户点这条是为了看内容，不是因为想改已读状态。
    }
  }
  if (n.linkRoute) {
    open.value = false
    void router.push(n.linkRoute)
  }
}

async function readAll() {
  try {
    const res = await markAllNotificationsReadApi()
    await load()
    toast({ title: res.updated > 0 ? `已全部标记为已读（${res.updated} 条）` : '没有未读通知' })
  } catch (e) {
    toast({ variant: 'error', title: e instanceof Error ? e.message : '操作失败' })
  }
}

/** 相对时间：通知的价值在"刚发生"，绝对时间反而要多想一步。 */
function relTime(s: string): string {
  const t = new Date(s).getTime()
  if (Number.isNaN(t)) return ''
  const diff = Date.now() - t
  if (diff < 60_000) return '刚刚'
  if (diff < 3_600_000) return `${Math.floor(diff / 60_000)} 分钟前`
  if (diff < 86_400_000) return `${Math.floor(diff / 3_600_000)} 小时前`
  if (diff < 7 * 86_400_000) return `${Math.floor(diff / 86_400_000)} 天前`
  return new Date(s).toLocaleDateString('zh-CN')
}

let timer: ReturnType<typeof setInterval> | null = null

watch(open, (v) => void openChanged(v))

onMounted(() => {
  void loadUnread()
  // 60 秒轮询未读数：任务跑完到用户看见之间，最长差一分钟可以接受。
  // 再密就是拿请求换新鲜度，而这一页本来就是"想起来才看"。
  timer = setInterval(() => void loadUnread(), 60_000)
})

onUnmounted(() => {
  if (timer) clearInterval(timer)
})
</script>

<template>
  <Sheet
    v-if="allowed"
    v-model:open="open"
    title="通知"
    description="任务结果、审批待办与告警。点一条即标记为已读。"
    side="right"
    class="w-96"
  >
    <template #trigger>
      <button
        type="button"
        class="relative flex h-9 w-9 shrink-0 items-center justify-center rounded-md text-[#008B94] transition-colors hover:bg-[#D6EDFA] hover:text-[#008B94] dark:text-cyan-300 dark:hover:bg-muted"
        :aria-label="unread > 0 ? `通知：${unread} 条未读` : '通知'"
        data-test="notify-bell"
      >
        <Bell class="h-4.5 w-4.5" />
        <span
          v-if="unread > 0"
          class="absolute -top-1 -right-1 flex h-4 min-w-4 items-center justify-center rounded-full bg-destructive px-1 text-[10px] leading-none font-medium text-white"
          data-test="notify-badge"
        >
          {{ badge }}
        </span>
      </button>
    </template>

    <div class="flex items-center justify-between gap-2">
      <label class="flex items-center gap-1 text-xs text-muted-foreground">
        <input v-model="unreadOnly" type="checkbox" class="h-3.5 w-3.5" @change="load" />
        只看未读
      </label>
      <Button
        size="sm"
        variant="ghost"
        :disabled="unread === 0"
        data-test="notify-read-all"
        @click="readAll"
      >
        <CheckCheck class="mr-1 h-3.5 w-3.5" />全部已读
      </Button>
    </div>

    <div class="-mx-2 min-h-0 flex-1 space-y-1 overflow-y-auto px-2">
      <button
        v-for="n in items"
        :key="n.id"
        type="button"
        class="flex w-full items-start gap-2 rounded-lg px-2 py-2 text-left transition hover:bg-muted"
        :class="n.isRead ? 'opacity-60' : ''"
        data-test="notify-item"
        @click="onItem(n)"
      >
        <component :is="meta(n.category).icon" class="mt-0.5 h-4 w-4 shrink-0" :class="meta(n.category).cls" />
        <span class="min-w-0 flex-1">
          <span class="flex items-center gap-1">
            <span class="truncate text-sm font-medium">{{ n.title }}</span>
            <span
              v-if="!n.isRead"
              class="h-1.5 w-1.5 shrink-0 rounded-full bg-destructive"
              aria-label="未读"
            />
          </span>
          <span v-if="n.body" class="mt-0.5 line-clamp-2 block text-xs text-muted-foreground">
            {{ n.body }}
          </span>
          <span class="mt-1 block text-[11px] text-muted-foreground">
            {{ relTime(n.createdAt) }}<template v-if="n.mineName"> · {{ n.mineName }}</template>
          </span>
        </span>
      </button>

      <EmptyState
        v-if="!loading && items.length === 0"
        title="没有通知"
        :description="unreadOnly ? '没有未读通知，取消「只看未读」看看历史。' : '任务完成或审批待办时会出现在这里。'"
      >
        <template #icon><Bell class="h-6 w-6" /></template>
      </EmptyState>
    </div>

    <p v-if="total > items.length" class="text-center text-[11px] text-muted-foreground">
      仅显示最近 {{ items.length }} 条（共 {{ total }} 条）
    </p>
  </Sheet>
</template>
