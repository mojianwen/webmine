/**
 * 圈矿与储量模块（M3 主线1）的纯函数：枚举标签、错误码 → 可执行提示、格式化。
 *
 * 与 lib/geo.ts 同构：标签映射与错误码翻译都是纯逻辑，抽出来能单测，
 * 页面只负责渲染。枚举与后端 reserve/validate.go、model.go 保持一致。
 */

// ===== 枚举（与后端 validate.go 的枚举表一致）=====

export const delineateModes = ['grade', 'lithology', 'combined'] as const
export const segmentStatuses = ['valid', 'superseded', 'obsolete'] as const
export const reserveCategories = ['measured', 'indicated', 'inferred'] as const
export const overwritePolicies = ['supersede', 'reject'] as const
export const thicknessTypes = ['true', 'vertical', 'horizontal'] as const
export const projectionTypes = ['horizontal', 'vertical_long', 'vertical_cross'] as const
export const densityModes = ['sample', 'lith_avg', 'mine_avg', 'manual'] as const
export const zoneDims = ['lithology', 'level', 'hole_type'] as const

export const reasonKinds = [
  'start',
  'end',
  'waste',
  'thickness',
  'lithology',
  'manual',
  'table_out',
] as const

const delineateModeLabels: Record<string, string> = {
  grade: '品位圈定',
  lithology: '岩性圈定',
  combined: '品位+岩性',
  manual: '手工圈定',
}

const segmentStatusLabels: Record<string, string> = {
  valid: '有效',
  superseded: '已被取代',
  obsolete: '已作废',
}

const reserveCategoryLabels: Record<string, string> = {
  measured: '探明',
  indicated: '控制',
  inferred: '推断',
}

const overwritePolicyLabels: Record<string, string> = {
  supersede: '取代旧段（保留历史）',
  reject: '有旧段就拒绝',
}

const thicknessTypeLabels: Record<string, string> = {
  true: '真厚度',
  vertical: '垂直厚度',
  horizontal: '水平厚度',
}

const projectionTypeLabels: Record<string, string> = {
  horizontal: '水平投影',
  vertical_long: '垂直纵投影',
  vertical_cross: '垂直横投影',
}

const densityModeLabels: Record<string, string> = {
  sample: '按样品实测',
  lith_avg: '按岩性平均',
  mine_avg: '按矿山平均',
  manual: '手工指定',
}

const zoneDimLabels: Record<string, string> = {
  lithology: '岩性',
  level: '中段',
  hole_type: '孔型',
}

const reasonKindLabels: Record<string, string> = {
  start: '起点判定',
  end: '终点判定',
  waste: '夹石处理',
  thickness: '厚度校验',
  lithology: '岩性边界',
  manual: '手工调整',
  table_out: '表外矿',
}

export function delineateModeLabel(v: string): string {
  return delineateModeLabels[v] ?? v
}

export function segmentStatusLabel(v: string): string {
  return segmentStatusLabels[v] ?? v
}

export function reserveCategoryLabel(v: string): string {
  return reserveCategoryLabels[v] ?? v
}

export function overwritePolicyLabel(v: string): string {
  return overwritePolicyLabels[v] ?? v
}

export function thicknessTypeLabel(v: string): string {
  return thicknessTypeLabels[v] ?? v
}

export function projectionTypeLabel(v: string): string {
  return projectionTypeLabels[v] ?? v
}

export function densityModeLabel(v: string): string {
  return densityModeLabels[v] ?? v
}

export function zoneDimLabel(v: string): string {
  return zoneDimLabels[v] ?? v
}

export function reasonKindLabel(v: string): string {
  return reasonKindLabels[v] ?? v
}

// ===== 块段枚举（与后端 block_model.go 的常量逐字对齐）=====

export const blockSourceModes = ['manual', 'tin', 'auto_line'] as const
export const blockCalcStatuses = ['pending', 'calculated', 'stale'] as const
export const blockAreaTypes = ['horizontal', 'vertical_long', 'vertical_cross', 'true'] as const
export const blockThicknessSources = ['measured_avg', 'dip_convert', 'manual', 'extrapolated'] as const
export const blockChainTypes = ['block', 'section'] as const

const blockSourceModeLabels: Record<string, string> = {
  manual: '手工划块',
  tin: '三角网块段',
  auto_line: '按勘探线自动',
}

const blockCalcStatusLabels: Record<string, string> = {
  pending: '待计算',
  calculated: '已计算',
  stale: '需重算',
}

const blockAreaTypeLabels: Record<string, string> = {
  horizontal: '水平投影面积',
  vertical_long: '垂直纵投影面积',
  vertical_cross: '垂直横投影面积',
  true: '真面积',
}

const blockThicknessSourceLabels: Record<string, string> = {
  measured_avg: '矿段实测平均',
  dip_convert: '视厚度换算',
  manual: '手工填写',
  extrapolated: '外推借用邻块',
}

