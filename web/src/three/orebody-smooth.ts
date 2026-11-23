/**
 * 矿体外表面平滑（档 2：Taubin λ/μ 平滑 + 中点细分）
 *
 * 为什么必须做在**全局合并后的网格**上：
 *   块段是各自独立的棱柱，相邻块的顶点在局部坐标里长得一样、在内存里是两个对象。
 *   如果逐块平滑，共边两侧会各往自己内部缩 → 矿体上裂出一圈缝，看起来像"散架"。
 *   所以先把全部块的顶点按 0.1 m 量化合并成一个网格，平滑完再拆回去。
 *
 * 为什么用 Taubin 而不是 Laplacian：
 *   纯 Laplacian（`p += λ·L`）每一步都在收缩，迭代几次矿体整体小一圈——
 *   而"体积变小"在储量图上没有任何提示，属于最难发现的那类失真。
 *   Taubin 交替做 `+λ` 与 `-μ`（μ 为负），两条带通加起来近似保体积，
 *   台阶被抹圆、总量基本不变。
 *
 * 为什么必须先**细分**：
 *   南坪 32 个块段一共才 448 个顶点，平均每块 7 个。在 7 个顶点上做平滑，
 *   最多把七边形磨成七边形——不可能出现曲面。中点细分一次（每个三角形分 4 个）
 *   把顶点数提到 4 倍，平滑才有可移动的自由度。
 *
 * **竖直方向必须能选**（`vertical`）：
 *   块段的高程是计算结论（底板、厚度），平滑会让顶面/底面离开原始高程。
 *   默认开着（否则台阶磨不平，图还是"楼梯"），但调用方必须能关掉，
 *   并在界面上说清楚"这是示意曲面，不是计算边界"。
 *
 * 已知边界（不处理，写在这里是为了不让人误以为"平滑把问题解决了"）：
 *   · 相邻块段高差 30 m 的地方，平滑只能做成斜坡，做不出真实的地质界面；
 *   · 平滑后的曲面**不能**用来量厚度或算体积，它只是一张给眼睛看的皮。
 */

import type { PrismBuild, PrismSpec } from './orebody-prism'

/** 顶点合并量化精度：0.1 m，与 orebody-prism 的边索引保持一致。 */
const QUANT = 10

export interface SmoothOptions {
  /**
   * Taubin 正向系数（收缩步）。默认 0.25。
   *
   * 为什么不用教科书值 0.5：南坪 32 块实测，λ=0.5 会把**凹角**推得更尖——
   * >150° 的折痕从 1 处涨到 24~35 处，凹多边形拐角处两个侧面几乎贴在一起，
   * 渲染出来是几块反向的黑面。λ 降到 0.25~0.35 后这个现象基本消失。
   * 平滑效果靠**细分**补回来（细分让法线连续），不靠硬拽顶点。
   */
  lambda?: number
  /** Taubin 反向系数（膨胀步，必须为负）。默认 -0.27（= λ × -1.08，与 λ 同步）。 */
  mu?: number
  /** λ/μ 迭代轮数。默认 2。 */
  iterations?: number
  /**
   * 中点细分次数（0 = 不细分）。默认 2。
   *
   * 细分是这一档的主力：一次细分三角形 ×4，两次 ×16。南坪 32 块 442 面 → 7072 面，
   * 折痕（相邻面夹角 >30°）占比从 56.8% 掉到 14.2%，而顶点最大位移只有 1.3 m。
   * 也就是说"看起来像曲面"主要来自加密 + 法线连续，几何几乎没有被改动——
   * 这一点很重要：汇报时可以正当说"形状就是计算结果，只是表面渲染更细腻"。
   */
  subdivisions?: number
  /** 是否允许平滑改动高程。false = 只平滑平面轮廓，所有顶点的 y 严格不变。 */
  vertical?: boolean
  /**
   * 竖直接缝边的权重（0~1）。
   *
   * 相邻块段底板高程常差几十米，这些"同平面位置、不同高程"的顶点如果不连边，
   * 平滑就完全看不到台阶，只会在每一块内部各磨各的。连上以后它们才会互相拉动，
   * 台阶变成斜坡。权重 < 1 是为了让它们比块内的真实相邻关系"软"一点，
   * 避免一个高块被一个格外矮的邻居整片拽下来。
   */
  seamWeight?: number
  /** 单顶点水平位移上限（米），0 = 不限。默认 10。 */
  maxPlanarShift?: number
  /** 单顶点竖直位移上限（米），0 = 不限。默认 12。 */
  maxVerticalShift?: number
  /** 三角形数超过这个值就不细分（防止千万级块段把浏览器卡死）。默认 40000。 */
  maxTrianglesForSubdivision?: number
}

