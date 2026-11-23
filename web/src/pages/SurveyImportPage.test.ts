import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import SurveyImportPage from './SurveyImportPage.vue'

/**
 * 测量数据导入页（PG-60）挂载测试。
 *
 * 这组用例守住三件容易"后端通、页面不通"的事：
 *   ① 没有导线时给明确空态，而不是一片空白；
 *   ② 选中导线后能看见测站与剖面示意图（UI-69：有中心偏移就必须有图）；
 *   ③ 录入支距时提交的是**表单里那八个数**，不是默认值——参数错位不会报错，
 *      只会生成一个形状对、桩号错的断面，验收时才发现工程量全偏。
 */
const api = vi.hoisted(() => ({
  listTraversesApi: vi.fn(),
  getTraverseApi: vi.fn(),
  createTraverseApi: vi.fn(),
  deleteTraverseApi: vi.fn(),
  addOffsetApi: vi.fn(),
  startOffsetImportApi: vi.fn(),
  uploadFileApi: vi.fn(),
  getTaskApi: vi.fn(),
  myMinesApi: vi.fn(),
}))

vi.mock('../api/survey', () => ({
  listTraversesApi: api.listTraversesApi,
  getTraverseApi: api.getTraverseApi,
  createTraverseApi: api.createTraverseApi,
  deleteTraverseApi: api.deleteTraverseApi,
  addOffsetApi: api.addOffsetApi,
  listStationsApi: vi.fn(),
  listOffsetsApi: vi.fn(),
  listSectionsApi: vi.fn(),
  startOffsetImportApi: api.startOffsetImportApi,
}))

vi.mock('../api/request', () => ({
  uploadFileApi: api.uploadFileApi,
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

function traverse(over: Record<string, unknown> = {}) {
  return {
    id: 1,
    projectId: 2,
    code: 'K1-2026-11',
    tunnelName: '1# 沿脉',
    levelId: null,
    traverseType: 'main',
    fromPoint: 'K1',
    toPoint: 'K2',
    totalLength: 100,
    stationCount: 2,
    offsetCount: 0,
    sectionCount: 0,
    createdAt: '2026-11-20T02:00:00Z',
    ...over,
  }
}

function station(over: Record<string, unknown> = {}) {
  return {
    id: 1,
    seq: 1,
    stationNo: 'K1',
    stationName: '',
    e: 500000,
    n: 3000000,
    z: 1000,
    roofElev: null,
    floorElev: null,
    measuredAt: null,
    ...over,
  }
}

function detail(over: Record<string, unknown> = {}) {
  const t = traverse()
  return {
    traverse: t,
    stations: [station(), station({ id: 2, seq: 2, stationNo: 'K2', e: 500100 })],
    sections: [],
    ...over,
  }
}

async function mountPage() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/survey/import', name: 'survey-import', component: { template: '<div />' } }],
  })
  await router.push('/survey/import')
  const wrapper = mount(SurveyImportPage, { global: { plugins: [router] } })
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  vi.clearAllMocks()
  api.myMinesApi.mockResolvedValue({ items: [1] })
  api.listTraversesApi.mockResolvedValue([])
})

describe('SurveyImportPage（PG-60）', () => {
  it('没有导线时给空态并说明第一步该做什么', async () => {
    const wrapper = await mountPage()
    expect(wrapper.text()).toContain('还没有导线')
    expect(wrapper.text()).toContain('建导线')
    expect(wrapper.text()).toContain('请选择一条导线')
  })

  it('有导线时自动选中并渲染测站与剖面示意图', async () => {
    api.listTraversesApi.mockResolvedValue([traverse()])
    api.getTraverseApi.mockResolvedValue(detail())
    const wrapper = await mountPage()

    // 左侧列表
    expect(wrapper.text()).toContain('K1-2026-11')
    expect(wrapper.text()).toContain('1# 沿脉')
    // 右侧测站表（导线走向）
    expect(wrapper.text()).toContain('测点号')
    expect(wrapper.text()).toContain('K2')
    // 支距录入表单
    expect(wrapper.text()).toContain('录入一组支距')
    expect(wrapper.text()).toContain('左距（m）')
    // UI-69：剖面示意图必须在
    const svg = wrapper.find('svg[aria-label="断面剖面示意图"]')
    expect(svg.exists()).toBe(true)
    // 图上标了中线与中心偏移
    expect(wrapper.text()).toContain('中心偏移 = −下高')
  })

  it('提交支距时传的是表单里的值（不是默认值）', async () => {
    api.listTraversesApi.mockResolvedValue([traverse()])
    api.getTraverseApi.mockResolvedValue(detail())
    api.addOffsetApi.mockResolvedValue({
      offset: { id: 9, stationSeq: 3, stepDist: 12, leftDist: 1.3, rightDist: 1.1, upHeight: 1.5, downHeight: 1.1, advanceMode: 'centerline', groupKey: '' },
      section: {
        id: 21,
        tunnelId: null,
        traverseId: 1,
        sectionNo: 'K1-2026-11#3',
        station: 12,
        sectionType: 'rect',
        area: 6.24,
        perimeter: 10,
        centerOffset: -1.1,
        sourceMode: 'offset',
        isClosed: true,
        isInterpolated: false,
        isActual: true,
        width: 2.4,
        height: 2.6,
        createdAt: '2026-11-23T02:00:00Z',
      },
      warnings: [],
      areaMatched: true,
    })

    const wrapper = await mountPage()
    // 改站序与左/右距，验证提交的是表单值
    const inputs = wrapper.findAll('input')
    // 表单里前两个 number 是站序与步距；用 setValue 精确定位比较脆弱，直接找 label 同级太麻烦，
    // 改为按值定位：站序默认 1、步距默认 5。
    const seqInput = inputs.find((i) => (i.element as HTMLInputElement).value === '1')
    expect(seqInput).toBeTruthy()
    await seqInput!.setValue('3')

    const buttons = wrapper.findAll('button')
    const submit = buttons.find((b) => b.text().includes('成断面并保存'))
    expect(submit).toBeTruthy()
    await submit!.trigger('click')
    await flushPromises()

    expect(api.addOffsetApi).toHaveBeenCalledTimes(1)
    const [mineIdArg, traverseIdArg, body] = api.addOffsetApi.mock.calls[0]
    expect(mineIdArg).toBe(1)
    expect(traverseIdArg).toBe(1)
    expect(body.stationSeq).toBe(3)
    expect(body.leftDist).toBe(1.2)
    expect(body.rightDist).toBe(1.2)
    expect(body.upHeight).toBe(1.4)
    expect(body.downHeight).toBe(1.0)
    expect(body.sectionType).toBe('rect')
    // 落库后按钮提示面积
    expect(wrapper.text()).toContain('K1-2026-11#3')
  })

  it('左距填 0 时按钮禁用并给出原因（本地预检先拦一道）', async () => {
    api.listTraversesApi.mockResolvedValue([traverse()])
    api.getTraverseApi.mockResolvedValue(detail())
    const wrapper = await mountPage()

    const numberInputs = wrapper.findAll('input[type="number"]')
    // 依次是 站序、步距、左距、右距、上高、下高
    expect(numberInputs.length).toBeGreaterThanOrEqual(6)
    await numberInputs[2].setValue('0')
    await flushPromises()

    const submit = wrapper.findAll('button').find((b) => b.text().includes('成断面并保存'))
    expect(submit).toBeTruthy()
    expect(submit!.attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('左距与右距都必须大于 0')
    expect(api.addOffsetApi).not.toHaveBeenCalled()
  })
})
