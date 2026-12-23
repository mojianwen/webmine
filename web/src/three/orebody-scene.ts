/**
 * 矿体展示场景（M3「地形与钻孔、块段同场景套合」的展示级实现）
 *
 * 与 block-prism.ts 的分工，别混淆：
 *   · block-prism = **作业图**。按中段标高叠放、只给三类离散色、专标"重叠"，
 *     用途是让地质人员发现错（同一块矿算两遍、标高挂错）。
 *   · 本模块 = **展示图**。矿体按品位连续着色，和地形、钻孔一起放在**真实空间位置**，
 *     用途是让人一眼看懂"这块矿在哪、多富、有多少"。给客户/评审看的就是这张。
 *
 * 三条不能错的约定（错了不报错，只是图悄悄失真）：
 *
 *   ① **必须统一局部原点**。dtm-surface 以自己顶点均值为原点、block-prism 以自己的
 *      块段中心为原点。把几个 group 直接 add 进同一个 scene，彼此会错开几百米——
 *      看起来就是"钻孔浮在矿体旁边"，而这种错很容易被当成"数据有问题"。
 *      这里统一建一个 frame，其余图层按**原点差**整体平移补偿（frame 之间只差平移，
 *      没有旋转缩放，所以一次 position.set 就够）。
 *
 *   ② **品位色标与 min/max 必须同源、并写在图例上**。颜色由 grade-scale.ts 统一给，
 *      区间取本次数据实际范围。换一份数据不写范围，两个 2.5 会显示成两种颜色，
 *      看图的人没有任何办法发现。
 *
 *   ③ **失格计算不上品位色**（calcValid=false）。它照样有数字，但它算的是"上一版
 *      图形的矿"，把它按品位涂成红色等于把作废结论当结论展示。统一走灰色 + 图例提示。
 *
 * 与后端的关系：厚度、品位、吨位全部取后端已算好的值，这里一格都不乘、不推。
 */

import * as THREE from 'three'
import { buildDtmSurface, suggestContourInterval, type DtmMeshData, type DtmSurfaceScene } from './dtm-surface'
import { makeFrame, type LocalFrame } from './frame'
import { gradeColor } from './grade-scale'
import { buildEdgeIndex, buildPrismGeometry, geometryFrom, outlinePositions, type PrismBuild, type PrismSpec } from './orebody-prism'
import { smoothOrebody, type SmoothOptions, type SmoothResult } from './orebody-smooth'
import { makeLabel } from './viewer'
import { dropClosingPoint, parseWKT, type Point2 } from './wkt'

/** 一块矿体的展示原料（字段与 api/reserve.ts 的 BlockPrism 对齐，组件可直接透传）。 */
export interface OrebodyBlockInput {
  id: number
  blockNo: string
  /** 世界坐标 WKT（POLYGON） */
  boundary: string
  reserveCategory: string
  levelCode?: string
  /** 底板高程；null = 没回填过（进未定位层，不猜标高） */
  floorElevation: number | null
  levelElevation: number | null
  /** 竖直厚度；null = 没算过，只画轮廓 */
  thicknessVertical: number | null
  tonnage: number | null
  grades: Record<string, number>
  /** 最近一次计算是否有效；null = 没算过 */
  calcValid: boolean | null
  overlaps: number[]
}

/** 钻孔孔口（展示级只放孔口标记，不画推测轨迹）。 */
export interface OrebodyHoleInput {
  holeNo: string
  e: number
  n: number
  z: number
  depthMax: number
}

export interface OrebodySceneInput {
  blocks: OrebodyBlockInput[]
  /** 可选地形网格（原始工程坐标）；没传就只画矿体 */
  terrain?: DtmMeshData | null
  /** 可选钻孔孔口 */
  holes?: OrebodyHoleInput[]
  /** 着色元素；空串 = 按储量类别着色 */
  element?: string
  /** 是否给块段挂编号（>40 块自动关，否则糊成一片） */
  labels?: boolean
  /**
   * 是否给钻孔孔口挂孔号（默认 ≤30 孔时挂）。
   *
   * 单独留一个开关是因为挂标签要走 canvas 画文字：jsdom 里没有 2D 上下文，
   * 单测必须能关掉它，否则测"孔口过滤"时会被"画布建不出来"打断。
   */
  holeLabels?: boolean
  /**
   * 是否对矿体外表面做平滑（默认 true）。
   *
   * 关掉等于回到「档 1」：每个块段是硬棱棱柱，块与块之间是台阶。
   * 打开后走 Taubin 平滑 + 中点细分，观感接近连续矿体，但**曲面不再等于计算边界**——
   * 顶面会离开原始底板/厚度对应的高程，所以界面上必须能切回原始视图，
   * 并且不能拿这张图去量厚度。
   */
  smooth?: boolean
  /** 平滑参数；只在 smooth=true 时生效 */
  smoothOptions?: SmoothOptions
}

