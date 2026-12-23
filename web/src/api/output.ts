/**
 * 出图（M6）接口封装：图框模板、出图准备、预览、DXF 导出。
 *
 * 覆盖 API-147（图框列表）、API-148（新建图框）、API-149（出图准备）、
 * API-150（导出，202 异步）、API-151（图纸记录），以及两条页面必需的读接口：
 *   - `listDrawingsApi`：PG-66 打开时能"接着看上次那张"，不必每次回 PG-65 报 id；
 *   - `previewDrawingApi`：PG-66 是画布工作台，几何只能由服务端给——
 *     前端自己再算一遍必然会与服务端的"统计"对不上（设计明确要求两者一致）。
 *
 * 坐标口径：预览图元一律是**图纸毫米**，前端直接按 paperW/paperH 建视口，
 * 不要拿世界坐标再换算一次（换算里含"居中 + 坐标网对齐"两个服务端决定）。
 */
import { request } from './request'

function mineHeaders(mineId: number): Record<string, string> {
  return { 'X-Mine-Id': String(mineId) }
}

// ===== 图框模板（API-147 / API-148）=====

/** 图框视图（PG-65 的下拉框与图签映射检查）。 */
export interface FrameView {
  id: number
  code: string
  name: string
  paperSize: string
  /** 图幅宽高，mm。 */
  paperW: number
  paperH: number
  scaleDenom: number
  isDefault: boolean
  fileId: number | null
  margin: number
  coordNetSpacing: number
  /** 九项中已有锚点的键（mineName/drawingName/...）。 */
  titleBlockFields: string[]
  /** 锚点缺失的键。非空不等于不能出图——缺的是"值"才阻断（80001）。 */
  missingFields: string[]
}

export interface FramePayload {
  code: string
  name: string
  paperSize: string
  scaleDenom: number
  isDefault?: boolean
  /** 留空 = 用默认九宫格版式；给了就必须九项齐全（半套锚点会被后端 80001 拒掉）。 */
  titleBlock?: Record<string, [number, number]>
  frameConfig?: { margin?: number; coordNetSpacing?: number; paperW?: number; paperH?: number }
}

export async function listFramesApi(mineId: number): Promise<FrameView[]> {
  const res = await request<{ items: FrameView[] }>('/output/frames', { headers: mineHeaders(mineId) })
  return (res.items ?? []).map((f) => ({
    ...f,
    titleBlockFields: f.titleBlockFields ?? [],
    missingFields: f.missingFields ?? [],
  }))
}

export async function createFrameApi(mineId: number, body: FramePayload): Promise<FrameView> {
  return request<FrameView>('/output/frames', {
    method: 'POST',
    headers: mineHeaders(mineId),
    data: body,
  })
}

// ===== 出图准备（API-149）=====

/** 要素类型。与后端 assemble.go 的 elXxx 常量一一对应。 */
export type ElementType =
  | 'traverse'
  | 'tunnel_section'
  | 'grade_line'
  | 'sample_point'
  | 'drillhole'
  | 'ore_block'
  | 'text'
  | 'legend'
  | 'coord_net'
  | 'title_block'

export interface ElementInput {
  type: ElementType
  source?: string
  layerId?: number | null
  options?: Record<string, unknown>
}

export interface PrepareRequest {
  projectId?: number | null
  frameId: number
  levelId?: number | null
  scaleDenom: number
  elements: ElementInput[]
  layerMapId?: number | null
  name: string
  drawer: string
  checker: string
  /** 留空 = 按 prj_code_rule 的 drawing_no 规则取号。 */
  code?: string
}

/** 世界坐标窗口（米，E/N）。 */
export interface WorldRect {
  minE: number
  minN: number
  maxE: number
  maxN: number
}

/** 图签一项。missing=true 表示值缺失（阻断导出），不是锚点缺失。 */
export interface TitleFieldView {
  key: string
  label: string
  value: string
  missing: boolean
}

/** 一条体检项。level=error 阻断（code 80003），warning 只提示。 */
export interface CheckView {
  code: number
  level: string
  message: string
  blocking: boolean
}

