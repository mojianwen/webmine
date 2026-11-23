import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import PortalPage from './PortalPage.vue'
import { useSession } from '../stores/session'

// 门户只依赖两个接口：矿山列表 → 监测汇总
// vi.hoisted：mock 工厂会在静态 import 之前执行，变量必须一起提升
const { myMinesApi, monitorSummary } = vi.hoisted(() => ({
  myMinesApi: vi.fn(),
  monitorSummary: vi.fn(),
}))

vi.mock('../api/system', () => ({ myMinesApi, monitorSummary }))

/**
 * 权限码全部取自 0009 种子的真实码（platform:role:update 即系统管理员签名）。
 * 早期用的 monitor:view / platform:role:write 在种子里不存在，属于测试与实现一起漂移。
 */
const authUser = {
  id: 1,
  name: '老莫',
  permissions: [
    'platform:role:update',
    'platform:dashboard:read',
    'platform:task:read',
    'platform:user:read',
    'project:project:read',
    'geo:hole:read',
    'res:segment:update',
    'output:drawing:run',
  ],
}

function createTestRouter() {
  return createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: { template: '<div />' } },
      { path: '/tasks', component: { template: '<div />' } },
      { path: '/projects', component: { template: '<div />' } },
      { path: '/geo/holes', component: { template: '<div />' } },
      { path: '/reserve/delineate', component: { template: '<div />' } },
      { path: '/drawing/preview', component: { template: '<div />' } },
      { path: '/settings/users', component: { template: '<div />' } },
    ],
  })
}

async function mountPortal() {
  const router = createTestRouter()
  await router.push('/')
  await router.isReady()
  const wrapper = mount(PortalPage, { global: { plugins: [router] } })
  await flushPromises()
  return wrapper
}

/** 横幅指标值（公告日期也用 tabular-nums，按字号收窄选择器） */
function statValues(wrapper: Awaited<ReturnType<typeof mountPortal>>) {
  return wrapper.findAll('p.text-lg.tabular-nums').map((node) => node.text())
}

/** 应用入口卡片标题（排除横幅里的同名按钮） */
function entryTitles(wrapper: Awaited<ReturnType<typeof mountPortal>>) {
  return wrapper.findAll('button.group').map((node) => node.text())
}

describe('PortalPage', () => {
  beforeEach(() => {
    useSession().user = { ...authUser }
    myMinesApi.mockReset().mockResolvedValue({ items: [1] })
    monitorSummary.mockReset().mockResolvedValue({
      mineId: 1,
      online: 12,
      warning: 2,
      alarm: 0,
      updatedAt: '2026-11-08T09:00:00+08:00',
    })
  })

  it('渲染欢迎横幅与来自接口的监测指标', async () => {
    const wrapper = await mountPortal()

    expect(wrapper.text()).toContain('欢迎回来，老莫！')
    expect(wrapper.text()).toContain('系统管理员')
    expect(myMinesApi).toHaveBeenCalledTimes(1)
    expect(monitorSummary).toHaveBeenCalledWith(1)

    expect(statValues(wrapper)).toEqual(['12', '2'])
  })

  it('按权限渲染应用入口，无权限模块不出现', async () => {
    useSession().user = {
      id: 1,
      name: '老莫',
      permissions: ['project:project:read', 'platform:dashboard:read'],
    }
    const wrapper = await mountPortal()

    const titles = entryTitles(wrapper).join(' ')
    expect(entryTitles(wrapper)).toHaveLength(1)
    expect(titles).toContain('项目列表')
    expect(titles).not.toContain('任务中心')
    expect(titles).not.toContain('钻孔库总览')
    expect(titles).not.toContain('圈矿工作台')
    expect(titles).not.toContain('用户与角色')
  })

  it('无任何业务权限时给出去权提示，且不发监测请求', async () => {
    useSession().user = { id: 1, name: '老莫', permissions: [] }
    const wrapper = await mountPortal()

    expect(wrapper.text()).toContain('暂无可访问的业务模块')
    expect(myMinesApi).not.toHaveBeenCalled()
    expect(monitorSummary).not.toHaveBeenCalled()
  })

  it('接口异常时指标显示占位并提示，不影响其余区块', async () => {
    monitorSummary.mockRejectedValueOnce(new Error('boom'))
    const wrapper = await mountPortal()

    expect(statValues(wrapper)).toEqual(['—', '—'])
    expect(wrapper.text()).toContain('监测数据暂不可用')
    expect(wrapper.text()).toContain('通知公告')
    expect(wrapper.text()).toContain('快捷链接')
  })

  it('渲染通知公告与快捷链接配置', async () => {
    const wrapper = await mountPortal()

    expect(wrapper.text()).toContain('平台 v0.1 基础框架上线')
    expect(wrapper.text()).toContain('2026-11-08')
    expect(wrapper.text()).toContain('系统概要设计')
  })
})
