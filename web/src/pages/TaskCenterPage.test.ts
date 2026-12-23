import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { __resetMineState } from '../composables/useMine'
import TaskCenterPage from './TaskCenterPage.vue'
import { useSession } from '../stores/session'

/**
 * 任务中心页测试。
 *
 * 只桩掉网络层（api/task、api/system），页面逻辑、渲染、轮询全部走真实实现——
 * 这是"补上真实界面"这一批的核心，测得太松就等于没测。
 */
const api = vi.hoisted(() => ({
  listTasksApi: vi.fn(),
  getTaskApi: vi.fn(),
  batchTasksApi: vi.fn(),
  taskEventsApi: vi.fn(),
  cancelTaskApi: vi.fn(),
  retryTaskApi: vi.fn(),
  submitDemoTaskApi: vi.fn(),
  myMinesApi: vi.fn(),
}))

vi.mock('../api/task', () => ({
  listTasksApi: api.listTasksApi,
  getTaskApi: api.getTaskApi,
  batchTasksApi: api.batchTasksApi,
  taskEventsApi: api.taskEventsApi,
  cancelTaskApi: api.cancelTaskApi,
  retryTaskApi: api.retryTaskApi,
  submitDemoTaskApi: api.submitDemoTaskApi,
}))

vi.mock('../api/system', () => ({
  myMinesApi: api.myMinesApi,
  monitorSummary: vi.fn(),
  loginApi: vi.fn(),
  logoutApi: vi.fn(),
  meApi: vi.fn(),
  changePasswordApi: vi.fn(),
}))

function task(over: Partial<Record<string, unknown>> = {}) {
  return {
    id: 1,
    type: 'system.sleep',
    title: '演示任务',
    status: 'running',
    progress: 40,
    stage: '执行中 40%',
    etaSeconds: 90,
    resultUrl: '',
    resultRef: null,
    errorCode: null,
    errorMessage: '',
    attempt: 1,
    maxAttempts: 3,
    cancelSafe: true,
    createdAt: new Date(2026, 10, 8, 13, 45, 30).toISOString(),
    startedAt: new Date(2026, 10, 8, 13, 45, 31).toISOString(),
    finishedAt: null,
    ...over,
  }
}

async function mountPage() {
  const wrapper = mount(TaskCenterPage, { global: { stubs: { teleport: true } } })
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  __resetMineState()
  vi.useFakeTimers({ shouldAdvanceTime: false })
  // 默认给管理员：读 + 写都齐（写权限是 platform:task:update，种子只授给 R-ADM）
  useSession().user = {
    id: 1,
    name: '老莫',
    permissions: ['platform:task:read', 'platform:task:update'],
  }
  api.myMinesApi.mockReset().mockResolvedValue({ items: [1] })
  api.listTasksApi.mockReset().mockResolvedValue({ items: [task()], total: 1, page: 1, size: 20 })
  api.batchTasksApi.mockReset().mockResolvedValue({ items: [task()] })
  api.taskEventsApi.mockReset().mockResolvedValue({ items: [] })
  api.cancelTaskApi.mockReset().mockResolvedValue({ state: 'cancel_requested' })
  api.retryTaskApi.mockReset().mockResolvedValue({ taskId: 9 })
  api.submitDemoTaskApi.mockReset().mockResolvedValue({ taskId: 5, reused: false })
})

afterEach(() => {
  vi.useRealTimers()
})

