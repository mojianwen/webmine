/**
 * 块段棱柱的三维构建（S3 / PG-43）
 *
 * 一句话：**一条块段边界 + 一个中段标高 + 一个垂直厚度 = 一根棱柱。**
 * 把整片块段按中段叠起来，就是地质人员嘴里的"块段体"，也是"重叠 = 同一块矿算两遍"
 * 这件事唯一能一眼看出来的形式。
 *
 * 三条不能错的约定（错了不会报错，只会默默画歪）：
 *
 *   ① **挤出高度用 thickness_vertical**，不是 thickness_used。
 *      竖直挤出必须配垂直厚度；thickness_used 是当年参与体积计算的口径（可能是真厚度
 *      或水平厚度），拿它当高度会画出厚度错 30%~200% 的棱柱，而它看起来和真的没区别。
 *      这个值由后端按"最近一次计算"给，前端不做任何换算。
 *
 *   ② **底板 = 中段标高**，向上挤出。
 *      本系统里中段标高（prj_level.elevation）是运输水平/轨面，也就是该中段的底板；
 *      矿体向上延伸到上中段。这是**显示口径**，不是计算口径——图例上必须写明，
 *      免得有人拿"图上的高度"去核对储量。
 *
 *   ③ **没有中段就没有标高，不猜。**
 *      未定位块段统一放到"未定位层"（全场最低中段标高，一块都没有层时取 0），
 *      画成虚线边框 + 报 issue。猜一个平均标高会让整块矿凭空上下平移，
 *      而这种错在图上完全看不出来。
 *
 * 面积、状态、是否重叠一律取后端已算好的值：三维只负责摆放，不做第二套计算。
 */

import * as THREE from 'three'
import { makeFrame, type LocalFrame } from './frame'
import { makeLabel } from './viewer'
import { dropClosingPoint, parseWKT, signedArea } from './wkt'

export interface PrismBlockInput {
  id: number
  blockNo: string
  blockName?: string
  /** 世界坐标 WKT（POLYGON） */
  boundary: string
  reserveCategory: string
  calcStatus: string
  isExtrapolated: boolean
  levelId: number | null
  levelCode?: string
  /** 中段标高（底板）；null = 没有中段，进未定位层 */
  levelElevation: number | null
  /**
   * 底板高程（B-06 回填）：三维棱柱的**起算面**，优先于 levelElevation。
   *
   * 中段标高只是它的来源之一（floorSource='level'）：块段可以不经中段、直接由矿段生成，
   * 这时中段为空但底板高程有值。两者都有时应当一致，不一致由后端回填接口报警告。
   */
  floorElevation?: number | null
  /** 底板高程来源：level / segment / manual；没有高程时为空 */
  floorSource?: string
  areaHorizontal: number | null
  /** 竖直厚度；null = 没算过，只画轮廓不挤出 */
  thicknessVertical: number | null
  /** 与之真正重叠的块段 id */
  overlaps: number[]
}

export interface PrismLevelInfo {
  id: number | null
  code: string
  elevation: number
  blockCount: number
  /** 未定位层（不是真实中段，图例里要单独标出来） */
  unlocated: boolean
}

export type PrismIssueKind =
  | 'boundary-unparsed'
  | 'too-few-points'
  | 'degenerate-area'
  | 'holes-ignored'
  | 'level-missing'
  | 'thickness-missing'
  | 'thickness-invalid'

export interface PrismIssue {
  kind: PrismIssueKind
  blockNo: string
  message: string
}

export interface PrismPick {
  blockId: number
  blockNo: string
  levelCode: string
  elevation: number
  thickness: number | null
  overlaps: number[]
}

export interface BlockPrismStats {
  blockCount: number
  /** 挤出成体的块数 */
  prismCount: number
  /** 只画了轮廓线（无厚度）的块数 */
  outlineOnlyCount: number
  /** 未定位（既没有中段也没有底板高程）的块数 */
  unlocatedCount: number
  /** 有底板高程但没有中段的块数（B-06 之后属正常情况，不进任何层但仍绘制） */
  floorOnlyCount: number
  /** 重叠对数（每对算一次） */
  overlapPairCount: number
  /** 参与绘制的层数（含未定位层） */
  levelCount: number
}

export interface BlockPrismScene {
  group: THREE.Group
  box: THREE.Box3
  frame: LocalFrame
  levels: PrismLevelInfo[]
  issues: PrismIssue[]
  stats: BlockPrismStats
  /**
   * 一次性应用全部可见性筛选。
   *
   * 刻意**不**提供 setCategoryVisible / setLevelFilter / setOverlapOnly 三个独立方法：
   * 它们各自遍历一遍场景、各自决定 visible，组合起来必然互相覆盖（先关层再关类别，
   * 后者会把前者打开）。筛选是一件事，就该一个入口。
   */
  setFilters(f: PrismFilters): void
  highlight(blockId: number | null): void
  dispose(): void
}

