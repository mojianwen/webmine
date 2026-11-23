import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, ErrorCode, request } from './request'
import { presentError } from '../lib/apiError'

/**
 * 请求层的错误归一化。
 *
 * 这里锁的是一个真实踩过的坑：M3 的页面已经上线，后端进程还是旧二进制
 * （路由表里没有 /reserve/*），gin 的 NoRoute 回的是裸 `{"error":"not found"}`。
 * 老代码把 `json.error.code` 读成 undefined、`message` 读成空串，
 * 界面最终只剩一句「业务处理失败」——把「后端版本旧」伪装成了业务故障。
 */

/** 取回被抛出的 ApiError（比 `.catch(e => e as ApiError)` 干净：后者推断成 unknown）。 */
async function apiErrorOf(p: Promise<unknown>): Promise<ApiError> {
  try {
    await p
  } catch (e) {
    return e as ApiError
  }
  throw new Error('本应抛出 ApiError，但请求成功了')
}

function mockFetch(status: number, body: unknown, isJson = true) {
  const text = isJson ? JSON.stringify(body) : String(body)
  const fn = vi.fn().mockResolvedValue({
    ok: status >= 200 && status < 300,
    status,
    json: async () => {
      if (!isJson) throw new SyntaxError('Unexpected token')
      return body
    },
    text: async () => text,
    headers: new Headers(),
  })
  vi.stubGlobal('fetch', fn)
  return fn
}

beforeEach(() => {
  localStorage.clear()
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('请求层错误归一化', () => {
  it('裸字符串 error（老 NoRoute 的 {"error":"not found"}）也要给出可执行的 10004', async () => {
    mockFetch(404, { error: 'not found' })

    await expect(request('/reserve/cutoff-schemes')).rejects.toMatchObject({
      code: ErrorCode.APINotFound,
      status: 404,
    })
    // 关键：message 不能再是空的，必须点出"接口不存在"和"服务端版本旧"
    await expect(request('/reserve/cutoff-schemes')).rejects.toThrow(/接口不存在/)
    await expect(request('/reserve/cutoff-schemes')).rejects.toThrow(/最新版本/)
  })

  it('标准错误包络原样透出 code 与 message', async () => {
    mockFetch(409, {
      error: { code: 50020, message: '边界品位高于最低工业品位', traceId: 'r-1' },
    })

    const err = await apiErrorOf(request('/reserve/cutoff-schemes'))
    expect(err).toBeInstanceOf(ApiError)
    expect(err.code).toBe(50020)
    expect(err.status).toBe(409)
    expect(err.message).toBe('边界品位高于最低工业品位')
    expect(err.traceId).toBe('r-1')
  })

  it('404 且响应不是 JSON 时也归一到 10004', async () => {
    mockFetch(404, '404 page not found', false)

    const err = await apiErrorOf(request('/reserve/segments'))
    expect(err.code).toBe(ErrorCode.APINotFound)
    expect(err.message).toContain('接口不存在')
  })

  it('非 404 的非 JSON 错误保留 HTTP 状态，不冒充业务码', async () => {
    mockFetch(502, 'Bad Gateway', false)

    const err = await apiErrorOf(request('/geo/holes'))
    expect(err.code).toBe(502)
    expect(err.message).toContain('HTTP 502')
  })

  it('10004 在界面上有专门的「后端没这个接口」提示', () => {
    const p = presentError(new ApiError('接口不存在：GET /x', ErrorCode.APINotFound, 404))
    expect(p.hint?.title).toBe('后端没有这个接口')
    expect(p.hint?.hint).toContain('重新')
  })
})
