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
  /** 导线编号与巷道名（PG-61 列表要显示"哪条巷道第几段"）。 */
  traverseCode?: string
  tunnelName?: string
  /** 乐观锁版本号：改断面时必须回传，否则并发保存会覆盖他人改动。 */
  version?: number
  /**
   * 局部轮廓点列 (U,V)，画剖面示意图用。
   * pointsAvailable=false 表示这条断面没存点列（M5-3 之前的历史数据），
   * 此时**不要**用 width/height 凑形状——半圆拱会被画成矩形，图上看着正常但形状是错的。
   */
  points?: Array<[number, number]>
  pointsAvailable: boolean
}

/** 断面检索条件（PG-61）。 */
export interface SectionFilter {
  keyword?: string
  traverseId?: number
  sectionType?: string
  isClosed?: boolean
  isInterpolated?: boolean
  limit?: number
  offset?: number
}

/** 断面检索结果（带总数，列表页显示"共 N 条"并翻页）。 */
export interface SectionListResult {
  items: SectionView[]
  total: number
}

/** 改断面（API-139）。面积永远由服务端重算，不接受客户端传值。 */
export interface UpdateSectionRequest {
  version?: number
  centerOffset?: number
  keyPoints?: Array<[number, number]>
  width?: number
  wallHeight?: number
  samples?: number
  sectionType?: string
}

/** 拱部实测点内插（API-140）。dryRun=true 时只算不落库，供预览。 */
export interface InterpolateArchRequest {
  traverseId: number
  station: number
  sectionNo?: string
  sectionId?: number
  width: number
  wallHeight: number
  keyPoints: Array<[number, number]>
  samples?: number
  centerOffset?: number
  dryRun?: boolean
}

