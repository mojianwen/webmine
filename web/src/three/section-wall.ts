/**
 * 断面切片墙的三维构建（S2）
 *
 * 一句话说明这套几何：**每条断面就是一个"竖直的平面"，轮廓画在这个平面上。**
 * 位置由后端切制时写下的 `trace`（世界坐标 LINESTRING）决定，形状由轮廓的局部
 * 坐标 `[U, V]` 决定 —— U 沿走向、V 就是高程。
 *
 * 三条不能错的约定（错了不会报错，只会默默画歪）：
 *
 *   ① **U 轴方向必须取 azimuth**，不能用 trace 的点序。
 *      后端生成轮廓时的 U 就是按 `unitVector(azimuth) = (sin az, cos az)` 量的；
 *      trace 只是同一方向的线段，理论上 A→B 同向，但 WKT 点序翻了也不会有人发现。
 *      U 轴一翻，整条断面的轮廓就左右镜像 —— 而镜像后的矿体轮廓**看起来仍然像矿**，
 *      这是最危险的一类错误（不是崩，是看起来对）。
 *      所以这里以 azimuth 为准，并把 trace 点序不一致单独报成 issue 给 UI 提示。
 *
 *   ② **平面原点取 trace 中点**，不要用"范围中心 + 桩号"重算。
 *      切制时的范围来自当时的块段/钻孔包络，块段一改就算不准了；trace 是切制时
 *      一起落库的，永远和轮廓对得上。
 *
 *   ③ **轮廓的第三个坐标不是高程**。POLYGON((U V 0, ...)) 里第三位恒为 0，
 *      高程是第二位 V。把三位当 XYZ 会把整面墙压到 Z=0 的地板上。
 *
 * 面积、桩号、是否自交一律取后端已算好的值：三维只负责摆放，不做第二套计算。
 */

import * as THREE from 'three'
import { makeFrame, type LocalFrame, type WorldPoint } from './frame'
import { makeLabel } from './viewer'
import { dropClosingPoint, isSelfIntersecting, parseWKT, signedArea } from './wkt'

export interface WallPolygonInput {
  id: number
  polygonNo?: string
  /** ore / waste / outline（与 ck_polygon_kind 对齐） */
  kind: string
  areaValue: number | null
  isSelfIntersect: boolean
  geometry: string
}

export interface WallSectionInput {
  id: number
  sectionNo: string
  station: number
  azimuth: number
  cutThickness?: number
  areaTotal: number | null
  /** 位置线 WKT（世界坐标 LINESTRING，Z 恒 0） */
  trace: string
  polygons: WallPolygonInput[]
}

export interface SectionFrame {
  /** 平面原点（trace 中点，世界坐标） */
  origin: WorldPoint
  /** U 轴单位向量：走向方向，等于后端 unitVector(azimuth) */
  dirU: { e: number; n: number }
  /**
   * trace 首→末方向与 dirU 的点积。
   * <0 说明 WKT 点序与方位角相反（不影响绘制，但值得提示 —— 说明数据源头可能有问题）。
   */
  traceAlignment: number
}

/** 断面局部坐标 (U, V) → 世界坐标 E/N/Z。 */
export function localToWorld(u: number, v: number, f: SectionFrame): WorldPoint {
  return {
    e: f.origin.e + u * f.dirU.e,
    n: f.origin.n + u * f.dirU.n,
    z: v,
  }
}

/**
 * 由 trace + azimuth 求断面平面坐标系。
 *
 * trace 解析不到两个点就返回 null（调用方跳过该断面并记一条 issue）：
 * 没有位置线就没有平面原点，硬画只会把它叠到原点上去。
 */
export function sectionFrame(trace: string, azimuth: number): SectionFrame | null {
  const pts = parseWKT(trace)
  if (pts.length < 2) return null
  const [a, b] = pts
  const origin: WorldPoint = { e: (a[0] + b[0]) / 2, n: (a[1] + b[1]) / 2, z: 0 }

  // 与后端 unitVector 完全一致：方位角自北顺时针
  const rad = (azimuth * Math.PI) / 180
  const dirU = { e: Math.sin(rad), n: Math.cos(rad) }

  // 点积只用于诊断，不参与绘制（见文件头 ①）
  const dx = b[0] - a[0]
  const dy = b[1] - a[1]
  const len = Math.hypot(dx, dy)
  const traceAlignment = len > 1e-9 ? (dx / len) * dirU.e + (dy / len) * dirU.n : 0

  return { origin, dirU, traceAlignment }
}

export type WallIssueKind =
  | 'trace-missing'
  | 'trace-reversed'
  | 'self-intersect'
  | 'too-few-points'
  | 'degenerate-area'
  | 'geometry-unparsed'

