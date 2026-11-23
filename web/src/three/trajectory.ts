/**
 * 钻孔轨迹与样品的纯计算（不含 three，可直接单测）
 *
 * 这里只做「深度 ↔ 曲线参数」和「统计量」，几何构建放在 viewer 层。
 * 分开的理由：深度换算错了会整条色带错位，这种错在三维里看不出来（颜色本来就乱），
 * 只能靠单测钉住。
 */

export interface TrajectoryPointLike {
  e: number
  n: number
  z: number
}

export interface SampleRow {
  sampleNo: string
  depthFrom: number
  depthTo: number
  /** 主元素品位；缺失记为 null（三维里显示为灰色，不做"猜一个值"） */
  grade: number | null
}

export interface SampleBand extends SampleRow {
  /** 归一化到 0~1 的曲线参数（0 = 孔口，1 = 孔底） */
  from: number
  to: number
  waste: boolean
}

const CLAMP01 = (v: number) => (Number.isFinite(v) ? Math.min(1, Math.max(0, v)) : 0)

/**
 * 深度 → 曲线参数。
 *
 * 为什么可以按 depth/totalDepth 直接映射：最小曲率法输出的点沿**井眼轨迹**排列，
 * 弧长与实测深度在狗腿角不大时基本相等；即使有偏差，色带只是"色块边界偏几十厘米"，
 * 不影响判读。要做到严格等弧长，得让后端把每个点的实测深度一起返回（目前没有），
 * 为一个可视化去改接口不划算——这条取舍写在这里，避免以后被当成 bug 修。
 */
export function depthToT(depth: number, totalDepth: number): number {
  if (!(totalDepth > 0)) return 0
  return CLAMP01(depth / totalDepth)
}

/** 样品区间 → 色带区间（脏数据剔除：反向、零长、超孔深的都丢）。 */
export function buildBands(rows: SampleRow[], totalDepth: number, cutoff = 0): SampleBand[] {
  const out: SampleBand[] = []
  for (const r of rows) {
    const from = depthToT(r.depthFrom, totalDepth)
    const to = depthToT(r.depthTo, totalDepth)
    if (!(to > from)) continue // 反向或零长：不渲染，也不报错（脏数据由 M2 体检负责）
    out.push({
      ...r,
      from,
      to,
      waste: !(r.grade !== null && (cutoff <= 0 || r.grade >= cutoff)),
    })
  }
  return out.sort((a, b) => a.from - b.from)
}

export interface GradeRange {
  min: number
  max: number
  /** 按样品长度加权的平均品位（与 ALG-15 的口径一致：Σ(Lᵢ·Cᵢ)/ΣLᵢ） */
  weightedAvg: number
  count: number
}

/** 统计品位范围（只统计有值的样品，null 不参与，避免被当成 0 拉低均值）。 */
export function gradeRange(rows: SampleRow[]): GradeRange {
  let min = Infinity
  let max = -Infinity
  let sum = 0
  let len = 0
  let count = 0
  for (const r of rows) {
    if (r.grade === null || !Number.isFinite(r.grade)) continue
    min = Math.min(min, r.grade)
    max = Math.max(max, r.grade)
    const l = Math.max(0, r.depthTo - r.depthFrom)
    sum += r.grade * l
    len += l
    count++
  }
  if (!count) return { min: 0, max: 0, weightedAvg: 0, count: 0 }
  return { min, max, weightedAvg: len > 0 ? sum / len : sum / count, count }
}

export interface TrajectoryStats {
  /** 轨迹总长（折线长度，米） */
  length: number
  /** 水平偏移最大值（米）：偏离孔口最远的水平距离，狗腿大了会明显变大 */
  maxDeviation: number
  /** 孔底相对孔口的水平偏移（方位方向上的"跑偏量"） */
  endDeviation: number
  /** 孔底相对孔口的垂直落差（米，向下为正） */
  endDrop: number
}

/** 轨迹统计。空/单点时全部返回 0，不抛错。 */
export function trajectoryStats(points: TrajectoryPointLike[]): TrajectoryStats {
  if (points.length < 2) return { length: 0, maxDeviation: 0, endDeviation: 0, endDrop: 0 }
  const p0 = points[0]
  let len = 0
  let maxDev = 0
  for (let i = 1; i < points.length; i++) {
    const a = points[i - 1]
    const b = points[i]
    len += Math.hypot(b.e - a.e, b.n - a.n, b.z - a.z)
    maxDev = Math.max(maxDev, Math.hypot(b.e - p0.e, b.n - p0.n))
  }
  const last = points[points.length - 1]
  return {
    length: len,
    maxDeviation: maxDev,
    endDeviation: Math.hypot(last.e - p0.e, last.n - p0.n),
    endDrop: p0.z - last.z,
  }
}

/**
 * 生成深度刻度（含 0 与孔底）。
 * step 传 0 或负数时按孔深自动选一档（250 m 用 50、800 m 用 100），避免刻度糊成一片。
 */
export function depthTicks(totalDepth: number, step = 0): number[] {
  if (!(totalDepth > 0)) return []
  const s = step > 0 ? step : totalDepth > 600 ? 100 : totalDepth > 200 ? 50 : 20
  const out: number[] = [0]
  for (let d = s; d < totalDepth - 1e-9; d += s) out.push(d)
  if (totalDepth - out[out.length - 1] > s * 0.25) out.push(totalDepth)
  return out
}

/** 固定小数位（页面里到处要格式化，集中一处，避免各处 toFixed 精度不一）。 */
export function fmt(v: number, digits = 2): string {
  if (!Number.isFinite(v)) return '—'
  return v.toFixed(digits)
}
