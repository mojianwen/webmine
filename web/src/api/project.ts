/**
 * 项目与坐标系接口客户端（M1，API-036~060）。
 *
 * 约定：所有接口都带 X-Mine-Id（后端 RequireMine 中间件强制要求），
 * 因此每个函数的第一个参数都是 mineId —— 不在这里偷偷读全局状态，
 * 页面切矿时能显式地重新拉取。
 */
import { request, requestWithMeta } from './request'

export interface ProjectView {
  id: number
  mineId: number
  code: string
  name: string
  projectType: string
  calcYear: number
  status: string
  ownerId: number | null
  crsId: number
  vdatumId: number
  unitSchemeId: number | null
  startDate: string | null
  archiveAt: string | null
  createdAt: string
  updatedAt: string
  version: number
  remark: string | null
}

export interface CrsView {
  id: number
  mineId: number
  code: string
  name: string
  epsg: number
  projString: string
  ellipsoid: string | null
  centralMeridian: number | null
  zoneNo: number | null
  zoneWidth: number | null
  yContainsZone: boolean
  falseEasting: number
  falseNorthing: number
  scaleFactor: number
  isPartitionCrs: boolean
  isCurrent: boolean
  version: number
}

export interface VdatumView {
  id: number
  mineId: number
  code: string
  name: string
  vdatumType: string
  offsetToNational: number
  isCurrent: boolean
  version: number
}

export interface UnitSchemeView {
  id: number
  mineId: number
  code: string
  name: string
  gradeUnit: string
  oreUnit: string
  metalUnit: string
  densityUnit: string
  isCurrent: boolean
  footerText: string
  version: number
}

export interface UnitFactorView {
  id: number
  gradeUnit: string
  oreUnit: string
  metalUnit: string
  factor: number
  formulaText: string
  isOverride: boolean
  overrideNote: string | null
  tableVersion: number
}

export interface LayerView {
  id: number
  mineId: number
  layerCode: string
  layerName: string
  discipline: string
  colorRgb: number
  lineType: string
  lineWeight: number
  sortNo: number
  inLegend: boolean
  isActive: boolean
}

export interface LayerMapView {
  version: number
  id: number
  mineId: number
  code: string
  name: string
  direction: string
  srcLayer: string
  layerId: number
  entityTypes: string | null
  unitScale: number
}

export interface LevelView {
  version: number
  id: number
  mineId: number
  code: string
  name: string
  elevation: number
  levelType: string
  sortNo: number
  isActive: boolean
}

export interface CodeRuleView {
  id: number
  mineId: number
  ruleType: string
  template: string
  seqWidth: number
  currentSeq: number
  resetScope: string
  sample: string | null
  version: number
}

export interface ProjectDetail {
  project: ProjectView
  crs: CrsView | null
  vdatum: VdatumView | null
  unitScheme: UnitSchemeView | null
}

export interface KnownPointPayload {
  name: string
  source: { e: number; n: number }
  target: { e: number; n: number }
}

export interface PointResidual {
  name: string
  dE: string
  dN: string
  dH: string | null
  d: string
  passed: boolean
  reason?: string
}

export interface KnownPointResult {
  passed: boolean
  count: number
  maxPlanResidual: string
  maxHeightResidual: string | null
  rms: string
  worstPoint: string
  points: PointResidual[]
  trimmed: string[]
  reasons: string[]
}

export interface CreateProjectPayload {
  code?: string
  name: string
  projectType: string
  calcYear: number
  ownerId?: number | null
  crsId?: number | null
  vdatumId?: number | null
  unitSchemeId?: number | null
  startDate?: string
  remark?: string
}

function mineHeaders(mineId: number): Record<string, string> {
  return { 'X-Mine-Id': String(mineId) }
}

// ===== 项目（API-036~040）=====

export interface ProjectListParams {
  status?: string
  projectType?: string
  calcYear?: number
  keyword?: string
  page?: number
  size?: number
}

export interface ProjectListResult {
  items: ProjectView[]
  total: number
  page: number
  size: number
}