/** 三维筛选条件；`null` 表示"该类不筛"。 */
export interface PrismFilters {
  /** 保留的储量类别；null = 全部 */
  categories: string[] | null
  /** 保留的中段 id；null = 全部（未定位层永远保留，否则"有问题的块"会被筛没了） */
  levelIds: number[] | null
  /** 只看有重叠的块段 */
  overlapOnly: boolean
}

/** 储量类别配色（与 lib/reserve.ts 的 reserveCategoryLabel 一一对应）。 */
const CATEGORY_COLOR: Record<string, number> = {
  measured: 0x22d3ee, // 探明：青
  indicated: 0xa78bfa, // 控制：紫
  inferred: 0x64748b, // 推断：灰蓝
}
const CATEGORY_OPACITY: Record<string, number> = { measured: 0.44, indicated: 0.33, inferred: 0.24 }
/** 重叠块段的警示色（红）：这是"同一块矿被算两遍"，必须比类别更刺眼。 */
const OVERLAP_COLOR = 0xf43f5e
/** 未定位层：暗黄，既不抢类别色，也明显不是正常中段。 */
const UNLOCATED_COLOR = 0xb45309

/**
 * 底板高程来源的中文标签（详情面板用）。
 *
 * 单独抽出来是因为它会被两个地方用到（拾取面板、图例提示），
 * 分散写字符串必然出现"矿段推算"和"矿段推断"两种说法。
 */
function floorSourceLabel(source?: string): string {
  switch (source) {
    case 'level':
      return '中段标高'
    case 'segment':
      return '无中段·矿段推算'
    case 'manual':
      return '无中段·人工填写'
    default:
      return '无中段（底板高程）'
  }
}

/**
 * 构建整片块段体。
 *
 * 每个块段一个 Group：位置通过 `position.y` 抬到中段标高，几何本身用
 * "世界坐标减局部原点"建，这样 float32 精度够用（见 frame.ts）。
 */