/** 出图准备结果（设计 7.3.32）。 */
export interface PrepareResult {
  drawingId: number
  code: string
  status: string
  entityStats: Record<string, number>
  checks: CheckView[]
  estimatedSeconds: number
  frame: FrameView
  titleBlock: TitleFieldView[]
  window: WorldRect
  warnings: string[]
}

export async function prepareDrawingApi(
  mineId: number,
  body: PrepareRequest,
): Promise<PrepareResult> {
  const res = await request<PrepareResult>('/output/drawings', {
    method: 'POST',
    headers: mineHeaders(mineId),
    data: body,
  })
  return {
    ...res,
    entityStats: res.entityStats ?? {},
    checks: res.checks ?? [],
    titleBlock: res.titleBlock ?? [],
    warnings: res.warnings ?? [],
  }
}

// ===== 图纸记录（API-151）与列表 =====

export interface DrawingView {
  id: number
  code: string
  name: string
  status: string
  projectId: number | null
  frameId: number
  levelId: number | null
  fileId: number | null
  entityStats: Record<string, number>
  durationMs: number
  generatedAt: string | null
  createdAt: string
  elements: ElementInput[]
  titleBlock: TitleFieldView[]
  version: number
}

export async function getDrawingApi(mineId: number, id: number): Promise<DrawingView> {
  const res = await request<DrawingView>(`/output/drawings/${id}`, { headers: mineHeaders(mineId) })
  return {
    ...res,
    entityStats: res.entityStats ?? {},
    elements: res.elements ?? [],
    titleBlock: res.titleBlock ?? [],
  }
}

export async function listDrawingsApi(mineId: number, limit = 20): Promise<DrawingView[]> {
  const res = await request<{ items: DrawingView[] }>(`/output/drawings?limit=${limit}`, {
    headers: mineHeaders(mineId),
  })
  return (res.items ?? []).map((d) => ({ ...d, entityStats: d.entityStats ?? {} }))
}

// ===== 预览 =====

/** 预览图元。坐标是图纸毫米；line 两点、rect 四点、polyline 多点。 */
export interface PreviewEnt {
  kind: 'line' | 'polyline' | 'text' | 'circle' | 'rect'
  pts?: Array<[number, number]>
  text?: string
  h?: number
  rot?: number
  layer: string
}

export interface PreviewLayer {
  code: string
  name: string
  /** #RRGGBB。 */
  color: string
  lineType: string
  inLegend: boolean
  entities: PreviewEnt[]
}

export interface PreviewResult {
  drawingId: number
  code: string
  name: string
  status: string
  paperW: number
  paperH: number
  margin: number
  scaleDenom: number
  window: WorldRect
  layers: PreviewLayer[]
  stats: Record<string, number>
  checks: CheckView[]
  titleBlock: TitleFieldView[]
  fileId: number | null
  durationMs: number
  warnings: string[]
}

export async function previewDrawingApi(mineId: number, id: number): Promise<PreviewResult> {
  const res = await request<PreviewResult>(`/output/drawings/${id}/preview`, {
    headers: mineHeaders(mineId),
  })
  return {
    ...res,
    layers: (res.layers ?? []).map((l) => ({ ...l, entities: l.entities ?? [] })),
    stats: res.stats ?? {},
    checks: res.checks ?? [],
    titleBlock: res.titleBlock ?? [],
    warnings: res.warnings ?? [],
  }
}

// ===== 导出（API-150，202 异步）=====

export interface ExportStart {
  taskId: number
  drawingId: number
}

/**
 * 提交导出。
 *
 * overwrite=false 时，已 ready 的图纸会被拒（10005/409）——这是刻意的：
 * 图纸一旦签发过，覆盖就该是用户明确点头的动作，不能靠"再点一次"发生。
 */
export async function exportDrawingApi(
  mineId: number,
  id: number,
  overwrite = false,
): Promise<ExportStart> {
  return request<ExportStart>(`/output/drawings/${id}/actions/export`, {
    method: 'POST',
    headers: mineHeaders(mineId),
    data: { overwrite },
  })
}

