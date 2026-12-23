import type { RouteRecordRaw } from 'vue-router'

/**
 * 路由单一数据源（对应设计说明书 3.1.1「路由—页面—模块—权限映射表」49 条，
 * 另加 1 条设计表之外的「矿体展示」PG-72，见数组末尾注释）。
 *
 * 为什么单独成文件而不直接写进 router/index.ts：
 *   ① 侧边栏菜单从这里派生，避免「菜单改了路由没改」的经典漂移；
 *   ② 单测可以逐条与设计清单核对（M0 验收判据③：49 条路由逐条一致）；
 *   ③ 业务模块接入时只需把 component 从 SkeletonPage 换成真实页面，path/权限不动。
 *
 * 字段约定：
 *   id        设计表里的序号（1~49），对账用，不允许重排
 *   pg        页面编号（PG-xx），与设计 3.1 节页面清单一致
 *   skeleton  页面骨架 A 列表 / B 详情 / C 画布工作台 / D 向导表单 / E 报表
 *   permission 进入所需权限码；除登录页外全部必填（三段式 module:resource:action）
 */

export type SkeletonKind = 'A' | 'B' | 'C' | 'D' | 'E'
export type ModuleCode = 'M0' | 'M1' | 'M2' | 'M3' | 'M4' | 'M5' | 'M6' | 'M7'

export interface AppRoute {
  id: number
  pg: string
  path: string
  name: string
  module: ModuleCode
  skeleton: SkeletonKind
  title: string
  /** 登录页为匿名，其余必填 */
  permission?: string
  description: string
  /**
   * 不进侧边栏菜单，但路由仍然注册。
   *
   * 用途只有一个：页面本身被合并成别的页面里的弹窗/步骤（例如 PG-11 新建项目向导
   * 现在是项目列表页里的弹窗），但设计 3.1.1 的 49 条路由清单与旧链接还得继续有效。
   * 这类路由必须能从别的入口被"带状态地"进入，否则就是死链——
   * 所以 routes.test.ts 里对 hidden 路由额外校验：必须有说明、且能被某个页面引用。
   */
  hidden?: boolean
}

/**
 * 权限码偏差说明（两处，已与后端实际权限集核对）：
 *   设计表 #45 写 output:drawing:export、#47 写 output:report:export，
 *   但 0009 种子里的实际码是 output:drawing:run / output:report:run（无 export 这一档）。
 *   守卫必须以服务端下发的权限集为准，否则这两个页面永远 403。
 *   二者语义等价（导出即"运行一次出图/出报表"），故此处映射到实际码，
 *   待设计侧补码后改回即可（对账单测里有映射表，改一处就够）。
 */
export const permissionAliases: Record<string, string> = {
  'output:drawing:export': 'output:drawing:run',
  'output:report:export': 'output:report:run',
}

export function resolvePermission(code?: string): string | undefined {
  if (!code) return undefined
  return permissionAliases[code] ?? code
}

