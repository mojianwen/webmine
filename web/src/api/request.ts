// 请求层：统一 fetch 封装，按《webMine 概要设计》7.1.9 响应包络解析。
//
// 契约要点：
//   - 成功 2xx：{ data, meta }，不返回 code:0。
//   - 失败 4xx/5xx：{ error: { code, message, detail, traceId } }。
//   - 列表键集分页：{ items, nextCursor, hasMore }，无 total。
//   - 量值字符串传输、字段 camelCase。
//
// 认证（10.4.1）：
//   - access token 只放内存，不落 localStorage（降低 XSS 影响面）。
//   - refresh token 放 localStorage，刷新即轮换，旧值立即失效。
//   - 401 + 20002 → 静默刷新一次并重放原请求（单飞，避免并发刷新互相踢下线）。
//   - 401 + 20003 → 清空凭证并广播 webmine:unauthorized，由界面回登录态。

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

const BASE_URL = (import.meta.env.VITE_API_BASE as string | undefined) ?? '/api/v1'
const AUTH_KEY = 'webmine-auth'

/** 错误码常量（与后端 kernel/errs 对齐） */
export const ErrorCode = {
  /** 接口不存在：服务端没注册这条路由（后端二进制旧 / 路径写错） */
  APINotFound: 10004,
  Unauthenticated: 20001,
  TokenExpired: 20002,
  TokenRevoked: 20003,
  Forbidden: 20010,
  MineDenied: 20011,
} as const

interface StoredAuth {
  refreshToken?: string
  user?: unknown
}

/** access token 仅驻内存 */
let accessToken: string | null = null
/** 单飞刷新：并发 401 共用同一次刷新 */
let refreshing: Promise<boolean> | null = null

function readStored(): StoredAuth {
  try {
    const raw = localStorage.getItem(AUTH_KEY)
    return raw ? (JSON.parse(raw) as StoredAuth) : {}
  } catch {
    return {}
  }
}

function writeStored(next: StoredAuth) {
  localStorage.setItem(AUTH_KEY, JSON.stringify(next))
}

/** 登录成功后保存凭证：access 进内存，refresh 进 localStorage */
export function saveAuth(payload: { accessToken?: string; refreshToken?: string; user?: unknown }) {
  if (payload.accessToken) accessToken = payload.accessToken
  const prev = readStored()
  writeStored({
    refreshToken: payload.refreshToken ?? prev.refreshToken,
    user: payload.user ?? prev.user,
  })
}

export function clearAuth() {
  accessToken = null
  refreshing = null
  localStorage.removeItem(AUTH_KEY)
}

/** 是否处于「可能已登录」状态（有内存 token 或有 refresh 可换） */
export function hasAuth(): boolean {
  return accessToken !== null || Boolean(readStored().refreshToken)
}

/**
 * 读取本地缓存的用户信息。
 * 仅供刷新页面后先渲染界面用：权限仍以 /auth/me 返回为准，不在此处做鉴权。
 */
export function readStoredUser<T = unknown>(): T | null {
  return (readStored().user as T | undefined) ?? null
}

/** 当前内存中的 access token（调试/显示用） */
export function currentAccessToken(): string | null {
  return accessToken
}

/**
 * 用 refresh 换新的一对 token（单飞）。
 * 返回 true 表示拿到了新 access；false 表示需要重新登录。
 */
export function refreshSession(): Promise<boolean> {
  if (refreshing) return refreshing
  refreshing = (async () => {
    const rt = readStored().refreshToken
    if (!rt) return false
    try {
      const res = await fetch(`${BASE_URL}/auth/refresh`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ refreshToken: rt }),
      })
      const json = (await res.json().catch(() => ({}))) as {
        data?: { accessToken?: string; refreshToken?: string }
      }
      if (!res.ok || !json.data?.accessToken) {
        handleUnauthorized()
        return false
      }
      accessToken = json.data.accessToken
      writeStored({ ...readStored(), refreshToken: json.data.refreshToken })
      return true
    } catch {
      // 网络异常不销毁本地凭证，交给下一次请求重试
      return false
    } finally {
      refreshing = null
    }
  })()
  return refreshing
}

