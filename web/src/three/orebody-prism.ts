/**
 * 块段棱柱几何构建（档 1「去内部面」+ 档 2 所需的**索引化共享顶点**）
 *
 * 为什么不用 ExtrudeGeometry：
 *   它一定会给每条边生成完整侧墙，而相邻块段共边时，那两片墙是**贴在矿体内部**的。
 *   内部墙留着，任何角度看过去都是"一堵墙接一堵墙"，这是"像砖堆"的主因之一。
 *   要按"这条墙是不是被邻居完全挡住"来决定删不删，就得自己拿三角形，
 *   ExtrudeGeometry 给不到这个粒度。
 *
 * 三条规则（错了不报错，只是图悄悄失真）：
 *
 *   ① **只删"被完全覆盖"的侧墙，不裁"部分重叠"**。
 *      部分重叠时若把重叠段裁掉，台阶处会留下穿孔——从侧面能直接看穿矿体内部，
 *      比多画一片墙糟得多。宁可留着，也不要洞。
 *
 *   ② **顶面、底面永远保留**。它们是矿体与围岩的界面，删了就只剩一张侧壁。
 *
 *   ③ **只有「只被一个块段使用」的边才是矿体外轮廓**。共用的边在矿体内部，
 *      画上去就是"砖缝"。这条直接决定"看着像一坨还是像一堆"。
 *
 * 为什么改成**索引化 + 顶点池**（档 2 的前提）：
 *   1. 平滑（Taubin）必须知道"哪些顶点是同一个点"。非索引几何丢掉了这层拓扑，
 *      只能靠坐标反推，且一个顶点会出现 6 次（每个相邻三角形一次），
 *      平滑时各算各的就会把面撕开。
 *   2. 索引几何的 `computeVertexNormals` 给出的是**顶点法线**（面法线加权平均），
 *      表面才可能看起来是连续曲面；非索引几何只能得到面法线 → 每个三角形都是
 *      一块平板，怎么调都是"多面体"。
 *   3. 一块棱柱的顶点数从 36 降到 8（正方形块），细分与平滑的规模才可控。
 *
 * 坐标约定与 orebody-scene 一致：局部 x = e - originE、y = 高程（0 起算，调用方
 * 用 group.position.y 摆到底板）、z = -(n - originN)。y 向上、z 向南是右手系。
 */

import * as THREE from 'three'
import { signedArea, type Point2 } from './wkt'

/** 一根待建的棱柱：平面环 + 绝对底板/顶面高程（用于判定遮挡，不用于顶点坐标）。 */
export interface PrismSpec {
  ring: Point2[]
  /** 底板高程（绝对） */
  base: number
  /** 顶面高程（绝对）= base + 竖直厚度 */
  top: number
}

interface EdgeOwner {
  /** 在 specs 里的下标 */
  idx: number
  base: number
  top: number
}

export interface EdgeIndex {
  map: Map<string, EdgeOwner[]>
  /** 被 ≥2 个块段共用的边数（内部边，不是外轮廓） */
  sharedEdges: number
  totalEdges: number
}

/**
 * 端点量化精度：0.1 m。
 *
 * 块段边界由同一个划分程序产出，共享边坐标通常完全一致；但不同来源（CSV 导入 /
 * 剖面圈定 / 手工微调）会带 1e-3 量级的差。0.1 m 足以吸收这些差，
 * 又远小于最短块段边（几十米量级），不会把两条真边误判成同一条。
 */
const QUANT = 10

function qkey(p: Point2): string {
  return `${Math.round(p[0] * QUANT)},${Math.round(p[1] * QUANT)}`
}

/** 无向边键：两个方向的同一对端点必须得到同一个 key。 */
function edgeKey(a: Point2, b: Point2): string {
  const ka = qkey(a)
  const kb = qkey(b)
  return ka < kb ? `${ka}|${kb}` : `${kb}|${ka}`
}

/** 建立"边 → 占用它的块段"索引。必须先对全量块段建一次，再逐块取几何。 */
export function buildEdgeIndex(specs: PrismSpec[]): EdgeIndex {
  const map = new Map<string, EdgeOwner[]>()
  let total = 0
  for (let idx = 0; idx < specs.length; idx++) {
    const s = specs[idx]
    const n = s.ring.length
    for (let i = 0; i < n; i++) {
      const k = edgeKey(s.ring[i], s.ring[(i + 1) % n])
      const owner: EdgeOwner = { idx, base: s.base, top: s.top }
      const arr = map.get(k)
      if (arr) arr.push(owner)
      else map.set(k, [owner])
      total++
    }
  }
  let shared = 0
  for (const arr of map.values()) if (arr.length > 1) shared++
  return { map, sharedEdges: shared, totalEdges: total }
}

