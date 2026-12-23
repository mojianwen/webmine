import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import DrawingPreviewPage from './DrawingPreviewPage.vue'
import { ApiError } from '../api/request'

/**
 * 图纸预览与导出（PG-66）挂载测试。
 *
 * 守五件"图看着像、其实不对"的事：
 *   ① 折线只画一遍。几何要翻 y 轴、文字不能翻，两套处理很容易写成"同一批图元画两次"
 *      —— 同色细线多画一条，肉眼看不出来，但"预览图元数 = 统计数"这条校验就废了；
 *   ② 虚线层要有 dasharray，否则腰线与导线在预览里一模一样；
 *   ③ 图层可以单独关掉（验证"图例里有没有多余的层"最快的办法）；
 *   ④ 已 ready 的图再导出（10005/409）必须给出「覆盖并重出」，否则用户以为导出坏了；
 *   ⑤ 任务失败带着 80003 时要把"去改数据"的指引显示出来，而不只是"任务失败"。
 */
const api = vi.hoisted(() => ({
  hasPermission: vi.fn(),
  previewDrawingApi: vi.fn(),
  listDrawingsApi: vi.fn(),
  exportDrawingApi: vi.fn(),
  signFileUrlApi: vi.fn(),
  getTaskApi: vi.fn(),
  myMinesApi: vi.fn(),
}))

vi.mock('../api/output', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/output')>()
  return {
    ...actual,
    previewDrawingApi: api.previewDrawingApi,
    listDrawingsApi: api.listDrawingsApi,
    exportDrawingApi: api.exportDrawingApi,
    signFileUrlApi: api.signFileUrlApi,
  }
})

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
  hasPermission: api.hasPermission,
  isLoggedIn: { value: true },
  session: { value: null },
  restoreSession: vi.fn(),
  useSession: vi.fn(),
  logout: vi.fn(),
  roleLabel: vi.fn(),
}))

function drawing(over: Record<string, unknown> = {}) {
  return {
    id: 9,
    code: '500-0001',
    name: '500 中段平面图',
    status: 'draft',
    projectId: null,
    frameId: 5,
    levelId: 3,
    fileId: null,
    entityStats: { traverse: 1, total: 1 },
    durationMs: 0,
    generatedAt: null,
    createdAt: '2026-11-26T03:00:00Z',
    elements: [],
    titleBlock: [],
    version: 1,
    ...over,
  }
}

/** 三层的预览：导线两条折线、腰线一条虚线、图签一个文字 + 一条边框。 */
function previewResult(over: Record<string, unknown> = {}) {
  return {
    drawingId: 9,
    code: '500-0001',
    name: '500 中段平面图',
    status: 'draft',
    paperW: 841,
    paperH: 594,
    margin: 25,
    scaleDenom: 2000,
    window: { minE: 500000, minN: 3200000, maxE: 500100, maxN: 3200100 },
    layers: [
      {
        code: 'SUR-TRAVERSE',
        name: '导线',
        color: '#ff0000',
        lineType: 'CONTINUOUS',
        inLegend: true,
        entities: [
          { kind: 'polyline', pts: [[25, 25], [400, 25]], layer: 'SUR-TRAVERSE' },
          { kind: 'polyline', pts: [[25, 30], [400, 30]], layer: 'SUR-TRAVERSE' },
        ],
      },
      {
        code: 'SUR-GRADE',
        name: '腰线',
        color: '#0000ff',
        lineType: 'DASHED',
        inLegend: true,
        entities: [{ kind: 'polyline', pts: [[25, 20], [400, 21]], layer: 'SUR-GRADE' }],
      },
      {
        code: 'DRW-TITLE',
        name: '图签',
        color: '#000000',
        lineType: 'CONTINUOUS',
        inLegend: false,
        entities: [
          { kind: 'text', pts: [[660, 40]], text: '500 中段平面图', h: 3.2, layer: 'DRW-TITLE' },
          { kind: 'polyline', pts: [[656, 25], [816, 25]], layer: 'DRW-TITLE' },
        ],
      },
    ],
    stats: { traverse: 2, grade_line: 1, total: 3 },
    checks: [],
    titleBlock: [
      { key: 'mineName', label: '矿山名称', value: '测试矿', missing: false },
      { key: 'drawingNo', label: '图号', value: '500-0001', missing: false },
    ],
    fileId: null,
    durationMs: 1200,
    warnings: [],
    ...over,
  }
}

function buttonByText(wrapper: ReturnType<typeof mount>, text: string) {
  const hit = wrapper.findAll('button').find((b) => b.text().includes(text))
  if (!hit) throw new Error('找不到按钮：' + text)
  return hit
}

async function mountPage(path = '/drawing/preview?drawingId=9') {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/drawing/config', name: 'drawing-config', component: { template: '<div />' } },
      { path: '/drawing/preview', name: 'drawing-preview', component: { template: '<div />' } },
    ],
  })
  await router.push(path)
  const wrapper = mount(DrawingPreviewPage, { global: { plugins: [router] } })
  await flushPromises()
  return { wrapper, router }
}

