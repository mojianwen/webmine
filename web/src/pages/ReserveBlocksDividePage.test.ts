import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import ReserveBlocksDividePage from './ReserveBlocksDividePage.vue'
import { useSession } from '../stores/session'

/**
 * 块段划分工作台（PG-43）测试。
 *
 * 锁四条最容易出错的边界：
 *   ① 页脚面积按块累加、待计算条数单独数（划分完没算的必须能一眼看出）；
 *   ② 粘贴坐标不合法时，提交按钮必须禁掉并指出第几行——不能等后端 10001 再猜；
 *   ③ 一个块段都不够合并时，界面要说"至少 2 个"，而不是让用户点了再被打回；
 *   ④ 弹窗内容能渲染进 wrapper（teleport 桩必须保留插槽，见下方说明）。
 */
const api = vi.hoisted(() => ({
  listBlocksApi: vi.fn(),
  listSegmentsApi: vi.fn(),
  listProjectsApi: vi.fn(),
  myMinesApi: vi.fn(),
  divideBlocksApi: vi.fn(),
  mergeBlocksApi: vi.fn(),
  splitBlockApi: vi.fn(),
}))

vi.mock('../api/reserve', () => ({
  listBlocksApi: api.listBlocksApi,
  listSegmentsApi: api.listSegmentsApi,
  divideBlocksApi: api.divideBlocksApi,
  mergeBlocksApi: api.mergeBlocksApi,
  splitBlockApi: api.splitBlockApi,
  listCutoffSchemesApi: vi.fn(),
  getSegmentApi: vi.fn(),
  mergeSegmentsApi: vi.fn(),
  splitSegmentApi: vi.fn(),
  patchSegmentApi: vi.fn(),
  createDelineationApi: vi.fn(),
  previewCutoffSchemeApi: vi.fn(),
  previewCutoffDraftApi: vi.fn(),
  createCutoffSchemeApi: vi.fn(),
  calcBlocksApi: vi.fn(),
  getBlockCalcApi: vi.fn(),
  listCalcChainsApi: vi.fn(),
  getCalcChainApi: vi.fn(),
}))

vi.mock('../api/project', () => ({
  listProjectsApi: api.listProjectsApi,
}))

vi.mock('../api/system', () => ({
  myMinesApi: api.myMinesApi,
  monitorSummary: vi.fn(),
  loginApi: vi.fn(),
  logoutApi: vi.fn(),
  meApi: vi.fn(),
  changePasswordApi: vi.fn(),
}))

function block(over: Record<string, unknown> = {}) {
  return {
    id: 1,
    mineId: 1,
    projectId: 1,
    segmentId: 5,
    blockNo: 'B-1',
    blockName: null,
    areaHorizontal: 100,
    areaVertical: null,
    areaTrue: null,
    reserveCategory: 'measured',
    sourceMode: 'manual',
    levelId: null,
    exploreLine: null,
    holeCount: 2,
    isExtrapolated: false,
    calcStatus: 'pending',
    createdAt: '2026-01-01T00:00:00+08:00',
    updatedAt: '2026-01-01T00:00:00+08:00',
    version: 1,
    remark: null,
    boundary: 'POLYGON((0 0, 10 0, 10 10, 0 10, 0 0))',
    segmentNo: 'SEG-B01',
    levelCode: null,
    ...over,
  }
}

/**
 * 弹窗内容必须能渲染进 wrapper。
 *
 * 不能用 `stubs: { teleport: true }`：DialogContent 内部套 reka-ui 的 DialogPortal，
 * 它用 h(Teleport) 渲染，VTU 自带的 teleport 桩只留一个空的 <teleport-stub>、
 * 把默认插槽整个丢掉——弹窗内容凭空消失，断言永远找不到。
 */
const teleportStub = { name: 'teleport', template: '<div class="teleport-stub"><slot /></div>' }

async function mountPage() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/reserve/blocks/divide', name: 'reserve-blocks-divide', component: { template: '<div />' } },
    ],
  })
  router.push('/reserve/blocks/divide')
  await router.isReady()

  const wrapper = mount(ReserveBlocksDividePage, {
    global: { plugins: [router], stubs: { teleport: teleportStub } },
  })
  await flushPromises()
  return wrapper
}

function buttonByText(wrapper: Awaited<ReturnType<typeof mountPage>>, text: string) {
  const found = wrapper.findAll('button').filter((b) => b.text().includes(text))
  if (!found.length) throw new Error(`找不到按钮：${text}`)
  return found[0]
}

