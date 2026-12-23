import { createRouter, createWebHashHistory, type RouteRecordRaw } from 'vue-router'
import MainLayout from '../layouts/MainLayout.vue'
import SkeletonPage from '../pages/SkeletonPage.vue'
import ErrorPage from '../pages/ErrorPage.vue'
import { toRouteRecords } from './routes'
import { implementedPages } from './implemented'
import { hasPermission, isLoggedIn, restoreSession } from '../stores/session'

const APP_NAME = '地质工程管理系统'

/**
 * 路由装配（M0-d）。
 *
 * 49 条主路由由 router/routes.ts 单一数据源生成（对应设计 3.1.1），
 * 这里只补充三件它不该管的事：真实页面映射、403/404 兜底、全局守卫。
 *
 * 真实页面映射搬到 ./implemented.ts：那份清单需要被单测盯住
 * （"菜单挂的是功能页还是骨架页"曾经出过事故），写在内部字面量里没法断言。
 *
 * 采用 hash 模式：单文件静态托管（Go 直供 / 本地 file）无需服务端重写。
 */
const auxRoutes: RouteRecordRaw[] = [
  {
    // 设计 3.1：PG-80 是 /settings/* 的页签容器与兜底重定向。
    // 落到哪个页签取决于这个人能看什么：管理员看账号，矿长看审计，
    // 其余能进设置的看参数。写死跳 users 会让矿长一进设置就撞 403。
    path: 'settings',
    name: 'settings-home',
    redirect: () => {
      if (hasPermission('platform:user:read')) return '/settings/users'
      if (hasPermission('platform:audit:read')) return '/settings/audit'
      return '/settings/params'
    },
  },
  {
    path: '403',
    name: 'forbidden',
    component: ErrorPage,
    props: {
      code: '403',
      title: '没有访问权限',
      description: '当前账号无权访问该页面，请联系系统管理员开通权限。',
    },
    meta: { title: '403', auxiliary: true },
  },
  {
    path: ':pathMatch(.*)*',
    name: 'not-found',
    component: ErrorPage,
    props: {
      code: '404',
      title: '页面不存在',
      description: '访问的页面不存在或已被移除，请检查地址是否正确。',
    },
    meta: { title: '404', auxiliary: true },
  },
]

const records = toRouteRecords({
  layout: MainLayout,
  loginComponent: () => import('../pages/LoginPage.vue'),
  skeletonComponent: SkeletonPage,
  // 已接入真实页面的路由；未列出的回落到 SkeletonPage（占位版式，不是功能页）
  implemented: implementedPages,
})

// 403/404 挂在布局下（保留侧边导航，用户能自己走出去）
for (const rec of records) {
  if (rec.path === '/' && rec.children) {
    rec.children.push(...auxRoutes)
  }
}

const router = createRouter({
  history: createWebHashHistory(),
  routes: records,
})

/**
 * 全局守卫三步（设计 3.1.2）：
 *   ① 恢复会话（只在首次导航时跑，之后 ready=true 直接跳过）
 *   ② 登录态：未登录去登录页；已登录访问登录页回工作台
 *   ③ 权限码：无权限去 403（不跳登录页，避免用户以为掉线）
 */
router.beforeEach(async (to) => {
  await restoreSession()

  if (!to.meta.public && !isLoggedIn.value) {
    return { name: 'login', query: { redirect: to.fullPath } }
  }
  if (to.name === 'login' && isLoggedIn.value) {
    return { name: 'workbench' }
  }
  if (to.meta.permission && !hasPermission(to.meta.permission)) {
    return { name: 'forbidden' }
  }
  return true
})

// 标题：页名 · 平台名（登录页只显示平台名，避免「登录 · 综合管控平台」之外的多余文案）
router.afterEach((to) => {
  document.title = to.meta.title && to.meta.title !== '登录' ? `${to.meta.title} · ${APP_NAME}` : APP_NAME
})

export default router
