/**
 * 表面模型（M4）接口封装：点集 / DTM / 体积算量 / 土方平衡 / 等高线剖面。
 *
 * 覆盖设计 API-125~134 与三条补充接口（点集 5 条、分块二进制、结果列表/删除）。
 * 数值字段（体积、标高、误差）后端一律用**字符串**传，保留落库 6 位小数——
 * 前端不要 parseFloat 后再回写，否则 2450000.000001 这种值会被浮点吃掉一位。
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

// ===== 点集（PG-51 向导第一步）=====

/** 点集来源：csv / cass 需先上传文件拿 fileId；hole_collar 直接从钻孔孔口取点。 */
export type PointSetSource = 'csv' | 'cass' | 'hole_collar'

/** 平面重复点处理规则（与 pkg/calc.DedupeSurfacePoints 一致）。 */
export type DedupeRule = 'highest' | 'lowest' | 'average' | 'first'

export interface PointSetView {
  id: number
  projectId: number | null
  code: string
  name: string
  sourceType: string
  pointCount: number
  validCount: number
  anomalyCount: number
  zMin: number | null
  zMax: number | null
  dedupeRule: string
  dedupeDist: number
  srcFileId: number | null
  createdAt: string
}

/** CSV 列映射：值是**表头名**而不是列序号，插一列备注不会静默错位。 */
export interface ColumnMapping {
  no?: string
  code?: string
  e?: string
  n?: string
  z?: string
}

export interface ImportPointSetRequest {
  code: string
  name?: string
  projectId?: number | null
  sourceType: PointSetSource
  /** csv / cass 必填：先 POST /files 拿到的文件 id */
  fileId?: number
  /** hole_collar 可选：指定数据集（不传则取默认数据集） */
  datasetId?: number
  mapping?: ColumnMapping
  dedupeRule?: DedupeRule
  dedupeDist?: number
  zMin?: number
  zMax?: number
}

export interface DedupeStats {
  input: number
  output: number
  merged: number
  rule: string
  dist: number
}

export interface ImportPointSetResult {
  pointSet: PointSetView
  dedupe: DedupeStats
  anomalyCount: number
  /** 字段不足等被跳过的行数（不是错误，但要告诉用户） */
  skippedLines: number
}

export interface SurfacePointView {
  no: string
  code?: string
  e: number
  n: number
  z: number
  isAnomaly: boolean
  note?: string
}

export async function listPointSetsApi(mineId: number, projectId?: number): Promise<PointSetView[]> {
  const q = new URLSearchParams()
  if (projectId) q.set('projectId', String(projectId))
  const suffix = q.toString() ? `?${q.toString()}` : ''
  const res = await request<{ items: PointSetView[] }>(`/surface/point-sets${suffix}`, {
    headers: mineHeaders(mineId),
  })
  return res.items ?? []
}

export function getPointSetApi(mineId: number, id: number) {
  return request<PointSetView>(`/surface/point-sets/${id}`, { headers: mineHeaders(mineId) })
}

export async function listPointsApi(mineId: number, id: number, limit = 2000): Promise<SurfacePointView[]> {
  const res = await request<{ items: SurfacePointView[] }>(
    `/surface/point-sets/${id}/points?limit=${limit}`,
    { headers: mineHeaders(mineId) },
  )
  return res.items ?? []
}

export function importPointSetApi(mineId: number, body: ImportPointSetRequest) {
  return request<ImportPointSetResult>('/surface/point-sets/import', {
    method: 'POST',
    data: body,
    headers: mineHeaders(mineId),
  })
}

export function deletePointSetApi(mineId: number, id: number) {
  return request<{ deleted: boolean }>(`/surface/point-sets/${id}`, {
    method: 'DELETE',
    headers: mineHeaders(mineId),
  })
}

// ===== DTM 构网（PG-51）=====

/** 构网方式：scatter=散点，inside=闭合线内（inside 必须给 boundaryWkt）。 */
export type BuildMode = 'scatter' | 'inside'

export interface CreateDtmRequest {
  code: string
  name?: string
  projectId?: number | null
  pointSetId: number
  mode?: BuildMode
  boundaryWkt?: string
  /** 最大边长过滤（0 = 不过滤），单位米 */
  maxEdge?: number
  /** 最小角参数（仅用于质量统计） */
  minAngle?: number
}

/** 构网受理结果：202 异步，前端轮询 taskId 或 DTM 状态。 */
export interface CreateDtmResult {
  dtmId: number
  taskId: number
  status: string
}

export function createDtmApi(mineId: number, body: CreateDtmRequest) {
  return request<CreateDtmResult>('/surface/dtms', {
    method: 'POST',
    data: body,
    headers: mineHeaders(mineId),
  })
}

// ===== 体积算量（PG-53 / API-131 132 133）=====

export type VolumeMethod = 'tin' | 'grid'

export interface VolumeRequest {
  projectId?: number | null
  /** 结果编号；留空由后端按 VOL-TIN-日期-随机 生成 */
  code?: string
  upperDtmId: number
  lowerDtmId: number
  /** 计算范围 WKT 面；留空取两期边界交集 */
  boundaryWkt?: string
  /** 仅 grid：格距 0.1~10 m，默认 1 */
  gridSpacing?: number
  /** 仅 grid：最小厚度，默认 0.05，超过 10 会被拒 */
  minThickness?: number
  /** 仅 grid：分层报量表达式（PG-54） */
  layerDsl?: string
  levelId?: number | null
}

/** 受理响应。**没有 volumeId**：结果表无 status 列，id 要等任务 succeeded 后从 resultRef 拿。 */
export interface VolumeStartResult {
  taskId: number
  /** 仅无任务服务的同步装配会给 */
  volumeId?: number
  code: string
  method: string
  status: string
}