/** 设计表 49 条 + 追加的 PG-72（顺序即设计表顺序，追加项永远在末尾）。 */
export const appRoutes: AppRoute[] = [
  {
    id: 1, pg: 'PG-01', path: '/login', name: 'login', module: 'M7', skeleton: 'D',
    title: '登录', description: '账号密码登录与凭证续期入口。',
  },
  {
    id: 2, pg: 'PG-02', path: '/', name: 'workbench', module: 'M0', skeleton: 'A',
    title: '工作台首页', permission: 'platform:dashboard:read',
    description: '待办、预警、最近工程与平台动态的统一入口。',
  },
  {
    id: 3, pg: 'PG-03', path: '/tasks', name: 'tasks', module: 'M0', skeleton: 'A',
    title: '任务中心', permission: 'platform:task:read',
    description: '异步任务列表、进度追踪与一键重试。',
  },
  {
    id: 4, pg: 'PG-10', path: '/projects', name: 'project-list', module: 'M1', skeleton: 'A',
    title: '项目列表', permission: 'project:project:read',
    description: '项目建档、状态流转与工程参数维护。',
  },
  {
    id: 5, pg: 'PG-11', path: '/projects/new', name: 'project-new', module: 'M1', skeleton: 'D',
    title: '新建项目向导', permission: 'project:project:create',
    description: '分步完成项目建档：基本信息 → 坐标系 → 单位方案。',
    // 已改为项目列表页内的弹窗（见 pages/ProjectWizardDialog.vue），不再占菜单位。
    // 路由保留：① 设计 3.1.1 的 49 条清单不因交互改版而漂移；
    //          ② 老书签/外部链接 /projects/new 仍能直达，进入列表页并自动弹窗。
    hidden: true,
  },
  {
    id: 6, pg: 'PG-12', path: '/settings/crs', name: 'settings-crs', module: 'M1', skeleton: 'A',
    title: '坐标系配置', permission: 'project:crs:read',
    description: '矿山坐标系、投影参数与已知点校核。',
  },
  {
    id: 7, pg: 'PG-13', path: '/settings/datum', name: 'settings-datum', module: 'M1', skeleton: 'A',
    title: '高程基准', permission: 'project:datum:read',
    description: '高程基准、转换方法与拟合参数。',
  },
  {
    id: 8, pg: 'PG-14', path: '/settings/layers', name: 'settings-layers', module: 'M1', skeleton: 'A',
    title: '图层与工程号', permission: 'project:layer:read',
    description: 'CAD 图层映射与工程编号规则。',
  },
  {
    id: 9, pg: 'PG-15', path: '/settings/units', name: 'settings-units', module: 'M1', skeleton: 'D',
    title: '单位制配置', permission: 'project:unit:read',
    description: '品位/矿石量/金属量单位组合与换算系数。',
  },
  {
    id: 10, pg: 'PG-20', path: '/geo/holes', name: 'geo-holes', module: 'M2', skeleton: 'A',
    title: '钻孔库总览', permission: 'geo:hole:read',
    description: '钻孔、测斜、样品与岩性数据的统一检索。',
  },
  {
    id: 11, pg: 'PG-21', path: '/geo/holes/mapping', name: 'geo-hole-mapping', module: 'M2', skeleton: 'D',
    title: '建库与字段映射', permission: 'geo:mapping:update',
    description: '导入模板与字段映射方案的建立与复用。',
    // 2026-11-29 退出菜单：入口收敛到「钻孔库总览」（PG-20）右上角的
    // 「建库与字段映射」按钮，以及 40007 错误提示里的「去补字段映射」跳转。
    // 菜单里再留一条，用户会以为那是另一套独立的建库流程。
    // 路由保留：上面两个入口都是按 name 跳进来的，删掉即断链。
    hidden: true,
  },
  {
    id: 12, pg: 'PG-22', path: '/geo/holes/:id', name: 'geo-hole-detail', module: 'M2', skeleton: 'B',
    title: '单孔详情', permission: 'geo:hole:read',
    description: '单孔柱状图、样品分段与测斜曲线。',
    // 详情页必须带孔 ID 才能进入，入口是钻孔库总览的行点击 / 录入按钮。
    // 不隐藏的话菜单会渲染出一个 path 里带字面量「:id」的入口，点进去 id 就是字符串
    // ':id'，后端按正整数解析直接 400（"路径参数 id 必须是正整数"）。
    hidden: true,
  },
  {
    id: 13, pg: 'PG-23', path: '/geo/import', name: 'geo-import', module: 'M2', skeleton: 'D',
    title: '批量导入', permission: 'geo:import:run',
    description: 'Excel 导入四步向导：上传 → 映射 → 校验 → 入库。',
  },
  {
    id: 14, pg: 'PG-24', path: '/geo/check', name: 'geo-check', module: 'M2', skeleton: 'A',
    title: '数据检查与清理', permission: 'geo:check:run',
    description: '错误级/警告级问题清单与批量修复。',
  },
  {
    id: 15, pg: 'PG-25', path: '/geo/topgrade', name: 'geo-topgrade', module: 'M2', skeleton: 'C',
    title: '特高品位处理', permission: 'geo:topgrade:run',
    description: '特高品位识别、处理方案与影响对比。',
  },
  {
    id: 16, pg: 'PG-26', path: '/geo/stats', name: 'geo-stats', module: 'M2', skeleton: 'B',
    title: '基本统计', permission: 'geo:stat:read',
    description: '品位分布、均值方差与直方图。',
  },
  {
    id: 17, pg: 'PG-27', path: '/geo/stats/zones', name: 'geo-stats-zones', module: 'M2', skeleton: 'B',
    title: '分区统计', permission: 'geo:stat:read',
    description: '按矿体/中段/岩性分区的统计对比。',
  },
  {
    id: 18, pg: 'PG-28', path: '/geo/composite', name: 'geo-composite', module: 'M2', skeleton: 'C',
    title: '组合样品', permission: 'geo:composite:run',
    description: '按孔组合方案生成组合样并对比统计。',
  },
  {
    id: 19, pg: 'PG-29', path: '/geo/quality', name: 'geo-quality', module: 'M2', skeleton: 'E',
    title: '数据质量报告', permission: 'geo:quality:read',
    description: '质量评分、问题分布与报告导出。',
  },
  {
    id: 20, pg: 'PG-30', path: '/geo/import/cad', name: 'geo-import-cad', module: 'M2', skeleton: 'D',
    title: 'CAD 导入', permission: 'geo:import:run',
    description: 'DXF 图层映射、要素预览与入库。',
    // 2026-11-29 退出菜单：能力已并入 PG-23「批量导入」的数据来源切换
    // （Excel / CAD 图纸 / CASS 点位三个按钮，见 GeoImportPage 步骤①）。
    // 路由保留：① 定位到本路径会直接把来源预选成 CAD，老书签不失效；
    //          ② 设计 3.1.1 的 49 条清单与 PG 编号追溯不因菜单归并而断掉。
    hidden: true,
  },
  {
    id: 21, pg: 'PG-31', path: '/geo/import/cass', name: 'geo-import-cass', module: 'M2', skeleton: 'D',
    title: 'CASS 点位导入', permission: 'geo:import:run',
    description: 'CASS 数据字段顺序与编码映射。',
    // 同 PG-30：并入批量导入，仅保留直达（自动预选 CASS 点位）。
    hidden: true,
  },
  {
    id: 22, pg: 'PG-32', path: '/geo/versions', name: 'geo-versions', module: 'M2', skeleton: 'B',
    title: '数据集版本', permission: 'geo:version:read',
    description: '数据集版本链、变更对比与回滚。',
  },
  {
    id: 23, pg: 'PG-40', path: '/reserve/delineate', name: 'reserve-delineate', module: 'M3', skeleton: 'C',
    title: '圈矿工作台', permission: 'res:segment:update',
    description: '按工业指标圈定矿段，支持手工修正。',
  },
  {
    id: 24, pg: 'PG-41', path: '/reserve/cutoff', name: 'reserve-cutoff', module: 'M3', skeleton: 'D',
    title: '工业指标方案', permission: 'res:cutoff:read',
    description: '边界品位、最小可采厚度等指标方案管理。',
  },
  {
    id: 25, pg: 'PG-42', path: '/reserve/segments', name: 'reserve-segments', module: 'M3', skeleton: 'A',
    title: '矿段列表', permission: 'res:segment:read',
    description: '矿段台账、夹石与面积厚度配对检查。',
  },
  {
    id: 26, pg: 'PG-43', path: '/reserve/blocks/divide', name: 'reserve-blocks-divide', module: 'M3', skeleton: 'C',
    title: '块段划分工作台', permission: 'res:block:run',
    description: '自动剖分与覆盖校验，支持手工补块。',
  },
  {
    id: 27, pg: 'PG-44', path: '/reserve/blocks/calc', name: 'reserve-blocks-calc', module: 'M3', skeleton: 'C',
    title: '块段计算', permission: 'res:block:run',
    description: '面积/厚度/体积/吨位/金属量五步计算与自洽校验。',
  },
  {
    id: 28, pg: 'PG-45', path: '/reserve/report', name: 'reserve-report', module: 'M3', skeleton: 'E',
    // 菜单名用「储量成果报告」而不是设计稿的「块段报告」：这个页面从 M3 主线4 起
    // 上半段是成果版本（汇总/提交/审批/发布），下半段才是块段结算表，只叫「块段报告」
    // 会让人找不到成果版本在哪（2026-11-10 老莫实测反馈）。PG 编号仍是 45，没挪页。
    title: '储量成果报告', permission: 'res:report:read',
    description: '成果版本汇总、审批留痕，以及按计算链出块段结算表。',
  },
  {
    id: 29, pg: 'PG-46', path: '/reserve/sections', name: 'reserve-sections', module: 'M3', skeleton: 'B',
    title: '断面系列管理', permission: 'res:section:read',
    description: '断面系列参数、切制方向与间距。',
  },
  {
    id: 30, pg: 'PG-47', path: '/reserve/sections/edit', name: 'reserve-sections-edit', module: 'M3', skeleton: 'C',
    title: '断面编辑', permission: 'res:section:update',
    description: '断面轮廓编辑、闭合与自交检查。',
  },
  {
    id: 31, pg: 'PG-48', path: '/reserve/sections/calc', name: 'reserve-sections-calc', module: 'M3', skeleton: 'C',
    title: '断面法计算', permission: 'res:section:run',
    description: '逐段积分、汇总与两法差异说明。',
  },
  {
    id: 32, pg: 'PG-49', path: '/reserve/compare', name: 'reserve-compare', module: 'M3', skeleton: 'A',
    title: '两法对比', permission: 'res:compare:read',
    description: '块段法与断面法结果对比与偏差归因。',
  },
  {
    id: 33, pg: 'PG-50', path: '/surface/dtm', name: 'surface-dtm', module: 'M4', skeleton: 'A',
    title: 'DTM 列表', permission: 'surface:dtm:read',
    description: '数字地形模型清单、版本与质量指标。',
  },
  {
    id: 34, pg: 'PG-51', path: '/surface/dtm/new', name: 'surface-dtm-new', module: 'M4', skeleton: 'D',
    title: 'DTM 生成向导', permission: 'surface:dtm:run',
    description: '点集选择、构网方法、抽稀与分块参数。',
    // 2026-11-29 退出菜单：入口收敛到「DTM 列表」（PG-50）右上角的「新建 DTM」按钮，
    // 空列表态的引导文案也指向同一处。向导本身仍在，只是不再作为并列菜单项出现。
    hidden: true,
  },
  {
    id: 35, pg: 'PG-52', path: '/surface/dtm/:id', name: 'surface-dtm-detail', module: 'M4', skeleton: 'C',
    title: 'DTM 查看器', permission: 'surface:dtm:read',
    description: '三维地形浏览、剖切与空洞检查。',
    // 同 PG-22：带 :id 的详情页不能当菜单入口。
    hidden: true,
  },
  {
    id: 36, pg: 'PG-53', path: '/surface/volume', name: 'surface-volume', module: 'M4', skeleton: 'C',
    title: '体积计算', permission: 'surface:volume:run',
    description: '两期 DTM 挖填方计算与分段表达式。',
  },
  {
    id: 37, pg: 'PG-54', path: '/surface/volume/layers', name: 'surface-volume-layers', module: 'M4', skeleton: 'D',
    title: '分层报量配置', permission: 'surface:volume:run',
    description: '按中段/分层配置报量口径。',
  },
  {
    id: 38, pg: 'PG-55', path: '/surface/balance', name: 'surface-balance', module: 'M4', skeleton: 'C',
    title: '土方平衡', permission: 'surface:volume:run',
    description: '平衡标高迭代、残差与挖填运距。',
  },
  {
    id: 39, pg: 'PG-60', path: '/survey/import', name: 'survey-import', module: 'M5', skeleton: 'D',
    title: '测量数据导入', permission: 'survey:traverse:update',
    description: '导线/水准观测数据导入与平差参数。',
  },
  {
    id: 40, pg: 'PG-61', path: '/survey/sections', name: 'survey-sections', module: 'M5', skeleton: 'A',
    title: '巷道断面列表', permission: 'survey:section:read',
    description: '巷道断面轮廓、步距与属性台账。',
  },
  {
    id: 41, pg: 'PG-62', path: '/survey/tunnel', name: 'survey-tunnel', module: 'M5', skeleton: 'C',
    title: '巷道实体生成', permission: 'survey:tunnel:run',
    description: '断面沿腰线放样构体与自交检查。',
  },
  {
    id: 42, pg: 'PG-63', path: '/survey/junction', name: 'survey-junction', module: 'M5', skeleton: 'C',
    title: '岔口裁剪算量', permission: 'survey:junction:run',
    description: '交叠巷道布尔裁剪与净体积计量。',
  },
  {
    id: 43, pg: 'PG-64', path: '/survey/grade-line', name: 'survey-grade-line', module: 'M5', skeleton: 'C',
    title: '腰线生成', permission: 'survey:grade:run',
    description: '腰线生成、坡度校验与超限提示。',
  },
  {
    id: 44, pg: 'PG-65', path: '/drawing/config', name: 'drawing-config', module: 'M6', skeleton: 'D',
    title: '出图配置', permission: 'output:drawing:update',
    description: '图框、比例、图层与出图模板配置。',
  },
  {
    id: 45, pg: 'PG-66', path: '/drawing/preview', name: 'drawing-preview', module: 'M6', skeleton: 'C',
    title: '图纸预览', permission: resolvePermission('output:drawing:export'),
    description: '出图前体检、预览与 DXF/PDF 导出。',
  },
  {
    id: 46, pg: 'PG-70', path: '/output/templates', name: 'output-templates', module: 'M6', skeleton: 'D',
    title: '报表模板映射', permission: 'output:report:update',
    description: '模板列与数据字段的映射维护。',
  },
  {
    id: 47, pg: 'PG-71', path: '/output/reports', name: 'output-reports', module: 'M6', skeleton: 'E',
    title: '报表预览导出', permission: resolvePermission('output:report:export'),
    description: '报表预览、水印控制与导出。',
  },
  {
    id: 48, pg: 'PG-16', path: '/settings/users', name: 'settings-users', module: 'M7', skeleton: 'A',
    title: '用户与角色', permission: 'platform:user:read',
    description: '账号、角色与矿山授权关系的维护入口。',
  },
  {
    id: 49, pg: 'PG-17', path: '/settings/audit', name: 'settings-audit', module: 'M7', skeleton: 'A',
    title: '审计日志', permission: 'platform:audit:read',
    description: '登录、导出、变更等关键动作的留痕检索。',
  },
  // ── 设计表之外追加的页面（编号从 50 起、PG 编号取未用号，**不重排既有 1~49**）──
  // 追加而不是插入，是因为既有 id 是对账锚点（routes.test.ts 逐条比对），
  // 重排会让"第 27 条是块段计算"这类约定悄悄失效。
  {
    id: 50, pg: 'PG-72', path: '/reserve/orebody', name: 'reserve-orebody', module: 'M3', skeleton: 'C',
    title: '矿体展示', permission: 'res:block:read',
    description: '矿体按品位着色，与地形、钻孔同场景套合（对外展示用，只读）。',
  },
  {
    // PG-80 在设计里是「/settings/* 的页签容器，本身无独立路由」。
    // 用户与角色、审计日志已各自成页，剩下"参数"这一块没有落脚点，
    // 于是把 PG-80 落成 /settings/params —— 否则参数只能改库，运维永远调不了阈值。
    id: 51, pg: 'PG-80', path: '/settings/params', name: 'settings-params', module: 'M7', skeleton: 'A',
    title: '系统参数', permission: 'platform:setting:read',
    description: '阈值、开关与默认值的集中维护入口（带乐观锁与只读保护）。',
  },
]