const blockChainTypeLabels: Record<string, string> = {
  block: '块段法',
  section: '断面法',
}

/** 体积公式的中文注解：报表里只给「A_h*Tv」等于没解释。 */
const volumeFormulaLabels: Record<string, string> = {
  'A_h*Tv': '水平投影面积 × 垂直厚度',
  'A_v*Th': '垂直纵投影面积 × 水平厚度',
  'A_t*Tm': '真面积 × 真厚度',
  trapezoid: '梯形棱柱',
  frustum: '截锥体',
  wedge: '楔形体',
  cone: '锥体',
  tin: '三角网',
  grid: '方格网',
}

export function blockSourceModeLabel(v: string): string {
  return blockSourceModeLabels[v] ?? v
}

export function blockCalcStatusLabel(v: string): string {
  return blockCalcStatusLabels[v] ?? v
}

export function blockAreaTypeLabel(v: string): string {
  return blockAreaTypeLabels[v] ?? v
}

export function blockThicknessSourceLabel(v: string): string {
  return blockThicknessSourceLabels[v] ?? v
}

export function blockChainTypeLabel(v: string): string {
  return blockChainTypeLabels[v] ?? v
}

export function volumeFormulaLabel(v: string | null | undefined): string {
  if (!v) return '—'
  return volumeFormulaLabels[v] ?? v
}

/**
 * 面积口径与厚度口径是否配套（表 6.2.4 D5 / ck_blockcalc_pairing）。
 *
 * 前端提前判一次，不是不信任后端——而是这对参数一旦配错，体积会错 30%~200%
 * 却完全看不出来（数字都是"正常大小"），必须在提交按钮上就拦住。
 * 规则：水平面积↔垂直厚度；垂直纵/横投影面积↔水平厚度；真面积↔真厚度。
 */
export function pairingIssue(projectionType: string, thicknessType: string): string | null {
  // 真厚度自成一路：面积取真面积、厚度取真厚度，与投影方式无关。
  if (thicknessType === 'true') return null
  if (projectionType === 'horizontal') {
    return thicknessType === 'vertical' ? null : '水平投影面积必须配垂直厚度（Tv = Tm/cosα）'
  }
  if (projectionType === 'vertical_long' || projectionType === 'vertical_cross') {
    return thicknessType === 'horizontal' ? null : '垂直投影面积必须配水平厚度（Th = Tm/sinα）'
  }
  return `投影方式「${projectionType}」不认识，只能是 horizontal / vertical_long / vertical_cross`
}

// ===== 错误码 → 可执行提示（50xxx 段，与后端 errs.go 一致）=====

export interface ReserveErrorHint {
  title: string
  hint: string
}

/**
 * 板块错误码提示。
 *
 * 50009 / 50020 / 50021 / 50023 / 50024 是 M3 新增的五条，
 * 每条都要回答"用户下一步该点哪里"，而不是复述错误。
 */