/** 签名下载链接（DXF 产物）。ttl 上限 600 s，由后端夹紧。 */
export async function signFileUrlApi(
  mineId: number,
  fileId: number,
): Promise<{ url: string; expiresAt: string }> {
  return request<{ url: string; expiresAt: string }>(
    `/files/${fileId}/actions/sign-url`,
    { headers: mineHeaders(mineId) },
  )
}

// ===== 要素类型的中文名（三处页面共用一份，避免各写一套）=====

export interface ElementSpec {
  type: ElementType
  label: string
  /** 装饰类要素（坐标网/图例/图签）不计入要素统计。 */
  decorative: boolean
  /** 默认是否勾选。 */
  defaultOn: boolean
}

export const elementSpecs: ElementSpec[] = [
  { type: 'traverse', label: '导线', decorative: false, defaultOn: true },
  { type: 'tunnel_section', label: '巷道断面', decorative: false, defaultOn: true },
  { type: 'grade_line', label: '腰线', decorative: false, defaultOn: true },
  { type: 'sample_point', label: '测量点', decorative: false, defaultOn: true },
  // 钻孔与矿段默认勾上：中段平面图没有这两样，"这张图是谁画的、矿在哪"就答不上来。
  { type: 'drillhole', label: '钻孔', decorative: false, defaultOn: true },
  { type: 'ore_block', label: '矿段', decorative: false, defaultOn: true },
  { type: 'text', label: '注记', decorative: false, defaultOn: false },
  { type: 'legend', label: '图例', decorative: true, defaultOn: true },
  { type: 'coord_net', label: '坐标网', decorative: true, defaultOn: true },
  { type: 'title_block', label: '图签', decorative: true, defaultOn: true },
]

export function elementLabel(type: string): string {
  return elementSpecs.find((s) => s.type === type)?.label ?? type
}

// ===== 报表（M6-2：API-152~156）=====

/**
 * 报表与出图共用 F 包权限（output:report:*），但产品线不同：
 * 出图交的是 CAD 文件，报表交的是客户 xlsx 表样回填后的 Excel。
 *
 * 三处口径与出图不同，别照抄：
 *   - **预览是同步的**（POST /output/reports/preview），不落库、不打水印；
 *   - **导出每次都是新任务**（nonce），连点两次会给两份文件——设计明确允许；
 *   - **未审批不是错误**（BR-14），返回里带 watermark 提示，照常能导。
 */

/** 一个可选字段。required=true 的列缺了就不许保存模板（80001）。 */
export interface ReportField {
  key: string
  label: string
  /** text / numeric / int。numeric 含非数字字符时导出会被 80002 拒。 */
  kind: string
  decimals: number
  required: boolean
  /** 汇总小计是否累加。品位/体重/合格率是强度量，这里恒为 false。 */
  summable: boolean
}

export interface ReportDataSource {
  code: string
  label: string
  fields: ReportField[]
  unit: string
}

export interface ReportColumn {
  cell: string
  col: number
  field: string
  label: string
  kind: string
}

export interface SummaryDim {
  by: string
  label: string
}

export interface ReportTemplate {
  id: number
  code: string
  name: string
  dataSource: string
  dataSourceLabel: string
  fileId: number | null
  sheetName: string
  /** 单元格地址 → 字段键，例如 {"D5":"blockNo"}。 */
  mapping: Record<string, string>
  summaryDims: SummaryDim[]
  /** 字段名 → 单元格地址，例如 {"mineName":"A1"}。 */
  headerFields: Record<string, string>
  isDefault: boolean
  version: number
  /** 随矿山自动补种的内置模板（STD-*）。 */
  builtin: boolean
  /** 必需列里还没映射的字段键。保存时后端会拒，这里只用于提示。 */
  missingFields: string[]
  rowStart: number
  columnCount: number
  columns: ReportColumn[]
  updatedAt: string
}

export interface ReportTemplatePayload {
  id?: number
  code: string
  name: string
  dataSource: string
  fileId?: number | null
  sheetName?: string
  mapping: Record<string, string>
  summaryDims?: SummaryDim[]
  headerFields?: Record<string, string>
  isDefault?: boolean
  /** 新建传 0 / 不传；更新传读到的版本号（乐观锁）。 */
  version?: number
}

