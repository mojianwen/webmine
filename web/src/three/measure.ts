/**
 * 三维测量：纯几何/纯数学（不引 three，可在 node 里直接单测）
 *
 * 坐标是**场景坐标**（见 frame.ts）：`x` = 东、`y` = 高程、`z` = -北。
 * 所以"水平面"是 xz 平面，"高差"是 Δy——本文件里所有投影都按这个约定写，
 * 换成工程坐标（Z 向上）时算出来的方位角会整体错 90°。
 *
 * 四种测量口径（页面上的说明与此处一致，别各写一套）：
 *   · 距离/坡度：两点直线距离 + 高差 + 坡度角 + 方位角；
 *   · 三角：三边、三个内角、空间面积、水平投影面积、所在面的倾角；
 *   · 面积：多边形（≥3 点）的**空间面积**（Newell 法，按最佳拟合平面）+ 水平投影面积 + 平面度；
 *   · 体积：**区域柱体法**——多边形在水平面的投影面积 × 指定高差。
 *     这是刻意选的**可复算**口径：给同样的多边形和两个标高，任何人算出来都是同一个数。
 *     三维里没有实体模型，所谓"挖掉这块有多少方"本来就依赖"按柱体算"这个假设，
 *     所以体积结果旁边必须写明口径，不能让读图的人以为是矿体体积。
 */

export interface Vec3 {
  x: number
  y: number
  z: number
}

/** 小于该长度视为重合点（米）。 */
const EPS_LEN = 1e-6
/** 小于该面积视为共线（m²）。 */
const EPS_AREA = 1e-6

export function distance(a: Vec3, b: Vec3): number {
  return Math.hypot(b.x - a.x, b.y - a.y, b.z - a.z)
}

/** 水平距离（忽略高差）。 */
export function horizontalDistance(a: Vec3, b: Vec3): number {
  return Math.hypot(b.x - a.x, b.z - a.z)
}

const toDeg = (rad: number) => (rad * 180) / Math.PI

/**
 * 方位角：正北为 0°，顺时针增大到 360°（与测量/地质习惯一致）。
 * 场景里北向 = -z，所以 ΔN = -(z2 - z1)；东向 = x。
 */
export function azimuthDeg(a: Vec3, b: Vec3): number {
  const dE = b.x - a.x
  const dN = -(b.z - a.z)
  if (Math.abs(dE) < 1e-9 && Math.abs(dN) < 1e-9) return 0
  const v = toDeg(Math.atan2(dE, dN))
  return (v + 360) % 360
}

export interface SegmentResult {
  length: number
  horizontal: number
  /** 高差（终点 - 起点，向上为正） */
  rise: number
  /** 坡度角（0 = 水平，90 = 直立） */
  slopeDeg: number
  /** 坡度百分比（高差 / 水平距离 × 100） */
  gradePct: number
  azimuthDeg: number
}

/** 两点测距；重合点返回 null（不返回 0，避免"0 米"被当成有效结果）。 */
export function measureSegment(a: Vec3, b: Vec3): SegmentResult | null {
  const length = distance(a, b)
  if (length < EPS_LEN) return null
  const horizontal = horizontalDistance(a, b)
  const rise = b.y - a.y
  return {
    length,
    horizontal,
    rise,
    slopeDeg: toDeg(Math.atan2(Math.abs(rise), horizontal)),
    gradePct: horizontal < EPS_LEN ? Infinity : (rise / horizontal) * 100,
    azimuthDeg: azimuthDeg(a, b),
  }
}

export interface TriangleResult {
  /** 三边：AB、BC、CA */
  sides: [number, number, number]
  /** 三个内角（分别对应 A、B、C 顶点），度和 = 180 */
  angles: [number, number, number]
  perimeter: number
  /** 空间面积（三点必然共面） */
  area: number
  /** 水平投影面积 */
  areaHorizontal: number
  /** 该三角形所在平面相对水平面的倾角（0 = 水平） */
  dipDeg: number
}

