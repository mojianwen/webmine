import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ReportPreviewPage from './ReportPreviewPage.vue'

/**
 * 报表预览导出（PG-71）挂载测试。
 *
 * 守四件事：
 *   ① 块段法/断面法报表没选成果版本时，预览与导出都不可点（后端会 400，前端先挡）；
 *   ② 预览的水印是**黄条提示不是错误**（BR-14：未审批照常能导，只是打水印）；
 *   ③ 模板缺必需列时导出按钮不可用（80001 前置）；
 *   ④ 导出走轮询 → 成功后出现下载入口，而不是"点了没反应"。
 */
const api = vi.hoisted(() => ({
  hasPermission: vi.fn(),
  listTemplatesApi: vi.fn(),
  previewReportApi: vi.fn(),
  exportReportApi: vi.fn(),
  getReportExportApi: vi.fn(),
  listReportExportsApi: vi.fn(),
  signFileUrlApi: vi.fn(),
  listLevelsApi: vi.fn(),
  listReserveVersionsApi: vi.fn(),
  getTaskApi: vi.fn(),
  myMinesApi: vi.fn(),
}))

vi.mock('../api/output', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/output')>()
  return {
    ...actual,
    listTemplatesApi: api.listTemplatesApi,
    previewReportApi: api.previewReportApi,
    exportReportApi: api.exportReportApi,
    getReportExportApi: api.getReportExportApi,
    listReportExportsApi: api.listReportExportsApi,
    signFileUrlApi: api.signFileUrlApi,
  }
})

vi.mock('../api/project', () => ({
  listLevelsApi: api.listLevelsApi,
}))

vi.mock('../api/reserve', () => ({
  listReserveVersionsApi: api.listReserveVersionsApi,
}))

