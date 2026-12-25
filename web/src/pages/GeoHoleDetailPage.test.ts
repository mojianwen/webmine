import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import GeoHoleDetailPage from './GeoHoleDetailPage.vue'
import HoleTrajectory3D from '../components/HoleTrajectory3D.vue'
import { useSession } from '../stores/session'

/**
 * 单孔详情（PG-22）测试。
 *
 * 这里锁的是一个真实线上 bug：PG-22 的 path 是 /geo/holes/:id，路由表没标 hidden 时
 * 侧边栏会把它渲染成菜单入口，点进去 params.id 就是字面量 ':id'，前端 Number() 得 NaN、
 * 后端按正整数解析回 400「路径参数 id 必须是正整数」。
 *
 * 所以两条边界：
 *   ① id 不是正整数时不发请求，直接说明"从哪儿进来"；
 *   ② id 正常时用数字去请求详情与轨迹。
 */
const api = vi.hoisted(() => ({
  getHoleDetailApi: vi.fn(),
  getHoleTrajectoryApi: vi.fn(),
  listDatasetsApi: vi.fn(),
  upsertHoleApi: vi.fn(),
  myMinesApi: vi.fn(),
}))

vi.mock('../api/geo', () => ({
  getHoleDetailApi: api.getHoleDetailApi,
  getHoleTrajectoryApi: api.getHoleTrajectoryApi,
  listDatasetsApi: api.listDatasetsApi,
  upsertHoleApi: api.upsertHoleApi,
  listHolesApi: vi.fn(),
  createDatasetApi: vi.fn(),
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

function dataset() {
  return {
    id: 1,
    mineId: 1,
    code: 'DB-01',
    name: '主矿钻孔库',
    datasetType: 'drillhole',
    elementCodes: ['Au'],
    primaryElement: null,
    currentVersionId: null,
    collarCount: 1,
    sampleCount: 5,
    totalLength: 100,
    createdAt: '2026-01-01T00:00:00+08:00',
    updatedAt: '2026-01-01T00:00:00+08:00',
    version: 1,
    remark: null,
  }
}

function detail() {
  return {
    hole: {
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
    },
    surveys: [],
    samples: [],
  }
}

/** 用指定 id 挂载页面（id 传 ':id' 即复现旧菜单点进来的情况） */
async function mountAt(id: string) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/geo/holes', name: 'geo-holes', component: { template: '<div />' } },
      { path: '/geo/holes/:id', name: 'geo-hole-detail', component: { template: '<div />' } },
    ],
  })
  router.push({ name: 'geo-hole-detail', params: { id } })
  await router.isReady()

  const wrapper = mount(GeoHoleDetailPage, {
    global: { plugins: [router], stubs: { teleport: true } },
  })
  await flushPromises()
  return { wrapper, router }
}

beforeEach(() => {
  useSession().user = {
    id: 1,
    name: '老莫',
    permissions: ['geo:hole:read', 'geo:hole:create'],
  }
  api.myMinesApi.mockReset().mockResolvedValue({ items: [1] })
  api.listDatasetsApi.mockReset().mockResolvedValue({ items: [dataset()] })
  api.getHoleDetailApi.mockReset().mockResolvedValue(detail())
  api.getHoleTrajectoryApi.mockReset().mockResolvedValue({ method: 'min_curvature', points: [] })
})

describe('单孔详情', () => {
  it('id 不是正整数时不发请求，直接提示从钻孔库进入', async () => {
    const { wrapper } = await mountAt(':id')

    // 关键回归：不再把 NaN 打给后端（那必然 400「路径参数 id 必须是正整数」）
    expect(api.getHoleDetailApi).not.toHaveBeenCalled()
    expect(api.getHoleTrajectoryApi).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('缺少钻孔 ID')
    expect(wrapper.text()).toContain('钻孔库总览')
  })

  it('id 正常时用数字请求详情与轨迹', async () => {
    const { wrapper } = await mountAt('7')

    expect(api.getHoleDetailApi).toHaveBeenCalledWith(1, 7)
    expect(api.getHoleTrajectoryApi).toHaveBeenCalledWith(1, 7)
    expect(wrapper.text()).toContain('ZK-001')
  })

  /**
   * 版面约定：三维轨迹与孔口信息用两个页签切换，默认显示三维。
   *
   * 之前两块上下堆叠，逼得整页上下滚动；改成页签后页面锁一屏（lg:h-full + overflow-hidden），
   * 三维占满剩余高度，孔口信息与二维表在页签内独立滚动。
   */
  it('三维轨迹与孔口信息用两个页签切换，默认显示三维', async () => {
    const { wrapper } = await mountAt('7')

    const tabs = wrapper.findAll('[role="tab"]')
    expect(tabs.map((t) => t.text())).toEqual(['三维轨迹', '孔口信息'])
    expect(tabs[0]!.attributes('aria-selected')).toBe('true')

    const scene = wrapper.findComponent(HoleTrajectory3D)
    expect(scene.exists()).toBe(true)
    const scenePanel = scene.element.parentElement as HTMLElement
    expect(scenePanel.style.display).not.toBe('none')

    const infoHead = wrapper.findAll('h3').find((el) => el.text().includes('孔口信息'))
    expect(infoHead).toBeTruthy()
    const infoPanel = infoHead!.element.closest('.overflow-y-auto') as HTMLElement
    expect(infoPanel).toBeTruthy()
    expect(infoPanel.style.display).toBe('none')

    await tabs[1]!.trigger('click')
    expect(tabs[1]!.attributes('aria-selected')).toBe('true')
    expect(scenePanel.style.display).toBe('none')
    expect(infoPanel.style.display).not.toBe('none')
  })

  it('二维表格都还在：轨迹推算 / 测斜 / 样品（换布局不能顺手动掉内容）', async () => {
    // 轨迹块只在有轨迹点时渲染；给一个点，让「轨迹推算」来自真正的区块标题，
    // 而不是靠页头描述文本里恰好有这几个字蒙对
    api.getHoleTrajectoryApi.mockResolvedValue({
      method: 'min_curvature',
      points: [{ e: 452000, n: 3000000, z: 100 }],
    })
    const { wrapper } = await mountAt('7')
    const text = wrapper.text()

    expect(text).toContain('轨迹推算')
    expect(text).toContain('测斜')
    expect(text).toContain('样品')
  })
})
