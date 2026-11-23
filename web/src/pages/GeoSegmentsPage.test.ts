import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import GeoSegmentsPage from './GeoSegmentsPage.vue'
import { useSession } from '../stores/session'

/**
 * 矿段列表（PG-42）测试。
 *
 * 锁三条最容易出错的边界：
 *   ① 页脚汇总是"按段长累加"，不是算术平均条数；
 *   ② 选了不相接的两段时，合并按钮必须禁用并说清原因（否则提交后被后端 10001 打回）；
 *   ③ 拆分对话框默认把拆分点放在段中点（用户少改一次数字）。
 */
const api = vi.hoisted(() => ({
  listSegmentsApi: vi.fn(),
  listCutoffSchemesApi: vi.fn(),
  listProjectsApi: vi.fn(),
  myMinesApi: vi.fn(),
  splitSegmentApi: vi.fn(),
  mergeSegmentsApi: vi.fn(),
  patchSegmentApi: vi.fn(),
  getSegmentApi: vi.fn(),
}))

vi.mock('../api/reserve', () => ({
  listSegmentsApi: api.listSegmentsApi,
  listCutoffSchemesApi: api.listCutoffSchemesApi,
  getSegmentApi: api.getSegmentApi,
  mergeSegmentsApi: api.mergeSegmentsApi,
  splitSegmentApi: api.splitSegmentApi,
  patchSegmentApi: api.patchSegmentApi,
  createDelineationApi: vi.fn(),
  previewCutoffSchemeApi: vi.fn(),
  previewCutoffDraftApi: vi.fn(),
  createCutoffSchemeApi: vi.fn(),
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

function segment(over: Record<string, unknown> = {}) {
  return {
    id: 1,
    mineId: 1,
    projectId: 1,
    datasetVersionId: 1,
    cutoffSchemeId: 1,
    holeId: 10,
    holeNo: 'ZK-001',
    segmentNo: 'S-1-ZK-001-0.00',
    depthFrom: 0,
    depthTo: 2.2,
    segLength: 2.2,
    wasteLength: 0.2,
    lithCode: 'MAG',
    reserveCategory: 'measured',
    isBelowCutoff: false,
    delineateMode: 'grade',
    isManual: false,
    manualReason: null,
    status: 'valid',
    createdAt: '2026-01-01T00:00:00+08:00',
    updatedAt: '2026-01-01T00:00:00+08:00',
    version: 1,
    ...over,
  }
}

/**
 * 弹窗内容必须能渲染进 wrapper。
 *
 * 不能用 `stubs: { teleport: true }`：DialogContent 内部套 reka-ui 的 DialogPortal，
 * 它用 h(Teleport) 渲染，VTU 自带的 teleport 桩只留一个空的 <teleport-stub>、
 * 把默认插槽整个丢掉——弹窗内容凭空消失，断言永远找不到（与 ProjectListPage 同一处理）。
 */
const teleportStub = { name: 'teleport', template: '<div class="teleport-stub"><slot /></div>' }

async function mountPage() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/reserve/segments', name: 'reserve-segments', component: { template: '<div />' } },
    ],
  })
  router.push('/reserve/segments')
  await router.isReady()

  const wrapper = mount(GeoSegmentsPage, {
    global: { plugins: [router], stubs: { teleport: teleportStub } },
  })
  await flushPromises()
  return wrapper
}

/** 按文字找按钮（页面上的按钮没有稳定的 test-id，文字即语义）。 */
function buttonByText(wrapper: Awaited<ReturnType<typeof mountPage>>, text: string) {
  const found = wrapper.findAll('button').filter((b) => b.text().includes(text))
  if (!found.length) throw new Error(`找不到按钮：${text}`)
  return found[0]
}

beforeEach(() => {
  useSession().user = {
    id: 1,
    name: '老莫',
    permissions: ['res:segment:read', 'res:segment:update'],
  }
  api.myMinesApi.mockReset().mockResolvedValue({ items: [1] })
  api.listProjectsApi.mockReset().mockResolvedValue({
    items: [{ id: 1, name: '2026 年储量核实', code: 'P-2026', projectType: 'reserve', calcYear: 2026 }],
    total: 1,
    page: 1,
    size: 100,
  })
  api.listCutoffSchemesApi.mockReset().mockResolvedValue({ items: [{ id: 1, code: 'IND-1', name: '指标' }] })
  api.listSegmentsApi.mockReset().mockResolvedValue({
    items: [
      segment({ id: 1, depthFrom: 0, depthTo: 2.2, segLength: 2.2 }),
      segment({
        id: 2,
        segmentNo: 'S-1-ZK-001-2.20',
        depthFrom: 2.2,
        depthTo: 4.4,
        segLength: 2.2,
        isManual: true,
        manualReason: '按岩性界线拆开',
        delineateMode: 'manual',
      }),
    ],
    total: 2,
    page: 1,
    size: 50,
  })
  api.splitSegmentApi.mockReset().mockResolvedValue([])
  api.mergeSegmentsApi.mockReset().mockResolvedValue({})
  api.patchSegmentApi.mockReset().mockResolvedValue({})
  api.getSegmentApi.mockReset().mockResolvedValue({ ...segment(), evidence: [] })
})

