import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import LayerMapPage from './LayerMapPage.vue'
import { useSession } from '../stores/session'

/**
 * 图层与工程号（PG-14）满屏布局契约。
 *
 * 这一页比普通列表页难一层：内容装在 Tabs 里，高度必须从卡片一路传到
 * 「Tabs 根 → TabsContent → 表格滚动容器」，断一层就滚不动。
 * 断掉时的表现不是报错，而是**多出来的行被静默裁掉**——现场才会发现，
 * 所以这里把每一段的高度传递都钉成断言。
 */
const api = vi.hoisted(() => ({
  listLayersApi: vi.fn(),
  listLayerMapsApi: vi.fn(),
  listLevelsApi: vi.fn(),
  listCodeRulesApi: vi.fn(),
  createLayerApi: vi.fn(),
  updateLayerApi: vi.fn(),
  createLevelApi: vi.fn(),
  updateLevelApi: vi.fn(),
  updateLayerMapApi: vi.fn(),
  saveLayerMapApi: vi.fn(),
  updateCodeRuleApi: vi.fn(),
  myMinesApi: vi.fn(),
}))

vi.mock('../api/project', () => ({
  listLayersApi: api.listLayersApi,
  listLayerMapsApi: api.listLayerMapsApi,
  listLevelsApi: api.listLevelsApi,
  listCodeRulesApi: api.listCodeRulesApi,
  createLayerApi: api.createLayerApi,
  updateLayerApi: api.updateLayerApi,
  createLevelApi: api.createLevelApi,
  updateLevelApi: api.updateLevelApi,
  updateLayerMapApi: api.updateLayerMapApi,
  saveLayerMapApi: api.saveLayerMapApi,
  updateCodeRuleApi: api.updateCodeRuleApi,
}))

vi.mock('../api/system', () => ({
  myMinesApi: api.myMinesApi,
  monitorSummary: vi.fn(),
  loginApi: vi.fn(),
  logoutApi: vi.fn(),
  meApi: vi.fn(),
  changePasswordApi: vi.fn(),
}))

function layer(over: Record<string, unknown> = {}) {
  return {
    id: 1,
    mineId: 1,
    layerCode: 'COORD_NET',
    layerName: '坐标网',
    discipline: 'survey',
    colorRgb: 16777215,
    lineType: 'continuous',
    lineWeight: 0,
    inLegend: true,
    isActive: true,
    sortNo: 1,
    version: 1,
    ...over,
  }
}

function level(over: Record<string, unknown> = {}) {
  return {
    id: 1,
    mineId: 1,
    code: 'L1400',
    name: '1400 中段',
    elevation: 1400,
    levelType: 'level',
    sortNo: 1,
    isActive: true,
    version: 1,
    ...over,
  }
}

function createTestRouter() {
  return createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/layers', name: 'layer-map', component: { template: '<div />' } }],
  })
}

async function mountPage() {
  const router = createTestRouter()
  await router.push('/layers')
  const wrapper = mount(LayerMapPage, {
    global: { plugins: [router], stubs: { teleport: true } },
  })
  await flushPromises()
  return wrapper
}

/** 表格自带的滚动容器（table 的直接父级） */
function scrollBoxOf(wrapper: ReturnType<typeof mount>) {
  const table = wrapper.find('table').element as HTMLElement
  return table.parentElement as HTMLElement
}

beforeEach(() => {
  useSession().user = {
    id: 1,
    name: '老莫',
    permissions: ['project:layer:read', 'project:layer:create', 'project:layer:update'],
  }
  api.myMinesApi.mockReset().mockResolvedValue({ items: [1] })
  api.listLayersApi.mockReset().mockResolvedValue({ items: [layer(), layer({ id: 2, layerCode: 'FRAME', layerName: '图框' })] })
  api.listLayerMapsApi.mockReset().mockResolvedValue({ items: [] })
  api.listLevelsApi.mockReset().mockResolvedValue({ items: [level()] })
  api.listCodeRulesApi.mockReset().mockResolvedValue({ items: [] })
})

describe('LayerMapPage 满屏布局', () => {
  it('中段和映射提供已有记录编辑入口', async () => {
    api.listLayerMapsApi.mockResolvedValue({ items: [{ id: 7, code: 'CAD', name: '测试', direction: 'in', srcLayer: 'SUR', layerId: 1, unitScale: 1, version: 2 }] })
    const wrapper = await mountPage()
    for (const label of ['中段', '图层映射']) {
      const tab = wrapper.findAll('[role="tab"]').find(item => item.text().includes(label))!
      await tab.trigger('mousedown', { button: 0 })
      await tab.trigger('click')
      await flushPromises()
      expect(wrapper.findAll('button').some(item => item.attributes('aria-label')?.startsWith(`编辑${label}`))).toBe(true)
    }
    wrapper.unmount()
  })

  it('页面根节点锁一屏高度（桌面端），移动端不锁', async () => {
    const wrapper = await mountPage()
    // 2026-11 UI 精装：高度参照从 100dvh 硬算改为布局层撑满包裹块的 h-full
    const roots = wrapper
      .findAll('*')
      .filter((el) => (el.element.getAttribute('class') ?? '').includes('lg:h-full'))

    expect(roots).toHaveLength(1)
    expect(roots[0].classes()).toContain('flex-col')
  })

  it('卡片自己不滚，把溢出挡在里面', async () => {
    const wrapper = await mountPage()
    const card = wrapper.find('section')

    expect(card.exists()).toBe(true)
    expect(card.classes()).toContain('flex-1')
    expect(card.classes()).toContain('min-h-0')
    expect(card.classes()).toContain('overflow-hidden')
  })

  it('Tabs 根与面板都是可伸缩的列容器（高度能一路传下去）', async () => {
    const wrapper = await mountPage()
    const panel = wrapper.find('[role="tabpanel"]')

    expect(panel.exists()).toBe(true)
    expect(panel.classes()).toContain('min-h-0')
    expect(panel.classes()).toContain('flex-1')
    expect(panel.classes()).toContain('flex-col')
  })

  it('表格滚动容器拿到确定高度，表头钉住', async () => {
    const wrapper = await mountPage()
    const box = scrollBoxOf(wrapper)

    expect(box.className).toContain('overflow-auto')
    // 没有 h-full，滚动容器高度等于内容高度，永远滚不动，多出来的行被外层裁掉
    expect(box.className).toContain('h-full')

    const thead = wrapper.find('thead')
    expect(thead.classes()).toContain('sticky')
    expect(thead.classes()).toContain('top-0')
  })

  it('切到「中段」标签页后，它自己的表格同样能滚', async () => {
    const wrapper = await mountPage()
    const triggers = wrapper.findAll('[role="tab"]')
    const levelsTab = triggers.find((t) => t.text().includes('中段'))
    await levelsTab!.trigger('click')
    await flushPromises()

    const panel = wrapper.find('[role="tabpanel"]')
    expect(panel.classes()).toContain('flex-1')
    expect(scrollBoxOf(wrapper).className).toContain('h-full')
    expect(wrapper.find('thead').classes()).toContain('sticky')
  })
})
