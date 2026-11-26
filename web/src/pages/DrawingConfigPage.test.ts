import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import DrawingConfigPage from './DrawingConfigPage.vue'
import { ApiError } from '../api/request'

/**
 * 出图配置（PG-65）挂载测试。
 *
 * 守四件"后端算对了、页面却把用户堵死"的事：
 *   ① 打开页面就要选中默认图框并把比例带出来——空下拉 + 比例 0 会让「出图准备」永远灰着；
 *   ② 图名的默认值只在"用户没改过"时覆盖，否则一换中段就把用户写的图名冲掉；
 *   ③ 缺图签三项（图名/制图/审核）时前端先挡住，不要白跑一次 80001 往返；
 *   ④ 80004 的错误文案里有后端算好的建议比例，必须抠出来做成一个可点的动作——
 *      让用户自己算"3000 m 的图要 1:几"是强人所难。
 */
const api = vi.hoisted(() => ({
  listFramesApi: vi.fn(),
  prepareDrawingApi: vi.fn(),
  listLevelsApi: vi.fn(),
  listProjectsApi: vi.fn(),
  myMinesApi: vi.fn(),
}))

vi.mock('../api/output', async (importOriginal) => {
  // elementSpecs / elementLabel 是页面渲染要素勾选表用的真实常量，
  // 整份 mock 掉会让"勾选项"凭空消失，测试就变成自证。
  const actual = await importOriginal<typeof import('../api/output')>()
  return {
    ...actual,
    listFramesApi: api.listFramesApi,
    prepareDrawingApi: api.prepareDrawingApi,
    createFrameApi: vi.fn(),
  }
})

vi.mock('../api/project', () => ({
  listLevelsApi: api.listLevelsApi,
  listProjectsApi: api.listProjectsApi,
  listProjects: vi.fn(),
  listCrsApi: vi.fn(),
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

function frame(over: Record<string, unknown> = {}) {
  return {
    id: 5,
    code: 'A1-2000',
    name: 'A1 标准图框 1:2000',
    paperSize: 'A1',
    paperW: 841,
    paperH: 594,
    scaleDenom: 2000,
    isDefault: true,
    fileId: null,
    margin: 25,
    coordNetSpacing: 100,
    titleBlockFields: [
      'mineName',
      'drawingName',
      'scale',
      'level',
      'crs',
      'drawer',
      'checker',
      'date',
      'drawingNo',
    ],
    missingFields: [],
    ...over,
  }
}

function prepareResult(over: Record<string, unknown> = {}) {
  return {
    drawingId: 9,
    code: '500-0001',
    status: 'draft',
    entityStats: { traverse: 1, tunnel_section: 2, grade_line: 0, sample_point: 4, total: 7 },
    checks: [],
    estimatedSeconds: 3,
    frame: frame(),
    titleBlock: [
      { key: 'mineName', label: '矿山名称', value: '测试矿', missing: false },
      { key: 'drawingName', label: '图名', value: '500 中段平面图', missing: false },
      { key: 'scale', label: '比例', value: '1:2000', missing: false },
      { key: 'level', label: '中段', value: '500', missing: false },
      { key: 'crs', label: '坐标系', value: 'CGCS2000', missing: false },
      { key: 'drawer', label: '制图', value: '张三', missing: false },
      { key: 'checker', label: '审核', value: '李四', missing: false },
      { key: 'date', label: '日期', value: '2026-11-26', missing: false },
      { key: 'drawingNo', label: '图号', value: '500-0001', missing: false },
    ],
    window: { minE: 500000, minN: 3200000, maxE: 500100, maxN: 3200100 },
    warnings: [],
    ...over,
  }
}

function buttonByText(wrapper: ReturnType<typeof mount>, text: string) {
  const hit = wrapper.findAll('button').find((b) => b.text().includes(text))
  if (!hit) throw new Error('找不到按钮：' + text)
  return hit
}

async function mountPage() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/drawing/config', name: 'drawing-config', component: { template: '<div />' } },
      { path: '/drawing/preview', name: 'drawing-preview', component: { template: '<div />' } },
    ],
  })
  await router.push('/drawing/config')
  const wrapper = mount(DrawingConfigPage, { global: { plugins: [router] } })
  await flushPromises()
  return { wrapper, router }
}

