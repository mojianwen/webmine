import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import GeoHolesPage from './GeoHolesPage.vue'
import { useSession } from '../stores/session'

/**
 * 钻孔库总览（PG-20）测试。
 *
 * 三条边界：
 *   ① 进页面先取矿山，再拉数据集，选中第一个钻孔库后拉钻孔；
 *   ② 没有钻孔库时给"新建钻孔库"引导（有权限才给按钮）；
 *   ③ 钻孔行点击跳到单孔详情（PG-22）。
 */
const api = vi.hoisted(() => ({
  listHolesApi: vi.fn(),
  listDatasetsApi: vi.fn(),
  createDatasetApi: vi.fn(),
  myMinesApi: vi.fn(),
}))

vi.mock('../api/geo', () => ({
  listHolesApi: api.listHolesApi,
  listDatasetsApi: api.listDatasetsApi,
  createDatasetApi: api.createDatasetApi,
  getHoleDetailApi: vi.fn(),
  getHoleTrajectoryApi: vi.fn(),
  upsertHoleApi: vi.fn(),
  listFieldMappingsApi: vi.fn(),
  createFieldMappingApi: vi.fn(),
}))

vi.mock('../api/system', () => ({
  myMinesApi: api.myMinesApi,
  monitorSummary: vi.fn(),
  loginApi: vi.fn(),
  logoutApi: vi.fn(),
  meApi: vi.fn(),
  changePasswordApi: vi.fn(),
}))

function dataset(over: Record<string, unknown> = {}) {
  return {
    id: 1,
    mineId: 1,
    code: 'DB-01',
    name: '主矿钻孔库',
    datasetType: 'drillhole',
    elementCodes: ['Au', 'Ag'],
    primaryElement: null,
    currentVersionId: null,
    collarCount: 2,
    sampleCount: 10,
    totalLength: 200,
    createdAt: '2026-01-01T00:00:00+08:00',
    updatedAt: '2026-01-01T00:00:00+08:00',
    version: 1,
    remark: null,
    ...over,
  }
}

function hole(over: Record<string, unknown> = {}) {
  return {
    id: 7,
    mineId: 1,
    datasetId: 1,
    holeNo: 'ZK-001',
    holeType: 'vertical',
    collar: { e: 452000, n: 3000000, z: 100 },
    depthMax: 100,
    azimuth: 0,
    dip: -90,
    trajectoryMethod: 'min_curvature',
    drilledAt: '2026-01-01',
    finalLithCode: null,
    levelId: null,
    isOutOfRange: false,
    outOfRangeNote: null,
    dataVer: 1,
    createdAt: '2026-01-01T00:00:00+08:00',
    updatedAt: '2026-01-01T00:00:00+08:00',
    version: 1,
    ...over,
  }
}

function createTestRouter() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/geo/holes', name: 'geo-holes', component: { template: '<div />' } },
      { path: '/geo/holes/:id', name: 'geo-hole-detail', component: { template: '<div />' } },
      { path: '/geo/holes/mapping', name: 'geo-hole-mapping', component: { template: '<div />' } },
    ],
  })
  router.push('/geo/holes')
  return router
}

async function mountPage() {
  const router = createTestRouter()
  await router.isReady()
  const wrapper = mount(GeoHolesPage, {
    global: { plugins: [router], stubs: { teleport: true } },
  })
  await flushPromises()
  return { wrapper, router }
}

function buttonByText(wrapper: VueWrapper, text: string) {
  return wrapper.findAll('button').find((b) => b.text().includes(text))
}

beforeEach(() => {
  useSession().user = {
    id: 1,
    name: '老莫',
    permissions: ['geo:hole:read', 'geo:hole:create', 'geo:mapping:update'],
  }
  api.myMinesApi.mockReset().mockResolvedValue({ items: [1] })
  api.listDatasetsApi.mockReset().mockResolvedValue({ items: [dataset()] })
  api.listHolesApi.mockReset().mockResolvedValue({ items: [hole()], total: 1, page: 1, size: 20 })
  api.createDatasetApi.mockReset()
})

