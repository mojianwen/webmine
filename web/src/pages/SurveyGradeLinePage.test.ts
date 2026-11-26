import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import SurveyGradeLinePage from './SurveyGradeLinePage.vue'
import { ApiError } from '../api/request'

/**
 * 腰线生成（PG-64）挂载测试。
 *
 * 守四件"后端算对了、页面却误导人"的事：
 *   ① 坡度必须按 ‰ 展示（库里 0.005 → 5.00‰），写成 0.5% 现场要换算一次；
 *   ② 参数换算只在界面这一层：坡度上限填 15（%）→ 接口传 0.15（小数），
 *      容差填 50（mm）→ 接口传 0.05（m）。传错就是 1500% / 50 m 容差；
 *   ③ 70006（驼峰）之后必须出现"确认反坡"的入口，否则用户只会反复点生成；
 *   ④ 延伸段要画虚线，否则用户分不清哪一段是实测。
 */
const api = vi.hoisted(() => ({
  listTunnelsApi: vi.fn(),
  deriveTunnelsApi: vi.fn(),
  listGradeLinesApi: vi.fn(),
  buildGradeLineApi: vi.fn(),
  listTraversesApi: vi.fn(),
  myMinesApi: vi.fn(),
}))

vi.mock('../api/survey', () => ({
  listTunnelsApi: api.listTunnelsApi,
  deriveTunnelsApi: api.deriveTunnelsApi,
  listGradeLinesApi: api.listGradeLinesApi,
  buildGradeLineApi: api.buildGradeLineApi,
  listTraversesApi: api.listTraversesApi,
  listSolidsApi: vi.fn(),
  listClipsApi: vi.fn(),
  listQuantitiesApi: vi.fn(),
  clipJunctionApi: vi.fn(),
  listExitsApi: vi.fn(),
  checkExitsApi: vi.fn(),
  confirmExitsApi: vi.fn(),
  buildSolidsApi: vi.fn(),
  getSolidApi: vi.fn(),
  searchSectionsApi: vi.fn(),
  interpolateArchApi: vi.fn(),
  updateSectionApi: vi.fn(),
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

function tunnel(over: Record<string, unknown> = {}) {
  return {
    id: 71,
    tunnelNo: 'G-CASE',
    name: '主运输巷',
    tunnelType: 'drift',
    tunnelTypeName: '沿脉',
    levelId: null,
    length: 50,
    traverseId: 11,
    stationCount: 3,
    sectionCount: 0,
    gradeLineCount: 0,
    createdAt: '2026-11-26T03:00:00Z',
    ...over,
  }
}

/** 设计算例的返回：三点等坡 5‰，50 m、11 点。 */
function gradeView(over: Record<string, unknown> = {}) {
  const profile = [] as Array<{ l: number; z: number; slope: number; extended: boolean }>
  for (let i = 0; i <= 10; i++) {
    profile.push({ l: i * 5, z: 100 + i * 0.025, slope: 0.005, extended: false })
  }
  return {
    id: 8,
    tunnelId: 71,
    tunnelNo: 'G-CASE',
    tunnelName: '主运输巷',
    code: 'GL-G-CASE',
    length: 50,
    pointCount: 11,
    extendStart: 0,
    extendEnd: 0,
    densifyDist: 5,
    avgSlope: 0.005,
    maxSlope: 0.005,
    avgSlopePermille: 5,
    maxSlopePermille: 5,
    slopeDirection: 'up',
    isMonotonic: true,
    segments: [
      { index: 1, l0: 0, l1: 25, z0: 100, z1: 100.125, slope: 0.005, permille: 5, percent: 0.5, overLimit: false },
      { index: 2, l0: 25, l1: 50, z0: 100.125, z1: 100.25, slope: 0.005, permille: 5, percent: 0.5, overLimit: false },
    ],
    points: [
      { seq: 1, stationNo: 'G1', l: 0, z: 100, offset: 0, zSource: 'roof' },
      { seq: 2, stationNo: 'G2', l: 25, z: 100.125, offset: 0, zSource: 'roof' },
      { seq: 3, stationNo: 'G3', l: 50, z: 100.25, offset: 0, zSource: 'roof' },
    ],
    profile,
    residuals: [0, 0, 0],
    kinks: [0, 0, 0],
    maxResidual: 0,
    maxKink: 0,
    issues: [],
    warnings: [],
    datum: 'roof',
    zOffset: 0,
    version: 1,
    ...over,
  }
}

function buttonByText(wrapper: ReturnType<typeof mount>, text: string) {
  const hit = wrapper.findAll('button').find((b) => b.text().includes(text))
  if (!hit) throw new Error('找不到按钮：' + text)
  return hit
}

async function mountPage() {
  const wrapper = mount(SurveyGradeLinePage)
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  vi.clearAllMocks()
  api.myMinesApi.mockResolvedValue({ items: [1] })
  api.listTunnelsApi.mockResolvedValue([tunnel()])
  api.listTraversesApi.mockResolvedValue([])
  api.listGradeLinesApi.mockResolvedValue([])
})

describe('PG-64 腰线生成', () => {
  it('打开页面自动选中第一条巷道，并把参数换成小数/米提交', async () => {
    api.buildGradeLineApi.mockResolvedValue(gradeView())
    const wrapper = await mountPage()

    // 自动选中：右栏一开始就不是空白，用户不用先点一下才知道能干什么。
    expect(wrapper.text()).toContain('主运输巷')
    await buttonByText(wrapper, '生成腰线').trigger('click')
    await flushPromises()

    expect(api.buildGradeLineApi).toHaveBeenCalledTimes(1)
    const [, body] = api.buildGradeLineApi.mock.calls[0]
    expect(body.tunnelId).toBe(71)
    // 15% → 0.15、50 mm → 0.05：单位换算只在界面这一层做。
    expect(body.maxSlope).toBeCloseTo(0.15, 6)
    expect(body.tolResidual).toBeCloseTo(0.05, 6)
    expect(body.densifyDist).toBe(5)
    expect(body.datum).toBe('roof')
  })

  it('结果按 ‰ 展示，并画出逐段坡度表', async () => {
    api.buildGradeLineApi.mockResolvedValue(gradeView())
    const wrapper = await mountPage()
    await buttonByText(wrapper, '生成腰线').trigger('click')
    await flushPromises()

    const text = wrapper.text()
    // 5‰ 而不是 0.5%：库里存 0.005，界面写 5.00‰。
    expect(text).toContain('5.00 ‰')
    expect(text).toContain('上坡')
    expect(text).toContain('坡度单调')
    expect(text).toContain('逐段坡度（2 段）')
    expect(text).toContain('100.000')
    // 剖面图必须画出来（11 个点 → 10 段折线）。
    const lines = wrapper.findAll('svg line')
    expect(lines.length).toBeGreaterThanOrEqual(10)
  })

  it('70006 驼峰：显示原因并给出「确认反坡」的入口', async () => {
    api.buildGradeLineApi.mockRejectedValue(
      new ApiError(
        '腰线非单调（驼峰）：腰线在 25.000~50.000 m 段反向（0.50% → -0.10%）：出现驼峰，请核对第 3 点高程',
        70006,
        400,
      ),
    )
    const wrapper = await mountPage()
    await buttonByText(wrapper, '生成腰线').trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('驼峰')
    // 没有这个入口，用户只能反复点生成、每次得到同一句错误。
    expect(wrapper.text()).toContain('确认这条巷道本来就有反坡')

    // 勾选后再提交，ackNonMonotonic 必须真的传给后端。
    const box = wrapper.find('input[type="checkbox"]')
    expect(box.exists()).toBe(true)
    await box.setValue(true)
    api.buildGradeLineApi.mockResolvedValue(gradeView({ isMonotonic: false }))
    await buttonByText(wrapper, '生成腰线').trigger('click')
    await flushPromises()
    const [, body] = api.buildGradeLineApi.mock.calls[1]
    expect(body.ackNonMonotonic).toBe(true)
  })

  it('没有巷道时给出派生入口，而不是一句「暂无数据」', async () => {
    api.listTunnelsApi.mockResolvedValue([])
    api.listTraversesApi.mockResolvedValue([
      { id: 11, code: 'G-NEW', tunnelName: '回风巷', stationCount: 3, traverseType: 'main' },
    ])
    api.deriveTunnelsApi.mockResolvedValue({ tunnelIds: [72], tunnels: [tunnel({ id: 72 })], warnings: [] })
    const wrapper = await mountPage()

    expect(wrapper.text()).toContain('还没有巷道')
    expect(wrapper.text()).toContain('G-NEW')
    await buttonByText(wrapper, 'G-NEW').trigger('click')
    await flushPromises()
    expect(api.deriveTunnelsApi).toHaveBeenCalledWith(1, [11])
  })

  it('延伸段画虚线：不标出来用户分不清实测与推算', async () => {
    const view = gradeView({ extendStart: 10, extendEnd: 10 })
    // 首尾各 2 段延伸。
    view.profile = view.profile.map((p, i) => ({
      ...p,
      extended: i <= 1 || i >= view.profile.length - 2,
    }))
    api.buildGradeLineApi.mockResolvedValue(view)
    const wrapper = await mountPage()
    await buttonByText(wrapper, '生成腰线').trigger('click')
    await flushPromises()

    const dashed = wrapper.findAll('svg line').filter((l) => l.attributes('stroke-dasharray'))
    expect(dashed.length).toBeGreaterThan(0)
  })
})