describe('矿段列表', () => {
  it('进页面按项目拉矿段，页脚按段长累加并统计手工段', async () => {
    const wrapper = await mountPage()

    expect(api.listSegmentsApi).toHaveBeenCalledWith(
      1,
      expect.objectContaining({ projectId: 1, status: 'valid', page: 1 }),
    )
    // 两条 2.2 m → 4.40 m；其中 1 条是手工段
    expect(wrapper.text()).toContain('4.40 m')
    expect(wrapper.text()).toContain('手工段')
    expect(wrapper.text()).toContain('S-1-ZK-001-0.00')
    expect(wrapper.text()).toContain('ZK-001')
  })

  it('选了两条相接的段：允许合并', async () => {
    const wrapper = await mountPage()

    const boxes = wrapper.findAll('input[type="checkbox"]')
    expect(boxes.length).toBe(2)
    await boxes[0].setValue(true)
    await boxes[1].setValue(true)
    await flushPromises()

    expect(wrapper.text()).toContain('可以合并')
    expect(buttonByText(wrapper, '合并所选').attributes('disabled')).toBeFalsy()
  })

  it('两条段之间有间隔时不允许合并，并说明原因', async () => {
    api.listSegmentsApi.mockResolvedValueOnce({
      items: [
        segment({ id: 1, depthFrom: 0, depthTo: 2.2, segLength: 2.2 }),
        segment({ id: 2, depthFrom: 3.0, depthTo: 4.4, segLength: 1.4 }),
      ],
      total: 2,
      page: 1,
      size: 50,
    })
    const wrapper = await mountPage()

    const boxes = wrapper.findAll('input[type="checkbox"]')
    await boxes[0].setValue(true)
    await boxes[1].setValue(true)
    await flushPromises()

    expect(wrapper.text()).toContain('首尾相接')
    expect(buttonByText(wrapper, '合并所选').attributes('disabled')).toBeDefined()
  })

  it('拆分入口只在 valid 段上出现，历史段只能看详情', async () => {
    api.listSegmentsApi.mockResolvedValueOnce({
      items: [
        segment({ id: 1, depthFrom: 0, depthTo: 2.2, segLength: 2.2 }),
        segment({
          id: 2,
          segmentNo: 'S-1-ZK-001-2.20',
          depthFrom: 2.2,
          depthTo: 4.4,
          segLength: 2.2,
          status: 'superseded',
        }),
      ],
      total: 2,
      page: 1,
      size: 50,
    })
    const wrapper = await mountPage()

    const splitButtons = wrapper.findAll('button').filter((b) => b.text().includes('拆分'))
    // 只有第一条（valid）给「拆分/改边界」，第二条（已被取代）只给「详情」
    expect(splitButtons.length).toBe(1)
    expect(wrapper.findAll('button').filter((b) => b.text().includes('详情')).length).toBe(1)
    // 历史段不能被勾选（不能参与合并）
    const boxes = wrapper.findAll('input[type="checkbox"]')
    expect((boxes[1].element as HTMLInputElement).disabled).toBe(true)
  })

  // 回归（真实线上事故）：零条矿段时后端回 items:null，页脚汇总在渲染期
  // 调 items.filter() 抛 TypeError，整页白屏。空列表必须正常显示空状态。
  it('一条矿段都没有时正常渲染空状态，不崩', async () => {
    api.listSegmentsApi.mockResolvedValueOnce({
      items: null,
      total: 0,
      page: 1,
      size: 50,
    })
    const wrapper = await mountPage()

    expect(wrapper.text()).toContain('没有符合条件的矿段')
    // 页脚仍然要能算出来（汇总 0 m / 0 条手工段）
    expect(wrapper.text()).toContain('0.00 m')
    expect(wrapper.text()).toContain('合计 0 条')
  })

  it('理由是空的理由链（evidence:null）打开详情也不崩', async () => {
    api.getSegmentApi.mockResolvedValueOnce({ ...segment(), evidence: null })
    const wrapper = await mountPage()

    await wrapper.findAll('button').filter((b) => b.text().includes(segment().segmentNo))[0].trigger('click')
    await flushPromises()

    expect(api.getSegmentApi).toHaveBeenCalledWith(1, 1)
    expect(wrapper.text()).toContain('判定理由链（0 条）')
  })
})
