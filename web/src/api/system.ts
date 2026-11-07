// 业务 API（示例：登录 + 数据监测）
import { request } from './request'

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

export function loginApi(username: string, password: string) {
  return request<LoginResult>('/auth/login', { method: 'POST', data: { username, password } })
}

export function monitorSummary(mineId: number) {
  return request<MonitorSummary>('/monitor/summary', {
    headers: { 'X-Mine-Id': String(mineId) },
  })
}
