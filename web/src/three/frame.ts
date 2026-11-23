/**
 * 三维坐标归一（本地工程坐标 → three 场景坐标）
 *
 * 为什么必须有这一层：
 *   矿山用本地工程坐标，数值是 500000 / 3200000 这个量级。three 的顶点缓冲默认
 *   float32，尾数只有 24 位，在这个量级下最小可分辨间隔约 0.25 m——块段边界、
 *   轨迹之间的 5 cm 差别会被直接抹平，表现为"模型抖、面闪烁（Z-fighting）"。
 *   所以进场景前一律先减去一个局部原点，让坐标回到 ±几千以内；原点只用于显示，
 *   任何回写后端的计算都必须用原始坐标。
 *
 * 轴向约定（three 是 Y 轴向上，矿业是 Z 轴向上，必须显式换一次）：
 *   scene.x = E - originE        （东向 = 屏幕右）
 *   scene.y = Z - originZ        （高程 = 屏幕上下，向上为正）
 *   scene.z = -(N - originN)     （北向 = 屏幕里侧，从上往下看时"北在远方"）
 * 这样相机放在 +Z 方向看过去，就是一张"上北下南"的平面图，符合地质人员习惯。
 */

export interface WorldPoint {
  e: number
  n: number
  z: number
}

export interface ScenePoint {
  x: number
  y: number
  z: number
}

export interface LocalFrame {
  /** 局部原点（原始工程坐标，用于回写或显示）。 */
  readonly origin: WorldPoint
  /** 单点换算，返回新对象；不持有引用，避免调用方改到共享状态。 */
  toScene(p: WorldPoint): ScenePoint
  /** 逆换算：场景坐标回到原始工程坐标（拾取、标注、导出时用）。 */
  toWorld(p: ScenePoint): WorldPoint
  /** 一组点的包围盒（场景坐标），用于相机自适应。 */
  boundsOf(points: WorldPoint[]): { min: ScenePoint; max: ScenePoint } | null
}

/**
 * 用一组点建局部坐标系。
 *
 * 原点取**第一个点**而不是质心：钻孔场景里第一个点就是孔口，取它可以让
 * "孔口 = 场景原点"，画面里所有偏移量都直观等于"相对孔口偏了多少米"。
 * 传空数组时原点为 0，不会抛错（空数据也要能安全降级）。
 */
export function makeFrame(points: WorldPoint[]): LocalFrame {
  const o: WorldPoint = points.length
    ? { e: points[0].e, n: points[0].n, z: points[0].z }
    : { e: 0, n: 0, z: 0 }

  const toScene = (p: WorldPoint): ScenePoint => ({
    x: p.e - o.e,
    y: p.z - o.z,
    z: -(p.n - o.n),
  })

  return {
    origin: o,
    toScene,
    toWorld: (p: ScenePoint) => ({ e: p.x + o.e, n: o.n - p.z, z: p.y + o.z }),
    boundsOf: (pts: WorldPoint[]) => {
      if (!pts.length) return null
      const min: ScenePoint = { x: Infinity, y: Infinity, z: Infinity }
      const max: ScenePoint = { x: -Infinity, y: -Infinity, z: -Infinity }
      for (const p of pts) {
        const s = toScene(p)
        min.x = Math.min(min.x, s.x); max.x = Math.max(max.x, s.x)
        min.y = Math.min(min.y, s.y); max.y = Math.max(max.y, s.y)
        min.z = Math.min(min.z, s.z); max.z = Math.max(max.z, s.z)
      }
      return { min, max }
    },
  }
}

/**
 * 离群点过滤：返回"距离主体太远"的点。
 *
 * 开发库里真实存在一个孔口在 48 km 外（早期测试残留）。如果直接丢进场景，
 * 相机会为了容纳它把整个矿区缩成一个像素——所以进场景前必须先判一次。
 * 判据是相对中位点的水平距离，而不是 bbox：bbox 会被单个离群点直接拉爆。
 *
 * 分位取 **p75 而不是 p90**：点数少时 p90 会把离群点自己算进基准。
 * 实测 10 个点里混 1 个离群点时，p90 的下标正好落在最后一格（就是那 48 km），
 * 阈值被放大到 96 万米，过滤完全失效——这是单测钉出来的，别改回 p90。
 * p75 × 20 对"均匀铺开的云"仍然是安全的（均匀分布时 max/p75 ≈ 1.33，远小于 20）。
 */
export function findOutliers(
  points: WorldPoint[],
  factor = 20,
  minSpan = 2000,
): { kept: WorldPoint[]; dropped: WorldPoint[] } {
  if (points.length <= 2) return { kept: points, dropped: [] }
  const mid = {
    e: median(points.map((p) => p.e)),
    n: median(points.map((p) => p.n)),
  }
  const dist = points.map((p) => Math.hypot(p.e - mid.e, p.n - mid.n))
  const sorted = [...dist].sort((a, b) => a - b)
  const p75 = sorted[Math.min(sorted.length - 1, Math.floor(sorted.length * 0.75))] || 0
  // 阈值取"75 分位 × factor"，并给一个下限（矿区尺度通常在千米级，2 km 内不该算离群）
  const limit = Math.max(p75 * factor, minSpan)
  const kept: WorldPoint[] = []
  const dropped: WorldPoint[] = []
  points.forEach((p, i) => (dist[i] > limit ? dropped : kept).push(p))
  return { kept, dropped }
}

function median(values: number[]): number {
  if (!values.length) return 0
  const s = [...values].sort((a, b) => a - b)
  const mid = Math.floor(s.length / 2)
  return s.length % 2 ? s[mid] : (s[mid - 1] + s[mid]) / 2
}
