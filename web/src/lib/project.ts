/**
 * 项目与坐标系模块的纯函数（M1）。
 *
 * 为什么单独抽 lib：错误码 → 用户可执行动作的映射、已知点粘贴解析、表单分步校验
 * 这三块都是"纯逻辑"，放进 .vue 就只能靠点界面来验。抽出来后可以直接单测，
 * 页面只负责渲染。
 */

// ===== 枚举与标签（与 DB ck_* 约束一致）=====

export const projectTypes = ['reserve', 'model', 'drawing', 'survey'] as const
export type ProjectType = (typeof projectTypes)[number]

export const projectStatuses = ['active', 'historical', 'archived'] as const
export type ProjectStatus = (typeof projectStatuses)[number]

export const vdatumTypes = ['1956_yellow_sea', '1985_national', 'local', 'other'] as const
export const gradeUnits = ['g/t', '%', 'g/m3', 'kg/t', 'ppm'] as const
export const oreUnits = ['t', 'm3'] as const
export const metalUnits = ['t', 'kg', 'g', 'oz'] as const
export const densityUnits = ['t/m3', 'g/cm3'] as const
export const ruleTypes = [
  'project_no',
  'block_no',
  'section_no',
  'segment_no',
  'drawing_no',
  'tunnel_no',
] as const

const projectTypeLabels: Record<string, string> = {
  reserve: '储量计算',
  model: '三维建模',
  drawing: '成图出表',
  survey: '井下测量',
}

const vdatumTypeLabels: Record<string, string> = {
  '1956_yellow_sea': '1956 黄海高程',
  '1985_national': '1985 国家高程',
  local: '地方独立高程',
  other: '其它',
}

const ruleTypeLabels: Record<string, string> = {
  project_no: '工程号',
  block_no: '块段号',
  section_no: '断面号',
  segment_no: '矿段号',
  drawing_no: '图号',
  tunnel_no: '巷道号',
}

const disciplineLabels: Record<string, string> = {
  general: '通用',
  survey: '测量',
  geology: '地质',
  reserve: '储量',
  survey_underground: '井下测量',
}

export function projectTypeLabel(v: string): string {
  return projectTypeLabels[v] ?? v
}

export function vdatumTypeLabel(v: string): string {
  return vdatumTypeLabels[v] ?? v
}

export function ruleTypeLabel(v: string): string {
  return ruleTypeLabels[v] ?? v
}

export function disciplineLabel(v: string): string {
  return disciplineLabels[v] ?? v
}

export interface StatusMeta {
  label: string
  /** Badge 的视觉等级，页面直接映射成样式类 */
  tone: 'ok' | 'warn' | 'muted'
  hint: string
}

export function projectStatusMeta(status: string): StatusMeta {
  switch (status) {
    case 'active':
      return { label: '在办', tone: 'ok', hint: '可编辑，同类型同年度只允许一个' }
    case 'historical':
      return { label: '历史', tone: 'warn', hint: '已被同年度新项目替代，仅可查询' }
    case 'archived':
      return { label: '已归档', tone: 'muted', hint: '全项目只读，不可再修改' }
    default:
      return { label: status, tone: 'muted', hint: '' }
  }
}

// ===== 错误码 → 可执行提示 =====

export interface ErrorHint {
  title: string
  hint: string
  /** 建议跳转的页面名（vue 路由 name），无则为 undefined */
  jumpTo?: string
  jumpLabel?: string
}

/**
 * 30xxx 段的错误码翻译。
 *
 * 设计明确要求每个码都要有"处置"文案（错误码表 T624 的「前端建议处理」列），
 * 但后端 message 是给接口调用方的，前端还要给出**下一步点哪里**。
 */
