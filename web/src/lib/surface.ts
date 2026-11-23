/**
 * 表面模型（M4）展示用纯函数：数值格式化 + 分层表达式预检 + 常量表。
 *
 * 不依赖 Vue / 网络 / 定时器，便于单测。
 *
 * 为什么这里要有一个 DSL 解析器（后端 pkg/calc 已有一份）：
 *   PG-54 让用户手写/生成分层表达式，若每次输入都调后端校验，一是要等网络，
 *   二是"打到一半"必然报错，体验极差。这里做**本地预检**，只回答"看起来能不能展开"，
 *   真正的权威判定仍在后端（受理阶段 60003/60008）。两处不一致时以后端为准，
 *   界面文案也这么写——绝不能宣称"本地过了就一定能算"。
 */

// ===== 数值格式化 =====

/** 后端量值一律字符串传输（保留 6 位小数），这里安全转数字；非法值给 null。 */
export function numOf(raw: string | number | null | undefined): number | null {
  if (typeof raw === 'number') return Number.isFinite(raw) ? raw : null
  if (typeof raw !== 'string' || raw.trim() === '') return null
  const n = Number(raw)
  return Number.isFinite(n) ? n : null
}

/** 保留 n 位小数并加千分位；空值给「—」而不是 0（0 与"没有值"含义不同）。 */
export function fmtDecimal(raw: string | number | null | undefined, digits = 3): string {
  const n = numOf(raw)
  if (n === null) return '—'
  return n.toLocaleString('zh-CN', { minimumFractionDigits: digits, maximumFractionDigits: digits })
}

/**
 * 方量格式化：**单位恒为 m³**，只加千分位、按量级调小数位。
 *
 * ≥1 万的量值动辄一长串数字，看表格要数零，所以大值保留 2 位、小值保留 3 位，
 * 千分位负责"数零"这件事。这里**不做万进位**：一列数字里混排「245.00 万」与
 * 「356.500」两种量级，读者得先换算再比大小，得不偿失。
 *
 * 曾经有过一个配套的 `volumeUnit()`，它返回值 ≥1 万时给「万 m³」，与本函数
 * （不换算）叠加就成了「2,450,000.00 万 m³」——差 1 万倍。函数无人调用、单测却
 * 把这个错误当正确锁住了，故直接删除，避免以后有人把两者拼起来用。
 *
 * 注意这里只做**显示**转换，回写/导出仍用后端原始字符串。
 */
export function fmtVolume(raw: string | number | null | undefined): string {
  const n = numOf(raw)
  if (n === null) return '—'
  const abs = Math.abs(n)
  if (abs >= 10000) {
    return n.toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 })
  }
  return n.toLocaleString('zh-CN', { minimumFractionDigits: 3, maximumFractionDigits: 3 })
}

/** 面积：≥1 万 m² 换「万 m²」。 */
export function fmtArea(m2: number | null | undefined): string {
  if (typeof m2 !== 'number' || !Number.isFinite(m2) || m2 <= 0) return '—'
  return m2 >= 10000 ? `${(m2 / 10000).toFixed(2)} 万 m²` : `${m2.toFixed(0)} m²`
}

/** 百分比：后端 balanceErrorPct 是数字（0.0674 表示 0.0674%），保留 4 位。 */
export function fmtPct(v: number | null | undefined): string {
  if (typeof v !== 'number' || !Number.isFinite(v)) return '—'
  return `${v.toFixed(4)}%`
}

// ===== 分层表达式（ALG-16）=====

/** 聚合字段白名单（与后端 ParseLayerDSL 一致） */
export const LAYER_FIELDS = ['net_volume', 'clip_volume', 'fill_volume', 'volume'] as const
export type LayerField = (typeof LAYER_FIELDS)[number]

export const LAYER_FIELD_LABEL: Record<LayerField, string> = {
  net_volume: '净方量（挖 − 填）',
  clip_volume: '挖方量',
  fill_volume: '填方量',
  volume: '总方量',
}

