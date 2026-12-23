import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import SurveyTunnelPage from './SurveyTunnelPage.vue'

/**
 * 巷道实体生成（PG-62）挂载测试。
 *
 * 这组用例守四件"后端通、页面却看不出错"的事：
 *   ① 没有实体时给空态，并说明实体从哪来（不是"新建"按钮）；
 *   ② 断面不足 3 段的巷道**不许选**，且在提交前就说明白——不能等异步任务失败；
 *   ③ 体积三列必须同屏（合并前 / 合并后 / 虚增）：只给一个数，
 *      用户无法判断布尔并集到底有没有生效，而这正是 BR-30 的全部意义；
 *   ④ 出口检查没通过要显著提示"禁止计量"。exitCheckPassed 恒为 false 时
 *      页面若只显示一个绿勾，等于骗人。
 */
const api = vi.hoisted(() => ({
  listTraversesApi: vi.fn(),
  listSolidsApi: vi.fn(),
  buildSolidsApi: vi.fn(),
  getSolidApi: vi.fn(),
  getTaskApi: vi.fn(),
  myMinesApi: vi.fn(),
  listExitsApi: vi.fn(),
  checkExitsApi: vi.fn(),
  confirmExitsApi: vi.fn(),
}))

vi.mock('../api/survey', () => ({
  listTraversesApi: api.listTraversesApi,
  listSolidsApi: api.listSolidsApi,
  buildSolidsApi: api.buildSolidsApi,
  getSolidApi: api.getSolidApi,
  listExitsApi: api.listExitsApi,
  checkExitsApi: api.checkExitsApi,
  confirmExitsApi: api.confirmExitsApi,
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

function traverse(over: Record<string, unknown> = {}) {
  return {
    id: 1,
    projectId: 31,
    code: 'K1-2026-11',
    tunnelName: '1# 沿脉',
    levelId: null,
    traverseType: 'main',
    fromPoint: 'K1',
    toPoint: 'K2',
    totalLength: 100,
    stationCount: 2,
    offsetCount: 4,
    sectionCount: 4,
    createdAt: '2026-11-24T02:00:00Z',
    ...over,
  }
}

function solid(over: Record<string, unknown> = {}) {
  return {
    id: 51,
    code: 'S-1+2',
    traverseId: 1,
    traverseCode: 'K1-2026-11',
    tunnelName: '1# 沿脉',
    faceCount: 1210,
    vertexCount: 605,
    volume: 96.708,
    volumeBeforeMerge: 103.208,
    virtualVolume: 6.5,
    isClosed: true,
    isSelfIntersect: false,
    exitCheckPassed: false,
    status: 'ready',
    mergedTraverseIds: [1, 2],
    mergeRecord: { op: '3DUnion', vOverlap: 6.5, vUnion: 96.708 },
    validatedAt: '2026-11-24T03:00:00Z',
    version: 1,
    ...over,
  }
}

function exitRow(over: Record<string, unknown> = {}) {
  return {
    seq: 1,
    point: { e: -10, n: 0, z: 1000 },
    isFalseExit: false,
    status: 'pending',
    controlObjectId: null,
    distance: 0.002,
    angleDeg: 0.4,
    edgeCount: 24,
    neighborRef: 'section:K2-NEIGH#2',
    ...over,
  }
}

function exitResult(over: Record<string, unknown> = {}) {
  return {
    solidId: 51,
    exits: [],
    exitCheckPassed: false,
    trueCount: 0,
    falseCount: 0,
    warnings: [],
    ...over,
  }
}

/** 按可见文字找按钮（Vue Test Utils 不支持 Playwright 的 :has-text）。 */function buttonByText(wrapper: ReturnType<typeof mount>, text: string) {
  const hit = wrapper.findAll('button').find((b) => b.text().includes(text))
  if (!hit) throw new Error('找不到按钮：' + text)
  return hit
}

async function mountPage() {
  const wrapper = mount(SurveyTunnelPage)
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  vi.clearAllMocks()
  api.myMinesApi.mockResolvedValue({ items: [1] })
  api.listTraversesApi.mockResolvedValue([])
  api.listSolidsApi.mockResolvedValue({ items: [], total: 0 })
  api.listExitsApi.mockResolvedValue(exitResult())
})

describe('SurveyTunnelPage（PG-62）', () => {
  it('没有实体时给空态，并说清实体怎么来', async () => {
    const wrapper = await mountPage()
    expect(wrapper.text()).toContain('还没有巷道实体')
    expect(wrapper.text()).toContain('生成巷道实体')
  })

  it('断面不足 3 段的巷道不列入可选，且给出原因', async () => {
    api.listTraversesApi.mockResolvedValue([
      traverse({ id: 1, code: 'K1-够', sectionCount: 4 }),
      traverse({ id: 2, code: 'K2-不够', sectionCount: 2 }),
    ])
    const wrapper = await mountPage()

    const text = wrapper.text()
    expect(text).toContain('K1-够')
    expect(text).not.toContain('K2-不够 4 段')
    // 被挡住的巷道要报出编号，否则用户以为列表读失败了
    expect(text).toContain('另有 1 条巷道断面不足 3 段')
    expect(text).toContain('K2-不够')
  })

  it('一条可构体巷道都没有时，指向 PG-60 而不是留个空列表', async () => {
    api.listTraversesApi.mockResolvedValue([traverse({ sectionCount: 1 })])
    const wrapper = await mountPage()
    expect(wrapper.text()).toContain('没有可构体的巷道')
    expect(wrapper.text()).toContain('测量数据导入')
  })

  it('体积三列同屏：合并前 / 合并后 / 虚增量', async () => {
    api.listSolidsApi.mockResolvedValue({ items: [solid()], total: 1 })
    const wrapper = await mountPage()

    const text = wrapper.text()
    expect(text).toContain('S-1+2')
    expect(text).toContain('103.208') // 合并前
    expect(text).toContain('96.708') // 合并后
    expect(text).toContain('6.500') // 虚增
    // 占比也要给：6.5 m³ 单独看不出严重性，6.30% 才让人明白为什么必须合并
    expect(text).toContain('6.30%')
  })

  it('出口检查未通过必须显著提示禁止计量', async () => {
    api.listSolidsApi.mockResolvedValue({ items: [solid()], total: 1 })
    const wrapper = await mountPage()
    const text = wrapper.text()
    expect(text).toContain('出口检查未通过')
    expect(text).toContain('禁止进入岔口裁剪与计量')
  })

  it('闭合实体显示流形判据，不闭合显示禁止计量', async () => {
    api.listSolidsApi.mockResolvedValue({
      items: [solid({ id: 1, code: 'S-OK', isClosed: true }), solid({ id: 2, code: 'S-BAD', isClosed: false })],
      total: 2,
    })
    const wrapper = await mountPage()
    const text = wrapper.text()
    expect(text).toContain('闭合流形')
    // 选中第一行（默认选第一条），再点第二条验证不闭合文案
    const rows = wrapper.findAll('tbody tr')
    expect(rows.length).toBe(2)
    await rows[1].trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('不闭合，禁止计量')
  })

  it('提交时把勾选的巷道与参数原样带上（布尔值不能反）', async () => {
    api.listTraversesApi.mockResolvedValue([traverse({ id: 7, code: 'K1-提交', sectionCount: 5 })])
    api.buildSolidsApi.mockResolvedValue({
      taskId: 900,
      solidIds: [51],
      skipped: [],
      warnings: [],
    })
    api.getTaskApi.mockResolvedValue({
      id: 900,
      status: 'succeeded',
      progress: 100,
      stage: '完成',
      errorCode: null,
      errorMessage: '',
      resultRef: null,
    })

    const wrapper = await mountPage()
    await buttonByText(wrapper, '生成巷道实体').trigger('click')
    await flushPromises()

    expect(api.buildSolidsApi).toHaveBeenCalledTimes(1)
    const body = api.buildSolidsApi.mock.calls[0][1]
    expect(body.traverseIds).toEqual([7])
    // 合并默认开、出口检查默认开：这两个默认值错了会直接影响算量口径。
    // 出口检查在 M5-5 实现之前默认关（勾了也只回一句"尚未实现"），E07 接上之后
    // 默认必须开——不跑检查的实体 exit_check_passed 永远是 false，用户卡在
    // 岔口裁剪那一步才发现，绕一大圈。
    expect(body.mergeCrossing).toBe(true)
    expect(body.checkExits).toBe(true)
  })

  it('提交回执里的 warning 要显示出来（不能只回一句"已提交"）', async () => {
    api.listTraversesApi.mockResolvedValue([traverse({ id: 7, sectionCount: 5 })])
    api.buildSolidsApi.mockResolvedValue({
      taskId: 901,
      solidIds: [51],
      skipped: [],
      warnings: ['出口检查（BR-31）尚未在本批实现'],
    })
    api.getTaskApi.mockResolvedValue({
      id: 901,
      status: 'running',
      progress: 30,
      stage: '蒙皮 1/1',
      errorCode: null,
      errorMessage: '',
      resultRef: null,
    })

    const wrapper = await mountPage()
    await buttonByText(wrapper, '生成巷道实体').trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('提交回执')
    expect(wrapper.text()).toContain('出口检查（BR-31）尚未在本批实现')
  })

  it('出口清单把判定依据显示出来（只给"假出口"三个字，用户不知道怎么修）', async () => {
    api.listSolidsApi.mockResolvedValue({ items: [solid()], total: 1 })
    api.listExitsApi.mockResolvedValue(
      exitResult({
        exits: [
          exitRow({ seq: 1, isFalseExit: false }),
          exitRow({
            seq: 2,
            isFalseExit: true,
            distance: 1.87,
            angleDeg: 12.4,
            edgeCount: 24,
            neighborRef: '',
            reason: '邻域 0.5 m 内没有相邻巷道断面或井筒',
          }),
        ],
        trueCount: 1,
        falseCount: 1,
      }),
    )

    const wrapper = await mountPage()
    const text = wrapper.text()
    expect(text).toContain('出口检查')
    expect(text).toContain('真 1')
    expect(text).toContain('假 1')
    // 判定依据必须逐项给出：沿走向偏离、夹角、边数、找到的邻居。
    // 措辞是「沿走向偏离」而不是「距中线」：距离指端面在走向上的位置偏差，
    // 断面形心相对中线的偏心是另一个数（offset），两者混用会让人以为断面画歪了。
    expect(text).toContain('沿走向偏离 1.870 m')
    expect(text).toContain('夹角 12.4°')
    expect(text).toContain('24 条边')
    expect(text).toContain('section:K2-NEIGH#2')
    expect(text).toContain('邻域 0.5 m 内没有相邻巷道断面或井筒')
    // 闸门没开要明说
    expect(text).toContain('闸门未开')
  })

  it('假出口不给控制线就点确认按钮是灰的（省掉一次注定被拒的往返）', async () => {
    api.listSolidsApi.mockResolvedValue({ items: [solid()], total: 1 })
    api.listExitsApi.mockResolvedValue(
      exitResult({ exits: [exitRow({ seq: 1, isFalseExit: true })], falseCount: 1 }),
    )

    const wrapper = await mountPage()
    // 只有一个出口，watch 会自动选中它
    const confirmBtn = buttonByText(wrapper, '确认')
    expect(confirmBtn.attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('假出口必须先填控制线对象 ID')
  })

  it('真出口可以直接确认，确认后闸门打开', async () => {
    api.listSolidsApi.mockResolvedValue({ items: [solid()], total: 1 })
    api.listExitsApi.mockResolvedValue(exitResult({ exits: [exitRow({ seq: 1 })], trueCount: 1 }))
    api.confirmExitsApi.mockResolvedValue(
      exitResult({
        exits: [exitRow({ seq: 1, status: 'confirmed' })],
        exitCheckPassed: true,
        trueCount: 1,
      }),
    )

    const wrapper = await mountPage()
    await buttonByText(wrapper, '确认').trigger('click')
    await flushPromises()

    expect(api.confirmExitsApi).toHaveBeenCalledTimes(1)
    const [, , items] = api.confirmExitsApi.mock.calls[0]
    expect(items[0].seq).toBe(1)
    expect(items[0].decision).toBe('confirmed')
    // 真出口不带控制线：带了后端会去查一个不存在的对象
    expect(items[0].controlObjectId).toBeUndefined()
  })
})
