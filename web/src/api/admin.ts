// M7-1 平台管理 API（PG-16 用户与角色）。
//
// 与其它业务 API 的区别：这里的接口**不带 X-Mine-Id**。
// 用户与角色是租户级资源，跟当前选中哪个矿无关；带上矿山头反而会让
// 后端误以为要走矿山隔离，而 sys_user 根本没有 mine_id。
import { request } from './request'

export interface RoleBrief {
  id: number
  code: string
  name: string
}

export interface MineBrief {
  id: number
  code: string
  name: string
}

/** 矿山摘要（切换器 + 授权页共用）。 */
export interface MineOption {
  id: number
  code: string
  name: string
  mineralType: string
  miningMode: string
  originX: number
  originY: number
  originZ: number
  currentCrsId: number | null
  vdatumId: number | null
  unitSchemeId: number | null
  crsName: string
  vdatumName: string
  unitSchemeName: string
  isActive: boolean
  version: number
}

export interface AdminUser {
  id: number
  username: string
  displayName: string
  phone: string | null
  email: string | null
  isActive: boolean
  mustChangePassword: boolean
  roles: RoleBrief[]
  mines: MineBrief[]
  createdAt: string
  version: number
}

export interface UserListResult {
  items: AdminUser[]
  total: number
  page: number
  size: number
}

export interface UserQuery {
  keyword?: string
  roleCode?: string
  mineId?: number
  activeOnly?: boolean
  page?: number
  size?: number
}

export interface UserCreatePayload {
  username: string
  displayName: string
  password: string
  phone?: string | null
  email?: string | null
  roleIds: number[]
  mineIds: number[]
}

export interface UserUpdatePayload {
  displayName?: string
  phone?: string | null
  email?: string | null
  isActive?: boolean
  /** 非空即重置密码；重置后所有旧会话失效 */
  newPassword?: string
  version: number
}

export interface PkgMeta {
  pkg: string
  label: string
}

/** 能力包档位：C 可编辑 / R 只读 / A 可审批 / none 无权限 */
export type PkgLevel = 'C' | 'R' | 'A' | 'none'

export interface PkgView {
  pkg: string
  label: string
  level: PkgLevel
  /** 超出档位标准集合的独立特权（如 output:drawing:export） */
  extra: string[]
  /** 该包权限码全集 */
  codes: string[]
  /** 该角色实际持有 */
  held: string[]
}

export interface AdminRole {
  id: number
  code: string
  name: string
  isBuiltin: boolean
  sortNo: number
  userCount: number
  permissions: string[]
  packages: PkgView[]
}

export interface RoleListResult {
  items: AdminRole[]
  packages: PkgMeta[]
}

export interface MineMember {
  userId: number
  username: string
  displayName: string
  scopeType: 'mine' | 'project'
  scopeId: number
  scopeName: string
  isActive: boolean
  roles: string[]
  createdAt: string
}

// 参数用 object 而不是 Record<string, unknown>：带具体字段的 interface
// 没有 index signature，赋给 Record 会被 TS 判为不兼容。
function qs(params: object): string {
  const sp = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) {
    if (v === undefined || v === null || v === '') continue
    sp.set(k, String(v))
  }
  const s = sp.toString()
  return s ? `?${s}` : ''
}

export function listUsersApi(q: UserQuery = {}) {
  return request<UserListResult>(`/users${qs(q)}`)
}

export function getUserApi(id: number) {
  return request<AdminUser>(`/users/${id}`)
}

export function createUserApi(payload: UserCreatePayload) {
  return request<AdminUser>('/users', { method: 'POST', data: payload })
}

export function updateUserApi(id: number, payload: UserUpdatePayload) {
  return request<AdminUser>(`/users/${id}`, { method: 'PATCH', data: payload })
}

export function setUserRolesApi(id: number, roleIds: number[]) {
  return request<AdminUser>(`/users/${id}/roles`, { method: 'PUT', data: { roleIds } })
}

export function listRolesApi() {
  return request<RoleListResult>('/roles')
}

export function setRolePermissionsApi(id: number, permissions: string[]) {
  return request<AdminRole>(`/roles/${id}/permissions`, {
    method: 'PUT',
    data: { permissions },
  })
}

/** 全量矿山（授权页"授到哪个矿"要选得到全部）。当前用户自己的矿走 myMinesApi。 */
export function listMinesApi() {
  return request<{ items: MineOption[] }>('/mines')
}

export interface MineUpdatePayload {
  currentCrsId?: number | null
  vdatumId?: number | null
  unitSchemeId?: number | null
  originX?: number
  originY?: number
  originZ?: number
  version: number
}

export function updateMineApi(id: number, payload: MineUpdatePayload) {
  return request<MineOption>(`/mines/${id}`, { method: 'PATCH', data: payload })
}

export function listMembersApi(mineId: number) {
  return request<{ items: MineMember[] }>(`/mines/${mineId}/members`)
}

export function addMemberApi(
  mineId: number,
  payload: { userId: number; scopeType?: 'mine' | 'project'; scopeId?: number },
) {
  return request<MineMember>(`/mines/${mineId}/members`, { method: 'POST', data: payload })
}

export function removeMemberApi(mineId: number, userId: number) {
  return request<{ ok: boolean }>(`/mines/${mineId}/members/${userId}`, { method: 'DELETE' })
}