export interface TemplateListResult {
  items: ReportTemplate[]
  dataSources: ReportDataSource[]
  dimensions: SummaryDim[]
}

export async function listTemplatesApi(mineId: number): Promise<TemplateListResult> {
  const res = await request<TemplateListResult>('/output/templates', {
    headers: mineHeaders(mineId),
  })
  return {
    items: (res.items ?? []).map((t) => ({
      ...t,
      mapping: t.mapping ?? {},
      headerFields: t.headerFields ?? {},
      summaryDims: t.summaryDims ?? [],
      missingFields: t.missingFields ?? [],
      columns: t.columns ?? [],
    })),
    dataSources: res.dataSources ?? [],
    dimensions: res.dimensions ?? [],
  }
}

/** 保存模板。缺必需列时后端 80001 拒绝（保存即校验，不等导出）。 */
export async function saveTemplateApi(
  mineId: number,
  body: ReportTemplatePayload,
): Promise<ReportTemplate> {
  return request<ReportTemplate>('/output/templates', {
    method: 'POST',
    headers: mineHeaders(mineId),
    data: body,
  })
}

export async function deleteTemplateApi(mineId: number, id: number): Promise<void> {
  await request(`/output/templates/${id}`, {
    method: 'DELETE',
    headers: mineHeaders(mineId),
  })
}

export interface ReportQuery {
  templateId?: number
  dataSource?: string
  projectId?: number | null
  reserveVersionId?: number | null
  calcChainId?: number | null
  datasetId?: number | null
  element?: string
  filters?: Record<string, unknown>
  maxRows?: number
}

export interface ReportPreview {
  templateId: number
  templateName: string
  dataSource: string
  headers: string[]
  rows: string[][]
  totalRows: number
  truncated: boolean
  /** 由后端 units.FooterText 生成，前端不许自己拼。 */
  footerText: string
  /** 非空 = 导出会打草稿水印（成果版本未发布）。 */
  watermark: string
  element: string
  rowStart: number
  templateFileId: number | null
  missingFields: string[]
  checks: CheckView[]
  reserveTitle: string
  versionInfo: Record<string, unknown>
}

export async function previewReportApi(
  mineId: number,
  body: ReportQuery,
): Promise<ReportPreview> {
  const res = await request<ReportPreview>('/output/reports/preview', {
    method: 'POST',
    headers: mineHeaders(mineId),
    data: body,
  })
  return {
    ...res,
    headers: res.headers ?? [],
    rows: res.rows ?? [],
    missingFields: res.missingFields ?? [],
    checks: res.checks ?? [],
    versionInfo: res.versionInfo ?? {},
  }
}

export interface ReportExportStart {
  taskId: number
  exportId: number
}

/**
 * 提交导出（202）。
 *
 * nonce：设计 7.3.35 里这是**唯一**允许绕开幂等复用的任务类型，
 * 所以每次调用都生成新的——"连点两次得到两份文件"是有意为之，不是缺陷。
 */
export async function exportReportApi(
  mineId: number,
  body: ReportQuery & { fileName?: string },
): Promise<ReportExportStart> {
  return request<ReportExportStart>('/output/reports', {
    method: 'POST',
    headers: mineHeaders(mineId),
    data: { ...body, nonce: makeNonce() },
  })
}

export interface ReportExportRecord {
  id: number
  templateId: number
  templateName: string
  dataSource: string
  fileId: number | null
  fileName: string
  withWatermark: boolean
  footerText: string
  versionSnapshot: Record<string, unknown>
  reserveVersionId: number | null
  createdAt: string
  createdBy: number
}

export async function getReportExportApi(
  mineId: number,
  id: number,
): Promise<ReportExportRecord> {
  return request<ReportExportRecord>(`/output/reports/${id}`, {
    headers: mineHeaders(mineId),
  })
}

export async function listReportExportsApi(
  mineId: number,
  limit = 10,
): Promise<ReportExportRecord[]> {
  const res = await request<{ items: ReportExportRecord[] }>(`/output/reports?limit=${limit}`, {
    headers: mineHeaders(mineId),
  })
  return res.items ?? []
}

/** nonce 只需"每次调用不同"，不用密码学强度。 */
function makeNonce(): string {
  return `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`
}