export function errorHintOf(code: number): ErrorHint | undefined {
  switch (code) {
    case 30001:
      return {
        title: '矿山还没配齐坐标系 / 高程基准 / 单位方案',
        hint: '建项目之前必须先绑定这三件套，否则项目里的坐标没有转换依据。',
        jumpTo: 'settings-crs',
        jumpLabel: '去配置坐标系',
      }
    case 30002:
      return {
        title: '该坐标系已被项目引用，不能直接修改',
        hint: '历史成果要能复现，所以旧版本永不原地改。请用「新建版本」生成一份新参数。',
      }
    case 30003:
      return {
        title: '已知点校验未通过',
        hint: '先看是哪几个点超限：改参数重试，或核对这些点的坐标是否抄错。没有"强制通过"开关。',
      }
    case 30004:
      return {
        title: '该单位组合缺少换算系数',
        hint: '系数矩阵里没有这一行，算出来的金属量会错。请改用种子自带的标准组合，或让管理员补系数行。',
        jumpTo: 'settings-units',
        jumpLabel: '查看系数矩阵',
      }
    case 30600:
      return { title: '本期只支持平面四参数', hint: 'towgs84 里带了 dz/rx/ry，属于三维七参数，需要联系实施处理。' }
    case 30601:
      return {
        title: '坐标位移异常（超过 5 km）',
        hint: '最常见原因是 Y 值里的带号没剥离。先确认该坐标系「带号是否含在 Y 值」这项配置对不对。',
      }
    case 30602:
      return {
        title: '剔除的已知点太多',
        hint: '剔除数不能超过点数 ÷ 5，否则等于"删到通过"。确需剔除请找总工程师强制启用。',
      }
    case 30603:
      return { title: '已知点点号重复', hint: '同一套已知点里点号必须唯一，改名或删掉重复行。' }
    case 30604:
      return {
        title: '坐标疑似未加显示原点',
        hint: '提交的 E 值太小而矿山原点是大数，说明数据是"减掉原点"的局部坐标，请把原点加回去。',
      }
    case 30607:
      return {
        title: '编号规则异常',
        hint: '模板必须包含 {seq} 流水号占位符，否则同类型编号会全部撞车。',
        jumpTo: 'settings-layers',
        jumpLabel: '去改编号规则',
      }
    default:
      return undefined
  }
}

// ===== 坐标系展示 =====

export interface CrsLike {
  id: number
  code: string
  name: string
  epsg?: number
  zoneNo?: number | null
  zoneWidth?: number | null
  yContainsZone?: boolean
  falseEasting?: number
  isCurrent?: boolean
  version?: number
}

/** 投影参数的一句话描述（列表里比堆一堆字段更好读）。 */
export function crsSummary(c: CrsLike): string {
  const parts: string[] = []
  if (c.zoneWidth) parts.push(`${c.zoneWidth} 度带`)
  if (c.zoneNo) parts.push(`第 ${c.zoneNo} 带`)
  if (c.yContainsZone) parts.push('Y 含带号')
  // 只有明确是 false 才敢说"不含带号"：字段缺省时下这个结论会误导用户
  else if (c.yContainsZone === false) parts.push('Y 不含带号')
  if (c.falseEasting) parts.push(`假东 ${c.falseEasting}`)
  return parts.join(' · ') || '未填写投影参数'
}

/** 升版后的编码预览（与后端 NextVersionCode 同规则）。 */
export function nextVersionCode(code: string, version: number): string {
  const base = code.replace(/-v\d+$/, '')
  return `${base}-v${version}`
}

// ===== 已知点粘贴解析 =====

export interface ParsedKnownPoint {
  name: string
  source: { e: number; n: number }
  target: { e: number; n: number }
}

export interface ParseResult {
  points: ParsedKnownPoint[]
  /** 逐行错误（行号从 1 开始，对应用户粘贴的第几行） */
  errors: { line: number; message: string }[]
}