vi.mock('../api/task', () => ({
  getTaskApi: api.getTaskApi,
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

function tpl(over: Record<string, unknown> = {}) {
  return {
    id: 3,
    code: 'STD-BLOCK',
    name: '块段法储量表（标准）',
    dataSource: 'block',
    dataSourceLabel: '块段法块段表',
    fileId: null,
    sheetName: '',
    mapping: { A5: 'blockNo', B5: 'volume' },
    summaryDims: [],
    headerFields: {},
    isDefault: true,
    version: 1,
    builtin: true,
    missingFields: [],
    rowStart: 5,
    columnCount: 2,
    columns: [],
    updatedAt: '2026-11-26 10:00',
    ...over,
  }
}

const listResult = {
  items: [tpl()],
  dataSources: [{ code: 'block', label: '块段法块段表', unit: '', fields: [] }],
  dimensions: [],
}

function preview(over: Record<string, unknown> = {}) {
  return {
    templateId: 3,
    templateName: '块段法储量表（标准）',
    dataSource: 'block',
    headers: ['块段号', '体积(m³)'],
    rows: [
      ['B-001', '12000.50'],
      ['B-002', '8000.00'],
    ],
    totalRows: 2,
    truncated: false,
    footerText: '品位单位 g/t，矿石量单位 t，换算系数 10⁻⁶（系数表 v1）',
    watermark: '',
    element: 'Au',
    rowStart: 5,
    templateFileId: null,
    missingFields: [],
    checks: [],
    reserveTitle: '',
    versionInfo: {},
    ...over,
  }
}

function buttonByText(wrapper: ReturnType<typeof mount>, text: string) {
  const hit = wrapper.findAll('button').find((b) => b.text().includes(text))
  if (!hit) throw new Error('找不到按钮：' + text)
  return hit
}

async function mountPage() {
  const wrapper = mount(ReportPreviewPage)
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  api.hasPermission.mockReturnValue(true)
  vi.clearAllMocks()
  api.myMinesApi.mockResolvedValue({ items: [2] })
  api.listTemplatesApi.mockResolvedValue(listResult)
  api.listLevelsApi.mockResolvedValue({ items: [] })
  api.listReserveVersionsApi.mockResolvedValue({
    items: [{ id: 88, code: 'RV-2026', name: '2026 年度储量', versionNo: 1, status: 'draft' }],
  })
  api.listReportExportsApi.mockResolvedValue([])
  api.previewReportApi.mockResolvedValue(preview())
  api.exportReportApi.mockResolvedValue({ taskId: 99, exportId: 91 })
  api.getReportExportApi.mockResolvedValue({
    id: 91,
    templateId: 3,
    templateName: '块段法储量表（标准）',
    dataSource: 'block',
    fileId: 500,
    fileName: 'x.xlsx',
    withWatermark: false,
    footerText: '',
    versionSnapshot: {},
    reserveVersionId: 88,
    createdAt: '2026-11-26 10:00',
    createdBy: 1,
  })
})

afterEach(() => {
  vi.useRealTimers()
})

describe('ReportPreviewPage', () => {
  it('仅有运行权限时允许预览但不能提交正式报表', async () => {
    api.hasPermission.mockImplementation((code: string) => code !== 'output:report:export')
    const wrapper = await mountPage()
    await wrapper.find('#rpt-ver').setValue('88')
    await buttonByText(wrapper, '预览').trigger('click')
    await flushPromises()
    expect(api.previewReportApi).toHaveBeenCalledOnce()
    const button = buttonByText(wrapper, '导出 xlsx')
    expect(button.attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('没有报表导出权限')
    await button.trigger('click')
    expect(api.exportReportApi).not.toHaveBeenCalled()
  })

  it('块段法模板未选成果版本时，预览与导出都不可点', async () => {
    const wrapper = await mountPage()
    // 默认选中第一套（block），因此必须选版本
    expect(wrapper.text()).toContain('储量成果版本')
    expect(buttonByText(wrapper, '预览').attributes('disabled')).toBeDefined()
    expect(buttonByText(wrapper, '导出 xlsx').attributes('disabled')).toBeDefined()
  })

  it('预览后显示表头、数据行与后端生成的页脚口径', async () => {
    const wrapper = await mountPage()
    // 选版本
    await wrapper.find('#rpt-ver').setValue('88')
    await flushPromises()
    await buttonByText(wrapper, '预览').trigger('click')
    await flushPromises()

    expect(api.previewReportApi).toHaveBeenCalledTimes(1)
    const body = wrapper.text()
    expect(body).toContain('B-001')
    expect(body).toContain('12000.50')
    expect(body).toContain('共 2 行')
    // 页脚口径必须来自后端，页面不许自己拼
    expect(body).toContain('换算系数 10⁻⁶')
  })

  it('未审批时显示水印黄条（是提示不是错误）', async () => {
    api.previewReportApi.mockResolvedValue(
      preview({ watermark: '草稿 · 未经审批', reserveTitle: '2026 年度储量（RV-2026，draft）' }),
    )
    const wrapper = await mountPage()
    await wrapper.find('#rpt-ver').setValue('88')
    await flushPromises()
    await buttonByText(wrapper, '预览').trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('草稿 · 未经审批')
    expect(wrapper.text()).toContain('这是降级不是报错')
    // 页面上不应出现 destructive 的"导出被拒绝"红条
    expect(wrapper.text()).not.toContain('导出被拒绝')
  })

  it('模板缺必需列时导出按钮不可用并提示去 PG-70', async () => {
    api.listTemplatesApi.mockResolvedValue({
      ...listResult,
      items: [tpl({ missingFields: ['tonnage', 'metal'] })],
    })
    const wrapper = await mountPage()
    await wrapper.find('#rpt-ver').setValue('88')
    await flushPromises()

    expect(wrapper.text()).toContain('模板缺必需列')
    expect(buttonByText(wrapper, '导出 xlsx').attributes('disabled')).toBeDefined()
  })

  it('导出成功后出现下载入口', async () => {
    vi.useFakeTimers()
    api.getTaskApi.mockResolvedValue({ status: 'succeeded', stage: '完成', progress: 100 })
    const wrapper = mount(ReportPreviewPage)
    await flushPromises()
    await wrapper.find('#rpt-ver').setValue('88')
    await flushPromises()

    await buttonByText(wrapper, '导出 xlsx').trigger('click')
    await flushPromises()
    expect(api.exportReportApi).toHaveBeenCalledTimes(1)
    // 轮询：第一次 800 ms 后
    await vi.advanceTimersByTimeAsync(1000)
    await flushPromises()

    expect(wrapper.text()).toContain('下载 xlsx')
    expect(wrapper.text()).toContain('导出记录 #91')
  })
})