export interface WallIssue {
  kind: WallIssueKind
  sectionNo: string
  polygonNo?: string
  message: string
}

export interface WallSlice {
  sectionId: number
  sectionNo: string
  station: number
  /** 该断面在场景里的锚点（点击聚焦、标注用） */
  anchor: THREE.Vector3
  /** 参与高亮的材质（高亮时改 emissiveIntensity） */
  materials: THREE.MeshStandardMaterial[]
  polygonCount: number
}

export interface SectionWallStats {
  sectionCount: number
  /** 有轮廓的断面条数（"画了几条"）。 */
  drawnCount: number
  polygonCount: number
  /** 矿体面积合计（取后端 area_value，不重算） */
  oreArea: number
  wasteArea: number
}

export interface SectionWallScene {
  group: THREE.Group
  box: THREE.Box3
  frame: LocalFrame
  slices: WallSlice[]
  issues: WallIssue[]
  stats: SectionWallStats
  /** 按轮廓类型开关（ore / waste / outline）。 */
  setKindVisible(kind: string, visible: boolean): void
  /** 高亮某条断面（传 null 取消）。 */
  highlight(sectionId: number | null): void
  dispose(): void
}

const KIND_COLOR: Record<string, number> = {
  ore: 0x22d3ee, // 青：矿体
  waste: 0xf97316, // 橙：夹石
  outline: 0x64748b, // 灰：辅助轮廓
}
const KIND_OPACITY: Record<string, number> = { ore: 0.52, waste: 0.4, outline: 0.26 }

/**
 * 构建整面墙。
 *
 * 每个断面一个 Group：Group 通过矩阵摆到世界位置，内部所有几何都用**局部 U/V**
 * 建（ShapeGeometry 天然在 XY 平面上，x=U、y=V），这样三角化、点序、法向全部不用手写。
 */
