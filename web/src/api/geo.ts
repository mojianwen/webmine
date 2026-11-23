/**
 * 地质数据模块接口客户端（M2 主线1，PG-20/21/22）。
 *
 * 约定与 project.ts 一致：每个函数第一个参数是 mineId（后端 RequireMine 强制），
 * 页面切矿时能显式重拉。响应包络由 request.ts 统一解包。
 */
import { request, requestBlob } from './request'

// ===== 视图类型（与后端 model.go 的 json tag 对齐）=====

export interface DatasetView {
  id: number
  mineId: number
  projectId: number | null
  code: string
  name: string
  datasetType: string
  elementCodes: string[]
  primaryElement: string | null
  currentVersionId: number | null
  collarCount: number
  sampleCount: number
  totalLength: number
  createdAt: string
  updatedAt: string
  version: number
  remark: string | null
}

export interface HoleCollar {
  e: number
  n: number
  z: number
}

export interface HoleView {
  id: number
  mineId: number
  datasetId: number
  holeNo: string
  holeType: string
  collar: HoleCollar
  depthMax: number
  azimuth: number
  dip: number
  trajectoryMethod: string
  drilledAt: string | null
  finalLithCode: string | null
  levelId: number | null
  isOutOfRange: boolean
  outOfRangeNote: string | null
  dataVer: number
  createdAt: string
  updatedAt: string
  version: number
}

export interface HoleSurveyView {
  id: number
  mineId: number
  holeId: number
  depth: number
  azimuth: number
  dip: number
  /** 来源：measured=实测 / estimated=按孔形推算 / design=设计轨迹 */
  source?: string
  note?: string | null
  createdAt: string
  updatedAt: string
}

export interface SampleView {
  id: number
  mineId: number
  datasetId: number
  holeId: number
  sampleNo: string
  depthFrom: number
  depthTo: number
  lithCode: string | null
  assayNo: string | null
  sampleMethod: string | null
  sampledAt: string | null
  dataVer: number
  createdAt: string
  updatedAt: string
  version: number
}

export interface SampleGradeView {
  id: number
  mineId: number
  datasetId: number
  sampleId: number
  elementCode: string
  gradeRaw: number | null
  gradeValue: number | null
  gradeUnit: string
  isProcessed: boolean
  processNote: string | null
  topgradeMode: string | null
  dataVer: number
}

export interface SampleDensityView {
  id: number
  mineId: number
  datasetId: number
  holeId: number | null
  sampleId: number | null
  lithCode: string | null
  densityValue: number
  moisture: number | null
  valueMode: string
  sampleCount: number | null
  method: string | null
  dataVer: number
}

export interface SampleViewRow {
  sample: SampleView
  grades: SampleGradeView[]
  densities: SampleDensityView[]
}

export interface HoleDetail {
  hole: HoleView
  surveys: HoleSurveyView[]
  samples: SampleViewRow[]
}

export interface FieldMappingView {
  id: number
  mineId: number
  datasetId: number | null
  code: string
  name: string
  tableType: string
  mapping: unknown
  typeMap: unknown
  unitMap: unknown
  isReusable: boolean
  createdAt: string
  updatedAt: string
  version: number
}

// ===== 分页 =====

export interface HoleListResult {
  items: HoleView[]
  total: number
  page: number
  size: number
}

// ===== 请求载荷 =====

export interface SurveyUpsert {
  depth: number
  azimuth: number
  dip: number
}

export interface GradeUpsert {
  elementCode: string
  value: number | null
  unit: string
}

export interface SampleUpsert {
  sampleNo: string
  depthFrom: number
  depthTo: number
  lithCode?: string
  assayNo?: string
  grades: GradeUpsert[]
}

export interface HoleUpsertPayload {
  id?: number
  datasetId: number
  holeNo: string
  holeType: string
  collarE: number
  collarN: number
  collarZ: number
  depthMax: number
  azimuth: number
  dip: number
  trajectoryMethod?: string
  drilledAt?: string
  finalLithCode?: string
  levelId?: number | null
  surveys: SurveyUpsert[]
  samples: SampleUpsert[]
}

export interface DatasetCreatePayload {
  projectId?: number | null
  code: string
  name: string
  datasetType: string
  elementCodes: string[]
  primaryElement?: string | null
  remark?: string | null
}

