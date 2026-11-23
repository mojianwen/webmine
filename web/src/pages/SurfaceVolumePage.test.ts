import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import SurfaceVolumePage from './SurfaceVolumePage.vue'

/**
 * 体积计算页（PG-53）挂载测试。
 *
 * 为什么要有这一层：`m4_accept.mjs` 走 HTTP 直调后端，27 步全过也证明不了
 * "页面上能点出结果"。这组用例从挂载开始，走「载入 DTM → 选两期 → 提交 →
 * 轮询任务 → 拉结果 → 渲染净方量」的完整链路，把"后端通但页面是空架子"
 * 这类问题挡在单测里。
 */
const api = vi.hoisted(() => ({
  listDtmsApi: vi.fn(),
  listVolumesApi: vi.fn(),
  createVolumeApi: vi.fn(),
  getVolumeApi: vi.fn(),
  deleteVolumeApi: vi.fn(),
  getTaskApi: vi.fn(),
  myMinesApi: vi.fn(),
}))

vi.mock('../api/surface', () => ({
  listDtmsApi: api.listDtmsApi,
  listVolumesApi: api.listVolumesApi,
  createVolumeApi: api.createVolumeApi,
  getVolumeApi: api.getVolumeApi,
  deleteVolumeApi: api.deleteVolumeApi,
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

function volume(over: Record<string, unknown> = {}) {
  return {
    id: 41,
    projectId: 2,
    code: 'VOL-TIN-001',
    method: 'tin',
    upperDtmId: 1,
    lowerDtmId: 2,
    upperDtmVersion: 1,
    lowerDtmVersion: 1,
    boundarySource: '两期边界交集',
    boundaryArea: 490000,
    clipVolume: '1830000.000000',
    fillVolume: '45000.000000',
    netVolume: '1785000.000000',
    params: {},
    layers: [],
    layerSumMatches: true,
    isValid: true,
    createdAt: '2026-11-21T02:00:00Z',
    ...over,
  }
}

async function mountPage() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/surface/volume', name: 'surface-volume', component: { template: '<div />' } },
      { path: '/surface/volume/layers', name: 'surface-volume-layers', component: { template: '<div />' } },
    ],
  })
  await router.push('/surface/volume')
  const wrapper = mount(SurfaceVolumePage, { global: { plugins: [router] } })
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  vi.clearAllMocks()
  api.myMinesApi.mockResolvedValue({ items: [1] })
  api.listVolumesApi.mockResolvedValue([])
})

