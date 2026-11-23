import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import ProjectListPage from './ProjectListPage.vue'
import { ApiError } from '../api/request'
import { useSession } from '../stores/session'

/**
 * 项目列表页测试（PG-10 + 内嵌的 PG-11 向导弹窗）。
 *
 * 重点不是"渲染出来了"，而是这次改版引入的三条边界：
 *   ① 新建项目不再是独立页面：点按钮就地开弹窗，列表的筛选/页码不被清掉；
 *   ② 老链接 /projects/new 仍要能开来（设计 3.1.1 的 49 条路由没被砍），
 *      且关窗后地址要归位，不能刷新又弹一次；
 *   ③ 没有 project:project:create 的人，按钮和弹窗都不能出现——
 *      否则弹出来点「创建项目」必然 403，属于自己给自己挖坑。
 */
const api = vi.hoisted(() => ({
  listProjectsApi: vi.fn(),
  createProjectApi: vi.fn(),
  updateProjectApi: vi.fn(),
  archiveProjectApi: vi.fn(),
  listCrsApi: vi.fn(),
  listVdatumsApi: vi.fn(),
  listUnitSchemesApi: vi.fn(),
  myMinesApi: vi.fn(),
}))

vi.mock('../api/project', () => ({
  listProjectsApi: api.listProjectsApi,
  createProjectApi: api.createProjectApi,
  updateProjectApi: api.updateProjectApi,
  archiveProjectApi: api.archiveProjectApi,
  listCrsApi: api.listCrsApi,
  listVdatumsApi: api.listVdatumsApi,
  listUnitSchemesApi: api.listUnitSchemesApi,
}))

vi.mock('../api/system', () => ({
  myMinesApi: api.myMinesApi,
  monitorSummary: vi.fn(),
  loginApi: vi.fn(),
  logoutApi: vi.fn(),
  meApi: vi.fn(),
  changePasswordApi: vi.fn(),
}))

const allPerms = [
  'project:project:read',
  'project:project:create',
  'project:project:update',
  'project:project:archive',
]

function project(over: Record<string, unknown> = {}) {
  return {
    id: 7,
    mineId: 1,
    code: 'P2026001',
    name: '2026 年储量年报',
    projectType: 'reserve',
    calcYear: 2026,
    status: 'active',
    ownerId: null,
    crsId: 1,
    vdatumId: 1,
    unitSchemeId: 1,
    startDate: '2026-01-01',
    archiveAt: null,
    createdAt: '2026-01-01T00:00:00+08:00',
    updatedAt: '2026-01-01T00:00:00+08:00',
    version: 1,
    remark: null,
    ...over,
  }
}

/**
 * 弹窗内容要能在 wrapper 里看见，才能断言"就地打开、三步提交"。
 *
 * 为什么不能直接用 `stubs: { teleport: true }`：DialogContent 内部套 reka-ui 的
 * DialogPortal，Portal 用 h(Teleport) 渲染，而 VTU 自带的 teleport 桩只留一个空的
 * <teleport-stub>、把默认插槽整个丢掉——弹窗内容凭空消失（连 document.body 里也没有，
 * 因为已经被桩接管了）。
 *
 * 也不能反过来桩 DialogContent：reka 的开关状态（Presence）就实现在 DialogContent 里，
 * 桩掉它，关着窗也会把内容渲染出来，"没权限不该自动弹窗"这条就验不出来了。
 *
 * 所以只替换 Teleport，并让桩把插槽老老实实渲染出来：内容可见、开关语义不变。
 */
const teleportStub = { name: 'teleport', template: '<div class="teleport-stub"><slot /></div>' }

function createTestRouter(initialPath = '/projects') {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/projects', name: 'project-list', component: { template: '<div />' } },
      { path: '/projects/new', name: 'project-new', component: { template: '<div />' } },
      { path: '/settings/crs', name: 'settings-crs', component: { template: '<div />' } },
    ],
  })
  router.push(initialPath)
  return router
}

async function mountPage(initialPath = '/projects') {
  const router = createTestRouter(initialPath)
  await router.isReady()
  const wrapper = mount(ProjectListPage, {
    global: { plugins: [router], stubs: { teleport: teleportStub } },
  })
  await flushPromises()
  return { wrapper, router }
}

/** 按文字找按钮：页面里按钮多，按下标找容易随改版失效。 */
function buttonByText(wrapper: VueWrapper, text: string) {
  return wrapper.findAll('button').find((b) => b.text().includes(text))
}