export function reserveErrorHintOf(code: number): ReserveErrorHint | undefined {
  switch (code) {
    case 50009:
      return {
        title: '计算输入已变更',
        hint: '数据集版本的内容在这次计算期间被改过（manifest 哈希不一致）。请回到数据集版本页重新获取输入凭据，再跑一次圈矿。',
      }
    case 50020:
      return {
        title: '工业指标组合不成立',
        hint: '常见三种：① 边界品位高于最低工业品位；② 最小可采厚度填了 0 或负数；③ 夹石剔除厚度小于最大允许夹石厚度。按提示改完再预演。',
      }
    case 50021:
      return {
        title: '当前指标圈不出矿段',
        hint: '这不是故障：说明所有样品都没达到边界品位，或矿段真厚度不够最小可采。先降低边界品位或最小可采厚度预演一次。',
      }
    case 50023:
      return {
        title: '矿段区间冲突',
        hint: '同一方案、同一钻孔内的有效矿段不能重叠。若是重新圈矿，请把覆盖策略改成「取代旧段」；若是手工改边界，请在矿段列表里先把相邻段缩回。',
      }
    case 50024:
      return {
        title: '几何参数不合理',
        hint: '矿体倾角必须严格介于 0° 与 90° 之间（0° 时水平厚度无穷大、90° 时垂直厚度无穷大）；体重一般 1.0~5.0 t/m³，若填了 2700 那多半是 kg/m³。',
      }
    case 50022:
      return {
        title: '面积与厚度不配套',
        hint: '三种口径必须按「水平面积配垂直厚度、垂直投影面积配水平厚度、真面积配真厚度」配对。配错的体积会差 30%~200%，而数字看上去完全正常——所以系统直接拒算。请按提示改成配套的口径。',
      }
    case 50031:
      return {
        title: '计算口径还不完整',
        hint: '缺的多半是单位方案或换算系数（金属量算不出来）。请到项目设置的「单位方案」里补一行「品位/矿石量/金属量」组合，或检查数据集版本是否已被删除。',
      }
    case 50032:
      return {
        title: '汇总自检未通过',
        hint: '分类别吨位/金属量之和与总量对不上，属于系统内部一致性问题（不是你的数据错）。请把这条 50032 连同计算链编号一起报给实施人员，并先不要引用这次结果。',
      }
    case 50033:
      return {
        title: '缺少储量类别',
        hint: '每个块段都必须有 measured / indicated / inferred 之一（BR-24）。请在划分时选一个批次默认类别，或逐块补上。',
      }
    // ===== 断面法（M3 主线3，50004~50030）=====
    case 50004:
      return {
        title: '断面轮廓未闭合',
        hint: '这个断面里有一条轮廓顶点不足 3 个（构不成多边形），或整批计算时有断面只画了一半。系统整批拒绝、不跳过坏断面——跳过的后果是总量少一块而计算书每行都"正确"。请到断面编辑页把该断面的轮廓补全或重画。',
      }
    case 50007:
      return {
        title: '断面轮廓几何不成立',
        hint: '三种常见原因：① 轮廓自交（节点的连线交叉了）；② 面积为 0（顶点共线，或按 U/V 传反了坐标）；③ 夹石总面积不小于矿体。自交时面积仍会返回一个残值，用它算储量会得到一个"看起来正常"的小值，所以直接拒收。请调整节点顺序后重存。',
      }
    case 50011:
      return {
        title: '断面数不够，无法积分',
        hint: '桩号区间按当前间距只能切出 1 条断面（积分至少需要 2 条），或两条断面的位置线重合了（间距算出来是 0）。请把间距改小、把桩号区间放大，或删掉重复的断面。',
      }
    case 50012:
      return {
        title: '超差必须写差异说明',
        hint: '两法吨位或金属量差异超过阈值（默认 5%）时，必须在同一次提交里写清差异原因（不少于 20 字），系统才允许存档——未解释的超差不允许进报告。请在"差异说明"里写清是块段外扩、断面未封闭还是品位口径差异。',
      }
    case 50025:
      return {
        title: '逐段累计与总集成对不上',
        hint: '这是系统内部一致性问题（不是你的数据错）：Σ 每段体积 ≠ 总集成，或公式统计之和不等于非跳过段数。请把这条 50025 连同计算链编号报给实施人员，先不要引用这次结果。',
      }
    case 50026:
      return {
        title: '人工指定公式缺理由',
        hint: '公式策略从「自动判」改成某一个具体公式时必须写理由（不少于 10 字）。把锥形改成楔形会让那一段储量瞬间大 33%，报告上却只显示"楔形 N 段"——没有理由，审计时无法区分"有沿脉工程证实的面状尖灭"和"手滑点错下拉框"。',
      }
    case 50027:
      return {
        title: '上下两个断面完全不重叠',
        hint: '按棱柱法积分要求上下两个面在平面上有重叠。出现这条多半是把两条相邻但不属于同一矿体的断面配成了一段。请检查断面顺序，或改用断面法逐段积分。',
      }
    case 50028:
      return {
        title: '轮廓顶点无法配对',
        hint: '棱柱法要把上下两个轮廓的顶点一一对应（顶点数相同，或能按等分点重采样）。当前两个轮廓顶点数差异过大且落在无法配对的位置。请把两个断面的轮廓节点对齐，或允许服务端重采样。',
      }
    case 50029:
      return {
        title: '体积与实体模型交叉校验超差',
        hint: '用 PostGIS 的 ST_Volume 复核同一块几何时结果对不上（容差 0.1%）。这是系统内部一致性问题，请连同计算链编号报给实施人员，先不要引用这次结果。',
      }
    case 50030:
      return {
        title: '两法口径不一致',
        hint: '数据集版本、工业指标方案、单位换算系数、体重方式与数值四者必须完全一致，否则差异率没有意义（比的是口径不是方法）。响应 detail 里的 mismatchedFields 会逐项列出是哪一条不同——按它把两侧统一后重新对比。',
      }
    case 50005:
      return {
        title: '外推距离超上限',
        hint: '外推距离不得超过「工程间距 × 允许倍数」（默认 2 倍，参数 reserve.extrapMaxRatio）。请改小距离，或在依据里写明超限理由后再提交。',
      }
    case 10005:
      return {
        title: '状态已变化',
        hint: '这条成果在你打开之后被别人处理过（提交/审批/发布），或当前状态不允许这一步。页面会自动刷新到最新状态，确认后再操作——不要重复点击。',
      }
    case 50010:
      return {
        title: '没有储量审批权限',
        hint: '储量成果必须由总工程师（R-CHIEF）审批，单级审批不设多人会签。请把成果转交给有审批权限的人；本次操作没有改变任何状态。',
      }
    default:
      return undefined
  }
}

