/**
 * 单孔轨迹的三维场景构建（纯几何，不含 DOM）
 *
 * 视觉设计的取舍：
 *   ① **主体是样品色带，不是管线**。用户要判断的是"哪一段是矿、品位多高"，
 *      管线本身只是骨架，所以它细、暗、不抢戏，颜色全部留给样品。
 *   ② **废石段半透明**。实心会把内部结构全挡住；半透明后"矿体被夹石切断"这件事
 *      一眼就能看见——这正是 ALG-08 里最容易出错的地方。
 *   ③ **垂直参考线**。从孔口竖直向下画一条虚线，孔底再连一条水平虚线回到参考线，
 *      两条线一夹，"这个孔偏了多少米"不用看数字。
 *   ④ **深度刻度用 Sprite**。刻度环 + 文字始终面向相机，旋转时不会变成一条线。
 */

import * as THREE from 'three'
import { makeFrame, type LocalFrame, type WorldPoint } from './frame'
import { gradeColor, rgbToCss } from './grade-scale'
import { buildBands, depthTicks, depthToT, gradeRange, trajectoryStats, type SampleBand, type SampleRow } from './trajectory'
import { makeLabel } from './viewer'

export interface HoleSceneHole {
  holeNo: string
  depthMax: number
  holeType: string
  trajectoryMethod: string
  collar: WorldPoint
  dip: number
  azimuth: number
}

export interface HoleSceneInput {
  hole: HoleSceneHole
  points: WorldPoint[]
  samples: SampleRow[]
  /** 品位达到该值视为矿体（仅用于"只看矿段"的显示筛选，不替代圈矿口径） */
  cutoff?: number
}

export interface BandPick {
  object: THREE.Object3D
  band: SampleBand
  /** 该段的品位颜色（十六进制，给 tooltip 用） */
  cssColor: string
}

export interface HoleScene {
  group: THREE.Group
  box: THREE.Box3
  frame: LocalFrame
  bands: BandPick[]
  labels: { coral: THREE.Sprite; deep: THREE.Sprite }
  stats: {
    length: number
    maxDeviation: number
    endDeviation: number
    endDrop: number
    gradeMin: number
    gradeMax: number
    weightedAvg: number
    sampleCount: number
    oreCount: number
  }
  /** 只显示矿体段（废石段隐藏）。 */
  setOreOnly(only: boolean): void
  /** 显示/隐藏深度刻度。 */
  setTicksVisible(v: boolean): void
  dispose(): void
}

const SCALE_MIN_RADIUS = 2.2

