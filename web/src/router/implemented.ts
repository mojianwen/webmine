import type { RouteRecordRaw } from 'vue-router'

/**
 * 已接入真实页面的路由映射（按 route.name 命中，优先于骨架页）。
 *
 * 为什么单独成文件而不是写在 router/index.ts 里：
 *   ① 它需要一个**可被单测断言的出口**。文档里写「模块完成」不算数，
 *      `m4_accept.mjs` 走 HTTP 直调后端也不算数——只有这里挂了真实组件，
 *      用户在菜单上才点得到功能页。PG-51/53/54/55 曾经就是"后端全通、
 *      前端仍是 SkeletonPage"，所以这个映射必须有测试盯着；
 *   ② 与 routes.ts 的注释一致：业务接入只换组件，path/权限不动。
 *
 * 未列出的路由一律回落到 SkeletonPage（占位版式，不是功能页）。
 */
export const implementedPages: Record<string, RouteRecordRaw['component']> = {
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
  // M2 主线2 批量导入（PG-23 是唯一菜单入口；PG-30/31 已并入本页的数据来源切换，
  // 路由仅保留直达并预选来源，见 routes.ts 里的 hidden 说明）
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
  // M4 表面模型（PG-50~55 全部接入）
  'surface-dtm': () => import('../pages/SurfaceDtmPage.vue'),
  'surface-dtm-new': () => import('../pages/SurfaceDtmWizardPage.vue'),
  'surface-dtm-detail': () => import('../pages/SurfaceDtmDetailPage.vue'),
  'surface-volume': () => import('../pages/SurfaceVolumePage.vue'),
  'surface-volume-layers': () => import('../pages/SurfaceLayerConfigPage.vue'),
  'surface-balance': () => import('../pages/SurfaceBalancePage.vue'),
  // M5 地下测量（PG-60~64 已接入）
  'survey-import': () => import('../pages/SurveyImportPage.vue'),
  'survey-sections': () => import('../pages/SurveySectionsPage.vue'),
  'survey-tunnel': () => import('../pages/SurveyTunnelPage.vue'),
  'survey-junction': () => import('../pages/SurveyJunctionPage.vue'),
  'survey-grade-line': () => import('../pages/SurveyGradeLinePage.vue'),
  // M6 出图（PG-65/66）与报表（PG-70/71）。两条产品线同批交付，域不同：
  // 出图交 CAD（DXF），报表交客户 xlsx 表样回填后的 Excel。
  'drawing-config': () => import('../pages/DrawingConfigPage.vue'),
  'drawing-preview': () => import('../pages/DrawingPreviewPage.vue'),
  'output-templates': () => import('../pages/ReportTemplatePage.vue'),
  'output-reports': () => import('../pages/ReportPreviewPage.vue'),
  // M7 平台（PG-16 用户与角色 / PG-17 审计日志 / PG-80 系统参数）
  'settings-users': () => import('../pages/UserRolePage.vue'),
  'settings-audit': () => import('../pages/AuditLogPage.vue'),
  'settings-params': () => import('../pages/SettingsPage.vue'),
}