// ===== 格式化与派生量 =====

/** 深度显示：统一 2 位小数 + 单位（报告与列表口径一致）。 */
export function formatDepth(v: number): string {
  if (!Number.isFinite(v)) return '—'
  return `${v.toFixed(2)} m`
}

/** 拆分点默认值：段中点（保留 2 位，避免 1.0999999 这种数）。 */
export function midDepth(from: number, to: number): number {
  if (!Number.isFinite(from) || !Number.isFinite(to)) return 0
  return Number(((from + to) / 2).toFixed(2))
}

/** 区间显示：[0.00, 4.40]。 */
export function formatRange(from: number, to: number): string {
  return `[${from.toFixed(2)}, ${to.toFixed(2)}]`
}

/** 品位显示：按有效位数，不做科学计数法。 */
export function formatGrade(v: number | null | undefined, digits = 4): string {
  if (v === null || v === undefined || !Number.isFinite(v)) return '—'
  return v.toFixed(digits)
}

/** 段内夹石占比（0~1）：判断这段"含夹石多不多"。 */
export function wasteRatio(wasteLength: number, segLength: number): number {
  if (!Number.isFinite(wasteLength) || !Number.isFinite(segLength) || segLength <= 0) return 0
  return Math.max(0, Math.min(1, wasteLength / segLength))
}

/** 是否薄而富（米百分值救回的段）：报告里要单独标。 */
export function isThinRich(seg: { segLength: number; grades?: Record<string, number> }, minThickness: number): boolean {
  return seg.segLength > 0 && seg.segLength < minThickness
}

/** 特高品位处理过的样品不得计入段平均品位——列表上要能一眼看出来。 */
export function isBelowCutoffLabel(v: boolean): string {
  return v ? '表外矿' : '表内矿'
}

/**
 * 汇总入参归一：允许 null / 非数组。
 *
 * 页脚汇总在模板里随渲染求值，一旦拿到 null 就抛
 * `Cannot read properties of null (reading 'filter')`，整页白屏——
 * 而"列表为空"本来是最常见的状态。护栏放在这里，页面不用逐个 `?? []`。
 */
function asList<T>(items: T[] | null | undefined): T[] {
  return Array.isArray(items) ? items : []
}

/** 千米长度汇总（矿段表页脚用）。 */
export function totalLengthOf(items: { segLength: number }[] | null | undefined): number {
  return asList(items).reduce((s, it) => s + (Number.isFinite(it.segLength) ? it.segLength : 0), 0)
}

/** 长度加权平均品位（列表页脚用）：禁止算术平均。 */
export function weightedGradeOf(
  items: { segLength: number; grades?: Record<string, number> }[] | null | undefined,
  element: string,
): number {
  let num = 0
  let den = 0
  for (const it of asList(items)) {
    const g = it.grades?.[element]
    if (g === undefined || !Number.isFinite(g) || !Number.isFinite(it.segLength)) continue
    num += g * it.segLength
    den += it.segLength
  }
  return den > 0 ? num / den : 0
}

/** 手工段占比：审核要看"这份储量里多少是人工改过的"。 */
export function manualCountOf(items: { isManual: boolean }[] | null | undefined): number {
  return asList(items).filter((it) => it.isManual).length
}

// ===== 块段的派生量与格式化（PG-43/44/45 共用）=====

/** 块段面积合计（页脚用）：只累计有值的行，空面积不当作 0 参与"覆盖率"判断。 */
export function blockAreaSumOf(items: { areaHorizontal: number | null }[] | null | undefined): number {
  let sum = 0
  for (const it of asList(items)) {
    if (Number.isFinite(it.areaHorizontal)) sum += it.areaHorizontal as number
  }
  return sum
}

/** 待计算块段条数：划分完但没算的，计算页要能一眼数出来。 */
export function pendingBlockCountOf(items: { calcStatus: string }[] | null | undefined): number {
  return asList(items).filter((it) => it.calcStatus === 'pending').length
}

/** 面积显示：m² 用两位小数，上万时加千分位（块段面积动辄几十万）。 */
export function formatArea(v: number | null | undefined): string {
  if (v === null || v === undefined || !Number.isFinite(v)) return '—'
  return `${v.toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 })} m²`
}

/** 吨位显示：矿石量按 t，上万吨时保留 0 位小数（吨位精度到 0.01 t 没有工程意义）。 */
export function formatTonnage(v: number | null | undefined): string {
  if (v === null || v === undefined || !Number.isFinite(v)) return '—'
  const digits = Math.abs(v) >= 10000 ? 0 : 2
  return `${v.toLocaleString('zh-CN', { minimumFractionDigits: digits, maximumFractionDigits: digits })} t`
}

