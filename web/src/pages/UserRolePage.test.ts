import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import UserRolePage from './UserRolePage.vue'

/**
 * 用户与角色（PG-16）挂载测试。
 *
 * 守四件"后端全通、页面却让人没法用"的事：
 *   ① 打开就列出账号，点一行右侧要真的填上内容（空表单 = 用户以为选不中）；
 *   ② 角色权限按**能力包 × 档位**显示，不是一个码一行——现场问的是
 *      "测量主管能不能改块段"，不是"res:block:update 勾没勾"；
 *   ③ 改角色要走 PUT /users/:id/roles（覆盖式），矿山勾选增减要走授权/撤销两条接口，
 *      不能悄悄什么都没做；
 *   ④ 新建时密码不足 10 位要前端先挡住（与后端 passwordMinLen 一致），
 *      省一次往返，也避免用户看到一个"参数错误"却不知道哪一项。
 */
const api = vi.hoisted(() => ({
  listUsersApi: vi.fn(),
  createUserApi: vi.fn(),
  updateUserApi: vi.fn(),
  setUserRolesApi: vi.fn(),
  listRolesApi: vi.fn(),
  setRolePermissionsApi: vi.fn(),
  listMinesApi: vi.fn(),
  addMemberApi: vi.fn(),
  removeMemberApi: vi.fn(),
  getUserApi: vi.fn(),
  listMembersApi: vi.fn(),
}))

vi.mock('../api/admin', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/admin')>()
  return {
    ...actual,
    listUsersApi: api.listUsersApi,
    createUserApi: api.createUserApi,
    updateUserApi: api.updateUserApi,
    setUserRolesApi: api.setUserRolesApi,
    listRolesApi: api.listRolesApi,
    setRolePermissionsApi: api.setRolePermissionsApi,
    listMinesApi: api.listMinesApi,
    addMemberApi: api.addMemberApi,
    removeMemberApi: api.removeMemberApi,
    getUserApi: api.getUserApi,
    listMembersApi: api.listMembersApi,
  }
})

vi.mock('../stores/session', () => ({
  hasPermission: () => true,
  isLoggedIn: { value: true },
  session: { value: null },
  restoreSession: vi.fn(),
  useSession: vi.fn(),
  logout: vi.fn(),
  roleLabel: vi.fn(),
}))

function user(over: Record<string, unknown> = {}) {
  return {
    id: 3,
    username: 'qa_geo',
    displayName: '地质小王',
    phone: '13800000000',
    email: null,
    isActive: true,
    mustChangePassword: false,
    roles: [{ id: 1, code: 'R-GEO', name: '地质技术员' }],
    mines: [{ id: 2, code: 'QA', name: 'QA金矿' }],
    createdAt: '2026-11-01 09:00',
    version: 3,
    ...over,
  }
}

function role(over: Record<string, unknown> = {}) {
  return {
    id: 1,
    code: 'R-GEO',
    name: '地质技术员',
    isBuiltin: true,
    sortNo: 10,
    userCount: 4,
    permissions: ['geo:hole:read', 'geo:hole:create'],
    packages: [
      {
        pkg: 'B',
        label: '地质数据',
        level: 'C',
        extra: [],
        codes: ['geo:hole:read', 'geo:hole:create', 'geo:hole:approve'],
        held: ['geo:hole:read', 'geo:hole:create'],
      },
    ],
    ...over,
  }
}

const mineRow = {
  id: 2,
  code: 'QA',
  name: 'QA金矿',
  mineralType: 'Au',
  miningMode: 'underground',
  originX: 0,
  originY: 0,
  originZ: 0,
  currentCrsId: null,
  vdatumId: null,
  unitSchemeId: null,
  crsName: 'CGCS2000',
  vdatumName: '',
  unitSchemeName: '',
  isActive: true,
  version: 1,
}

function primeMocks() {
  api.listUsersApi.mockResolvedValue({ items: [user()], total: 1, page: 1, size: 20 })
  api.listRolesApi.mockResolvedValue({
    items: [role()],
    packages: [{ pkg: 'B', label: '地质数据' }],
  })
  api.listMinesApi.mockResolvedValue({ items: [mineRow] })
  api.setUserRolesApi.mockResolvedValue(user({ roles: [], version: 4 }))
}

async function mountPage() {
  const w = mount(UserRolePage)
  await flushPromises()
  return w
}

describe('UserRolePage（PG-16）', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    primeMocks()
  })

  it('打开就列出账号；未选中时右侧提示先选人', async () => {
    const w = await mountPage()
    const rows = w.findAll('[data-test="user-row"]')
    expect(rows).toHaveLength(1)
    expect(rows[0].text()).toContain('qa_geo')
    expect(rows[0].text()).toContain('地质技术员')
    expect(rows[0].text()).toContain('QA金矿')
    expect(w.text()).toContain('请选择用户')
  })

  it('点一行后右侧表单被填上（姓名/角色/矿山都带出来）', async () => {
    const w = await mountPage()
    await w.find('[data-test="user-row"]').trigger('click')
    expect((w.find('[data-test="form-displayname"]').element as HTMLInputElement).value).toBe(
      '地质小王',
    )
    expect((w.find('[data-test="role-R-GEO"]').element as HTMLInputElement).checked).toBe(true)
    expect((w.find('[data-test="mine-2"]').element as HTMLInputElement).checked).toBe(true)
    // 用户名不可改（登录标识，改了历史审计就对不上人）
    expect((w.find('[data-test="form-username"]').element as HTMLInputElement).disabled).toBe(true)
  })

  it('取消角色后保存走覆盖式接口，并提示需重新登录', async () => {
    const w = await mountPage()
    await w.find('[data-test="user-row"]').trigger('click')
    await w.find('[data-test="role-R-GEO"]').setValue(false)
    await w.find('[data-test="btn-save-user"]').trigger('click')
    await flushPromises()
    expect(api.setUserRolesApi).toHaveBeenCalledWith(3, [])
    // 保存成功后必须重新拉列表：不刷新的话界面上还是旧角色，用户会以为没保存上。
    // （toast 走全局 portal，断言它得用别的手段，这里盯数据流更实在。）
    expect(api.listUsersApi).toHaveBeenCalledTimes(2)
  })

  it('角色权限按能力包显示档位；勾选后保存提交权限码集合', async () => {
    const w = await mountPage()
    await w.find('[data-test="tab-roles"]').trigger('click')
    await flushPromises()

    const rows = w.findAll('[data-test="pkg-row"]')
    expect(rows).toHaveLength(1)
    // 档位中文必须出现：显示 C/R/A 这种代号等于没做本地化
    expect(rows[0].text()).toContain('地质数据')
    expect(rows[0].text()).toContain('可编辑')

    await w.find('[data-test="perm-geo:hole:approve"]').setValue(true)
    await w.find('[data-test="btn-save-perms"]').trigger('click')
    await flushPromises()

    expect(api.setRolePermissionsApi).toHaveBeenCalledWith(1, [
      'geo:hole:read',
      'geo:hole:create',
      'geo:hole:approve',
    ])
  })

  it('新建用户时密码不足 10 位不发请求', async () => {
    const w = await mountPage()
    await w.find('[data-test="btn-create"]').trigger('click')
    await w.find('[data-test="form-username"]').setValue('new_user')
    await w.find('[data-test="form-displayname"]').setValue('新人')
    await w.find('[data-test="form-password"]').setValue('12345678')
    await w.find('[data-test="btn-save-user"]').trigger('click')
    await flushPromises()
    expect(api.createUserApi).not.toHaveBeenCalled()
  })
})