beforeEach(() => {
  useSession().user = { id: 1, name: '老莫', permissions: allPerms }
  api.myMinesApi.mockReset().mockResolvedValue({ items: [1] })
  api.listProjectsApi
    .mockReset()
    .mockResolvedValue({ items: [project()], total: 1, page: 1, size: 20 })
  api.createProjectApi.mockReset().mockResolvedValue({ project: project({ id: 8, code: 'P2026002' }) })
  api.listCrsApi.mockReset().mockResolvedValue({
    items: [{ id: 1, mineId: 1, code: 'CGCS2000-3-34', name: 'CGCS2000 3度带', epsg: 4543, isCurrent: true, version: 1, zoneWidth: 3, zoneNo: 34, yContainsZone: false, falseEasting: 500000 }],
  })
  api.listVdatumsApi.mockReset().mockResolvedValue({
    items: [{ id: 1, mineId: 1, code: '1985', name: '1985 国家高程', vdatumType: '1985_national', offsetToNational: 0, isCurrent: true, version: 1 }],
  })
  api.listUnitSchemesApi.mockReset().mockResolvedValue({
    items: [{ id: 1, mineId: 1, code: 'STD', name: '标准单位方案', gradeUnit: 'g/t', oreUnit: 't', metalUnit: 'kg', densityUnit: 't/m3', isCurrent: true, footerText: '品位 g/t', version: 1 }],
  })
})

describe('项目列表', () => {
  it('进页面先取矿山，再拉列表', async () => {
    const { wrapper } = await mountPage()

    expect(api.myMinesApi).toHaveBeenCalledTimes(1)
    expect(api.listProjectsApi).toHaveBeenCalledWith(1, expect.objectContaining({ page: 1, size: 20 }))
    expect(wrapper.text()).toContain('P2026001')
    expect(wrapper.text()).toContain('2026 年储量年报')
  })

  it('列表里不再有"新建项目向导"的跳转按钮，改成就地开弹窗', async () => {
    const { wrapper, router } = await mountPage()
    const push = vi.spyOn(router, 'push')

    await buttonByText(wrapper, '新建项目')!.trigger('click')
    await flushPromises()

    // 不再 push 到 /projects/new（那是老行为）
    expect(push).not.toHaveBeenCalledWith({ name: 'project-new' })
    expect(router.currentRoute.value.name).toBe('project-list')
    // 弹窗内容出现：第 1 步表单 + 步骤条
    expect(wrapper.text()).toContain('三步确定项目的身份')
    expect(wrapper.text()).toContain('第 1 / 3 步')
    expect(api.listCrsApi).toHaveBeenCalledWith(1)
  })

  it('弹窗里走完三步能提交，成功后刷新列表', async () => {
    const { wrapper } = await mountPage()
    await buttonByText(wrapper, '新建项目')!.trigger('click')
    await flushPromises()

    await buttonByText(wrapper, '下一步')!.trigger('click') // → 第 2 步
    await flushPromises()
    await buttonByText(wrapper, '下一步')!.trigger('click') // → 第 3 步
    await flushPromises()

    api.listProjectsApi.mockClear()
    await buttonByText(wrapper, '创建项目')!.trigger('click')
    await flushPromises()

    expect(api.createProjectApi).toHaveBeenCalledTimes(1)
    // 提交体里的三件套取自矿山当前生效项，不能是 null（后端会报 30001）
    const payload = api.createProjectApi.mock.calls[0][1]
    expect(payload).toMatchObject({ crsId: 1, vdatumId: 1, unitSchemeId: 1, projectType: 'reserve' })
    expect(api.listProjectsApi).toHaveBeenCalledTimes(1)
  })

  it('老链接 /projects/new 直达时自动开窗，关窗后地址归位', async () => {
    const { wrapper, router } = await mountPage('/projects/new')
    expect(router.currentRoute.value.name).toBe('project-new')
    expect(wrapper.text()).toContain('第 1 / 3 步')

    const cancel = buttonByText(wrapper, '取消')
    expect(cancel).toBeTruthy()
    await cancel!.trigger('click')
    await flushPromises()

    expect(router.currentRoute.value.name).toBe('project-list')
  })

  it('应用内从 /projects 跳到 /projects/new 也要开窗（组件复用，不重新 mount）', async () => {
    const { wrapper, router } = await mountPage()
    expect(wrapper.text()).not.toContain('第 1 / 3 步')

    // 两个路径映射同一个组件，靠 onMounted 是抓不到的，必须监听 route.name
    await router.push({ name: 'project-new' })
    await flushPromises()
    expect(wrapper.text()).toContain('第 1 / 3 步')
  })

  it('没有新建权限：按钮不出现，/projects/new 也不自动弹窗', async () => {
    useSession().user = { id: 1, name: '老莫', permissions: ['project:project:read'] }
    const first = await mountPage()
    expect(buttonByText(first.wrapper, '新建项目')).toBeUndefined()

    const second = await mountPage('/projects/new')
    expect(second.wrapper.text()).not.toContain('三步确定项目的身份')
  })

  it('创建失败（30001）留在弹窗里并给出跳转，不把用户已填内容清掉', async () => {
    // 必须用真的 ApiError：presentError 只认它，普通 Error 会退化成"网络异常"、不带跳转
    api.createProjectApi.mockRejectedValue(new ApiError('矿山未绑定坐标系', 30001, 409))
    const { wrapper } = await mountPage('/projects/new')

    await buttonByText(wrapper, '下一步')!.trigger('click')
    await flushPromises()
    await buttonByText(wrapper, '下一步')!.trigger('click')
    await flushPromises()
    await buttonByText(wrapper, '创建项目')!.trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('去配置坐标系')
    // 弹窗还在（第 3 步），用户不必重填
    expect(wrapper.text()).toContain('第 3 / 3 步')
  })
})
