import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import SurveyJunctionPage from './SurveyJunctionPage.vue'
import { ApiError } from '../api/request'

/**
 * 岔口裁剪算量（PG-63）挂载测试。
 *
 * 守三件"后端算对了、页面却误导人"的事：
 *   ① 三列（裁剪前 / 裁剪量 / 裁剪后）必须同屏，并逐行判闭合——这张表是
 *      ALG-24 C1 在界面上的投影，只给一个合计等于没校验；
 *   ② 70008（未裁剪不能计量）返回的命中实体要能一键回填，否则用户得自己
 *      在几十条实体里翻出那几条；
 *   ③ 出口检查没过的实体不能假装能裁：标签上要看得见。
 */
const api = vi.hoisted(() => ({
  listSolidsApi: vi.fn(),
  listClipsApi: vi.fn(),
  listQuantitiesApi: vi.fn(),
  clipJunctionApi: vi.fn(),
  getTaskApi: vi.fn(),
  myMinesApi: vi.fn(),
}))

vi.mock('../api/survey', () => ({
  listSolidsApi: api.listSolidsApi,
  listClipsApi: api.listClipsApi,
  listQuantitiesApi: api.listQuantitiesApi,
  clipJunctionApi: api.clipJunctionApi,
  listExitsApi: vi.fn(),
  checkExitsApi: vi.fn(),
  confirmExitsApi: vi.fn(),
  listTraversesApi: vi.fn(),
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

vi.mock('../api/task', () => ({
  getTaskApi: api.getTaskApi,
  listTasksApi: vi.fn(),
  taskEventsApi: vi.fn(),
  cancelTaskApi: vi.fn(),
  retryTaskApi: vi.fn(),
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

function solid(over: Record<string, unknown> = {}) {
  return {
    id: 51,
    code: 'S-MAIN',
    traverseId: 1,
    traverseCode: 'K2-MAIN',
    tunnelName: '主运输巷',
    faceCount: 34,
    vertexCount: 24,
    volume: 230.4,
    volumeBeforeMerge: 230.4,
    virtualVolume: null,
    isClosed: true,
    isSelfIntersect: false,
    exitCheckPassed: true,
    status: 'ready',
    mergedTraverseIds: [1],
    validatedAt: '2026-11-26T03:00:00Z',
    version: 1,
    ...over,
  }
}

function clip(over: Record<string, unknown> = {}) {
  return {
    id: 9,
    targetSolidId: 51,
    overlapSolidId: 52,
    overlapCode: 'S-BRANCH',
    seq: 1,
    volumeBefore: 230.4,
    clipVolume: 13.824,
    volumeAfter: 216.576,
    ...over,
  }
}

function quantity(over: Record<string, unknown> = {}) {
  return {
    id: 3,
    period: '2026-11',
    volume: 216.576,
    isClipped: true,
    solidId: 51,
    solidCode: 'S-MAIN',
    tunnelId: null,
    tunnelName: '主运输巷',
    method: 'solid_volume',
    volumeBefore: 230.4,
    clipVolume: 13.824,
    ...over,
  }
}

function buttonByText(wrapper: ReturnType<typeof mount>, text: string) {
  const hit = wrapper.findAll('button').find((b) => b.text().includes(text))
  if (!hit) throw new Error('找不到按钮：' + text)
  return hit
}

async function mountPage() {
  const wrapper = mount(SurveyJunctionPage)
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  vi.clearAllMocks()
  api.myMinesApi.mockResolvedValue({ items: [1] })
  api.listSolidsApi.mockResolvedValue({ items: [], total: 0 })
  api.listClipsApi.mockResolvedValue([])
  api.listQuantitiesApi.mockResolvedValue({ items: [], total: 0 })
})

describe('SurveyJunctionPage（PG-63）', () => {
  it('没有可裁剪实体时指向 PG-62，而不是留个空列表', async () => {
    const wrapper = await mountPage()
    const text = wrapper.text()
    expect(text).toContain('没有可裁剪的实体')
    expect(text).toContain('巷道实体生成')
  })

  it('实体列表要标明出口检查过没过（没过就是不能裁）', async () => {
    api.listSolidsApi.mockResolvedValue({
      items: [solid(), solid({ id: 52, code: 'S-BRANCH', exitCheckPassed: false })],
      total: 2,
    })
    const wrapper = await mountPage()
    const text = wrapper.text()
    expect(text).toContain('出口已通过')
    expect(text).toContain('出口未通过')
  })

  it('三列同屏 + 逐行判闭合', async () => {
    api.listSolidsApi.mockResolvedValue({ items: [solid()], total: 1 })
    api.listClipsApi.mockResolvedValue([clip()])
    const wrapper = await mountPage()

    const text = wrapper.text()
    expect(text).toContain('230.400') // 裁剪前
    expect(text).toContain('13.824') // 裁剪量
    expect(text).toContain('216.576') // 裁剪后
    expect(text).toContain('闭合')
  })

  it('三列对不上时必须标"不闭合"（不能靠后端保证，界面上也要判）', async () => {
    api.listSolidsApi.mockResolvedValue({ items: [solid()], total: 1 })
    // 差 10 m³：正常实现不会出现，但库里可能留着历史批次的行
    api.listClipsApi.mockResolvedValue([clip({ volumeAfter: 206.32 })])
    const wrapper = await mountPage()
    expect(wrapper.text()).toContain('不闭合')
  })

  it('70008 的命中实体能一键回填', async () => {
    api.listSolidsApi.mockResolvedValue({
      items: [solid(), solid({ id: 52, code: 'S-BRANCH' })],
      total: 2,
    })
    api.clipJunctionApi.mockRejectedValue(
      new ApiError(
        '目标实体与 1 条巷道存在交叠（合计 13.824 m³），未裁剪不能计量：S-BRANCH（13.824 m³）',
        70008,
        400,
        { overlapCount: 1, overlapSolidIds: [52] },
      ),
    )

    const wrapper = await mountPage()
    await buttonByText(wrapper, '执行裁剪并计量').trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('未裁剪不能计量')
    await buttonByText(wrapper, '填入这 1 条交叠实体').trigger('click')
    await flushPromises()
    expect(wrapper.text()).not.toContain('未裁剪不能计量')

    // 回填的实际效果：再提交时 overlapSolidIds 里就是刚检出的那条，
    // 用户不用自己去列表里翻。
    api.clipJunctionApi.mockResolvedValue({
      taskId: 701,
      targetSolidId: 51,
      overlapSolidIds: [52],
      warnings: [],
    })
    api.getTaskApi.mockResolvedValue({
      id: 701,
      status: 'running',
      progress: 5,
      stage: '排队中',
      errorCode: null,
      errorMessage: '',
      resultRef: null,
    })
    await buttonByText(wrapper, '执行裁剪并计量').trigger('click')
    await flushPromises()

    const body = api.clipJunctionApi.mock.calls.at(-1)?.[1] as { overlapSolidIds: number[] }
    expect(body.overlapSolidIds).toEqual([52])
  })

  it('验收工程量表把"是否裁过"显示出来', async () => {
    api.listSolidsApi.mockResolvedValue({ items: [solid()], total: 1 })
    api.listQuantitiesApi.mockResolvedValue({
      items: [quantity(), quantity({ id: 4, solidCode: 'S-ALONE', isClipped: false, clipVolume: null })],
      total: 2,
    })
    const wrapper = await mountPage()
    const text = wrapper.text()
    expect(text).toContain('已裁剪')
    expect(text).toContain('未裁剪')
    expect(text).toContain('solid_volume')
  })
})
