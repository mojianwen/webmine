/**
 * 圈矿与储量模块接口客户端（M3 主线1，PG-40/41/42）。
 *
 * 约定与 geo.ts 一致：每个函数第一个参数是 mineId（后端 RequireMine 强制），
 * 页面切矿时能显式重拉。响应包络由 request.ts 统一解包。
 *
 * 与设计 7.2.5 的路径偏离（与后端 http.go 文件头同口径）：
 * 设计 API-102 是 POST /reserve/segments/actions/merge，实际挂在
 * POST /reserve/segments/{id}/actions/merge —— Gin 同一位置不允许静态段与 :id 共存。
 */
import { request } from './request'

function mineHeaders(mineId: number): Record<string, string> {
  return { 'X-Mine-Id': String(mineId) }
}

// ===== 视图类型（与后端 model.go / service.go 的 json tag 对齐）=====

/** 圈矿方案（含分区分项与预演快照）。 */
export interface CutoffSchemeView {
  id: number
  mineId: number
  projectId: number
  code: string
  name: string
  elementCode: string
  cutoffGrade: number
  industrialGrade: number | null
  minMinableThickness: number
  wastePartingThickness: number
  maxInternalWasteThickness: number
  minableByMerge: boolean
  oreDip: number
  thicknessType: string
  projectionType: string
  densityMode: string
  densityValue: number | null
  isCurrent: boolean
  createdAt: string
  updatedAt: string
  version: number
  remark: string | null
  items: CutoffItemView[]
  preview?: CutoffPreviewResult
}

/** 指标分区分项（按中段/岩性/孔型差异化取指标，空值继承方案默认）。 */
export interface CutoffItemView {
  id: number
  cutoffSchemeId: number
  zoneDim: string
  zoneCode: string
  cutoffGrade: number | null
  industrialGrade: number | null
  minMinableThickness: number | null
  wastePartingThickness: number | null
  oreDip: number | null
  densityValue: number | null
}

/** 建方案入参（API-098 / 未保存预演）。 */
export interface CutoffSchemeCreatePayload {
  projectId: number
  code: string
  name: string
  elementCode: string
  cutoffGrade: number
  industrialGrade?: number | null
  minMinableThickness: number
  wastePartingThickness: number
  maxInternalWasteThickness: number
  minableByMerge?: boolean
  oreDip: number
  thicknessType?: string
  projectionType?: string
  densityMode?: string
  densityValue?: number | null
  setCurrent?: boolean
  remark?: string | null
  items?: CutoffItemInput[]
}

export interface CutoffItemInput {
  zoneDim: string
  zoneCode: string
  cutoffGrade?: number | null
  industrialGrade?: number | null
  minMinableThickness?: number | null
  wastePartingThickness?: number | null
  oreDip?: number | null
  densityValue?: number | null
}

/** 预演请求（API-099）。 */
export interface CutoffPreviewPayload {
  datasetVersionId: number
  projectId?: number
  mode?: string
  elementCode?: string
  lithCodes?: string[]
  holeIds?: number[]
}

/** 单孔预演摘要。 */
export interface CutoffPreviewHole {
  holeId: number
  holeNo: string
  segments: number
  length: number
  avgGrade: number
  tableOut: number
}

/** 预演结果。 */
export interface CutoffPreviewResult {
  segmentCount: number
  totalLength: number
  avgGrade: number
  wasteCount: number
  wasteLength: number
  tableOutCount: number
  holeCount: number
  minSegment: number
  maxSegment: number
  samples: number
  perHole: CutoffPreviewHole[]
  warnings: string[]
}

/** 圈矿请求（API-100）。 */
export interface DelineatePayload {
  projectId: number
  datasetVersionId: number
  manifestHash?: string
  cutoffSchemeId: number
  mode: string
  elementCode?: string
  lithCodes?: string[]
  splitByLevel?: boolean
  holeIds?: number[]
  overwritePolicy?: string
  reserveCategory?: string
}

/** 圈矿结果。 */
export interface DelineateResult {
  taskId?: number
  segmentCount: number
  totalLength: number
  avgGrade: number
  tableOutCount: number
  superseded: number
  warnings: string[]
  datasetId: number
}

/** 矿段（列表行 / 详情共用）。 */
export interface SegmentView {
  id: number
  mineId: number
  projectId: number
  datasetVersionId: number
  cutoffSchemeId: number
  holeId: number
  holeNo: string
  segmentNo: string
  depthFrom: number
  depthTo: number
  segLength: number
  wasteLength: number
  lithCode: string | null
  reserveCategory: string
  isBelowCutoff: boolean
  delineateMode: string
  isManual: boolean
  manualReason: string | null
  status: string
  createdAt: string
  updatedAt: string
  version: number
}

/** 矿段理由链。 */
export interface SegmentEvidenceView {
  id: number
  segmentId: number
  seq: number
  kind: string
  sampleNo: string | null
  depthFrom: number | null
  depthTo: number | null
  gradeValue: number | null
  ruleValue: number | null
  reason: string
}

/** 矿段详情（含理由链）。 */
export interface SegmentDetail extends SegmentView {
  evidence: SegmentEvidenceView[]
}

export interface SegmentListResult {
  items: SegmentView[]
  total: number
  page: number
  size: number
}

export interface SegmentListParams {
  projectId?: number
  holeId?: number
  cutoffSchemeId?: number
  reserveCategory?: string
  status?: string
  page?: number
  size?: number
}

