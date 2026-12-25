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

/** 横幅指标值（横幅日期也用 tabular-nums，按字号收窄选择器） */
function statValues(wrapper: Awaited<ReturnType<typeof mountPortal>>) {
  return wrapper.findAll('p.text-lg.tabular-nums, p.text-base.tabular-nums').map((n) => n.text())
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
    // 横幅不再显示角色徽章（角色信息只在右上角用户菜单里）
    expect(wrapper.text()).not.toContain('系统管理员')
    expect(myMinesApi).toHaveBeenCalledTimes(1)
    expect(monitorSummary).toHaveBeenCalledWith(1)

    expect(statValues(wrapper)).toEqual(['12', '2'])
  })

  it('应用入口、通知公告、快捷链接已下线，业务流程图解成为主体', async () => {
    const wrapper = await mountPortal()

    expect(wrapper.text()).not.toContain('应用入口')
    expect(wrapper.text()).not.toContain('通知公告')
    expect(wrapper.text()).not.toContain('快捷链接')
    expect(wrapper.text()).toContain('业务流程图解')
    // 页签区保留三业务切换
    const tabs = wrapper.findAll('[role="tab"]')
    expect(tabs.map((t) => t.text())).toEqual(['三维矿体建模', '巷道测量数字化', '表面模型算量'])
  })

  it('无任何业务权限时横幅收起入口按钮，且不发监测请求', async () => {
    useSession().user = { id: 1, name: '老莫', permissions: [] }
    const wrapper = await mountPortal()

    expect(wrapper.text()).toContain('欢迎回来，老莫！')
    expect(wrapper.text()).not.toContain('进入任务中心')
    expect(wrapper.text()).not.toContain('系统管理')
    expect(myMinesApi).not.toHaveBeenCalled()
    expect(monitorSummary).not.toHaveBeenCalled()
  })

  it('接口异常时指标显示占位并提示，不影响横幅渲染', async () => {
    monitorSummary.mockRejectedValueOnce(new Error('boom'))
    const wrapper = await mountPortal()

    expect(statValues(wrapper)).toEqual(['—', '—'])
    expect(wrapper.text()).toContain('监测数据暂不可用')
    expect(wrapper.text()).toContain('业务流程图解')
  })
})
