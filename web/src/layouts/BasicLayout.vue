<script setup lang="ts">
import type { Component } from 'vue'
import { computed, onUnmounted, ref, useSlots, watch } from 'vue'
import { useRoute } from 'vue-router'
import { ChevronDown, ChevronRight, PanelLeft, PanelLeftClose, PanelLeftOpen } from 'lucide-vue-next'
import { cn } from '@mo/components/lib/utils'

/**
 * 基础布局（参考后台管理范式）：
 * - 桌面端（≥1024px）：顶部通栏顶栏（Logo 区 + 面包屑 + 右侧 header-actions 插槽，同一行同一浅色底），
 *   左侧固定侧栏从顶栏下方开始（Logo 下方是菜单折叠按钮，可折叠为图标条）
 * - 移动端（<1024px）：侧栏变抽屉（遮罩点击关闭），内容区顶部显示移动端顶栏
 * - 侧栏结构：Logo（仅移动端抽屉内）/ 折叠按钮 / 公司信息卡（插槽）/ 分组菜单 / 底部操作区（插槽，按需渲染）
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
  /** 分组（目录）图标：由应用层菜单配置传入，仅分组标题显示 */
  icon?: Component
  items: MenuItem[]
}

const props = defineProps<{
  menuGroups: MenuGroup[]
}>()

const route = useRoute()
const collapsed = ref(false)
const slots = useSlots()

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

// ===== 头部栏面包屑 =====
/**
 * 从菜单数据推导当前页面位置（分组 → 标题），不引入新的数据源。
 * 找不到激活菜单项（如门户页路径不在菜单里）时回退显示平台名。
 */
const crumb = computed(() => {
  for (const g of props.menuGroups) {
    const m = g.items.find((m) => isActive(m.path))
    if (m) return { group: g.label, title: m.title }
  }
  return null
})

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
    'fixed inset-y-0 left-0 z-40 flex w-60 flex-col border-r border-border bg-[#ECF1F3] transition-all dark:bg-card',
    // 桌面端从整行顶栏下方开始，避免盖住通栏头部
    'lg:top-[51px] lg:translate-x-0',
    isMobile.value
      ? drawerOpen.value
        ? 'translate-x-0 shadow-xl'
        : '-translate-x-full'
      : collapsed.value
        ? 'lg:w-16'
        : 'lg:w-60',
  ),
)

// 内容区：桌面端 ml-60/ml-16（侧栏宽 + 边距 p-2.5）；移动端 ml-0 顶栏替代。
// flex-col 是「页面撑满」的关键：内容包一层 flex-1，让 h-full 类页面
// （表格/图纸/三维）拿到确定的视口剩余高度参照，不再缩成内容高。
const mainCls = computed(() =>
  cn(
    // lg:h-screen：桌面端锁一屏，让下游 h-full 页面拿到确定高度参照（不再依赖 min-h 的不定高度）；
    // 超高内容自然溢出 main，由文档滚动兜底，长页面行为不变。
    'flex min-h-screen min-w-0 flex-1 flex-col space-y-2.5 p-2.5 pb-0 transition-all lg:h-[calc(100vh-51px)] lg:min-h-0',
    isMobile.value ? 'ml-0 pt-0' : collapsed.value ? 'ml-16' : 'ml-60',
  ),
)
</script>