export type OrebodyColorMode = 'category' | 'grade'

export interface OrebodyFilters {
  /** 保留的储量类别；null = 全部 */
  categories: string[] | null
  /** 着色模式 */
  mode: OrebodyColorMode
  /** 着色元素（grade 模式用） */
  element: string
  /** 只看失格计算 */
  invalidOnly: boolean
}

export interface OrebodyPick {
  blockId: number
  blockNo: string
  category: string
  levelCode: string
  /** 底板高程（棱柱起算面） */
  elevation: number
  thickness: number | null
  tonnage: number | null
  /** 当前着色元素的品位；没有则为 null */
  grade: number | null
  /** 该块所有元素品位（拾取卡展开用） */
  grades: Record<string, number>
  calcValid: boolean | null
  overlaps: number[]
}

export interface OrebodyStats {
  blockCount: number
  /** 成功挤出成体的块数 */
  prismCount: number
  /**
   * 判定为「内部面」而删掉的侧墙条数。
   *
   * 相邻块段共边时，两侧各有一片墙贴在矿体内部。它们从外面看不见（实体化之后），
   * 但会白白吃掉一半侧面的三角形，且在半透明/透视时糊成一片。
   * 只有**被邻居完全覆盖**的才删——部分重叠的留着，否则台阶处会穿孔。
   */
  sidesRemoved: number
  /** 只画了轮廓（无厚度）的块数 */
  outlineOnlyCount: number
  missingThicknessCount: number
  /** 既无底板高程也无中段标高的块数 */
  unlocatedCount: number
  /** 最近一次计算失格的块数 */
  invalidCount: number
  overlapPairCount: number
  /** 有效计算的吨位之和 */
  tonnage: number
  /** 当前着色元素的品位范围（grade 模式下颜色以此归一） */
  gradeMin: number
  gradeMax: number
  /** 按吨位加权的平均品位（grade 模式）；无数据为 null */
  avgGrade: number | null
  terrainFaceCount: number
  /** 实际画出的钻孔孔口数 */
  holeCount: number
  /** 孔口**没有画出来**的钻孔数：坐标缺失，或不在本次块段所在范围（混了两套坐标的数据） */
  holeSkipped: number
  /**
   * 地形因与块段不在同一坐标范围而**未被采用**。
   *
   * 这不是异常，是数据事实：QA/演示数据常用 (500000, 3200000) 这类占位坐标，
   * 而真实 DTM 是矿山实测坐标，两者可能相差几百公里。硬叠上去会把包围盒撑到
   * 百万米量级——相机被拉到极远，结果**整张图什么都看不见**，
   * 而 HUD 上的数字样样正常，最难查。
   */
  terrainSkipped: boolean
  /** 地形与块段的水平中心距（米）；terrainSkipped 时说明差多远 */
  terrainAwayMetres: number
  /** 是否对矿体做了平滑。true = 画的是示意曲面，不是计算边界 */
  smoothed: boolean
  /** 平滑后的三角形数（含细分）；未平滑时为 0 */
  smoothTriangleCount: number
  /** 平滑时连接的竖直接缝边数（跨块台阶被磨平的地方） */
  smoothSeamEdges: number
  /** 平滑造成的单顶点最大位移（米）。这个数越大，图与数据差得越远 */
  smoothMaxShift: number
}

