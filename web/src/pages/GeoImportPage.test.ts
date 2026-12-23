import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import GeoImportPage from './GeoImportPage.vue'
import { useSession } from '../stores/session'

/**
 * 批量导入（PG-23）来源覆盖测试。
 *
 * 2026-11-29 「CAD 导入」「CASS 点位导入」退出左侧菜单，能力全部落在本页的
 * 「数据来源」切换上。也就是说：这三个按钮就是 CAD / CASS 的唯一入口。
 * 按钮没了，两种导入方式就真的没了——比菜单少一项严重得多，所以钉在这里。
 */
const api = vi.hoisted(() => ({
  createImportApi: vi.fn(),
  importWorkbookApi: vi.fn(),
  inspectExcelApi: vi.fn(),
  listDatasetsApi: vi.fn(),
  listFieldMappingsApi: vi.fn(),
  listImportsApi: vi.fn(),
  myMinesApi: vi.fn(),
}))

vi.mock('../api/geo', () => ({
  createImportApi: api.createImportApi,
  importWorkbookApi: api.importWorkbookApi,
  inspectExcelApi: api.inspectExcelApi,
  listDatasetsApi: api.listDatasetsApi,
  listFieldMappingsApi: api.listFieldMappingsApi,
  listImportsApi: api.listImportsApi,
}))

vi.mock('../api/system', () => ({
  myMinesApi: api.myMinesApi,
  monitorSummary: vi.fn(),
  loginApi: vi.fn(),
  logoutApi: vi.fn(),
  meApi: vi.fn(),
  changePasswordApi: vi.fn(),
}))

function buttonByText(wrapper: VueWrapper, text: string) {
  return wrapper.findAll('button').find((b) => b.text().includes(text))
}

async function mountPage(initial = '/geo/import') {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/geo/import', name: 'geo-import', component: { template: '<div />' } },
      { path: '/geo/import/cad', name: 'geo-import-cad', component: { template: '<div />' } },
      { path: '/geo/import/cass', name: 'geo-import-cass', component: { template: '<div />' } },
    ],
  })
  router.push(initial)
  await router.isReady()
  const wrapper = mount(GeoImportPage, {
    global: { plugins: [router], stubs: { teleport: true } },
  })
  await flushPromises()
  return { wrapper, router }
}

beforeEach(() => {
  useSession().user = { id: 1, name: '老莫', permissions: ['geo:import:run'] }
  api.myMinesApi.mockReset().mockResolvedValue({ items: [1] })
  api.listDatasetsApi.mockReset().mockResolvedValue({
    items: [{ id: 1, code: 'DB-01', name: '主矿钻孔库', datasetType: 'drillhole' }],
  })
  api.listFieldMappingsApi.mockReset().mockResolvedValue({ items: [] })
  api.listImportsApi.mockReset().mockResolvedValue({ items: [] })
  api.createImportApi.mockReset()
  api.inspectExcelApi.mockReset()
})

describe('批量导入 · 数据来源覆盖 Excel / CAD / CASS', () => {
  it('三个来源按钮都在（取代已摘掉的 CAD、CASS 两个菜单）', async () => {
    const { wrapper } = await mountPage()

    for (const label of ['Excel 表格', 'CAD 图纸', 'CASS 点位']) {
      expect(buttonByText(wrapper, label), `缺少数据来源「${label}」`).toBeTruthy()
    }
  })

  it('选「CAD 图纸」：上传区改收 DXF，且不走 Excel 的「映射」步', async () => {
    const { wrapper } = await mountPage()

    await buttonByText(wrapper, 'CAD 图纸')!.trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('点击选择 ASCII DXF 文件')
    expect(wrapper.text()).toContain('仅支持 POINT / LINE 图元')
    // CAD 走固定列解析，没有字段映射这一步：目标表选择必须还在（否则导入无落点）
    expect(wrapper.text()).toContain('目标表')
  })

  it('选「CASS 点位」：上传区改收点位文本，并给出列顺序约定', async () => {
    const { wrapper } = await mountPage()

    await buttonByText(wrapper, 'CASS 点位')!.trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('点击选择 CASS 点位文本')
    expect(wrapper.text()).toContain('无表头：点号,编码,N,E')
    expect(wrapper.text()).toContain('点号,编码,E,N')
  })

  it('直达 /geo/import/cad 时来源已预选 CAD（保留该路由的唯一理由）', async () => {
    const { wrapper } = await mountPage('/geo/import/cad')
    await flushPromises()

    expect(wrapper.text()).toContain('点击选择 ASCII DXF 文件')
  })
})