export function buildBlockPrisms(
  blocks: PrismBlockInput[],
  opts: { labels?: boolean } = {},
): BlockPrismScene {
  const labelsOn = opts.labels === true
  const group = new THREE.Group()
  group.name = 'block-prisms'
  const issues: PrismIssue[] = []
  const disposables: { dispose(): void }[] = []

  // ① 先全部解析一遍：既要算包围盒定局部原点，也要先把坏边界挑出来
  interface Parsed {
    block: PrismBlockInput
    ring: [number, number][]
    area: number
  }
  const parsed: Parsed[] = []
  let minE = Infinity
  let maxE = -Infinity
  let minN = Infinity
  let maxN = -Infinity

  for (const b of blocks) {
    const ring = dropClosingPoint(parseWKT(b.boundary))
    if (ring.length < 3) {
      issues.push({
        kind: ring.length ? 'too-few-points' : 'boundary-unparsed',
        blockNo: b.blockNo,
        message: `块段 ${b.blockNo} 的边界顶点不足 3 个，三维中跳过`,
      })
      continue
    }
    const area = signedArea(ring)
    if (Math.abs(area) < 1e-9) {
      issues.push({
        kind: 'degenerate-area',
        blockNo: b.blockNo,
        message: `块段 ${b.blockNo} 的边界面积为 0（顶点共线），三维中跳过`,
      })
      continue
    }
    if (hasInnerRing(b.boundary)) {
      issues.push({
        kind: 'holes-ignored',
        blockNo: b.blockNo,
        message: `块段 ${b.blockNo} 的边界带洞，三维按外环实体绘制（洞未扣除）`,
      })
    }
    for (const [e, n] of ring) {
      if (e < minE) minE = e
      if (e > maxE) maxE = e
      if (n < minN) minN = n
      if (n > maxN) maxN = n
    }
    parsed.push({ block: b, ring, area })
  }

  // ② 局部原点取全场包围盒中心：块段没有"第一个点"这种天然锚点，
  //    用中心可以让场景坐标对称、相机 fit 也更稳。
  const centerE = Number.isFinite(minE) ? (minE + maxE) / 2 : 0
  const centerN = Number.isFinite(minN) ? (minN + maxN) / 2 : 0
  const frame = makeFrame([{ e: centerE, n: centerN, z: 0 }])

  // ③ 未定位层的高度：全场最低的已知底板高程（一块都没有时取 0）。
  //    这是"落位"不是"标高推断"——图上用暗黄色 + 虚线边框明确区分。
  //    已知高程优先取 floorElevation：中段为空的块段也能给这个基准贡献一个值。
  let minLevelElev = Infinity
  for (const p of parsed) {
    const el = p.block.floorElevation ?? p.block.levelElevation
    if (el !== null && el !== undefined && el < minLevelElev) minLevelElev = el
  }
  const unlocatedElev = Number.isFinite(minLevelElev) ? minLevelElev : 0

  /** id → 是否在重叠关系里（双向，后端已给双向数据）。 */
  const overlapIds = new Set<number>()
  /** 去重后的重叠对（用 "小id-大id" 做键：后端给的是双向的，直接数会翻倍）。 */
  const overlapPairs = new Set<string>()
  for (const p of parsed) {
    if (!p.block.overlaps.length) continue
    overlapIds.add(p.block.id)
    for (const other of p.block.overlaps) {
      const key = p.block.id < other ? `${p.block.id}-${other}` : `${other}-${p.block.id}`
      overlapPairs.add(key)
    }
  }

  const levelMap = new Map<string, PrismLevelInfo>()
  const stats: BlockPrismStats = {
    blockCount: parsed.length,
    prismCount: 0,
    outlineOnlyCount: 0,
    unlocatedCount: 0,
    floorOnlyCount: 0,
    overlapPairCount: 0,
    levelCount: 0,
  }

  for (const { block, ring, area } of parsed) {
    // 高程优先级（B-06）：底板高程 → 中段标高 → 未定位层。
    // 两者的区别只在"来源"：floor 来自回填（中段/矿段/人工），level 是中段表直给。
    const floorEl = block.floorElevation ?? null
    const levelEl = block.levelElevation ?? null
    const hasElev = floorEl !== null || levelEl !== null
    const hasLevel = levelEl !== null
    const elevation = floorEl ?? levelEl ?? unlocatedElev
    const thickness = block.thicknessVertical
    const hasThickness = thickness !== null && thickness !== undefined && thickness > 0
    const overlap = overlapIds.has(block.id)

    if (!hasElev) {
      stats.unlocatedCount++
      issues.push({
        kind: 'level-missing',
        blockNo: block.blockNo,
        message: `块段 ${block.blockNo} 既没有中段也没有底板高程，三维放到「未定位层」（${fmt(unlocatedElev, 0)} m），标高未推断`,
      })
    } else if (!hasLevel) {
      // 有底板高程、没中段：B-06 之后属正常（块段直接由矿段生成）。
      // 不算 issue，但要计数——否则层筛选里"凭空少了几块"没法解释。
      stats.floorOnlyCount++
    }
    if (thickness !== null && thickness !== undefined && thickness <= 0) {
      issues.push({
        kind: 'thickness-invalid',
        blockNo: block.blockNo,
        message: `块段 ${block.blockNo} 的竖直厚度为 ${fmt(thickness, 2)} m（≤0），只画轮廓不挤出`,
      })
    }
    if (!hasThickness) {
      stats.outlineOnlyCount++
      if (thickness === null || thickness === undefined) {
        issues.push({
          kind: 'thickness-missing',
          blockNo: block.blockNo,
          message: `块段 ${block.blockNo} 还没算过（无竖直厚度），只画轮廓不挤出`,
        })
      }
    }

    // 层统计：只有"有中段"的块进真实层，"什么都没"的块进未定位层。
    // 有底板高程但没中段的块（NO_LEVEL）不入层——它不属于任何中段，
    // 硬塞进某一层会让图例给出错误的中段归属。这类块始终绘制，且不参与层筛选。
    const levelKey = hasLevel ? `L${block.levelId}` : hasElev ? 'NO_LEVEL' : 'UNLOCATED'
    const inLevelMap = hasLevel || !hasElev
    if (inLevelMap && !levelMap.has(levelKey)) {
      levelMap.set(levelKey, {
        id: hasLevel ? block.levelId : null,
        code: hasLevel ? (block.levelCode || String(block.levelId)) : '未定位',
        elevation,
        blockCount: 0,
        unlocated: !hasLevel,
      })
      stats.levelCount++
    }
    if (inLevelMap) levelMap.get(levelKey)!.blockCount++

    const color = overlap
      ? OVERLAP_COLOR
      : hasElev
        ? (CATEGORY_COLOR[block.reserveCategory] ?? CATEGORY_COLOR.inferred)
        : UNLOCATED_COLOR
    const opacity = overlap ? 0.62 : (CATEGORY_OPACITY[block.reserveCategory] ?? 0.34)

    const baseMat = new THREE.MeshStandardMaterial({
      color,
      transparent: true,
      opacity,
      side: THREE.DoubleSide, // 从里面看也要有面（半透明体转进去很常见）
      metalness: 0.05,
      roughness: 0.8,
      emissive: new THREE.Color(color),
      emissiveIntensity: overlap ? 0.3 : 0.1,
      depthWrite: false, // 半透明体互相穿插时不写深度，才"看得进去"
    })
    baseMat.userData.baseOpacity = opacity
    baseMat.userData.baseEmissive = overlap ? 0.3 : 0.1
    baseMat.userData.category = block.reserveCategory
    baseMat.userData.levelKey = levelKey
    baseMat.userData.overlap = overlap
    disposables.push(baseMat)

    const blockGroup = new THREE.Group()
    blockGroup.name = `block-${block.blockNo}`
    blockGroup.position.y = elevation - frame.origin.z
    blockGroup.userData.blockId = block.id
    blockGroup.userData.blockNo = block.blockNo
    blockGroup.userData.category = block.reserveCategory
    blockGroup.userData.levelKey = levelKey
    blockGroup.userData.overlap = overlap
    blockGroup.userData.pick = {
      blockId: block.id,
      blockNo: block.blockNo,
      // 没有中段但有底板高程时，说清高程是怎么来的——比只写"未定位"有用得多
      levelCode: hasLevel
        ? (block.levelCode || String(block.levelId))
        : hasElev
          ? floorSourceLabel(block.floorSource)
          : '未定位',
      elevation,
      thickness: hasThickness ? (thickness as number) : null,
      overlaps: block.overlaps,
    } as PrismPick

    if (hasThickness) {
      // 逆时针再挤出：ExtrudeGeometry 走 earcut，凹块段也能正确三角化
      const pts = area < 0 ? [...ring].reverse() : ring
      const shape = new THREE.Shape(
        pts.map(([e, n]) => new THREE.Vector2(e - frame.origin.e, n - frame.origin.n)),
      )
      const geo = new THREE.ExtrudeGeometry(shape, {
        depth: thickness as number,
        bevelEnabled: false,
        curveSegments: 1,
      })
      // ExtrudeGeometry 在 XY 平面沿 +Z 挤出；转成"水平多边形 + 竖直挤出"。
      // rotateX(-90°) 把 (x,y,z) 映射到 (x, z, -y)：正是场景的 (东, 高程, -北)。
      geo.rotateX(-Math.PI / 2)
      disposables.push(geo)
      const mesh = new THREE.Mesh(geo, baseMat)
      mesh.userData.levelKey = levelKey
      mesh.userData.category = block.reserveCategory
      mesh.userData.overlap = overlap
      blockGroup.add(mesh)

      // 棱边：半透明体叠在一起边界会糊，靠边线才看得出"这是两块，不是一块"
      const edges = new THREE.EdgesGeometry(geo, 25)
      disposables.push(edges)
      const edgeMat = new THREE.LineBasicMaterial({
        color,
        transparent: true,
        // 面越透明，棱线越要硬：半透明体叠在一起时，靠面分不出"这是两块"，
        // 只有棱线能给出块段网格。这一条直接决定"能不能数清块"。
        opacity: overlap ? 1 : 0.85,
      })
      disposables.push(edgeMat)
      const lines = new THREE.LineSegments(edges, edgeMat)
      lines.userData.levelKey = levelKey
      lines.userData.category = block.reserveCategory
      lines.userData.overlap = overlap
      blockGroup.add(lines)
      stats.prismCount++
    } else {
      // 没厚度：只在该标高平面上画一圈轮廓线（虚线表示"数据缺失"，不是实心矿体）
      const loopPts = ring.map(([e, n]) => new THREE.Vector3(e - frame.origin.e, 0, -(n - frame.origin.n)))
      const geo = new THREE.BufferGeometry().setFromPoints([...loopPts, loopPts[0]])
      disposables.push(geo)
      const mat = new THREE.LineDashedMaterial({
        color,
        dashSize: 4,
        gapSize: 3,
        transparent: true,
        opacity: 0.9,
      })
      disposables.push(mat)
      const line = new THREE.Line(geo, mat)
      line.computeLineDistances()
      line.userData.levelKey = levelKey
      line.userData.category = block.reserveCategory
      line.userData.overlap = overlap
      blockGroup.add(line)
    }

    if (labelsOn) {
      // 标签挂在棱柱顶面之上；厚度未知就贴在标高上面一点
      const topY = hasThickness ? (thickness as number) : 0
      const label = makeLabel(block.blockNo, { size: 6, color: '#cbd5e1' })
      label.position.set(0, topY + 8, 0)
      blockGroup.add(label)
    }

    group.add(blockGroup)
  }

  // 每对重叠只算一次（后端给双向数据，直接数会翻倍）
  stats.overlapPairCount = overlapPairs.size

  const levels = [...levelMap.values()].sort((a, b) => {
    // 真实中段从上到下，未定位层永远压在最下面
    if (a.unlocated !== b.unlocated) return a.unlocated ? 1 : -1
    return b.elevation - a.elevation
  })

  const box = new THREE.Box3().setFromObject(group)

  function eachObject(fn: (obj: THREE.Object3D) => void) {
    group.traverse(fn)
  }

  return {
    group,
    box,
    frame,
    levels,
    issues,
    stats,
    setFilters(f: PrismFilters) {
      const cats = f.categories === null ? null : new Set(f.categories)
      const levels = f.levelIds === null ? null : new Set(f.levelIds.map((id) => `L${id}`))
      group.traverse((obj) => {
        const u = obj.userData
        if (!u) return
        const isBlockNode = u.blockId !== undefined || u.levelKey !== undefined
        if (!isBlockNode) return
        const cat = (u.category as string | undefined) ?? ''
        const levelKey = (u.levelKey as string | undefined) ?? ''
        const overlap = u.overlap === true
        // 未定位层与"无中段但有底板高程"的块都不参与中段筛选：
        // 前者筛掉等于把问题藏起来，后者本来就不属于任何中段。
        const levelOk =
          levels === null || levelKey === 'UNLOCATED' || levelKey === 'NO_LEVEL' || levels.has(levelKey)
        const catOk = cats === null || cats.has(cat)
        const overlapOk = !f.overlapOnly || overlap
        obj.visible = catOk && levelOk && overlapOk
      })
    },
    highlight(blockId: number | null) {
      eachObject((obj) => {
        const m = (obj as THREE.Mesh).material as THREE.MeshStandardMaterial | undefined
        if (!m || !m.userData || m.userData.baseOpacity === undefined) return
        const mine = typeof obj.userData?.blockId === 'number'
          ? obj.userData.blockId === blockId
          : obj.parent?.userData?.blockId === blockId
        m.emissiveIntensity = mine ? 0.75 : (m.userData.baseEmissive as number)
        m.opacity = mine ? 0.85 : (m.userData.baseOpacity as number)
        m.needsUpdate = true
      })
    },
    dispose() {
      group.traverse((obj) => {
        const mesh = obj as THREE.Mesh
        if (mesh.geometry) mesh.geometry.dispose()
        const m = mesh.material
        const disposeMat = (x: THREE.Material) => {
          // Sprite 的贴图必须显式释放，否则反复进出页面会攒下 canvas 纹理
          const map = (x as THREE.SpriteMaterial).map
          if (map) map.dispose()
          x.dispose()
        }
        if (Array.isArray(m)) m.forEach(disposeMat)
        else if (m) disposeMat(m)
      })
      disposables.forEach((d) => d.dispose())
      group.clear()
    },
  }
}