/** 体积显示：m³。 */
export function formatVolume(v: number | null | undefined): string {
  if (v === null || v === undefined || !Number.isFinite(v)) return '—'
  return `${v.toLocaleString('zh-CN', { maximumFractionDigits: 2 })} m³`
}

/** 金属量显示：单位由项目单位方案决定，界面不擅自加单位后缀。 */
export function formatMetal(v: number | null | undefined): string {
  if (v === null || v === undefined || !Number.isFinite(v)) return '—'
  return v.toLocaleString('zh-CN', { maximumFractionDigits: 3 })
}

/** 覆盖校验结论（EX-30）：一句话说清差多少、要不要补块。 */
export function coverageText(c: {
  sumArea: number
  targetArea: number
  diffRate: number
  tolerance: number
  passed: boolean
} | null | undefined): string {
  if (!c) return '未做覆盖校验（没填目标面积）'
  const pct = (c.diffRate * 100).toFixed(2)
  const tol = (c.tolerance * 100).toFixed(1)
  return c.passed
    ? `覆盖通过：块段合计 ${c.sumArea.toFixed(2)} m²，与目标 ${c.targetArea.toFixed(2)} m² 相差 ${pct}%（容差 ${tol}%）`
    : `覆盖不足：块段合计 ${c.sumArea.toFixed(2)} m²，与目标 ${c.targetArea.toFixed(2)} m² 相差 ${pct}%，超过 ${tol}% 容差，请补块或调整边界`
}

/**
 * 解析「每行一个点」的坐标文本（PG-43 粘贴框）。
 *
 * 现场拿到的坐标几乎都是从 Excel 或 CAD 里整列复制出来的，不是一个个点。
 * 支持 `东,北`、`东 北`、`东 北 高程`（高程忽略）、全角逗号、制表符、分号。
 * 与后端 ParseCoordText 同一口径：这里先解析是为了立刻给出"第 3 行第 2 列不是数字"
 * 这种定位到行的提示，而不是等提交后拿到一句泛泛的参数错误。
 */
export function parseCoordText(text: string): { points: [number, number][]; error?: string } {
  const points: [number, number][] = []
  const lines = (text ?? '').split('\n')
  for (let i = 0; i < lines.length; i++) {
    const raw = lines[i].replace(/\t/g, ' ').trim()
    if (!raw) continue
    const fields = raw.split(/[,，;；\s]+/).filter((f) => f !== '')
    if (fields.length < 2) {
      return { points, error: `第 ${i + 1} 行只有 ${fields.length} 列，至少需要「东坐标,北坐标」` }
    }
    const e = Number(fields[0])
    const n = Number(fields[1])
    if (!Number.isFinite(e)) return { points, error: `第 ${i + 1} 行的东坐标「${fields[0]}」不是数字` }
    if (!Number.isFinite(n)) return { points, error: `第 ${i + 1} 行的北坐标「${fields[1]}」不是数字` }
    points.push([e, n])
  }
  if (points.length < 3) {
    return { points, error: `坐标点不足 3 个（当前 ${points.length} 个），构不成一个块段边界` }
  }
  return { points }
}

/** 圈矿前的口径自检：一眼看出指标是否自相矛盾（前端提前拦，省一次往返）。 */
export function cutoffSchemeIssues(v: {
  cutoffGrade: number
  industrialGrade?: number | null
  minMinableThickness: number
  wastePartingThickness: number
  maxInternalWasteThickness: number
  oreDip: number
  densityValue?: number | null
}): string[] {
  const out: string[] = []
  if (v.cutoffGrade < 0) out.push('边界品位不能为负')
  if (v.industrialGrade && v.industrialGrade > 0 && v.industrialGrade < v.cutoffGrade) {
    out.push('最低工业品位不能低于边界品位')
  }
  if (!(v.minMinableThickness > 0)) out.push('最小可采厚度必须大于 0')
  if (v.maxInternalWasteThickness < 0) out.push('夹石最大并入厚度不能为负')
  if (v.wastePartingThickness > 0 && v.wastePartingThickness < v.maxInternalWasteThickness) {
    out.push('夹石剔除厚度不能小于最大允许夹石厚度（两者含义不能颠倒）')
  }
  if (!(v.oreDip > 0 && v.oreDip < 90)) out.push('矿体倾角必须严格介于 0° 与 90° 之间')
  if (v.densityValue !== null && v.densityValue !== undefined) {
    if (v.densityValue < 1 || v.densityValue > 5) out.push('体重应在 1.0~5.0 t/m³（填 2700 多半是 kg/m³）')
  }
  return out
}

// ===== 断面法的枚举、标签与派生量（PG-46~49 共用）=====