export interface OrebodyScene {
  group: THREE.Group
  /** 全部可见内容（地形 + 钻孔 + 矿体）的包围盒 */
  box: THREE.Box3
  /**
   * **只含矿体**的包围盒。
   *
   * 为什么要单独给：钻孔孔口的散布范围常比矿体大好几倍（本机实测 445 m vs 90 m），
   * 用整体 box 取景时矿体会缩成画面中间一小条——"图能看，但看不清矿"。
   * 页面提供「聚焦矿体」按钮，用这个 box。
   */
  blockBox: THREE.Box3
  frame: LocalFrame
  /** 地形子场景（可继续 setContourInterval / setClip）；没传地形时为 null */
  terrain: DtmSurfaceScene | null
  stats: OrebodyStats
  /**
   * 一次性应用全部筛选与着色。
   *
   * 刻意不给 setCategoryVisible / setColorMode 这类分开的方法：改颜色要遍历所有
   * 材质、改可见性也要遍历，分开调用必然互相覆盖（先按类别筛掉、再改色把它全打开）。
   * 见 block-prism.ts 的同一条教训。
   */
  setFilters(f: OrebodyFilters): void
  highlight(blockId: number | null): void
  dispose(): void
}

/** 储量类别配色（与 block-prism / lib/reserve.ts 的标签一一对应，但展示图更亮更透）。 */
const CATEGORY_COLOR: Record<string, number> = {
  measured: 0x22d3ee,
  indicated: 0xa78bfa,
  inferred: 0x94a3b8,
}
/** 无厚度只有轮廓时的颜色（虚线）。 */
const OUTLINE_COLOR = 0x64748b
/** 失格计算：中性灰，绝不参与品位色。 */
const INVALID_COLOR = 0x475569
/** 未定位（没有高程）：暗黄。 */
const UNLOCATED_COLOR = 0xb45309

/**
 * 展示图默认**实体化**：正常块不透明、写深度。
 *
 * 早期这里沿用作业图的半透明（0.42）。后果是"32 个透亮的箱子叠在一起"：
 * 前面的块遮不住后面的块，任何角度都看不到连续外表面，只能看到一堆独立外框——
 * 这正是"像砖堆"的另一半原因。作业图需要"看得进去"（要数清块、要发现重叠），
 * 展示图不需要；展示图要回答的是"这坨矿长什么样"。
 *
 * 失格与未定位仍然半透明：它们本来就该"虚"，涂实了等于把作废结论当结论展示。
 */
const OPACITY_SOLID = 1
const OPACITY_INVALID = 0.3
const OPACITY_UNLOCATED = 0.22

interface BlockEntry {
  input: OrebodyBlockInput
  group: THREE.Group
  mesh: THREE.Mesh | null
  /** 该块矿体外轮廓线的材质（随块色变暗，切色/筛选时同步） */
  outlineMat: THREE.LineBasicMaterial | null
  /** 无厚度块的虚线轮廓（固定灰，不跟着着色走） */
  dashed: THREE.Line | null
  label: THREE.Sprite | null
}

/**
 * 块段边界的水平范围（原始工程坐标）。
 *
 * 同时用来做两件事：定局部原点、判断地形跟块段是不是同一片地方。
 * 取**所有边界点的均值**而不是"第一块的中心"：块段按块段号排序，第一块常在矿区
 * 最西南角，拿它当原点会让整片矿落在 +X/+Z 象限，旋转时轨道中心偏得很远。
 */
interface WorldBounds {
  minE: number
  maxE: number
  minN: number
  maxN: number
  count: number
}

function boundsOfBlocks(blocks: OrebodyBlockInput[]): WorldBounds | null {
  let minE = Infinity
  let maxE = -Infinity
  let minN = Infinity
  let maxN = -Infinity
  let count = 0
  for (const b of blocks) {
    const ring = dropClosingPoint(parseWKT(b.boundary))
    for (const [e, n] of ring) {
      if (!Number.isFinite(e) || !Number.isFinite(n)) continue
      if (e < minE) minE = e
      if (e > maxE) maxE = e
      if (n < minN) minN = n
      if (n > maxN) maxN = n
      count++
    }
  }
  return count > 0 ? { minE, maxE, minN, maxN, count } : null
}

function boundsOfVertices(v: [number, number, number][]): WorldBounds | null {
  let minE = Infinity
  let maxE = -Infinity
  let minN = Infinity
  let maxN = -Infinity
  let count = 0
  for (const p of v) {
    const [e, n] = p
    if (!Number.isFinite(e) || !Number.isFinite(n)) continue
    if (e < minE) minE = e
    if (e > maxE) maxE = e
    if (n < minN) minN = n
    if (n > maxN) maxN = n
    count++
  }
  return count > 0 ? { minE, maxE, minN, maxN, count } : null
}

