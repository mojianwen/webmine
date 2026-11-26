// 业务 API（示例：登录 + 数据监测）
import { request } from './request'
import type { MineOption } from './admin'

export interface LoginResult {
  tokens: { accessToken: string; refreshToken: string; expiresIn: number }
  user: { id: number; name: string; permissions: string[] }
}

export interface MonitorSummary {
  mineId: number
  online: number
  warning: number
  alarm: number
  updatedAt: string
}

export interface MeResult {
  id: number
  username: string
  permissions: string[]
}

export function loginApi(username: string, password: string) {
  return request<LoginResult>('/auth/login', { method: 'POST', data: { username, password } })
}

export function monitorSummary(mineId: number) {
  return request<MonitorSummary>('/monitor/summary', {
    headers: { 'X-Mine-Id': String(mineId) },
  })
}

/** 登出：服务端作废 refresh（access 自然过期） */
export function logoutApi() {
  return request<{ ok: boolean }>('/auth/logout', { method: 'POST' })
}

/** 当前用户与权限码：刷新页面后用它校准会话（access 失效时请求层会自动刷新） */
export function meApi() {
  return request<MeResult>('/auth/me')
}

/** 改密：成功后所有旧 token 立即失效，需重新登录 */
export function changePasswordApi(oldPassword: string, newPassword: string) {
  return request<{ ok: boolean; mustRelogin: boolean }>('/auth/change-password', {
    method: 'POST',
    data: { oldPassword, newPassword },
  })
}

/**
 * 当前用户被授权的矿山（矿山切换器数据源）。
 *
 * items 是矿山对象；旧后端只回裸 ID 数组，所以类型上允许 `number`，
 * 由 useMine 统一归一化——前后端版本错配时不能连矿山上下文都拿不到。
 */
export function myMinesApi() {
  return request<{ items: Array<MineOption | number>; ids?: number[] }>('/auth/mines')
}