export const sectionDirectionModes = ['explore_line', 'azimuth', 'manual'] as const
/** 与 ck_seccalc_policy 逐字对齐：auto + 五分支。 */
export const sectionFormulaPolicies = ['auto', 'trapezoid', 'frustum', 'wedge', 'cone', 'subdivided'] as const
export const sectionPolygonKinds = ['ore', 'waste', 'hole'] as const
export const taperTypes = ['to_point', 'to_line'] as const
export const taperBasisTypes = ['hole_boundary', 'fault', 'lithology', 'level', 'manual'] as const
export const extrapTypes = ['scale_area', 'distance', 'azimuth_dip'] as const
export const gradePolicies = ['section_avg', 'block_avg', 'hole_weighted'] as const

const sectionDirectionLabels: Record<string, string> = {
  explore_line: '沿勘探线',
  azimuth: '按方位等间距',
  manual: '手工布设',
}

const sectionFormulaLabels: Record<string, string> = {
  auto: '自动判（面积比 1.4 / 夹角 5°）',
  trapezoid: '梯形（平均断面）',
  frustum: '截锥（棱台）',
  wedge: '楔形（尖灭于线）',
  cone: '锥形（尖灭于点）',
  subdivided: '分段梯形（两断面不平行）',
  // 无矿段（两端面积都为 0）：体积 0，但保留明细行，便于逐段对账
  skipped: '跳过（无矿段，体积 0）',
}

const sectionPolygonKindLabels: Record<string, string> = {
  ore: '矿体',
  waste: '夹石（扣减）',
  outline: '辅助轮廓',
  hole: '空洞（不参与面积）',
}

const taperTypeLabels: Record<string, string> = {
  to_point: '尖灭到点',
  to_line: '尖灭到线',
}

const taperBasisLabels: Record<string, string> = {
  hole_boundary: '工程控制边界',
  fault: '断层',
  lithology: '岩性界线',
  level: '中段',
  manual: '手工指定',
}

const extrapTypeLabels: Record<string, string> = {
  scale_area: '按面积缩放',
  distance: '按距离外推',
  azimuth_dip: '按方位倾角扩展',
}

const gradePolicyLabels: Record<string, string> = {
  section_avg: '断面加权',
  block_avg: '块段平均',
  hole_weighted: '钻孔长度加权',
}

export function sectionDirectionLabel(v: string): string {
  return sectionDirectionLabels[v] ?? v
}

export function sectionFormulaLabel(v: string | null | undefined): string {
  if (!v) return '—'
  return sectionFormulaLabels[v] ?? v
}

export function sectionPolygonKindLabel(v: string): string {
  return sectionPolygonKindLabels[v] ?? v
}

export function taperTypeLabel(v: string): string {
  return taperTypeLabels[v] ?? v
}

export function taperBasisLabel(v: string): string {
  return taperBasisLabels[v] ?? v
}

export function extrapTypeLabel(v: string): string {
  return extrapTypeLabels[v] ?? v
}

export function gradePolicyLabel(v: string): string {
  return gradePolicyLabels[v] ?? v
}

/**
 * 公式使用统计的兜底文案（后端已给 formulaUsageText，这里只在前端自算时用）。
 *
 * 报告页脚必须写清"这批储量是用哪几种公式算出来的"：只给"auto"等于什么都没说。
 */
export function formulaUsageSummary(usage: Record<string, number> | null | undefined): string {
  const entries = Object.entries(usage ?? {}).filter(([, n]) => Number(n) > 0)
  if (!entries.length) return '无线段参与统计'
  return entries
    .map(([f, n]) => `${sectionFormulaLabel(f)} ${n} 段`)
    .join('、')
}

/**
 * 差异率显示：带符号、两位小数、百分比。
 *
 * 分母固定为断面法且保留符号（ALG-14），所以"+"就是块段法比断面法大。
 * 不用 3 位小数：报告里 0.0318 和 3.18% 混用极易被读成两个数。
 */
export function formatRate(v: number | null | undefined): string {
  if (v === null || v === undefined || !Number.isFinite(v)) return '—'
  const pct = v * 100
  const sign = pct > 0 ? '+' : ''
  return `${sign}${pct.toFixed(2)}%`
}

/** 差异是否超阈值（用于决定红色/中性）。 */
export function rateOverTolerance(rate: number | null | undefined, tolerance: number): boolean {
  if (rate === null || rate === undefined || !Number.isFinite(rate)) return false
  return Math.abs(rate) > tolerance
}

/**
 * 差异说明是否还差东西（PG-49 提交前自检）。
 *
 * 前端先判一次不是不信任后端：50012 返回时用户已经填了一遍说明，
 * 结果只因少几个字被整单打回、表单状态还丢了，体验很差。
 * 后端仍然硬拦（那条是 CHECK 约束，绕不过去）。
 */
