import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import SurfaceDtmWizardPage from './SurfaceDtmWizardPage.vue'

/**
 * DTM 生成向导（PG-51）挂载测试。
 *
 * 向导是 M4 里唯一"多步 + 上传 + 异步任务 + 跳转"四件事叠在一起的页面，
 * 每一件都能单独坏掉而不报错：
 *   · 换文件不作废旧 fileId → 拿上一次的文件建点集，静默错数据；
 *   · dedupeDist 允许填 0 → 用户以为是"不去重"，后端其实按默认 0.01 去重；
 *   · inside 模式漏拦 boundaryWkt → 白跑一次往返再被拒；
 *   · 构网成功不跳查看器 → 用户对着 100% 的进度条不知道该干什么。
 * 这四条都只在界面上成立，所以在这里逐条锁住。
 */
const api = vi.hoisted(() => ({
  listPointSetsApi: vi.fn(),
  deletePointSetApi: vi.fn(),
  importPointSetApi: vi.fn(),
  createDtmApi: vi.fn(),
  listDatasetsApi: vi.fn(),
  uploadFileApi: vi.fn(),
  getTaskApi: vi.fn(),
  myMinesApi: vi.fn(),
}))

vi.mock('../api/surface', () => ({
  listPointSetsApi: api.listPointSetsApi,
  deletePointSetApi: api.deletePointSetApi,
  importPointSetApi: api.importPointSetApi,
  createDtmApi: api.createDtmApi,
}))

vi.mock('../api/geo', () => ({
  listDatasetsApi: api.listDatasetsApi,
  listHolesApi: vi.fn(),
  getHoleApi: vi.fn(),
  listSurveysApi: vi.fn(),
  listSectionsApi: vi.fn(),
}))

vi.mock('../api/request', () => ({
  uploadFileApi: api.uploadFileApi,
  request: vi.fn(),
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

function pointSet(over: Record<string, unknown> = {}) {
  return {
    id: 3,
    projectId: 2,
    code: 'NP-SURF-01',
    name: '南坪地表散点',
    sourceType: 'csv',
    fileId: 9,
    pointCount: 1200,
    validCount: 1180,
    anomalyCount: 5,
    zMin: 1100.5,
    zMax: 1249.75,
    dedupeRule: 'average',
    dedupeDist: 0.01,
    createdAt: '2026-11-20T02:00:00Z',
    ...over,
  }
}

async function mountPage() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/surface/dtm/new', name: 'surface-dtm-new', component: { template: '<div />' } },
      { path: '/surface/dtm', name: 'surface-dtm', component: { template: '<div />' } },
      { path: '/surface/dtm/:id', name: 'surface-dtm-detail', component: { template: '<div />' } },
    ],
  })
  await router.push('/surface/dtm/new')
  const wrapper = mount(SurfaceDtmWizardPage, { global: { plugins: [router] } })
  await flushPromises()
  return { wrapper, router }
}

function buttonByText(wrapper: { findAll: (s: string) => Array<{ text: () => string; trigger: (e: string) => Promise<void>; attributes: (n: string) => unknown }> }, re: RegExp) {
  return wrapper.findAll('button').find((b) => re.test(b.text()))
}

/** jsdom 里 input.files 是只读的，必须 defineProperty 才能塞进 File */
async function pickFile(wrapper: Awaited<ReturnType<typeof mountPage>>['wrapper'], file: File) {
  const input = wrapper.find('input[type="file"]')
  Object.defineProperty(input.element, 'files', { value: [file], configurable: true })
  await input.trigger('change')
}

beforeEach(() => {
  vi.clearAllMocks()
  api.myMinesApi.mockResolvedValue({ items: [1] })
  api.listDatasetsApi.mockResolvedValue({ items: [] })
})

