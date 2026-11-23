import { beforeEach, describe, expect, it, vi } from 'vitest'
import router from './index'
import { appRoutes } from './routes'
import { clearAuth, saveAuth } from '../api/request'
import { useSession } from '../stores/session'

/**
 * 路由守卫三步单测（设计 3.1.2 / M0 验收判据③④）。
 *
 * 用真实 router + 真实 session store，只把网络层（api/system）换成桩：
 * 把 stores/session 整体 mock 掉会让守卫测试变成"测 mock"，那是最没价值的绿灯。
 */
vi.mock('../api/system', () => ({
  meApi: vi.fn(async () => ({ id: 1, username: 'moyanwen', permissions: [] })),
  loginApi: vi.fn(),
  logoutApi: vi.fn(async () => ({ ok: true })),
  myMinesApi: vi.fn(async () => ({ items: [1] })),
  monitorSummary: vi.fn(async () => ({
    mineId: 1,
    online: 0,
    warning: 0,
    alarm: 0,
    updatedAt: '2026-11-08T00:00:00+08:00',
  })),
}))

const allPermissions = appRoutes
  .map((route) => route.permission)
  .filter((code): code is string => Boolean(code))

/** 让守卫的第一步（restoreSession）短路，避免每个用例都等一次 /auth/me */
function markSessionReady() {
  useSession().ready = true
}

function signIn(permissions: string[] = allPermissions) {
  useSession().user = { id: 1, name: '老莫', permissions }
  saveAuth({
    accessToken: 'access-token-stub',
    refreshToken: 'refresh-token-stub',
    user: { id: 1, name: '老莫', permissions },
  })
  markSessionReady()
}

beforeEach(async () => {
  clearAuth()
  useSession().user = null
  useSession().ready = false
  // 每个用例从登录页起步：若误判为已登录，守卫会把 /login 弹回工作台
  await router.push('/login').catch(() => undefined)
  useSession().user = null
  useSession().ready = false
})

describe('守卫三步', () => {
  it('未登录访问受保护页面 → 跳登录页并带上 redirect', async () => {
    markSessionReady()

    await router.push('/tasks')
    await router.isReady()

    expect(router.currentRoute.value.name).toBe('login')
    expect(router.currentRoute.value.query.redirect).toBe('/tasks')
  })

  it('已登录且有权限 → 放行到目标页', async () => {
    signIn()

    await router.push('/tasks')

    expect(router.currentRoute.value.name).toBe('tasks')
    expect(router.currentRoute.value.meta.permission).toBe('platform:task:read')
  })

  it('已登录但权限码不匹配 → 去 403，而不是踢回登录页', async () => {
    signIn(['platform:dashboard:read'])

    await router.push('/reserve/blocks/calc')

    // 关键：掉权限时不能让用户以为掉线了，所以是 403 不是 login
    expect(router.currentRoute.value.name).toBe('forbidden')
  })

  it('已登录访问登录页 → 回工作台', async () => {
    signIn()
    // 先离开登录页：vue-router 对「导航到当前地址」直接去重、不跑守卫，
    // 若停在 /login 上再 push('/login') 会是假通过（也测不出东西）
    await router.push('/tasks')

    await router.push('/login')

    expect(router.currentRoute.value.name).toBe('workbench')
  })

  it('登录后工作台可通（判据④：登录 → 工作台）', async () => {
    signIn()

    await router.push('/')

    expect(router.currentRoute.value.name).toBe('workbench')
    expect(router.currentRoute.value.meta.pg).toBe('PG-02')
  })
})

describe('49 条路由逐条可达', () => {
  it('每条路由都能解析到自身（未被 404 兜底或前序路由吃掉）', () => {
    for (const route of appRoutes) {
      // 动态段用示例值替换
      const target = route.path.replace(/:[a-zA-Z]+/g, '1')
      const resolved = router.resolve(target)
      expect(resolved.name, `路由 ${route.path} 解析到了 ${String(resolved.name)}`).toBe(route.name)
      expect(resolved.meta.pg).toBe(route.pg)
      expect(resolved.meta.skeleton).toBe(route.skeleton)
    }
  })

  it('未知路径落 404 兜底', () => {
    expect(router.resolve('/no-such-page').name).toBe('not-found')
  })
})