export interface MappingCreatePayload {
  datasetId?: number | null
  code: string
  name: string
  tableType: string
  mapping: unknown
  typeMap?: unknown
  unitMap?: unknown
  isReusable?: boolean
}

/** 编辑入参：在全量覆盖语义上再带一个乐观锁版本号。 */
export interface MappingUpdatePayload extends MappingCreatePayload {
  version?: number
}

function mineHeaders(mineId: number): Record<string, string> {
  return { 'X-Mine-Id': String(mineId) }
}

// ===== 钻孔（PG-20 / PG-22）=====

export function listHolesApi(
  mineId: number,
  params: { datasetId?: number; keyword?: string; page?: number; size?: number } = {},
) {
  const q = new URLSearchParams()
  if (params.datasetId) q.set('datasetId', String(params.datasetId))
  if (params.keyword) q.set('keyword', params.keyword)
  q.set('page', String(params.page ?? 1))
  q.set('size', String(params.size ?? 20))
  return request<HoleListResult>(`/geo/holes?${q.toString()}`, { headers: mineHeaders(mineId) })
}

export function getHoleDetailApi(mineId: number, id: number) {
  return request<HoleDetail>(`/geo/holes/${id}`, { headers: mineHeaders(mineId) })
}

export interface TrajectoryPoint {
  e: number
  n: number
  z: number
}

export interface DoglegWarning {
  segment: number
  degrees: number
}

export interface TrajectoryResult {
  method: string
  points: TrajectoryPoint[]
  doglegWarnings: DoglegWarning[]
}

export function getHoleTrajectoryApi(mineId: number, id: number) {
  return request<TrajectoryResult>(`/geo/holes/${id}/trajectory`, { headers: mineHeaders(mineId) })
}

export interface HoleUpsertResult {
  holeId: number
  sampleCount: number
}