export function buildHoleScene(input: HoleSceneInput): HoleScene {
  const { hole, points, samples } = input
  const cutoff = input.cutoff ?? 0

  // 1) 局部坐标：以孔口为原点（见 frame.ts 的说明）
  const frame = makeFrame(points.length ? points : [hole.collar])
  const curvePts = points.map((p) => {
    const s = frame.toScene(p)
    return new THREE.Vector3(s.x, s.y, s.z)
  })

  // 轨迹点太少（1 个甚至 0 个）时按孔口角度兜一条直线，保证场景不空
  const curve = curvePts.length >= 2
    ? new THREE.CatmullRomCurve3(curvePts, false, 'catmullrom', 0.15)
    : straightCurve(hole, frame)

  // 管径是**视觉夸张**过的：真实岩芯 75 mm，320 m 的孔按真实比例画出来是一根头发丝。
  // 取孔深的 ~2.2%（上限 9 m），既保住"细长"的比例感，又能让色带看得清。
  const radius = Math.max(SCALE_MIN_RADIUS, Math.min(hole.depthMax * 0.022, 9))
  // 标签字号按**孔深**取，不按管径：管径是几米量级的小数，放大后按它算出来的字号会撑满屏。
  // 按孔深取意味着"字号 ≈ 场景尺度的 2.2%"，初始取景时约 18~20 px，缩放时与几何同步。
  const labelSize = Math.max(1.8, hole.depthMax * 0.022)
  const group = new THREE.Group()
  group.name = `hole-${hole.holeNo}`
  const disposables: { dispose(): void }[] = []

  // 2) 骨架：细的中心线（比管线更"工程图"，不抢颜色）
  const guideGeo = new THREE.BufferGeometry().setFromPoints(curve.getPoints(240))
  const guideMat = new THREE.LineBasicMaterial({ color: 0x64d2ff, transparent: true, opacity: 0.55 })
  group.add(new THREE.Line(guideGeo, guideMat))
  disposables.push(guideGeo, guideMat)

  // 3) 样品色带：每段一个圆柱，沿曲线贴上去
  const bands = buildBands(samples, hole.depthMax, cutoff)
  const range = gradeRange(samples)
  const bandPicks: BandPick[] = []
  const oreGroup = new THREE.Group()
  const wasteGroup = new THREE.Group()
  group.add(oreGroup, wasteGroup)

  for (const band of bands) {
    const color = gradeColor(band.grade ?? 0, Math.min(range.min, 0), range.max || 1)
    const css = rgbToCss(color)

    const geo = new THREE.CylinderGeometry(radius, radius, 1, 10, 1, true)
    geo.translate(0, 0.5, 0) // 底部对齐原点，按长度拉伸
    disposables.push(geo)

    const mat = new THREE.MeshStandardMaterial({
      color: new THREE.Color().setStyle(css),
      metalness: band.waste ? 0.05 : 0.32,
      roughness: band.waste ? 0.95 : 0.35,
      transparent: band.waste,
      opacity: band.waste ? 0.22 : 1,
      // 富矿微微自发光，深色背景下"发光的那几段"最抓眼
      emissive: new THREE.Color().setStyle(css),
      emissiveIntensity: band.waste ? 0 : 0.28,
      side: THREE.DoubleSide,
    })
    disposables.push(mat)

    const mesh = new THREE.Mesh(geo, mat)
    const a = curve.getPointAt(band.from)
    const b = curve.getPointAt(band.to)
    const dir = b.clone().sub(a)
    const len = dir.length()
    if (len < 1e-6) { geo.dispose(); mat.dispose(); continue }

    mesh.position.copy(a)
    mesh.quaternion.setFromUnitVectors(new THREE.Vector3(0, 1, 0), dir.normalize())
    mesh.scale.set(1, len, 1)
    mesh.userData.band = band
    mesh.userData.cssColor = css
    mesh.name = `band-${band.sampleNo}`

    ;(band.waste ? wasteGroup : oreGroup).add(mesh)
    bandPicks.push({ object: mesh, band, cssColor: css })
  }

  // 4) 深度刻度：环 + 文字（每 50/100 m，按孔深自动选档）
  const tickGroup = new THREE.Group()
  group.add(tickGroup)
  const ringGeo = new THREE.RingGeometry(radius * 1.5, radius * 1.62, 48)
  disposables.push(ringGeo)
  const ringMat = new THREE.MeshBasicMaterial({
    color: 0x38bdf8, transparent: true, opacity: 0.35, side: THREE.DoubleSide,
  })
  disposables.push(ringMat)

  const stats = trajectoryStats(points)
  const ticks = depthTicks(hole.depthMax)
  // 标尺锚点：把所有刻度标签串成一条竖线，否则标签孤零零飘着，看不出"这是一把尺"
  const rulerPts: THREE.Vector3[] = []
  for (const d of ticks) {
    const p = curve.getPointAt(depthToT(d, hole.depthMax))
    const ring = new THREE.Mesh(ringGeo, ringMat)
    ring.position.copy(p)
    ring.rotation.x = Math.PI / 2
    ring.scale.setScalar(1)
    tickGroup.add(ring)

    const anchor = p.clone().add(new THREE.Vector3(-radius * 4.2, 0, 0))
    rulerPts.push(anchor)

    // 孔底那一档不再写"320 m"：下方已经有"孔底 320 m Z=…"，两个标签必然挤在一起。
    // 环与标尺照画（位置信息有用），只省掉重复文字。
    if (d >= hole.depthMax - 1e-6) continue
    const label = makeLabel(`${d} m`, { size: labelSize * 0.82, color: '#7dd3fc' })
    label.position.copy(anchor)
    tickGroup.add(label)
  }

  if (rulerPts.length >= 2) {
    const rulerGeo = new THREE.BufferGeometry().setFromPoints(rulerPts)
    const rulerMat = new THREE.LineDashedMaterial({
      color: 0x1e5f8a, dashSize: labelSize * 1.6, gapSize: labelSize * 0.9, transparent: true, opacity: 0.8,
    })
    const ruler = new THREE.Line(rulerGeo, rulerMat)
    ruler.computeLineDistances()
    tickGroup.add(ruler)
    disposables.push(rulerGeo, rulerMat)
  }

  // 5) 孔口 / 孔底标记 + 偏移参考线
  const collarPos = curve.getPointAt(0)
  const endPos = curve.getPointAt(1)

  const collarRingGeo = new THREE.TorusGeometry(radius * 2.1, radius * 0.22, 12, 48)
  const collarMat = new THREE.MeshStandardMaterial({ color: 0x22d3ee, emissive: 0x0e7490, emissiveIntensity: 0.9, metalness: 0.6, roughness: 0.3 })
  const collarRing = new THREE.Mesh(collarRingGeo, collarMat)
  collarRing.position.copy(collarPos)
  collarRing.rotation.x = Math.PI / 2
  group.add(collarRing)
  disposables.push(collarRingGeo, collarMat)

  const footGeo = new THREE.SphereGeometry(radius * 0.9, 16, 12)
  const footMat = new THREE.MeshStandardMaterial({ color: 0xf97316, emissive: 0x7c2d12, emissiveIntensity: 0.8, roughness: 0.4 })
  const foot = new THREE.Mesh(footGeo, footMat)
  foot.position.copy(endPos)
  group.add(foot)
  disposables.push(footGeo, footMat)

  const coralLabel = makeLabel(`${hole.holeNo} 孔口 Z=${hole.collar.z.toFixed(2)}`, { size: labelSize, color: '#a5f3fc', bg: 'rgba(8,25,45,0.72)' })
  coralLabel.position.copy(collarPos).add(new THREE.Vector3(radius * 5, radius * 2.4, 0))
  group.add(coralLabel)

  const deepText = stats.endDeviation > 0.05
    ? `孔底 ${hole.depthMax} m  Z=${(hole.collar.z - stats.endDrop).toFixed(2)}  ·  水平偏移 ${stats.endDeviation.toFixed(1)} m`
    : `孔底 ${hole.depthMax} m  Z=${(hole.collar.z - stats.endDrop).toFixed(2)}`
  const deepLabel = makeLabel(deepText, { size: labelSize, color: '#fdba74', bg: 'rgba(8,25,45,0.72)' })
  deepLabel.position.copy(endPos).add(new THREE.Vector3(radius * 5, -radius * 2.4, 0))
  group.add(deepLabel)

  // 垂直参考线 + 底部水平偏移线：一眼看出"跑偏多少米"
  const verticalGeo = new THREE.BufferGeometry().setFromPoints([
    collarPos.clone(),
    new THREE.Vector3(collarPos.x, endPos.y, collarPos.z),
  ])
  const dashMat = new THREE.LineDashedMaterial({ color: 0x64748b, dashSize: radius * 1.2, gapSize: radius * 0.9, transparent: true, opacity: 0.75 })
  const verticalLine = new THREE.Line(verticalGeo, dashMat)
  verticalLine.computeLineDistances()
  group.add(verticalLine)
  disposables.push(verticalGeo, dashMat)

  if (stats.endDeviation > 0.05) {
    const offsetGeo = new THREE.BufferGeometry().setFromPoints([
      new THREE.Vector3(collarPos.x, endPos.y, collarPos.z),
      endPos.clone(),
    ])
    const offsetMat = new THREE.LineDashedMaterial({ color: 0xfb923c, dashSize: radius * 0.9, gapSize: radius * 0.7 })
    const offsetLine = new THREE.Line(offsetGeo, offsetMat)
    offsetLine.computeLineDistances()
    group.add(offsetLine)
    disposables.push(offsetGeo, offsetMat)
    // 偏移量不单独打标签：孔底附近屏幕空间很窄，标签必然压在管子上。
    // 直接并进下方的"孔底"标签（见 deepLabel），一句话把"到哪、多深、偏了多少"说完。
  }

  // 6) 狗腿告警：在对应测点放一个红色八面体（ALG-05 的非阻塞告警，三维里定位比表格直观）
  //    这里不传告警数据，留给调用方按需标注；本组件只保证不阻塞渲染。

  const box = new THREE.Box3().setFromObject(group)

  return {
    group,
    box,
    frame,
    bands: bandPicks,
    labels: { coral: coralLabel, deep: deepLabel },
    stats: {
      length: stats.length,
      maxDeviation: stats.maxDeviation,
      endDeviation: stats.endDeviation,
      endDrop: stats.endDrop,
      gradeMin: range.min,
      gradeMax: range.max,
      weightedAvg: range.weightedAvg,
      sampleCount: samples.length,
      oreCount: bands.filter((b) => !b.waste).length,
    },
    setOreOnly(only: boolean) {
      wasteGroup.visible = !only
    },
    setTicksVisible(v: boolean) {
      tickGroup.visible = v
    },
    dispose() {
      group.traverse((obj) => {
        const mesh = obj as THREE.Mesh
        if (mesh.geometry) mesh.geometry.dispose()
        const m = mesh.material
        if (Array.isArray(m)) m.forEach((x) => x.dispose())
        else if (m) m.dispose()
      })
      disposables.forEach((d) => d.dispose())
      group.clear()
    },
  }
}

/** 只有孔口坐标时的兜底轨迹：按方位/倾角拉一条直线。 */
function straightCurve(hole: HoleSceneHole, frame: LocalFrame): THREE.CatmullRomCurve3 {
  const theta = ((90 - Math.abs(hole.dip)) * Math.PI) / 180
  const phi = (hole.azimuth * Math.PI) / 180
  const d = hole.depthMax
  const de = d * Math.sin(theta) * Math.sin(phi)
  const dn = d * Math.sin(theta) * Math.cos(phi)
  const dz = -d * Math.cos(theta)
  const start = frame.toScene(hole.collar)
  const endW: WorldPoint = { e: hole.collar.e + de, n: hole.collar.n + dn, z: hole.collar.z + dz }
  const end = frame.toScene(endW)
  return new THREE.CatmullRomCurve3([
    new THREE.Vector3(start.x, start.y, start.z),
    new THREE.Vector3(end.x, end.y, end.z),
  ])
}