/**
 * WKT 是否带内环（`POLYGON((外环),(内环))` 这种）。parseWKT 只取外环，这里只负责报出来。
 *
 * 判定方式是"数最外层体内有几个顶层括号组"——不是数嵌套深度：
 * 普通 `POLYGON((0 0,10 0,...))` 里那个 `(` 的嵌套深度就是 2，
 * 按深度判会把**所有**多边形都当成带洞。
 */
function hasInnerRing(wkt: string): boolean {
  if (!wkt) return false
  const open = wkt.indexOf('(')
  if (open < 0) return false
  let depth = 0
  let close = -1
  for (let i = open; i < wkt.length; i++) {
    if (wkt[i] === '(') depth++
    else if (wkt[i] === ')') {
      depth--
      if (depth === 0) {
        close = i
        break
      }
    }
  }
  if (close < 0) return false
  const body = wkt.slice(open + 1, close)

  let d = 0
  let groups = 0
  for (let i = 0; i < body.length; i++) {
    const ch = body[i]
    if (ch === '(') {
      if (d === 0) groups++
      d++
    } else if (ch === ')') {
      d--
    }
  }
  return groups >= 2
}

/** 小工具：与 grade-scale 里的 fmt 同风格，避免为了一个数字再引一个模块。 */
function fmt(v: number, digits: number): string {
  return Number.isFinite(v) ? v.toFixed(digits) : '—'
}