/**
 * 地形和块段是否在同一片地方。
 *
 * 容差取「两者跨度的 3 倍」与 3000 m 的较大者：矿区尺度通常几百米到几公里，
 * 3 倍跨度足够容纳"地形比块段范围大一圈"的正常情况，又挡得住"差几百公里"。
 *
 * 为什么要判：QA/演示数据用 (500000, 3200000) 这类占位坐标，真实 DTM 用实测坐标，
 * 直接叠上去包围盒会撑到百万米，相机被拉到极远 → **整张图空白但 HUD 数字全对**。
 */
function terrainCompatible(blocks: WorldBounds, terrain: WorldBounds): { ok: boolean; awayMetres: number } {
  const bSpan = Math.max(blocks.maxE - blocks.minE, blocks.maxN - blocks.minN)
  const tSpan = Math.max(terrain.maxE - terrain.minE, terrain.maxN - terrain.minN)
  const bE = (blocks.minE + blocks.maxE) / 2
  const bN = (blocks.minN + blocks.maxN) / 2
  const tE = (terrain.minE + terrain.maxE) / 2
  const tN = (terrain.minN + terrain.maxN) / 2
  const away = Math.hypot(bE - tE, bN - tN)
  const tol = Math.max(bSpan * 3, tSpan * 3, 3000)
  return { ok: away <= tol, awayMetres: away }
}

/** 把子场景的 group 平移到主 frame 下（两个 frame 只差平移，没有旋转缩放）。 */
function rebase(group: THREE.Group, from: LocalFrame, to: LocalFrame): void {
  const o = to.toScene(from.origin)
  group.position.set(o.x, o.y, o.z)
}

