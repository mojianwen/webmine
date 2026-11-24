import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import SurveySectionsPage from './SurveySectionsPage.vue'

/**
 * 巷道断面列表（PG-61）挂载测试。
 *
 * 这组用例守四件"后端通、页面却看不出错"的事：
 *   ① 没有断面时给空态，并说明断面从哪来（三条来源都不在"新建"按钮上）；
 *   ② 选中行后剖面图必须出现，且 UI-69 的四要素齐全（中线/底板线/面积）；
 *   ③ pointsAvailable=false 的行**不许画图**——用宽高凑矩形会画出"看着对、
 *      形状错"的图，这比不画危险得多；
 *   ④ 筛选条件里布尔值只在选过时才传（否则默认只显示未闭合断面）。
 */
const api = vi.hoisted(() => ({
  searchSectionsApi: vi.fn(),
  listTraversesApi: vi.fn(),
  interpolateArchApi: vi.fn(),
  updateSectionApi: vi.fn(),
  myMinesApi: vi.fn(),
}))

vi.mock('../api/survey', () => ({
  searchSectionsApi: api.searchSectionsApi,
  listTraversesApi: api.listTraversesApi,
  interpolateArchApi: api.interpolateArchApi,
  updateSectionApi: api.updateSectionApi,
  getSectionApi: vi.fn(),
  createTraverseApi: vi.fn(),
  getTraverseApi: vi.fn(),
  deleteTraverseApi: vi.fn(),
  addOffsetApi: vi.fn(),
  listStationsApi: vi.fn(),
  listOffsetsApi: vi.fn(),
  listSectionsApi: vi.fn(),
  startOffsetImportApi: vi.fn(),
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

/** 一个带轮廓点列的断面（矩形包络 2.4×2.4，中线偏移 −1）。 */
function section(over: Record<string, unknown> = {}) {
  return {
    id: 21,
    tunnelId: null,
    traverseId: 1,
    sectionNo: 'K1-2026-11#3',
    station: 12,
    sectionType: 'rect',
    area: 5.76,
    perimeter: 9.6,
    centerOffset: -1,
    sourceMode: 'offset',
    isClosed: true,
    isInterpolated: false,
    isActual: true,
    width: 2.4,
    height: 2.4,
    createdAt: '2026-11-23T02:00:00Z',
    traverseCode: 'K1-2026-11',
    tunnelName: '1# 沿脉',
    version: 1,
    points: [
      [-1.2, -1],
      [1.2, -1],
      [1.2, 1.4],
      [-1.2, 1.4],
      [-1.2, -1],
    ] as Array<[number, number]>,
    pointsAvailable: true,
    ...over,
  }
}

async function mountPage() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/survey/sections', name: 'survey-sections', component: { template: '<div />' } }],
  })
  await router.push('/survey/sections')
  const wrapper = mount(SurveySectionsPage, { global: { plugins: [router] } })
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  vi.clearAllMocks()
  api.myMinesApi.mockResolvedValue({ items: [1] })
  api.searchSectionsApi.mockResolvedValue({ items: [], total: 0 })
  api.listTraversesApi.mockResolvedValue([])
})

describe('SurveySectionsPage（PG-61）', () => {
  it('没有断面时给空态，并说明断面的三条来源', async () => {
    const wrapper = await mountPage()
    expect(wrapper.text()).toContain('还没有断面')
    expect(wrapper.text()).toContain('PG-60')
    expect(wrapper.text()).toContain('内插三心拱')
  })

  it('选中断面后画出剖面图，UI-69 四要素齐全', async () => {
    api.searchSectionsApi.mockResolvedValue({ items: [section()], total: 1 })
    const wrapper = await mountPage()

    expect(wrapper.text()).toContain('K1-2026-11#3')
    expect(wrapper.text()).toContain('1# 沿脉')

    const svg = wrapper.find('svg[aria-label="断面剖面示意图"]')
    expect(svg.exists()).toBe(true)
    // ① 中线 V=0（标注文字）
    expect(wrapper.text()).toContain('中线 V=0')
    // ② 底板线 V=centerOffset（−1.000，3 位小数是 UI-69 的硬要求）
    expect(wrapper.text()).toContain('底板 V=-1.000 m')
    // ③ 偏移箭头方向的文字
    expect(wrapper.text()).toContain('下移')
    // ④ 轮廓面积
    expect(wrapper.text()).toContain('5.76 m²')
    // 轮廓路径存在
    expect(svg.find('path').exists()).toBe(true)
  })

  it('pointsAvailable=false 的断面不画图，而是说明原因（不许凑矩形）', async () => {
    api.searchSectionsApi.mockResolvedValue({
      items: [section({ id: 22, sectionNo: 'OLD#1', points: undefined, pointsAvailable: false })],
      total: 1,
    })
    const wrapper = await mountPage()

    expect(wrapper.text()).toContain('该断面没有存轮廓点列')
    expect(wrapper.find('svg[aria-label="断面剖面示意图"]').exists()).toBe(false)
  })

  it('默认筛选不传布尔值（否则只显示未闭合断面）', async () => {
    await mountPage()
    const filter = api.searchSectionsApi.mock.calls[0][1]
    expect(filter.isClosed).toBeUndefined()
    expect(filter.isInterpolated).toBeUndefined()
    expect(filter.limit).toBe(20)
    expect(filter.offset).toBe(0)
  })

  it('选"仅已闭合"后把 true 传给后端，并重置到第一页', async () => {
    const wrapper = await mountPage()
    const selects = wrapper.findAll('select')
    // 第 2 个 select 是闭合性（第 1 个是断面类型）
    await selects[1].setValue('true')
    await flushPromises()
    const last = api.searchSectionsApi.mock.calls.at(-1)!
    expect(last[1].isClosed).toBe(true)
    expect(last[1].offset).toBe(0)
  })
})
