import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  exportContourDxfApi,
  exportSectionDxfApi,
  getDtmContoursApi,
  getDtmProfileApi,
} from './surface'
import { saveAuth } from './request'

/**
 * B-07 等高线/剖面接口的契约测试。
 *
 * 锁的是"前端怎么拼 URL / 怎么发导出请求"：后端参数名是 x1/y1/x2/y2、
 * 导出走 POST（参数太多塞不进 query）、文件名叫 RFC 5987 的 filename*。
 * 这些写错都不会报类型错，只会在运行时变成一个 400 或下载到 export.dxf。
 */

function mockJson(body: unknown) {
  const fn = vi.fn().mockResolvedValue({
    ok: true,
    status: 200,
    json: async () => ({ data: body }),
    text: async () => JSON.stringify({ data: body }),
    headers: new Headers(),
  })
  vi.stubGlobal('fetch', fn)
  return fn
}

function mockBlob(content: string, disposition: string) {
  const fn = vi.fn().mockResolvedValue({
    ok: true,
    status: 200,
    blob: async () => new Blob([content]),
    json: async () => ({}),
    headers: new Headers({ 'Content-Disposition': disposition }),
  })
  vi.stubGlobal('fetch', fn)
  return fn
}

beforeEach(() => {
  localStorage.clear()
  saveAuth({ accessToken: 'test-token' })
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('B-07 等高线 / 剖面接口', () => {
  it('等高线：interval 必带，indexEvery/simplifyTol 可选', async () => {
    const fn = mockJson({ lines: [] })
    await getDtmContoursApi(1, 73, { interval: 5 })
    const url = String(fn.mock.calls[0][0])
    expect(url).toContain('/surface/dtms/73/contours')
    expect(url).toContain('interval=5')
    expect(url).not.toContain('indexEvery')

    const fn2 = mockJson({ lines: [] })
    await getDtmContoursApi(1, 73, { interval: 2, indexEvery: 5, simplifyTol: 0.1 })
    const url2 = String(fn2.mock.calls[0][0])
    expect(url2).toContain('interval=2')
    expect(url2).toContain('indexEvery=5')
    expect(url2).toContain('simplifyTol=0.1')
  })

  it('剖面查询：四个坐标必须原样传（参数名 x1/y1/x2/y2，不是 from/to）', async () => {
    const fn = mockJson({ points: [] })
    await getDtmProfileApi(1, 73, { x1: 500000, y1: 4000000, x2: 500500, y2: 4000500 })
    const url = String(fn.mock.calls[0][0])
    expect(url).toContain('x1=500000')
    expect(url).toContain('y1=4000000')
    expect(url).toContain('x2=500500')
    expect(url).toContain('y2=4000500')
  })

  it('等高线导出：走 POST（参数在 body），并从 filename* 解出中文名', async () => {
    const fn = mockBlob(
      '0\nSECTION\n',
      "attachment; filename=\"export.dxf\"; filename*=UTF-8''%E5%8D%97%E5%9D%AA-%E7%AD%89%E9%AB%98%E7%BA%BF-5m.dxf",
    )
    const res = await exportContourDxfApi(1, 73, { interval: 5, indexEvery: 5 })
    const [url, init] = fn.mock.calls[0] as [string, RequestInit]
    expect(String(url)).toContain('/surface/dtms/73/export/contour-dxf')
    expect(init.method).toBe('POST')
    expect(JSON.parse(String(init.body))).toEqual({ interval: 5, indexEvery: 5 })
    // 必须拿到中文名而不是兜底的 export.dxf —— 否则用户下载一堆同名文件
    expect(res.filename).toBe('南坪-等高线-5m.dxf')
  })

  it('剖面导出：坐标放在 body 里，不是 query', async () => {
    const fn = mockBlob('0\nSECTION\n', 'attachment; filename="s.dxf"')
    await exportSectionDxfApi(1, 73, { x1: 1, y1: 2, x2: 3, y2: 4 })
    const [url, init] = fn.mock.calls[0] as [string, RequestInit]
    expect(String(url)).toContain('/surface/dtms/73/export/section-dxf')
    expect(init.method).toBe('POST')
    expect(JSON.parse(String(init.body))).toEqual({ x1: 1, y1: 2, x2: 3, y2: 4 })
    // query 里不该出现坐标（后端从 body 读）
    expect(String(url)).not.toContain('x1=')
  })
})
