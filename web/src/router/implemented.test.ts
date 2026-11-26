import { describe, expect, it } from 'vitest'
import { appRoutes } from './routes'
import { implementedPages } from './implemented'

/**
 * 这组断言的由来（2026-11-23）：
 *
 * docs/10~24 曾写着「M4 B 系列全部完成」，`m4_accept.mjs` 27 步也全过——
 * 但那是 HTTP 直调后端。用户在菜单上点 PG-51/53/54/55，看到的仍是
 * SkeletonPage 的「本页为 M0 交付的版式骨架」。也就是说：
 *   **后端通 ≠ 功能可用**。
 * 所以把"哪些路由挂了真实组件"从 router/index.ts 的内联字面量抽成
 * 可断言的 export，并在这里盯死：凡是被标记为已交付的模块，其页面必须
 * 出现在 implementedPages 里，否则单测直接红，而不是等用户点开才发现。
 */
describe('implementedPages（真实页面映射）', () => {
  it('M4 表面模型六个页面全部接入真实组件（不能回落到骨架页）', () => {
    const m4 = appRoutes.filter((r) => r.module === 'M4')
    expect(m4).toHaveLength(6)
    for (const r of m4) {
      expect(implementedPages[r.name], `${r.pg} ${r.title} 未接入真实页面`).toBeTruthy()
      expect(typeof implementedPages[r.name]).toBe('function')
    }
  })

  it('M1~M3 主干页面均已接入（防止重构时被误删）', () => {
    const must = [
      'workbench',
      'tasks',
      'project-list',
      'settings-crs',
      'geo-holes',
      'geo-import',
      'geo-check',
      'geo-quality',
      'reserve-delineate',
      'reserve-blocks-calc',
      'reserve-sections-calc',
      'reserve-compare',
      'reserve-orebody',
    ]
    for (const name of must) {
      expect(implementedPages[name], name).toBeTruthy()
    }
  })

  it('映射里的每个 key 都对应一条真实路由（改名后不留死映射）', () => {
    const names = new Set(appRoutes.map((r) => r.name))
    for (const key of Object.keys(implementedPages)) {
      expect(names.has(key), `implementedPages 里的 ${key} 在路由表中不存在`).toBe(true)
    }
  })

  it('M4 四个曾为空架子的页面都已登记（PG-51/53/54/55 专项回归）', () => {
    for (const name of ['surface-dtm-new', 'surface-volume', 'surface-volume-layers', 'surface-balance']) {
      expect(implementedPages[name], `${name} 仍是空架子`).toBeTruthy()
    }
  })

  it('M5 已交付的页面已登记（PG-60~64）', () => {
    // 已交付：PG-60 测量数据导入、PG-61 巷道断面列表、PG-62 巷道实体生成、
    // PG-63 岔口裁剪算量、PG-64 腰线生成。这条断言的价值在"下一批次完成时忘记登记"——
    // 加了页面却没进 implementedPages，用户点开还是骨架页，而这在类型检查里看不出来。
    expect(implementedPages['survey-import'], 'PG-60 测量数据导入未接入真实页面').toBeTruthy()
    expect(implementedPages['survey-sections'], 'PG-61 巷道断面列表未接入真实页面').toBeTruthy()
    expect(implementedPages['survey-tunnel'], 'PG-62 巷道实体生成未接入真实页面').toBeTruthy()
    expect(implementedPages['survey-junction'], 'PG-63 岔口裁剪算量未接入真实页面').toBeTruthy()
    expect(implementedPages['survey-grade-line'], 'PG-64 腰线生成未接入真实页面').toBeTruthy()
  })

  it('M6 四页已登记（PG-65/66 出图、PG-70/71 报表）', () => {
    expect(implementedPages['drawing-config'], 'PG-65 出图配置未接入真实页面').toBeTruthy()
    expect(implementedPages['drawing-preview'], 'PG-66 图纸预览未接入真实页面').toBeTruthy()
    // M6-2：报表两页。它们与出图同批但不同产品线（xlsx 模板回填 vs DXF 装配），
    // 这条断言防的是"加了页面却忘了登记"——那时候用户点开还是骨架页，
    // 而类型检查、构建都发现不了。
    expect(implementedPages['output-templates'], 'PG-70 报表模板映射未接入真实页面').toBeTruthy()
    expect(implementedPages['output-reports'], 'PG-71 报表预览导出未接入真实页面').toBeTruthy()
  })

  it('M7-1 用户与角色页已登记（PG-16）', () => {
    // PG-16 承载账号、角色权限矩阵、矿山授权三件事。这条断言防的是
    // "接口全通、菜单点开还是骨架页"——M4 那次就是这么漏掉四个页面的。
    expect(implementedPages['settings-users'], 'PG-16 用户与角色未接入真实页面').toBeTruthy()
  })

  it('M7-2 审计与参数页已登记（PG-17、PG-80）', () => {
    expect(implementedPages['settings-audit'], 'PG-17 审计日志未接入真实页面').toBeTruthy()
    expect(implementedPages['settings-params'], 'PG-80 系统参数未接入真实页面').toBeTruthy()
  })

  it('M7 三个页面全部接入：系统管理分组里不该再有骨架页', () => {
    // M7 收口断言：分组里每条都挂真实组件，才允许报"平台模块完成"。
    // 登录页也挂在 M7 模块下（PG-01），它走独立组件、不进 implementedPages，排除掉。
    const m7 = appRoutes.filter((r) => r.module === 'M7' && r.path !== '/login')
    expect(m7.length).toBeGreaterThanOrEqual(3)
    for (const r of m7) {
      expect(implementedPages[r.name], `${r.pg} ${r.title} 未接入真实页面`).toBeTruthy()
    }
  })
})