describe('SurfaceVolumePage（PG-53）', () => {
  it('可用 DTM 不足两期时，给出明确空态而不是一个点不动的按钮', async () => {
    api.listDtmsApi.mockResolvedValue([dtm()])
    const wrapper = await mountPage()
    expect(wrapper.text()).toContain('可用的 DTM 不足两期')
    expect(wrapper.text()).toContain('DTM 生成向导')
  })

  it('两期就绪后渲染上期/下期选择器，并默认选中最新两期', async () => {
    api.listDtmsApi.mockResolvedValue([dtm({ id: 1, code: 'A' }), dtm({ id: 2, code: 'B' })])
    const wrapper = await mountPage()
    expect(wrapper.text()).toContain('上期 DTM（新地表）')
    expect(wrapper.text()).toContain('下期 DTM（旧地表）')

    const selects = wrapper.findAll('select')
    // 前两个是上期/下期，默认已回填成 1 / 2
    expect((selects[0].element as HTMLSelectElement).value).toBe('1')
    expect((selects[1].element as HTMLSelectElement).value).toBe('2')
  })

  it('候选里混有 building 的 DTM 时不能出现在下拉框（算出来必然无意义）', async () => {
    api.listDtmsApi.mockResolvedValue([
      dtm({ id: 1, code: 'A' }),
      dtm({ id: 2, code: 'B' }),
      dtm({ id: 3, code: 'BUILDING', status: 'building' }),
    ])
    const wrapper = await mountPage()
    const options = wrapper.findAll('select')[0].findAll('option').map((o) => o.text())
    expect(options.some((t) => t.includes('BUILDING'))).toBe(false)
  })

  it('三角网法提交：不带格距/最小厚度/分层（后端会当参数矛盾拒掉）', async () => {
    api.listDtmsApi.mockResolvedValue([dtm({ id: 1 }), dtm({ id: 2 })])
    api.createVolumeApi.mockResolvedValue({ taskId: 77, code: 'VOL-TIN-002', method: 'tin', status: 'queued' })
    api.getTaskApi.mockResolvedValue({
      id: 77,
      status: 'succeeded',
      progress: 100,
      stage: '完成',
      resultRef: { id: 41 },
    })
    api.getVolumeApi.mockResolvedValue(volume())

    const wrapper = await mountPage()
    const submit = wrapper.findAll('button').find((b) => b.text().includes('开始计算'))
    expect(submit).toBeTruthy()
    await submit!.trigger('click')
    await flushPromises()

    expect(api.createVolumeApi).toHaveBeenCalledTimes(1)
    const [, method, body] = api.createVolumeApi.mock.calls[0]
    expect(method).toBe('tin')
    expect(body).toMatchObject({ upperDtmId: 1, lowerDtmId: 2 })
    expect(body.gridSpacing).toBeUndefined()
    expect(body.layerDsl).toBeUndefined()
  })

  it('任务成功、resultRef 有 id 时直接拉结果并渲染净方量（挖 − 填）', async () => {
    api.listDtmsApi.mockResolvedValue([dtm({ id: 1 }), dtm({ id: 2 })])
    api.createVolumeApi.mockResolvedValue({ taskId: 77, code: 'VOL-TIN-002', method: 'tin', status: 'queued' })
    api.getTaskApi.mockResolvedValue({
      id: 77,
      status: 'succeeded',
      progress: 100,
      stage: '完成',
      resultRef: { id: 41 },
    })
    api.getVolumeApi.mockResolvedValue(volume())

    const wrapper = await mountPage()
    await wrapper.findAll('button').find((b) => b.text().includes('开始计算'))!.trigger('click')
    await flushPromises()

    expect(api.getVolumeApi).toHaveBeenCalledWith(1, 41)
    const text = wrapper.text()
    expect(text).toContain('VOL-TIN-001')
    expect(text).toContain('1,785,000.00') // 净方量
    expect(text).toContain('净方量（挖 − 填）')
  })

  it('resultRef 缺失时回退按 code 在列表里定位（不静默失败）', async () => {
    api.listDtmsApi.mockResolvedValue([dtm({ id: 1 }), dtm({ id: 2 })])
    api.createVolumeApi.mockResolvedValue({ taskId: 78, code: 'VOL-TIN-009', method: 'tin', status: 'queued' })
    api.getTaskApi.mockResolvedValue({ id: 78, status: 'succeeded', progress: 100, stage: '完成', resultRef: null })
    api.listVolumesApi.mockResolvedValue([{ id: 55, code: 'VOL-TIN-009', method: 'tin', isValid: true }])
    api.getVolumeApi.mockResolvedValue(volume({ id: 55, code: 'VOL-TIN-009' }))

    const wrapper = await mountPage()
    await wrapper.findAll('button').find((b) => b.text().includes('开始计算'))!.trigger('click')
    await flushPromises()

    expect(api.getVolumeApi).toHaveBeenCalledWith(1, 55)
  })

  it('上下期选同一期时提交按钮禁用并说明原因', async () => {
    api.listDtmsApi.mockResolvedValue([dtm({ id: 1 }), dtm({ id: 2 })])
    const wrapper = await mountPage()
    const selects = wrapper.findAll('select')
    await selects[1].setValue('1') // 下期也选 1
    await flushPromises()

    expect(wrapper.text()).toContain('上期与下期不能是同一期 DTM')
    const submit = wrapper.findAll('button').find((b) => b.text().includes('开始计算'))!
    expect(submit.attributes('disabled')).toBeDefined()
  })

  it('切到格网法才出现格距与分层表达式输入', async () => {
    api.listDtmsApi.mockResolvedValue([dtm({ id: 1 }), dtm({ id: 2 })])
    const wrapper = await mountPage()
    expect(wrapper.text()).not.toContain('覆盖范围面积')

    const methodSelect = wrapper.findAll('select')[2]
    await methodSelect.setValue('grid')
    await flushPromises()

    expect(wrapper.text()).toContain('格距（m，0.1~10）')
    expect(wrapper.text()).toContain('分层表达式')
  })
})