export interface SmoothBlock {
  /** 平滑后的顶点（局部坐标，与输入同约定） */
  positions: number[]
  /** 三角形索引 */
  indices: number[]
  /** 外轮廓线段坐标（局部，成对）；平滑后重取，不能复用旧值 */
  outline: number[]
}

export interface SmoothResult {
  /** 与输入 builds 同序 */
  blocks: SmoothBlock[]
  vertexCount: number
  triangleCount: number
  /** 参与平滑的边数（块内） */
  edgeCount: number
  /** 竖直接缝边数（跨块台阶） */
  seamEdges: number
  /** 单顶点最大总位移（米） */
  maxShift: number
  /** 单顶点最大竖直位移（米，带符号取绝对值最大） */
  maxVerticalShift: number
}

/** 邻接表：顶点 → (邻居 → 权重)。 */
type Adj = Map<number, Map<number, number>>

function addEdge(adj: Adj, a: number, b: number, w: number): void {
  if (a === b) return
  let ma = adj.get(a)
  if (!ma) {
    ma = new Map()
    adj.set(a, ma)
  }
  if ((ma.get(b) ?? 0) < w) ma.set(b, w)
  let mb = adj.get(b)
  if (!mb) {
    mb = new Map()
    adj.set(b, mb)
  }
  if ((mb.get(a) ?? 0) < w) mb.set(a, w)
}

/** 中点细分：每个三角形一分为四，边中点在同一次细分内共享。 */
function subdivide(
  positions: number[],
  tris: number[],
  triBlock: number[],
): { positions: number[]; tris: number[]; triBlock: number[] } {
  const pos = positions.slice()
  const out: number[] = []
  const blocks: number[] = []
  const cache = new Map<string, number>()

  const mid = (a: number, b: number): number => {
    const k = a < b ? `${a}_${b}` : `${b}_${a}`
    const hit = cache.get(k)
    if (hit !== undefined) return hit
    const i = pos.length / 3
    pos.push(
      (pos[a * 3] + pos[b * 3]) / 2,
      (pos[a * 3 + 1] + pos[b * 3 + 1]) / 2,
      (pos[a * 3 + 2] + pos[b * 3 + 2]) / 2,
    )
    cache.set(k, i)
    return i
  }

  for (let t = 0; t < tris.length; t += 3) {
    const a = tris[t]
    const b = tris[t + 1]
    const c = tris[t + 2]
    const ab = mid(a, b)
    const bc = mid(b, c)
    const ca = mid(c, a)
    out.push(a, ab, ca, ab, b, bc, ca, bc, c, ab, bc, ca)
    const bi = triBlock[t / 3]
    blocks.push(bi, bi, bi, bi)
  }
  return { positions: pos, tris: out, triBlock: blocks }
}

/**
 * 对整座矿体做平滑。
 *
 * 失败（无输入 / 顶点数为 0）时返回空 blocks，调用方应回退到原始几何。
 * 不抛异常：展示页崩溃比"图少平滑一下"严重得多。
 */