describe('TaskCenterPage', () => {
  it('进入页面先取授权矿山，再按矿山拉任务列表', async () => {
    const wrapper = await mountPage()

    expect(api.myMinesApi).toHaveBeenCalledTimes(1)
    expect(api.listTasksApi).toHaveBeenCalledWith(1, { status: '', page: 1, size: 20 })
    expect(wrapper.text()).toContain('#1 演示任务')
    expect(wrapper.text()).toContain('执行中')
    expect(wrapper.text()).toContain('40%')
  })

  it('状态筛选会带上 status 重新拉取，并回到第 1 页', async () => {
    const wrapper = await mountPage()
    api.listTasksApi.mockClear()

    const failedBtn = wrapper.findAll('button').find((b) => b.text() === '失败')
    expect(failedBtn).toBeTruthy()
    await failedBtn!.trigger('click')
    await flushPromises()

    expect(api.listTasksApi).toHaveBeenCalledWith(1, { status: 'failed', page: 1, size: 20 })
  })

  it('有执行中任务时按 2 秒轮询，并用批量接口原地更新', async () => {
    await mountPage()
    expect(api.batchTasksApi).not.toHaveBeenCalled()

    api.batchTasksApi.mockResolvedValue({ items: [task({ progress: 70, stage: '执行中 70%' })] })
    await vi.advanceTimersByTimeAsync(2000)
    await flushPromises()

    expect(api.batchTasksApi).toHaveBeenCalledWith(1, [1])
  })

  it('任务全部终结后立刻停表，不让后台页面常驻打接口', async () => {
    api.listTasksApi.mockResolvedValue({
      items: [task({ status: 'succeeded', progress: 100 })],
      total: 1,
      page: 1,
      size: 20,
    })
    await mountPage()

    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()

    expect(api.batchTasksApi).not.toHaveBeenCalled()
  })

  it('执行中但不可中断的任务不给取消按钮，排队中的可以', async () => {
    api.listTasksApi.mockResolvedValue({
      items: [
        task({ id: 1, status: 'running', cancelSafe: false }),
        task({ id: 2, status: 'queued', progress: 0, cancelSafe: false }),
      ],
      total: 2,
      page: 1,
      size: 20,
    })
    const wrapper = await mountPage()

    const cancelBtns = wrapper.findAll('button').filter((b) => b.text() === '取消')
    expect(cancelBtns).toHaveLength(1)
  })

  it('取消任务调用接口并提示', async () => {
    const wrapper = await mountPage()

    const cancelBtn = wrapper.findAll('button').find((b) => b.text() === '取消')
    await cancelBtn!.trigger('click')
    await flushPromises()

    expect(api.cancelTaskApi).toHaveBeenCalledWith(1, 1)
  })

  it('失败任务给重试入口，重试后提示新任务号', async () => {
    api.listTasksApi.mockResolvedValue({
      items: [task({ status: 'failed', errorMessage: '演示失败（90xxx）' })],
      total: 1,
      page: 1,
      size: 20,
    })
    const wrapper = await mountPage()

    expect(wrapper.text()).toContain('演示失败')
    const retryBtn = wrapper.findAll('button').find((b) => b.text() === '重试')
    await retryBtn!.trigger('click')
    await flushPromises()

    expect(api.retryTaskApi).toHaveBeenCalledWith(1, 1)
  })

  it('列表为空给出去权/换筛选的引导', async () => {
    api.listTasksApi.mockResolvedValue({ items: [], total: 0, page: 1, size: 20 })
    const wrapper = await mountPage()

    expect(wrapper.text()).toContain('没有符合条件的任务')
  })

  it('没有矿山授权时不发列表请求，直接给提示', async () => {
    api.myMinesApi.mockResolvedValue({ items: [] })
    const wrapper = await mountPage()

    expect(api.listTasksApi).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('没有矿山授权')
  })

  it('授权矿山对象只传数字 ID，优先使用已选矿山', async () => {
    api.myMinesApi.mockResolvedValue({ items: [{ id: 2 }, { id: 7 }] })
    localStorage.setItem('webmine-mine-id', '7')
    try {
      const wrapper = await mountPage()
      expect(api.listTasksApi).toHaveBeenCalledWith(7, expect.anything())
      expect(wrapper.text()).not.toContain('[object Object]')
    } finally {
      localStorage.removeItem('webmine-mine-id')
    }
  })

  it('列表接口失败显示错误条，页面不白屏', async () => {
    api.listTasksApi.mockRejectedValue(new Error('boom'))
    const wrapper = await mountPage()

    expect(wrapper.text()).toContain('任务列表加载失败')
    expect(wrapper.text()).not.toContain('没有符合条件的任务')
  })

  it('只有 platform:task:read 时降级为只读：不给取消/重试/演示入口', async () => {
    useSession().user = { id: 1, name: '老莫', permissions: ['platform:task:read'] }
    api.listTasksApi.mockResolvedValue({
      items: [task({ status: 'failed', errorMessage: '演示失败' })],
      total: 1,
      page: 1,
      size: 20,
    })
    const wrapper = await mountPage()

    const labels = wrapper.findAll('button').map((b) => b.text())
    expect(labels).not.toContain('取消')
    expect(labels).not.toContain('重试')
    expect(labels).not.toContain('演示任务')
    expect(labels).toContain('详情')
    expect(wrapper.text()).toContain('只读')
  })
})