export interface PrismBuild {
  /** 顶点池（局部坐标 xyz 交错）。同一块的同一位置只出现一次。 */
  positions: number[]
  /** 三角形索引（每 3 个一组，逆时针朝外） */
  indices: number[]
  /** 顶点键（与 positions 等长，供跨块合并；含局部 y，即"同一高程层的同一点"） */
  vertexKeys: string[]
  /** 外轮廓边：顶点索引对（每 2 个一组）。共边一条都不在这里。 */
  outlineEdges: number[]
  /** 被判定为内部面而删除的侧墙条数 */
  removedSides: number
  /**
   * 因面积过小被丢弃的退化面数。
   *
   * 数据里出现近重合点（南坪有一对相距 1.4 mm）时三角化会切出零面积面，
   * 这种面看不见，但会让法线变成 NaN、让拾取时中时不中，所以直接丢掉。
   * 正常情况下应为 0；不为 0 说明边界数据需要清理，值得记一笔。
   */
  droppedFaces: number
}

const EMPTY: PrismBuild = { positions: [], indices: [], vertexKeys: [], outlineEdges: [], removedSides: 0, droppedFaces: 0 }

/**
 * 去掉环上**近重合**的相邻点（阈值 0.05 m）。
 *
 * 南坪真实边界里就有一对：`(2089.469, 4798.055)` 与 `(2089.47, 4798.054)`，
 * 相距 1.4 mm。三角化会给这种"几乎同点"切出零面积三角形——562 个面里有 120 个
 * 是这么来的（21%）。后果不是"少一块"，而是：
 *   · 法线由叉积归一化得到，零长度的叉积 → NaN 或随机方向，棱上出现闪烁的黑斑；
 *   · 射线拾取在这种面上判定不稳定，点块段会"点不中"或点到隔壁块。
 *
 * 阈值取 0.05 m 而不是更大：边索引按 0.1 m 量化，去重阈值超过半个量化步长
 * 就有机会把两条**真的**相邻边合成一条，反而让跨块共边对不上。
 */
function dedupeRing(ring: Point2[], tol = 0.05): Point2[] {
  const out: Point2[] = []
  for (const p of ring) {
    const last = out[out.length - 1]
    if (!last || Math.hypot(p[0] - last[0], p[1] - last[1]) > tol) out.push(p)
  }
  if (out.length > 1) {
    const a = out[0]
    const b = out[out.length - 1]
    if (Math.hypot(a[0] - b[0], a[1] - b[1]) <= tol) out.pop()
  }
  return out
}

/**
 * 建一块棱柱。
 *
 * 顶点**共享**（索引化）：同一块内，顶面三角形、底面三角形、侧壁共用同一批顶点。
 * 这样 `computeVertexNormals` 得到的是顶点法线，边缘不再是 90° 硬折角。
 * "硬棱"这件事由另一条路保证——档 1 的边界线只画外轮廓。
 */