export interface VolumeLayerView {
  seq: number
  layerFrom: string
  layerTo: string
  isLastClosed: boolean
  clipVolume: string
  fillVolume: string
  netVolume: string
}

export interface VolumeCrossCheckView {
  volumeId: number
  method: string
  netVolume: string
  diffPct: number
  withinTol: boolean
  comparedAt: string
}

export interface VolumeView {
  id: number
  projectId: number | null
  code: string
  method: string
  upperDtmId: number
  lowerDtmId: number
  upperDtmVersion: number
  lowerDtmVersion: number
  boundarySource: string
  boundaryArea: number
  clipVolume: string
  fillVolume: string
  netVolume: string
  gridSpacing?: string
  minThickness?: string
  layerDsl?: string
  params: Record<string, unknown>
  layers: VolumeLayerView[]
  layerSumMatches: boolean
  /** 输入 DTM 变更后置 false：数值保留作历史，但不再代表当前图形 */
  isValid: boolean
  invalidReason?: string
  crossCheck?: VolumeCrossCheckView
  createdAt: string
}

/** 体积结果列表项（后端 ListVolumes 返回的轻量视图，字段少于详情） */
export type VolumeListItem = Pick<
  VolumeView,
  'id' | 'code' | 'method' | 'upperDtmId' | 'lowerDtmId' | 'clipVolume' | 'fillVolume' | 'netVolume' | 'isValid' | 'createdAt'
> & { invalidReason?: string }

export function createVolumeApi(mineId: number, method: VolumeMethod, body: VolumeRequest) {
  return request<VolumeStartResult>(`/surface/volumes/${method}`, {
    method: 'POST',
    data: body,
    headers: mineHeaders(mineId),
  })
}

export async function listVolumesApi(
  mineId: number,
  params: { projectId?: number; limit?: number } = {},
): Promise<VolumeListItem[]> {
  const q = new URLSearchParams()
  if (params.projectId) q.set('projectId', String(params.projectId))
  if (params.limit) q.set('limit', String(params.limit))
  const suffix = q.toString() ? `?${q.toString()}` : ''
  const res = await request<{ items: VolumeListItem[] }>(`/surface/volumes${suffix}`, {
    headers: mineHeaders(mineId),
  })
  return res.items ?? []
}

export function getVolumeApi(mineId: number, id: number) {
  return request<VolumeView>(`/surface/volumes/${id}`, { headers: mineHeaders(mineId) })
}

export function deleteVolumeApi(mineId: number, id: number) {
  return request<{ deleted: boolean }>(`/surface/volumes/${id}`, {
    method: 'DELETE',
    headers: mineHeaders(mineId),
  })
}

// ===== 土方平衡（PG-55 / B-05）=====

/** balance=求平衡标高（默认）；elevation=验算指定标高。 */
export type BalanceTargetMode = 'balance' | 'elevation'

export interface BalanceRequest {
  projectId?: number | null
  code?: string
  dtmId: number
  boundaryWkt?: string
  targetMode?: BalanceTargetMode
  /** 仅 elevation 模式必填；0 是合法标高，所以用 null 表示"没填" */
  targetElevation?: number | null
  /** 体积相对误差阈值，0 = 服务端默认 0.005；范围 1e-6 ~ 0.2 */
  tolerance?: number
}

export interface BalanceStartResult {
  taskId: number
  /** 仅同步装配会给 */
  balanceId?: number
  code: string
  targetMode: string
  status: string
}

export interface BalanceView {
  id: number
  code: string
  projectId: number | null
  dtmId: number
  dtmCode: string
  dtmVersion: number
  targetMode: string
  targetElevation?: string
  balanceElevation: string
  clipVolume: string
  fillVolume: string
  netVolume: string
  balanceError: string
  /** 相对误差百分比，界面直接显示"误差 0.42%" */
  balanceErrorPct: number
  iterations: number
  isConverged: boolean
  tolerance: number
  boundaryWkt?: string
  boundaryArea: number
  boundarySource: string
  params: Record<string, unknown>
  isValid: boolean
  invalidReason?: string
  createdAt: string
}

export type BalanceListItem = Pick<
  BalanceView,
  'id' | 'code' | 'dtmId' | 'dtmCode' | 'targetMode' | 'balanceElevation' | 'clipVolume' | 'fillVolume' | 'netVolume' | 'balanceErrorPct' | 'isConverged' | 'isValid' | 'createdAt'
> & { invalidReason?: string }

export function createBalanceApi(mineId: number, body: BalanceRequest) {
  return request<BalanceStartResult>('/surface/balances', {
    method: 'POST',
    data: body,
    headers: mineHeaders(mineId),
  })
}

export async function listBalancesApi(
  mineId: number,
  params: { projectId?: number; dtmId?: number; limit?: number } = {},
): Promise<BalanceListItem[]> {
  const q = new URLSearchParams()
  if (params.projectId) q.set('projectId', String(params.projectId))
  if (params.dtmId) q.set('dtmId', String(params.dtmId))
  if (params.limit) q.set('limit', String(params.limit))
  const suffix = q.toString() ? `?${q.toString()}` : ''
  const res = await request<{ items: BalanceListItem[] }>(`/surface/balances${suffix}`, {
    headers: mineHeaders(mineId),
  })
  return res.items ?? []
}

export function getBalanceApi(mineId: number, id: number) {
  return request<BalanceView>(`/surface/balances/${id}`, { headers: mineHeaders(mineId) })
}

export function deleteBalanceApi(mineId: number, id: number) {
  return request<{ deleted: boolean }>(`/surface/balances/${id}`, {
    method: 'DELETE',
    headers: mineHeaders(mineId),
  })
}
