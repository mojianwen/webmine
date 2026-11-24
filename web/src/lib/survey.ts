/**
 * 地下测量的纯计算与展示工具（不依赖 Vue、不依赖网络）。
 *
 * 两个用途：
 *   ① **实时剖面示意图**——设计 UI-69 是硬要求：center_offset 的输入框不得单独存在，
 *      旁边必须有随输入重绘的剖面图，"只给输入框的页面判为不合格"。
 *      所以这里用和后端 ALG-20 完全一致的几何（矩形包络 / 半圆拱）在前端算一遍轮廓，
 *      用户敲一个数字图就跟着变，不用等接口。
 *   ② 数值格式化与枚举中文名。
 *
 * 重要边界：这里的面积/周长是**预览值**，页面必须标注"提交后以后端为准"。
 * 前端算只是为了让用户当场看见形状，落库的面积来自 `pkg/calc`（半圆拱用解析式，
 * 内接多边形会偏小 0.28%）。两处不一致时以服务端为准，不做"前端纠正后端"。
 */

/** 断面枚举中文名（与 DDL 的 ck_tsection_type 对齐）。 */
export const SECTION_TYPE_LABEL: Record<string, string> = {
  rect: '矩形',
  arc_arch: '半圆拱',
  trapezoid: '梯形',
  circle: '圆形',
  three_center_arch: '三心拱',
  four_center_arch: '四心拱',
  five_center_arch: '五心拱',
}

/** 支距法能自动生成的类型——只有这两种，其余要到 PG-61 用参数化/点列。 */
export const GENERATEABLE_TYPES = ['rect', 'arc_arch'] as const

export const TRAVERSE_TYPE_LABEL: Record<string, string> = {
  main: '主巷',
  branch: '分支',
  raise: '天井',
  connection: '联络道',
}

export const ADVANCE_MODE_LABEL: Record<string, string> = {
  centerline: '沿中线',
  direction: '沿指定方向',
}

/** 断面生成方式（DDL 的 ck_tsection_source）。 */
export const SOURCE_MODE_LABEL: Record<string, string> = {
  offset: '支距法',
  height: '测高',
  arch_interp: '拱部内插',
  manual: '手工点列',
  template: '模板',
}

/** 断面类型下拉项（后台 ck_tsection_type 的全部取值）。 */
export const SECTION_TYPE_OPTIONS = [
  { value: '', label: '全部类型' },
  { value: 'rect', label: '矩形' },
  { value: 'arc_arch', label: '半圆拱' },
  { value: 'three_center_arch', label: '三心拱' },
  { value: 'trapezoid', label: '梯形' },
  { value: 'circle', label: '圆形' },
]

/** 拱部内插的每段细分数（与后端缺省一致）。 */
export const ARCH_DEFAULT_SAMPLES = 12

/** 中心偏移允许范围（BR-35：|center_offset| 必须小于净宽的一半，后端取 5 m 硬上限）。 */
export const CENTER_OFFSET_LIMIT = 5

/**
 * checkArchKeyPoints 拱部实测点的本地预检。
 *
 * 与后端 calc.InterpolateArch 的校验逐条对齐：超半净宽、不高于拱脚、点数越界。
 * 前端拦一道只是为了"填错的那一刻就红边"，后端仍然是唯一权威——几何是否成立
 * （例如实测点让曲线回折）只有服务端算完才知道，所以最终一定要走一次预览。
 */
export function checkArchKeyPoints(
  width: number,
  wallHeight: number,
  points: Array<[number, number]>,
): string | null {
  if (!(width >= SECTION_WIDTH_MIN && width <= SECTION_WIDTH_MAX)) {
    return `净宽需在 ${SECTION_WIDTH_MIN}~${SECTION_WIDTH_MAX} m（当前 ${fmt3(width)}）`
  }
  if (!(wallHeight >= 0)) return '直墙高不得小于 0'
  if (points.length < 1) return '至少填 1 个拱部实测点（只填拱顶也可以，但形状全靠插值）'
  if (points.length > 8) return '拱部实测点最多 8 个'
  const half = width / 2
  for (let i = 0; i < points.length; i++) {
    const [u, v] = points[i]
    if (!Number.isFinite(u) || !Number.isFinite(v)) return `第 ${i + 1} 个实测点不是有效数字`
    if (Math.abs(u) > half + 1e-9) {
      return `第 ${i + 1} 个实测点的 U=${fmt3(u)} m 超出半净宽 ${fmt3(half)} m`
    }
    if (!(v > wallHeight + 1e-9)) {
      return `第 ${i + 1} 个实测点的 V=${fmt3(v)} m 不高于拱脚高程 ${fmt3(wallHeight)} m`
    }
  }
  return null
}

/** 实测点的"拱腰"判据：|U| 最接近 净宽/4 的那一对。用于界面提示"你的拱腰量在哪儿"。 */
export function haunchOffsetOf(width: number): number {
  return width / 4
}

