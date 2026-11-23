import type { Component } from 'vue'
import { Boxes, FileStack, FolderKanban, ListChecks, Mountain, Settings } from 'lucide-vue-next'
import { routeById } from '@/router/routes'

export interface PortalEntry {
  title: string
  desc: string
  icon: Component
  path: string
  /** 权限码：无权限的入口不渲染 */
  permission?: string
}

/**
 * 应用入口（门户首屏直达卡片）。
 *
 * M0-d 起改为从路由表按 id 取，不再手写 path 与权限码：
 *   原来手写的 /monitor、/system/users、/reserve 三个 path 在 49 条路由里都不存在，
 *   点进去必然 404（/reserve 已被 /reserve/delineate 等子页取代，/system/* 改成了 /settings/*）。
 *   现在 path 与 permission 都来自 router/routes.ts，路由改了入口自动跟随。
 *
 * routeId 选取原则：每个里程碑挑一个"最常进的入口"，不追求覆盖全部 49 条（那是侧边栏的事）。
 */
const entrySpecs: { routeId: number; desc: string; icon: Component }[] = [
  { routeId: 3, desc: '异步任务 · 进度 · 重试', icon: ListChecks },
  { routeId: 4, desc: '项目 · 坐标系 · 权限', icon: FolderKanban },
  { routeId: 10, desc: '钻孔 · 样品 · 岩性', icon: Mountain },
  { routeId: 23, desc: '圈矿 · 块段 · 储量', icon: Boxes },
  { routeId: 45, desc: '出图 · 预览 · 导出', icon: FileStack },
  { routeId: 48, desc: '账号 · 角色 · 授权', icon: Settings },
]

export const portalEntries: PortalEntry[] = entrySpecs.flatMap((spec) => {
  const route = routeById(spec.routeId)
  if (!route) return []
  return [
    {
      title: route.title,
      desc: spec.desc,
      icon: spec.icon,
      path: route.path,
      permission: route.permission,
    },
  ]
})

export interface PortalNotice {
  tag: '公告' | '更新'
  title: string
  date: string
}

/** 通知公告：一期为静态播报，接入公告中心后由接口替换 */
export const portalNotices: PortalNotice[] = [
  {
    tag: '公告',
    title: '平台 v0.1 基础框架上线：导航 / 门户 / 登录全面就绪',
    date: '2026-11-08',
  },
  {
    tag: '更新',
    title: '文件存储链路贯通：分片上传、秒传去重与签名下载已生效',
    date: '2026-11-08',
  },
  {
    tag: '公告',
    title: '数据库迁移与种子脚本已就绪，请按手册初始化本地库',
    date: '2026-11-06',
  },
]

/** 快捷链接：常用资料入口（文档中心上线前先给占位反馈） */
export const portalShortcuts = ['系统概要设计', '接口约定', '数据库字典', '运维手册'] as const