beforeEach(() => {
  useSession().user = {
    id: 1,
    name: '老莫',
    permissions: ['res:block:read', 'res:block:run'],
  }
  api.myMinesApi.mockReset().mockResolvedValue({ items: [1] })
  api.listProjectsApi.mockReset().mockResolvedValue({
    items: [{ id: 1, name: '2026 年储量核实', code: 'P-2026', projectType: 'reserve', calcYear: 2026 }],
    total: 1,
    page: 1,
    size: 100,
  })
  api.listSegmentsApi.mockReset().mockResolvedValue({
    items: [{ id: 5, segmentNo: 'SEG-B01', holeNo: 'ZK-B01', segLength: 4 }],
    total: 1,
    page: 1,
    size: 200,
  })
  api.listBlocksApi.mockReset().mockResolvedValue({
    items: [
      block({ id: 1, blockNo: 'B-1', areaHorizontal: 100, calcStatus: 'pending' }),
      block({ id: 2, blockNo: 'B-2', areaHorizontal: 50.5, calcStatus: 'calculated' }),
    ],
    total: 2,
    page: 1,
    size: 200,
  })
  api.divideBlocksApi.mockReset().mockResolvedValue({
    blockIds: [3],
    blockNos: ['B-3'],
    created: 1,
    totalArea: 100,
    areas: [{ blockId: 3, blockNo: 'B-3', area: 100 }],
    coverage: { targetArea: 100, sumArea: 100, blockCount: 1, diff: 0, diffRate: 0, tolerance: 0.001, passed: true },
    warnings: [],
  })
  api.mergeBlocksApi.mockReset().mockResolvedValue(block({ id: 9, blockNo: 'B-MERGED', areaHorizontal: 150.5 }))
  api.splitBlockApi.mockReset().mockResolvedValue({ items: [block({ id: 10 }), block({ id: 11 })] })
})

describe('块段划分工作台', () => {
  it('进页面按项目拉块段，页脚按块累加面积并数出待计算条数', async () => {
    const wrapper = await mountPage()

    expect(api.listBlocksApi).toHaveBeenCalledWith(1, expect.objectContaining({ projectId: 1, size: 200 }))
    // 100 + 50.5 = 150.5 m²；其中 1 条 pending
    const footer = wrapper.text()
    expect(footer).toContain('150.50')
    expect(footer).toContain('待计算')
    expect(wrapper.text()).toContain('B-1')
    expect(wrapper.text()).toContain('B-2')
  })

  it('只选 1 个块段时说明「至少选择 2 个块段」，不给含糊提示', async () => {
    const wrapper = await mountPage()

    const boxes = wrapper.findAll('input[type="checkbox"]')
    expect(boxes.length).toBeGreaterThan(0)
    await boxes[0].setValue(true)
    await flushPromises()

    expect(wrapper.text()).toContain('至少选择 2 个块段')
  })

  it('粘贴坐标不合法时点出第几行，且提交按钮禁用', async () => {
    const wrapper = await mountPage()

    await buttonByText(wrapper, '手工划块').trigger('click')
    await flushPromises()

    const ta = wrapper.find('textarea')
    expect(ta.exists()).toBe(true)

    // 第 2 行的东坐标不是数字
    await ta.setValue('0,0\nxx,5\n10,10')
    await flushPromises()
    expect(wrapper.text()).toContain('第 2 行')

    const submit = buttonByText(wrapper, '提交划分')
    expect(submit.attributes('disabled')).toBeDefined()

    // 改成合法三边形后可以提交
    await ta.setValue('0,0\n10,0\n10,10')
    await flushPromises()
    expect(wrapper.text()).toContain('已识别 3 个顶点')
    expect(buttonByText(wrapper, '提交划分').attributes('disabled')).toBeUndefined()
  })

  it('提交成功后回显覆盖校验结论', async () => {
    const wrapper = await mountPage()

    await wrapper.findAll('input[type="checkbox"]')
    await buttonByText(wrapper, '手工划块').trigger('click')
    await flushPromises()
    await wrapper.find('textarea').setValue('0,0\n10,0\n10,10')
    await flushPromises()

    await buttonByText(wrapper, '提交划分').trigger('click')
    await flushPromises()

    expect(api.divideBlocksApi).toHaveBeenCalledWith(
      1,
      expect.objectContaining({ projectId: 1, sourceMode: 'manual' }),
    )
    // 目标面积这次没填（batch.targetArea 默认 0），所以覆盖校验信息来自返回体
    expect(wrapper.text()).toContain('覆盖通过')
  })

  it('没有块段时给出「先划块」的引导，而不是空白表格', async () => {
    api.listBlocksApi.mockResolvedValue({ items: [], total: 0, page: 1, size: 200 })
    const wrapper = await mountPage()

    expect(wrapper.text()).toContain('还没有块段')
    expect(wrapper.text()).toContain('手工划块')
  })
})
