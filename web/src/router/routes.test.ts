import { existsSync, readFileSync, readdirSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { appRoutes, permissionAliases, resolvePermission, routeById, routeGroups } from './routes'

/**
 * 51 条路由对账单测（M0 验收判据③；设计 49 条 + 追加 PG-72、PG-80）。
 *
 * 两件事必须同时成立，否则判据不过：
 *   ① 条数、编号、path、name 与设计 3.1.1 逐条一致（这里用"结构性断言"锁死，
 *      设计表变更时先改 routes.ts 再改这里的期望值，形成强制复核）；
 *   ② 每条路由的权限码在后端权限集里真实存在。
 *
 * ② 的校验方式：从迁移里抽出「基码（module:resource）+ 动作」两侧集合，
 * 再校验每条路由的权限码三段式能被拆成「已知基码 + 已知动作」。
 * 这样不必模拟种子的角色×能力包矩阵，却足够挡住历史上真实发生过的两类错误：
 *   - 基码根本不存在：monitor:view（无 monitor 资源）、project:read（少一段）
 *   - 动作不存在：platform:role:write（种子只有 read/create/update/delete/run，没有 write）
 *
 * 为什么读两个迁移文件而不是只读 0009：权限码是按批补的（0028 补了
 * platform:notice:read 与 platform:dict:read），只看种子文件会让"后补的码"
 * 处于无覆盖状态——而那两个码恰好对应通知与字典两个页面。
 */
const seed = ['0009_seed.up.sql', '0028_platform_ops.up.sql']
  .map((name) => {
    // vitest 的 root 是 web/，单测也可能从仓库根被调用，两个候选路径都试一遍。
    // 不能用 import.meta.url：jsdom 环境里它是 http://localhost 而不是 file://。
    const candidates = [
      resolve(process.cwd(), '..', 'migrations', name),
      resolve(process.cwd(), 'migrations', name),
    ]
    const found = candidates.find((p) => existsSync(p))
    if (!found) {
      throw new Error(`找不到 ${name}（cwd=${process.cwd()}，试过 ${candidates.join(' | ')}）`)
    }
    return readFileSync(found, 'utf8')
  })
  .join('\n')

/** 种子中出现过的全部基码（module:resource） */
const seedResources = new Set<string>()
/** 种子中出现过的全部动作 */
const seedActions = new Set<string>()

// ① 三段式权限码：给出基码，同时给出 read/create/update/delete/approve/export 这些动作
for (const match of seed.matchAll(/'([a-z]+:[a-z]+):([a-z]+)'/g)) {
  seedResources.add(match[1])
  seedActions.add(match[2])
}

// ② 档位→动作展开表：('C','run') 这种形式只在这里出现，
//    run 不会出现在任何三段式码里（基码全部以 :read 结尾），必须单独抓，否则误判 run 不存在。
for (const match of seed.matchAll(/\('[CRA]',\s*'([a-z]+)'\)/g)) {
  seedActions.add(match[1])
}

function parsePermission(code: string): { resource: string; action: string } | null {
  const parts = code.split(':')
  if (parts.length !== 3) return null
  return { resource: `${parts[0]}:${parts[1]}`, action: parts[2] }
}

describe('路由清单（设计 3.1.1）', () => {
  it('恰好 51 条（设计 49 + 追加 PG-72、PG-80），id 从 1 连续到 51', () => {
    expect(appRoutes).toHaveLength(51)
    expect(appRoutes.map((r) => r.id)).toEqual(Array.from({ length: 51 }, (_, i) => i + 1))
  })

  it('path / name / pg 全局唯一', () => {
    const paths = appRoutes.map((r) => r.path)
    const names = appRoutes.map((r) => r.name)
    const pgs = appRoutes.map((r) => r.pg)
    expect(new Set(paths).size).toBe(51)
    expect(new Set(names).size).toBe(51)
    expect(new Set(pgs).size).toBe(51)
  })

  it('页面编号与骨架类型合法', () => {
    for (const route of appRoutes) {
      expect(route.pg, route.path).toMatch(/^PG-\d{2}$/)
      expect(['A', 'B', 'C', 'D', 'E'], route.path).toContain(route.skeleton)
      expect(route.description.length, route.path).toBeGreaterThan(0)
    }
  })

  it('只有登录页无权限码，其余 50 条全部必填', () => {
    const noPerm = appRoutes.filter((r) => !r.permission)
    expect(noPerm.map((r) => r.path)).toEqual(['/login'])
  })
})

describe('权限码与后端权限集一致', () => {
  it('种子解析到了预期的基码与动作集合', () => {
    // 47 个基码：A7 + B11 + C8 + D3 + E6 + F3 + P9
    // （P 从 7 到 9 是 0028 补的 platform:notice:read / platform:dict:read）
    expect(seedResources.size).toBe(47)
    // 档位展开贡献 5 个（read/create/update/delete/run），
    // 三段式码额外补上 approve（储量审批）与 export（储量导出）
    expect([...seedActions].sort()).toEqual([
      'approve',
      'create',
      'delete',
      'export',
      'read',
      'run',
      'update',
    ])
  })

  it('每条路由的权限码都是「真实基码 + 真实动作」', () => {
    for (const route of appRoutes) {
      if (!route.permission) continue
      const parsed = parsePermission(route.permission)
      expect(parsed, `${route.path} 的权限码 ${route.permission} 不是三段式`).not.toBeNull()
      expect(
        seedResources.has(parsed!.resource),
        `${route.path} 的基码 ${parsed!.resource} 在 0009 种子里不存在`,
      ).toBe(true)
      expect(
        seedActions.has(parsed!.action),
        `${route.path} 的动作 ${parsed!.action} 在 0009 种子里不存在`,
      ).toBe(true)
    }
  })

  it('权限别名表指向的也是真实权限码（设计表码 → 种子实际码）', () => {
    for (const [from, to] of Object.entries(permissionAliases)) {
      const parsed = parsePermission(to)
      expect(parsed, `别名 ${from} → ${to} 不是三段式`).not.toBeNull()
      expect(seedResources.has(parsed!.resource), `别名目标基码 ${parsed!.resource} 不存在`).toBe(true)
      expect(seedActions.has(parsed!.action), `别名目标动作 ${parsed!.action} 不存在`).toBe(true)
    }
    expect(resolvePermission('output:drawing:export')).toBe('output:drawing:run')
    expect(resolvePermission('res:segment:read')).toBe('res:segment:read')
    expect(resolvePermission(undefined)).toBeUndefined()
  })
})

describe('隐藏路由（保留直达、退出菜单）', () => {
  it('PG-11 新建项目向导：路由仍注册，但不再占菜单位', () => {
    const route = routeById(5)
    expect(route?.path).toBe('/projects/new')
    expect(route?.hidden).toBe(true)
    // 权限码不能省：直接敲地址进来同样要过守卫，否则等于留了个后门
    expect(route?.permission).toBe('project:project:create')
  })

  it('隐藏项必须逐条登记，且都要有非空说明（防止随手藏东西）', () => {
    const hidden = appRoutes.filter((route) => route.hidden)
    // PG-11 新建项目向导 → 并入项目列表页的弹窗
    // PG-21 建库与字段映射 → 入口在钻孔库总览右上角按钮（2026-11-29）
    // PG-22 单孔详情     → 必须带孔 ID，入口在钻孔库总览的行点击/录入按钮
    // PG-30 CAD 导入     → 并入批量导入的数据来源切换（2026-11-29）
    // PG-31 CASS 点位导入 → 并入批量导入（2026-11-29）
    // PG-51 DTM 生成向导 → 入口在 DTM 列表右上角「新建 DTM」（2026-11-29）
    // PG-52 DTM 查看器   → 必须带 DTM ID，入口在 DTM 列表
    expect(hidden.map((route) => route.pg)).toEqual([
      'PG-11', 'PG-21', 'PG-22', 'PG-30', 'PG-31', 'PG-51', 'PG-52',
    ])
    for (const route of hidden) {
      expect(route.description.length, `${route.pg} 缺说明`).toBeGreaterThan(8)
    }
  })

  /**
   * 「隐藏的是入口，不是能力」这句话必须能被验证（2026-11-29 补）。
   *
   * 摘掉菜单后最怕的不是用户找不到，而是没有任何入口、route 变成删不掉的死代码：
   * 页面还在、权限码还在、谁也进不去。所以隐藏路由一律要求在 src 下（排除 router/
   * 与 *.test.*）存在按 name 的引用——要么 router.push({name})，要么 route.name 判定。
   * 这条断言挡住的是"顺手把菜单项藏了、却忘了在别的页面留入口"。
   */
  it('每条隐藏路由都能在页面代码里找到入口引用（不是删不掉的死链）', () => {
    const srcDir = [resolve(process.cwd(), 'src'), resolve(process.cwd(), 'web', 'src')].find((p) =>
      existsSync(p),
    )
    expect(srcDir, `找不到 src 目录（cwd=${process.cwd()}）`).toBeTruthy()

    const files: string[] = []
    const walk = (dir: string) => {
      for (const entry of readdirSync(dir, { withFileTypes: true })) {
        const full = resolve(dir, entry.name)
        if (entry.isDirectory()) {
          if (entry.name !== 'router' && entry.name !== 'node_modules') walk(full)
          continue
        }
        if (!/\.(vue|ts)$/.test(entry.name) || entry.name.includes('.test.')) continue
        files.push(full)
      }
    }
    walk(srcDir!)
    expect(files.length).toBeGreaterThan(20)

    const sources = files.map((f) => readFileSync(f, 'utf8'))
    for (const route of appRoutes.filter((r) => r.hidden)) {
      const hit = sources.some((code) => code.includes(`'${route.name}'`))
      expect(hit, `${route.pg} ${route.title}（${route.name}）已摘菜单但没有任何页面引用，等于死链`).toBe(true)
    }
  })

  it('路径带动态段的路由一律标 hidden（否则菜单会渲染出 id 是字面量 :id 的入口）', () => {
    const dynamic = appRoutes.filter((route) => route.path.includes('/:'))
    expect(dynamic.length).toBeGreaterThan(0)
    for (const route of dynamic) {
      expect(route.hidden, `${route.pg} 带动态段却没标 hidden`).toBe(true)
      // 权限码不能省：直接敲地址进来同样要过守卫
      expect(route.permission, `${route.pg} 缺权限码`).toBeTruthy()
    }
    // PG-22 单孔详情：入口在钻孔库总览，权限码与列表页一致
    expect(routeById(12)?.permission).toBe('geo:hole:read')
  })

  it('隐藏不影响对账：仍是 51 条、id 连续', () => {
    expect(appRoutes).toHaveLength(51)
    expect(appRoutes.filter((r) => r.hidden).length).toBeLessThanOrEqual(7)
  })
})

describe('侧边栏分组', () => {
  it('除登录页外每条路由恰好出现在一个分组里', () => {
    const grouped = routeGroups.flatMap((g) => g.routeIds)
    const expected = appRoutes.filter((r) => r.path !== '/login').map((r) => r.id)

    expect(grouped).toHaveLength(expected.length)
    expect(new Set(grouped).size).toBe(grouped.length)
    expect([...grouped].sort((a, b) => a - b)).toEqual(expected)
  })

  it('分组里的 id 都能取到路由，且模块归属一致', () => {
    for (const group of routeGroups) {
      for (const id of group.routeIds) {
        const route = routeById(id)
        expect(route, `分组「${group.label}」引用了不存在的路由 id=${id}`).toBeTruthy()
        expect(route!.module, `路由 ${route!.path} 的模块与分组不符`).toBe(group.module)
      }
    }
  })
})
