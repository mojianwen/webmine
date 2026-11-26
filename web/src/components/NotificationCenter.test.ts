import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import NotificationCenter from './NotificationCenter.vue'

/**
 * 通知中心（PG-05 抽屉）挂载测试。
 *
 * 守三件事：
 *   ① 角标是**全部未读数**（不是当前页/筛选结果里的条数）；
 *   ② 点一条先标已读再跳转，且跳转目标就是 linkRoute——
 *      不跳转的"已读"等于让用户自己去菜单里找，那他下次就不点了；
 *   ③ 没有 platform:notice:read 的角色不显示铃铛（自建角色可能没有这条）。
 */
const api = vi.hoisted(() => ({
  listNotificationsApi: vi.fn(),
  markNotificationReadApi: vi.fn(),
  markAllNotificationsReadApi: vi.fn(),
  push: vi.fn(),
}))

vi.mock('../api/ops', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/ops')>()
  return {
    ...actual,
    listNotificationsApi: api.listNotificationsApi,
    markNotificationReadApi: api.markNotificationReadApi,
    markAllNotificationsReadApi: api.markAllNotificationsReadApi,
  }
})

const session = vi.hoisted(() => ({ allowed: true }))

vi.mock('../stores/session', () => ({
  hasPermission: () => session.allowed,
}))

vi.mock('vue-router', () => ({
  useRouter: () => ({ push: api.push }),
}))

function notify(over: Record<string, unknown> = {}) {
  return {
    id: 1,
    mineId: 2,
    mineName: 'QA金矿',
    category: 'task',
    title: '储量估算已完成',
    body: '可在任务中心查看结果',
    linkRoute: '/tasks',
    bizType: 'task',
    bizId: 9,
    isRead: false,
    readAt: null,
    createdAt: new Date().toISOString(),
    ...over,
  }
}

const mountOpts = {
  global: {
    // Sheet 用 DialogPortal（内部是 Teleport）：不 stub 的话内容渲染到 body，
    // wrapper 里查不到。stub 成带插槽的 div 才能断言抽屉内容。
    stubs: { teleport: { name: 'teleport', template: '<div><slot /></div>' } },
  },
}

beforeEach(() => {
  session.allowed = true
  api.listNotificationsApi.mockReset()
  api.markNotificationReadApi.mockReset()
  api.markAllNotificationsReadApi.mockReset()
  api.push.mockReset()
  api.listNotificationsApi.mockResolvedValue({
    items: [notify(), notify({ id: 2, title: '报表导出失败', isRead: true })],
    total: 2,
    unreadCount: 3,
    page: 1,
    size: 20,
  })
  api.markNotificationReadApi.mockResolvedValue({ ok: true })
  api.markAllNotificationsReadApi.mockResolvedValue({ updated: 2 })
})

describe('通知中心（PG-05）', () => {
  it('角标显示后端给的未读数（不是当前列表里的条数）', async () => {
    const w = mount(NotificationCenter, mountOpts)
    await flushPromises()

    const badge = w.find('[data-test="notify-badge"]')
    expect(badge.exists()).toBe(true)
    // 列表里只有 1 条未读，但后端说全站未读 3 条 —— 角标必须显示 3
    expect(badge.text()).toBe('3')
  })

  it('没有通知权限的角色不渲染铃铛', async () => {
    session.allowed = false
    const w = mount(NotificationCenter, mountOpts)
    await flushPromises()
    expect(w.find('[data-test="notify-bell"]').exists()).toBe(false)
    expect(api.listNotificationsApi).not.toHaveBeenCalled()
  })

  it('打开抽屉会加载列表', async () => {
    const w = mount(NotificationCenter, mountOpts)
    await flushPromises()
    await w.find('[data-test="notify-bell"]').trigger('click')
    await flushPromises()

    expect(w.findAll('[data-test="notify-item"]')).toHaveLength(2)
    expect(w.text()).toContain('储量估算已完成')
  })

  it('点未读项：先标已读再跳转', async () => {
    const w = mount(NotificationCenter, mountOpts)
    await flushPromises()
    await w.find('[data-test="notify-bell"]').trigger('click')
    await flushPromises()

    await w.findAll('[data-test="notify-item"]')[0].trigger('click')
    await flushPromises()

    expect(api.markNotificationReadApi).toHaveBeenCalledWith(1)
    expect(api.push).toHaveBeenCalledWith('/tasks')
  })

  it('点已读项不重复调标记接口，但仍然跳转', async () => {
    const w = mount(NotificationCenter, mountOpts)
    await flushPromises()
    await w.find('[data-test="notify-bell"]').trigger('click')
    await flushPromises()

    await w.findAll('[data-test="notify-item"]')[1].trigger('click')
    await flushPromises()

    expect(api.markNotificationReadApi).not.toHaveBeenCalled()
    expect(api.push).toHaveBeenCalledWith('/tasks')
  })

  it('全部已读后重新拉列表', async () => {
    const w = mount(NotificationCenter, mountOpts)
    await flushPromises()
    await w.find('[data-test="notify-bell"]').trigger('click')
    await flushPromises()

    await w.find('[data-test="notify-read-all"]').trigger('click')
    await flushPromises()

    expect(api.markAllNotificationsReadApi).toHaveBeenCalledTimes(1)
    // 3 次 = 挂载时拉未读数(1) + 打开抽屉(1) + 全部已读后刷新(1)。
    // 少一次就说明"标完没刷新"，用户会看着一堆未读以为自己没点到。
    expect(api.listNotificationsApi).toHaveBeenCalledTimes(3)
  })

  it('没有通知时给可用提示，不是空白抽屉', async () => {
    api.listNotificationsApi.mockResolvedValue({
      items: [],
      total: 0,
      unreadCount: 0,
      page: 1,
      size: 20,
    })
    const w = mount(NotificationCenter, mountOpts)
    await flushPromises()
    await w.find('[data-test="notify-bell"]').trigger('click')
    await flushPromises()

    expect(w.text()).toContain('没有通知')
    expect(w.find('[data-test="notify-badge"]').exists()).toBe(false)
  })
})
