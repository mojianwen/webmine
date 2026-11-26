<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { DropdownMenuRoot } from 'reka-ui'
import {
  Activity,
  Building2,
  ChevronsUpDown,
  CircleUserRound,
  LogOut,
  Palette,
} from 'lucide-vue-next'
import { BasicLayout } from '@mo/layouts'
import {
  Button,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  toast,
} from '@mo/components'
import { menuGroups, visibleMenuGroups } from '../config/menus'
import { hasPermission, logout, roleLabel, useSession } from '../stores/session'
import { useTheme } from '../stores/theme'
import MineSwitcher from '../components/MineSwitcher.vue'
import NotificationCenter from '../components/NotificationCenter.vue'
import { useMine } from '../composables/useMine'

const router = useRouter()
const session = useSession()
const { isDark, toggle } = useTheme()
const { mineId, ensureMine } = useMine()

/** 按权限过滤菜单：无权限项隐藏，空分组丢弃（权限变化时自动重算） */
const menus = computed(() => visibleMenuGroups(menuGroups, hasPermission))

/**
 * 切换矿山时整棵路由树重建。
 *
 * 挂 key 而不是让每个页面 watch(mineId)：30 多个页面里总有几个忘了写 watch，
 * 那些页面切换后数据不动、按钮照旧，用户会当成"切换没生效"。
 * 重建的代价只是重跑一次 onMounted，换来的是"切了就是切的"。
 */
const mineKey = computed(() => mineId.value ?? 'none')

onMounted(() => {
  // 顶层加载一次授权矿山：切换器要显示名字，各业务页的 ensureMine 也直接命中缓存
  void ensureMine()
})

async function handleLogout() {
  await logout()
  toast({ variant: 'default', title: '已退出登录' })
  router.push({ name: 'login' })
}
</script>

<template>
  <BasicLayout :menu-groups="menus">
    <template #logo>
      <Activity class="h-5 w-5 shrink-0 text-primary" />
    </template>
    <template #logo-text>
      <span class="text-lg text-[#008B94] dark:text-cyan-300">综合管控平台</span>
    </template>

    <!-- 公司信息 + 矿山切换器（与 Logo 同区，白色胶囊与菜单选中态呼应） -->
    <template #sidebar-top>
      <div class="space-y-2">
        <div class="flex items-center gap-3 rounded-lg bg-white p-2 shadow-sm dark:bg-card">
          <div
            class="flex h-9 w-9 shrink-0 items-center justify-center rounded-md bg-primary/10 text-primary"
          >
            <Building2 class="h-4.5 w-4.5" />
          </div>
          <div class="min-w-0">
            <p class="truncate text-sm font-medium">天河道云科技</p>
            <p class="truncate text-xs text-muted-foreground">
              {{ roleLabel }} · 综合管控
            </p>
          </div>
        </div>
        <div class="flex items-center gap-2">
          <div class="min-w-0 flex-1"><MineSwitcher /></div>
          <!-- 通知中心：铃铛与矿山切换器同行。放侧栏而不是右上角，
               是因为这一版布局内容区通栏铺满，没有顶栏可挂。 -->
          <NotificationCenter />
        </div>
      </div>
    </template>

    <RouterView :key="mineKey" />

    <!-- 底部操作区：主题切换 + 用户菜单（折叠时仅显示图标） -->
    <template #sidebar-footer="{ collapsed }">
      <div class="flex items-center gap-2" :class="collapsed ? 'flex-col' : ''">
        <Tooltip>
          <TooltipTrigger as-child>
            <Button
              variant="ghost"
              :size="collapsed ? 'icon' : 'sm'"
              class="shrink-0 gap-1 px-1.5"
              :aria-label="isDark ? '切换到浅色模式' : '切换到深色模式'"
              @click="toggle"
            >
              <Palette class="h-4 w-4 shrink-0" />
              <span v-if="!collapsed" class="text-xs">背景</span>
            </Button>
          </TooltipTrigger>
          <TooltipContent>{{ isDark ? '切换到浅色模式' : '切换到深色模式' }}</TooltipContent>
        </Tooltip>

        <DropdownMenuRoot>
          <DropdownMenuTrigger as-child>
            <Button
              variant="ghost"
              :size="collapsed ? 'icon' : 'sm'"
              class="min-w-0 gap-1 px-1.5"
              :aria-label="`用户菜单：${session.user?.name ?? '未登录'}`"
            >
              <CircleUserRound class="h-4 w-4 shrink-0" />
              <template v-if="!collapsed">
                <span class="flex min-w-0 items-center gap-0.5">
                  <span class="truncate">{{ session.user?.name ?? '未登录' }}</span>
                  <ChevronsUpDown class="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                </span>
              </template>
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" class="w-40">
            <DropdownMenuItem disabled>{{ roleLabel }}</DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem class="text-destructive" @click="handleLogout">
              <LogOut class="h-4 w-4" />
              退出登录
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenuRoot>
      </div>
    </template>
  </BasicLayout>
</template>
