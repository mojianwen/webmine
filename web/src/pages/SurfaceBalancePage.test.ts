import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import SurfaceBalancePage from './SurfaceBalancePage.vue'

/**
 * 土方平衡页（PG-55）挂载测试。
 *
 * 这页最容易出错的地方不是"能不能算"，而是**两个模式的参数边界**：
 *   · balance 模式绝对不能带 targetElevation（后端判参数矛盾，直接拒）；
 *   · elevation 模式里 0 是合法标高，不能当成"没填"。
 * 两者都只在界面上体现，HTTP 直调的验收脚本永远测不出来，所以必须在这里锁死。
 */
const api = vi.hoisted(() => ({
  listDtmsApi: vi.fn(),
  listBalancesApi: vi.fn(),
  createBalanceApi: vi.fn(),
  getBalanceApi: vi.fn(),
  deleteBalanceApi: vi.fn(),
  getTaskApi: vi.fn(),
  myMinesApi: vi.fn(),
}))

vi.mock('../api/surface', () => ({
  listDtmsApi: api.listDtmsApi,
  listBalancesApi: api.listBalancesApi,
  createBalanceApi: api.createBalanceApi,
  getBalanceApi: api.getBalanceApi,
  deleteBalanceApi: api.deleteBalanceApi,
}))

vi.mock('../api/task', () => ({
  getTaskApi: api.getTaskApi,
  listTasksApi: vi.fn(),
  batchTasksApi: vi.fn(),
  taskEventsApi: vi.fn(),
  cancelTaskApi: vi.fn(),
  retryTaskApi: vi.fn(),
  submitDemoTaskApi: vi.fn(),
}))

vi.mock('../api/system', () => ({
  myMinesApi: api.myMinesApi,
  loginApi: vi.fn(),
  logoutApi: vi.fn(),
  meApi: vi.fn(),
  changePasswordApi: vi.fn(),
  monitorSummary: vi.fn(),
}))

vi.mock('../stores/session', () => ({
  hasPermission: () => true,
  isLoggedIn: { value: true },
  session: { value: null },
  restoreSession: vi.fn(),
  useSession: vi.fn(),
  logout: vi.fn(),
  roleLabel: vi.fn(),
}))

function dtm(over: Record<string, unknown> = {}) {
  return {
    id: 1,
    projectId: 2,
    code: 'NP-DTM-01',
    name: '南坪一期',
    pointSetId: 3,
    versionNo: 1,
    buildMethod: 'scatter',
    pointCount: 1200,
    faceCount: 2300,
    chunkCount: 2,
    zMin: 1100,
    zMax: 1250,
    hasHole: false,
    holeNote: null,
    status: 'ready',
    area: 490000,
    createdAt: '2026-11-20T02:00:00Z',
    ...over,
  }
}

function balance(over: Record<string, unknown> = {}) {
  return {
    id: 61,
    code: 'NP-BAL-001',
    projectId: 2,
    dtmId: 1,
    dtmCode: 'NP-DTM-01',
    dtmVersion: 1,
    targetMode: 'balance',
    balanceElevation: '1104.680',
    clipVolume: '1830000.000000',
    fillVolume: '1829600.000000',
    netVolume: '400.000000',
    balanceError: '0.021900',
    balanceErrorPct: 0.0219,
    iterations: 23,
    isConverged: true,
    tolerance: 0.005,
    boundaryArea: 490000,
    boundarySource: 'DTM 凸包',
    params: {},
    isValid: true,
    createdAt: '2026-11-21T02:00:00Z',
    ...over,
  }
}

async function mountPage() {
  const wrapper = mount(SurfaceBalancePage)
  await flushPromises()
  return wrapper
}

/** 提交按钮的文字随模式变化，用「求平衡标高 / 验算该标高」定位 */
function submitButton(wrapper: Awaited<ReturnType<typeof mountPage>>) {
  return wrapper.findAll('button').find((b) => /求平衡标高|验算该标高/.test(b.text()))
}