// ===== 方案（PG-41 / F-C01）=====

/**
 * 把后端列表字段归一成数组。
 *
 * 后端已约定「空集合回 []」，这里再兜一层：一旦接到的服务端版本偏旧（回的是
 * `null`），页面里一句 `items.filter(...)` 就会抛 TypeError 白屏，而错误发生在
 * 渲染阶段、跟请求无关，排查方向很容易跑偏。列表归一放在这里，是唯一的收口。
 */
function listOr<T>(v: T[] | null | undefined): T[] {
  return Array.isArray(v) ? v : []
}

export async function listCutoffSchemesApi(mineId: number, projectId = 0) {
  const q = projectId > 0 ? `?projectId=${projectId}` : ''
  const res = await request<{ items: CutoffSchemeView[] | null }>(`/reserve/cutoff-schemes${q}`, {
    headers: mineHeaders(mineId),
  })
  return { ...res, items: listOr(res.items) }
}

export function createCutoffSchemeApi(mineId: number, payload: CutoffSchemeCreatePayload) {
  return request<CutoffSchemeView>('/reserve/cutoff-schemes', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

/** 未保存指标预演（SF-12 的「录指标 → 预演 → 保存」）。 */
export function previewCutoffDraftApi(
  mineId: number,
  payload: CutoffSchemeCreatePayload & CutoffPreviewPayload,
) {
  return request<CutoffPreviewResult>('/reserve/cutoff-schemes/preview', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

/** 已保存方案预演（API-099），结果回写方案的 preview 字段。 */
export function previewCutoffSchemeApi(
  mineId: number,
  schemeId: number,
  payload: CutoffPreviewPayload,
) {
  return request<CutoffPreviewResult>(`/reserve/cutoff-schemes/${schemeId}/actions/preview`, {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

// ===== 圈定（PG-40 / F-C02~C05）=====

export function createDelineationApi(mineId: number, payload: DelineatePayload) {
  return request<DelineateResult>('/reserve/delineations', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

// ===== 矿段（PG-42 / F-C06）=====

export async function listSegmentsApi(mineId: number, params: SegmentListParams = {}) {
  const q = new URLSearchParams()
  if (params.projectId) q.set('projectId', String(params.projectId))
  if (params.holeId) q.set('holeId', String(params.holeId))
  if (params.cutoffSchemeId) q.set('cutoffSchemeId', String(params.cutoffSchemeId))
  if (params.reserveCategory) q.set('reserveCategory', params.reserveCategory)
  if (params.status) q.set('status', params.status)
  q.set('page', String(params.page ?? 1))
  q.set('size', String(params.size ?? 50))
  const res = await request<SegmentListResult>(`/reserve/segments?${q.toString()}`, {
    headers: mineHeaders(mineId),
  })
  return { ...res, items: listOr(res.items) }
}

export async function getSegmentApi(mineId: number, id: number) {
  const res = await request<SegmentDetail>(`/reserve/segments/${id}`, { headers: mineHeaders(mineId) })
  return { ...res, evidence: listOr(res.evidence) }
}

/** 合并矿段：路径里的 id 是主段（第一条），body 仍给完整集合。 */
export function mergeSegmentsApi(mineId: number, mainId: number, segmentIds: number[], reason: string) {
  return request<SegmentDetail>(`/reserve/segments/${mainId}/actions/merge`, {
    method: 'POST',
    data: { segmentIds, reason },
    headers: mineHeaders(mineId),
  })
}

export function splitSegmentApi(mineId: number, id: number, splitDepth: number, reason: string) {
  return request<SegmentDetail[]>(`/reserve/segments/${id}/actions/split`, {
    method: 'POST',
    data: { splitDepth, reason },
    headers: mineHeaders(mineId),
  })
}

export interface SegmentPatchPayload {
  depthFrom?: number
  depthTo?: number
  manualReason: string
  version?: number
}

export function patchSegmentApi(mineId: number, id: number, payload: SegmentPatchPayload) {
  return request<SegmentDetail>(`/reserve/segments/${id}`, {
    method: 'PATCH',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

// ===== 块段（M3 主线2，PG-43/44/45，API-105~109）=====

/**
 * 块段（列表行 / 合并分解返回同一形状）。
 *
 * boundary 是 WKT 文本（POLYGON((...))），SRID=0 平面坐标。
 * 当前前端不做图形编辑，只在详情里展示顶点数与面积核对用。
 */
export interface BlockView {
  id: number
  mineId: number
  projectId: number
  segmentId: number | null
  blockNo: string
  blockName: string | null
  areaHorizontal: number | null
  areaVertical: number | null
  areaTrue: number | null
  reserveCategory: string
  sourceMode: string
  levelId: number | null
  exploreLine: string | null
  holeCount: number
  isExtrapolated: boolean
  calcStatus: string
  createdAt: string
  updatedAt: string
  version: number
  remark: string | null
  boundary: string
  /** 列表查询带出的矿段号（无关联矿段时为 null）。 */
  segmentNo?: string | null
  /** 列表查询带出的中段号。 */
  levelCode?: string | null
}

export interface BlockListResult {
  items: BlockView[]
  total: number
  page: number
  size: number
}

/**
 * 块段棱柱三维的一个中段层（S3）。
 *
 * 只包含"被块段实际引用"的中段——图例里列一堆空层没有意义。
 * `unlocated` 为 true 的那层不是真实中段，是"没有中段"的块段的落位层。
 */
export interface BlockPrismLevel {
  id: number
  code: string
  name: string
  /** 中段标高（本系统里是运输水平/轨面 = 该中段的底板） */
  elevation: number
  blockCount: number
}

/** 块段棱柱（S3 三维专用：只给三维用得到的字段，不带 version 这类内部列）。 */
export interface BlockPrism {
  id: number
  blockNo: string
  blockName: string
  boundary: string
  reserveCategory: string
  sourceMode: string
  calcStatus: string
  isExtrapolated: boolean
  levelId: number | null
  levelCode: string
  /** 中段标高；null = 没挂中段（三维进未定位层，不推断标高） */
  levelElevation: number | null
  /** 底板高程（B-06 回填）：三维起算面，优先于 levelElevation；来源见 floorSource */
  floorElevation: number | null
  /** 底板高程来源：level / segment / manual；未回填时为空串 */
  floorSource: string
  areaHorizontal: number | null
  /** 竖直厚度：三维挤出的唯一依据；null = 还没算过 */
  thicknessVertical: number | null
  thicknessUsed: number | null
  thicknessSource: string
  chainId: number | null
  calcAt: string | null
  calcValid: boolean | null
  /**
   * 吨位 / 体积 / 品位：与厚度同一条「最近一次计算」给出（后端 LATERAL 一起取）。
   * 三者要么同时有值，要么同时为 null（没算过）。展示级三维用它做品位着色与拾取卡。
   */
  tonnage: number | null
  volume: number | null
  grades: Record<string, number>
  /** 与之真正重叠的块段 id（后端已按"真相交且交面积 > 1e-6"判过） */
  overlaps: number[]
}

export interface BlockPrismResult {
  projectId: number
  levels: BlockPrismLevel[]
  blocks: BlockPrism[]
  /** 出现过的元素代号（按覆盖块数降序），第一个适合做默认着色元素 */
  elements: string[]
  /** 只累加有效计算（is_valid=true）的吨位与体积 */
  totalTonnage: number
  totalVolume: number
  unlocatedCount: number
  /** 有底板高程的块段数（B-06 回填成果） */
  floorFilledCount: number
  noThicknessCount: number
  overlapPairCount: number
  /** 最近一次计算已失格的块段数（有数字但不能用于出数） */
  invalidCalcCount: number
}

export interface BlockListParams {
  projectId?: number
  segmentId?: number
  reserveCategory?: string
  calcStatus?: string
  onlyPending?: boolean
  page?: number
  size?: number
}

/** 手工划块：单个块段的形状与属性。 */
export interface BlockShapePayload {
  blockNo: string
  /** 顶点数组 [[东, 北], ...]，首尾可不重复（服务端自动闭合）。 */
  coordinates: [number, number][]
  blockName?: string
  segmentId?: number
  reserveCategory?: string
  levelId?: number
  exploreLine?: string
  holeCount?: number
  isExtrapolated?: boolean
  remark?: string
  oreDip?: number
}

/** 块段划分请求（API-105）。 */
export interface BlockDividePayload {
  projectId: number
  sourceMode: string
  reserveCategory?: string
  oreDip?: number
  blocks: BlockShapePayload[]
  /** 给了就做 0.1% 覆盖校验（EX-30）。 */
  targetArea?: number
}

export interface BlockArea {
  blockId: number
  blockNo: string
  area: number
}

export interface CoverageCheck {
  targetArea: number
  sumArea: number
  blockCount: number
  diff: number
  diffRate: number
  tolerance: number
  passed: boolean
}

export interface BlockDivideResult {
  blockIds: number[]
  blockNos: string[]
  created: number
  totalArea: number
  areas: BlockArea[]
  coverage?: CoverageCheck
  warnings: string[]
}

/** 块段计算请求（API-106）。 */
export interface BlockCalcPayload {
  projectId: number
  blockIds: number[]
  datasetVersionId: number
  cutoffSchemeId: number
  thicknessType: string
  projectionType: string
  unitSchemeId?: number
  unitFactorId?: number
  densityMode?: string
  densityValue?: number
  oreDip: number
  oreDipDirection?: number
  manifestHash?: string
  elementCode?: string
  moistureEnabled?: boolean
  thicknessSource?: string
  manualThickness?: number
  reuseChainId?: number
}

/** 单块计算结果（API-106 / 108 的 items 一行）。 */
export interface BlockCalcItem {
  blockId: number
  blockNo: string
  blockName: string
  segmentNo: string
  levelCode: string
  areaValue: number
  areaType: string
  thicknessTrue: number
  thicknessVertical: number
  thicknessHorizontal: number
  thicknessUsed: number
  thicknessSource: string
  volume: number
  density: number
  tonnage: number
  grades: Record<string, number>
  metalMass: Record<string, number>
  reserveCategory: string
  isExtrapolated: boolean
  isValid: boolean
}

export interface CalcCategory {
  reserveCategory: string
  blockCount: number
  volume: number
  tonnage: number
  metalMass: number
  avgGrade: number
}

export interface CalcLevel {
  levelCode: string
  blockCount: number
  volume: number
  tonnage: number
  metalMass: number
  avgGrade: number
}

export interface CalcSummary {
  blockCount: number
  totalVolume: number
  totalTonnage: number
  avgGrade: number
  metalMass: Record<string, number>
  elementCode: string
  byCategory: CalcCategory[]
  byLevel: CalcLevel[]
  extrapolatedCount: number
  extrapolatedTonnage: number
}

/** 计算链快照（BR-01；inputManifest 后端不对外序列化）。 */
export interface CalcChainView {
  id: number
  mineId: number
  projectId: number
  code: string
  calcType: string
  datasetVersionId: number
  cutoffSchemeId: number | null
  compositeSchemeId: number | null
  unitSchemeId: number
  unitFactorId: number
  thicknessType: string
  projectionType: string
  oreDip: number | null
  volumeFormula: string | null
  densityMode: string
  densityValue: number | null
  densitySampleCount: number | null
  moistureEnabled: boolean
  softwareVersion: string
  createdAt: string
}

export interface BlockCalcResult {
  taskId?: number
  chainId: number
  chain?: CalcChainView
  summary: CalcSummary
  items: BlockCalcItem[]
  warnings: string[]
}

/** 合并块段（F-C11）。 */
export interface MergeBlocksPayload {
  blockIds: number[]
  reason: string
  keepNo?: string
}

/** 分解块段（F-C11）：切割线两个端点。 */
export interface SplitBlockPayload {
  blockId: number
  blade: [number, number][]
  reason: string
}

// ===== 块段接口函数 =====

export function divideBlocksApi(mineId: number, payload: BlockDividePayload) {
  return request<BlockDivideResult>('/reserve/blocks/divide', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

export function calcBlocksApi(mineId: number, payload: BlockCalcPayload) {
  return request<BlockCalcResult>('/reserve/blocks/calc', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

export async function listBlocksApi(mineId: number, params: BlockListParams = {}) {
  const q = new URLSearchParams()
  if (params.projectId) q.set('projectId', String(params.projectId))
  if (params.segmentId) q.set('segmentId', String(params.segmentId))
  if (params.reserveCategory) q.set('reserveCategory', params.reserveCategory)
  if (params.calcStatus) q.set('calcStatus', params.calcStatus)
  if (params.onlyPending) q.set('onlyPending', 'true')
  q.set('page', String(params.page ?? 1))
  q.set('size', String(params.size ?? 100))
  const res = await request<BlockListResult>(`/reserve/blocks?${q.toString()}`, {
    headers: mineHeaders(mineId),
  })
  return { ...res, items: listOr(res.items) }
}

/**
 * 取一个项目的整片块段棱柱（S3 三维的数据入口）。
 *
 * 一次请求拿全，替代"按页拉列表再逐块查计算"：三维画的是整片矿，
 * 分页的 50 条只能画出一小块，看起来像"矿本来就这么点"。
 *
 * 两层空集合都再兜一遍 `listOr`（后端已保证回 `[]`，多兜一层成本接近零）。
 */
export async function getBlockPrismsApi(mineId: number, projectId: number) {
  const res = await request<BlockPrismResult>(
    `/reserve/blocks/prisms?projectId=${projectId}`,
    { headers: mineHeaders(mineId) },
  )
  return {
    ...res,
    levels: listOr(res.levels),
    blocks: listOr(res.blocks).map((b) => ({ ...b, overlaps: listOr(b.overlaps) })),
  }
}

/** 底板高程回填统计（B-06）。 */
export interface FillFloorItem {
  blockId: number
  blockNo: string
  floorElevation: number | null
  source: string
  skipped: boolean
  reason: string
}

export interface FillFloorResult {
  projectId: number
  total: number
  filled: number
  fromLevel: number
  fromSegment: number
  keptManual: number
  skipped: number
  dryRun: boolean
  items: FillFloorItem[]
  warnings: string[]
}

/**
 * 回填块段底板高程（B-06）。
 *
 * 三级优先：人工值默认保留 → 中段标高 → 矿段推算；给不出时跳过并逐块说明原因。
 * 幂等，可以在中段或矿段调整后放心重跑。
 */
export async function fillBlockFloorApi(
  mineId: number,
  body: { projectId: number; overwriteManual?: boolean; dryRun?: boolean },
) {
  const res = await request<FillFloorResult>('/reserve/blocks/fill-floor', {
    method: 'POST',
    data: body,
    headers: mineHeaders(mineId),
  })
  return { ...res, items: listOr(res.items), warnings: listOr(res.warnings) }
}

export async function getBlockCalcApi(mineId: number, calcId: number) {
  const res = await request<BlockCalcResult>(`/reserve/blocks/calc/${calcId}`, {
    headers: mineHeaders(mineId),
  })
  return {
    ...res,
    items: listOr(res.items),
    warnings: listOr(res.warnings),
    summary: {
      ...res.summary,
      byCategory: listOr(res.summary?.byCategory),
      byLevel: listOr(res.summary?.byLevel),
    },
  }
}

export function getCalcChainApi(mineId: number, id: number) {
  return request<CalcChainView>(`/reserve/calc-chains/${id}`, { headers: mineHeaders(mineId) })
}

/**
 * 计算链列表。
 *
 * calcType 不传 = 块段链与断面链都要（储量成果页需要两种）；
 * 传 'block' / 'section' 则只取一类。老调用方不传时行为与之前一致，
 * 但之前后端是硬编码 block，断面法链根本拿不到——成果页因此建不出「两法」。
 */
export async function listCalcChainsApi(mineId: number, projectId = 0, limit = 20, calcType: '' | 'block' | 'section' = '') {
  const q = new URLSearchParams()
  if (projectId > 0) q.set('projectId', String(projectId))
  q.set('limit', String(limit))
  if (calcType) q.set('calcType', calcType)
  const res = await request<{ items: CalcChainView[] | null }>(`/reserve/calc-chains?${q.toString()}`, {
    headers: mineHeaders(mineId),
  })
  return { ...res, items: listOr(res.items) }
}

export function mergeBlocksApi(mineId: number, payload: MergeBlocksPayload) {
  return request<BlockView>('/reserve/blocks/merge', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

export async function splitBlockApi(mineId: number, payload: SplitBlockPayload) {
  const res = await request<{ items: BlockView[] | null }>('/reserve/blocks/split', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
  return { ...res, items: listOr(res.items) }
}

// ===== 断面法（M3 主线3，PG-46~49，API-110~118）=====

/**
 * 断面系列（列表行 / 创建返回同一形状）。
 *
 * 方位角 / 间距 / 切图厚度是成套的：一套系列只有一种定位方式，创建后位置不可改
 * （改了等于把所有断面挪一遍，而断面上已画好的轮廓还是旧坐标，两者会错位）。
 */
export interface SectionSeriesView {
  id: number
  code: string
  name: string
  directionMode: string
  azimuth: number
  spacing: number
  startStation: number
  endStation: number
  cutThickness: number
  levelId: number | null
  sectionCount: number
  /** 列表里实时汇总：已闭合的断面条数（= 可用于积分的条数）。 */
  closedCount: number
  /** 列表里实时汇总：净面积合计（矿体 − 夹石）。 */
  areaTotal: number
  createdAt: string
}

/**
 * 断面系列（创建返回的完整行）。
 *
 * 刻意不写成 `Omit<SectionSeriesView, ...>`：桩号区间在表里可为 NULL
 * （手工布设的系列没有"自动起止"），而列表视图已把它们兜成 0——
 * 两者一个是 number | null、一个是 number，继承会直接类型冲突。
 */
export interface SectionSeries {
  id: number
  mineId: number
  projectId: number
  code: string
  name: string
  directionMode: string
  azimuth: number
  spacing: number
  startStation: number | null
  endStation: number | null
  cutThickness: number
  levelId: number | null
  sectionCount: number
  createdAt: string
  updatedAt: string
  version: number
}

/** 断面（位置线 + 桩号 + 汇总面积）。 */
export interface SectionView {
  id: number
  mineId: number
  seriesId: number
  sectionNo: string
  station: number
  azimuth: number
  cutThickness: number
  areaTotal: number | null
  polygonCount: number
  isClosed: boolean
  isMerged: boolean
  isExtrapolated: boolean
  createdAt: string
  updatedAt: string
  version: number
  /** 位置线 WKT（LINESTRING(...)），平面定位用。 */
  trace: string
}

/** 断面轮廓（局部坐标：U = 水平距基线，V = 高程）。 */
export interface SectionPolygonView {
  id: number
  mineId: number
  sectionId: number
  polygonNo: string
  kind: string
  areaValue: number | null
  vertexCount: number
  isClosed: boolean
  isSelfIntersect: boolean
  isExtrapolated: boolean
  sourceSegmentId: number | null
  createdAt: string
  updatedAt: string
  version: number
  geometry: string
}

/** 尖灭记录（挂在轮廓上，不是断面上）。 */
export interface SectionTaperView {
  id: number
  mineId: number
  sectionPolygonId: number
  taperType: string
  taperObjectId: number | null
  basisType: string
  areaBefore: number | null
  areaAfter: number | null
  createdAt: string
  taperPoint: string
}

/** 外推记录。 */
export interface SectionExtrapView {
  id: number
  mineId: number
  sectionId: number
  extrapType: string
  distance: number | null
  scaleRatio: number | null
  azimuth: number | null
  dip: number | null
  volumeAdded: number | null
  volumeRatio: number | null
  basisType: string | null
  createdAt: string
}

/** 断面详情（PG-47 一次拿齐轮廓 + 尖灭 + 外推）。 */
export interface SectionDetailView {
  section: SectionView
  series?: SectionSeries
  polygons: SectionPolygonView[]
  tapers: SectionTaperView[]
  extreps: SectionExtrapView[]
}

/**
 * 切片墙系列摘要（S2 三维一次取整系列）。
 *
 * 刻意不复用 SectionSeriesView：三维只需要"墙长什么样"，不需要项目 id、
 * 桩号区间、审计时间这些页面字段。少一个字段就少一处前端可以误用的数据。
 */
export interface SectionWallSeries {
  id: number
  code: string
  name: string
  directionMode: string
  azimuth: number
  spacing: number
  cutThickness: number
  sectionCount: number
}

/** 切片墙轮廓（geometry 是断面局部坐标 WKT：U = 水平距基线，V = 高程）。 */
export interface SectionWallPolygon {
  id: number
  polygonNo: string
  kind: string
  areaValue: number | null
  isClosed: boolean
  isSelfIntersect: boolean
  geometry: string
}

/** 切片墙的一片断面：位置线 + 轮廓。 */
export interface SectionWallItem {
  id: number
  sectionNo: string
  station: number
  azimuth: number
  cutThickness: number
  areaTotal: number | null
  polygonCount: number
  isClosed: boolean
  isExtrapolated: boolean
  /** 位置线 WKT（世界坐标 LINESTRING） */
  trace: string
  polygons: SectionWallPolygon[]
}

/** 整面切片墙（S2 三维的唯一数据入口）。 */
export interface SectionWallResult {
  series: SectionWallSeries
  sections: SectionWallItem[]
}

/** 建断面系列（API-110）。 */
export interface SectionSeriesCreatePayload {
  projectId: number
  /** 可空：空则后端自动编号 SS1/SS2。 */
  code?: string
  name: string
  directionMode?: string
  azimuth: number
  spacing: number
  startStation: number
  endStation: number
  cutThickness?: number
  levelId?: number | null
  datasetVersionId: number
  manifestHash?: string
}

export interface SectionSeriesCreateResult {
  series: SectionSeries
  sections: SectionView[]
  extent: { MinE?: number; MinN?: number; MaxE?: number; MaxN?: number } | null
  taskId?: number
  warnings: string[]
  elapsedMs: number
}

/** 单条轮廓入参（API-112）：坐标是 [U, V]，首尾可不重复。 */
export interface SectionPolygonInput {
  polygonNo: string
  /** ore 矿体 / waste 夹石 / hole 空洞（hole 后端归一为 outline，不参与面积）。 */
  kind: string
  coordinates: [number, number][]
  sourceSegmentId?: number | null
  isExtrapolated?: boolean
}

export interface SectionPolygonsPayload {
  version: number
  polygons: SectionPolygonInput[]
}

export interface SectionPolygonStat {
  polygonNo: string
  kind: string
  areaValue: number
  vertexCount: number
  isClosed: boolean
  isSelfIntersect: boolean
}

export interface SectionPolygonSaveResult {
  sectionId: number
  polygons: SectionPolygonStat[]
  /** 净面积 = 矿体 − 夹石（断面法真正用的面积）。 */
  totalArea: number
  polygonCount: number
  isClosed: boolean
  version: number
}

/** 尖灭入参（API-113）。 */
export interface SectionTaperPayload {
  polygonId: number
  taperType: string
  taperPoint?: [number, number] | null
  taperObjectId?: number | null
  basisType?: string
  areaAfter?: number | null
}

/** 外推入参（API-114）。 */
export interface SectionExtrapPayload {
  extrapType: string
  distance?: number | null
  scaleRatio?: number | null
  azimuth?: number | null
  dip?: number | null
  volumeAdded?: number | null
  basisType?: string
}

export interface SectionCategoryAmount {
  category: string
  volume: number
  tonnage: number
  metalMass: number
  segments: number
}

export interface SectionCalcSummaryView {
  calcId: number
  chainId: number
  seriesId: number
  formulaPolicy: string
  segmentCount: number
  skipped: number
  totalVolume: number
  totalTonnage: number
  elementCode: string
  avgGrade: number
  metalMass: number
  extrapVolume: number
  extrapRatio: number
  density: number
  densityMode: string
  densitySamples: number
  unitFormula: string
  categorySummary: SectionCategoryAmount[]
  formulaUsage: Record<string, number>
  formulaUsageText: string
  /** 品位是否回落为「矿段长度加权平均」（断面没有逐面品位）。 */
  gradeFallback: boolean
}

export interface SectionCalcItemView {
  id: number
  sectionCalcId: number
  seq: number
  fromSectionNo: string
  toSectionNo: string
  area1: number
  area2: number
  areaRatio: number | null
  distance: number
  formula: string
  itemVolume: number
  cumVolume: number
  isExtrapolated: boolean
  reserveCategory: string | null
}

/** 断面法计算入参（API-115）。 */
export interface SectionCalcPayload {
  seriesId: number
  projectId?: number
  formulaPolicy?: string
  /** policy ≠ auto 时必填，不少于 10 字（否则 50026）。 */
  overrideReason?: string
  densityMode?: string
  densityValue?: number
  gradePolicy?: string
  elementCode?: string
  datasetVersionId: number
  cutoffSchemeId: number
  unitFactorId?: number
  manifestHash?: string
  reuseChainId?: number
  moistureEnabled?: boolean
}

export interface SectionCalcResultView {
  taskId?: number
  summary: SectionCalcSummaryView
  items: SectionCalcItemView[]
  chain?: CalcChainView
  warnings: string[]
}

/** 两法对比结果（API-117 / 118）。 */
export interface CompareResultView {
  compareId: number
  reserveVersionId: number
  version: number
  blockTonnage: number
  sectionTonnage: number
  /** (块段 − 断面) / 断面，分母固定断面法、保留符号。 */
  tonnageDiffRate: number
  blockMetal: Record<string, number>
  sectionMetal: Record<string, number>
  metalDiffRate: Record<string, number>
  requiresNote: boolean
  isExplained: boolean
  diffNote: string | null
  tonnageTolerance: number
  metalTolerance: number
  categories: {
    category: string
    blockTonnage: number
    sectionTonnage: number
    tonnageDiffRate: number
    overTolerance: boolean
  }[]
  overTonnage: boolean
  overMetal: string[]
  inputCheck: Record<string, unknown>
  summaryText: string
}

export interface CompareCreatePayload {
  projectId: number
  blockChainId: number
  sectionCalcId: number
  reserveVersionId?: number
  /** 超差（>5%）时必须同一次提交带上，不少于 20 字。 */
  diffNote?: string
}

export interface CompareNotePayload {
  version: number
  diffNote: string
}

// ===== 断面法接口函数 =====

export async function createSectionSeriesApi(mineId: number, payload: SectionSeriesCreatePayload) {
  const res = await request<SectionSeriesCreateResult>('/reserve/section-series', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
  return {
    ...res,
    sections: listOr(res.sections),
    warnings: listOr(res.warnings),
  }
}

export async function listSectionSeriesApi(mineId: number, projectId = 0) {
  const q = projectId > 0 ? `?projectId=${projectId}` : ''
  const res = await request<{ items: SectionSeriesView[] | null }>(`/reserve/section-series${q}`, {
    headers: mineHeaders(mineId),
  })
  return { ...res, items: listOr(res.items) }
}

export async function listSectionsApi(mineId: number, seriesId: number) {
  const res = await request<{ items: SectionView[] | null }>(
    `/reserve/section-series/${seriesId}/sections`,
    { headers: mineHeaders(mineId) },
  )
  return { ...res, items: listOr(res.items) }
}

/**
 * 取整个系列的切片墙（S2 三维的数据入口）。
 *
 * 一次请求拿齐"断面 + 轮廓"，替代"逐条断面查详情"的 N+1：一条 40 片断面的系列
 * 后者要 40 次往返，三维首屏会明显卡一下，且中途某条失败就整面墙缺一块。
 *
 * 两层的空集合都在这里再兜一遍 `listOr`：后端已经保证回 `[]`，但前端多兜一层的
 * 成本接近零，而漏兜一次就是整页空白（PG-42 的教训）。
 */
export async function getSectionWallApi(mineId: number, seriesId: number) {
  const res = await request<SectionWallResult>(`/reserve/section-series/${seriesId}/wall`, {
    headers: mineHeaders(mineId),
  })
  return {
    ...res,
    sections: listOr(res.sections).map((s) => ({ ...s, polygons: listOr(s.polygons) })),
  }
}

export async function getSectionApi(mineId: number, id: number) {
  const res = await request<SectionDetailView>(`/reserve/sections/${id}`, {
    headers: mineHeaders(mineId),
  })
  return {
    ...res,
    polygons: listOr(res.polygons),
    tapers: listOr(res.tapers),
    extreps: listOr(res.extreps),
  }
}

export function saveSectionPolygonsApi(mineId: number, id: number, payload: SectionPolygonsPayload) {
  return request<SectionPolygonSaveResult>(`/reserve/sections/${id}/polygons`, {
    method: 'PUT',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

export function addSectionTaperApi(mineId: number, id: number, payload: SectionTaperPayload) {
  return request<SectionTaperView>(`/reserve/sections/${id}/actions/taper`, {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

export function addSectionExtrapApi(mineId: number, id: number, payload: SectionExtrapPayload) {
  return request<SectionExtrapView>(`/reserve/sections/${id}/actions/extrapolate`, {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

export async function calcSectionApi(mineId: number, payload: SectionCalcPayload) {
  const res = await request<SectionCalcResultView>('/reserve/section-calcs', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
  return {
    ...res,
    items: listOr(res.items),
    warnings: listOr(res.warnings),
    summary: {
      ...res.summary,
      categorySummary: listOr(res.summary?.categorySummary),
      formulaUsage: res.summary?.formulaUsage ?? {},
    },
  }
}

export async function getSectionCalcApi(mineId: number, calcId: number) {
  const res = await request<SectionCalcResultView>(`/reserve/section-calcs/${calcId}`, {
    headers: mineHeaders(mineId),
  })
  return {
    ...res,
    items: listOr(res.items),
    warnings: listOr(res.warnings),
    summary: {
      ...res.summary,
      categorySummary: listOr(res.summary?.categorySummary),
      formulaUsage: res.summary?.formulaUsage ?? {},
    },
  }
}

/** 历史计算结果行（列表用，详情走 getSectionCalcApi）。 */
export interface SectionCalcRow {
  id: number
  mineId: number
  projectId: number
  seriesId: number
  chainId: number
  formulaPolicy: string
  totalVolume: number
  totalTonnage: number | null
  segmentCount: number
  extrapVolume: number
  isValid: boolean
  createdAt: string
}

export async function listSectionCalcsApi(mineId: number, seriesId: number, limit = 20) {
  const q = new URLSearchParams({ seriesId: String(seriesId), limit: String(limit) })
  const res = await request<{ items: SectionCalcRow[] | null }>(`/reserve/section-calcs?${q.toString()}`, {
    headers: mineHeaders(mineId),
  })
  return { ...res, items: listOr(res.items) }
}

export async function createCompareApi(mineId: number, payload: CompareCreatePayload) {
  const res = await request<CompareResultView>('/reserve/compares', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
  return { ...res, categories: listOr(res.categories), overMetal: listOr(res.overMetal) }
}

export async function getCompareApi(mineId: number, id: number) {
  const res = await request<CompareResultView>(`/reserve/compares/${id}`, {
    headers: mineHeaders(mineId),
  })
  return { ...res, categories: listOr(res.categories), overMetal: listOr(res.overMetal) }
}

export async function saveCompareNoteApi(mineId: number, id: number, payload: CompareNotePayload) {
  const res = await request<CompareResultView>(`/reserve/compares/${id}`, {
    method: 'PATCH',
    data: payload,
    headers: mineHeaders(mineId),
  })
  return { ...res, categories: listOr(res.categories), overMetal: listOr(res.overMetal) }
}

// ===== 储量成果版本（M3 主线4，API-119~124，PG-45） =====
//
// 状态机只在后端推进：前端不自己判断"下一步能做什么"，
// 而是读详情里的 canSubmit / canApprove / canPublish。
// 理由：状态图一旦两边各写一份，迟早会出现"按钮能点但接口 409"。

export interface ReserveVersionView {
  id: number
  code: string
  name: string
  versionNo: number
  calcMethod: string
  blockChainId: number | null
  sectionChainId: number | null
  totalVolume: number | null
  totalTonnage: number | null
  status: string
  submittedBy: number | null
  submittedAt: string | null
  approvedBy: number | null
  approvedAt: string | null
  approveComment: string | null
  publishedAt: string | null
  isReadonly: boolean
  createdAt: string
  updatedAt: string
  version: number
}

export interface MethodSummaryView {
  chainId: number
  method: string
  segmentCount: number
  totalVolume: number
  totalTonnage: number | null
  avgGrades: Record<string, number> | null
  metalMass: Record<string, number> | null
  categorySummary: SectionCategoryAmount[] | null
  extrapVolume?: number
  extrapRatio?: number
  gradeFallback?: boolean
}

export interface VersionApprovalView {
  submittedBy: number | null
  submittedByName: string
  submittedAt: string | null
  approvedBy: number | null
  approvedByName: string
  approvedAt: string | null
  approveComment: string
  publishedAt: string | null
}

export interface ExportDecisionView {
  exportable: boolean
  withWatermark: boolean
  watermarkText: string
  reason: string
}

/** 详情：版本本体字段平铺（后端匿名嵌入 ReserveVersion）。
 *
 * 三个 jsonb 容器在 normalizeVersionDetail 里已归一成非空，故这里不加 `| null`——
 * 否则模板里每次 v-for 都要写 `?? []`，漏一处就是运行时崩溃。 */
export interface VersionDetailView extends ReserveVersionView {
  avgGrades: Record<string, number>
  metalMass: Record<string, number>
  categorySummary: SectionCategoryAmount[]
  blockSummary: MethodSummaryView | null
  sectionSummary: MethodSummaryView | null
  approval: VersionApprovalView
  export: ExportDecisionView
  canSubmit: boolean
  canApprove: boolean
  canPublish: boolean
}

export interface ReserveVersionListRow {
  id: number
  code: string
  name: string
  versionNo: number
  calcMethod: string
  status: string
  totalVolume: number | null
  totalTonnage: number | null
  isReadonly: boolean
  submittedAt: string | null
  approvedAt: string | null
  publishedAt: string | null
  createdAt: string
  version: number
}

export interface VersionCreatePayload {
  projectId: number
  reserveVersionId?: number
  code: string
  name: string
  calcMethod: string
  blockChainId?: number
  sectionChainId?: number
}

export async function listReserveVersionsApi(mineId: number, projectId = 0, status = '') {
  const qs = new URLSearchParams()
  if (projectId > 0) qs.set('projectId', String(projectId))
  if (status) qs.set('status', status)
  const q = qs.toString() ? `?${qs.toString()}` : ''
  const res = await request<{ items: ReserveVersionListRow[] | null }>(`/reserve/versions${q}`, {
    headers: mineHeaders(mineId),
  })
  return { ...res, items: listOr(res.items) }
}

export async function createReserveVersionApi(mineId: number, payload: VersionCreatePayload) {
  const res = await request<VersionDetailView>('/reserve/versions', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
  return normalizeVersionDetail(res)
}

export async function getReserveVersionApi(mineId: number, id: number) {
  const res = await request<VersionDetailView>(`/reserve/versions/${id}`, {
    headers: mineHeaders(mineId),
  })
  return normalizeVersionDetail(res)
}

export async function submitReserveVersionApi(
  mineId: number,
  id: number,
  payload: { version?: number; comment?: string } = {},
) {
  const res = await request<VersionDetailView>(`/reserve/versions/${id}/actions/submit`, {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
  return normalizeVersionDetail(res)
}

export async function approveReserveVersionApi(
  mineId: number,
  id: number,
  payload: { version?: number; approve: boolean; comment?: string },
) {
  const res = await request<VersionDetailView>(`/reserve/versions/${id}/actions/approve`, {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
  return normalizeVersionDetail(res)
}

export async function publishReserveVersionApi(
  mineId: number,
  id: number,
  payload: { version?: number } = {},
) {
  const res = await request<VersionDetailView>(`/reserve/versions/${id}/actions/publish`, {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
  return normalizeVersionDetail(res)
}

export async function getVersionExportableApi(mineId: number, id: number) {
  return request<ExportDecisionView>(`/reserve/versions/${id}/exportable`, {
    headers: mineHeaders(mineId),
  })
}

/** 归一：jsonb 解出来的 map / 数组可能是 null，页面直接 v-for 会崩。 */
function normalizeVersionDetail(res: VersionDetailView): VersionDetailView {
  return {
    ...res,
    avgGrades: res.avgGrades ?? {},
    metalMass: res.metalMass ?? {},
    categorySummary: listOr(res.categorySummary),
    blockSummary: res.blockSummary
      ? { ...res.blockSummary, categorySummary: listOr(res.blockSummary.categorySummary) }
      : null,
    sectionSummary: res.sectionSummary
      ? { ...res.sectionSummary, categorySummary: listOr(res.sectionSummary.categorySummary) }
      : null,
  }
}
