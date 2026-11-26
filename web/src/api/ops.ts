// M7-2 平台运维 API（PG-17 审计 / PG-05 通知 / PG-80 参数 / 受控词表）。
//
// 与 admin.ts 一样不带 X-Mine-Id：这四类都是"租户级 + 可带矿山范围"的资源，
// 矿山范围由查询参数 mineId 明确给出（缺省 = 全局），
// 而不是靠一个隐式的请求头——隐式头会让"我想看全局审计"变成做不到。
import { request } from './request'

/** 一条审计记录。 */
export interface AuditRow {
  id: number
  mineId: number | null
  mineName: string
  userId: number
  userName: string
  source: string
  action: string
  objectType: string
  objectId: string
  /** jsonb 快照，可能是 null（只有 after 或都没有） */
  before?: unknown
  after?: unknown
  ip: string
  userAgent: string
  traceId: string
  createdAt: string
}

export interface AuditQuery {
  mineId?: number
  objectType?: string
  objectId?: string
  action?: string
  operator?: string
  /** ISO 字符串或 YYYY-MM-DD；后端对结束日期会自动推到次日零点 */
  from?: string
  to?: string
  page?: number
  size?: number
}

export interface AuditListResult {
  items: AuditRow[]
  total: number
  page: number
  size: number
  objectTypes: string[]
  actions: string[]
  /** 实际生效的可见范围：all 全租户 / mines 本人所属矿山 / none 无 */
  scope: 'all' | 'mines' | 'none'
  mineIds: number[]
}

export interface NotifyRow {
  id: number
  mineId: number
  mineName: string
  category: 'task' | 'approval' | 'alert' | 'system'
  title: string
  body: string
  linkRoute: string
  bizType: string
  bizId: number | null
  isRead: boolean
  readAt: string | null
  createdAt: string
}

export interface NotifyQuery {
  unreadOnly?: boolean
  category?: string
  page?: number
  size?: number
}

export interface NotifyListResult {
  items: NotifyRow[]
  total: number
  /** 该用户全部未读数（不受 unreadOnly 影响），顶栏角标用它 */
  unreadCount: number
  page: number
  size: number
}

export interface DictItem {
  code: string
  name: string
  sortNo: number
  extra?: unknown
  scope: 'global' | 'mine'
}

export interface DictType {
  type: string
  name: string
  count: number
}

export interface SettingRow {
  key: string
  value: unknown
  valueType: 'json' | 'string' | 'number' | 'boolean'
  note: string
  editable: boolean
  mineId: number | null
  version: number
  updatedAt: string
  updatedBy: string
}

export interface SettingGroup {
  key: string
  label: string
  items: SettingRow[]
}

export interface SettingsResult {
  groups: SettingGroup[]
  mineId: number | null
}

function qs(params: object): string {
  const sp = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) {
    if (v === undefined || v === null || v === '') continue
    sp.set(k, String(v))
  }
  const s = sp.toString()
  return s ? `?${s}` : ''
}

export function listAuditApi(q: AuditQuery = {}) {
  return request<AuditListResult>(`/audit-logs${qs(q)}`)
}

export function listNotificationsApi(q: NotifyQuery = {}) {
  return request<NotifyListResult>(`/notifications${qs(q)}`)
}

/** 标记单条已读。路径走 /actions/read 而不是 /:id/read —— 见后端注释（路由冲突）。 */
export function markNotificationReadApi(id: number) {
  return request<{ ok: boolean }>('/notifications/actions/read', {
    method: 'POST',
    data: { id },
  })
}

export function markAllNotificationsReadApi() {
  return request<{ updated: number }>('/notifications/actions/read-all', { method: 'POST' })
}

export function listDictTypesApi(mineId?: number) {
  return request<{ items: DictType[] }>(`/dicts${qs({ mineId })}`)
}

export function listDictItemsApi(type: string, mineId?: number) {
  return request<{ items: DictItem[] }>(`/dicts/${encodeURIComponent(type)}${qs({ mineId })}`)
}

export function getSettingsApi(mineId?: number) {
  return request<SettingsResult>(`/settings${qs({ mineId })}`)
}

/**
 * 改参数。
 *
 * version 必须是界面上那条记录当前的版本号——不要在这里"贴心地"兜底成 1，
 * 兜底等于把乐观锁关掉：两个人同时改同一条，后提交的静默覆盖前一个。
 */
export function updateSettingApi(
  key: string,
  payload: { value: unknown; version: number; mineId?: number },
) {
  return request<SettingRow>(`/settings/${encodeURIComponent(key)}`, {
    method: 'PUT',
    data: payload,
  })
}