describe('钻孔库总览', () => {
  it('进页面先取矿山，再拉数据集，选中第一个库后拉钻孔', async () => {
    const { wrapper } = await mountPage()

    expect(api.myMinesApi).toHaveBeenCalledTimes(1)
    expect(api.listDatasetsApi).toHaveBeenCalledWith(1)
    expect(api.listHolesApi).toHaveBeenCalledWith(1, expect.objectContaining({ datasetId: 1 }))
    expect(wrapper.text()).toContain('ZK-001')
  })

  it('没有钻孔库时给"新建钻孔库"引导', async () => {
    api.listDatasetsApi.mockResolvedValue({ items: [] })
    const { wrapper } = await mountPage()

    expect(api.listHolesApi).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('还没有钻孔库')
    expect(buttonByText(wrapper, '新建钻孔库')).toBeTruthy()
  })

  it('钻孔行点击跳到单孔详情', async () => {
    const { wrapper, router } = await mountPage()
    const push = vi.spyOn(router, 'push')

    // 点钻孔行（TableRow 上有 cursor-pointer 且绑定 click）
    await wrapper.find('tbody tr').trigger('click')
    await flushPromises()

    expect(push).toHaveBeenCalledWith({ name: 'geo-hole-detail', params: { id: '7' } })
  })

  it('「建库与字段映射」按钮跳到 PG-21（该页已退出菜单，这里是唯一入口）', async () => {
    // 2026-11-29 菜单收敛后，PG-21 的入口只剩这一个按钮和一个错误提示跳转。
    // 按钮被删/跳错 = 字段映射方案页彻底无法进入，所以钉住它。
    const { wrapper, router } = await mountPage()
    const push = vi.spyOn(router, 'push')

    const btn = buttonByText(wrapper, '建库与字段映射')
    expect(btn, '总览页缺少「建库与字段映射」入口按钮').toBeTruthy()
    await btn!.trigger('click')

    expect(push).toHaveBeenCalledWith({ name: 'geo-hole-mapping' })
  })

  it('没有录入权限：不显示"录入钻孔"按钮', async () => {
    useSession().user = {
      id: 1,
      name: '老莫',
      permissions: ['geo:hole:read'],
    }
    const { wrapper } = await mountPage()

    expect(buttonByText(wrapper, '录入钻孔')).toBeUndefined()
    // 建库入口同样按 geo:mapping:update 收口，没权限就不给（否则点进去必 403）
    expect(buttonByText(wrapper, '建库与字段映射')).toBeUndefined()
  })
})

/**
 * 双视图（三维总览 / 列表）。
 *
 * jsdom 没有 WebGL，所以"默认三维"在这里必然回落到列表——这正是要钉的降级规则；
 * "切到三维能起来"则验证异步组件确实挂上了（它自己不取数，环境里没有 WebGL 就打住）。
 */
describe('钻孔库总览 · 双视图', () => {
  it('无 WebGL 环境默认回落列表（不给用户一个打不开的黑框）', async () => {
    const { wrapper } = await mountPage()
    expect(wrapper.find('tbody tr').exists()).toBe(true)
    expect(wrapper.text()).toContain('ZK-001')

    const three = buttonByText(wrapper, '三维总览')!
    const list = buttonByText(wrapper, '列表')!
    expect(list.attributes('aria-pressed')).toBe('true')
    expect(three.attributes('aria-pressed')).toBe('false')
  })

  it('切到三维：挂上三维视图并把视图写进 URL', async () => {
    const { wrapper, router } = await mountPage()
    await buttonByText(wrapper, '三维总览')!.trigger('click')
    await flushPromises() // router.replace 是异步的，先让它落地

    expect(router.currentRoute.value.query.view).toBe('3d')
    // 三维组件是异步的（内部还会懒加载 three）：等它真正挂上再断言，
    // 别用固定 sleep——第一次动态 import 要现场编译 SFC，耗时不确定。
    await vi.waitFor(() => expect(wrapper.text()).toContain('钻孔三维总览不可用'), {
      timeout: 5000,
      interval: 20,
    })
    expect(wrapper.find('tbody tr').exists()).toBe(false)
  })

  it('?view=list 直接进列表（可收藏/分享的视图状态）', async () => {
    const router = createTestRouter()
    router.push('/geo/holes?view=list')
    await router.isReady()
    const wrapper = mount(GeoHolesPage, {
      global: { plugins: [router], stubs: { teleport: true } },
    })
    await flushPromises()

    expect(wrapper.find('tbody tr').exists()).toBe(true)
    expect(buttonByText(wrapper, '列表')!.attributes('aria-pressed')).toBe('true')
    wrapper.unmount()
  })
})