/** 侧边栏分组（菜单从路由派生，label 即分组名）。 */
export interface RouteGroup {
  label: string
  module: ModuleCode
  routeIds: number[]
}

export const routeGroups: RouteGroup[] = [
  { label: '工作台', module: 'M0', routeIds: [2, 3] },
  { label: '项目与基础数据', module: 'M1', routeIds: [4, 5, 6, 7, 8, 9] },
  { label: '地质数据', module: 'M2', routeIds: [10, 11, 13, 14, 15, 18, 19, 20, 21, 22, 16, 17, 12] },
  { label: '储量估算', module: 'M3', routeIds: [23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 50] },
  { label: '表面模型', module: 'M4', routeIds: [33, 34, 36, 37, 38, 35] },
  { label: '井下测量', module: 'M5', routeIds: [39, 40, 41, 42, 43] },
  { label: '成图出表', module: 'M6', routeIds: [44, 45, 46, 47] },
  { label: '系统管理', module: 'M7', routeIds: [48, 49, 51] },
]

/** 按 id 取路由。 */
export function routeById(id: number): AppRoute | undefined {
  return appRoutes.find((r) => r.id === id)
}

/**
 * 生成 vue-router 记录。
 * 除登录页与真实页面（工作台）外，其余 47 条统一指向骨架页；业务模块接入时逐条替换 component 即可。
 */
