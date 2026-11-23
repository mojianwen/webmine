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
   * 版面约定：三维在页面头部，孔口信息在它下面。
   *
   * 为什么值得写条用例：这不是"个人审美"而是有理由的版面——
   * 先给空间形态、再给数字，用户对坐标/方位/倾角的判断会快得多；
   * 反过来先读 8 个数字，注意力已经被数字分散了。改顺序的人未必知道这个理由，
   * 所以用 DOM 顺序把它钉住（顺带防止"三维被塞到某个 tab 里"这类退化）。
   */
  it('三维排在孔口信息之前（DOM 顺序，不是靠文字位置）', async () => {
    const { wrapper } = await mountAt('7')

    const scene = wrapper.findComponent(HoleTrajectory3D)
    expect(scene.exists()).toBe(true)

    const head = wrapper.findAll('h3').find((el) => el.text().includes('孔口信息'))
    expect(head).toBeTruthy()

    // 用 compareDocumentPosition 而不是 indexOf：页头描述里也有"孔口信息"四个字，
    // 按文本找位置会被它带偏，测了个假。
    const pos = scene.element.compareDocumentPosition(head!.element)
    expect(pos & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('二维表格都还在：轨迹推算 / 测斜 / 样品（换布局不能顺手动掉内容）', async () => {
    const { wrapper } = await mountAt('7')
    const text = wrapper.text()

    expect(text).toContain('轨迹推算')
    expect(text).toContain('测斜')
    expect(text).toContain('样品')
  })
})
