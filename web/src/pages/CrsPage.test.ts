import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import CrsPage from './CrsPage.vue'
import { useSession } from '../stores/session'

/**
 * 坐标系配置页测试（PG-12）。
 *
 * 两类断言：
 *   ① 满屏布局契约——页面锁一屏高度、两栏各自内部滚动（列表要能滚、表头钉住），
 *      页面本身不出现纵向滚动条。这类"CSS 契约"最容易被后续改版悄悄破坏，
 *      而破坏后只有在客户现场才会被发现（内容被截断、双滚动条）。
 *   ② 业务红线——BR-05：没有"编辑"，只有"升版"，旧版本永不原地改。
 */
const api = vi.hoisted(() => ({
  listCrsApi: vi.fn(),
  createCrsApi: vi.fn(),
  newCrsVersionApi: vi.fn(),
  validateKnownPointsApi: vi.fn(),
  myMinesApi: vi.fn(),
}))

vi.mock('../api/project', () => ({
  listCrsApi: api.listCrsApi,
  createCrsApi: api.createCrsApi,
  newCrsVersionApi: api.newCrsVersionApi,
  validateKnownPointsApi: api.validateKnownPointsApi,
}))

vi.mock('../api/system', () => ({
  myMinesApi: api.myMinesApi,
  monitorSummary: vi.fn(),
  loginApi: vi.fn(),
  logoutApi: vi.fn(),
  meApi: vi.fn(),
  changePasswordApi: vi.fn(),
}))

function crs(over: Record<string, unknown> = {}) {
  return {
    id: 1,
    mineId: 1,
    code: 'CGCS2000-3-34',
    name: 'CGCS2000 3 度带 第 34 带',
    epsg: 4543,
    projString: '+proj=tmerc',
    ellipsoid: 'GRS80',
    centralMeridian: 102,
    zoneNo: 34,
    zoneWidth: 3,
    yContainsZone: false,
    falseEasting: 500000,
    falseNorthing: 0,
    scaleFactor: 1,
    isPartitionCrs: false,
    isCurrent: true,
    version: 1,
    ...over,
  }
}

function createTestRouter() {
  return createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/settings/crs', name: 'settings-crs', component: { template: '<div />' } },
      { path: '/settings/datum', name: 'settings-datum', component: { template: '<div />' } },
    ],
  })
}

async function mountPage() {
  const router = createTestRouter()
  // 必须先 push 触发初始导航，再 mount。
  // 这里不能写 `await router.isReady()`：memory history 下没有任何导航时它永远不 resolve
  // （路由器还没 install、也没有初始跳转，Promise 一直挂着），表现为整文件 5s 超时。
  await router.push('/settings/crs')
  const wrapper = mount(CrsPage, {
    global: { plugins: [router], stubs: { teleport: true } },
  })
  await flushPromises()
  return wrapper
}

/**
 * 按 class 里的片段找元素（Tailwind 任意值类没法用选择器直接选）。
 *
 * 用 getAttribute('class') 而不是 element.className：findAll('*') 会扫到 <svg>/<path>，
 * 它们的 className 是 SVGAnimatedString 对象，取 .includes 会直接炸。
 */
function findByClassFragment(wrapper: ReturnType<typeof mount>, fragment: string) {
  return wrapper
    .findAll('*')
    .filter((el) => (el.element.getAttribute('class') ?? '').includes(fragment))
}

beforeEach(() => {
  useSession().user = {
    id: 1,
    name: '老莫',
    permissions: ['project:crs:read', 'project:crs:create', 'project:crs:update'],
  }
  api.myMinesApi.mockReset().mockResolvedValue({ items: [1] })
  api.listCrsApi.mockReset().mockResolvedValue({ items: [crs()] })
  api.newCrsVersionApi.mockReset().mockResolvedValue({ ...crs({ id: 2, code: 'CGCS2000-3-34-v2', version: 2 }) })
})

describe('CrsPage 满屏布局', () => {
  it('页面根节点锁一屏高度（桌面端），移动端不锁', async () => {
    const wrapper = await mountPage()

    // 不能用 wrapper.element：模板顶部有注释，dev 下注释被保留 → 根是 Fragment，
    // wrapper.element 拿到的是挂载容器的 div，className 是空串。
    // 2026-11 UI 精装：高度参照从 100dvh 硬算改为布局层撑满包裹块的 h-full
    const roots = findByClassFragment(wrapper, 'lg:h-full')
    expect(roots).toHaveLength(1)
    expect(roots[0].classes()).toContain('flex')
    expect(roots[0].classes()).toContain('flex-col')
  })

  it('列表卡片自己吞掉溢出，不再把高度撑到页面外', async () => {
    const wrapper = await mountPage()
    const pinned = findByClassFragment(wrapper, 'flex-[3]')

    expect(pinned).toHaveLength(1)
    expect(pinned[0].classes()).toContain('overflow-hidden')
    expect(pinned[0].classes()).toContain('min-h-0')
  })

  it('表格滚动容器拿到确定高度，并让表头钉住', async () => {
    const wrapper = await mountPage()

    // 光有 overflow-auto 不够：滚动容器高度若是 auto（=内容高度），scrollHeight 恒等于
    // clientHeight，永远滚不动，多出来的行会被外层 overflow-hidden 裁掉——这正是改版
    // 第一版的真实现象（8 条数据只看得见 6 条，且滚不到剩下两条）。
    const table = wrapper.find('table').element as HTMLElement
    const scrollBox = table.parentElement as HTMLElement

    expect(scrollBox.className).toContain('overflow-auto')
    expect(scrollBox.className).toContain('h-full')
    // 包裹层也要 h-full，否则 Table 的 h-full 没有百分比参照
    expect((scrollBox.parentElement as HTMLElement).className).toContain('h-full')

    const thead = wrapper.find('thead')
    expect(thead.exists()).toBe(true)
    expect(thead.classes()).toContain('sticky')
    expect(thead.classes()).toContain('top-0')
  })

  it('校验面板同样内部滚动，不与列表争抢页面高度', async () => {
    const wrapper = await mountPage()
    const pane = findByClassFragment(wrapper, 'flex-[2]')

    expect(pane).toHaveLength(1)
    expect(pane[0].classes()).toContain('overflow-hidden')
    // 面板内部真正的滚动容器
    const inner = findByClassFragment(wrapper, 'overflow-auto')
    expect(inner.length).toBeGreaterThan(0)
  })
})

describe('CrsPage 业务红线（BR-05）', () => {
  it('列表只给"升版"，没有"编辑"按钮', async () => {
    const wrapper = await mountPage()
    const labels = wrapper.findAll('button').map((b) => b.text())

    expect(labels).toContain('升版')
    expect(labels).not.toContain('编辑')
  })

  it('升版调用 new-version 接口，而不是更新旧行', async () => {
    const wrapper = await mountPage()
    const btn = wrapper.findAll('button').find((b) => b.text().includes('升版'))

    await btn!.trigger('click')
    await flushPromises()

    expect(api.newCrsVersionApi).toHaveBeenCalledWith(1, 1)
  })

  it('没有 update 权限时不给升版入口', async () => {
    useSession().user = { id: 1, name: '老莫', permissions: ['project:crs:read'] }
    const wrapper = await mountPage()

    expect(wrapper.findAll('button').map((b) => b.text())).not.toContain('升版')
  })
})
