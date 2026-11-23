/**
 * 地质数据模块（M2）的纯函数：枚举标签、错误码 → 可执行提示。
 *
 * 与 lib/project.ts 同构：标签映射与错误码翻译都是"纯逻辑"，抽出来能单测，
 * 页面只负责渲染。与后端 validate.go 的枚举、errs.go 的 40xxx 码段对齐。
 */

// ===== 枚举与标签（与后端 validate.go 的枚举表一致）=====

export const holeTypes = ['vertical', 'inclined'] as const
export const datasetTypes = ['drillhole', 'trench', 'survey'] as const
export const trajectoryMethods = ['linear', 'min_curvature', 'tangent'] as const
export const gradeUnits = ['g/t', '%', 'g/m3', 'kg/t', 'ppm'] as const
export const mappingTableTypes = [
  'collar',
  'survey',
  'sample',
  'lithology',
  'density',
  'check',
  'composite',
] as const

export const importSources = ['excel', 'cad', 'cass'] as const
export const importStatuses = ['running', 'succeeded', 'failed', 'partial'] as const

const holeTypeLabels: Record<string, string> = {
  vertical: '直孔',
  inclined: '斜孔',
}

const datasetTypeLabels: Record<string, string> = {
  drillhole: '钻孔库',
  trench: '槽探',
  survey: '测量',
}

const trajectoryMethodLabels: Record<string, string> = {
  linear: '直线法',
  min_curvature: '最小曲率法',
  tangent: '正切法',
}

const mappingTableTypeLabels: Record<string, string> = {
  collar: '孔口表',
  survey: '测斜表',
  sample: '样品表',
  lithology: '岩性表',
  density: '体重表',
  check: '内外检表',
  composite: '组合样表',
}

export function holeTypeLabel(v: string): string {
  return holeTypeLabels[v] ?? v
}

export function datasetTypeLabel(v: string): string {
  return datasetTypeLabels[v] ?? v
}

export function trajectoryMethodLabel(v: string): string {
  return trajectoryMethodLabels[v] ?? v
}

export function mappingTableTypeLabel(v: string): string {
  return mappingTableTypeLabels[v] ?? v
}

const importSourceLabels: Record<string, string> = {
  excel: 'Excel 表格',
  cad: 'CAD 图纸',
  cass: 'CASS 点位',
}

const importStatusLabels: Record<string, string> = {
  running: '进行中',
  succeeded: '成功',
  failed: '失败',
  partial: '部分成功',
}

export function importSourceLabel(v: string): string {
  return importSourceLabels[v] ?? v
}

export function importStatusLabel(v: string): string {
  return importStatusLabels[v] ?? v
}

// ===== 错误码 → 可执行提示（与后端 40xxx 码段对齐）=====

export interface GeoErrorHint {
  title: string
  hint: string
  jumpTo?: string
  jumpLabel?: string
}

/**
 * 40xxx 段（地质数据）的错误码翻译。
 *
 * 后端 message 是给调用方看的，前端还要给"下一步点哪里"。
 * 主线1 涉及：40001 孔号重复、40002 样品重叠、40003 样品超孔深、
 * 40004 品位越界、40007 映射缺列、40010 测斜超孔深、40011 岩性非法、
 * 40015 深度倒挂、40037 体重越界。
 */