/** 内插结果（含界面按 UI-69 恒显的两个读数）。 */
export interface InterpolateArchResult {
  section: SectionView
  crownRise: number
  haunchRise: number
  mirrored: boolean
  warnings: string[]
  areaMatched: boolean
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

/** 跨导线检索断面（API-138，PG-61 数据源）。 */
export async function searchSectionsApi(
  mineId: number,
  filter: SectionFilter = {},
): Promise<SectionListResult> {
  const q = new URLSearchParams()
  if (filter.keyword?.trim()) q.set('keyword', filter.keyword.trim())
  if (filter.traverseId) q.set('traverseId', String(filter.traverseId))
  if (filter.sectionType) q.set('sectionType', filter.sectionType)
  // 布尔参数只在"用户真的选了"时带上：?isClosed=false 与"不筛"是两回事，
  // 用三元默认 false 会让默认视图只显示未闭合断面——一个很难意识到自己踩了的坑。
  if (filter.isClosed !== undefined) q.set('isClosed', String(filter.isClosed))
  if (filter.isInterpolated !== undefined) q.set('isInterpolated', String(filter.isInterpolated))
  if (filter.limit) q.set('limit', String(filter.limit))
  if (filter.offset) q.set('offset', String(filter.offset))
  const suffix = q.toString() ? `?${q.toString()}` : ''
  const res = await request<SectionListResult>(`/survey/sections${suffix}`, {
    headers: mineHeaders(mineId),
  })
  return { items: res.items ?? [], total: res.total ?? 0 }
}

/** 取单条断面。 */
export async function getSectionApi(mineId: number, id: number): Promise<SectionView> {
  return request<SectionView>(`/survey/sections/${id}`, { headers: mineHeaders(mineId) })
}

/** 改断面（API-139）：重算面积、闭合标记，并重写世界坐标几何。 */
export async function updateSectionApi(
  mineId: number,
  id: number,
  body: UpdateSectionRequest,
): Promise<SectionView> {
  return request<SectionView>(`/survey/sections/${id}`, {
    method: 'PUT',
    headers: mineHeaders(mineId),
    data: body,
  })
}

/** 拱部实测点内插三心拱（API-140）。dryRun 预览不落库。 */
export async function interpolateArchApi(
  mineId: number,
  body: InterpolateArchRequest,
): Promise<InterpolateArchResult> {
  return request<InterpolateArchResult>('/survey/sections/actions/interpolate-arch', {
    method: 'POST',
    headers: mineHeaders(mineId),
    data: body,
  })
}

// ===== 巷道实体（M5-4 / PG-62）=====

/**
 * SolidView 巷道实体视图。
 *
 * volume 是 SFCGAL 算的合并后（或单条）真实体积；
 * volumeBeforeMerge 是"不合并会算多少"，两者之差就是虚拟增量（virtualVolume）。
 * 这三个数必须同屏展示——现场只信"少算了多少"，不信"合并成功了"。
 */
export interface SolidView {
  id: number
  code: string
  traverseId: number | null
  traverseCode: string
  tunnelName: string
  faceCount: number
  vertexCount: number
  volume: number | null
  volumeBeforeMerge: number | null
  virtualVolume: number | null
  isClosed: boolean
  isSelfIntersect: boolean
  exitCheckPassed: boolean
  status: 'building' | 'ready' | 'invalid'
  mergedTraverseIds: number[]
  mergeRecord?: unknown
  bbox?: string
  validatedAt?: string
  createdAt?: string
  version: number
}

export interface SolidListResult {
  items: SolidView[]
  total: number
}

export interface BuildSolidRequest {
  projectId?: number
  /** 蒙皮单元。设计文档叫 tunnelIds，这里按实际数据链路用导线 id（见后端文件头说明）。 */
  traverseIds: number[]
  /** 每断面统一到的点数；0/不传 = 取各断面最大点数。 */
  resampleCount?: number
  mergeCrossing?: boolean
  checkExits?: boolean
}

export interface SkippedTraverse {
  traverseId: number
  traverseCode: string
  reason: string
}

export interface BuildSolidStart {
  taskId: number
  solidIds: number[]
  skipped: SkippedTraverse[]
  warnings: string[]
}

/** 提交实体生成（API-142，202 异步）。 */
export async function buildSolidsApi(
  mineId: number,
  body: BuildSolidRequest,
): Promise<BuildSolidStart> {
  const res = await request<BuildSolidStart>('/survey/solids', {
    method: 'POST',
    headers: mineHeaders(mineId),
    data: body,
  })
  return {
    taskId: res.taskId,
    solidIds: res.solidIds ?? [],
    skipped: res.skipped ?? [],
    warnings: res.warnings ?? [],
  }
}

/** 实体列表。status 为空表示不筛。 */
export async function listSolidsApi(
  mineId: number,
  params: { status?: string; limit?: number; offset?: number } = {},
): Promise<SolidListResult> {
  const q = new URLSearchParams()
  // 空字符串表示"不筛"，不能传 status=（后端会当成非法值）
  if (params.status) q.set('status', params.status)
  if (params.limit) q.set('limit', String(params.limit))
  if (params.offset) q.set('offset', String(params.offset))
  const suffix = q.toString() ? `?${q.toString()}` : ''
  const res = await request<SolidListResult>(`/survey/solids${suffix}`, {
    headers: mineHeaders(mineId),
  })
  return { items: res.items ?? [], total: res.total ?? 0 }
}

/** 实体详情。 */
export async function getSolidApi(mineId: number, id: number): Promise<SolidView> {
  return request<SolidView>(`/survey/solids/${id}`, { headers: mineHeaders(mineId) })
}

// ===== 出口检查（PG-62 面板 / API-143、API-144）=====

/** 出口点（世界坐标）。 */
export interface ExitPoint {
  e: number
  n: number
  z: number
}

/**
 * 出口清单的一行。
 *
 * distance / angleDeg / edgeCount 是判定依据，界面必须显示：只给"假出口"
 * 三个字，用户不知道该去补一段中线还是重画断面。
 */
export interface ExitView {
  seq: number
  point?: ExitPoint
  isFalseExit: boolean
  status: 'pending' | 'confirmed' | 'rejected'
  controlObjectId: number | null
  note?: string
  /** 端面沿巷道走向偏离中线端点的距离（m）——出口判定用的就是它 */
  distance?: number
  /** 断面形心相对中线的横向偏心（m）：拱形断面 0.8 m 量级，属形状不属缺陷 */
  offset?: number
  angleDeg?: number
  edgeCount?: number
  neighborRef?: string
  reason?: string
  confirmedAt?: string
}

export interface ExitCheckResult {
  solidId: number
  exits: ExitView[]
  /** 闸门：false 时该实体禁止进入岔口裁剪与计量。 */
  exitCheckPassed: boolean
  trueCount: number
  falseCount: number
  warnings: string[]
}

export interface ConfirmExitItem {
  seq: number
  decision: 'confirmed' | 'rejected'
  controlObjectId?: number | null
  note?: string
}

/** 读出口清单（不写库）。 */
export async function listExitsApi(mineId: number, solidId: number): Promise<ExitCheckResult> {
  const res = await request<ExitCheckResult>(`/survey/solids/${solidId}/exits`, {
    headers: mineHeaders(mineId),
  })
  return { ...res, exits: res.exits ?? [], warnings: res.warnings ?? [] }
}

/**
 * 重跑出口检查（写库）。
 *
 * 单独一个动作而不是并进 GET：检查会生成/更新 sur_exit_check，放进 GET 会让
 * 刷新页面变成一次写操作，浏览器预取、后退都可能触发它。
 */
export async function checkExitsApi(mineId: number, solidId: number): Promise<ExitCheckResult> {
  const res = await request<ExitCheckResult>(`/survey/solids/${solidId}/actions/check-exits`, {
    method: 'POST',
    headers: mineHeaders(mineId),
  })
  return { ...res, exits: res.exits ?? [], warnings: res.warnings ?? [] }
}

/** 确认/驳回出口（API-144）。假出口确认必须带 controlObjectId，驳回必须带 ≥10 字理由。 */
export async function confirmExitsApi(
  mineId: number,
  solidId: number,
  exits: ConfirmExitItem[],
): Promise<ExitCheckResult> {
  const res = await request<ExitCheckResult>(
    `/survey/solids/${solidId}/actions/confirm-exits`,
    { method: 'POST', headers: mineHeaders(mineId), data: { exits } },
  )
  return { ...res, exits: res.exits ?? [], warnings: res.warnings ?? [] }
}

// ===== 岔口裁剪与计量（PG-63 / API-145、API-146）=====

export interface ClipRequest {
  projectId?: number
  targetSolidId: number
  /** 留空时后端自动检出所有相交实体。 */
  overlapSolidIds?: number[]
  /** 验收期次 YYYY-MM；留空取当月。 */
  periodName?: string
  supportType?: string
  supportQty?: string
}

export interface ClipStart {
  taskId: number
  targetSolidId: number
  overlapSolidIds: number[]
  warnings: string[]
}

/** 提交岔口裁剪（202 异步）。 */
export async function clipJunctionApi(
  mineId: number,
  body: ClipRequest,
): Promise<ClipStart> {
  const res = await request<ClipStart>('/survey/junctions/clip', {
    method: 'POST',
    headers: mineHeaders(mineId),
    data: body,
  })
  return {
    taskId: res.taskId,
    targetSolidId: res.targetSolidId,
    overlapSolidIds: res.overlapSolidIds ?? [],
    warnings: res.warnings ?? [],
  }
}

/** 一行裁剪留痕：三列同屏（UI-70）。 */
export interface ClipRow {
  id: number
  targetSolidId: number
  overlapSolidId: number | null
  overlapCode: string
  seq: number
  volumeBefore: number | null
  clipVolume: number | null
  /** 生成列（库里 = volume_before − clip_volume），前端不回写。 */
  volumeAfter: number | null
  resultFileId?: number | null
  createdAt?: string
}

export async function listClipsApi(mineId: number, targetSolidId: number): Promise<ClipRow[]> {
  const res = await request<{ items: ClipRow[] }>(
    `/survey/junctions/clips?targetSolidId=${targetSolidId}`,
    { headers: mineHeaders(mineId) },
  )
  return res.items ?? []
}

/** 验收工程量（含三列汇总）。 */
export interface QuantityView {
  id: number
  period: string
  volume: number | null
  isClipped: boolean
  solidId: number | null
  solidCode: string
  tunnelId: number | null
  tunnelName: string
  supportType?: string
  method: string
  volumeBefore: number | null
  clipVolume: number | null
  createdAt?: string
}

export interface QuantityListResult {
  items: QuantityView[]
  total: number
}

export async function listQuantitiesApi(
  mineId: number,
  params: { period?: string; limit?: number; offset?: number } = {},
): Promise<QuantityListResult> {
  const q = new URLSearchParams()
  if (params.period) q.set('period', params.period)
  if (params.limit) q.set('limit', String(params.limit))
  if (params.offset) q.set('offset', String(params.offset))
  const suffix = q.toString() ? `?${q.toString()}` : ''
  const res = await request<QuantityListResult>(`/survey/quantities${suffix}`, {
    headers: mineHeaders(mineId),
  })
  return { items: res.items ?? [], total: res.total ?? 0 }
}

// ===== 巷道（M5-6 补：腰线、出图、按巷道分组的计量都要它）=====

export interface TunnelView {
  id: number
  tunnelNo: string
  name: string
  tunnelType: string
  tunnelTypeName: string
  levelId: number | null
  length: number | null
  traverseId: number | null
  stationCount: number
  sectionCount: number
  gradeLineCount: number
  createdAt: string
}

export async function listTunnelsApi(mineId: number, keyword = ''): Promise<TunnelView[]> {
  const suffix = keyword ? `?keyword=${encodeURIComponent(keyword)}` : ''
  const res = await request<{ items: TunnelView[] }>(`/survey/tunnels${suffix}`, {
    headers: mineHeaders(mineId),
  })
  return res.items ?? []
}

/** 从导线派生巷道（幂等：同一条导线再派生只会更新中线与名称）。 */
export async function deriveTunnelsApi(
  mineId: number,
  traverseIds: number[],
): Promise<{ tunnelIds: number[]; tunnels: TunnelView[]; warnings: string[] }> {
  const res = await request<{ tunnelIds: number[]; tunnels: TunnelView[]; warnings: string[] }>(
    '/survey/tunnels',
    { method: 'POST', headers: mineHeaders(mineId), data: { traverseIds } },
  )
  return {
    tunnelIds: res.tunnelIds ?? [],
    tunnels: res.tunnels ?? [],
    warnings: res.warnings ?? [],
  }
}

// ===== 腰线（PG-64 / API-141）=====

export interface GradeBuildRequest {
  tunnelId?: number
  traverseId?: number
  code?: string
  extendStart?: number
  extendEnd?: number
  densifyDist?: number
  maxSlope?: number
  tolResidual?: number
  datum?: 'roof' | 'floor' | 'center'
  zOffset?: number
  ackNonMonotonic?: boolean
}

export interface GradeSegmentView {
  index: number
  l0: number
  l1: number
  z0: number
  z1: number
  /** 小数（0.005 = 5‰）。 */
  slope: number
  permille: number
  percent: number
  overLimit: boolean
}

export interface GradeStationPoint {
  seq: number
  stationNo: string
  l: number
  z: number
  offset: number
  zSource: string
}

export interface GradeProfilePoint {
  l: number
  z: number
  slope: number
  extended: boolean
}

export interface GradeIssueView {
  kind: string
  index: number
  message: string
  blocking: boolean
}

export interface GradeView {
  id: number
  tunnelId: number
  tunnelNo: string
  tunnelName: string
  code: string
  length: number
  pointCount: number
  extendStart: number
  extendEnd: number
  densifyDist: number
  avgSlope: number
  maxSlope: number
  avgSlopePermille: number
  maxSlopePermille: number
  slopeDirection: string
  isMonotonic: boolean
  segments: GradeSegmentView[]
  points: GradeStationPoint[]
  profile: GradeProfilePoint[]
  residuals: number[]
  kinks: number[]
  maxResidual: number
  maxKink: number
  issues: GradeIssueView[]
  warnings: string[]
  datum: string
  zOffset: number
  centerline?: string
  createdAt?: string
  version: number
}

export async function buildGradeLineApi(mineId: number, body: GradeBuildRequest): Promise<GradeView> {
  const res = await request<GradeView>('/survey/grade-lines', {
    method: 'POST',
    headers: mineHeaders(mineId),
    data: body,
  })
  return {
    ...res,
    segments: res.segments ?? [],
    points: res.points ?? [],
    profile: res.profile ?? [],
    residuals: res.residuals ?? [],
    kinks: res.kinks ?? [],
    issues: res.issues ?? [],
    warnings: res.warnings ?? [],
  }
}

export async function listGradeLinesApi(mineId: number, tunnelId?: number): Promise<GradeView[]> {
  const suffix = tunnelId ? `?tunnelId=${tunnelId}` : ''
  const res = await request<{ items: GradeView[] }>(`/survey/grade-lines${suffix}`, {
    headers: mineHeaders(mineId),
  })
  return res.items ?? []
}
