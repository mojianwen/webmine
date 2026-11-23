/**
 * 品位色标（纯函数，可单测）
 *
 * 为什么单独抽出来：色标一旦各页面各写一套，"同一个 2.5 g/t 在两张图里颜色不同"
 * 就会变成审核时说不清的事。所以色标是全平台共享的**约定**，不是某个组件的样式。
 *
 * 取色思路：低品位（废石）走冷灰，进入矿体后青→琥珀→橙红，形成"越红越富"的直觉。
 * 不用彩虹色（jet）：彩虹在数值上不单调，人眼会把中间色误读成"更高"。
 */

export interface RGB {
  r: number
  g: number
  b: number
}

interface Stop {
  /** 归一化位置 0~1 */
  t: number
  hex: string
}

/** 品位色带：冷灰（废石）→ 青（边际）→ 琥珀 → 橙红（富矿）。 */
const RAMP: Stop[] = [
  { t: 0.0, hex: '#334155' }, // slate-700  废石
  { t: 0.18, hex: '#0e7490' }, // cyan-700  刚过边界
  { t: 0.40, hex: '#22d3ee' }, // cyan-400
  { t: 0.62, hex: '#a3e635' }, // lime-400
  { t: 0.80, hex: '#fbbf24' }, // amber-400
  { t: 0.92, hex: '#f97316' }, // orange-500
  { t: 1.0, hex: '#ef4444' }, // red-500   最高品位
]

export function hexToRgb(hex: string): RGB {
  const h = hex.replace('#', '')
  const n = Number.parseInt(h.length === 3 ? h.split('').map((c) => c + c).join('') : h, 16)
  return { r: (n >> 16) & 255, g: (n >> 8) & 255, b: n & 255 }
}

export function rgbToCss(c: RGB, alpha = 1): string {
  const r = Math.round(c.r)
  const g = Math.round(c.g)
  const b = Math.round(c.b)
  return alpha >= 1 ? `rgb(${r}, ${g}, ${b})` : `rgba(${r}, ${g}, ${b}, ${alpha})`
}

export function lerpRgb(a: RGB, b: RGB, t: number): RGB {
  return {
    r: a.r + (b.r - a.r) * t,
    g: a.g + (b.g - a.g) * t,
    b: a.b + (b.b - a.b) * t,
  }
}

const CLAMP01 = (v: number) => (Number.isFinite(v) ? Math.min(1, Math.max(0, v)) : 0)

/** 归一化位置：value 在 [min,max] 中的比例；min==max 时返回 0.5（单值也能上色）。 */
export function gradeT(value: number, min: number, max: number): number {
  if (!Number.isFinite(value)) return 0
  if (!(max > min)) return 0.5
  return CLAMP01((value - min) / (max - min))
}

/** 色带取色（按归一化位置）。 */
export function rampColor(t: number): RGB {
  const x = CLAMP01(t)
  for (let i = 1; i < RAMP.length; i++) {
    if (x <= RAMP[i].t) {
      const a = RAMP[i - 1]
      const b = RAMP[i]
      const span = b.t - a.t || 1
      return lerpRgb(hexToRgb(a.hex), hexToRgb(b.hex), (x - a.t) / span)
    }
  }
  return hexToRgb(RAMP[RAMP.length - 1].hex)
}

/** 品位 → 颜色（页面里最常用的入口）。 */
export function gradeColor(value: number, min: number, max: number): RGB {
  return rampColor(gradeT(value, min, max))
}

export interface LegendStop {
  t: number
  /** 该位置对应的品位值（按 min~max 线性回算） */
  value: number
  css: string
}

/** 生成图例刻度（含两端），用于 HTML 渐变条下方的标注。 */
export function legendStops(min: number, max: number, count = 5): LegendStop[] {
  const n = Math.max(2, Math.floor(count))
  const out: LegendStop[] = []
  for (let i = 0; i < n; i++) {
    const t = i / (n - 1)
    out.push({
      t,
      value: max > min ? min + (max - min) * t : min,
      css: rgbToCss(rampColor(t)),
    })
  }
  return out
}

/** 生成 CSS 线性渐变（图例条），与三维里用的是同一份色带。 */
export function rampCssGradient(): string {
  const parts = RAMP.map((s) => `${s.hex} ${(s.t * 100).toFixed(1)}%`)
  return `linear-gradient(90deg, ${parts.join(', ')})`
}

/**
 * 品位是否达到矿体（用于"只看矿段"开关）。
 *
 * 注意：这里只是**展示层**的粗筛，真正判定矿体/夹石的是 ALG-08 与工业指标方案，
 * 前端不得用它替代圈矿结果。cutoff 传 0 表示不筛。
 */
export function isOreGrade(value: number | null | undefined, cutoff: number): boolean {
  if (value === null || value === undefined || !Number.isFinite(value)) return false
  if (!(cutoff > 0)) return true
  return value >= cutoff
}
