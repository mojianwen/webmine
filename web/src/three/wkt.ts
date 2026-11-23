/**
 * WKT 解析（只覆盖本项目实际用到的两种几何）
 *
 * 为什么不引第三方 WKT 库：我们只需要 LINESTRING / POLYGON 的**平面坐标对**，
 * 而 `wkx`、`wellknown` 这类库会把整个 OGC 几何体系（Multi*、GEOMETRYCOLLECTION、
 * 带洞多边形、SRID…）一起拉进来（gzip 后仍有几十 kB），而我们一条都用不上。
 * 这里 60 行覆盖全部现状，且行为可被单测完全钉住。
 *
 * 本项目实际的数据形状（后端 `ST_AsText` 的输出）：
 *   - 断面位置线：`LINESTRING(500000 3200000 0,500300 3200000 0)`  —— 三维，Z 恒为 0
 *   - 断面轮廓：  `POLYGON((0 0 0,10 0 0,12 6 0,0 6 0,0 0 0))`    —— 三维，**第三位恒为 0**
 *
 * 注意第三位不是高程！轮廓的高程是第二个数字 V。这一点写在这里，是因为
 * 「看到三个数就当成 XYZ」几乎必错，而错出来的样子（墙整体沉到 Z=0）很容易被
 * 误认为"数据没高程"。
 */

/** 平面坐标对：x=第一个数（断面局部是 U / 世界是 E），y=第二个数（局部是 V / 世界是 N）。 */
export type Point2 = [number, number]

/** 去掉可能存在的 `SRID=0;` 前缀。 */
function stripSRID(wkt: string): string {
  const i = wkt.indexOf(';')
  return i >= 0 && /^\s*SRID\s*=/i.test(wkt) ? wkt.slice(i + 1) : wkt
}

/** 取最外层括号之间的内容（`POLYGON((a,b))` → `(a,b)`，`LINESTRING(a,b)` → `a,b`）。 */
function outerBody(wkt: string): string {
  const open = wkt.indexOf('(')
  if (open < 0) return ''
  let depth = 0
  for (let i = open; i < wkt.length; i++) {
    if (wkt[i] === '(') depth++
    else if (wkt[i] === ')') {
      depth--
      if (depth === 0) return wkt.slice(open + 1, i)
    }
  }
  return ''
}

/** 取第一个环（`(a,b),(c,d)` → `a,b`）；本身就是 `a,b` 时原样返回。 */
function firstRing(body: string): string {
  const t = body.trim()
  if (!t.startsWith('(')) return t
  let depth = 0
  for (let i = 0; i < t.length; i++) {
    if (t[i] === '(') depth++
    else if (t[i] === ')') {
      depth--
      if (depth === 0) return t.slice(1, i)
    }
  }
  return t
}

/** `"1 2 3"` → `[1, 2]`；第三位（本项目恒为 0 的占位）丢弃。 */
function parseTuple(tuple: string): Point2 | null {
  const parts = tuple.trim().split(/\s+/)
  if (parts.length < 2) return null
  const x = Number(parts[0])
  const y = Number(parts[1])
  if (!Number.isFinite(x) || !Number.isFinite(y)) return null
  return [x, y]
}

/**
 * 解析出**第一组**坐标（LINESTRING 的全部点 / POLYGON 的外环）。
 *
 * 多边形内环（洞）直接忽略：本项目的断面轮廓不用洞（夹石是独立的一条 waste 轮廓，
 * 不是 ore 的洞），忽略它不会丢数据；真出现洞时，宁可在三维里少画一块内环，
 * 也不要把内外环混成一条自交的折线（那会渲染成破面）。
 */
export function parseWKT(wkt: string): Point2[] {
  if (!wkt || typeof wkt !== 'string') return []
  const body = outerBody(stripSRID(wkt))
  if (!body.trim()) return []
  const ring = firstRing(body)
  const out: Point2[] = []
  for (const tuple of ring.split(',')) {
    const p = parseTuple(tuple)
    if (p) out.push(p)
  }
  return out
}

/** 去掉首尾重复点（WKT 多边形是闭合环，首尾同点会让三角化成退化三角形）。 */
export function dropClosingPoint(points: Point2[]): Point2[] {
  if (points.length < 2) return points
  const a = points[0]
  const b = points[points.length - 1]
  return a[0] === b[0] && a[1] === b[1] ? points.slice(0, -1) : points
}

/**
 * 多边形有向面积（shoelace / 2）。
 *
 * 正负号表示环的方向（逆时针为正）。三维里用它判断"轮廓点序是否需要翻转"，
 * 以及作为"三角化没算错"的对照量——三角化后的三角形面积之和必须等于它。
 */
export function signedArea(points: Point2[]): number {
  const n = points.length
  if (n < 3) return 0
  let s = 0
  for (let i = 0; i < n; i++) {
    const [x1, y1] = points[i]
    const [x2, y2] = points[(i + 1) % n]
    s += x1 * y2 - x2 * y1
  }
  return s / 2
}

/** 环是否自交（O(n²) 线段相交检测；断面轮廓顶点在几十个量级，够用）。 */
export function isSelfIntersecting(points: Point2[]): boolean {
  const n = points.length
  if (n < 4) return false
  for (let i = 0; i < n; i++) {
    const a1 = points[i]
    const a2 = points[(i + 1) % n]
    for (let j = i + 1; j < n; j++) {
      // 相邻边共享端点，跳过；首尾边也是相邻
      if (j === i || (j + 1) % n === i || (i + 1) % n === j) continue
      if (segmentsCross(a1, a2, points[j], points[(j + 1) % n])) return true
    }
  }
  return false
}

function cross(o: Point2, a: Point2, b: Point2): number {
  return (a[0] - o[0]) * (b[1] - o[1]) - (a[1] - o[1]) * (b[0] - o[0])
}

function segmentsCross(p1: Point2, p2: Point2, p3: Point2, p4: Point2): boolean {
  const d1 = cross(p3, p4, p1)
  const d2 = cross(p3, p4, p2)
  const d3 = cross(p1, p2, p3)
  const d4 = cross(p1, p2, p4)
  return ((d1 > 0) !== (d2 > 0)) && ((d3 > 0) !== (d4 > 0))
}