export function toRouteRecords(opts: {
  layout: RouteRecordRaw['component']
  loginComponent: RouteRecordRaw['component']
  skeletonComponent: RouteRecordRaw['component']
  /** 已实现的真实页面（按 name 命中，优先于骨架页） */
  implemented?: Record<string, RouteRecordRaw['component']>
}): RouteRecordRaw[] {
  const children: RouteRecordRaw[] = []
  for (const r of appRoutes) {
    if (r.path === '/login') continue
    const component = opts.implemented?.[r.name] ?? opts.skeletonComponent
    children.push({
      path: r.path === '/' ? '' : r.path.replace(/^\//, ''),
      name: r.name,
      component,
      meta: {
        title: r.title,
        description: r.description,
        permission: r.permission,
        pg: r.pg,
        module: r.module,
        skeleton: r.skeleton,
      },
    })
  }
  // 登录页也在 49 条清单里（PG-01），meta 同样带 pg/skeleton，
  // 否则对账单测与"按页面编号定位"的运维手段都会漏掉它。
  const login = appRoutes.find((r) => r.path === '/login')
  return [
    {
      path: '/login',
      name: 'login',
      component: opts.loginComponent,
      meta: {
        public: true,
        title: login?.title ?? '登录',
        pg: login?.pg,
        module: login?.module,
        skeleton: login?.skeleton,
      },
    },
    {
      path: '/',
      component: opts.layout,
      children,
    },
  ]
}
