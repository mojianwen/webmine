import { describe, expect, it } from 'vitest'
import { appRoutes, routeGroups } from '@/router/routes'
import { menuGroups, menuItemCount, visibleMenuGroups } from './menus'

describe('menuGroups（从路由派生）', () => {
  it('分组数量与顺序与 routeGroups 一致', () => {
    expect(menuGroups.map((group) => group.label)).toEqual(routeGroups.map((group) => group.label))
  })

  it('菜单项总数 = 51 条路由 - 登录页 - 7 条隐藏项 = 43', () => {
    // 隐藏项：PG-11 弹窗、PG-21 建库与字段映射（并入总览页按钮）、
    // PG-22/PG-52 带 id 的详情、PG-30/PG-31 导入（并入批量导入）、PG-51 DTM 向导
    const hiddenCount = appRoutes.filter((route) => route.hidden).length
    expect(menuItemCount).toBe(appRoutes.length - 1 - hiddenCount)
    expect(hiddenCount).toBe(7)
    expect(menuItemCount).toBe(43)
  })

  it('2026-11-29 收敛的四个入口不再出现在菜单里（能力仍在，入口在别的页面）', () => {
    const paths = menuGroups.flatMap((group) => group.items).map((item) => item.path)
    for (const removed of [
      '/geo/holes/mapping', // → 钻孔库总览右上角按钮
      '/geo/import/cad', // → 批量导入·数据来源
      '/geo/import/cass', // → 批量导入·数据来源
      '/surface/dtm/new', // → DTM 列表右上角「新建 DTM」
    ]) {
      expect(paths, `${removed} 仍在菜单里`).not.toContain(removed)
    }
  })

  it('隐藏路由不进菜单，但仍在路由清单里（老链接不能失效）', () => {
    const paths = menuGroups.flatMap((group) => group.items).map((item) => item.path)
    expect(paths).not.toContain('/projects/new')
    expect(appRoutes.some((route) => route.name === 'project-new' && route.hidden)).toBe(true)
  })

  it('路径带动态段的路由一律不进菜单（点进去 id 会是字面量 :id）', () => {
    const paths = menuGroups.flatMap((group) => group.items).map((item) => item.path)
    expect(paths).not.toContain('/geo/holes/:id')
    expect(paths.some((path) => path.includes('/:'))).toBe(false)
  })

  it('除登录页与隐藏项外，每条路由都挂了菜单，且 path/权限码与路由完全一致', () => {
    const listed = menuGroups.flatMap((group) => group.items)
    const expected = appRoutes.filter((route) => route.path !== '/login' && !route.hidden)

    expect(listed).toHaveLength(expected.length)
    for (const route of expected) {
      const item = listed.find((entry) => entry.path === route.path)
      expect(item, `路由 ${route.path} 缺少菜单项`).toBeTruthy()
      expect(item?.title).toBe(route.title)
      expect(item?.permission).toBe(route.permission)
    }
  })

  it('不再出现后端不存在的权限码', () => {
    const listed = menuGroups.flatMap((group) => group.items)
    const permissionCodes = listed.map((item) => item.permission).filter(Boolean)
    // 历史漂移：这 4 个码在 0009 种子里不存在，曾导致对应菜单永远不显示
    for (const dead of ['monitor:view', 'project:read', 'geo:read', 'res:read']) {
      expect(permissionCodes).not.toContain(dead)
    }
  })
})

describe('visibleMenuGroups', () => {
  it('只保留有权限的菜单项，且不改变分组顺序', () => {
    const groups = visibleMenuGroups(menuGroups, (code) => code === 'platform:task:read')

    expect(groups).toHaveLength(1)
    expect(groups[0].label).toBe('工作台')
    expect(groups[0].items.map((item) => item.title)).toEqual(['任务中心'])
  })

  it('有全部权限时保留全部 43 项', () => {
    const groups = visibleMenuGroups(menuGroups, () => true)
    expect(groups.flatMap((group) => group.items)).toHaveLength(43)
  })

  it('一项都不可见时整组丢弃（现在没有无权限码的菜单项）', () => {
    expect(visibleMenuGroups(menuGroups, () => false)).toEqual([])
  })
})