export function buildSectionWall(
  sections: WallSectionInput[],
  opts: { labels?: boolean } = {},
): SectionWallScene {
  const labelsOn = opts.labels !== false
  const group = new THREE.Group()
  group.name = 'section-wall'
  const disposables: { dispose(): void }[] = []
  const issues: WallIssue[] = []
  const slices: WallSlice[] = []

  // ① 逐条断面求平面坐标系；trace 坏掉的直接跳过（并留痕）
  const frames: { sec: WallSectionInput; f: SectionFrame }[] = []
  for (const sec of sections) {
    const f = sectionFrame(sec.trace, sec.azimuth)
    if (!f) {
      issues.push({
        kind: 'trace-missing',
        sectionNo: sec.sectionNo,
        message: `断面 ${sec.sectionNo} 的位置线缺失或无法解析，三维中跳过`,
      })
      continue
    }
    if (f.traceAlignment < -0.99) {
      issues.push({
        kind: 'trace-reversed',
        sectionNo: sec.sectionNo,
        message: `断面 ${sec.sectionNo} 的位置线点序与方位角相反（已按方位角绘制，建议核对该系列）`,
      })
    }
    frames.push({ sec, f })
  }

  // ② 局部坐标系：原点取第一条断面的 trace 中点（同一系列重绘时视角不会跳）
  const frame = makeFrame(frames.length ? [frames[0].f.origin] : [])

  // ②' 墙的高程带：**没有轮廓的断面，位置线要画在这条带上**。
  //
  //     位置线在库里的 Z 恒为 0，如果直接按 0 画（第一版就是这么干的），这条虚线会吊在
  //     矿体下方约 1000 m 处——本项目的矿山高程都在千米量级。两个后果：① 空的断面看起来
  //     "掉到地板下面去了"，与旁边排得整整齐齐的墙完全脱节；② 包围盒被撑高一倍，
  //     相机被迫拉远，整面墙缩成一小团（样张第一版就是这样，肉眼才发现的）。
  //     所以先扫一遍全场轮廓求高程带，空断面统一画在带子中线。
  let bandMin = Infinity
  let bandMax = -Infinity
  for (const { sec } of frames) {
    for (const poly of sec.polygons) {
      for (const [, v] of parseWKT(poly.geometry)) {
        if (v < bandMin) bandMin = v
        if (v > bandMax) bandMax = v
      }
    }
  }
  const hasBand = Number.isFinite(bandMin) && Number.isFinite(bandMax)
  const bandMid = hasBand ? (bandMin + bandMax) / 2 : 0
  const bandTop = hasBand ? bandMax : 0

  const stats: SectionWallStats = {
    sectionCount: frames.length,
    drawnCount: 0,
    polygonCount: 0,
    oreArea: 0,
    wasteArea: 0,
  }

  for (const { sec, f } of frames) {
    const sliceGroup = new THREE.Group()
    sliceGroup.name = `slice-${sec.sectionNo}`

    // 局部 (U,V,0) → 场景坐标：U 沿 (dirE, 0, -dirN)，V 沿 +Y（Y 是场景里的高程轴）
    const uAxis = new THREE.Vector3(f.dirU.e, 0, -f.dirU.n).normalize()
    const vAxis = new THREE.Vector3(0, 1, 0)
    const nAxis = new THREE.Vector3().crossVectors(uAxis, vAxis).normalize()
    const originScene = frame.toScene(f.origin)
    const mat4 = new THREE.Matrix4().makeBasis(uAxis, vAxis, nAxis)
    mat4.setPosition(originScene.x, originScene.y, originScene.z)
    sliceGroup.applyMatrix4(mat4)

    const materials: THREE.MeshStandardMaterial[] = []
    let drawn = 0

    for (const poly of sec.polygons) {
      const raw = dropClosingPoint(parseWKT(poly.geometry))
      if (raw.length < 3) {
        issues.push({
          kind: raw.length ? 'too-few-points' : 'geometry-unparsed',
          sectionNo: sec.sectionNo,
          polygonNo: poly.polygonNo,
          message: `断面 ${sec.sectionNo} 的轮廓 ${poly.polygonNo ?? poly.id} 顶点不足 3 个，未绘制`,
        })
        continue
      }
      // 自交数据在三维里会渲染成破面：降级成线框（后端已判过，这里只决定怎么画）
      const selfCut = poly.isSelfIntersect || isSelfIntersecting(raw)
      if (selfCut && !poly.isSelfIntersect) {
        issues.push({
          kind: 'self-intersect',
          sectionNo: sec.sectionNo,
          polygonNo: poly.polygonNo,
          message: `断面 ${sec.sectionNo} 的轮廓 ${poly.polygonNo ?? poly.id} 自交，已降级为线框`,
        })
      }

      const area = signedArea(raw)
      if (Math.abs(area) < 1e-9) {
        issues.push({
          kind: 'degenerate-area',
          sectionNo: sec.sectionNo,
          polygonNo: poly.polygonNo,
          message: `断面 ${sec.sectionNo} 的轮廓 ${poly.polygonNo ?? poly.id} 面积为 0，未绘制`,
        })
        continue
      }

      const color = KIND_COLOR[poly.kind] ?? KIND_COLOR.outline
      const opacity = KIND_OPACITY[poly.kind] ?? KIND_OPACITY.outline

      if (!selfCut) {
        // ShapeGeometry 内部走 earcut：凹多边形、矿体那种"细脖子"都能正确三角化。
        //
        // 点序翻转不是"earcut 对方向有要求"（它对方向不敏感），而是为了**法向统一**：
        // 三角形 winding 跟着轮廓点序走，WKT 里点序反了的轮廓会得到 -Z 法向。现在材质是
        // DoubleSide 看不出差别，但只要将来有人开背面剔除、换 ExtrudeGeometry（洞必须与
        // 外环反向）或加描边，这批"看不见的翻面"就会一次性炸出来。
        const pts = area < 0 ? [...raw].reverse() : raw
        const shape = new THREE.Shape(pts.map(([u, v]) => new THREE.Vector2(u, v)))
        const geo = new THREE.ShapeGeometry(shape)
        disposables.push(geo)
        const mat = new THREE.MeshStandardMaterial({
          color,
          transparent: true,
          opacity,
          side: THREE.DoubleSide, // 从背面看也要有面（否则转过去整面墙消失）
          metalness: 0.05,
          roughness: 0.85,
          emissive: new THREE.Color(color),
          emissiveIntensity: 0.12,
          // 同一断面内 ore 与 waste 可能共面（夹石贴着矿体边），给一点深度偏移防 z-fighting
          polygonOffset: true,
          polygonOffsetFactor: 1,
          polygonOffsetUnits: 1,
          depthWrite: false, // 半透明面片互相穿插时，不写深度才能"看进去"
        })
        disposables.push(mat)
        materials.push(mat)
        const mesh = new THREE.Mesh(geo, mat)
        mesh.userData.kind = poly.kind
        // 高亮时要还原"本来该多透明"，所以把基准透明度记在材质上
        mat.userData.baseOpacity = opacity
        mat.userData.kind = poly.kind
        sliceGroup.add(mesh)
      }

      // 边框线：既给线框降级用，也让正常面片有清晰边界（半透明面片叠起来边界会糊）
      const loopPts = raw.map(([u, v]) => new THREE.Vector3(u, v, 0))
      const loopGeo = new THREE.BufferGeometry().setFromPoints([...loopPts, loopPts[0]])
      const loopMat = new THREE.LineBasicMaterial({
        color,
        transparent: true,
        opacity: selfCut ? 0.95 : 0.55,
      })
      disposables.push(loopGeo, loopMat)
      const loopLine = new THREE.Line(loopGeo, loopMat)
      loopLine.userData.kind = poly.kind
      sliceGroup.add(loopLine)

      drawn++
      stats.polygonCount++
      if (poly.kind === 'ore') stats.oreArea += poly.areaValue ?? 0
      if (poly.kind === 'waste') stats.wasteArea += poly.areaValue ?? 0
    }

    // 没有轮廓的断面：画一条虚线位置线，让"漏画了哪条"看得见（这正是三维护栏的价值）。
    // 高度取全场高程带的中线，见 ②'。
    if (!drawn) {
      const linePts = parseWKT(sec.trace).map(([e, n]) => {
        const s = frame.toScene({ e, n, z: 0 })
        return new THREE.Vector3(s.x, bandMid, s.z)
      })
      if (linePts.length >= 2) {
        const geo = new THREE.BufferGeometry().setFromPoints(linePts)
        const mat = new THREE.LineDashedMaterial({
          color: 0x475569,
          dashSize: Math.max(5, sec.cutThickness ?? 3),
          gapSize: Math.max(4, (sec.cutThickness ?? 3) * 0.8),
          transparent: true,
          opacity: 0.7,
        })
        disposables.push(geo, mat)
        const line = new THREE.Line(geo, mat)
        line.computeLineDistances()
        group.add(line) // 位置线是世界坐标，不要进 sliceGroup（那里是局部坐标）
      }
    } else {
      stats.drawnCount++
    }

    if (labelsOn) {
      // 字号跟随断面跨度（位置线长度）走：墙的尺度由"断面多宽 × 有多少片"决定，
      // 固定字号在 500 m 长断面上会小到看不清，在 20 m 短断面上又会盖住图形。
      const tracePts = parseWKT(sec.trace)
      const traceLen = tracePts.length >= 2
        ? Math.hypot(tracePts[1][0] - tracePts[0][0], tracePts[1][1] - tracePts[0][1])
        : 100
      const labelSize = Math.max(5, Math.min(traceLen * 0.04, 20))
      const label = makeLabel(sec.sectionNo, { size: labelSize, color: '#94a3b8' })
      // 标签水平居中于**轮廓**，而不是钉在 u=0。
      //
      // u=0 只是"切图的位置"（位置线中点），矿体常常偏向断面一端——钉在 u=0 会让
      // 标签飘在没有图形的那半边（样张第一版就是这样，九个标签排成一串浮在空处）。
      // 竖直方向同样：取该断面轮廓的最高点；没有轮廓才退回全场高程带顶部。
      let topV = -Infinity
      let uMin = Infinity
      let uMax = -Infinity
      for (const poly of sec.polygons) {
        for (const [u, v] of parseWKT(poly.geometry)) {
          if (v > topV) topV = v
          if (u < uMin) uMin = u
          if (u > uMax) uMax = u
        }
      }
      if (!Number.isFinite(topV)) topV = bandTop
      const uMid = Number.isFinite(uMin) ? (uMin + uMax) / 2 : 0
      label.position.set(uMid, topV + labelSize * 1.6, 0)
      sliceGroup.add(label)
    }

    // 锚点 = 平面原点在场景里的位置（世界坐标已经过局部原点平移），
    // 名字里带 Scene 是因为它**不是**世界 E/N/Z —— 中间做过 frame.toScene。
    const anchorScene = new THREE.Vector3(0, 0, 0).applyMatrix4(mat4)
    sliceGroup.userData.sectionId = sec.id
    group.add(sliceGroup)
    slices.push({
      sectionId: sec.id,
      sectionNo: sec.sectionNo,
      station: sec.station,
      anchor: anchorScene,
      materials,
      polygonCount: drawn,
    })
  }

  const box = new THREE.Box3().setFromObject(group)

  return {
    group,
    box,
    frame,
    slices,
    issues,
    stats,
    setKindVisible(kind: string, visible: boolean) {
      // 逐对象改 visible 而不是维护分组：同一条断面里 ore 和 waste 是兄弟节点，
      // 按 kind 拆组会把一条断面的图形撕成两个父节点，高亮时还得再找回来。
      group.traverse((obj) => {
        if (obj.userData?.kind === kind) obj.visible = visible
      })
    },
    highlight(sectionId: number | null) {
      for (const s of slices) {
        const on = sectionId !== null && s.sectionId === sectionId
        for (const m of s.materials) {
          m.emissiveIntensity = on ? 0.75 : 0.12
          m.opacity = on ? 0.82 : (m.userData.baseOpacity as number ?? 0.4)
          m.needsUpdate = true
        }
      }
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
