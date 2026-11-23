/**
 * 地下测量（M5）接口封装：导线 / 测站 / 支距 / 断面。
 *
 * 覆盖 API-135（新建导线）、API-136（单组支距即成断面）、API-137（批量支距导入）、
 * API-138（断面列表），以及三条页面必需的读接口（导线列表/详情、测站、支距清单）。
 *
 * 数值约定：尺寸一律用 number（后端 numeric(10,3)，3 位小数足够米级精度），
 * 面积用 number 但只在界面上显示到 3 位——不要 parseFloat 后再回写后端字段。
 */
import { request } from './request'

function mineHeaders(mineId: number): Record<string, string> {
  return { 'X-Mine-Id': String(mineId) }
}

/** 导线视图（列表/详情共用）。 */
export interface TraverseView {
  id: number
  projectId: number | null
  code: string
  tunnelName: string
  levelId: number | null
  traverseType: string
  fromPoint: string
  toPoint: string
  totalLength: number | null
  stationCount: number
  offsetCount: number
  sectionCount: number
  createdAt: string
}

/** 测站视图。seq 是导线内的位置序号（1 起），由后端按录入顺序给出。 */
export interface StationView {
  id: number
  seq: number
  stationNo: string
  stationName: string
  e: number
  n: number
  z: number
  roofElev: number | null
  floorElev: number | null
  measuredAt: string | null
}

/** 支距视图。 */
export interface OffsetView {
  id: number
  stationSeq: number
  stepDist: number
  leftDist: number
  rightDist: number
  upHeight: number
  downHeight: number
  advanceMode: string
  groupKey: string
}

/** 断面视图。width/height 是包络尺寸，列表直接显示，不必再算。 */
export interface SectionView {
  id: number
  tunnelId: number | null
  traverseId: number | null
  sectionNo: string
  station: number | null
  sectionType: string
  area: number | null
  perimeter: number | null
  centerOffset: number
  sourceMode: string
  isClosed: boolean
  isInterpolated: boolean
  isActual: boolean
  width: number
  height: number
  params?: Record<string, unknown>
  createdAt: string
}

/** 导线详情。 */
export interface TraverseDetail {
  traverse: TraverseView
  stations: StationView[]
  sections: SectionView[]
}

export interface StationInput {
  stationNo: string
  stationName: string
  e: number
  n: number
  z: number
  roofElev?: number | null
  floorElev?: number | null
  measuredAt?: string
}

export interface CreateTraverseRequest {
  code: string
  tunnelName: string
  projectId?: number | null
  levelId?: number | null
  traverseType?: string
  stations: StationInput[]
}

export interface OffsetRequest {
  stationSeq: number
  stepDist: number
  leftDist: number
  rightDist: number
  upHeight: number
  downHeight: number
  advanceMode?: string
  sectionType?: string
  groupKey?: string | null
}

/** 单组支距录入的结果：后端同步成断面，这里带回面积与告警。 */
export interface OffsetResult {
  offset: OffsetView
  section: SectionView
  warnings: string[]
  /** 解析面积与几何面积是否在 0.5% 内（ALG-20 C3）。false 说明点列生成异常。 */
  areaMatched: boolean
}

export interface ImportRequest {
  traverseId: number
  fileId: number
  sectionType?: string
  groupKey?: string
}

export interface ImportStart {
  taskId: number
  traverseId: number
}

/** 导线列表（可按编号/巷道名模糊搜索）。 */
export async function listTraversesApi(mineId: number, keyword?: string): Promise<TraverseView[]> {
  const q = new URLSearchParams()
  if (keyword?.trim()) q.set('keyword', keyword.trim())
  const suffix = q.toString() ? `?${q.toString()}` : ''
  const res = await request<{ items: TraverseView[] }>(`/survey/traverses${suffix}`, {
    headers: mineHeaders(mineId),
  })
  return res.items ?? []
}

/** 新建导线（含测站，按数组顺序即导线走向）。 */
export async function createTraverseApi(mineId: number, body: CreateTraverseRequest): Promise<TraverseDetail> {
  return request<TraverseDetail>('/survey/traverses', {
    method: 'POST',
    headers: mineHeaders(mineId),
    data: body,
  })
}

/** 导线详情（含测站与断面）。 */
export async function getTraverseApi(mineId: number, id: number): Promise<TraverseDetail> {
  return request<TraverseDetail>(`/survey/traverses/${id}`, { headers: mineHeaders(mineId) })
}

/** 作废导线（连带测站、支距、断面）。 */
export async function deleteTraverseApi(mineId: number, id: number): Promise<void> {
  await request<unknown>(`/survey/traverses/${id}`, {
    method: 'DELETE',
    headers: mineHeaders(mineId),
  })
}

export async function listStationsApi(mineId: number, traverseId: number): Promise<StationView[]> {
  const res = await request<{ items: StationView[] }>(`/survey/traverses/${traverseId}/stations`, {
    headers: mineHeaders(mineId),
  })
  return res.items ?? []
}

export async function listOffsetsApi(mineId: number, traverseId: number): Promise<OffsetView[]> {
  const res = await request<{ items: OffsetView[] }>(`/survey/traverses/${traverseId}/offsets`, {
    headers: mineHeaders(mineId),
  })
  return res.items ?? []
}

/** 录入一组支距并即刻成断面（同步，200/201）。 */
export async function addOffsetApi(
  mineId: number,
  traverseId: number,
  body: OffsetRequest,
): Promise<OffsetResult> {
  return request<OffsetResult>(`/survey/traverses/${traverseId}/offsets`, {
    method: 'POST',
    headers: mineHeaders(mineId),
    data: body,
  })
}

export async function listSectionsApi(mineId: number, traverseId: number): Promise<SectionView[]> {
  const res = await request<{ items: SectionView[] }>(`/survey/traverses/${traverseId}/sections`, {
    headers: mineHeaders(mineId),
  })
  return res.items ?? []
}

/** 批量支距导入（202，返回 taskId 自行轮询）。 */
export async function startOffsetImportApi(mineId: number, body: ImportRequest): Promise<ImportStart> {
  return request<ImportStart>('/survey/offset-imports', {
    method: 'POST',
    headers: mineHeaders(mineId),
    data: body,
  })
}