export function listProjectsApi(mineId: number, params: ProjectListParams = {}) {
  const q = new URLSearchParams()
  if (params.status) q.set('status', params.status)
  if (params.projectType) q.set('projectType', params.projectType)
  if (params.calcYear) q.set('calcYear', String(params.calcYear))
  if (params.keyword) q.set('keyword', params.keyword)
  q.set('page', String(params.page ?? 1))
  q.set('size', String(params.size ?? 20))
  return request<ProjectListResult>(`/projects?${q.toString()}`, { headers: mineHeaders(mineId) })
}

/** 新建项目：需要 meta.demotedProjectId（旧在办项目被自动转历史时回传）。 */
export async function createProjectApi(mineId: number, payload: CreateProjectPayload) {
  const env = await requestWithMeta<ProjectView>('/projects', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
  const demoted = env.meta?.demotedProjectId
  return {
    project: env.data,
    demotedProjectId: typeof demoted === 'number' ? demoted : undefined,
  }
}

export function getProjectApi(mineId: number, id: number) {
  return request<ProjectDetail>(`/projects/${id}`, { headers: mineHeaders(mineId) })
}

export function updateProjectApi(
  mineId: number,
  id: number,
  payload: { name?: string; ownerId?: number | null; calcYear?: number; remark?: string; version: number },
) {
  return request<ProjectView>(`/projects/${id}`, {
    method: 'PATCH',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

export function archiveProjectApi(mineId: number, id: number) {
  return request<ProjectView>(`/projects/${id}/actions/archive`, {
    method: 'POST',
    headers: mineHeaders(mineId),
  })
}

// ===== 坐标系（API-041~045）=====

export interface CrsPayload {
  code?: string
  name?: string
  epsg?: number
  projString?: string
  ellipsoid?: string | null
  centralMeridian?: number | null
  zoneNo?: number | null
  zoneWidth?: number | null
  yContainsZone?: boolean
  falseEasting?: number
  falseNorthing?: number
  scaleFactor?: number
  isPartitionCrs?: boolean
  towgs84?: string
  inPlace?: boolean
  knownPoints?: KnownPointPayload[]
  tolerance?: { plan: number; height: number }
  activate?: boolean
}

export function listCrsApi(mineId: number) {
  return request<{ items: CrsView[] }>('/crs', { headers: mineHeaders(mineId) })
}

export function createCrsApi(mineId: number, payload: CrsPayload) {
  return request<CrsView>('/crs', { method: 'POST', data: payload, headers: mineHeaders(mineId) })
}

/** 新建版本（BR-05）：唯一允许"改坐标系"的入口。 */
export function newCrsVersionApi(mineId: number, id: number, payload: CrsPayload = {}) {
  return request<CrsView>(`/crs/${id}/actions/new-version`, {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

export function validateKnownPointsApi(
  mineId: number,
  payload: {
    crsId: number
    knownPoints: KnownPointPayload[]
    tolerance?: { plan: number; height: number }
    trim?: string[]
    activate?: boolean
  },
) {
  return request<KnownPointResult>('/crs/actions/validate-known-points', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

export function compareCrsApi(
  mineId: number,
  payload: { fromCrsId: number; toCrsId: number; points: { e: number; n: number }[] },
) {
  return request<{
    fromCrsId: number
    toCrsId: number
    count: number
    maxDist: number
    meanDist: number
    points: {
      index: number
      fromE: number
      fromN: number
      toE: number
      toN: number
      deltaE: number
      deltaN: number
      dist: number
    }[]
  }>('/crs/actions/compare', { method: 'POST', data: payload, headers: mineHeaders(mineId) })
}

// ===== 高程基准（API-046~047）=====

export function listVdatumsApi(mineId: number) {
  return request<{ items: VdatumView[] }>('/vdatums', { headers: mineHeaders(mineId) })
}

export function createVdatumApi(
  mineId: number,
  payload: { code: string; name: string; vdatumType: string; offsetToNational: number; setCurrent?: boolean },
) {
  return request<VdatumView>('/vdatums', { method: 'POST', data: payload, headers: mineHeaders(mineId) })
}

// ===== 单位方案与系数（API-048~051）=====

export function listUnitSchemesApi(mineId: number) {
  return request<{ items: UnitSchemeView[] }>('/unit-schemes', { headers: mineHeaders(mineId) })
}

export function createUnitSchemeApi(
  mineId: number,
  payload: {
    code?: string
    name?: string
    gradeUnit: string
    oreUnit: string
    metalUnit: string
    densityUnit?: string
    setCurrent?: boolean
  },
) {
  return request<UnitSchemeView>('/unit-schemes', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

export function newUnitSchemeVersionApi(mineId: number, id: number, payload: Record<string, unknown> = {}) {
  return request<UnitSchemeView>(`/unit-schemes/${id}/actions/new-version`, {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

export function unitFactorsApi(mineId: number, id: number) {
  return request<{
    items: UnitFactorView[]
    tableVersion: number
    footerText: string
    factorText: string
  }>(`/unit-schemes/${id}/factors`, { headers: mineHeaders(mineId) })
}

// ===== 图层 / 映射 / 中段 / 编号（API-052~060）=====

export function listLayersApi(mineId: number, discipline?: string) {
  const q = discipline ? `?discipline=${encodeURIComponent(discipline)}` : ''
  return request<{ items: LayerView[]; groups: Record<string, LayerView[]>; disciplines: string[] }>(
    `/layers${q}`,
    { headers: mineHeaders(mineId) },
  )
}

export function createLayerApi(
  mineId: number,
  payload: {
    layerCode: string
    layerName: string
    discipline?: string
    colorRgb?: number
    lineType?: string
    lineWeight?: number
    sortNo?: number
    inLegend?: boolean
    isActive?: boolean
  },
) {
  return request<LayerView>('/layers', { method: 'POST', data: payload, headers: mineHeaders(mineId) })
}

export function updateLayerApi(mineId: number, id: number, payload: Record<string, unknown>) {
  return request<LayerView>(`/layers/${id}`, {
    method: 'PUT',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

export function listLayerMapsApi(mineId: number, code?: string) {
  const q = code ? `?code=${encodeURIComponent(code)}` : ''
  return request<{ items: LayerMapView[] }>(`/layer-maps${q}`, { headers: mineHeaders(mineId) })
}

export function saveLayerMapApi(
  mineId: number,
  payload: {
    code: string
    name: string
    direction: string
    srcLayer: string
    layerId: number
    entityTypes?: string | null
    unitScale: number
  },
) {
  return request<LayerMapView>('/layer-maps', {
    method: 'POST',
    data: payload,
    headers: mineHeaders(mineId),
  })
}

export function setCurrentVdatumApi(mineId: number, id: number) {
  return request<VdatumView>(`/vdatums/${id}/actions/set-current`, { method: 'POST', headers: mineHeaders(mineId) })
}

export function updateLayerMapApi(mineId: number, id: number, data: Parameters<typeof saveLayerMapApi>[1] & { version: number }) {
  return request<LayerMapView>(`/layer-maps/${id}`, { method: 'PUT', data, headers: mineHeaders(mineId) })
}

export function updateLevelApi(mineId: number, id: number, data: Parameters<typeof createLevelApi>[1] & { version: number }) {
  return request<LevelView>(`/levels/${id}`, { method: 'PUT', data, headers: mineHeaders(mineId) })
}

export function listLevelsApi(mineId: number) {
  return request<{ items: LevelView[] }>('/levels', { headers: mineHeaders(mineId) })
}

export function createLevelApi(
  mineId: number,
  payload: { code: string; name: string; elevation: number; levelType?: string; sortNo?: number },
) {
  return request<LevelView>('/levels', { method: 'POST', data: payload, headers: mineHeaders(mineId) })
}

export function listCodeRulesApi(mineId: number) {
  return request<{ items: CodeRuleView[]; ruleTypes: string[] }>('/code-rules', {
    headers: mineHeaders(mineId),
  })
}

export function updateCodeRuleApi(
  mineId: number,
  id: number,
  payload: { template?: string; seqWidth?: number; resetScope?: string; currentSeq?: number; confirmReset?: boolean },
) {
  return request<CodeRuleView>(`/code-rules/${id}`, {
    method: 'PUT',
    data: payload,
    headers: mineHeaders(mineId),
  })
}