export function compareNoteIssue(
  tonnageDiffRate: number | null | undefined,
  tolerance: number,
  note: string,
): string | null {
  const needNote = rateOverTolerance(tonnageDiffRate, tolerance)
  const len = (note ?? '').trim().length
  if (!needNote) return null
  if (len === 0) return '差异超过阈值，必须填写差异说明（不少于 20 字）'
  if (len < 20) return `差异说明只有 ${len} 字，至少要 20 字才说得清原因`
  return null
}

/** 系列卡片的闭合情况文案：闭合条数直接决定这条系列能不能算。 */
export function sectionClosedText(s: {
  sectionCount: number
  closedCount?: number
  areaTotal?: number
} | null | undefined): string {
  if (!s) return '—'
  const total = Number.isFinite(s.sectionCount) ? s.sectionCount : 0
  const closed = Number.isFinite(s.closedCount) ? (s.closedCount as number) : 0
  const area = Number.isFinite(s.areaTotal) ? formatArea(s.areaTotal as number) : '—'
  if (closed >= total && total > 0) return `${total} 条断面全部已画，净面积合计 ${area}`
  return `已画 ${closed}/${total} 条，净面积合计 ${area}（未画的断面按无矿处理，会形成尖灭）`
}

/**
 * 解析「每行一个点」的断面轮廓文本（PG-47 粘贴框）。
 *
 * 断面轮廓是局部坐标（U 水平距基线、V 高程），现场多从 CAD 剖面图或 Excel 抄出来，
 * 所以支持 `U,V`、`U V`、`U V Z`（Z 忽略）、全角逗号、制表符、分号。
 * 与后端 PolygonWKT 同口径：首尾自动闭合，不做"必须手写闭合点"的要求。
 */
export function parsePolygonText(text: string): { points: [number, number][]; error?: string } {
  const points: [number, number][] = []
  const lines = (text ?? '').split('\n')
  for (let i = 0; i < lines.length; i++) {
    const raw = lines[i].replace(/\t/g, ' ').trim()
    if (!raw) continue
    const fields = raw.split(/[,，;；\s]+/).filter((f) => f !== '')
    if (fields.length < 2) {
      return { points, error: `第 ${i + 1} 行只有 ${fields.length} 列，至少需要「水平距基线,高程」` }
    }
    const u = Number(fields[0])
    const v = Number(fields[1])
    if (!Number.isFinite(u)) return { points, error: `第 ${i + 1} 行的 U 坐标「${fields[0]}」不是数字` }
    if (!Number.isFinite(v)) return { points, error: `第 ${i + 1} 行的 V 坐标「${fields[1]}」不是数字` }
    const last = points[points.length - 1]
    if (last && Math.abs(last[0] - u) <= 1e-9 && Math.abs(last[1] - v) <= 1e-9) continue
    points.push([u, v])
  }
  if (points.length >= 2) {
    const first = points[0]
    const last = points[points.length - 1]
    if (Math.abs(first[0] - last[0]) <= 1e-9 && Math.abs(first[1] - last[1]) <= 1e-9) points.pop()
  }
  if (points.length < 3) {
    return { points, error: `不同顶点只有 ${points.length} 个，构不成闭合多边形（至少 3 个）` }
  }
  return { points }
}

/**
 * 断面局部坐标下的鞋带面积（|A|）。
 *
 * 后端会用 ST_Area 复核并要求两者相差 ≤ 0.0001 m²（ALG-11 约束 C1），
 * 前端先算一遍是为了在粘贴后立刻显示"这个轮廓 66.00 m²"——
 * 用户一眼能看出是不是把 U/V 传反了或漏了一个点，而不是等提交后被拒。
 */
export function polygonAreaUV(points: [number, number][] | null | undefined): number {
  const pts = asList(points)
  if (pts.length < 3) return 0
  let sum = 0
  for (let i = 0; i < pts.length; i++) {
    const a = pts[i]
    const b = pts[(i + 1) % pts.length]
    sum += a[0] * b[1] - b[0] * a[1]
  }
  return Math.abs(sum) / 2
}

/** 净面积 = 矿体 − 夹石（断面法真正用的面积）。夹石超矿体时返回负数，页面要拦。 */
export function netAreaOf(
  polygons: { kind: string; area: number }[] | null | undefined,
): { ore: number; waste: number; net: number } {
  let ore = 0
  let waste = 0
  for (const p of asList(polygons)) {
    if (p.kind === 'ore') ore += p.area
    else if (p.kind === 'waste') waste += p.area
  }
  return { ore, waste, net: ore - waste }
}

/**
 * 按桩号区间与间距估算断面条数（与后端 sectionCountOf 逐字同口径）。
 *
 * 那个 1e-9 容差不是随手写的：start=0、end=1500、spacing=50 时
 * (1500/50) 在双精度下是 30.000000000000004，不加容差会多切一条，
 * 最后一条落在 1500.0000000000002 上——肉眼看不出来，但对账时对不上。
 * 前端也用它，是为了在用户填参数时就显示"将切出 31 条"。
 */