export function geoErrorHintOf(code: number): GeoErrorHint | undefined {
  switch (code) {
    case 40001:
      return {
        title: '钻孔号重复',
        hint: '同一矿山内钻孔号必须唯一。请换一个孔号，或先到列表里确认是否已录过这个孔。',
      }
    case 40002:
      return {
        title: '样品区间重叠',
        hint: '同一钻孔的样品采样区间不能互相重叠，请核对起止深度。',
      }
    case 40003:
      return {
        title: '样品深度超过孔深',
        hint: '样品的终止深度不能大于孔深，请核对录入的孔深或样品深度。',
      }
    case 40004:
      return {
        title: '品位值越界',
        hint: '品位不能为负；百分比单位的品位不能超过 100%。请核对化验单。',
      }
    case 40006:
      return {
        title: '导入文件格式不支持',
        hint: '请确认文件是 .xlsx（Excel）、ASCII DXF（CAD）或 CASS 点位文本，并检查是否加密或损坏。',
      }
    case 40007:
      return {
        title: '字段映射缺少必填列',
        hint: '该表有必须映射的字段还没映射到源列，请补齐映射后再保存。',
        jumpTo: 'geo-hole-mapping',
        jumpLabel: '去补字段映射',
      }
    case 40010:
      return {
        title: '测斜点深度超过孔深',
        hint: '测斜点的深度不能大于孔深，请核对测斜数据。',
      }
    case 40011:
      return {
        title: '岩性代号不在字典中',
        hint: '请到字典管理里补充该岩性代号，或改用已有代号。',
      }
    case 40015:
      return {
        title: '深度倒挂',
        hint: '起始深度不能大于等于终止深度，测斜深度必须严格递增，请核对录入。',
      }
    case 40013:
      return {
        title: '体重缺失',
        hint: '该岩性没有实测体重也没有岩性均值，吨位无法计算。请补体重记录或设置岩性均值。',
      }
    case 40032:
      return {
        title: '特高品位比例异常',
        hint: '受影响样品超过 10%，通常是上限设太低或品位单位错。请把倍数调大、或改分位数阈值后重新预演。',
      }
    case 40033:
      return {
        title: '组合残段过多',
        hint: '残段低于最小有效长度的比例超过 20%，说明组合长度与样品长度严重不匹配。请调整组合长度或把残段处理改为「并入上一段」。',
      }
    case 40035:
      return {
        title: '金属量守恒校验失败',
        hint: '这是计算实现问题（不是数据问题），请把这个孔号反馈给技术方排查。',
      }
    case 40036:
      return {
        title: '处理后均值未下降',
        hint: '上限算错了（多半是拿未剔除极值的均值乘倍数）。请重新预演确认 g_cap 是否合理。',
      }
    case 40037:
      return {
        title: '体重值越界',
        hint: '体重应在 1.0~5.0 t/m³ 之间，通常是单位或量级录错了，请核对。',
      }
    case 40005:
      return {
        title: '版本已锁定',
        hint: '该版本已被锁定（或已参与计算），不能再写入、也不能作为回滚目标。要改数据请提交新版本。',
        jumpTo: 'geo-versions',
        jumpLabel: '去版本页提交新版本',
      }
    case 40031:
      return {
        title: '回滚目标非法',
        hint: '回滚目标不存在、不属于当前数据集，或已被作废。请回版本列表重新选择。',
        jumpTo: 'geo-versions',
        jumpLabel: '回到版本列表',
      }
    default:
      return undefined
  }
}

// ===== 数值与日期 =====

/** 深度统一 2 位小数 + 单位（现场习惯 100.00m）。 */
export function formatDepth(v: number | null | undefined): string {
  if (v === null || v === undefined || Number.isNaN(v)) return '—'
  return `${v.toFixed(2)} m`
}

/** 孔口坐标一句话（E/N/Z）。 */
export function formatCollar(c: { e: number; n: number; z: number } | null | undefined): string {
  if (!c) return '—'
  return `E ${c.e.toFixed(3)} · N ${c.n.toFixed(3)} · Z ${c.z.toFixed(3)}`
}

/** 品位显示：空值显式标「未检」，避免把 null 当成 0。 */
export function formatGrade(v: number | null | undefined): string {
  if (v === null || v === undefined) return '未检'
  return String(v)
}

// ===== 主线3：治理与统计的枚举标签 =====

export const issueLevels = ['error', 'warn', 'info'] as const
export const topgradeMethods = ['multiple', 'percentile', 'fixed'] as const
export const topgradeProcessModes = [
  'truncate',
  'replace_neighbor',
  'distance_weighted',
  'separate',
  'exclude',
  'none',
] as const
export const compositeModes = ['fixed_length', 'by_cutoff'] as const
export const tailModes = ['merge_prev', 'separate', 'discard'] as const
export const zoneDims = ['lithology', 'level', 'hole_type', 'segment'] as const
export const checkTriggers = ['manual', 'import', 'calc', 'drawing', 'export'] as const

const issueLevelLabels: Record<string, string> = {
  error: '错误（阻断）',
  warn: '警告（需确认）',
  info: '提示',
}

const issueTypeLabels: Record<string, string> = {
  overlap: '样品区间重叠',
  over_depth: '样品超孔深',
  depth_reverse: '深度倒挂',
  grade_range: '品位越界',
  no_depth: '孔深缺失',
  no_density: '体重缺失',
  survey_missing: '测斜缺失',
  grade_missing: '品位缺失',
  assay_dup: '化验编号重复',
  no_logging: '整孔无编录',
  assay_missing: '化验编号缺失',
  grade_zero_elem: '品位全零占位',
  survey_inferred: '轨迹含推算点',
}

const topgradeMethodLabels: Record<string, string> = {
  multiple: '均值倍数法',
  percentile: '分位数法',
  fixed: '固定阈值法',
}

const topgradeProcessLabels: Record<string, string> = {
  truncate: '截断到上限（cap）',
  replace_neighbor: '邻近样品替代（cap）',
  distance_weighted: '距离反比折算（cap）',
  separate: '单独处理不计平均（separate）',
  exclude: '整条剔除（exclude）',
  none: '不处理',
}