export function upsertHoleApi(mineId: number, payload: HoleUpsertPayload) {
  return request<HoleUpsertResult>('/geo/holes', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

// ===== 数据集（PG-21 建库）=====

export function listDatasetsApi(mineId: number) {
  return request<{ items: DatasetView[] }>('/geo/datasets', { headers: mineHeaders(mineId) })
}

export function createDatasetApi(mineId: number, payload: DatasetCreatePayload) {
  return request<DatasetView>('/geo/datasets', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

// ===== 字段映射（PG-21）=====

export function listFieldMappingsApi(mineId: number) {
  return request<{ items: FieldMappingView[] }>('/geo/field-mappings', { headers: mineHeaders(mineId) })
}

export function createFieldMappingApi(mineId: number, payload: MappingCreatePayload) {
  return request<FieldMappingView>('/geo/field-mappings', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

/** 编辑映射方案（PUT 全量覆盖，version 用于并发校验）。 */
export function updateFieldMappingApi(
  mineId: number,
  id: number,
  payload: MappingUpdatePayload,
) {
  return request<FieldMappingView>(`/geo/field-mappings/${id}`, {
    method: 'PUT',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

// ===== 批量导入（PG-23：F-B07/F-B15/F-B16）=====

export interface ImportRowError {
  rowNo: number
  field?: string
  reason: string
}

export interface ImportResult {
  batchId: number
  status: string
  sheetName?: string
  totalRows: number
  okRows: number
  failRows: number
  skipRows: number
  rowErrors: ImportRowError[]
  needConfirmTransform: boolean
  transformSamples?: { holeNo: string; e: number; n: number; z: number }[]
  /** 实际生效的映射（表头 -> 标准字段），用于提示「哪些列没被用上」 */
  usedMapping?: Record<string, string>
}

export interface ImportPayload {
  datasetId: number
  mappingId?: number | null
  tableType: string
  source: 'excel' | 'cad' | 'cass'
  allowSkip: boolean
  fileName: string
  /** 多页签时指定页签；空表示第一页 */
  sheetName?: string
  contentB64?: string
  contentText?: string
  mapping?: Record<string, string>
}

/** Excel 页签概要（导入向导第一步返回） */
export interface ExcelSheetInfo {
  name: string
  headerRow: number
  headers: string[]
  rowCount: number
  /** 后端按表头推荐的的目标表类型，空串表示识别不出 */
  suggestedTableType: string
  /**
   * 后端按内置别名表预填的映射：{ 源列名: 标准字段 }。
   * 注意方向——与页面表单（标准字段 → 源列名）相反，回填时要用 invertMapping 反转。
   */
  suggestedMapping?: Record<string, string>
}

export interface ExcelInspectResult {
  sheets: ExcelSheetInfo[]
}

/** 工作簿单页签导入结果 */
export interface WorkbookSheetResult {
  sheetName: string
  tableType: string
  batchId: number
  status: string
  totalRows: number
  okRows: number
  failRows: number
  rowErrors: ImportRowError[]
  skipped: boolean
  skipReason?: string
  usedMapping?: Record<string, string>
}

export interface WorkbookImportResult {
  sheets: WorkbookSheetResult[]
  totalOk: number
  totalFail: number
  /** 导入末尾自动补全岩性代号的结果；数据集没有岩性分层时不返回 */
  lithBackfill?: LithBackfillResult
  /** 补全自身失败的原因（数据已落库，导入不算失败） */
  lithBackfillError?: string
}

export interface WorkbookImportPayload {
  datasetId: number
  allowSkip: boolean
  fileName: string
  contentB64?: string
  contentText?: string
  sheetTypes?: Record<string, string>
  mappings?: Record<string, Record<string, string>>
}

export interface ImportBatchView {
  id: number
  mineId: number
  datasetId: number
  fileId: number | null
  mappingId: number | null
  tableType: string
  allowSkip: boolean
  totalRows: number
  okRows: number
  failRows: number
  skipRows: number
  status: string
  confirmedTransform: boolean
  errorSummary: unknown
  createdAt: string
  finishedAt: string | null
}

export function createImportApi(mineId: number, payload: ImportPayload) {
  return request<ImportResult>('/geo/imports', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

/** 补全岩性代号：干跑与执行共用一个接口，靠 dryRun 区分 */
export interface LithBackfillPayload {
  dryRun?: boolean
  /** 描述 → 代号 的额外映射；值写空串表示"该描述暂不映射" */
  descToCode?: Record<string, string>
  /** 是否覆盖已有代号（默认只补空值） */
  overwrite?: boolean
}

export interface LithBackfillSampleView {
  sampleNo: string
  holeNo: string
  depthFrom: number
  depthTo: number
  code: string
  /** 跨岩性界面：按重叠最长取值，建议抽查 */
  straddle: boolean
  /** 并列最长且代号不同：已取浅段，建议人工复核 */
  tie: boolean
  action: 'fill' | 'skip' | 'no_segment'
}

export interface LithBackfillResult {
  dryRun: boolean
  datasetId: number
  intervalTotal: number
  intervalMissing: number
  intervalFilled: number
  /** 映射不出代号的描述（描述 → 段数） */
  unmappedDesc: Record<string, number>
  sampleTotal: number
  sampleFilled: number
  sampleSkipped: number
  sampleNoSegment: number
  sampleStraddle: number
  sampleTie: number
  samples: LithBackfillSampleView[]
  truncated: boolean
}

/**
 * 补全某数据集的岩性代号（岩性段按描述归一 + 样品按区间回填）。
 *
 * 注意：整簿一键导入已在收尾自动调用同一套逻辑，界面上不再单独提供按钮。
 * 这个接口留给历史数据修复 / 脚本调用；dryRun 默认 true，写入必须显式 false。
 */
export function lithBackfillApi(mineId: number, datasetId: number, payload: LithBackfillPayload = {}) {
  return request<LithBackfillResult>(`/geo/datasets/${datasetId}/lith-backfill`, {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

/** 探测 Excel 页签与表头（导入向导第一步，不落库） */
export function inspectExcelApi(mineId: number, payload: { fileName: string; contentB64?: string; contentText?: string }) {
  return request<ExcelInspectResult>('/geo/excel/inspect', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

/** 一键导入整个工作簿：按页签自动识别目标表并逐表落库 */
export function importWorkbookApi(mineId: number, payload: WorkbookImportPayload) {
  return request<WorkbookImportResult>('/geo/excel/workbook', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

export function listImportsApi(mineId: number, datasetId?: number) {
  const q = new URLSearchParams()
  if (datasetId) q.set('datasetId', String(datasetId))
  const suffix = q.toString() ? `?${q.toString()}` : ''
  return request<{ items: ImportBatchView[] }>(`/geo/imports${suffix}`, { headers: mineHeaders(mineId) })
}

export function getImportApi(mineId: number, id: number) {
  return request<ImportBatchView>(`/geo/imports/${id}`, { headers: mineHeaders(mineId) })
}

export function confirmTransformApi(mineId: number, id: number, confirmed: boolean) {
  return request<{ confirmed: boolean }>(`/geo/imports/${id}/transform-confirm`, {
    method: 'POST',
    data: { confirmed },
    headers: mineHeaders(mineId),
  })
}

// ===== 主线3：治理与统计（PG-24~29）=====

export interface CheckIssueView {
  id: number
  mineId: number
  checkBatchId: number
  issueType: string
  level: 'error' | 'warn' | 'info'
  objectType: string
  objectId: string
  location: string | null
  detail: string | null
  suggest: string | null
  isIgnored: boolean
  ignoreReason: string | null
  createdAt: string
}

export interface CheckBatchView {
  id: number
  mineId: number
  datasetId: number
  datasetVersionId: number | null
  triggerAction: string
  errorCount: number
  warnCount: number
  infoCount: number
  status: string
  createdAt: string
  finishedAt: string | null
}

export interface CheckResult {
  batchId: number
  status: string
  errorCount: number
  warnCount: number
  infoCount: number
  issues: CheckIssueView[]
  truncated: boolean
}

export interface CheckBatchDetail {
  batch: CheckBatchView
  issues: CheckIssueView[]
}

export function runCheckApi(mineId: number, datasetId: number, triggerAction = 'manual') {
  return request<CheckResult>('/geo/checks', {
    method: 'POST',
    data: { datasetId, triggerAction },
    headers: mineHeaders(mineId),
  })
}

export function listChecksApi(mineId: number, datasetId: number) {
  return request<{ items: CheckBatchView[] }>(`/geo/checks?datasetId=${datasetId}`, {
    headers: mineHeaders(mineId),
  })
}

export function getCheckApi(mineId: number, id: number, level?: string) {
  const q = level ? `?level=${level}` : ''
  return request<CheckBatchDetail>(`/geo/checks/${id}${q}`, { headers: mineHeaders(mineId) })
}

export function ignoreIssueApi(mineId: number, issueId: number, reason: string) {
  return request<{ ignored: boolean }>(`/geo/check-issues/${issueId}/ignore`, {
    method: 'POST',
    data: { reason },
    headers: mineHeaders(mineId),
  })
}

// 特高品位

export interface TopgradeSchemeView {
  id: number
  mineId: number
  datasetId: number
  code: string
  name: string
  elementCode: string
  method: string
  percentile: number | null
  multiple: number | null
  thresholdValue: number
  processMode: string
  affectedCount: number
  beforeStats: unknown
  afterStats: unknown
  resultVersionId: number | null
  createdAt: string
}

export interface TopgradeSchemeCreatePayload {
  datasetId: number
  code: string
  name: string
  elementCode: string
  method: string
  percentile?: number
  multiple?: number
  thresholdValue?: number
  processMode: string
}

export interface GradeStatsView {
  mean: number
  max: number
  min: number
  count: number
  metal: number
  separateCount: number
  excludeCount: number
}

export interface TopgradeItemView {
  sampleId: number
  gradeRaw: number | null
  gradeValue: number | null
  topgradeMode: string | null
  isProcessed: boolean
  processNote: string
}

export interface TopgradePreviewResult {
  gBase: number
  gCap: number
  affectedCount: number
  totalCount: number
  beforeStats: GradeStatsView
  afterStats: GradeStatsView
  items: TopgradeItemView[]
}

export interface TopgradeApplyResult {
  schemeId: number
  versionId: number
  affectedCount: number
  gCap: number
  beforeStats: GradeStatsView
  afterStats: GradeStatsView
}

export function listTopgradeSchemesApi(mineId: number, datasetId: number) {
  return request<{ items: TopgradeSchemeView[] }>(`/geo/topgrade-schemes?datasetId=${datasetId}`, {
    headers: mineHeaders(mineId),
  })
}

export function createTopgradeSchemeApi(mineId: number, payload: TopgradeSchemeCreatePayload) {
  return request<TopgradeSchemeView>('/geo/topgrade-schemes', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

export function previewTopgradeApi(mineId: number, schemeId: number) {
  return request<TopgradePreviewResult>(`/geo/topgrade-schemes/${schemeId}/preview`, {
    method: 'POST',
    headers: mineHeaders(mineId),
  })
}

export function applyTopgradeApi(mineId: number, schemeId: number) {
  return request<TopgradeApplyResult>(`/geo/topgrade-schemes/${schemeId}/apply`, {
    method: 'POST',
    headers: mineHeaders(mineId),
  })
}

// 组合样

export interface CompositeSchemeView {
  id: number
  mineId: number
  datasetId: number
  code: string
  name: string
  mode: string
  compositeLength: number
  minValidLength: number
  allowCrossLith: boolean
  allowCrossSegment: boolean
  tailMode: string
  elementCodes: string[]
  resultVersionId: number | null
  createdAt: string
}

export interface CompositeSchemeCreatePayload {
  datasetId: number
  code: string
  name: string
  mode: string
  compositeLength: number
  minValidLength: number
  allowCrossLith: boolean
  allowCrossSegment: boolean
  tailMode: string
  elementCodes: string[]
}

export interface CompositeRunResult {
  schemeId: number
  versionId: number
  totalCount: number
  holeCount: number
  shortTailCount: number
  droppedLength: number
  metalBefore: Record<string, number>
  metalAfter: Record<string, number>
}

export interface CompositeSampleView {
  id: number
  schemeId: number
  holeId: number
  compositeNo: string
  depthFrom: number
  depthTo: number
  compLength: number
  grades: Record<string, number>
  sampleCount: number
  isTail: boolean
  lithCode: string | null
}

export function listCompositeSchemesApi(mineId: number, datasetId: number) {
  return request<{ items: CompositeSchemeView[] }>(`/geo/composite-schemes?datasetId=${datasetId}`, {
    headers: mineHeaders(mineId),
  })
}

export function createCompositeSchemeApi(mineId: number, payload: CompositeSchemeCreatePayload) {
  return request<CompositeSchemeView>('/geo/composite-schemes', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

export function runCompositeApi(mineId: number, schemeId: number) {
  return request<CompositeRunResult>(`/geo/composite-schemes/${schemeId}/run`, {
    method: 'POST',
    headers: mineHeaders(mineId),
  })
}

export function listCompositeSamplesApi(mineId: number, schemeId: number, holeId = 0, limit = 500) {
  return request<{ items: CompositeSampleView[] }>(
    `/geo/composite-samples?schemeId=${schemeId}&holeId=${holeId}&limit=${limit}`,
    { headers: mineHeaders(mineId) },
  )
}

// 统计

export interface StatsView {
  mean: number
  median: number
  std: number
  variance: number
  cv: number
  min: number
  max: number
  p10: number
  p25: number
  p50: number
  p75: number
  p90: number
  p97_5: number
}

export interface StatItemView {
  elementCode: string
  zoneCode?: string
  sampleCount: number
  nullCount: number
  isWeighted: boolean
  stats: StatsView
  histogram: { bins: number[]; counts: number[] }
}

export interface StatRunPayload {
  datasetId: number
  elementCodes: string[]
  weighted: boolean
  zoneDim?: string
}

export interface StatRunResult {
  versionId: number
  statType: string
  zoneDim: string
  items: StatItemView[]
}

export function runStatsApi(mineId: number, payload: StatRunPayload) {
  return request<StatRunResult>('/geo/stats', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

export function listStatsApi(mineId: number, datasetId: number, statType = 'basic') {
  return request<{ items: StatItemView[] }>(
    `/geo/stats?datasetId=${datasetId}&statType=${statType}`,
    { headers: mineHeaders(mineId) },
  )
}

// 质量报告

export interface DeductionView {
  dim: string
  item: string
  points: number
  reason: string
}

export interface QualityReportView {
  id: number
  mineId: number
  datasetId: number
  datasetVersionId: number
  checkBatchId: number | null
  score: number
  isStale: boolean
  createdAt: string
}

export interface QualityRunResult {
  reportId: number
  versionId: number
  score: number
  dims: Record<string, number>
  deductions: DeductionView[]
}

export interface QualityDetail {
  report: QualityReportView
  dims: Record<string, number>
  deductions: DeductionView[]
}

export function runQualityApi(mineId: number, datasetId: number) {
  return request<QualityRunResult>('/geo/quality-reports', {
    method: 'POST',
    data: { datasetId },
    headers: mineHeaders(mineId),
  })
}

export function listQualityApi(mineId: number, datasetId: number) {
  return request<{ items: QualityReportView[] }>(`/geo/quality-reports?datasetId=${datasetId}`, {
    headers: mineHeaders(mineId),
  })
}

export function getQualityApi(mineId: number, id: number) {
  return request<QualityDetail>(`/geo/quality-reports/${id}`, { headers: mineHeaders(mineId) })
}

// 数据集版本（PG-32）

export interface DatasetVersionView {
  id: number
  mineId: number
  datasetId: number
  versionNo: number
  changeSeq: number
  summary: unknown
  note: string
  status: string
  committedAt: string
  lockedAt: string | null
  isUsed: boolean
}

export function listVersionsApi(mineId: number, datasetId: number) {
  return request<{ items: DatasetVersionView[] }>(`/geo/versions?datasetId=${datasetId}`, {
    headers: mineHeaders(mineId),
  })
}

export function createVersionApi(mineId: number, datasetId: number, note: string) {
  return request<DatasetVersionView>('/geo/versions', {
    method: 'POST',
    data: { datasetId, note },
    headers: mineHeaders(mineId),
  })
}

// ===== 主线4：版本对比/回滚/锁定 + 导出（PG-32，F-B17/F-B18）=====

export interface FieldChangeView {
  field: string
  before: unknown
  after: unknown
}

export interface DiffItemView {
  tableName: string
  rowKey: string
  op: string
  before?: Record<string, unknown>
  after?: Record<string, unknown>
  changes?: FieldChangeView[]
}

export interface TableSummaryView {
  added: number
  modified: number
  removed: number
}

export interface VersionDiffView {
  fromVersionId: number
  toVersionId: number
  fromSeq: number
  toSeq: number
  items: DiffItemView[]
  summary: Record<string, TableSummaryView>
  truncated: boolean
}

export interface RollbackResultView {
  versionId: number
  versionNo: number
  rolledBackFrom: number
  rolledBackTo: number
  revertedChanges: number
  obsoletedVersions: number
}

export interface ManifestView {
  datasetId: number
  datasetVersionId: number
  versionNo: number
  changeSeq: number
  status: string
  elementList: string[] | null
  holeCount: number
  sampleCount: number
  totalLength: number
  manifestHash: string
  lockedAt: string | null
}

/** 版本对比：from 传 0 表示从空基线看全量留痕。 */
export function diffVersionsApi(mineId: number, datasetId: number, from: number, to: number) {
  return request<VersionDiffView>(
    `/geo/versions/diff?datasetId=${datasetId}&from=${from}&to=${to}`,
    { headers: mineHeaders(mineId) },
  )
}

export function rollbackVersionApi(mineId: number, versionId: number, note: string) {
  return request<RollbackResultView>(`/geo/versions/${versionId}/rollback`, {
    method: 'POST',
    data: { note },
    headers: mineHeaders(mineId),
  })
}

export function lockVersionApi(mineId: number, versionId: number) {
  return request<DatasetVersionView>(`/geo/versions/${versionId}/lock`, {
    method: 'POST',
    headers: mineHeaders(mineId),
  })
}

export function datasetManifestApi(mineId: number, datasetId: number, versionId?: number) {
  const q = versionId ? `?versionId=${versionId}` : ''
  return request<ManifestView>(`/geo/datasets/${datasetId}/manifest${q}`, {
    headers: mineHeaders(mineId),
  })
}

/** 导出表标识（与后端 exportTables 对齐） */
export const exportTableOptions = [
  { value: 'collar', label: '孔口' },
  { value: 'survey', label: '测斜' },
  { value: 'sample', label: '样品' },
  { value: 'grade', label: '品位' },
  { value: 'density', label: '体重' },
] as const

export interface ExportPayload {
  datasetId: number
  datasetVersionId?: number
  tables?: string[]
  reverseExport?: boolean
}

/** 导出：返回二进制（后端同步生成 xlsx）。 */
export function exportDatasetApi(mineId: number, payload: ExportPayload) {
  return requestBlob('/geo/exports', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}