/** 三点测三角；共线或含重合点返回 null。 */
export function measureTriangle(a: Vec3, b: Vec3, c: Vec3): TriangleResult | null {
  const ab = distance(a, b)
  const bc = distance(b, c)
  const ca = distance(c, a)
  if (ab < EPS_LEN || bc < EPS_LEN || ca < EPS_LEN) return null

  // 面积用叉积：几何上等价于海伦公式，但对"近乎共线"更稳（海伦会掉进负根号）
  const ux = b.x - a.x, uy = b.y - a.y, uz = b.z - a.z
  const vx = c.x - a.x, vy = c.y - a.y, vz = c.z - a.z
  const nx = uy * vz - uz * vy
  const ny = uz * vx - ux * vz
  const nz = ux * vy - uy * vx
  const area = Math.hypot(nx, ny, nz) / 2
  if (area < EPS_AREA) return null

  const angle = (opp: number, s1: number, s2: number) => {
    const cos = (s1 * s1 + s2 * s2 - opp * opp) / (2 * s1 * s2)
    return toDeg(Math.acos(Math.min(1, Math.max(-1, cos))))
  }
  const areaHorizontal = Math.abs((b.x - a.x) * (c.z - a.z) - (c.x - a.x) * (b.z - a.z)) / 2
  // 平面法向与竖直方向的夹角就是倾角：n·ŷ = |n|cos(dip)
  const dipDeg = toDeg(Math.acos(Math.min(1, Math.abs(ny) / Math.hypot(nx, ny, nz))))

  return {
    sides: [ab, bc, ca],
    angles: [angle(bc, ab, ca), angle(ca, ab, bc), angle(ab, bc, ca)],
    perimeter: ab + bc + ca,
    area,
    areaHorizontal,
    dipDeg,
  }
}

export interface PolygonResult {
  pointCount: number
  /** 空间面积（Newell 法，按最佳拟合平面） */
  area: number
  /** 水平投影面积（鞋带公式，面积非负） */
  areaHorizontal: number
  perimeter: number
  /** 最佳拟合平面相对水平面的倾角 */
  dipDeg: number
  /** 平面度：各点到最佳拟合平面的最大距离（0 = 严格共面）；自由点一律共面时为 0 */
  planarity: number
  /** 形心（三维），标注与体积计算用 */
  centroid: Vec3
}

/**
 * 多边形测量（≥3 点）。
 *
 * **不要求严格共面**：现场点多半是"看差不多"点出来的。Newell 法给出的面积
 * 等于"把这些点投影到最佳拟合平面上"的面积，比强行取前三点定平面稳得多。
 * 同时给出 `planarity`，让"这个面积到底有多可信"有一个可读的数字。
 */
export function measurePolygon(points: Vec3[]): PolygonResult | null {
  if (points.length < 3) return null

  let nx = 0, ny = 0, nz = 0
  let cx = 0, cy = 0, cz = 0
  for (let i = 0; i < points.length; i++) {
    const p = points[i]
    const q = points[(i + 1) % points.length]
    // Newell：N = Σ p × q
    nx += p.y * q.z - p.z * q.y
    ny += p.z * q.x - p.x * q.z
    nz += p.x * q.y - p.y * q.x
    cx += p.x; cy += p.y; cz += p.z
  }
  const nLen = Math.hypot(nx, ny, nz)
  if (nLen / 2 < EPS_AREA) return null // 共线

  const centroid = { x: cx / points.length, y: cy / points.length, z: cz / points.length }

  let perimeter = 0
  for (let i = 0; i < points.length; i++) perimeter += distance(points[i], points[(i + 1) % points.length])

  // 水平投影面积：在 xz 平面走鞋带（场景里 z = -北，取绝对值后与"北向"无关）
  let shoe = 0
  for (let i = 0; i < points.length; i++) {
    const p = points[i]
    const q = points[(i + 1) % points.length]
    shoe += p.x * q.z - q.x * p.z
  }
  const areaHorizontal = Math.abs(shoe) / 2

  const unit = { x: nx / nLen, y: ny / nLen, z: nz / nLen }
  let planarity = 0
  for (const p of points) {
    const d = Math.abs((p.x - centroid.x) * unit.x + (p.y - centroid.y) * unit.y + (p.z - centroid.z) * unit.z)
    if (d > planarity) planarity = d
  }

  return {
    pointCount: points.length,
    area: nLen / 2,
    areaHorizontal,
    perimeter,
    dipDeg: toDeg(Math.acos(Math.min(1, Math.abs(unit.y)))),
    planarity,
    centroid,
  }
}

