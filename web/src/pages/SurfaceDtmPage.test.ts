import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import SurfaceDtmPage from './SurfaceDtmPage.vue'
import { useSession } from '../stores/session'

/**
 * DTM 列表（PG-50）测试。
 *
 * 只钉一件事：**「新建 DTM」入口必须先于页面本身存活**。
 * 2026-11-29 起 PG-51 生成向导退出左侧菜单，本页这个按钮是它的唯一入口；
 * 按钮丢了，向导就成了「有页面、有权限、谁也进不去」的死代码。
 */
const api = vi.hoisted(() => ({
  listDtmsApi: vi.fn(),
  deleteDtmApi: vi.fn(),
  myMinesApi: vi.fn(),
}))

vi.mock('../api/surface', () => ({
  listDtmsApi: api.listDtmsApi,
  deleteDtmApi: api.deleteDtmApi,
}))

vi.mock('../api/system', () => ({
  myMinesApi: api.myMinesApi,
  monitorSummary: vi.fn(),
  loginApi: vi.fn(),
  logoutApi: vi.fn(),
  meApi: vi.fn(),
  changePasswordApi: vi.fn(),
}))

function dtm(over: Record<string, unknown> = {}) {
  return {
    id: 3,
    projectId: null,
    code: 'DTM-2026Q1',
    name: '一期地表',
    pointSetId: null,
    versionNo: 1,
    buildMethod: 'tin',
    pointCount: 1200,
    faceCount: 2380,
    chunkCount: 1,
    zMin: 90,
    zMax: 140,
    hasHole: false,
    holeNote: null,
    status: 'ready',
    area: 25000,
    createdAt: '2026-01-01T00:00:00+08:00',
    ...over,
  }
}

function buttonByText(wrapper: VueWrapper, text: string) {
  return wrapper.findAll('button').find((b) => b.text().includes(text))
}

async function mountPage() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/surface/dtm', name: 'surface-dtm', component: { template: '<div />' } },
      { path: '/surface/dtm/new', name: 'surface-dtm-new', component: { template: '<div />' } },
      { path: '/surface/dtm/:id', name: 'surface-dtm-detail', component: { template: '<div />' } },
    ],
  })
  router.push('/surface/dtm')
  await router.isReady()
  const wrapper = mount(SurfaceDtmPage, {
    global: { plugins: [router], stubs: { teleport: true } },
  })
  await flushPromises()
  return { wrapper, router }
}

beforeEach(() => {
  useSession().user = {
    id: 1,
    name: '老莫',
    permissions: ['surface:dtm:read', 'surface:dtm:run'],
  }
  api.myMinesApi.mockReset().mockResolvedValue({ items: [1] })
  // listDtmsApi 直接回数组（不是 { items }）：按分页包一层会让 v-for 迭代到
  // 一个"数组当行"的对象，测试看到的是满屏「未知 ——」，而不是断言失败。
  api.listDtmsApi.mockReset().mockResolvedValue([dtm()])
  api.deleteDtmApi.mockReset()
})

describe('DTM 列表 · 生成向导入口', () => {
  it('列表渲染出 DTM 后仍能看到「新建 DTM」按钮', async () => {
    const { wrapper } = await mountPage()
    expect(wrapper.text()).toContain('DTM-2026Q1')
    expect(buttonByText(wrapper, '新建 DTM'), 'PG-51 向导的唯一入口丢了').toBeTruthy()
  })

  it('点「新建 DTM」跳到生成向导（PG-51）', async () => {
    const { wrapper, router } = await mountPage()
    const push = vi.spyOn(router, 'push')

    await buttonByText(wrapper, '新建 DTM')!.trigger('click')

    expect(push).toHaveBeenCalledWith({ name: 'surface-dtm-new' })
  })

  it('空列表态也留着入口（首次使用没有 DTM，正是最需要构网的时候）', async () => {
    api.listDtmsApi.mockResolvedValue([])
    const { wrapper } = await mountPage()

    expect(wrapper.text()).toContain('还没有可用的 DTM')
    expect(buttonByText(wrapper, '新建 DTM')).toBeTruthy()
  })

  it('没有 surface:dtm:run：不显示「新建 DTM」（点进去也会被守卫拦）', async () => {
    useSession().user = { id: 1, name: '老莫', permissions: ['surface:dtm:read'] }
    const { wrapper } = await mountPage()

    expect(buttonByText(wrapper, '新建 DTM')).toBeUndefined()
  })
})