export function buildOrebodyScene(input: OrebodySceneInput): OrebodyScene {
  const blocks = input.blocks ?? []
  const terrainData = input.terrain ?? null
  const holes = input.holes ?? []

  const group = new THREE.Group()
  group.name = 'orebody'
  const disposables: { dispose(): void }[] = []

  const bBounds = boundsOfBlocks(blocks)
  const tBounds = terrainData ? boundsOfVertices(terrainData.vertices) : null
  // 有块段就以块段中心为原点；只有地形时退到地形中心
  const originE = bBounds ? (bBounds.minE + bBounds.maxE) / 2 : (tBounds ? (tBounds.minE + tBounds.maxE) / 2 : 0)
  const originN = bBounds ? (bBounds.minN + bBounds.maxN) / 2 : (tBounds ? (tBounds.minN + tBounds.maxN) / 2 : 0)
  // z 原点固定取 0：块段几何本身就有 1000 m 量级的高程，但每块只有几十米高，
  // 减不减 z 对精度没有影响；取 0 可以让"棱柱起算面 = 底板高程"直接读，少一层换算。
  const frame = makeFrame([{ e: originE, n: originN, z: 0 }])

  const stats: OrebodyStats = {
    blockCount: blocks.length,
    prismCount: 0,
    sidesRemoved: 0,
    outlineOnlyCount: 0,
    missingThicknessCount: 0,
    unlocatedCount: 0,
    invalidCount: 0,
    overlapPairCount: 0,
    tonnage: 0,
    gradeMin: Number.POSITIVE_INFINITY,
    gradeMax: Number.NEGATIVE_INFINITY,
    avgGrade: null,
    terrainFaceCount: 0,
    holeCount: 0,
    holeSkipped: 0,
    terrainSkipped: false,
    terrainAwayMetres: 0,
    smoothed: false,
    smoothTriangleCount: 0,
    smoothSeamEdges: 0,
    smoothMaxShift: 0,
  }

  /* ===== 1) 地形（可选）：先建，作为空间参照 ===== */
  let terrain: DtmSurfaceScene | null = null
  if (terrainData && terrainData.vertices.length && terrainData.faces.length && tBounds) {
    const chk = bBounds ? terrainCompatible(bBounds, tBounds) : { ok: true, awayMetres: 0 }
    stats.terrainAwayMetres = chk.awayMetres
    if (!chk.ok) {
      // 不配套就不画。叠上去的后果不是"位置偏一点"，而是整张图什么都看不见。
      stats.terrainSkipped = true
    } else {
      const zs = terrainData.vertices.map((v) => v[2])
      const zMin = Math.min(...zs)
      const zMax = Math.max(...zs)
      terrain = buildDtmSurface(terrainData, {
        // 展示图地形要透一点，否则会把下面的矿体挡住
        opacity: 0.55,
        contourInterval: suggestContourInterval(zMin, zMax),
      })
      rebase(terrain.group, terrain.frame, frame)
      group.add(terrain.group)
      stats.terrainFaceCount = terrainData.faces.length
    }
  }

  /* ===== 2) 钻孔孔口（可选）：一次列表数据，不画推测轨迹 ===== */
  let holeGroup: THREE.Group | null = null
  if (holes.length) {
    const built = buildCollarMarks(holes, frame, bBounds, disposables, input.holeLabels)
    stats.holeCount = built.drawn
    stats.holeSkipped = built.skipped
    holeGroup = built.group
    if (built.drawn) group.add(holeGroup)
  }

  /* ===== 3) 块段矿体 ===== */
  const entries: BlockEntry[] = []
  const labelsOn = input.labels ?? blocks.length <= 40
  const element = input.element ?? ''
  const overlapPairs = new Set<string>()
  let weightedGrade = 0
  let weightedTonnage = 0

  // 3.1 预处理（第一遍）：先把能成体的块挑出来，建"边 → 占用块段"索引。
  //     必须两遍才能删内部面——单遍走到第 3 块时，还不知道后面有没有块贴着它。
  interface Prepared {
    input: OrebodyBlockInput
    ring: Point2[]
    elevation: number | null
    hasElev: boolean
    thickness: number | null
    hasThickness: boolean
    invalid: boolean
    grade: number | undefined
  }
  const prepared: Prepared[] = []
  const specs: PrismSpec[] = []
  const specIndex = new Map<number, number>()

  for (const b of blocks) {
    const ring = dropClosingPoint(parseWKT(b.boundary))
    if (ring.length < 3) {
      // 边界坏掉的块段直接跳过：画一个"看起来像矿"的假多边形比不画危险得多
      continue
    }
    const elevation = b.floorElevation ?? b.levelElevation
    const hasElev = elevation !== null && Number.isFinite(elevation)
    const thickness = b.thicknessVertical
    const hasThickness = thickness !== null && Number.isFinite(thickness) && thickness > 0
    prepared.push({
      input: b,
      ring,
      elevation: hasElev ? (elevation as number) : null,
      hasElev,
      thickness: hasThickness ? (thickness as number) : null,
      hasThickness,
      invalid: b.calcValid === false,
      grade: element ? b.grades[element] : undefined,
    })
    if (hasElev && hasThickness) {
      specIndex.set(b.id, specs.length)
      specs.push({
        ring,
        base: elevation as number,
        top: (elevation as number) + (thickness as number),
      })
    }
  }

  const edgeIndex = buildEdgeIndex(specs)

  // 3.1.5 先把全部棱柱建出来。
  //   平滑必须看到**整座矿体**的拓扑：块与块之间的台阶是靠"同平面位置、不同高程"的
  //   顶点互相拉扯才抹平的，边建边平滑只会得到 32 个各自磨圆的块，台阶一个不少。
  const builds: PrismBuild[] = specs.map((s, i) => buildPrismGeometry(s, i, edgeIndex, frame))

  // 3.1.6 整体平滑（可选）。失败（全是退化环/顶点数为 0）时静默回退到原始几何。
  const wantSmooth = input.smooth !== false
  let smoothBlocks: SmoothResult['blocks'] | null = null
  if (wantSmooth && builds.length) {
    const res = smoothOrebody(specs, builds, frame, input.smoothOptions)
    if (res.vertexCount > 0) {
      smoothBlocks = res.blocks
      stats.smoothed = true
      stats.smoothTriangleCount = res.triangleCount
      stats.smoothSeamEdges = res.seamEdges
      stats.smoothMaxShift = res.maxShift
    }
  }

  // 3.2 逐块建体
  for (const it of prepared) {
    const b = it.input
    const { ring, hasElev, hasThickness, invalid } = it
    const elevation = it.elevation

    if (!hasElev) stats.unlocatedCount++
    if (!hasThickness) stats.missingThicknessCount++
    if (invalid) stats.invalidCount++
    if (b.calcValid === true && b.tonnage !== null) stats.tonnage += b.tonnage
    const g = it.grade
    if (typeof g === 'number' && Number.isFinite(g) && g > 0) {
      if (g < stats.gradeMin) stats.gradeMin = g
      if (g > stats.gradeMax) stats.gradeMax = g
      if (b.calcValid === true && b.tonnage !== null && b.tonnage > 0) {
        weightedGrade += g * b.tonnage
        weightedTonnage += b.tonnage
      }
    }
    for (const o of b.overlaps) {
      const key = b.id < o ? `${b.id}:${o}` : `${o}:${b.id}`
      overlapPairs.add(key)
    }

    const baseColor = new THREE.Color(
      invalid ? INVALID_COLOR : (CATEGORY_COLOR[b.reserveCategory] ?? CATEGORY_COLOR.inferred),
    )
    const opacity = !hasElev ? OPACITY_UNLOCATED : invalid ? OPACITY_INVALID : OPACITY_SOLID
    const solid = opacity >= 1

    const mat = new THREE.MeshStandardMaterial({
      color: baseColor,
      transparent: !solid,
      opacity,
      // 实体块必须写深度：不写的话前面的块挡不住后面的块，看着仍然是"透亮一堆"。
      // 半透明块反过来不能写，否则会把身后的内容整片抹掉。
      depthWrite: solid,
      side: THREE.DoubleSide,
      metalness: 0.04,
      roughness: 0.82,
      emissive: baseColor.clone(),
      emissiveIntensity: 0.08,
    })
    disposables.push(mat)

    const blockGroup = new THREE.Group()
    blockGroup.name = `ore-${b.blockNo}`
    // frame.origin.z 固定为 0，这里就是"棱柱底面 = 底板高程"
    blockGroup.position.y = hasElev ? (elevation as number) : 0
    blockGroup.userData.blockId = b.id

    let mesh: THREE.Mesh | null = null
    let outlineMat: THREE.LineBasicMaterial | null = null
    let dashed: THREE.Line | null = null

    const specIdx = specIndex.get(b.id)
    const built = specIdx !== undefined ? builds[specIdx] : undefined
    const sm = specIdx !== undefined ? smoothBlocks?.[specIdx] : undefined
    if (hasThickness && hasElev && built && built.positions.length) {
      // 平滑版优先；没有（关掉平滑、或该块平滑后为空）就用原始棱柱
      const useSmoothed = !!sm && sm.indices.length > 0
      const positions = useSmoothed ? sm.positions : built.positions
      const indices = useSmoothed ? sm.indices : built.indices
      const outlineArr = useSmoothed ? sm.outline : outlinePositions(built)

      const builtGeo = geometryFrom(positions, indices)
      disposables.push(builtGeo)

      mesh = new THREE.Mesh(builtGeo, mat)
      blockGroup.add(mesh)
      stats.sidesRemoved += built.removedSides
      stats.prismCount++

      // 矿体边界线：只画"只被一个三角形使用"的边。相邻两块共用的边一条都不画——
      // 那正是"砖缝"的来源，也是整片矿看着像一堆箱子的直接原因。
      if (outlineArr.length) {
        const og = new THREE.BufferGeometry()
        og.setAttribute('position', new THREE.Float32BufferAttribute(outlineArr, 3))
        disposables.push(og)
        outlineMat = new THREE.LineBasicMaterial({
          color: baseColor.clone().multiplyScalar(0.3),
          transparent: true,
          opacity: 0.9,
        })
        disposables.push(outlineMat)
        const oLine = new THREE.LineSegments(og, outlineMat)
        oLine.name = `ore-outline-${b.blockNo}`
        blockGroup.add(oLine)
      }
    } else {
      // 没有厚度（或没有高程）：只画一圈虚线轮廓，明确表示"数据缺失"，不假装成矿体
      const loopPts = ring.map(
        ([e, n]) => new THREE.Vector3(e - frame.origin.e, 0, -(n - frame.origin.n)),
      )
      const geo = new THREE.BufferGeometry().setFromPoints([...loopPts, loopPts[0]])
      disposables.push(geo)
      const lmat = new THREE.LineDashedMaterial({
        color: OUTLINE_COLOR,
        dashSize: 4,
        gapSize: 3,
        transparent: true,
        opacity: 0.85,
      })
      disposables.push(lmat)
      dashed = new THREE.Line(geo, lmat)
      dashed.computeLineDistances()
      blockGroup.add(dashed)
      stats.outlineOnlyCount++
    }

    let label: THREE.Sprite | null = null
    if (labelsOn && hasElev) {
      label = makeLabel(b.blockNo, { size: 6, color: '#cbd5e1' })
      label.position.set(0, (it.thickness ?? 0) + 8, 0)
      blockGroup.add(label)
    }

    // 拾取信息挂在 group 上（射线命中子对象后向上找），与 block-prism 同约定
    const pick: OrebodyPick = {
      blockId: b.id,
      blockNo: b.blockNo,
      category: b.reserveCategory,
      levelCode: b.levelCode || (b.floorElevation !== null ? '底板高程' : '未定位'),
      elevation: hasElev ? (elevation as number) : 0,
      thickness: it.thickness,
      tonnage: b.tonnage,
      grade: typeof g === 'number' && Number.isFinite(g) ? g : null,
      grades: { ...b.grades },
      calcValid: b.calcValid,
      overlaps: b.overlaps,
    }
    blockGroup.userData.pick = pick
    blockGroup.userData.category = b.reserveCategory
    blockGroup.userData.invalid = invalid

    group.add(blockGroup)
    entries.push({ input: b, group: blockGroup, mesh, outlineMat, dashed, label })
  }

  stats.overlapPairCount = overlapPairs.size
  if (stats.gradeMin === Number.POSITIVE_INFINITY) stats.gradeMin = 0
  if (stats.gradeMax === Number.NEGATIVE_INFINITY) stats.gradeMax = 0
  if (weightedTonnage > 0) stats.avgGrade = weightedGrade / weightedTonnage

  const box = new THREE.Box3().setFromObject(group)
  // 只含矿体的取景框（见 OrebodyScene.blockBox 的说明）
  const blockBox = new THREE.Box3()
  for (const it of entries) blockBox.expandByObject(it.group)

  /* ===== 着色与筛选 ===== */

  function colorOf(b: OrebodyBlockInput, f: OrebodyFilters): { color: THREE.Color; opacity: number } {
    const elevation = b.floorElevation ?? b.levelElevation
    if (elevation === null || !Number.isFinite(elevation)) {
      return { color: new THREE.Color(UNLOCATED_COLOR), opacity: OPACITY_UNLOCATED }
    }
    if (b.calcValid === false) {
      return { color: new THREE.Color(INVALID_COLOR), opacity: OPACITY_INVALID }
    }
    if (f.mode === 'grade' && f.element) {
      const g = b.grades[f.element]
      if (typeof g !== 'number' || !Number.isFinite(g)) {
        // 这个元素没化验：走中性灰，不参与色带（塞进 0 会让它看起来像"贫矿"）
        return { color: new THREE.Color(OUTLINE_COLOR), opacity: OPACITY_SOLID }
      }
      const rgb = gradeColor(g, stats.gradeMin, stats.gradeMax)
      return {
        color: new THREE.Color(rgb.r / 255, rgb.g / 255, rgb.b / 255),
        opacity: OPACITY_SOLID,
      }
    }
    return {
      color: new THREE.Color(CATEGORY_COLOR[b.reserveCategory] ?? CATEGORY_COLOR.inferred),
      opacity: OPACITY_SOLID,
    }
  }

  function setFilters(f: OrebodyFilters): void {
    const keep = f.categories
    for (const it of entries) {
      const b = it.input
      const catOK = !keep || keep.includes(b.reserveCategory)
      const invalidOK = !f.invalidOnly || b.calcValid === false
      const visible = catOK && invalidOK
      it.group.visible = visible
      if (!visible) continue

      const { color, opacity } = colorOf(b, f)
      if (it.mesh) {
        const m = it.mesh.material as THREE.MeshStandardMaterial
        m.color.copy(color)
        m.emissive.copy(color)
        m.opacity = opacity
      }
      // 轮廓线跟着块色变暗：切到品位色带时，边界线不能还留着上一轮的绿/紫
      if (it.outlineMat) it.outlineMat.color.copy(color).multiplyScalar(0.3)
    }
  }

  function highlight(blockId: number | null): void {
    for (const it of entries) {
      const hit = blockId !== null && it.input.id === blockId
      const m = it.mesh?.material as THREE.MeshStandardMaterial | undefined
      if (m) {
        // 实体块只提自发光：改 opacity 会把它变透明，看着像"点一下被删了"。
        if (m.transparent) {
          m.opacity = hit ? 0.9 : Number(m.userData.baseOpacity ?? m.opacity)
        }
        m.emissiveIntensity = hit ? 0.5 : 0.08
      }
      if (it.label) it.label.visible = blockId === null || hit
    }
  }

  // 记录初始透明度，highlight 复位时要用（否则越点越透/越点越实）
  for (const it of entries) {
    const m = it.mesh?.material as THREE.MeshStandardMaterial | undefined
    if (m) m.userData.baseOpacity = m.opacity
  }

  function dispose(): void {
    for (const d of disposables) d.dispose()
    terrain?.dispose()
  }

  return {
    group,
    box,
    blockBox,
    frame,
    terrain,
    stats,
    setFilters,
    highlight,
    dispose,
  }
}