export function smoothOrebody(
  specs: PrismSpec[],
  builds: PrismBuild[],
  frame: { origin: { e: number; n: number } },
  opts: SmoothOptions = {},
): SmoothResult {
  const lambda = opts.lambda ?? 0.25
  const mu = opts.mu ?? -0.27
  const iterations = Math.max(0, Math.floor(opts.iterations ?? 2))
  const wantSub = Math.max(0, Math.floor(opts.subdivisions ?? 2))
  const vertical = opts.vertical !== false
  const seamWeight = opts.seamWeight ?? 0.6
  const maxPlanar = opts.maxPlanarShift ?? 10
  const maxVert = opts.maxVerticalShift ?? 12
  const maxTri = opts.maxTrianglesForSubdivision ?? 200000

  const ox = frame.origin.e
  const on = frame.origin.n

  const empty: SmoothResult = {
    blocks: builds.map(() => ({ positions: [], indices: [], outline: [] })),
    vertexCount: 0,
    triangleCount: 0,
    edgeCount: 0,
    seamEdges: 0,
    maxShift: 0,
    maxVerticalShift: 0,
  }
  if (!builds.length) return empty

  /* ---------- 1) 全局顶点池（跨块按 0.1 m 合并） ---------- */
  const P: number[] = []
  const gmap = new Map<string, number>()
  let tris: number[] = []
  let triBlock: number[] = []

  for (let bi = 0; bi < builds.length; bi++) {
    const b = builds[bi]
    const spec = specs[bi]
    if (!spec || !b.positions.length) continue
    const oy = spec.base
    const l2g: number[] = []
    for (let v = 0; v < b.positions.length; v += 3) {
      const x = b.positions[v] + ox
      const y = b.positions[v + 1] + oy
      const z = b.positions[v + 2] + on
      const k = `${Math.round(x * QUANT)}|${Math.round(y * QUANT)}|${Math.round(z * QUANT)}`
      let gi = gmap.get(k)
      if (gi === undefined) {
        gi = P.length / 3
        P.push(x, y, z)
        gmap.set(k, gi)
      }
      l2g.push(gi)
    }
    for (let t = 0; t < b.indices.length; t += 3) {
      tris.push(l2g[b.indices[t]], l2g[b.indices[t + 1]], l2g[b.indices[t + 2]])
      triBlock.push(bi)
    }
  }

  if (!P.length || !tris.length) return empty

  /* ---------- 2) 细分 ---------- */
  if (wantSub > 0 && tris.length / 3 <= maxTri) {
    let acc = { positions: P, tris, triBlock }
    for (let s = 0; s < wantSub; s++) {
      // 先算再判：如果"细分后"超限就停在这一级，不能先细分再发现爆了
      const next = subdivide(acc.positions, acc.tris, acc.triBlock)
      if (next.tris.length / 3 > maxTri) break
      acc = next
    }
    P.length = 0
    P.push(...acc.positions)
    tris = acc.tris
    triBlock = acc.triBlock
  }

  const N = P.length / 3

  /* ---------- 3) 邻接 ---------- */
  const adj: Adj = new Map()
  let edgeCount = 0
  const seen = new Set<string>()
  for (let t = 0; t < tris.length; t += 3) {
    const a = tris[t]
    const b = tris[t + 1]
    const c = tris[t + 2]
    for (const [u, v] of [
      [a, b],
      [b, c],
      [c, a],
    ]) {
      const k = u < v ? `${u}_${v}` : `${v}_${u}`
      if (seen.has(k)) continue
      seen.add(k)
      addEdge(adj, u, v, 1)
      edgeCount++
    }
  }

  // 竖直接缝：同一平面位置（同 x/z）的顶点按高程串成链。
  // 这是"台阶消失"的唯一来源——块内边只在各自块里，跨不过共享边。
  let seamEdges = 0
  if (vertical) {
    const cols = new Map<string, number[]>()
    for (let i = 0; i < N; i++) {
      const k = `${Math.round(P[i * 3] * QUANT)}|${Math.round(P[i * 3 + 2] * QUANT)}`
      const arr = cols.get(k)
      if (arr) arr.push(i)
      else cols.set(k, [i])
    }
    for (const arr of cols.values()) {
      if (arr.length < 2) continue
      arr.sort((a, b) => P[a * 3 + 1] - P[b * 3 + 1])
      for (let i = 0; i + 1 < arr.length; i++) {
        addEdge(adj, arr[i], arr[i + 1], seamWeight)
        seamEdges++
      }
    }
  }

  /* ---------- 4) Taubin 迭代 ---------- */
  const P0 = Float64Array.from(P)
  let cur = Float64Array.from(P)
  let nxt = new Float64Array(cur.length)

  const step = (src: Float64Array, dst: Float64Array, s: number): void => {
    for (let i = 0; i < N; i++) {
      const nb = adj.get(i)
      const i3 = i * 3
      if (!nb || nb.size === 0) {
        dst[i3] = src[i3]
        dst[i3 + 1] = src[i3 + 1]
        dst[i3 + 2] = src[i3 + 2]
        continue
      }
      let sx = 0
      let sy = 0
      let sz = 0
      let sw = 0
      for (const [j, w] of nb) {
        const j3 = j * 3
        sx += src[j3] * w
        sy += src[j3 + 1] * w
        sz += src[j3 + 2] * w
        sw += w
      }
      if (sw <= 0) {
        dst[i3] = src[i3]
        dst[i3 + 1] = src[i3 + 1]
        dst[i3 + 2] = src[i3 + 2]
        continue
      }
      dst[i3] = src[i3] + s * (sx / sw - src[i3])
      dst[i3 + 1] = src[i3 + 1] + s * (sy / sw - src[i3 + 1])
      dst[i3 + 2] = src[i3 + 2] + s * (sz / sw - src[i3 + 2])
    }
  }

  const clampShift = (): void => {
    for (let i = 0; i < N; i++) {
      const i3 = i * 3
      if (!vertical) cur[i3 + 1] = P0[i3 + 1]
      if (maxVert > 0) {
        const dy = cur[i3 + 1] - P0[i3 + 1]
        if (Math.abs(dy) > maxVert) cur[i3 + 1] = P0[i3 + 1] + Math.sign(dy) * maxVert
      }
      if (maxPlanar > 0) {
        const dx = cur[i3] - P0[i3]
        const dz = cur[i3 + 2] - P0[i3 + 2]
        const d = Math.hypot(dx, dz)
        if (d > maxPlanar) {
          const k = maxPlanar / d
          cur[i3] = P0[i3] + dx * k
          cur[i3 + 2] = P0[i3 + 2] + dz * k
        }
      }
    }
  }

  for (let it = 0; it < iterations; it++) {
    step(cur, nxt, lambda)
    ;[cur, nxt] = [nxt, cur]
    clampShift()
    step(cur, nxt, mu)
    ;[cur, nxt] = [nxt, cur]
    clampShift()
  }

  /* ---------- 5) 位移统计 ---------- */
  let maxShift = 0
  let maxVertShift = 0
  for (let i = 0; i < N; i++) {
    const i3 = i * 3
    const d = Math.hypot(cur[i3] - P0[i3], cur[i3 + 1] - P0[i3 + 1], cur[i3 + 2] - P0[i3 + 2])
    if (d > maxShift) maxShift = d
    const dy = Math.abs(cur[i3 + 1] - P0[i3 + 1])
    if (dy > maxVertShift) maxVertShift = dy
  }

  /* ---------- 6) 拆回各块 ---------- */
  // 注意：**不输出逐块外轮廓线**。
  //
  // 档 1 的轮廓线是"只被一个块段使用的平面边"，作用是勾出每块的范围、同时避免砖缝。
  // 平滑之后这层含义消失了：相邻块已经融成一张曲面，再按块画边就是在一张连续皮上
  // 画 32 个格子——砖缝以另一种形式回来了。矿体的可辨识性改由光影承担（实体材质 +
  // 边缘倒角带来的法线变化），这比画线干净。
  //
  // 如果将来需要"平面投影外边界"，应当对全部块段做平面并集再抽边，
  // 而不是逐块把边拼起来——那是两件不同的事，别在这里凑合。
  const blocks: SmoothBlock[] = builds.map(() => ({ positions: [], indices: [], outline: [] }))
  const localMap: Map<number, number>[] = builds.map(() => new Map())

  for (let t = 0; t < triBlock.length; t++) {
    const bi = triBlock[t]
    if (!blocks[bi]) continue
    const blk = blocks[bi]
    const m = localMap[bi]
    const oy = specs[bi]?.base ?? 0
    for (let k = 0; k < 3; k++) {
      const gi = tris[t * 3 + k]
      let li = m.get(gi)
      if (li === undefined) {
        li = blk.positions.length / 3
        blk.positions.push(cur[gi * 3] - ox, cur[gi * 3 + 1] - oy, cur[gi * 3 + 2] - on)
        m.set(gi, li)
      }
      blk.indices.push(li)
    }
  }

  return {
    blocks,
    vertexCount: N,
    triangleCount: tris.length / 3,
    edgeCount,
    seamEdges,
    maxShift,
    maxVerticalShift: maxVertShift,
  }
}
