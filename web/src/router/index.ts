import { createRouter, createWebHashHistory, type RouteRecordRaw } from 'vue-router'
import MainLayout from '../layouts/MainLayout.vue'
import SkeletonPage from '../pages/SkeletonPage.vue'
import ErrorPage from '../pages/ErrorPage.vue'
import { toRouteRecords } from './routes'
import { hasPermission, isLoggedIn, restoreSession } from '../stores/session'

const APP_NAME = '综合管控平台'

/**
 * 路由装配（M0-d）。
 *
 * 49 条主路由由 router/routes.ts 单一数据源生成（对应设计 3.1.1），
 * 这里只补充三件它不该管的事：真实页面映射、403/404 兜底、全局守卫。
 *
 * 采用 hash 模式：单文件静态托管（Go 直供 / 本地 file）无需服务端重写。
 */
const auxRoutes: RouteRecordRaw[] = [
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
  // 已实现的真实页面（M1 六个页面已全部接入）；其余路由先落骨架页，模块接入时逐条替换
  implemented: {
    workbench: () => import('../pages/PortalPage.vue'),
    tasks: () => import('../pages/TaskCenterPage.vue'),
    'project-list': () => import('../pages/ProjectListPage.vue'),
    // PG-11 新建项目向导已并入列表页弹窗：同一组件，靠 route.name 决定是否自动开窗
    'project-new': () => import('../pages/ProjectListPage.vue'),
    'settings-crs': () => import('../pages/CrsPage.vue'),
    'settings-datum': () => import('../pages/VdatumPage.vue'),
    'settings-layers': () => import('../pages/LayerMapPage.vue'),
    'settings-units': () => import('../pages/UnitSchemePage.vue'),
    // M2 主线1 地质数据三个页面（PG-20/21/22）
    'geo-holes': () => import('../pages/GeoHolesPage.vue'),
    'geo-hole-mapping': () => import('../pages/GeoMappingPage.vue'),
    'geo-hole-detail': () => import('../pages/GeoHoleDetailPage.vue'),
    // M2 主线2 批量导入（PG-23/30/31 统一入口）
    'geo-import': () => import('../pages/GeoImportPage.vue'),
    'geo-import-cad': () => import('../pages/GeoImportPage.vue'),
    'geo-import-cass': () => import('../pages/GeoImportPage.vue'),
    // M2 主线3 治理统计（PG-24/25/26/27/28/29）
    'geo-check': () => import('../pages/GeoCheckPage.vue'),
    'geo-topgrade': () => import('../pages/GeoTopgradePage.vue'),
    // PG-26 基本统计与 PG-27 分区统计共用一页，靠 route.name 区分是否显示分区维度
    'geo-stats': () => import('../pages/GeoStatsPage.vue'),
    'geo-stats-zones': () => import('../pages/GeoStatsPage.vue'),
    'geo-composite': () => import('../pages/GeoCompositePage.vue'),
    'geo-quality': () => import('../pages/GeoQualityPage.vue'),
    // PG-32 数据集版本（主线3 统计/质报的版本锚点）
    'geo-versions': () => import('../pages/GeoVersionPage.vue'),
    // M3 主线1 圈矿与储量（PG-40/41/42）
    'reserve-cutoff': () => import('../pages/GeoCutoffPage.vue'),
    'reserve-delineate': () => import('../pages/GeoDelineatePage.vue'),
    'reserve-segments': () => import('../pages/GeoSegmentsPage.vue'),
    // M3 主线2 块段（PG-43/44/45）
    'reserve-blocks-divide': () => import('../pages/ReserveBlocksDividePage.vue'),
    'reserve-blocks-calc': () => import('../pages/ReserveBlocksCalcPage.vue'),
    'reserve-report': () => import('../pages/ReserveReportPage.vue'),
    // M3 主线3 断面法（PG-46/47/48/49）
    'reserve-sections': () => import('../pages/ReserveSectionSeriesPage.vue'),
    'reserve-sections-edit': () => import('../pages/ReserveSectionEditPage.vue'),
    'reserve-sections-calc': () => import('../pages/ReserveSectionCalcPage.vue'),
    'reserve-compare': () => import('../pages/ReserveComparePage.vue'),
    // PG-72 矿体展示（设计表之外追加，展示级只读三维）
    'reserve-orebody': () => import('../pages/ReserveOrebodyPage.vue'),
    // M4 表面模型：PG-50 列表 / PG-52 三维查看器
    'surface-dtm': () => import('../pages/SurfaceDtmPage.vue'),
    'surface-dtm-detail': () => import('../pages/SurfaceDtmDetailPage.vue'),
  },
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