beforeEach(() => {
  vi.clearAllMocks()
  api.myMinesApi.mockResolvedValue({ items: [1] })
  api.listFramesApi.mockResolvedValue([frame()])
  api.listLevelsApi.mockResolvedValue({
    items: [
      { id: 3, mineId: 1, code: '500', name: '500', elevation: 500, levelType: 'sublevel', sortNo: 1, isActive: true },
    ],
  })
  api.listProjectsApi.mockResolvedValue({ items: [], total: 0 })
  api.prepareDrawingApi.mockResolvedValue(prepareResult())
})

describe('PG-65 出图配置', () => {
  it('打开即选中默认图框，比例与图名自动填好', async () => {
    const { wrapper } = await mountPage()

    // 比例从图框带出来（1:2000），不是留个 0 让用户自己想
    const scale = wrapper.find('#scale').element as HTMLInputElement
    expect(scale.value).toBe('2000')
    // 图名默认"500 中段平面图"，用户不填也能过
    const name = wrapper.find('#dname').element as HTMLInputElement
    expect(name.value).toBe('500中段平面图')
    expect(wrapper.text()).toContain('还差：制图、审核')
  })

  it('缺制图/审核时按钮是灰的（不白跑一次 80001）', async () => {
    const { wrapper } = await mountPage()
    const btn = buttonByText(wrapper, '出图准备')
    expect(btn.attributes('disabled')).toBeDefined()
    await btn.trigger('click')
    await flushPromises()
    expect(api.prepareDrawingApi).not.toHaveBeenCalled()
  })

  it('补齐后提交：要素按勾选传，坐标网带间距，注记空则跳过', async () => {
    const { wrapper } = await mountPage()
    await wrapper.find('#drawer').setValue('张三')
    await wrapper.find('#checker').setValue('李四')
    // 勾上注记但不填字：不该往图里塞一个空文本实体。
    // 索引 4 = elementSpecs 里的 'text'（traverse/section/grade/point/text/legend/net/title）。
    const boxes = wrapper.findAll('input[type="checkbox"]')
    await boxes[4].setValue(true)

    await buttonByText(wrapper, '出图准备').trigger('click')
    await flushPromises()

    expect(api.prepareDrawingApi).toHaveBeenCalledTimes(1)
    const [, body] = api.prepareDrawingApi.mock.calls[0]
    expect(body.frameId).toBe(5)
    expect(body.levelId).toBe(3)
    expect(body.scaleDenom).toBe(2000)
    expect(body.name).toBe('500中段平面图')
    expect(body.drawer).toBe('张三')
    expect(body.checker).toBe('李四')
    const types = body.elements.map((e: { type: string }) => e.type)
    expect(types).toContain('traverse')
    expect(types).toContain('coord_net')
    // 注记勾了但没内容 → 不传
    expect(types).not.toContain('text')
    const net = body.elements.find((e: { type: string }) => e.type === 'coord_net')
    expect(net.options.spacing).toBe(100)
  })

  it('80004：把后端算好的建议比例做成一个按钮', async () => {
    api.prepareDrawingApi.mockRejectedValue(
      new ApiError(
        'A1 图幅在 1:2000 下可画范围 1582×1088 m（去边框后），当前要素范围 3000×3000 m 装不下：建议改用 1:10000 或换更大图幅',
        80004,
        400,
      ),
    )
    const { wrapper } = await mountPage()
    await wrapper.find('#drawer').setValue('张三')
    await wrapper.find('#checker').setValue('李四')
    await buttonByText(wrapper, '出图准备').trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('装不下')
    await buttonByText(wrapper, '改为 1:10000').trigger('click')
    await flushPromises()
    const scale = wrapper.find('#scale').element as HTMLInputElement
    expect(scale.value).toBe('10000')
  })

  it('准备成功后给出「去预览并导出」入口', async () => {
    const { wrapper, router } = await mountPage()
    await wrapper.find('#drawer').setValue('张三')
    await wrapper.find('#checker').setValue('李四')
    await buttonByText(wrapper, '出图准备').trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('500-0001')
    expect(wrapper.text()).toContain('图签九项')
    await buttonByText(wrapper, '去预览并导出').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.name).toBe('drawing-preview')
    expect(router.currentRoute.value.query.drawingId).toBe('9')
  })
})