export interface PrismResult {
  /** 水平投影底面积（m²） */
  baseArea: number
  topZ: number
  bottomZ: number
  /** 高差（m） */
  height: number
  /** 体积（m³）= 水平投影面积 × 高差 */
  volume: number
}

/**
 * 区域柱体法体积：多边形在水平面的投影面积 × 两个标高之间的高差。
 *
 * 为什么要显式传两个标高而不是用点自身的高程：多边形是**平面轮廓**，
 * 体积的上下界本来就是独立的工程参数（"从 800 到 1000 标高这段"）。
 * 不传时退化为"用点的最高/最低高程"，界面上会把这两个值显示出来，允许改。
 */
export function measurePrism(points: Vec3[], bottomZ?: number, topZ?: number): PrismResult | null {
  if (points.length < 3) return null
  const poly = measurePolygon(points)
  if (!poly || poly.areaHorizontal < EPS_AREA) return null

  const zs = points.map((p) => p.y)
  const lo = bottomZ ?? Math.min(...zs)
  const hi = topZ ?? Math.max(...zs)
  const height = Math.abs(hi - lo)
  return {
    baseArea: poly.areaHorizontal,
    topZ: Math.max(lo, hi),
    bottomZ: Math.min(lo, hi),
    height,
    volume: poly.areaHorizontal * height,
  }
}

/**
 * 屏幕空间"最近可吸附点"。
 *
 * 为什么需要：一次点击只是一条射线，射线上有无穷多个三维点。要么吸附到真实存在的
 * 点（孔口/孔底/已放的点），要么落到一张水平工作平面上——两种都是"确定"的，
 * 而不吸附就是"猜"。这里只做前者，返回下标。
 */
export function nearestWithin(
  screenPoints: { x: number; y: number }[],
  target: { x: number; y: number },
  radiusPx: number,
): number {
  let best = -1
  let bestD = radiusPx
  for (let i = 0; i < screenPoints.length; i++) {
    const d = Math.hypot(screenPoints[i].x - target.x, screenPoints[i].y - target.y)
    if (d <= bestD) {
      bestD = d
      best = i
    }
  }
  return best
}

/**
 * 点到线段的最短距离（屏幕像素空间）。
 *
 * 为什么拾取不用射线：钻孔画成管状柱后，直径只有 3~4 px，射线要"正好穿过"那根细柱
 * 才命中——实际点起来像在穿针。改成屏幕空间算"点击位置到孔的投影线段"的距离，
 * 命中区是宽 14 px 的走廊，跟视觉上的粗细无关，手感稳。
 *
 * 端点重合（孔深为 0）时退化为点距——不要返回 0，否则点击图面上任意位置都会命中。
 */
export function distancePointToSegment(
  p: { x: number; y: number },
  a: { x: number; y: number },
  b: { x: number; y: number },
): number {
  const vx = b.x - a.x
  const vy = b.y - a.y
  const len2 = vx * vx + vy * vy
  if (len2 === 0) return Math.hypot(p.x - a.x, p.y - a.y)
  const t = Math.max(0, Math.min(1, ((p.x - a.x) * vx + (p.y - a.y) * vy) / len2))
  return Math.hypot(p.x - (a.x + t * vx), p.y - (a.y + t * vy))
}
