import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import { h } from 'vue'
import BasicLayout from './BasicLayout.vue'

/**
 * 侧边栏分组折叠。
 *
 * 这件事有三个容易踩空的地方，正好一一验掉：
 *   ① 折叠状态要记住（刷新后还是收起的），且要能恢复；
 *   ② 侧栏整体收起（只剩图标）时，分组标题不显示——这时不能再按"分组收起"处理，
 *      否则用户既看不到菜单项、也找不到展开按钮，等于把自己锁在门外；
 *   ③ 直接跳进某个被收起分组里的页面时，该组要自动展开，
 *      否则点了菜单却看不到自己的位置。
 */
const GROUP_STATE_KEY = 'webmine.menu.collapsedGroups'

const menuGroups = [
  {
    label: '项目与基础数据',
    items: [
      { title: '项目列表', path: '/projects' },
      { title: '坐标系配置', path: '/settings/crs' },
    ],
  },
  {
    label: '系统管理',
    items: [{ title: '用户与角色', path: '/settings/users' }],
  },
]

function createTestRouter(initialPath = '/projects') {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/projects', name: 'project-list', component: { render: () => h('div') } },
      { path: '/settings/crs', name: 'settings-crs', component: { render: () => h('div') } },
      { path: '/settings/users', name: 'settings-users', component: { render: () => h('div') } },
    ],
  })
  router.push(initialPath)
  return router
}

async function mountLayout(initialPath = '/projects') {
  const router = createTestRouter(initialPath)
  await router.push(initialPath).catch(() => {})
  const wrapper = mount(BasicLayout, {
    props: { menuGroups },
    global: { plugins: [router] },
  })
  await flushPromises()
  return wrapper
}

/** 分组标题按钮：带 aria-controls 的就是折叠开关 */
function groupToggles(wrapper: ReturnType<typeof mount>) {
  return wrapper.findAll('button[aria-controls]')
}

/**
 * 当前实际可见的菜单链接（用 href 而不是文字：侧栏整体收起时文字会被 v-if 摘掉，只剩图标）。
 *
 * 不能用 VTU 的 isVisible()：jsdom 不做布局计算，offsetWidth/getClientRects 恒为空，
 * 判定结果和浏览器不一致。这里自己沿祖先链看 display:none，跟浏览器行为对齐。
 */
function visibleHrefs(wrapper: ReturnType<typeof mount>) {
  return wrapper
    .findAll('a')
    .filter((a) => {
      for (let n: HTMLElement | null = a.element as HTMLElement; n; n = n.parentElement) {
        if (n.style?.display === 'none') return false
      }
      return true
    })
    .map((a) => a.attributes('href') ?? '')
}

beforeEach(() => {
  // jsdom 没有 matchMedia，BasicLayout 在 setup 里就会调用
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
  }))
  localStorage.clear()
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('侧边栏分组折叠', () => {
  it('默认全部展开，两组菜单都在', async () => {
    const wrapper = await mountLayout()

    expect(groupToggles(wrapper)).toHaveLength(2)
    expect(visibleHrefs(wrapper)).toEqual(['/projects', '/settings/crs', '/settings/users'])
    // 分组标题不再显示项数（2026-11 UI 精装：数字抢视线，已按需求移除）
    expect(groupToggles(wrapper)[0].text()).not.toContain('2')
    expect(groupToggles(wrapper)[1].text()).not.toContain('1')
  })

  it('点分组标题收起该组，再点展开', async () => {
    const wrapper = await mountLayout()
    const toggle = groupToggles(wrapper)[0]

    await toggle.trigger('click')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    expect(visibleHrefs(wrapper)).toEqual(['/settings/users'])
    // 状态落盘，刷新后仍生效
    expect(JSON.parse(localStorage.getItem(GROUP_STATE_KEY) ?? '[]')).toEqual(['项目与基础数据'])

    await toggle.trigger('click')
    expect(toggle.attributes('aria-expanded')).toBe('true')
    expect(visibleHrefs(wrapper)).toContain('/projects')
    expect(JSON.parse(localStorage.getItem(GROUP_STATE_KEY) ?? '[]')).toEqual([])
  })

  it('读回上次的折叠状态', async () => {
    localStorage.setItem(GROUP_STATE_KEY, JSON.stringify(['系统管理']))
    const wrapper = await mountLayout()

    expect(visibleHrefs(wrapper)).toEqual(['/projects', '/settings/crs'])
    expect(groupToggles(wrapper)[1].attributes('aria-expanded')).toBe('false')
  })

  it('跳进被收起分组里的页面时，该组自动展开', async () => {
    localStorage.setItem(GROUP_STATE_KEY, JSON.stringify(['项目与基础数据']))
    const wrapper = await mountLayout('/projects')
    await flushPromises()

    // 当前就在这一组里，收着它等于把人关在门外
    expect(groupToggles(wrapper)[0].attributes('aria-expanded')).toBe('true')
    expect(visibleHrefs(wrapper)).toContain('/projects')
    expect(JSON.parse(localStorage.getItem(GROUP_STATE_KEY) ?? '[]')).toEqual([])
  })

  it('侧栏整体收起时分组不再折叠，菜单项照常可见', async () => {
    const wrapper = await mountLayout()
    await groupToggles(wrapper)[0].trigger('click')
    expect(visibleHrefs(wrapper)).toEqual(['/settings/users'])

    // 点底部「折叠」把整个侧栏收成图标条
    const collapseBtn = wrapper.findAll('button').find((b) => b.attributes('aria-label') === '折叠')
    await collapseBtn!.trigger('click')
    await flushPromises()

    // 标题按钮消失（没地方点了），但图标项仍在，不能因为它们所属分组收着就被藏掉
    expect(groupToggles(wrapper)).toHaveLength(0)
    expect(visibleHrefs(wrapper)).toEqual(['/projects', '/settings/crs', '/settings/users'])
  })

  it('存量脏数据不影响渲染', async () => {
    localStorage.setItem(GROUP_STATE_KEY, '{not json')
    const wrapper = await mountLayout()

    expect(groupToggles(wrapper)).toHaveLength(2)
    expect(visibleHrefs(wrapper)).toHaveLength(3)
  })
})