const NUM = /^[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?$/

/**
 * 解析粘贴的已知点表。
 *
 * 支持逗号 / 制表符 / 多个空格分隔，每行 5 列：点名, 源E, 源N, 目标E, 目标N。
 * 之所以让用户"粘贴"而不是逐行录入：现场拿到的是 Excel 里的一列点，
 * 逐个敲 5 个数字既慢又容易抄错，而抄错一个数正好会表现为"校验不通过"。
 */
export function parseKnownPoints(text: string): ParseResult {
  const points: ParsedKnownPoint[] = []
  const errors: { line: number; message: string }[] = []
  const lines = text.split(/\r?\n/)
  lines.forEach((raw, idx) => {
    const line = raw.trim()
    if (!line || line.startsWith('#')) return
    const cols = line.split(/[,，\t]+|\s{2,}/).map((s) => s.trim()).filter(Boolean)
    // 单空格分隔也接受（现场常见 "G01 412345.12 3123456.78 ..."）。
    // 只有"完全没切出分隔符"时才退回按空白切：否则 "G01,1,2" 这种列数不足的行
    // 会被整行当成一列，报出"实际 1 列"这种误导性错误。
    const cells = cols.length > 1 ? cols : line.split(/\s+/).filter(Boolean)
    if (cells.length < 5) {
      errors.push({ line: idx + 1, message: `需要 5 列（点名、源E、源N、目标E、目标N），实际 ${cells.length} 列` })
      return
    }
    const nums = cells.slice(1, 5)
    const bad = nums.findIndex((n) => !NUM.test(n))
    if (bad >= 0) {
      errors.push({ line: idx + 1, message: `第 ${bad + 2} 列「${nums[bad]}」不是数字` })
      return
    }
    points.push({
      name: cells[0],
      source: { e: Number(nums[0]), n: Number(nums[1]) },
      target: { e: Number(nums[2]), n: Number(nums[3]) },
    })
  })
  return { points, errors }
}

// ===== 新建项目向导的分步校验 =====

export interface ProjectForm {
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

export interface StepResult {
  ok: boolean
  errors: string[]
}

export function validateBasics(f: ProjectForm): StepResult {
  const errors: string[] = []
  if (!f.name.trim()) errors.push('项目名称必填')
  else if (f.name.trim().length > 128) errors.push('项目名称不能超过 128 个字符')
  if (!projectTypes.includes(f.projectType as ProjectType)) errors.push('请选择项目类型')
  if (!Number.isInteger(f.calcYear) || f.calcYear < 2000 || f.calcYear > 2100)
    errors.push('计算年度应在 2000~2100 之间')
  if (f.remark && f.remark.length > 500) errors.push('备注不能超过 500 个字符')
  return { ok: errors.length === 0, errors }
}

/** 三件套必须在向导的坐标系/单位步骤里选出来（或用矿山默认）。 */
export function validateBindings(f: ProjectForm): StepResult {
  const errors: string[] = []
  if (!f.crsId) errors.push('请选择坐标系（或先在坐标系配置里绑定矿山默认坐标系）')
  if (!f.vdatumId) errors.push('请选择高程基准')
  if (!f.unitSchemeId) errors.push('请选择单位方案')
  return { ok: errors.length === 0, errors }
}

// ===== 单位组合（与后端 CheckUnitCombo 的语义关一致）=====

/**
 * 前端的"先拦一道"：oz 只能配 g/t 或 g/m3，% 不能配 g/oz。
 *
 * 注意这不替代后端校验——后端 30606 才是权威；这里只是让用户在下拉框里
 * 就不会选出物理上不成立的组合，少一次往返。
 */
export function unitComboIssue(grade: string, metal: string): string | undefined {
  if (metal === 'oz' && grade !== 'g/t' && grade !== 'g/m3') {
    return '金属量用 oz（金衡盎司）时，品位单位只能是 g/t 或 g/m3'
  }
  if (grade === '%' && (metal === 'g' || metal === 'oz')) {
    return '品位用 % 时，金属量单位请用 t 或 kg'
  }
  return undefined
}

/** 系数的人类可读写法（与后端 units.FormatFactor 对齐：10 的整数次幂用上标）。 */
export function formatFactor(f: number): string {
  if (f === 1) return '1'
  if (f === 0) return '0'
  const exp = Math.round(Math.log10(Math.abs(f)))
  if (Math.abs(Math.abs(f) - Math.pow(10, exp)) <= 1e-15 * Math.abs(f)) {
    const sup: Record<string, string> = {
      '-': '⁻',
      '0': '⁰',
      '1': '¹',
      '2': '²',
      '3': '³',
      '4': '⁴',
      '5': '⁵',
      '6': '⁶',
      '7': '⁷',
      '8': '⁸',
      '9': '⁹',
    }
    return '10' + String(exp).split('').map((c) => sup[c] ?? c).join('')
  }
  return String(f)
}

// ===== 日期与数值 =====

/** YYYY-MM-DD（后端 date 列的原样格式，不做时区转换）。 */
export function formatDate(v: string | null | undefined): string {
  if (!v) return '—'
  return /^\d{4}-\d{2}-\d{2}/.test(v) ? v.slice(0, 10) : '—'
}

/** 标高统一 3 位小数 + 单位（现场习惯 1400.000m）。 */
export function formatElevation(v: number | null | undefined): string {
  if (v === null || v === undefined || Number.isNaN(v)) return '—'
  return `${v.toFixed(3)} m`
}

/** 当前年度（新建项目的默认值）。 */
export function currentYear(now: Date = new Date()): number {
  return now.getFullYear()
}

/** 状态筛选按钮（空字符串表示"全部"）。 */
export const statusFilters = [
  { value: '', label: '全部' },
  { value: 'active', label: '在办' },
  { value: 'historical', label: '历史' },
  { value: 'archived', label: '已归档' },
] as const

// ===== 图层颜色（DB 存整数，界面用 hex） =====

/**
 * 真彩色整数 → #rrggbb。
 *
 * DB 里 color_rgb 是 0~16777215 的整数（DXF 真彩色），
 * 而 `<input type="color">` 只认 #rrggbb，两边必须在这里换。
 */
export function intToHexColor(v: number): string {
  const n = Math.max(0, Math.min(16777215, Math.trunc(v)))
  return '#' + n.toString(16).padStart(6, '0')
}

/** #rrggbb → 真彩色整数；非法输入返回白色（与 DB 默认值 16777215 一致）。 */
export function hexColorToInt(hex: string): number {
  const m = /^#?([0-9a-fA-F]{6})$/.exec(hex.trim())
  if (!m) return 16777215
  return parseInt(m[1], 16)
}

// ===== 图层与工程号（PG-14）=====

export const lineTypes = ['CONTINUOUS', 'DASHED', 'DOT', 'CENTER'] as const
export const mapDirections = ['in', 'out', 'both'] as const
export const levelTypes = ['level', 'sublevel', 'bench'] as const
export const resetScopes = ['mine', 'year', 'level'] as const

const lineTypeLabels: Record<string, string> = {
  CONTINUOUS: '实线',
  DASHED: '虚线',
  DOT: '点线',
  CENTER: '中心线',
}

const mapDirectionLabels: Record<string, string> = {
  in: '仅导入',
  out: '仅导出',
  both: '双向',
}

const levelTypeLabels: Record<string, string> = {
  level: '中段',
  sublevel: '分段',
  bench: '台阶',
}

const resetScopeLabels: Record<string, string> = {
  mine: '不重置',
  year: '按年重置',
  level: '按中段重置',
}

export function lineTypeLabel(v: string): string {
  return lineTypeLabels[v] ?? v
}

export function mapDirectionLabel(v: string): string {
  return mapDirectionLabels[v] ?? v
}

export function levelTypeLabel(v: string): string {
  return levelTypeLabels[v] ?? v
}

export function resetScopeLabel(v: string): string {
  return resetScopeLabels[v] ?? v
}

/**
 * 图层代号合法性（与后端 layerCodePattern 同一规则）。
 *
 * 为什么卡 ASCII：图层名要写进 DXF 的 LAYER 表，CAD 端遇到非 ASCII 会按当前
 * 代码页解释，图纸在别人机器上就变成一堆问号——中文名有专门字段存。
 */
export function layerCodeIssue(code: string): string | undefined {
  const c = code.trim()
  if (!c) return '图层代号必填'
  if (!/^[A-Za-z0-9_\-$]+$/.test(c)) return '图层代号只能用字母、数字与 _ - $（中文请填到「图层名称」）'
  if (c.length > 64) return '图层代号不能超过 64 个字符'
  return undefined
}

/** 线宽合法区间（DXF 以 1/100 mm 存，0~211）。 */
export function lineWeightIssue(v: number): string | undefined {
  if (!Number.isFinite(v)) return '线宽必须是数字'
  if (!Number.isInteger(v)) return '线宽必须是整数（单位 1/100 mm）'
  if (v < 0 || v > 211) return '线宽应在 0~211 之间（DXF 1/100 mm）'
  return undefined
}

/**
 * 编号模板校验（对应后端 30607）。
 *
 * 模板必须含 {seq}：没有流水位，同类型编号会全部撞车，而唯一索引只约束
 * (矿山, 规则类型)，挡不住业务表重号——所以这在前端就要拦住，别等报错。
 */
export function codeTemplateIssue(tpl: string): string | undefined {
  const t = tpl.trim()
  if (!t) return '编号模板不能为空'
  if (!t.includes('{seq}')) return '模板必须包含 {seq} 流水号占位符'
  const known = new Set(['level', 'year', 'type', 'seq', 'mine'])
  for (const m of t.matchAll(/\{([^}]*)\}/g)) {
    if (!known.has(m[1])) return `未知变量 {${m[1]}}，可用：{level} {year} {type} {seq} {mine}`
  }
  return undefined
}

/**
 * 按模板渲染一个示例编号（前端预览用，规则与后端 calc.RenderCode 一致）。
 *
 * 只做替换不校验宽度补零的边界：seqWidth 由调用方一起传，避免页面里出现两套补零逻辑。
 */
export function previewCode(
  tpl: string,
  seq: number,
  seqWidth: number,
  vars: { level?: string; year?: number; type?: string; mine?: string } = {},
): string {
  const width = Math.max(1, Math.min(8, Math.trunc(seqWidth) || 1))
  const table: Record<string, string> = {
    seq: String(Math.max(0, Math.trunc(seq))).padStart(width, '0'),
    level: vars.level ?? '1400',
    year: String(vars.year ?? new Date().getFullYear()),
    type: vars.type ?? 'KC',
    mine: vars.mine ?? 'M001',
  }
  return tpl.replace(/\{([^}]*)\}/g, (whole, name: string) => table[name] ?? whole)
}