export function sectionCountOf(start: number, end: number, spacing: number): number {
  if (!(spacing > 0) || !(end > start)) return 0
  const k = (end - start) / spacing
  return Math.floor(k + 1e-9) + 1
}

/**
 * 从 WKT 多边形里取出 [U, V] 顶点（PG-47 回显已保存的轮廓）。
 *
 * 只处理 "POLYGON((x y z, x y z, ...))"（PostGIS 回的是 PolygonZ，每个点三个分量）。
 * 高程分量丢弃：断面轮廓就是二维的，z 一律 0，带着它反而会在重存时被当成 U/V。
 * 解析失败时返回空数组而不是抛错——轮廓显示不出来是"少一条线"，
 * 让整页白屏就变成了"什么也做不了"。
 */
export function parsePolygonWKT(wkt: string | null | undefined): [number, number][] {
  const text = wkt ?? ''
  const start = text.indexOf('((')
  const end = text.lastIndexOf('))')
  if (start < 0 || end <= start) return []
  const body = text.slice(start + 2, end)
  const out: [number, number][] = []
  for (const chunk of body.split(',')) {
    const nums = chunk.trim().split(/\s+/).map(Number)
    if (nums.length < 2 || !Number.isFinite(nums[0]) || !Number.isFinite(nums[1])) continue
    const last = out[out.length - 1]
    if (last && Math.abs(last[0] - nums[0]) <= 1e-9 && Math.abs(last[1] - nums[1]) <= 1e-9) continue
    out.push([nums[0], nums[1]])
  }
  // 去掉闭合点（首尾相同），编辑框里不需要它
  if (out.length >= 2) {
    const first = out[0]
    const last = out[out.length - 1]
    if (Math.abs(first[0] - last[0]) <= 1e-9 && Math.abs(first[1] - last[1]) <= 1e-9) out.pop()
  }
  return out
}

// ===== 储量成果版本（M3 主线4，PG-45） =====

export const versionStatuses = ['draft', 'submitted', 'approved', 'published', 'obsolete'] as const
export const calcMethods = ['block', 'section', 'both'] as const

const versionStatusLabels: Record<string, string> = {
  draft: '草稿',
  submitted: '待审批',
  approved: '已审批',
  published: '已发布',
  obsolete: '已作废',
}

const calcMethodLabels: Record<string, string> = {
  block: '块段法',
  section: '断面法',
  both: '两法',
}

export function versionStatusLabel(status: string): string {
  return versionStatusLabels[status] ?? status
}

export function calcMethodLabel(method: string): string {
  return calcMethodLabels[method] ?? method
}

/**
 * 状态对应的徽章样式（Badge 的 variant）。
 *
 * 与储量类别刻意用不同的形状（类别实心 default、状态带底色描边，UI-19）：
 * 两者在 PG-45 同屏出现，颜色也接近，只靠颜色区分会看错。
 */
export function versionStatusVariant(
  status: string,
): 'secondary' | 'warning' | 'success' | 'destructive' {
  switch (status) {
    case 'draft':
      return 'secondary'
    case 'submitted':
      return 'warning'
    case 'approved':
    case 'published':
      return 'success'
    case 'obsolete':
      return 'destructive'
    default:
      return 'secondary'
  }
}

/**
 * 下一步该做什么（一句话）。
 *
 * 不写成"能不能点"的布尔判断——那是后端的 canSubmit/canApprove/canPublish 说了算；
 * 这里的任务是告诉人"现在卡在哪、下一步找谁"。
 */
export function versionNextStepText(status: string): string {
  switch (status) {
    case 'draft':
      return '草稿状态可反复重算覆盖；确认无误后提交审批'
    case 'submitted':
      return '等待总工程师（R-CHIEF）审批；驳回会退回草稿并附意见'
    case 'approved':
      return '已通过审批，可发布；发布后转为只读'
    case 'published':
      return '已发布并只读，导出不带水印；如需调整请新建成果版本'
    case 'obsolete':
      return '已作废，只能查阅，不可导出'
    default:
      return ''
  }
}

/** 两法差异提示：只提示"要不要看对比"，不在这里重算差异率。 */
export function versionTwoMethodHint(blockTonnage?: number | null, sectionTonnage?: number | null): string {
  if (!blockTonnage || !sectionTonnage) return ''
  const rate = (blockTonnage - sectionTonnage) / sectionTonnage
  const pct = (rate * 100).toFixed(2)
  if (Math.abs(rate) <= 0.05) return `两法吨位差异 ${pct}%，在 5% 容差内`
  return `两法吨位差异 ${pct}%，超过 5%——差异说明必须已填（在 PG-49 两法对比页）`
}