/** 表达式长度上限，跟着落库列 varchar(255) 走 */
export const MAX_LAYER_DSL_LENGTH = 255
/** 层数上限（ALG-16 C2） */
export const MAX_LAYER_COUNT = 200

export interface LayerSegment {
  from: number
  step: number
  to: number
}

export interface LayerSpecLocal {
  /** 升序层界，n 个界 = n-1 层 */
  levels: number[]
  field: LayerField
}

export interface LayerDslCheck {
  spec?: LayerSpecLocal
  /** 人能看懂的一句话；有值就表示预检没过 */
  error?: string
}

function round6(v: number): number {
  return Math.round(v * 1e6) / 1e6
}

/**
 * 本地预检分层表达式。
 *
 * 语义与后端对齐：步距 > 0、终点 > 起点、各段不重叠、层数 ≤ 200、长度 ≤ 255、
 * sum 最多一次且必须在所有层界之后、字段必须在白名单内。
 * 与后端的差异只有"错误措辞与位置"——后端能报第几行第几列，这里只给一句话。
 */
export function checkLayerDsl(input: string): LayerDslCheck {
  const raw = input.trim()
  if (!raw) return { error: '分层表达式为空：至少要写一段「起点 步距 终点」' }
  if (raw.length > MAX_LAYER_DSL_LENGTH) {
    return { error: `表达式过长（${raw.length} 字符，上限 ${MAX_LAYER_DSL_LENGTH}）` }
  }

  // # 到行尾为注释；; 分隔语句
  const noComment = raw.replace(/#[^\n]*/g, ' ')
  const stmts = noComment
    .split(';')
    .map((s) => s.trim())
    .filter(Boolean)

  let field: LayerField = 'net_volume'
  const segs: LayerSegment[] = []
  let sumSeen = false

  for (const stmt of stmts) {
    const sum = /^sum\s*\(\s*([A-Za-z_]+)\s*\)(\s+as\s+[A-Za-z_]\w*)?$/i.exec(stmt)
    if (sum) {
      if (sumSeen) return { error: 'sum 只能出现一次（一次表达式 = 一套层界 + 一种聚合）' }
      const f = sum[1].toLowerCase() as LayerField
      if (!LAYER_FIELDS.includes(f)) {
        return { error: `未知聚合字段「${sum[1]}」，可选 ${LAYER_FIELDS.join(' / ')}` }
      }
      field = f
      sumSeen = true
      continue
    }
    if (sumSeen) return { error: 'sum(...) 必须放在所有层界之后' }

    // 允许 "layer 1100 20 1200" 前缀
    const body = stmt.replace(/^layer\s+/i, '')
    const tokens = body.split(/\s+/).filter(Boolean)
    if (tokens.length === 0) continue
    // 后端允许连续写多段（1100 20 1200 1300 30 1600），按三个数字一组切
    if (tokens.length % 3 !== 0) {
      return { error: `层界要按「起点 步距 终点」三个数字成组，当前是「${stmt}」` }
    }
    for (let i = 0; i < tokens.length; i += 3) {
      const from = Number(tokens[i])
      const step = Number(tokens[i + 1])
      const to = Number(tokens[i + 2])
      if (![from, step, to].every((v) => Number.isFinite(v))) {
        return { error: `层界必须是数字，当前是「${tokens.slice(i, i + 3).join(' ')}」` }
      }
      if (step <= 0) return { error: `步距必须大于 0（当前 ${step}）` }
      if (to <= from) return { error: `终点必须大于起点（当前 ${from} → ${to}）` }
      segs.push({ from, step, to })
    }
  }

  if (segs.length === 0) return { error: '表达式里没有任何层界' }

  const sorted = [...segs].sort((a, b) => a.from - b.from)
  for (let i = 1; i < sorted.length; i++) {
    if (sorted[i].from < sorted[i - 1].to - 1e-9) {
      return {
        error: `第 ${i + 1} 段 [${sorted[i].from}, ${sorted[i].to}] 与前一区间 [${sorted[i - 1].from}, ${sorted[i - 1].to}] 重叠`,
      }
    }
  }

  const levels: number[] = []
  for (const sg of sorted) {
    let cur = sg.from
    levels.push(cur)
    while (cur + sg.step <= sg.to + 1e-9) {
      cur = round6(cur + sg.step)
      levels.push(cur)
      if (levels.length > MAX_LAYER_COUNT + 1) {
        return { error: `层界超过上限 ${MAX_LAYER_COUNT} 层（请加大步距）` }
      }
    }
    // 不能整除时补终点，最后一层因此可能短于步距（ALG-16 语义）
    if (Math.abs(levels[levels.length - 1] - sg.to) > 1e-9) levels.push(sg.to)
  }

  const uniq = Array.from(new Set(levels.map(round6))).sort((a, b) => a - b)
  if (uniq.length < 2) return { error: '展开后不足一层' }
  if (uniq.length - 1 > MAX_LAYER_COUNT) {
    return { error: `展开后有 ${uniq.length - 1} 层，超过上限 ${MAX_LAYER_COUNT}` }
  }
  return { spec: { levels: uniq, field } }
}

/** 数字转文本：去掉多余的 .0，保留最多 3 位小数（层界落库是 numeric(12,3)）。 */
export function trimNum(v: number): string {
  if (!Number.isFinite(v)) return '0'
  const fixed = (Math.round(v * 1000) / 1000).toFixed(3)
  return fixed.replace(/\.?0+$/, '')
}

/** 由一段「起点 步距 终点」拼出完整表达式（含聚合字段）。 */
export function buildLayerDsl(seg: LayerSegment, field: LayerField = 'net_volume'): string {
  return `${trimNum(seg.from)} ${trimNum(seg.step)} ${trimNum(seg.to)} ; sum(${field})`
}

/**
 * 按地形高程范围推荐分层参数。
 *
 * 推荐步距取"跨度 / 10 后向上取整到 5 m 的倍数"，下限 5 m：
 * 几十米高差用 1 m 会切出上百层（上限 200），而 50 m 一层在矿山又太粗。
 */
export function suggestLayerSegment(
  zMin: number | null | undefined,
  zMax: number | null | undefined,
): LayerSegment | null {
  if (typeof zMin !== 'number' || typeof zMax !== 'number' || !Number.isFinite(zMin) || !Number.isFinite(zMax)) {
    return null
  }
  if (zMax <= zMin) return null
  const from = Math.floor(zMin / 5) * 5 - 5
  const to = Math.ceil(zMax / 5) * 5 + 5
  const span = to - from
  const step = Math.max(5, Math.ceil(span / 10 / 5) * 5)
  return { from, step, to }
}

/** 分层预览行（表格用） */
export interface LayerPreviewRow {
  seq: number
  from: number
  to: number
  thickness: number
}

/** 把层界展开成可读的层列表（仅用于预览，不含方量）。 */
export function layerPreview(levels: readonly number[]): LayerPreviewRow[] {
  const rows: LayerPreviewRow[] = []
  for (let i = 0; i < levels.length - 1; i++) {
    rows.push({
      seq: i + 1,
      from: levels[i],
      to: levels[i + 1],
      thickness: round6(levels[i + 1] - levels[i]),
    })
  }
  return rows
}

// ===== 常量表 =====

export const VOLUME_METHOD_LABEL: Record<string, string> = {
  tin: '三角网法',
  grid: '格网法',
}

export const POINT_SOURCE_LABEL: Record<string, string> = {
  csv: 'CSV 文本',
  cass: 'CASS .dat',
  hole_collar: '钻孔孔口',
}

export const DEDUPE_RULE_LABEL: Record<string, string> = {
  highest: '取最高高程',
  lowest: '取最低高程',
  average: '取平均高程',
  first: '只去重（保留首条）',
}

export const BUILD_MODE_LABEL: Record<string, string> = {
  scatter: '散点构网',
  inside: '闭合线内构网',
}

export const BALANCE_MODE_LABEL: Record<string, string> = {
  balance: '求平衡标高',
  elevation: '验算指定标高',
}