<template>
  <div class="min-h-screen bg-background text-foreground lg:pt-[51px]">
    <!-- ===== 移动端抽屉遮罩 ===== -->
    <div
      v-if="isMobile && drawerOpen"
      class="fixed inset-0 z-30 bg-black/40"
      aria-hidden="true"
      @click="drawerOpen = false"
    />

    <!-- ===== 桌面端通栏顶栏：Logo 区 + 面包屑 + 右侧操作区连成一行、统一浅色底 ===== -->
    <header
      v-if="!isMobile"
      class="fixed inset-x-0 top-0 z-50 flex h-[51px] items-center bg-white dark:bg-card"
    >
      <!-- Logo 图标 + 系统名称整体居中 -->
      <div
        :class="
          cn(
            'flex h-full shrink-0 items-center justify-center gap-2 overflow-hidden font-semibold transition-all',
            collapsed ? 'w-16 px-2' : 'w-60 px-3',
          )
        "
      >
        <slot name="logo" />
        <span v-if="!collapsed" class="truncate"><slot name="logo-text" /></span>
      </div>
      <!-- 菜单收起/展开按钮：位于头部栏内、Logo 区之后（面包屑左侧） -->
      <button
        type="button"
        class="flex h-8 w-8 shrink-0 items-center justify-center rounded-md text-[#008B94] transition-colors hover:bg-[#D6EDFA] dark:text-cyan-300 dark:hover:bg-muted"
        :aria-label="collapsed ? '展开菜单' : '收起菜单'"
        :title="collapsed ? '展开菜单' : '收起菜单'"
        @click="collapsed = !collapsed"
      >
        <PanelLeftOpen v-if="collapsed" class="h-4.5 w-4.5" />
        <PanelLeftClose v-else class="h-4.5 w-4.5" />
      </button>
      <nav
        class="flex min-w-0 flex-1 items-center gap-1.5 px-2 text-sm text-[#008B94] dark:text-cyan-300"
        aria-label="页面位置"
      >
        <template v-if="crumb">
          <span v-if="crumb.group" class="truncate">{{ crumb.group }}</span>
          <ChevronRight v-if="crumb.group" class="h-3.5 w-3.5 shrink-0 opacity-60" />
          <span class="truncate font-medium">{{ crumb.title }}</span>
        </template>
        <span v-else class="truncate font-semibold"><slot name="logo-text" /></span>
      </nav>
      <div class="flex shrink-0 items-center gap-1.5 pr-2.5">
        <slot name="header-actions" />
      </div>
      <!-- 顶栏底部浅色横线：两端各留一点间隙，不顶满通栏 -->
      <span
        class="pointer-events-none absolute inset-x-2.5 bottom-0 h-px bg-slate-200 dark:bg-border"
        aria-hidden="true"
      />
    </header>

    <!-- ===== 侧边栏 ===== -->
    <aside :class="asideCls">
      <!-- 顶部区域：Logo（仅移动端抽屉内）/ 矿山切换器 -->
      <div class="shrink-0">
        <div class="flex h-14 items-center justify-center gap-2 font-semibold lg:hidden">
          <slot name="logo" />
          <span class="truncate"><slot name="logo-text" /></span>
        </div>
        <div class="px-3 pb-3 pt-3" :class="collapsed && !isMobile ? 'hidden' : ''">
          <slot name="sidebar-top" />
        </div>
      </div>

      <!-- 灰色细横线：分隔顶部矿山切换区与菜单区，两端留空隙 -->
      <div
        v-if="slots['sidebar-top'] && !compactSidebar"
        class="mx-3 h-px shrink-0 bg-slate-400/40 dark:bg-slate-600"
        aria-hidden="true"
      />

      <!-- 分组菜单 -->
      <nav class="slim-scroll flex-1 space-y-4 overflow-y-auto px-3 py-3" aria-label="主导航">
        <div v-for="(group, gi) in menuGroups" :key="group.label ?? gi">
          <button
            v-if="group.label && !compactSidebar"
            type="button"
            class="mb-1.5 flex w-full items-center gap-1 rounded px-2 py-1 text-sm font-semibold tracking-widest text-slate-600 transition-colors hover:text-slate-800 dark:text-slate-300 dark:hover:text-slate-100"
            :aria-expanded="!isGroupCollapsed(group.label)"
            :aria-controls="`menu-group-${gi}`"
            :title="isGroupCollapsed(group.label) ? `展开「${group.label}」` : `收起「${group.label}」`"
            @click="toggleGroup(group.label)"
          >
            <ChevronDown
              class="h-4 w-4 shrink-0 transition-transform duration-200"
              :class="isGroupCollapsed(group.label) ? '-rotate-90' : ''"
            />
            <!-- 目录图标：分组级一个，菜单项不再重复显示 -->
            <component
              :is="group.icon"
              v-if="group.icon"
              class="h-4 w-4 shrink-0 text-slate-600 dark:text-slate-300"
            />
            <span class="truncate">{{ group.label }}</span>
          </button>
          <!-- 侧栏整体收起（图标条）时不显示分组名称，避免被挤成竖排文字 -->
          <div v-show="!isGroupCollapsed(group.label)" :id="`menu-group-${gi}`" class="space-y-0.5">
            <RouterLink
              v-for="m in group.items"
              :key="m.path"
              :to="m.path"
              :title="compactSidebar ? m.title : undefined"
              :class="
                cn(
                  'group relative flex items-center rounded-[2px] text-[12.5px] transition-all active:scale-[0.98]',
                  // 展开态不显示菜单项图标，文字与目录标题文字对齐；折叠态（图标条）居中只显示图标
                  compactSidebar ? 'h-9 justify-center px-2' : 'py-2 pl-10 pr-3',
                  isActive(m.path)
                    ? 'bg-white font-medium text-primary shadow-sm ring-1 ring-slate-900/5 dark:bg-muted dark:ring-white/10'
                    : 'text-slate-600 hover:bg-white/70 hover:text-foreground hover:shadow-sm dark:text-slate-300 dark:hover:bg-muted/60',
                )
              "
              :aria-current="isActive(m.path) ? 'page' : undefined"
            >
              <!-- 选中指示条：左侧 3px 圆角竖条 -->
              <span
                v-if="isActive(m.path)"
                class="absolute left-0 top-1/2 h-7 w-[3px] -translate-y-1/2 rounded-r-full bg-primary"
                aria-hidden="true"
              />
              <component
                :is="m.icon"
                v-if="m.icon && compactSidebar"
                class="h-4 w-4 shrink-0"
                :class="
                  isActive(m.path)
                    ? 'text-primary'
                    : 'text-slate-400 group-hover:text-slate-600 dark:group-hover:text-slate-200'
                "
              />
              <span v-if="!collapsed || isMobile" class="truncate">{{ m.title }}</span>
            </RouterLink>
          </div>
        </div>
      </nav>

      <!-- 底部操作区：仅当应用层注入了内容时才渲染（公司信息等固定在菜单栏底部） -->
      <div
        v-if="slots['sidebar-footer']"
        class="shrink-0"
        :class="collapsed && !isMobile ? 'px-2 pb-2 pt-1' : 'px-3 pb-2.5 pt-1'"
      >
        <slot name="sidebar-footer" :collapsed="collapsed && !isMobile" />
      </div>
    </aside>

    <!-- ===== 内容区：通栏铺满（移动端顶部带导航条） ===== -->
    <main :class="mainCls">
      <!-- 移动端顶栏 -->
      <div
        v-if="isMobile"
        class="sticky top-0 z-20 -mx-2.5 -mt-2.5 mb-5 flex h-14 items-center gap-3 border-b border-border bg-background/95 px-4 backdrop-blur"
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

      <!-- 撑满包裹层：占满头部栏以下剩余视口高度，作为页面根的 h-full 高度参照 -->
      <!-- min-h-0：解除 flex 项的内容最小高度，锁一屏后 h-full 链路才有确定高度 -->
      <div class="flex-1 lg:min-h-0">
        <slot />
      </div>
    </main>
  </div>
</template>

<style scoped>
/* 侧栏菜单滚动条弱化：细滑块 + 透明轨道，Windows 下不再出现粗滚动条抢视线 */
.slim-scroll {
  scrollbar-width: thin;
  scrollbar-color: rgb(148 163 184 / 0.16) transparent;
}
.slim-scroll::-webkit-scrollbar {
  width: 4px;
  height: 4px;
}
.slim-scroll::-webkit-scrollbar-track {
  background: transparent;
}
.slim-scroll::-webkit-scrollbar-thumb {
  border-radius: 999px;
  background: rgb(148 163 184 / 0.16);
}
.slim-scroll::-webkit-scrollbar-thumb:hover {
  background: rgb(100 116 139 / 0.3);
}
</style>
