import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  createBalanceApi,
  createDtmApi,
  createVolumeApi,
  exportContourDxfApi,
  exportSectionDxfApi,
  getDtmContoursApi,
  getDtmProfileApi,
  getVolumeApi,
  importPointSetApi,
  listBalancesApi,
  listVolumesApi,
} from './surface'
import { saveAuth, uploadFileApi } from './request'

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

/**
 * PG-51/53/55 用到的写接口契约。
 *
 * 这些接口写错不会报类型错：方法写 GET 会 405、路径少一段会 10004、
 * tin 法多带 gridSpacing 会被后端当参数矛盾拒掉。所以这里逐条锁住。
 */
describe('体积 / 平衡 / 构网 / 点集接口', () => {
  it('体积走 /surface/volumes/{method}，方法名进 URL 不进 body', async () => {
    const fn = mockJson({ taskId: 9, code: 'VOL-1', method: 'grid', status: 'queued' })
    await createVolumeApi(1, 'grid', {
      upperDtmId: 11,
      lowerDtmId: 12,
      gridSpacing: 2,
      minThickness: 0.1,
      layerDsl: '1100 20 1200 ; sum(net_volume)',
    })
    const [url, init] = fn.mock.calls[0] as [string, RequestInit]
    expect(String(url)).toBe('/api/v1/surface/volumes/grid')
    expect(init.method).toBe('POST')
    const body = JSON.parse(String(init.body))
    expect(body).toMatchObject({ upperDtmId: 11, lowerDtmId: 12, gridSpacing: 2, minThickness: 0.1 })
    // method 由路径决定，body 里再带一份会让后端两处不一致时难以定位
    expect(body.method).toBeUndefined()
  })

  it('三角网法的请求体只有两期 DTM（不塞格距与分层）', async () => {
    const fn = mockJson({ taskId: 9, code: 'VOL-2', method: 'tin', status: 'queued' })
    await createVolumeApi(1, 'tin', { upperDtmId: 11, lowerDtmId: 12 })
    const [, init] = fn.mock.calls[0] as [string, RequestInit]
    expect(JSON.parse(String(init.body))).toEqual({ upperDtmId: 11, lowerDtmId: 12 })
  })

  it('平衡：targetMode 与 targetElevation 一起进 body（0 也要保留）', async () => {
    const fn = mockJson({ taskId: 10, code: 'BAL-1', targetMode: 'elevation', status: 'queued' })
    await createBalanceApi(1, { dtmId: 7, targetMode: 'elevation', targetElevation: 0, tolerance: 0.005 })
    const [url, init] = fn.mock.calls[0] as [string, RequestInit]
    expect(String(url)).toBe('/api/v1/surface/balances')
    expect(init.method).toBe('POST')
    const body = JSON.parse(String(init.body))
    // 0 是合法标高：JSON.stringify 会保留 0，null 才会被丢掉语义
    expect(body.targetElevation).toBe(0)
    expect(body.targetMode).toBe('elevation')
  })

  it('构网：必填 pointSetId，inside 模式带 boundaryWkt', async () => {
    const fn = mockJson({ dtmId: 21, taskId: 11, status: 'building' })
    await createDtmApi(1, {
      code: 'DTM-1',
      pointSetId: 5,
      mode: 'inside',
      boundaryWkt: 'POLYGON((0 0, 1 0, 1 1, 0 0))',
      maxEdge: 50,
    })
    const [url, init] = fn.mock.calls[0] as [string, RequestInit]
    expect(String(url)).toBe('/api/v1/surface/dtms')
    expect(init.method).toBe('POST')
    expect(JSON.parse(String(init.body))).toMatchObject({
      code: 'DTM-1',
      pointSetId: 5,
      mode: 'inside',
      maxEdge: 50,
    })
  })

  it('点集导入：fileId 与 datasetId 不会同时出现语义混淆（各自来源分开传）', async () => {
    const fn = mockJson({ pointSet: { id: 3 }, dedupe: {}, anomalyCount: 0, skippedLines: 0 })
    await importPointSetApi(1, {
      code: 'PS-1',
      sourceType: 'csv',
      fileId: 42,
      dedupeRule: 'average',
      dedupeDist: 0.01,
      mapping: { e: '东坐标', n: '北坐标', z: '高程' },
    })
    const [url, init] = fn.mock.calls[0] as [string, RequestInit]
    expect(String(url)).toBe('/api/v1/surface/point-sets/import')
    const body = JSON.parse(String(init.body))
    expect(body.fileId).toBe(42)
    expect(body.sourceType).toBe('csv')
    expect(body.mapping).toEqual({ e: '东坐标', n: '北坐标', z: '高程' })
  })

  it('结果列表：limit 进 query，返回 items 而不是裸数组', async () => {
    const fn = mockJson({ items: [{ id: 1, code: 'V' }] })
    const rows = await listVolumesApi(1, { limit: 30 })
    const url = String(fn.mock.calls[0][0])
    expect(url).toContain('/surface/volumes?')
    expect(url).toContain('limit=30')
    expect(rows).toHaveLength(1)
  })

  it('平衡列表：dtmId 过滤要走 query（不是 path）', async () => {
    const fn = mockJson({ items: [] })
    await listBalancesApi(1, { dtmId: 7 })
    expect(String(fn.mock.calls[0][0])).toContain('/surface/balances?dtmId=7')
  })

  it('结果详情按 id 取，不拼在集合路径后', async () => {
    const fn = mockJson({ id: 15, code: 'V' })
    await getVolumeApi(1, 15)
    expect(String(fn.mock.calls[0][0])).toBe('/api/v1/surface/volumes/15')
  })
})

describe('uploadFileApi（multipart 直传）', () => {
  it('purpose/bizType 必须排在 file 之前——服务端读到 file 就 break', async () => {
    const fn = mockJson({ id: 88, originalName: 'a.csv', purpose: 'geo_import', sizeBytes: 10, sha256: 'x' })
    const file = new File(['e,n,z\n1,2,3'], 'a.csv', { type: 'text/csv' })
    const res = await uploadFileApi(file, { purpose: 'geo_import', bizType: 'surface_pointset', mineId: 3 })

    const [url, init] = fn.mock.calls[0] as [string, RequestInit]
    expect(String(url)).toBe('/api/v1/files')
    expect(init.method).toBe('POST')

    const body = init.body as FormData
    expect([...body.keys()]).toEqual(['purpose', 'bizType', 'file'])
    expect(body.get('purpose')).toBe('geo_import')

    // 关键：不能手写 Content-Type，浏览器要自己带 boundary
    const headers = init.headers as Record<string, string>
    expect(headers['Content-Type']).toBeUndefined()
    expect(headers['X-Mine-Id']).toBe('3')
    expect(res.id).toBe(88)
  })

  it('服务端报错时抛 ApiError 并保留错误码（90004 超限等）', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: false,
        status: 400,
        json: async () => ({ error: { code: 90004, message: '文件超过上限' } }),
      }),
    )
    const file = new File(['x'], 'big.csv')
    await expect(uploadFileApi(file, { purpose: 'geo_import', mineId: 1 })).rejects.toMatchObject({
      code: 90004,
      message: '文件超过上限',
    })
  })
})