function elevationInput(wrapper: Awaited<ReturnType<typeof mountPage>>) {
  return wrapper.findAll('input').find((i) => i.attributes('placeholder') === '如 1004.68')
}

beforeEach(() => {
  vi.clearAllMocks()
  api.myMinesApi.mockResolvedValue({ items: [1] })
  api.listBalancesApi.mockResolvedValue([])
})

describe('SurfaceBalancePage（PG-55）', () => {
  it('没有就绪 DTM 时给空态，并把用户指向生成向导', async () => {
    api.listDtmsApi.mockResolvedValue([dtm({ status: 'building' })])
    const wrapper = await mountPage()
    expect(wrapper.text()).toContain('还没有可用的 DTM')
    expect(wrapper.text()).toContain('DTM 生成向导')
  })

  it('有就绪 DTM 时自动选中第一期，默认模式为求平衡标高', async () => {
    api.listDtmsApi.mockResolvedValue([dtm({ id: 7, code: 'READY-7' })])
    const wrapper = await mountPage()
    const selects = wrapper.findAll('select')
    expect((selects[0].element as HTMLSelectElement).value).toBe('7')
    expect((selects[1].element as HTMLSelectElement).value).toBe('balance')
    // 求平衡模式不应该出现目标标高输入
    expect(elevationInput(wrapper)).toBeUndefined()
  })

  it('求平衡模式提交时 targetElevation 必须是 null（带值会被后端当参数矛盾拒掉）', async () => {
    api.listDtmsApi.mockResolvedValue([dtm({ id: 7 })])
    api.createBalanceApi.mockResolvedValue({ taskId: 91, code: 'NP-BAL-002', targetMode: 'balance', status: 'queued' })
    api.getTaskApi.mockResolvedValue({
      id: 91,
      status: 'succeeded',
      progress: 100,
      stage: '完成',
      resultRef: { id: 61 },
    })
    api.getBalanceApi.mockResolvedValue(balance())

    const wrapper = await mountPage()
    await submitButton(wrapper)!.trigger('click')
    await flushPromises()

    expect(api.createBalanceApi).toHaveBeenCalledTimes(1)
    const [, body] = api.createBalanceApi.mock.calls[0]
    expect(body).toMatchObject({ dtmId: 7, targetMode: 'balance' })
    expect(body.targetElevation).toBeNull()
  })

  it('验算模式没填标高时提交按钮禁用，并说明 0 也是合法值', async () => {
    api.listDtmsApi.mockResolvedValue([dtm({ id: 7 })])
    const wrapper = await mountPage()
    await wrapper.findAll('select')[1].setValue('elevation')
    await flushPromises()

    expect(wrapper.text()).toContain('验算模式必须填写目标标高')
    expect(submitButton(wrapper)!.attributes('disabled')).toBeDefined()
  })

  it('验算模式填 0 是合法标高：targetElevation 传 0 而不是 null', async () => {
    api.listDtmsApi.mockResolvedValue([dtm({ id: 7 })])
    api.createBalanceApi.mockResolvedValue({ taskId: 92, code: 'NP-BAL-003', targetMode: 'elevation', status: 'queued' })
    api.getTaskApi.mockResolvedValue({ id: 92, status: 'running', progress: 40, stage: '迭代中' })

    const wrapper = await mountPage()
    await wrapper.findAll('select')[1].setValue('elevation')
    await flushPromises()
    await elevationInput(wrapper)!.setValue('0')
    await flushPromises()

    // 提交按钮此时必须可点（0 不算"没填"）
    expect(submitButton(wrapper)!.attributes('disabled')).toBeUndefined()
    await submitButton(wrapper)!.trigger('click')
    await flushPromises()

    const [, body] = api.createBalanceApi.mock.calls[0]
    expect(body.targetMode).toBe('elevation')
    expect(body.targetElevation).toBe(0)

    // 任务仍在跑，轮询定时器还活着：显式卸载，避免定时器漏到下一个用例
    wrapper.unmount()
  })

  it('任务成功后按 resultRef.id 拉结果，渲染平衡标高、挖填方与残差', async () => {
    api.listDtmsApi.mockResolvedValue([dtm({ id: 7 })])
    api.createBalanceApi.mockResolvedValue({ taskId: 91, code: 'NP-BAL-002', targetMode: 'balance', status: 'queued' })
    api.getTaskApi.mockResolvedValue({
      id: 91,
      status: 'succeeded',
      progress: 100,
      stage: '完成',
      resultRef: { id: 61 },
    })
    api.getBalanceApi.mockResolvedValue(balance())

    const wrapper = await mountPage()
    await submitButton(wrapper)!.trigger('click')
    await flushPromises()

    expect(api.getBalanceApi).toHaveBeenCalledWith(1, 61)
    const text = wrapper.text()
    expect(text).toContain('NP-BAL-001')
    expect(text).toContain('1,104.680') // 平衡标高，3 位小数
    expect(text).toContain('1,830,000.00') // 挖方
    expect(text).toContain('1,829,600.00') // 填方
    expect(text).toContain('残差（挖 − 填）') // 残差标签
    expect(text).toContain('0.0219%')
    expect(text).toContain('迭代')
    expect(text).toContain('23') // 迭代轮数
  })

  it('未收敛时明确提示结论要谨慎（不能显示绿色"已收敛"）', async () => {
    api.listDtmsApi.mockResolvedValue([dtm({ id: 7 })])
    api.createBalanceApi.mockResolvedValue({ taskId: 91, code: 'NP-BAL-002', targetMode: 'balance', status: 'queued' })
    api.getTaskApi.mockResolvedValue({
      id: 91,
      status: 'succeeded',
      progress: 100,
      stage: '完成',
      resultRef: { id: 61 },
    })
    api.getBalanceApi.mockResolvedValue(
      balance({ isConverged: false, balanceErrorPct: 0.42, netVolume: '7600.000000' }),
    )

    const wrapper = await mountPage()
    await submitButton(wrapper)!.trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('未收敛')
    expect(wrapper.text()).toContain('未达到请求的容差')
  })

  it('结果失效时展示 invalidReason，而不是让人继续引用一个作废数', async () => {
    api.listDtmsApi.mockResolvedValue([dtm({ id: 7 })])
    api.createBalanceApi.mockResolvedValue({ taskId: 91, code: 'NP-BAL-002', targetMode: 'balance', status: 'queued' })
    api.getTaskApi.mockResolvedValue({
      id: 91,
      status: 'succeeded',
      progress: 100,
      stage: '完成',
      resultRef: { id: 61 },
    })
    api.getBalanceApi.mockResolvedValue(
      balance({ isValid: false, invalidReason: '源 DTM NP-DTM-01 已重新构网，本结果失效' }),
    )

    const wrapper = await mountPage()
    await submitButton(wrapper)!.trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('已失效')
    expect(wrapper.text()).toContain('已重新构网')
  })

  it('任务失败时把后端错误原样展示，并停在表单上', async () => {
    api.listDtmsApi.mockResolvedValue([dtm({ id: 7 })])
    api.createBalanceApi.mockResolvedValue({ taskId: 93, code: 'NP-BAL-004', targetMode: 'balance', status: 'queued' })
    api.getTaskApi.mockResolvedValue({
      id: 93,
      status: 'failed',
      progress: 60,
      stage: '迭代',
      errorMessage: '地形高程范围异常（zMax < zMin）',
      errorCode: 60011,
    })

    const wrapper = await mountPage()
    await submitButton(wrapper)!.trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('地形高程范围异常')
    // 失败后表单仍在（能改参数重试），不是把整页替换成一个错误页
    expect(wrapper.text()).toContain('目标模式')
  })
})
