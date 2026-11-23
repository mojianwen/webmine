<script setup lang="ts">
import type { Component } from 'vue'
import { computed, onUnmounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { ChevronDown, PanelLeft, PanelLeftClose, PanelLeftOpen } from 'lucide-vue-next'
import { cn } from '@mo/components/lib/utils'

/**
 * 基础布局（参考后台管理范式）：
 * - 桌面端（≥1024px）：左侧固定侧栏（可折叠），内容区通栏铺满
 * - 移动端（<1024px）：侧栏变抽屉（遮罩点击关闭），内容区顶部显示移动端顶栏
 * - 侧栏结构：Logo / 公司信息卡（插槽）/ 分组菜单 / 底部操作区（插槽）
 */
export interface MenuItem {
  title: string
  path: string
  icon?: Component
  /** 权限码（由应用层过滤后传入，布局层只负责渲染） */
  permission?: string
}

export interface MenuGroup {
  label?: string
  items: MenuItem[]
}

const props = defineProps<{
  menuGroups: MenuGroup[]
}>()

const route = useRoute()
const collapsed = ref(false)

// ===== 响应式：窄屏抽屉模式 =====
const mql = window.matchMedia('(max-width: 1023px)')
const isMobile = ref(mql.matches)
const drawerOpen = ref(false)

function onMqChange(e: MediaQueryListEvent) {
  isMobile.value = e.matches
  if (!e.matches) drawerOpen.value = false
}
mql.addEventListener('change', onMqChange)
onUnmounted(() => mql.removeEventListener('change', onMqChange))

watch(
  () => route.path,
  () => {
    if (isMobile.value) drawerOpen.value = false
  },
)

function isActive(path: string) {
  return route.path === path || (path !== '/' && route.path.startsWith(path))
}

// ===== 分组折叠 =====
/**
 * 记住用户收起了哪些分组。
 *
 * 存 label 不存下标：以后往 routeGroups 里插一个新分组，下标会整体错位、状态静默串位；
 * label 是稳定的业务标识，对不上就自然忽略。
 */
const GROUP_STATE_KEY = 'webmine.menu.collapsedGroups'

function loadCollapsedGroups(): string[] {
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(GROUP_STATE_KEY) ?? '[]')
    if (!Array.isArray(parsed)) return []
    return parsed.filter((x): x is string => typeof x === 'string')
  } catch {
    // 隐私模式 / 存储被禁用 / 存量脏数据：一律当"全部展开"。
    // 不能因为读不了一次 localStorage 就让整个侧边栏打不开。
    return []
  }
}

const collapsedGroups = ref<string[]>(loadCollapsedGroups())

function persistCollapsedGroups() {
  try {
    localStorage.setItem(GROUP_STATE_KEY, JSON.stringify(collapsedGroups.value))
  } catch {
    // 存不下不影响本次会话（内存里已经生效）
  }
}

/** 侧栏整体收起（只剩图标）时不显示分组标题，此时忽略分组折叠：否则用户既看不到菜单项，也找不到展开按钮。 */
const compactSidebar = computed(() => collapsed.value && !isMobile.value)

function isGroupCollapsed(label?: string) {
  if (!label || compactSidebar.value) return false
  return collapsedGroups.value.includes(label)
}

function toggleGroup(label: string) {
  const i = collapsedGroups.value.indexOf(label)
  if (i >= 0) collapsedGroups.value.splice(i, 1)
  else collapsedGroups.value.push(label)
  persistCollapsedGroups()
}

/**
 * 切到某个分组里的页面时自动展开该组。
 * 否则用户点进某个页面、菜单里那一组却还收着，会以为没导航成功。
 */
watch(
  () => route.path,
  () => {
    const owner = props.menuGroups.find((g) => g.items.some((m) => isActive(m.path)))
    if (!owner?.label) return
    const i = collapsedGroups.value.indexOf(owner.label)
    if (i >= 0) {
      collapsedGroups.value.splice(i, 1)
      persistCollapsedGroups()
    }
  },
  { immediate: true },
)

const asideCls = computed(() =>
  cn(
    'fixed inset-y-0 left-0 z-40 flex w-60 flex-col border-r border-border bg-[#E8F6FF] transition-all dark:bg-card',
    'lg:translate-x-0',
    isMobile.value
      ? drawerOpen.value
        ? 'translate-x-0 shadow-xl'
        : '-translate-x-full'
      : collapsed.value
        ? 'lg:w-16'
        : 'lg:w-60',
  ),
)

// 内容区：桌面端 ml-60/ml-16（侧栏宽 + 20px 间距 p-5）；移动端 ml-0 顶栏替代
const mainCls = computed(() =>
  cn(
    'min-h-screen min-w-0 flex-1 space-y-5 p-5 transition-all',
    isMobile.value ? 'ml-0 pt-0' : collapsed.value ? 'ml-16' : 'ml-60',
  ),
)
</script>