const topgradeModeLabels: Record<string, string> = {
  cap: 'cap·参与平均',
  separate: 'separate·不参与平均',
  exclude: 'exclude·剔除',
}

const compositeModeLabels: Record<string, string> = {
  fixed_length: '按固定长度',
  by_cutoff: '按圈矿指标',
}

const tailModeLabels: Record<string, string> = {
  merge_prev: '并入上一段',
  separate: '单独成段',
  discard: '丢弃',
}

const zoneDimLabels: Record<string, string> = {
  lithology: '岩性',
  level: '中段',
  hole_type: '孔别',
  segment: '矿段',
}

const versionStatusLabels: Record<string, string> = {
  draft: '草稿',
  committed: '已提交',
  locked: '已锁定',
  obsolete: '已作废',
}

const checkTriggerLabels: Record<string, string> = {
  manual: '手动触发',
  import: '导入后检查',
  calc: '算量前检查',
  drawing: '出图前检查',
  export: '导出前检查',
}

export function issueLevelLabel(v: string): string {
  return issueLevelLabels[v] ?? v
}
export function issueTypeLabel(v: string): string {
  return issueTypeLabels[v] ?? v
}
export function topgradeMethodLabel(v: string): string {
  return topgradeMethodLabels[v] ?? v
}
export function topgradeProcessLabel(v: string): string {
  return topgradeProcessLabels[v] ?? v
}
export function topgradeModeLabel(v: string): string {
  return topgradeModeLabels[v] ?? v
}
export function compositeModeLabel(v: string): string {
  return compositeModeLabels[v] ?? v
}
export function tailModeLabel(v: string): string {
  return tailModeLabels[v] ?? v
}
export function zoneDimLabel(v: string): string {
  return zoneDimLabels[v] ?? v
}
export function versionStatusLabel(v: string): string {
  return versionStatusLabels[v] ?? v
}
export function checkTriggerLabel(v: string): string {
  return checkTriggerLabels[v] ?? v
}

/** 质量评分色阶：≥85 优秀 / ≥70 合格 / ≥60 预警 / <60 不合格。 */
export function qualityGrade(score: number): { label: string; tone: 'good' | 'ok' | 'warn' | 'bad' } {
  if (score >= 85) return { label: '优秀', tone: 'good' }
  if (score >= 70) return { label: '合格', tone: 'ok' }
  if (score >= 60) return { label: '预警', tone: 'warn' }
  return { label: '不合格', tone: 'bad' }
}

/** 统计指标的中文标签（表格首列用）。 */
export const statFieldLabels: Record<string, string> = {
  mean: '平均值',
  median: '中位数',
  std: '标准差',
  variance: '方差',
  cv: '变化系数',
  min: '最小值',
  max: '最大值',
  p10: 'P10',
  p25: 'P25',
  p50: 'P50',
  p75: 'P75',
  p90: 'P90',
  p97_5: 'P97.5',
}

const changeOpLabels: Record<string, string> = {
  insert: '新增',
  update: '修改',
  delete: '删除',
}

const changeTableLabels: Record<string, string> = {
  geo_hole: '孔口',
  geo_hole_survey: '测斜',
  geo_sample: '样品',
  geo_sample_grade: '品位',
  geo_sample_density: '体重',
}

const changeFieldLabels: Record<string, string> = {
  hole_no: '孔号',
  hole_type: '孔别',
  collar: '孔口坐标',
  depth_max: '孔深',
  azimuth: '方位角',
  dip: '倾角',
  trajectory_method: '轨迹算法',
  drilled_at: '施工日期',
  final_lith_code: '终孔岩性',
  level_id: '中段',
  sample_no: '样品号',
  depth_from: '自深',
  depth_to: '至深',
  lith_code: '岩性',
  assay_no: '化验编号',
  element_code: '元素',
  grade_raw: '原品位',
  grade_value: '生效品位',
  grade_unit: '单位',
  topgrade_mode: '特高处理',
  is_processed: '已处理',
  process_note: '处理说明',
  density_value: '体重',
  moisture: '湿度',
  value_mode: '取值方式',
}

export function changeOpLabel(v: string): string {
  return changeOpLabels[v] ?? v
}
export function changeTableLabel(v: string): string {
  return changeTableLabels[v] ?? v
}
export function changeFieldLabel(v: string): string {
  return changeFieldLabels[v] ?? v
}

/** 差异值展示：null 与空串必须能区分开（否者看不出"清空"和"没填"）。 */
export function diffValueText(v: unknown): string {
  if (v === null || v === undefined) return '（空）'
  if (typeof v === 'string') return v === '' ? '（空串）' : v
  if (typeof v === 'object') return JSON.stringify(v)
  return String(v)
}