beforeEach(() => {
  api.hasPermission.mockReturnValue(true)
  vi.clearAllMocks()
  api.myMinesApi.mockResolvedValue({ items: [1] })
  api.listDrawingsApi.mockResolvedValue([drawing()])
  api.previewDrawingApi.mockResolvedValue(previewResult())
  api.exportDrawingApi.mockResolvedValue({ taskId: 77, drawingId: 9 })
})

describe('PG-66 图纸预览与导出', () => {
  it('预览权限不等于正式出图权限', async () => {
    api.hasPermission.mockImplementation((code: string) => code !== 'output:drawing:export')
    const { wrapper } = await mountPage()
    expect(api.previewDrawingApi).toHaveBeenCalledOnce()
    const button = buttonByText(wrapper, '导出 DXF')
    expect(button.attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('没有图纸导出权限')
    await button.trigger('click')
    expect(api.exportDrawingApi).not.toHaveBeenCalled()
  })

  it('地址栏带 drawingId 时直接画那张图，折线只画一遍', async () => {
    const { wrapper } = await mountPage()
    expect(api.previewDrawingApi).toHaveBeenCalledWith(1, 9)

    // 几何：2（导线）+ 1（腰线）+ 1（图签边框）= 4 条折线。
    // 写成 5 就说明文字图层里的折线被画了两次。
    expect(wrapper.findAll('polyline')).toHaveLength(4)
    // 文字单独一次
    expect(wrapper.findAll('text')).toHaveLength(1)
    expect(wrapper.text()).toContain('500 中段平面图')
  })

  it('虚线层有 dasharray：腰线与导线不能长一样', async () => {
    const { wrapper } = await mountPage()
    const dashed = wrapper.findAll('polyline').filter((p) => p.attributes('stroke-dasharray'))
    expect(dashed).toHaveLength(1)
  })

  it('点图层可单独隐藏：验证图例里有没有多余的层', async () => {
    const { wrapper } = await mountPage()
    await buttonByText(wrapper, '腰线').trigger('click')
    await flushPromises()
    expect(wrapper.findAll('polyline')).toHaveLength(3)
  })

  it('已 ready 再导出（10005/409）→ 给出「覆盖并重出」，且带 overwrite=true 重提', async () => {
    api.previewDrawingApi.mockResolvedValue(
      previewResult({ status: 'ready', fileId: 12 }),
    )
    api.exportDrawingApi
      .mockRejectedValueOnce(new ApiError('图纸已是 ready 状态，如需重出请勾选覆盖', 10005, 409))
      .mockResolvedValueOnce({ taskId: 78, drawingId: 9 })

    const { wrapper } = await mountPage()
    await buttonByText(wrapper, '导出 DXF').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('覆盖并重出')

    await buttonByText(wrapper, '覆盖并重出').trigger('click')
    await flushPromises()
    const [, , overwrite] = api.exportDrawingApi.mock.calls[1]
    expect(overwrite).toBe(true)
  })

  it('导出成功 → 刷新出下载入口', async () => {
    api.getTaskApi.mockResolvedValue({
      id: 77,
      type: 'output.drawing',
      title: '出图 500-0001',
      status: 'succeeded',
      progress: 100,
      stage: '完成',
      etaSeconds: null,
      resultUrl: '',
      resultRef: null,
      errorCode: null,
      errorMessage: '',
      attempt: 1,
      maxAttempts: 3,
      cancelSafe: false,
      createdAt: '2026-11-26T03:00:00Z',
      startedAt: '2026-11-26T03:00:01Z',
      finishedAt: '2026-11-26T03:00:03Z',
    })
    // 任务成功后重新拉预览：这时 fileId 才出现
    api.previewDrawingApi
      .mockResolvedValueOnce(previewResult())
      .mockResolvedValueOnce(previewResult({ status: 'ready', fileId: 12 }))

    const { wrapper } = await mountPage()
    await buttonByText(wrapper, '导出 DXF').trigger('click')
    await flushPromises()

    expect(api.exportDrawingApi).toHaveBeenCalledWith(1, 9, false)
    expect(wrapper.text()).toContain('下载 DXF')
  })

  it('任务失败带 80003：显示"去改数据"的指引，不只是一句任务失败', async () => {
    api.getTaskApi.mockResolvedValue({
      id: 77,
      type: 'output.drawing',
      title: '出图 500-0001',
      status: 'failed',
      progress: 30,
      stage: '体检',
      etaSeconds: null,
      resultUrl: '',
      resultRef: null,
      errorCode: 80003,
      errorMessage: '出图前体检未通过：3 条断面未闭合',
      attempt: 1,
      maxAttempts: 3,
      cancelSafe: false,
      createdAt: '2026-11-26T03:00:00Z',
      startedAt: '2026-11-26T03:00:01Z',
      finishedAt: '2026-11-26T03:00:02Z',
    })

    const { wrapper } = await mountPage()
    await buttonByText(wrapper, '导出 DXF').trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('3 条断面未闭合')
    expect(wrapper.text()).toContain('出图前体检未通过')
    expect(wrapper.text()).toContain('断面列表')
  })
})
