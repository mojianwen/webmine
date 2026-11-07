// 请求层：统一 fetch 封装，按《webMine 概要设计》7.1.9 响应包络解析。
//
// 契约要点（与旧项目不同）：
//   - 成功 2xx：{ data, meta }，不返回 code:0。
//   - 失败 4xx/5xx：{ error: { code, message, detail, traceId } }。
//   - 列表键集分页：{ items, nextCursor, hasMore }，无 total。
//   - 量值字符串传输、字段 camelCase。

export class ApiError extends Error {
  code: number
  status: number
  detail?: unknown
  traceId?: string

  constructor(message: string, code: number, status: number, detail?: unknown, traceId?: string) {
    super(message)
    this.name = 'ApiError'
    this.code = code
    this.status = status
    this.detail = detail
    this.traceId = traceId
  }
}

const BASE_URL = (import.meta.env.VITE_API_BASE as string | undefined) ?? '/api'
const AUTH_KEY = 'webmine-auth'

function getToken(): string | null {
  try {
    const raw = localStorage.getItem(AUTH_KEY)
    return raw ? (JSON.parse(raw) as { accessToken?: string }).accessToken ?? null : null
  } catch {
    return null
  }
}

export function saveAuth(payload: unknown) {
  localStorage.setItem(AUTH_KEY, JSON.stringify(payload))
}
export function clearAuth() {
  localStorage.removeItem(AUTH_KEY)
}
export function hasAuth(): boolean {
  return getToken() !== null
}

export interface RequestOptions {
  method?: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE'
  data?: unknown
  headers?: Record<string, string>
  timeout?: number
}

export async function request<T = unknown>(url: string, options: RequestOptions = {}): Promise<T> {
  const { method = 'GET', data, headers = {}, timeout = 15000 } = options
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), timeout)

  let res: Response
  try {
    const token = getToken()
    res = await fetch(BASE_URL + url, {
      method,
      headers: {
        'Content-Type': 'application/json',
        ...(token ? { Authorization: `Bearer ${token}` } : {}),
        ...headers,
      },
      body: data === undefined ? undefined : JSON.stringify(data),
      signal: controller.signal,
    })
  } catch {
    throw new ApiError('网络异常或请求超时', -1, 0)
  } finally {
    clearTimeout(timer)
  }

  const json = (await res.json().catch(() => ({}))) as {
    data?: T
    meta?: { requestId?: string }
    error?: { code: number; message: string; detail?: unknown; traceId?: string }
  }

  // 失败：4xx/5xx + error 段
  if (json.error) {
    throw new ApiError(json.error.message || '业务处理失败', json.error.code, res.status, json.error.detail, json.error.traceId)
  }
  // 成功：2xx + data
  if (!res.ok) {
    throw new ApiError(`请求失败（HTTP ${res.status}）`, res.status, res.status)
  }
  return json.data as T
}