/**
 * 钻孔孔口标记：一根短竖标 + 孔号。
 *
 * 为什么**不画推测轨迹**：真实轨迹要逐孔拉 /geo/holes/:id/trajectory（N 次请求），
 * 而展示图上的"示意直线"会被人当成实测轨迹去核对孔深位置——那是最容易被当真的假信息。
 * 短竖标只表达"孔在这个平面位置"，长度固定 30 m 且图例写明，就没有误读空间。
 *
 * **必须过滤掉不落在这片块段上的孔**。实测遇到过一批数据里混了两套坐标：
 * QA 造数孔在 (500000, 3200000)、真实孔在 (2000, 5000)，相差 800 km。
 * 全画上去会把场景包围盒撑到几十万米，相机被拉到极远 → "整张图空白但 HUD 数字全对"。
 * 判定口径与地形一致（块段跨度的 3 倍或 3000 m），并在提醒区说明跳过了几个。
 */
function buildCollarMarks(
  holes: OrebodyHoleInput[],
  frame: LocalFrame,
  bounds: WorldBounds | null,
  disposables: { dispose(): void }[],
  wantLabels?: boolean,
): { group: THREE.Group; drawn: number; skipped: number } {
  const g = new THREE.Group()
  g.name = 'hole-collars'
  const MARK_H = 30 // m：纯视觉标记，不表示孔深

  const bSpan = bounds ? Math.max(bounds.maxE - bounds.minE, bounds.maxN - bounds.minN) : 0
  const tol = Math.max(bSpan * 3, 3000)
  const cE = bounds ? (bounds.minE + bounds.maxE) / 2 : 0
  const cN = bounds ? (bounds.minN + bounds.maxN) / 2 : 0

  const valid = holes.filter((h) => {
    if (!Number.isFinite(h.e) || !Number.isFinite(h.n) || !Number.isFinite(h.z)) return false
    if (h.e === 0 && h.n === 0) return false
    if (!bounds) return true
    return Math.hypot(h.e - cE, h.n - cN) <= tol
  })
  const skipped = holes.length - valid.length

  const positions: number[] = []
  for (const h of valid) {
    const p = frame.toScene({ e: h.e, n: h.n, z: h.z })
    positions.push(p.x, p.y, p.z, p.x, p.y + MARK_H, p.z)
  }
  if (positions.length) {
    const geo = new THREE.BufferGeometry()
    geo.setAttribute('position', new THREE.Float32BufferAttribute(positions, 3))
    disposables.push(geo)
    const mat = new THREE.LineBasicMaterial({ color: 0x64d2ff, transparent: true, opacity: 0.75 })
    disposables.push(mat)
    g.add(new THREE.LineSegments(geo, mat))
  }

  // 孔号标签：孔多了就不挂（同块段号的取舍），避免整屏文字
  const labelsOn = wantLabels ?? valid.length <= 30
  if (labelsOn) {
    for (const h of valid) {
      const p = frame.toScene({ e: h.e, n: h.n, z: h.z })
      const label = makeLabel(h.holeNo, { size: 5, color: '#7dd3fc' })
      label.position.set(p.x, p.y + MARK_H + 4, p.z)
      g.add(label)
    }
  }
  return { group: g, drawn: valid.length, skipped }
}
