import type { Component } from 'vue'
import {
  Activity,
  Boxes,
  FileStack,
  FolderKanban,
  Home,
  Mountain,
  ServerCog,
  ShieldCheck,
} from 'lucide-vue-next'
import { routeById, routeGroups, type AppRoute } from '@/router/routes'

export interface AppMenuItem {
  title: string
  path: string
  icon: Component
  /** 权限码：不传 = 所有登录用户可见；传了则按会话权限过滤 */
  permission?: string
}

export interface AppMenuGroup {
  label?: string
  /** 分组（目录）图标：只显示在分组标题上，菜单项不重复显示 */
  icon?: Component
  items: AppMenuItem[]
}

/**
 * 分组图标：分组是纯展示概念，路由表里不存图标，故在此按分组名映射。
 * 新增分组时在这里补一行即可（漏了会回退到 Home，不会崩）。
 */
const groupIcons: Record<string, Component> = {
  工作台: Home,
  项目与基础数据: FolderKanban,
  地质数据: Mountain,
  储量估算: Boxes,
  表面模型: Activity,
  井下测量: ServerCog,
  成图出表: FileStack,
  系统管理: ShieldCheck,
}

/**
 * 侧边栏分组菜单。
 *
 * 关键变化（M0-d）：不再手写菜单项，而是从 `@/router/routes` 的 routeGroups 派生。
 * 原来手写的 11 项里有 4 个权限码（monitor:view / project:read / geo:read / res:read）
 * 在后端 237 条权限集里根本不存在，导致这些菜单永远不显示；
 * 且手写菜单与路由表是两套数据，改一边忘一边就会点出 404。
 * 现在同源：路由表增删一条，菜单自动跟随，权限码也天然一致。
 *
 * 路由上标了 `hidden` 的项不进菜单（例如 PG-11 已并入项目列表页的弹窗），
 * 但仍保留可直达路由——隐藏的是入口，不是能力。
 *
 * 另外这里还要挡一类「天生不能当入口」的路由：**路径里带动态段**的详情页
 * （`/geo/holes/:id`）。直接把它们渲染成菜单项，点下去 id 就是字面量 `:id`，
 * 后端按正整数解析必然 400。所以除了 `hidden` 标注，这里再按 path 兜一层，
 * 哪怕以后有人忘了标注，也不会再点出一个必然失败的入口。
 */
const isDynamicPath = (path: string) => path.includes('/:')

export const menuGroups: AppMenuGroup[] = routeGroups.map((group) => ({
  label: group.label,
  icon: groupIcons[group.label],
  items: group.routeIds
    .map((id) => routeById(id))
    .filter((r): r is AppRoute => r !== undefined && !r.hidden && !isDynamicPath(r.path))
    .map((r) => ({
      title: r.title,
      path: r.path,
      icon: groupIcons[group.label] ?? Home,
      permission: r.permission,
    })),
}))

/** 菜单项总数（= 已登记到分组且未隐藏的路由数，供单测对账） */
export const menuItemCount = menuGroups.reduce((n, g) => n + g.items.length, 0)

/** 按权限过滤菜单：无权限项隐藏，空分组丢弃（分组顺序保持配置顺序） */
export function visibleMenuGroups(
  groups: readonly AppMenuGroup[],
  can: (code: string) => boolean,
): AppMenuGroup[] {
  return groups
    .map((group) => ({
      ...group,
      items: group.items.filter((item) => !item.permission || can(item.permission)),
    }))
    .filter((group) => group.items.length > 0)
}