/** 一组支距（界面输入用；字段名与接口一致，便于直接提交）。 */
export interface OffsetInput {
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

/** 断面预览结果。 */
export interface SectionPreview {
  /** 局部坐标点列 (U,V)：U 向右、V 向上、原点在中线（BR-34/35）。 */
  points: Array<[number, number]>
  /** 净宽（左距 + 右距）。 */
  width: number
  /** 全高（上高 + 下高）。 */
  height: number
  /** 中心偏移 = −下高（BR-35：中线在底板以上 down 米）。 */
  centerOffset: number
  /** 预览面积（m²），以后端返回值为准。 */
  area: number
  /** 预览周长（m）。 */
  perimeter: number
  /** 非空表示这组参数画不出合法断面，附原因。 */
  error: string | null
}

/** 半圆拱的分段数（与后端缺省一致：24 段，解析/几何面积差 0.28%）。 */
export const ARC_SEGMENTS = 24

/** 净宽的允许范围（ALG-20 算例 D：B 超出 [1.0, 12.0] → 70009）。 */
export const SECTION_WIDTH_MIN = 1.0
export const SECTION_WIDTH_MAX = 12.0

/**
 * previewSection 按 ALG-20 的同一套几何算一遍断面轮廓。
 *
 * 与后端保持一致的三个细节（错了图就是错的，而图错了比没图更糟）：
 *   - V 的零点在中线：底板 −下高、顶板 +上高；
 *   - 点序从左下角起、逆时针（C1）；
 *   - 半圆拱的直墙高由 全高 − 净宽/2 反推（f = B/2 是唯一可参数化的拱）。
 */
export function previewSection(input: OffsetInput): SectionPreview {
  const width = input.leftDist + input.rightDist
  const height = input.upHeight + input.downHeight
  const centerOffset = -input.downHeight
  const out: SectionPreview = {
    points: [],
    width,
    height,
    centerOffset,
    area: 0,
    perimeter: 0,
    error: null,
  }

  // 四个分量都要 > 0（与后端 CheckOffsetDims 一致）。只查总和不够：
  // leftDist=0、rightDist=1.2 的总宽 1.2 是合法区间，但"左距为 0"意味着
  // 量到中线上了，后端会拒；预览却画出一个贴边的断面，用户会以为没问题。
  if (!(input.leftDist > 0) || !(input.rightDist > 0)) {
    out.error = '左距与右距都必须大于 0（填成负数通常是左右写反）'
    return out
  }
  if (!(input.upHeight > 0) || !(input.downHeight > 0)) {
    out.error = '上高与下高都必须大于 0'
    return out
  }
  if (!(width > 0) || !(height > 0)) {
    out.error = '左右距与上下高都必须大于 0'
    return out
  }
  if (width < SECTION_WIDTH_MIN || width > SECTION_WIDTH_MAX) {
    out.error = `净宽 ${fmt3(width)} m 超出允许范围 ${SECTION_WIDTH_MIN}~${SECTION_WIDTH_MAX} m`
    return out
  }

  const type = input.sectionType ?? 'rect'

  if (type === 'arc_arch') {
    const b = width
    const h1 = height - b / 2
    if (h1 < -1e-9) {
      out.error = `半圆拱的全高 ${fmt3(height)} m 小于净宽的一半 ${fmt3(b / 2)} m：拱高为负，画不出来`
      return out
    }
    const wall = Math.max(h1, 0)
    const r = b / 2
    const pts: Array<[number, number]> = []
    // 左下 → 右下 → 右上墙脚
    pts.push([-r, -input.downHeight])
    pts.push([r, -input.downHeight])
    pts.push([r, -input.downHeight + wall])
    // 拱顶弧：θ 从 0 到 π
    for (let k = 1; k <= ARC_SEGMENTS; k++) {
      const th = (Math.PI * k) / ARC_SEGMENTS
      pts.push([r * Math.cos(th), -input.downHeight + wall + r * Math.sin(th)])
    }
    // 弧末点即左上墙脚，闭合回起点
    pts.push([-r, -input.downHeight])
    out.points = pts
    out.area = b * wall + (Math.PI * b * b) / 8
    out.perimeter = b + 2 * wall + (Math.PI * b) / 2
    return out
  }

  // 矩形包络（左右距可以不等：偏帮的巷道很常见，参数化会把它抹成对称）
  const pts: Array<[number, number]> = [
    [-input.leftDist, -input.downHeight],
    [input.rightDist, -input.downHeight],
    [input.rightDist, input.upHeight],
    [-input.leftDist, input.upHeight],
    [-input.leftDist, -input.downHeight],
  ]
  out.points = pts
  out.area = width * height
  out.perimeter = 2 * (width + height)
  return out
}

/** SVG 画布尺寸与边距。 */
export interface SectionFrameSize {
  width: number
  height: number
  pad: number
}

/** 屏幕坐标点列（已含居中与 Y 轴翻转）。 */
export interface SectionFrame {
  /** 轮廓路径的 d 属性（闭合）。 */
  path: string
  screen: Array<[number, number]>
  /** U=0 竖线（中线）的屏幕 x。 */
  centerX: number
  /** V=0 水平线（中线高程）的屏幕 y。 */
  zeroY: number
  /** 底板（最低点）与拱顶（最高点）的屏幕 y。 */
  bottomY: number
  topY: number
  /** 每米对应多少像素，用于画标注。 */
  scale: number
  uMin: number
  uMax: number
  vMin: number
  vMax: number
}

/**
 * frameSection 把局部坐标点列换算成 SVG 屏幕坐标。
 *
 * 等比缩放 + 居中：断面是"米"为单位的几何图形，横纵必须用同一个比例，
 * 否则一个 2.4×2.4 的矩形会在画布上被拉成宽扁形——用户第一眼就会怀疑数据错了。
 */
export function frameSection(
  points: Array<[number, number]>,
  size: SectionFrameSize = { width: 320, height: 200, pad: 26 },
): SectionFrame | null {
  if (!points.length) return null
  let uMin = Infinity
  let uMax = -Infinity
  let vMin = Infinity
  let vMax = -Infinity
  for (const [u, v] of points) {
    uMin = Math.min(uMin, u)
    uMax = Math.max(uMax, u)
    vMin = Math.min(vMin, v)
    vMax = Math.max(vMax, v)
  }
  // 退化：所有点重合或形状只有一条线。给一个最小跨度，避免除零与无限放大。
  const uSpan = Math.max(uMax - uMin, 0.2)
  const vSpan = Math.max(vMax - vMin, 0.2)
  const innerW = Math.max(size.width - size.pad * 2, 10)
  const innerH = Math.max(size.height - size.pad * 2, 10)
  const scale = Math.min(innerW / uSpan, innerH / vSpan)

  const drawW = uSpan * scale
  const drawH = vSpan * scale
  const x0 = (size.width - drawW) / 2
  const y0 = (size.height - drawH) / 2

  const toX = (u: number) => x0 + (u - uMin) * scale
  const toY = (v: number) => y0 + (vMax - v) * scale // SVG 的 y 向下，V 向上 → 翻转

  const screen = points.map(([u, v]) => [toX(u), toY(v)] as [number, number])
  const path = screen.map(([x, y], i) => `${i === 0 ? 'M' : 'L'}${round1(x)} ${round1(y)}`).join(' ') + ' Z'

  return {
    path,
    screen,
    centerX: toX(0),
    zeroY: toY(0),
    bottomY: toY(vMin),
    topY: toY(vMax),
    scale,
    uMin,
    uMax,
    vMin,
    vMax,
  }
}

/** 保留 3 位小数（尺寸显示统一口径，与 numeric(10,3) 一致）。 */
export function fmt3(v: number | null | undefined): string {
  if (v === null || v === undefined || !Number.isFinite(v)) return '—'
  return v.toFixed(3)
}

/** 保留 2 位小数（面积/周长显示；落库是 4 位，界面上 2 位足够读数）。 */
export function fmt2(v: number | null | undefined): string {
  if (v === null || v === undefined || !Number.isFinite(v)) return '—'
  return v.toFixed(2)
}

/** 桩号/距离显示：整数不补小数，带小数保留 3 位。 */
export function fmtDist(v: number | null | undefined): string {
  if (v === null || v === undefined || !Number.isFinite(v)) return '—'
  return Number.isInteger(v) ? v.toFixed(1) : v.toFixed(3)
}

/**
 * checkOffsetInput 提交前的本地预检（与后端 validate 的口径一致）。
 *
 * 前端拦一道不是为了替代后端校验，而是为了让用户在**填错的那一刻**就知道，
 * 而不是点提交、等 200 ms、再读一条报错。后端仍然是唯一权威。
 */
export function checkOffsetInput(input: OffsetInput): string | null {
  if (!Number.isInteger(input.stationSeq) || input.stationSeq <= 0) return '站序必须是从 1 开始的整数'
  if (!Number.isFinite(input.stepDist) || input.stepDist < 0) return '步距必须 ≥ 0'
  if (!(input.leftDist > 0)) return '左距必须 > 0（填成负数通常是左右写反）'
  if (!(input.rightDist > 0)) return '右距必须 > 0'
  if (!(input.upHeight > 0)) return '上高必须 > 0'
  if (!(input.downHeight > 0)) return '下高必须 > 0'
  const width = input.leftDist + input.rightDist
  if (width < SECTION_WIDTH_MIN || width > SECTION_WIDTH_MAX) {
    return `净宽（左距+右距）${fmt3(width)} m 超出 ${SECTION_WIDTH_MIN}~${SECTION_WIDTH_MAX} m`
  }
  if (input.sectionType === 'arc_arch') {
    const height = input.upHeight + input.downHeight
    if (height < width / 2) {
      return `半圆拱要求全高 ≥ 净宽的一半（${fmt3(width / 2)} m），当前 ${fmt3(height)} m`
    }
    const diff = Math.abs(input.leftDist - input.rightDist)
    const limit = Math.max(0.01, width * 0.05)
    if (diff > limit) {
      return `拱形断面的左右距相差 ${fmt3(diff)} m（超 ${fmt3(limit)} m）：拱顶会偏离中线，请改选矩形`
    }
  }
  return null
}

/** 圆整到 1 位小数，避免 SVG 路径里出现一长串浮点噪声。 */
function round1(v: number): number {
  return Math.round(v * 10) / 10
}
