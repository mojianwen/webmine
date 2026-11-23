/**
 * 表面模型（M4）接口封装：DTM 与三维整网。
 *
 * 只封装 B-03 用到的三条 + 删除：
 *   · 列表/详情/整网来自设计 API-125/127 与补充接口 `/mesh`；
 *   · 体积算量的接口等 PG-53 页面开工时再加，避免这里是"没人用的空壳"；
 *   · B-07 等高线/剖面（`/contours`、`/profile`、两个 DXF 导出）见文件末尾。
 */
import { request, requestBlob, type BlobResult } from './request'

function mineHeaders(mineId: number): Record<string, string> {
  return { 'X-Mine-Id': String(mineId) }
}

export interface DtmView {
  id: number
  projectId: number | null
  code: string
  name: string
  pointSetId: number | null
  versionNo: number
  buildMethod: string
  pointCount: number
  faceCount: number
  chunkCount: number
  zMin: number | null
  zMax: number | null
  hasHole: boolean
  holeNote: string | null
  status: string
  /** 投影面积（m²），后端按边界算好；前端不重算，避免两个面积。 */
  area: number
  buildParams?: Record<string, unknown>
  createdAt: string
}

export interface DtmMeshResult {
  dtmId: number
  code: string
  name: string
  versionNo: number
  hasHole: boolean
  zMin: number | null
  zMax: number | null
  pointCount: number
  faceCount: number
  chunkCount: number
  /** 顶点为 [东, 北, 高程]，原始工程坐标（500000 量级），归一化在三维层做。 */
  vertices: [number, number, number][]
  faces: [number, number, number][]
}

/** 列表接口回的是 `{items: [...]}` 包络（与 geo/reserve 的列表一致），不是裸数组。 */
export async function listDtmsApi(mineId: number, projectId?: number): Promise<DtmView[]> {
  const q = new URLSearchParams()
  if (projectId) q.set('projectId', String(projectId))
  const suffix = q.toString() ? `?${q.toString()}` : ''
  const res = await request<{ items: DtmView[] }>(`/surface/dtms${suffix}`, {
    headers: mineHeaders(mineId),
  })
  return res.items ?? []
}

export function getDtmApi(mineId: number, id: number) {
  return request<DtmView>(`/surface/dtms/${id}`, { headers: mineHeaders(mineId) })
}

/**
 * 取整张网的顶点与索引。
 *
 * maxFaces 只能往小调（服务端有硬上限）：页面拿到 60001 时应提示"裁剪范围"，
 * 不要静默退回 preview——preview 会截断，三维里就变成"地形缺一角"。
 */
export function getDtmMeshApi(mineId: number, id: number, maxFaces?: number) {
  const q = new URLSearchParams()
  if (maxFaces && maxFaces > 0) q.set('maxFaces', String(maxFaces))
  const suffix = q.toString() ? `?${q.toString()}` : ''
  return request<DtmMeshResult>(`/surface/dtms/${id}/mesh${suffix}`, { headers: mineHeaders(mineId) })
}

export function deleteDtmApi(mineId: number, id: number) {
  return request<{ deleted: boolean }>(`/surface/dtms/${id}`, {
    method: 'DELETE',
    headers: mineHeaders(mineId),
  })
}

// ===== B-07 等高线 / 剖面 =====

/** 一条等高线：同高程的连续折线；closed=true 表示闭合环。 */
export interface ContourLineDto {
  elevation: number
  points: [number, number][]
  closed: boolean
  /** 计曲线（每 N 条一条，图上加粗） */
  index: boolean
}

export interface ContourResult {
  interval: number
  indexEvery: number
  zMin: number
  zMax: number
  levels: number[]
  lines: ContourLineDto[]
  triangleCount: number
  segmentCount: number
  /** 点数不足被丢弃的碎线数 */
  droppedLines: number
}

export interface ProfilePointDto {
  /** 沿剖切线的累计距离（m） */
  dist: number
  z: number
}

export interface SectionProfileResult {
  p0: [number, number]
  p1: [number, number]
  length: number
  zMin: number
  zMax: number
  points: ProfilePointDto[]
  /** 落在地形覆盖范围内的长度 */
  covered: number
  /** 超出地形覆盖的长度（>0 说明剖切线两端伸到地形外） */
  outRange: number
}

export interface ContourQuery {
  interval: number
  indexEvery?: number
  simplifyTol?: number
}

export interface SectionQuery {
  x1: number
  y1: number
  x2: number
  y2: number
  simplifyTol?: number
  gridDist?: number
  gridElev?: number
}

export function getDtmContoursApi(mineId: number, id: number, q: ContourQuery) {
  const p = new URLSearchParams({ interval: String(q.interval) })
  if (q.indexEvery) p.set('indexEvery', String(q.indexEvery))
  if (q.simplifyTol) p.set('simplifyTol', String(q.simplifyTol))
  return request<ContourResult>(`/surface/dtms/${id}/contours?${p.toString()}`, {
    headers: mineHeaders(mineId),
  })
}

export function getDtmProfileApi(mineId: number, id: number, q: SectionQuery) {
  const p = new URLSearchParams({
    x1: String(q.x1), y1: String(q.y1), x2: String(q.x2), y2: String(q.y2),
  })
  if (q.simplifyTol) p.set('simplifyTol', String(q.simplifyTol))
  return request<SectionProfileResult>(`/surface/dtms/${id}/profile?${p.toString()}`, {
    headers: mineHeaders(mineId),
  })
}

/** 导出等高线 DXF（POST 才能带完整的导出参数，与后端签名一致）。 */
export function exportContourDxfApi(mineId: number, id: number, q: ContourQuery): Promise<BlobResult> {
  return requestBlob(`/surface/dtms/${id}/export/contour-dxf`, {
    method: 'POST',
    data: q,
    headers: mineHeaders(mineId),
  })
}

/** 导出剖面 DXF（局部坐标：X = 累计距离，Y = 高程）。 */
export function exportSectionDxfApi(mineId: number, id: number, q: SectionQuery): Promise<BlobResult> {
  return requestBlob(`/surface/dtms/${id}/export/section-dxf`, {
    method: 'POST',
    data: q,
    headers: mineHeaders(mineId),
  })
}