function handleUnauthorized() {
  clearAuth()
  if (typeof window !== 'undefined') {
    window.dispatchEvent(new CustomEvent('webmine:unauthorized'))
  }
}

export interface RequestOptions {
  method?: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE'
  data?: unknown
  headers?: Record<string, string>
  timeout?: number
  /** 内部使用：标记已重放过一次，防死循环 */
  retried?: boolean
}

export async function request<T = unknown>(url: string, options: RequestOptions = {}): Promise<T> {
  const { data } = await requestWithMeta<T>(url, options)
  return data
}

/** 完整包络：data + meta（新建项目要读 meta.demotedProjectId，只有 data 不够） */
export interface Envelope<T> {
  data: T
  meta?: Record<string, unknown>
}

/**
 * 与 request 同源，但保留 meta。
 *
 * 为什么不给 request 加个开关参数：那会让返回类型随调用方式变化，
 * 调用方得写 `as` 才能过类型检查。拆成两个函数，类型是干净的。
 */
export async function requestWithMeta<T = unknown>(
  url: string,
  options: RequestOptions = {},
): Promise<Envelope<T>> {
  // 刷新页面后内存 token 丢失，但 localStorage 里还有 refresh：先静默换一次
  if (!accessToken && !options.retried && readStored().refreshToken) {
    await refreshSession()
  }

  const { method = 'GET', data, headers = {}, timeout = 15000, retried = false } = options
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), timeout)

  let res: Response
  try {
    res = await fetch(BASE_URL + url, {
      method,
      headers: {
        'Content-Type': 'application/json',
        ...(accessToken ? { Authorization: `Bearer ${accessToken}` } : {}),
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
    meta?: Record<string, unknown>
    // error 段可能是标准对象，也可能是字符串（老服务端的 NoRoute 曾返回 {"error":"not found"}），
    // 甚至某些反代直接回 "Bad Gateway"。三种都按同一条路径归一化。
    error?: { code: number; message: string; detail?: unknown; traceId?: string } | string | null
  }

  // 失败：4xx/5xx + error 段
  if (json.error) {
    const raw = json.error
    const isText = typeof raw === 'string'
    const code = isText ? 0 : raw.code
    let message = isText ? raw : raw.message
    const detail = isText ? undefined : raw.detail
    const traceId = isText ? undefined : raw.traceId

    // access 过期（或没带 token 但还有 refresh）→ 静默刷新并重放一次
    const canRetry =
      res.status === 401 &&
      !retried &&
      (code === ErrorCode.TokenExpired || code === ErrorCode.Unauthenticated) &&
      Boolean(readStored().refreshToken)

    if (canRetry) {
      const ok = await refreshSession()
      if (ok) return requestWithMeta<T>(url, { ...options, retried: true })
    }

    // 凭证已彻底失效（20003/20001）：清空并通知界面回登录态
    if (res.status === 401 && code !== -1) {
      handleUnauthorized()
    }

    let finalCode = code
    // API 404：说明服务端没有这条路由（后端二进制是旧的 / 路径写错）。
    // 必须单独给码，否则界面只能显示空 message 的「业务处理失败」，排查方向全跑偏。
    if (res.status === 404) {
      finalCode = ErrorCode.APINotFound
      if (!message || message === 'not found') {
        message = `接口不存在：${method} ${url}（服务端可能不是最新版本，请重新编译并重启后端）`
      }
    }
    throw new ApiError(message || '业务处理失败', finalCode, res.status, detail, traceId)
  }

  // 成功：2xx + data
  if (!res.ok) {
    if (res.status === 404) {
      throw new ApiError(
        `接口不存在：${method} ${url}（服务端可能不是最新版本，请重新编译并重启后端）`,
        ErrorCode.APINotFound,
        res.status,
      )
    }
    throw new ApiError(`请求失败（HTTP ${res.status}）`, res.status, res.status)
  }
  return { data: json.data as T, meta: json.meta }
}

/** 二进制下载结果 */
export interface BlobResult {
  blob: Blob
  filename: string
}

/**
 * 下载二进制（导出 xlsx 等）。
 *
 * 为什么不复用 request：它一律按 JSON 解析包络，拿到 xlsx 会直接抛解析错误。
 * 这里保持同一套凭证与超时策略，但只在失败时尝试按 JSON 读 error 段——
 * 后端导出失败仍然是标准包络，成功才是文件流。
 */
export async function requestBlob(url: string, options: RequestOptions = {}): Promise<BlobResult> {
  if (!accessToken && !options.retried && readStored().refreshToken) {
    await refreshSession()
  }

  const { method = 'POST', data, headers = {}, timeout = 120000, retried = false } = options
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), timeout)

  let res: Response
  try {
    res = await fetch(BASE_URL + url, {
      method,
      headers: {
        'Content-Type': 'application/json',
        ...(accessToken ? { Authorization: `Bearer ${accessToken}` } : {}),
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

  if (!res.ok) {
    const json = (await res.json().catch(() => ({}))) as {
      error?: { code: number; message: string; detail?: unknown; traceId?: string }
    }
    const code = json.error?.code ?? -1
    if (res.status === 401 && retried === false) {
      const ok = await refreshSession()
      if (ok) return requestBlob(url, { ...options, retried: true })
    }
    throw new ApiError(
      json.error?.message || `下载失败（HTTP ${res.status}）`,
      code,
      res.status,
      json.error?.detail,
      json.error?.traceId,
    )
  }

  const blob = await res.blob()
  return { blob, filename: parseFilename(res.headers.get('Content-Disposition')) }
}

/** 上传成功的文件元信息（与后端 file.FileView 的常用字段对齐） */
export interface UploadedFile {
  id: number
  originalName: string
  purpose: string
  sizeBytes: number
  sha256: string
}

/**
 * 小文件直传（POST /files，multipart）。
 *
 * 两个必须遵守的服务端约定：
 *   ① 普通字段（purpose/bizType/sha256）必须排在 file **之前**——服务端是流式
 *      MultipartReader，读到 file 就 `break` 了，后面的字段永远读不到；
 *   ② 不能手写 Content-Type，浏览器要自己带 boundary，手写会让整个请求解析失败。
 *
 * 上限由后端的 purpose 规则决定（geo_import 200 MB / other 8 MB），
 * 超限会在服务端回 90004，这里不重复判，避免两处阈值不一致。
 */
export async function uploadFileApi(
  file: File,
  opts: { purpose: string; bizType?: string; mineId: number },
): Promise<UploadedFile> {
  if (!accessToken && readStored().refreshToken) {
    await refreshSession()
  }
  const form = new FormData()
  form.append('purpose', opts.purpose)
  if (opts.bizType) form.append('bizType', opts.bizType)
  form.append('file', file)

  let res: Response
  try {
    res = await fetch(`${BASE_URL}/files`, {
      method: 'POST',
      headers: {
        ...(accessToken ? { Authorization: `Bearer ${accessToken}` } : {}),
        'X-Mine-Id': String(opts.mineId),
      },
      body: form,
    })
  } catch {
    throw new ApiError('上传失败：网络异常或文件过大导致连接中断', -1, 0)
  }

  const json = (await res.json().catch(() => ({}))) as {
    data?: UploadedFile
    error?: { code: number; message: string; detail?: unknown; traceId?: string }
  }
  if (!res.ok || json.error) {
    const code = json.error?.code ?? res.status
    if (res.status === 401) handleUnauthorized()
    throw new ApiError(
      json.error?.message || `上传失败（HTTP ${res.status}）`,
      code,
      res.status,
      json.error?.detail,
      json.error?.traceId,
    )
  }
  if (!json.data) throw new ApiError('上传成功但服务端未返回文件信息', -1, res.status)
  return json.data
}

/** 解析 Content-Disposition：优先取 RFC 5987 的 filename*，退化为 filename，最后给默认名。 */
export function parseFilename(header: string | null): string {
  if (!header) return 'export.xlsx'
  const star = /filename\*=UTF-8''([^;]+)/i.exec(header)
  if (star?.[1]) {
    try {
      return decodeURIComponent(star[1])
    } catch {
      return star[1]
    }
  }
  const plain = /filename="?([^";]+)"?/i.exec(header)
  return plain?.[1] ?? 'export.xlsx'
}