<template>
  <div class="min-h-screen bg-background text-foreground">
    <!-- ===== 移动端抽屉遮罩 ===== -->
    <div
      v-if="isMobile && drawerOpen"
      class="fixed inset-0 z-30 bg-black/40"
      aria-hidden="true"
      @click="drawerOpen = false"
    />

    <!-- ===== 侧边栏 ===== -->
    <aside :class="asideCls">
      <!-- 顶部区域：Logo + 公司卡合并，分隔线左右各留 5px -->
      <div class="shrink-0">
        <div class="flex h-14 items-center justify-center gap-2 font-semibold">
          <slot name="logo" />
          <span v-if="!collapsed || isMobile" class="truncate"><slot name="logo-text" /></span>
        </div>
        <div class="px-3 pb-3" :class="collapsed && !isMobile ? 'hidden' : ''">
          <slot name="sidebar-top" />
        </div>
      </div>

      <!-- 分组菜单 -->
      <nav class="flex-1 space-y-4 overflow-y-auto px-3 py-3" aria-label="主导航">
        <div v-for="(group, gi) in menuGroups" :key="group.label ?? gi">
          <button
            v-if="group.label && !compactSidebar"
            type="button"
            class="mb-1 flex w-full items-center gap-1 rounded px-2 py-1 text-xs font-medium text-muted-foreground/70 transition-colors hover:bg-background/70 hover:text-foreground"
            :aria-expanded="!isGroupCollapsed(group.label)"
            :aria-controls="`menu-group-${gi}`"
            :title="isGroupCollapsed(group.label) ? `展开「${group.label}」` : `收起「${group.label}」`"
            @click="toggleGroup(group.label)"
          >
            <ChevronDown
              class="h-3.5 w-3.5 shrink-0 transition-transform duration-200"
              :class="isGroupCollapsed(group.label) ? '-rotate-90' : ''"
            />
            <span class="truncate">{{ group.label }}</span>
            <span class="ml-auto shrink-0 tabular-nums text-[10px] opacity-60">
              {{ group.items.length }}
            </span>
          </button>
          <!-- 侧栏整体收起时没有可点的标题，分组状态一律按展开处理 -->
          <p
            v-else-if="group.label"
            class="mb-1 px-2 text-xs font-medium text-muted-foreground/70"
          >
            {{ group.label }}
          </p>
          <div v-show="!isGroupCollapsed(group.label)" :id="`menu-group-${gi}`" class="space-y-1">
            <RouterLink
              v-for="m in group.items"
              :key="m.path"
              :to="m.path"
              :title="collapsed && !isMobile ? m.title : undefined"
              :class="
                cn(
                  'flex items-center gap-3 rounded-lg px-3 py-2 text-sm transition-all active:scale-[0.98]',
                  isActive(m.path)
                    ? 'bg-white font-medium text-primary shadow-sm dark:bg-muted'
                    : 'text-slate-700 hover:bg-background/70 hover:text-foreground dark:text-slate-300',
                )
              "
              :aria-current="isActive(m.path) ? 'page' : undefined"
            >
              <component :is="m.icon" v-if="m.icon" class="h-4 w-4 shrink-0" />
              <span v-if="!collapsed || isMobile" class="truncate">{{ m.title }}</span>
            </RouterLink>
          </div>
        </div>
      </nav>

      <!-- 底部操作区：分隔线左右各留 5px，应用注入（主题切换 / 用户菜单）与折叠按钮同行 -->
      <div class="shrink-0">
        <div class="mx-[5px] h-px bg-slate-400/70 dark:bg-slate-600" />
        <div
          class="flex items-center px-2 py-3"
          :class="collapsed && !isMobile ? 'flex-col gap-2' : 'justify-between gap-1'"
        >
          <div
            class="flex min-w-0 items-center"
            :class="collapsed && !isMobile ? 'flex-col gap-2' : 'flex-1 gap-1'"
          >
            <slot name="sidebar-footer" :collapsed="collapsed && !isMobile" />
          </div>
          <button
            v-if="!isMobile"
            class="flex h-9 shrink-0 items-center justify-center gap-1 rounded-md px-1.5 text-muted-foreground transition-colors hover:bg-background/70 hover:text-foreground"
            :class="collapsed ? 'w-9' : ''"
            :aria-label="collapsed ? '展开' : '折叠'"
            :title="collapsed ? '展开' : '折叠'"
            @click="collapsed = !collapsed"
          >
            <PanelLeftOpen v-if="collapsed" class="h-4 w-4" />
            <template v-else>
              <PanelLeftClose class="h-4 w-4" />
              <span class="text-xs">折叠</span>
            </template>
          </button>
        </div>
      </div>
    </aside>

    <!-- ===== 内容区：通栏铺满（移动端顶部带导航条） ===== -->
    <main :class="mainCls">
      <!-- 移动端顶栏 -->
      <div
        v-if="isMobile"
        class="sticky top-0 z-20 -mx-5 -mt-5 mb-5 flex h-14 items-center gap-3 border-b border-border bg-background/95 px-4 backdrop-blur"
      >
        <button
          class="flex h-9 w-9 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
          :aria-label="drawerOpen ? '关闭导航' : '打开导航'"
          @click="drawerOpen = !drawerOpen"
        >
          <PanelLeft class="h-5 w-5" />
        </button>
        <span class="truncate font-semibold"><slot name="logo-text" /></span>
      </div>

      <slot />
    </main>
  </div>
</template>