export function buildPrismGeometry(
  spec: PrismSpec,
  selfIdx: number,
  index: EdgeIndex,
  frame: { origin: { e: number; n: number } },
  tol = 0.01,
): PrismBuild {
  const { ring: rawRing, base, top } = spec
  const height = top - base
  const ox = frame.origin.e
  const on = frame.origin.n

  if (rawRing.length < 3 || !(height > 0)) return EMPTY
  const area = signedArea(rawRing)
  // 退化环（面积 0）三角化必崩，且画出来只是一条线，不如不画
  if (!Number.isFinite(area) || Math.abs(area) < 1e-9) return EMPTY

  // 先去近重合点，再统一成 CCW：
  // 去重要在定方向之后（reverse 不改变相邻关系，顺序上都行，但先定方向少一次拷贝）
  const ring = dedupeRing(area < 0 ? [...rawRing].reverse() : rawRing)
  if (ring.length < 3) return EMPTY

  const positions: number[] = []
  const vertexKeys: string[] = []
  const vmap = new Map<string, number>()
  const indices: number[] = []

  const vert = (x: number, y: number, z: number): number => {
    const k = `${Math.round(x * QUANT)}|${Math.round(y * QUANT)}|${Math.round(z * QUANT)}`
    const hit = vmap.get(k)
    if (hit !== undefined) return hit
    const i = positions.length / 3
    positions.push(x, y, z)
    vertexKeys.push(k)
    vmap.set(k, i)
    return i
  }

  /* 顶面 / 底面 */
  const pts = ring.map(([e, n]) => new THREE.Vector2(e - ox, n - on))
  const tris = THREE.ShapeUtils.triangulateShape(pts, [])

  /** 2D 三角形面积，用来拦"零面积面"——叉积为零时长度的归一化会给出 NaN 法线。 */
  const area2 = (a: THREE.Vector2, b: THREE.Vector2, c: THREE.Vector2): number =>
    Math.abs((b.x - a.x) * (c.y - a.y) - (b.y - a.y) * (c.x - a.x)) / 2

  let dropped = 0
  for (const [i0, i1, i2] of tris) {
    const p0 = pts[i0]
    const p1 = pts[i1]
    const p2 = pts[i2]
    // 1 mm² 以下不要：看不见，但会产生 NaN 法线与不稳定的拾取
    if (area2(p0, p1, p2) < 1e-6) {
      dropped++
      continue
    }    // 顶面朝上：2D 的 (x, y) 映射到 3D 的 (x, h, -y) 时手性翻转，
    // CCW 的 (0,1,2) 在 3D 中法线 +y（推导见 wkt.ts 的坐标约定）
    indices.push(vert(p0.x, height, -p0.y), vert(p1.x, height, -p1.y), vert(p2.x, height, -p2.y))
    // 底面朝下：同一组点反向绕序
    indices.push(vert(p0.x, 0, -p0.y), vert(p2.x, 0, -p2.y), vert(p1.x, 0, -p1.y))
  }

  /* 侧壁 */
  let removedSides = 0
  const outlineEdges: number[] = []
  const n = ring.length

  for (let i = 0; i < n; i++) {
    const a = ring[i]
    const b = ring[(i + 1) % n]
    const ax = a[0] - ox
    const az = -(a[1] - on)
    const bx = b[0] - ox
    const bz = -(b[1] - on)

    const owners = index.map.get(edgeKey(a, b)) ?? []
    const others = owners.filter((o) => o.idx !== selfIdx)
    const isOuter = others.length === 0

    if (!isOuter && others.some((o) => o.base <= base + tol && o.top >= top - tol)) {
      // 整条侧墙都埋在邻居里 → 内部面，删
      removedSides++
      continue
    }

    const a0 = vert(ax, 0, az)
    const b0 = vert(bx, 0, bz)
    const b1 = vert(bx, height, bz)
    const a1 = vert(ax, height, az)
    // 环 CCW（俯视看是顺时针，因为 z 取了负）→ 这个绕序给出朝外的法线
    indices.push(a0, b0, b1, a0, b1, a1)

    if (isOuter) outlineEdges.push(a0, b0, a1, b1)
  }

  return { positions, indices, vertexKeys, outlineEdges, removedSides, droppedFaces: dropped }
}

/** 由顶点数组 + 索引装一个 BufferGeometry（顶点法线）。平滑后的几何也走这里。 */
export function geometryFrom(positions: number[], indices: number[]): THREE.BufferGeometry {
  const g = new THREE.BufferGeometry()
  g.setAttribute('position', new THREE.Float32BufferAttribute(positions, 3))
  g.setIndex(indices)
  g.computeVertexNormals()
  g.computeBoundingSphere()
  return g
}

/** 由顶点池 + 索引装一个 BufferGeometry（顶点法线）。 */
export function toGeometry(build: PrismBuild): THREE.BufferGeometry {
  return geometryFrom(build.positions, build.indices)
}

/**
 * 外轮廓线段的坐标（成对顶点），可选传入平滑后的位置。
 * 平滑后坐标变了，但拓扑没变，所以按索引重取即可——不能复用平滑前的坐标。
 */
export function outlinePositions(build: PrismBuild, positions: number[] = build.positions): number[] {
  const out: number[] = []
  for (const vi of build.outlineEdges) {
    out.push(positions[vi * 3], positions[vi * 3 + 1], positions[vi * 3 + 2])
  }
  return out
}