describe('SurfaceDtmWizardPage（PG-51）', () => {
  it('没有点集时给空态，而不是一张空表格', async () => {
    api.listPointSetsApi.mockResolvedValue([])
    const { wrapper } = await mountPage()
    expect(wrapper.text()).toContain('还没有点集')
    expect(wrapper.text()).toContain('CSV')
  })

  it('列出点集；未选中时「下一步」不可点，选中后可点', async () => {
    api.listPointSetsApi.mockResolvedValue([pointSet({ id: 3, code: 'PS-A' }), pointSet({ id: 4, code: 'PS-B' })])
    const { wrapper } = await mountPage()

    expect(wrapper.text()).toContain('PS-A')
    expect(wrapper.text()).toContain('PS-B')
    const next = buttonByText(wrapper, /下一步：构网参数/)!
    expect(next.attributes('disabled')).toBeDefined()

    await wrapper.findAll('tbody tr')[1].trigger('click') // 选第二行
    await flushPromises()
    expect(buttonByText(wrapper, /下一步：构网参数/)!.attributes('disabled')).toBeUndefined()
  })

  it('进入第二步自动带出 DTM 编码，且 inside 模式缺边界 WKT 时拦住提交', async () => {
    api.listPointSetsApi.mockResolvedValue([pointSet()])
    const { wrapper } = await mountPage()

    await wrapper.findAll('tbody tr')[0].trigger('click')
    await buttonByText(wrapper, /下一步：构网参数/)!.trigger('click')
    await flushPromises()

    const codeInput = wrapper.findAll('input').find((i) => i.attributes('placeholder') === '如 NP-DTM-20260101')!
    expect((codeInput.element as HTMLInputElement).value).toMatch(/^DTM-\d{8}$/)

    // 切到闭合线内构网：没有 WKT 必须拦住
    const modeSelect = wrapper.findAll('select').find((s) =>
      s.findAll('option').some((o) => o.text().includes('闭合线内构网')),
    )!
    await modeSelect.setValue('inside')
    await flushPromises()

    expect(wrapper.text()).toContain('闭合线内构网必须提供边界 WKT')
    expect(buttonByText(wrapper, /开始构网/)!.attributes('disabled')).toBeDefined()
  })

  it('导入表单：编码必填、CSV 未上传文件时拦住（省一次必然失败的请求）', async () => {
    api.listPointSetsApi.mockResolvedValue([])
    const { wrapper } = await mountPage()

    await buttonByText(wrapper, /导入新点集/)!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('点集编码必填')

    const codeInput = wrapper.findAll('input').find((i) => i.attributes('placeholder') === '如 NP-SURF-01')!
    await codeInput.setValue('PS-01')
    await flushPromises()
    expect(wrapper.text()).toContain('请先选择并上传文件')
  })

  it('换文件会作废上一次的 fileId（否则会拿旧文件建点集）', async () => {
    api.listPointSetsApi.mockResolvedValue([])
    api.uploadFileApi.mockResolvedValue({
      id: 55,
      originalName: 'a.csv',
      purpose: 'geo_import',
      sizeBytes: 120,
      sha256: 'x',
    })
    const { wrapper } = await mountPage()

    await buttonByText(wrapper, /导入新点集/)!.trigger('click')
    await flushPromises()
    await pickFile(wrapper, new File(['e,n,z\n1,2,3'], 'a.csv', { type: 'text/csv' }))
    await flushPromises()

    await buttonByText(wrapper, /^上传$/)!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('fileId=55')
    // 上传参数必须是点集用途，服务端按 purpose 做生命周期管理
    expect(api.uploadFileApi.mock.calls[0][1]).toMatchObject({
      purpose: 'geo_import',
      bizType: 'surface_pointset',
      mineId: 1,
    })

    // 换一个文件：已上传提示必须消失，说明旧 fileId 已被作废
    await pickFile(wrapper, new File(['e,n,z\n4,5,6'], 'b.csv', { type: 'text/csv' }))
    await flushPromises()
    expect(wrapper.text()).not.toContain('fileId=55')
    expect(wrapper.text()).toContain('b.csv（未上传）')
  })

  it('导入成功后跳到第二步并选中新点集（列表刷新没带上也能兜住）', async () => {
    api.listPointSetsApi.mockResolvedValue([])
    api.uploadFileApi.mockResolvedValue({
      id: 55,
      originalName: 'a.csv',
      purpose: 'geo_import',
      sizeBytes: 120,
      sha256: 'x',
    })
    api.importPointSetApi.mockResolvedValue({
      pointSet: pointSet({ id: 9, code: 'PS-NEW' }),
      dedupe: { input: 1000, output: 990, merged: 10, rule: 'average', dist: 0.01 },
      anomalyCount: 2,
      skippedLines: 3,
    })
    const { wrapper } = await mountPage()

    await buttonByText(wrapper, /导入新点集/)!.trigger('click')
    await flushPromises()
    const codeInput = wrapper.findAll('input').find((i) => i.attributes('placeholder') === '如 NP-SURF-01')!
    await codeInput.setValue('PS-NEW')
    await pickFile(wrapper, new File(['e,n,z\n1,2,3'], 'a.csv', { type: 'text/csv' }))
    await buttonByText(wrapper, /^上传$/)!.trigger('click')
    await flushPromises()
    await buttonByText(wrapper, /导入并继续/)!.trigger('click')
    await flushPromises()

    const [, body] = api.importPointSetApi.mock.calls[0]
    expect(body).toMatchObject({ code: 'PS-NEW', sourceType: 'csv', fileId: 55, dedupeDist: 0.01 })

    // 第二步：顶部回显选中的点集编码
    expect(wrapper.text()).toContain('输入点集：')
    expect(wrapper.text()).toContain('PS-NEW')
    // 注意 mock 的 listPointSetsApi 一直返回 []，模拟"导入后列表没刷新出来"：
    // 此时不能掉到"请先选择一个点集"的死角，必须靠导入返回值补上选中项。
    expect(wrapper.text()).not.toContain('请先选择一个点集')
    expect(buttonByText(wrapper, /开始构网/)!.attributes('disabled')).toBeUndefined()
  })

  it('构网成功后直接跳三维查看器（构网的意义就是看地形）', async () => {
    api.listPointSetsApi.mockResolvedValue([pointSet()])
    api.createDtmApi.mockResolvedValue({ dtmId: 12, taskId: 88, status: 'queued' })
    api.getTaskApi.mockResolvedValue({ id: 88, status: 'succeeded', progress: 100, stage: '完成' })

    const { wrapper, router } = await mountPage()
    await wrapper.findAll('tbody tr')[0].trigger('click')
    await buttonByText(wrapper, /下一步：构网参数/)!.trigger('click')
    await flushPromises()
    await buttonByText(wrapper, /开始构网/)!.trigger('click')
    await flushPromises()

    const [, body] = api.createDtmApi.mock.calls[0]
    expect(body).toMatchObject({ pointSetId: 3, mode: 'scatter' })
    // 散点构网不带 boundaryWkt
    expect(body.boundaryWkt).toBeUndefined()

    expect(router.currentRoute.value.name).toBe('surface-dtm-detail')
    expect(router.currentRoute.value.params.id).toBe('12')
    wrapper.unmount()
  })

  it('构网失败时退回第二步并展示后端原因（不留在进度页干等）', async () => {
    api.listPointSetsApi.mockResolvedValue([pointSet()])
    api.createDtmApi.mockResolvedValue({ dtmId: 12, taskId: 88, status: 'queued' })
    api.getTaskApi.mockResolvedValue({
      id: 88,
      status: 'failed',
      progress: 30,
      stage: '构网',
      errorMessage: '有效点不足以构网（少于 3 个）',
      errorCode: 60002,
    })

    const { wrapper } = await mountPage()
    await wrapper.findAll('tbody tr')[0].trigger('click')
    await buttonByText(wrapper, /下一步：构网参数/)!.trigger('click')
    await flushPromises()
    await buttonByText(wrapper, /开始构网/)!.trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('有效点不足以构网')
    // 退回第二步：构网参数表单又出现了
    expect(wrapper.text()).toContain('输入点集：')
    wrapper.unmount()
  })
})
