/**
 * 钻孔三维总览 · 三套视觉方案的对比样张（不是业务页面，不进生产构建）
 *
 * 目标：**同一份真实数据、同一套交互，只换视觉层**，让选型能在一屏之内比出来。
 *
 * 三条硬约定（否则比出来的差异是假的）：
 *   ① 数据同源：42 孔直接从 DEMO 库 `geo_hole` 导出（mine=1/dataset=5），含真实倾角 −84°~−89.5°、
 *      真实孔深与孔口标高。三套方案共用同一批 Seg，谁也没"美化"数据。
 *   ② 几何口径不变：孔底 = 孔口 + 方位/倾角 + 孔深（直线推算），与 hole-overview.ts 完全一致；
 *      孔身仍是"屏幕恒定粗细"的管状柱（拉远不消失、拉近不变形），只是每套用不同材质表达。
 *   ③ 交互不变：旋转/缩放/点选/孔号/深度刻度/标高标尺/视角预设，三套行为一模一样。
 *
 * 三套风格的**差异点**被刻意压在五个维度上：材质与色彩 / 光影与阴影 / 孔深与地层表达 /
 * 关键点与轨迹标注 / 界面语言（HUD、图例、面板）。
 */

import * as THREE from 'three'
import { OrbitControls } from 'three/addons/controls/OrbitControls.js'

/* ============================================================================
 * 0. 数据：DEMO 库真实 42 孔（hole_no, hole_type, E, N, Z, depth, azimuth, dip）
 * ============================================================================ */

type Raw = readonly [string, string, number, number, number, number, number, number]

const RAW: readonly Raw[] = [
  ['ZK1', 'inclined', 2490.16, 5037.93, 304.00, 262.3, 131.3, -86.4],
  ['ZK2', 'inclined', 2105.85, 4851.49, 266.00, 334.8, 131.6, -86.4],
  ['ZK3', 'inclined', 2345.43, 5175.67, 279.57, 344.6, 130.9, -87.2],
  ['ZK4', 'inclined', 2279.91, 4961.93, 298.19, 314.4, 131.8, -85.8],
  ['ZK5', 'inclined', 2348.86, 5034.37, 283.01, 366.4, 129.1, -85.9],
  ['ZK6', 'inclined', 2414.37, 5248.11, 288.19, 385.5, 130.9, -85.3],
  ['ZK8', 'inclined', 2073.09, 4744.62, 262.00, 341.7, 130.6, -87.0],
  ['ZK9', 'inclined', 2243.73, 4996.36, 273.48, 327.6, 133.5, -88.6],
  ['ZK11', 'inclined', 2142.03, 4817.06, 266.46, 289.9, 128.6, -86.7],
  ['ZK12', 'inclined', 2174.79, 4923.93, 272.00, 272.0, 129.6, -86.6],
  ['ZK13', 'inclined', 2069.67, 4885.93, 273.19, 310.5, 135.5, -89.5],
  ['ZK14', 'inclined', 2240.31, 5137.67, 304.50, 362.6, 135.1, -85.4],
  ['ZK16', 'inclined', 2450.56, 5213.68, 292.54, 338.7, 133.1, -85.5],
  ['ZK17', 'inclined', 2178.21, 4782.62, 317.80, 349.6, 131.5, -87.6],
  ['ZK18', 'inclined', 2214.40, 4748.18, 319.49, 321.8, 128.5, -86.4],
  ['ZK19', 'inclined', 2276.49, 5103.24, 289.06, 337.9, 127.1, -84.2],
  ['ZK20', 'inclined', 2036.91, 4779.05, 269.00, 286.3, 128.8, -89.5],
  ['ZK22', 'inclined', 2449.71, 5077.24, 285.94, 345.1, 131.8, -85.3],
  ['ZK23', 'inclined', 2066.25, 5027.24, 283.86, 299.3, 130.7, -85.5],
  ['ZK24', 'inclined', 2352.28, 4893.06, 299.27, 298.7, 130.9, -87.6],
  ['ZK25', 'inclined', 2199.43, 4897.60, 272.00, 339.2, 131.5, -86.4],
  ['ZK26', 'inclined', 2109.27, 4710.18, 268.22, 323.2, 134.4, -84.2],
  ['ZK28', 'inclined', 2138.61, 4958.36, 272.00, 299.4, 133.5, -85.4],
  ['ZK30', 'inclined', 2417.80, 5106.80, 284.42, 345.3, 128.6, -85.5],
  ['ZK31', 'inclined', 2163.69, 5059.77, 274.76, 296.5, 129.6, -87.6],
  ['ZK32', 'inclined', 2312.67, 5068.80, 285.52, 316.7, 135.5, -86.4],
  ['ZK33', 'inclined', 2247.15, 4855.06, 297.79, 287.1, 135.1, -84.2],
  ['ZK34', 'inclined', 2421.22, 4965.49, 309.71, 262.3, 131.5, -85.4],
  ['ZK35', 'inclined', 2204.13, 5172.11, 311.67, 256.0, 133.1, -85.3],
  ['ZK36', 'inclined', 1967.97, 4706.62, 256.00, 321.0, 131.5, -85.5],
  ['ZK40', 'inclined', 2102.43, 4992.80, 272.00, 303.5, 130.2, -85.4],
  ['ZK42', 'inclined', 2040.33, 4637.75, 266.44, 214.3, 130.7, -85.5],
  ['ZK43', 'inclined', 2309.25, 5210.11, 288.00, 214.1, 130.9, -87.6],
  ['ZK44', 'inclined', 2004.15, 4672.18, 260.01, 214.6, 131.5, -86.4],
  ['ZK45', 'inclined', 2381.61, 5141.24, 280.00, 214.1, 134.4, -85.5],
  ['ZK46', 'inclined', 2203.78, 5028.72, 273.41, 213.8, 135.5, -87.6],
  ['ZK47', 'inclined', 2316.10, 4927.49, 299.30, 301.5, 135.1, -86.4],
  ['ZK48', 'inclined', 2033.49, 4920.36, 276.59, 212.7, 131.5, -84.2],
  ['ZK51', 'inclined', 2294.15, 4827.09, 301.72, 213.6, 128.5, -85.5],
  ['ZK52', 'inclined', 2522.92, 5144.80, 291.63, 227.7, 127.1, -85.5],
  ['ZK53', 'inclined', 2486.74, 5179.24, 286.00, 214.3, 128.8, -87.6],
  ['ZK54', 'inclined', 2000.73, 4813.49, 271.55, 216.0, 133.1, -86.4],
]

/* ============================================================================
 * 1. 几何准备：世界坐标 → 场景坐标，一次算好三套共用
 * ============================================================================ */

interface Seg {
  id: number
  no: string
  vertical: boolean
  p0: THREE.Vector3
  p1: THREE.Vector3
  dir: THREE.Vector3
  /** +Y(圆柱轴) → dir */
  qy: THREE.Quaternion
  /** +Z(圆环/圆盘法线) → dir */
  qz: THREE.Quaternion
  len: number
  mid: THREE.Vector3
  depth: number
  az: number
  dip: number
  collarZ: number
  endZ: number
  /** 孔底水平偏移（m） */
  dev: number
}

const UP = new THREE.Vector3(0, 1, 0)
const ZAX = new THREE.Vector3(0, 0, 1)

/** 局部原点取水平包围盒中心 + 最低孔口标高：与 frame.ts 的口径一致。 */
const SAMPLE = RAW.map(([no, type, e, n, z, depth, az, dip]) => ({
  no, type, e, n, z, depth, az, dip,
}))
const minE = Math.min(...SAMPLE.map((h) => h.e))
const maxE = Math.max(...SAMPLE.map((h) => h.e))
const minN = Math.min(...SAMPLE.map((h) => h.n))
const maxN = Math.max(...SAMPLE.map((h) => h.n))
const minZ = Math.min(...SAMPLE.map((h) => h.z))
const maxZ = Math.max(...SAMPLE.map((h) => h.z))
const cE = (minE + maxE) / 2
const cN = (minN + maxN) / 2

/** 世界(E,N,Z) → 场景(x=东, y=高程, z=-北)。原点标高取 minZ，孔口都在 y≥0。 */
function toScene(e: number, n: number, z: number): THREE.Vector3 {
  return new THREE.Vector3(e - cE, z - minZ, -(n - cN))
}

const SEGS: Seg[] = SAMPLE.map((h, i) => {
  const theta = ((90 - Math.abs(h.dip)) * Math.PI) / 180
  const phi = (h.az * Math.PI) / 180
  const dir = new THREE.Vector3(
    Math.sin(theta) * Math.sin(phi),
    -Math.cos(theta),
    -Math.sin(theta) * Math.cos(phi),
  ).normalize()
  const p0 = toScene(h.e, h.n, h.z)
  const p1 = p0.clone().addScaledVector(dir, h.depth)
  const mid = p0.clone().add(p1).multiplyScalar(0.5)
  return {
    id: i + 1,
    no: h.no,
    vertical: h.type === 'vertical',
    p0, p1, dir,
    qy: new THREE.Quaternion().setFromUnitVectors(UP, dir),
    qz: new THREE.Quaternion().setFromUnitVectors(ZAX, dir),
    len: h.depth,
    mid,
    depth: h.depth,
    az: h.az,
    dip: h.dip,
    collarZ: h.z,
    endZ: p1.y + minZ,
    dev: Math.hypot(p1.x - p0.x, p1.z - p0.z),
  }
})

const BOX = new THREE.Box3()
for (const s of SEGS) {
  BOX.expandByPoint(s.p0)
  BOX.expandByPoint(s.p1)
}
/** 承影面/网格所在的标高（最深孔底）：与 viewer.ts 的 `grid.position.y = box.min.y` 同口径 */
const FLOOR_Y = BOX.min.y
const SPAN_E = maxE - minE
const SPAN_N = maxN - minN
const DIAG = Math.hypot(SPAN_E, SPAN_N)
const TOTAL_LEN = SEGS.reduce((a, s) => a + s.depth, 0)
const V_COUNT = SEGS.filter((s) => s.vertical).length
/** 场景"加一点边"的包围盒（相机框选与线框容器共用，避免每处各写一遍） */
const BOX_PAD = BOX.clone().expandByScalar(Math.max(DIAG * 0.04, 12))

/* ============================================================================
 * 2. 底座：一个"能转、能缩放、按需渲染、能干净销毁"的空舞台
 * ============================================================================ */

/** 1 px 在该距离下等于多少米（屏幕恒定粗细的唯一口径）。 */
function worldPerPx(cam: THREE.PerspectiveCamera, heightPx: number, dist: number): number {
  return (2 * dist * Math.tan((cam.fov * Math.PI) / 360)) / Math.max(heightPx, 1)
}

interface Pose {
  pos: THREE.Vector3
  target: THREE.Vector3
}

interface Stage {
  scene: THREE.Scene
  camera: THREE.PerspectiveCamera
  controls: OrbitControls
  host: HTMLElement
  /** 绘制前回调（屏幕恒定粗细、标签尺寸、刻度环都挂在这里） */
  readonly hooks: Set<(cam: THREE.PerspectiveCamera, h: number) => void>
  readonly fog: THREE.Fog | null
  dirty(): void
  /** 强制同步画布尺寸（布局切换后立刻要重新框选时必须先调它） */
  resize(): void
  fit(box: THREE.Box3, pad?: number): void
  setView(v: 'iso' | 'top' | 'front'): void
  pose(): Pose
  applyPose(p: Pose): void
  dispose(): void
}

function createStage(
  host: HTMLElement,
  o: { fog?: number; tone?: 'aces' | 'none'; shadows?: boolean },
): Stage {
  const renderer = new THREE.WebGLRenderer({ antialias: true, alpha: true, powerPreference: 'high-performance' })
  renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2))
  renderer.setClearAlpha(0)
  renderer.outputColorSpace = THREE.SRGBColorSpace
  renderer.toneMapping = o.tone === 'aces' ? THREE.ACESFilmicToneMapping : THREE.NoToneMapping
  renderer.toneMappingExposure = 1.02
  if (o.shadows) {
    renderer.shadowMap.enabled = true
    renderer.shadowMap.type = THREE.PCFSoftShadowMap
  }
  renderer.domElement.style.display = 'block'
  // 必须显式给 CSS 尺寸：setSize(w, h, false) 只改绘制缓冲区，不改样式。
  // 在 2x 屏上画布元素会按 2160×960 的"固有尺寸"显示，容器里只看得到左上四分之一
  // （表现为"切单栏后画面被怼到脸上"，1x 屏上完全复现不出来）
  renderer.domElement.style.width = '100%'
  renderer.domElement.style.height = '100%'
  host.appendChild(renderer.domElement)

  const scene = new THREE.Scene()
  const fog = o.fog === undefined ? null : new THREE.Fog(o.fog, DIAG * 1.4, DIAG * 4.2)
  if (fog) scene.fog = fog

  const camera = new THREE.PerspectiveCamera(42, 1, 0.5, 40000)
  camera.position.set(0.75, 0.62, 1).normalize().multiplyScalar(DIAG * 1.8)

  const controls = new OrbitControls(camera, renderer.domElement)
  controls.enableDamping = true
  controls.dampingFactor = 0.08
  controls.rotateSpeed = 0.82
  controls.zoomSpeed = 0.9
  controls.panSpeed = 0.7
  controls.minDistance = 20
  controls.maxDistance = 12000

  const hooks = new Set<(cam: THREE.PerspectiveCamera, h: number) => void>()
  let dirty = true
  let raf = 0
  let disposed = false
  let w = 0
  let h = 0

  function draw() {
    if (disposed) return
    for (const cb of hooks) cb(camera, h)
    renderer.render(scene, camera)
  }

  function loop() {
    if (disposed) return
    raf = requestAnimationFrame(loop)
    const moved = controls.update()
    if (moved || dirty) {
      dirty = false
      draw()
    }
  }

  function resize() {
    const nw = host.clientWidth || 1
    const nh = host.clientHeight || 1
    if (nw === w && nh === h) return
    w = nw
    h = nh
    renderer.setSize(nw, nh, false)
    camera.aspect = nw / nh
    camera.updateProjectionMatrix()
    dirty = true
  }
  const ro = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(resize) : null
  ro?.observe(host)
  resize()

  function fit(box: THREE.Box3, pad = 1.12) {
    if (box.isEmpty()) return
    const center = box.getCenter(new THREE.Vector3())
    const dir = camera.position.clone().sub(controls.target)
    if (dir.lengthSq() < 1e-6) dir.set(0.75, 0.62, 1)
    dir.normalize()
    // 8 角点三轴投影：线状几何用包围球会白留一大截空白（见 viewer.ts 的推导）
    const right = new THREE.Vector3().crossVectors(camera.up, dir).normalize()
    if (right.lengthSq() < 1e-6) right.set(1, 0, 0)
    const up = new THREE.Vector3().crossVectors(dir, right).normalize()
    const tanV = Math.tan((camera.fov * Math.PI) / 360)
    const tanH = tanV * Math.max(camera.aspect, 1e-3)
    let need = 0
    const c = new THREE.Vector3()
    for (let i = 0; i < 8; i++) {
      c.set(i & 1 ? box.max.x : box.min.x, i & 2 ? box.max.y : box.min.y, i & 4 ? box.max.z : box.min.z).sub(center)
      const along = c.dot(dir)
      need = Math.max(need, Math.abs(c.dot(right)) / tanH + along, Math.abs(c.dot(up)) / tanV + along)
    }
    const dist = Math.max(need * pad, 1, camera.near * 2)
    camera.near = Math.max(0.1, dist / 6000)
    camera.far = Math.max(dist * 40, 4000)
    camera.updateProjectionMatrix()
    controls.target.copy(center)
    camera.position.copy(center).add(dir.multiplyScalar(dist))
    controls.update()
    if (fog) {
      fog.near = dist * 0.55
      fog.far = dist * 3.4
    }
    dirty = true
  }

  function setView(v: 'iso' | 'top' | 'front') {
    const target = controls.target.clone()
    const dist = camera.position.distanceTo(target) || DIAG
    const dirs = {
      iso: new THREE.Vector3(0.75, 0.62, 1),
      top: new THREE.Vector3(0, 1, 0.0001),
      front: new THREE.Vector3(0, 0.02, 1),
    }
    camera.position.copy(target).add(dirs[v].normalize().multiplyScalar(dist))
    controls.update()
    dirty = true
  }

  raf = requestAnimationFrame(loop)

  return {
    scene, camera, controls, host, hooks, fog,
    dirty() {
      dirty = true
    },
    resize, fit, setView,
    pose() {
      return { pos: camera.position.clone(), target: controls.target.clone() }
    },
    applyPose(p: Pose) {
      camera.position.copy(p.pos)
      controls.target.copy(p.target)
      camera.updateMatrixWorld()
      dirty = true
    },
    dispose() {
      disposed = true
      if (raf) cancelAnimationFrame(raf)
      ro?.disconnect()
      controls.dispose()
      scene.traverse((obj) => {
        const mesh = obj as THREE.Mesh
        mesh.geometry?.dispose()
        const mats = Array.isArray(mesh.material) ? mesh.material : mesh.material ? [mesh.material] : []
        for (const m of mats) {
          const map = (m as THREE.SpriteMaterial).map
          map?.dispose()
          m.dispose()
        }
      })
      scene.clear()
      renderer.dispose()
      renderer.forceContextLoss()
      if (renderer.domElement.parentNode === host) host.removeChild(renderer.domElement)
    },
  }
}

/* ============================================================================
 * 3. 通用零件：文字牌、刻度环、标高标尺
 * ============================================================================ */

interface TagLook {
  color: string
  bg: string
  border?: string
  mono?: boolean
  /** 目标屏幕字高（px），每帧按相机距离换算成世界尺寸 */
  px?: number
  glow?: string
  weight?: number
}

/** 生成面向相机的文字牌。`\n` 分行；尺寸在 sync 里按像素换算，缩放窗口字不变形。 */
function makeTag(text: string, look: TagLook): THREE.Sprite {
  const dpr = Math.min(window.devicePixelRatio || 1, 2)
  const fontPx = 40
  const padX = 14
  const padY = 9
  const lines = text.split('\n')
  const font = `${look.weight ?? 700} ${fontPx}px ${look.mono ? '"JetBrains Mono", ui-monospace, Consolas, monospace' : 'ui-sans-serif, system-ui, "Microsoft YaHei", sans-serif'}`

  const cv = document.createElement('canvas')
  const ctx = cv.getContext('2d')
  if (!ctx) throw new Error('无法创建 2D 画布')
  ctx.font = font
  const textW = Math.max(...lines.map((l) => ctx.measureText(l).width))
  const lh = fontPx * 1.28
  const w = Math.ceil(textW) + padX * 2
  const h = Math.ceil(lh * lines.length) + padY * 2
  cv.width = Math.ceil(w * dpr)
  cv.height = Math.ceil(h * dpr)
  ctx.scale(dpr, dpr)

  ctx.fillStyle = look.bg
  ctx.beginPath()
  ctx.roundRect(0, 0, w, h, Math.min(10, h * 0.28))
  ctx.fill()
  if (look.border) {
    ctx.strokeStyle = look.border
    ctx.lineWidth = 1.4
    ctx.stroke()
  }
  ctx.font = font
  ctx.fillStyle = look.color
  ctx.textBaseline = 'middle'
  ctx.shadowColor = look.glow ?? 'transparent'
  ctx.shadowBlur = look.glow ? 12 : 0
  lines.forEach((l, i) => ctx.fillText(l, padX, padY + lh * (i + 0.5)))

  const tex = new THREE.CanvasTexture(cv)
  tex.colorSpace = THREE.SRGBColorSpace
  tex.minFilter = THREE.LinearFilter
  const mat = new THREE.SpriteMaterial({ map: tex, transparent: true, depthWrite: false })
  const sp = new THREE.Sprite(mat)
  sp.userData.px = look.px ?? 15
  sp.userData.aspect = w / h
  sp.renderOrder = 5
  return sp
}

/** 按相机距离把文字牌换算成"屏幕字高恒为 px"的世界尺寸。 */
function syncTag(sp: THREE.Sprite, cam: THREE.PerspectiveCamera, hPx: number) {
  const d = cam.position.distanceTo(sp.position)
  const k = worldPerPx(cam, hPx, d)
  const worldH = (sp.userData.px as number) * k
  sp.scale.set(worldH * (sp.userData.aspect as number), worldH, 1)
}

interface TickSet {
  mesh: THREE.InstancedMesh
  sync(cam: THREE.PerspectiveCamera, hPx: number): void
}

/**
 * 孔深刻度环：每 `step` 米一道，垂直于孔轴。
 *
 * 用 InstancedMesh 一次画完整库的刻度（42 孔 × 7 道 = 294 个实例 = 1 个 draw call）。
 * 半径必须每帧按相机算（屏幕恒定），所以实例矩阵在 sync 里重算——294 次 compose 可忽略。
 */
function makeTicks(
  segs: Seg[],
  opts: { geo: THREE.BufferGeometry; mat: THREE.Material; px: number; step?: number; colors: [string, string] },
): TickSet {
  const step = opts.step ?? 50
  const items: { p: THREE.Vector3; q: THREE.Quaternion; k: number }[] = []
  for (const s of segs) {
    for (let d = step; d <= s.len - step * 0.35; d += step) {
      items.push({ p: s.p0.clone().addScaledVector(s.dir, d), q: s.qz, k: d / s.len })
    }
  }
  const mesh = new THREE.InstancedMesh(opts.geo, opts.mat, items.length)
  mesh.frustumCulled = false
  const c0 = new THREE.Color(opts.colors[0])
  const c1 = new THREE.Color(opts.colors[1])
  const tmpC = new THREE.Color()
  items.forEach((it, i) => {
    tmpC.copy(c0).lerp(c1, it.k)
    mesh.setColorAt(i, tmpC)
  })
  if (mesh.instanceColor) mesh.instanceColor.needsUpdate = true

  const m4 = new THREE.Matrix4()
  const sc = new THREE.Vector3()
  function sync(cam: THREE.PerspectiveCamera, hPx: number) {
    for (let i = 0; i < items.length; i++) {
      const it = items[i]
      const r = opts.px * worldPerPx(cam, hPx, cam.position.distanceTo(it.p))
      sc.set(r, r, r)
      m4.compose(it.p, it.q, sc)
      mesh.setMatrixAt(i, m4)
    }
    mesh.instanceMatrix.needsUpdate = true
  }
  return { mesh, sync }
}

/**
 * 标高标尺：竖线 + 每 50 m 一根短刻度 + 文字。
 *
 * 总览里"这根孔打多深"全靠它读——没有标尺，孔深只是个数字；有标尺，斜孔底落在哪个标高
 * 一眼就能对上。放在场景的西南角（不挡孔）。
 */
function buildRuler(o: {
  x: number
  z: number
  tickLen: number
  color: string
  label: TagLook
  glow?: boolean
}): { group: THREE.Group; tags: THREE.Sprite[] } {
  const g = new THREE.Group()
  const tags: THREE.Sprite[] = []
  const zTop = Math.floor((BOX.max.y + minZ) / 50) * 50
  const zBot = Math.ceil((BOX.min.y + minZ) / 50) * 50
  const yTop = zTop - minZ
  const yBot = zBot - minZ

  const mat = new THREE.LineBasicMaterial({ color: o.color, transparent: true, opacity: 0.8 })
  const pts = [
    new THREE.Vector3(o.x, yBot, o.z),
    new THREE.Vector3(o.x, yTop, o.z),
  ]
  g.add(new THREE.Line(new THREE.BufferGeometry().setFromPoints(pts), mat))

  const tickPts: THREE.Vector3[] = []
  for (let z = zBot; z <= zTop; z += 50) {
    const y = z - minZ
    const major = z % 100 === 0
    tickPts.push(new THREE.Vector3(o.x, y, o.z), new THREE.Vector3(o.x + (major ? o.tickLen * 1.9 : o.tickLen), y, o.z))
    // 只给整百米挂字：50 m 一根刻度是给"读深"用的，全都挂字会糊成一片（实测三块视口都糊）
    if (!major) continue
    const tag = makeTag(`${z}`, { ...o.label, px: 12 })
    tag.position.set(o.x + o.tickLen * 2.1, y, o.z)
    g.add(tag)
    tags.push(tag)
  }
  g.add(new THREE.LineSegments(new THREE.BufferGeometry().setFromPoints(tickPts), mat))
  return { group: g, tags }
}

const fmt = (v: number, d = 0) => v.toLocaleString('zh-CN', { minimumFractionDigits: d, maximumFractionDigits: d })

/* ============================================================================
 * 4. 视觉方案接口
 * ============================================================================ */

interface Visual {
  group: THREE.Group
  setSelected(id: number | null): void
  setLabels(v: boolean): void
  setTicks(v: boolean): void
  setRuler(v: boolean): void
  sync(cam: THREE.PerspectiveCamera, hPx: number): void
}

/** 三套方案共用的"孔身几何"：单位圆柱（沿 +Y、半径 1、高 1），只改 scale 与 rotation。 */
function unitCyl(radial = 16): THREE.CylinderGeometry {
  return new THREE.CylinderGeometry(1, 1, 1, radial, 1, true)
}

/* ============================================================================
 * 5. 方案 A · 写实工程风
 *    暖砂承影面 + PBR 金属 + 主光软阴影 + 孔口套管 + 孔底钻头 + 深度压暗
 * ============================================================================ */

function buildA(segs: Seg[]): Visual {
  const g = new THREE.Group()
  const s = DIAG / 555 // 尺度系数（这批数据 ≈1，写出来是为了换库时不至于错得离谱）

  /* ---- 环境反射：没有它，金属度 0.8 的杆子在只有平行光时是一片死灰 ----
     用一张上下渐变的等距柱贴图当环境（天光偏白、地反偏砂），够用且不用 PMREM。 */
  const envTex = (() => {
    const W = 128
    const H = 64
    const cv = document.createElement('canvas')
    cv.width = W
    cv.height = H
    const ctx = cv.getContext('2d')!
    const gr = ctx.createLinearGradient(0, 0, 0, H)
    gr.addColorStop(0, '#ffffff')
    gr.addColorStop(0.42, '#eaf0f7')
    gr.addColorStop(0.56, '#cabfa9')
    gr.addColorStop(1, '#7e7259')
    ctx.fillStyle = gr
    ctx.fillRect(0, 0, W, H)
    const t = new THREE.CanvasTexture(cv)
    t.mapping = THREE.EquirectangularReflectionMapping
    t.colorSpace = THREE.SRGBColorSpace
    return t
  })()

  /* ---- 光：半球（天光/地反）+ 主光（投阴影）+ 冷补光 ---- */
  const hemi = new THREE.HemisphereLight(0xf3f8ff, 0x6a6152, 1.0)
  g.add(hemi)
  const key = new THREE.DirectionalLight(0xfff4e0, 1.9)
  key.castShadow = true
  // 1024 就够：影子的作用是把孔压在地面上，不是展示投影精度；图越大影子越硬
  key.shadow.mapSize.set(1024, 1024)
  key.shadow.radius = 6
  key.shadow.bias = -0.0006
  // 杆子只有 2~3 m 粗，normalBias 给大了阴影会整根消失
  key.shadow.normalBias = 0.35
  // 光源抬到约 63°：孔长 300~380 m、场地只有 555×610 m，光一斜影子就有孔那么长，
  // 地上会多出一整套躺着的杆子，反而看不懂。抬到 63° 影子约 0.5 倍孔长，压得住地面又不抢主体。
  const keyDir = new THREE.Vector3(0.22, 1.5, 0.18).normalize()
  const radius = Math.max(SPAN_E, SPAN_N, Math.abs(FLOOR_Y)) * 0.85
  key.position.copy(keyDir).multiplyScalar(radius * 2.4)
  const sc = key.shadow.camera
  sc.left = -radius; sc.right = radius; sc.top = radius; sc.bottom = -radius
  sc.near = 1; sc.far = radius * 6
  // **改完视锥必须 updateProjectionMatrix**：DirectionalLightShadow 只在构造时算一次投影矩阵，
  // 不调这一行的话不管左右上下改成多少，阴影相机永远停在默认的 ±5 m 小盒子里 → 全场景无影（踩过）
  sc.updateProjectionMatrix()
  key.target.position.set(0, -radius * 0.15, 0)
  g.add(key, key.target)
  const fill = new THREE.DirectionalLight(0xa8c6de, 0.55)
  fill.position.set(-1.2, 0.55, -1.1).multiplyScalar(radius)
  g.add(fill)
  g.add(new THREE.AmbientLight(0xffffff, 0.3))

  /* ---- 承影面：暖砂地坪（受影，四周径向淡出）---- */
  const groundSize = Math.max(SPAN_E, SPAN_N) * 2.0
  const sandTex = (() => {
    const N = 256
    const cv = document.createElement('canvas')
    cv.width = cv.height = N
    const ctx = cv.getContext('2d')!
    ctx.fillStyle = '#c9bda2'
    ctx.fillRect(0, 0, N, N)
    // 细砂噪点：一层浅斑 + 一层深斑，避免整片死平
    for (let i = 0; i < 2600; i++) {
      const x = Math.random() * N
      const y = Math.random() * N
      const r = Math.random() * 1.8 + 0.4
      ctx.fillStyle = Math.random() > 0.5 ? 'rgba(255,250,236,0.30)' : 'rgba(120,105,80,0.22)'
      ctx.beginPath()
      ctx.arc(x, y, r, 0, Math.PI * 2)
      ctx.fill()
    }
    // 50 m 一道极浅的方格：给"米"一个参照，又不抢孔
    ctx.strokeStyle = 'rgba(110,96,72,0.16)'
    ctx.lineWidth = 1
    ctx.strokeRect(0.5, 0.5, N - 1, N - 1)
    const t = new THREE.CanvasTexture(cv)
    t.wrapS = t.wrapT = THREE.RepeatWrapping
    t.repeat.set(groundSize / 50, groundSize / 50)
    t.colorSpace = THREE.SRGBColorSpace
    t.anisotropy = 4
    return t
  })()
  // 径向 alpha：地坪边缘化进背景，否则那块"砂纸板"的硬边会很出戏
  const fadeTex = (() => {
    const N = 256
    const cv = document.createElement('canvas')
    cv.width = cv.height = N
    const ctx = cv.getContext('2d')!
    const rg = ctx.createRadialGradient(N / 2, N / 2, N * 0.12, N / 2, N / 2, N * 0.5)
    rg.addColorStop(0, 'rgba(255,255,255,1)')
    rg.addColorStop(0.55, 'rgba(255,255,255,0.85)')
    rg.addColorStop(1, 'rgba(255,255,255,0)')
    ctx.fillStyle = rg
    ctx.fillRect(0, 0, N, N)
    const t = new THREE.CanvasTexture(cv)
    return t
  })()
  const groundMat = new THREE.MeshStandardMaterial({
    map: sandTex, alphaMap: fadeTex, transparent: true, roughness: 1, metalness: 0,
  })
  const ground = new THREE.Mesh(new THREE.PlaneGeometry(groundSize, groundSize), groundMat)
  ground.rotation.x = -Math.PI / 2
  ground.position.y = FLOOR_Y
  ground.receiveShadow = true
  g.add(ground)

  /* ---- 共享几何 ---- */
  const bodyGeo = unitCyl(20)
  // 套管必须封口：开口圆柱从孔口上方看进去能透到内壁，整根杆就成了"玻璃管"
  const caseGeo = new THREE.CylinderGeometry(1, 1, 1, 20, 1, false)
  const bitGeo = new THREE.ConeGeometry(1, 1, 14)
  const ringGeo = new THREE.TorusGeometry(1, 0.2, 6, 18)

  const parts: {
    body: THREE.Mesh
    casing: THREE.Mesh
    ring: THREE.Mesh
    bit: THREE.Mesh
    m1: THREE.MeshStandardMaterial
    m2: THREE.MeshStandardMaterial
  }[] = []

  // 钢件压到中灰偏冷：浅砂底上必须有明度差，否则 42 根杆会糊成一片"玻璃管"
  const baseBody = new THREE.Color(0x5f6b79)
  const baseBodyV = new THREE.Color(0x7d8c9d)
  const baseAccent = new THREE.Color(0xb87333)
  const selBody = new THREE.Color(0xd8a13c)
  const selAccent = new THREE.Color(0xf6d79a)

  for (const sg of segs) {
    const bodyColor = sg.vertical ? baseBodyV : baseBody
    // 每个孔两套材质（杆身/孔口件 与 铜环）：只有"每孔独立材质"才能做到
    // "选中一个孔变亮、其余整体压暗"而不影响旁人。
    const m1 = new THREE.MeshStandardMaterial({
      color: bodyColor.clone(), metalness: 0.8, roughness: 0.45, envMap: envTex, envMapIntensity: 0.35,
      transparent: true, opacity: 1,
    })
    const m2 = new THREE.MeshStandardMaterial({
      color: baseAccent.clone(), metalness: 0.95, roughness: 0.26, envMap: envTex, envMapIntensity: 1,
      transparent: true, opacity: 1,
    })

    const body = new THREE.Mesh(bodyGeo, m1)
    body.position.copy(sg.mid)
    body.quaternion.copy(sg.qy)
    body.castShadow = true
    body.receiveShadow = true
    g.add(body)

    // 孔口套管：短一截更粗的暗钢，孔口"有实物"的关键
    const casingLen = 9 * s
    const casing = new THREE.Mesh(caseGeo, m1)
    casing.position.copy(sg.p0).addScaledVector(sg.dir, casingLen / 2)
    casing.quaternion.copy(sg.qy)
    casing.castShadow = true
    g.add(casing)

    const ring = new THREE.Mesh(ringGeo, m2)
    ring.position.copy(sg.p0)
    ring.quaternion.copy(sg.qz)
    g.add(ring)

    // 孔底钻头：锥体收尖，朝孔底方向
    const bitLen = 7 * s
    const bit = new THREE.Mesh(bitGeo, m1)
    bit.position.copy(sg.p1).addScaledVector(sg.dir, -bitLen / 2)
    bit.quaternion.copy(sg.qy)
    bit.castShadow = true
    g.add(bit)

    parts.push({ body, casing, ring, bit, m1, m2 })
  }

  /* ---- 孔深刻度：每 50 m 一道铜色细环 ---- */
  const ticks = makeTicks(segs, {
    geo: new THREE.TorusGeometry(1, 0.13, 4, 14),
    mat: new THREE.MeshStandardMaterial({
      color: 0xffffff, metalness: 0.6, roughness: 0.45, transparent: true, opacity: 0.55,
      envMap: envTex, envMapIntensity: 0.6,
    }),
    px: 4.6,
    colors: ['#b5a17c', '#7d7057'],
  })
  g.add(ticks.mesh)

  /* ---- 标高标尺 ---- */
  const ruler = buildRuler({
    x: BOX.min.x - 26 * s,
    z: BOX.max.z + 26 * s,
    tickLen: 11 * s,
    color: 0x8a7c62,
    label: { color: '#5b5142', bg: 'rgba(255,252,244,0.9)', border: '#cdbfa2', px: 11, weight: 600 },
  })
  g.add(ruler.group)

  /* ---- 孔号标签（懒建） ---- */
  const labelGroup = new THREE.Group()
  labelGroup.visible = false
  g.add(labelGroup)
  let labelsBuilt = false
  const labelTags: THREE.Sprite[] = []
  function buildLabels() {
    if (labelsBuilt) return
    for (const sg of segs) {
      const t = makeTag(sg.no, {
        color: '#4a4132', bg: 'rgba(255,252,244,0.9)', border: '#cfc1a4', px: 11, weight: 700,
      })
      t.position.copy(sg.p0).addScaledVector(UP, 16 * s)
      labelGroup.add(t)
      labelTags.push(t)
    }
    labelsBuilt = true
  }

  /* ---- 选中牌（单个复用） ---- */
  let selTag: THREE.Sprite | null = null
  const selGroup = new THREE.Group()
  g.add(selGroup)

  let selected: number | null = null
  let ticksOn = true
  let rulerOn = true

  function paint() {
    for (let i = 0; i < segs.length; i++) {
      const p = parts[i]
      const isSel = selected === segs[i].id
      const dim = selected !== null && !isSel
      const baseBodyC = segs[i].vertical ? baseBodyV : baseBody
      p.m1.color.copy(isSel ? selBody : baseBodyC)
      p.m1.emissive.setHex(isSel ? 0x2a1d05 : 0x000000)
      p.m1.opacity = dim ? 0.45 : 1
      p.m2.color.copy(isSel ? selAccent : baseAccent)
      p.m2.opacity = dim ? 0.34 : 1
      // 注意：**别在"压暗"时顺手关掉 castShadow**。本页默认就选中一个孔，
      // 一旦按"未选中就关阴影"写，全库 41 根杆会集体不投影，只剩选中那根有影子——
      // 画面看着"有阴影但很假"，正是这个原因（踩过，靠 probe 数 castShadow 数量才发现只有 3 个）。
    }
    ticks.mesh.visible = ticksOn
    ;(ticks.mesh.material as THREE.Material).opacity = selected === null ? 0.7 : 0.16
  }

  return {
    group: g,
    setSelected(id) {
      selected = id
      paint()
      selGroup.clear()
      selTag = null
      if (id === null) return
      const sg = segs.find((x) => x.id === id)
      if (!sg) return
      selTag = makeTag(`${sg.no}\n孔深 ${fmt(sg.depth, 1)} m`, {
        color: '#3f3628', bg: 'rgba(255,251,240,0.96)', border: '#b98b45', px: 14, weight: 700,
      })
      selTag.position.copy(sg.p0).addScaledVector(UP, 30 * s)
      selGroup.add(selTag)
    },
    setLabels(v) {
      if (v && !labelsBuilt) buildLabels()
      labelGroup.visible = v && labelsBuilt
      if (selTag) selTag.visible = true
    },
    setTicks(v) {
      ticksOn = v
      ticks.mesh.visible = v
    },
    setRuler(v) {
      rulerOn = v
      ruler.group.visible = v
    },
    sync(cam, hPx) {
      for (let i = 0; i < segs.length; i++) {
        const sg = segs[i]
        const p = parts[i]
        const k = worldPerPx(cam, hPx, cam.position.distanceTo(sg.mid))
        // 杆身 2.4 px 恒定粗细；但拉近到 0.5 m/px 以下时封顶在 3 m 半径，
        // 否则"屏幕恒定"会让一根钻杆近看有 8 m 粗，比孔距还宽
        const r = Math.min(Math.max(2.4 * k, 1e-4), DIAG * 0.0055)
        p.body.scale.set(r, sg.len, r)
        p.casing.scale.set(r * 2.5, 9 * s, r * 2.5)
        p.ring.scale.setScalar(Math.max(6.4 * k, 1e-4))
        p.bit.scale.set(r * 2.2, 7 * s, r * 2.2)
      }
      if (ticksOn) ticks.sync(cam, hPx)
      for (const t of labelTags) if (labelGroup.visible) syncTag(t, cam, hPx)
      if (selTag) syncTag(selTag, cam, hPx)
      if (rulerOn) for (const t of ruler.tags) syncTag(t, cam, hPx)
    },
  }
}

/* ============================================================================
 * 6. 方案 B · 科技可视化风
 *    全息靶环地面 + 青→深蓝深度渐变 + 外层辉光 + 孔口光晕 + 孔底棱晶 + 线框容器
 * ============================================================================ */

function buildB(segs: Seg[]): Visual {
  const g = new THREE.Group()
  const s = DIAG / 555

  /* ---- 地面：全息靶环 + 十字准线 + 中心径向光晕 ---- */
  const floor = new THREE.Group()
  floor.position.y = FLOOR_Y
  g.add(floor)

  const glowTex = (() => {
    const N = 256
    const cv = document.createElement('canvas')
    cv.width = cv.height = N
    const ctx = cv.getContext('2d')!
    const rg = ctx.createRadialGradient(N / 2, N / 2, 0, N / 2, N / 2, N / 2)
    rg.addColorStop(0, 'rgba(56,189,248,0.55)')
    rg.addColorStop(0.45, 'rgba(14,116,144,0.18)')
    rg.addColorStop(1, 'rgba(8,47,73,0)')
    ctx.fillStyle = rg
    ctx.fillRect(0, 0, N, N)
    const t = new THREE.CanvasTexture(cv)
    t.colorSpace = THREE.SRGBColorSpace
    return t
  })()
  const haloPlane = new THREE.Mesh(
    new THREE.PlaneGeometry(DIAG * 2.4, DIAG * 2.4),
    new THREE.MeshBasicMaterial({ map: glowTex, transparent: true, depthWrite: false, blending: THREE.AdditiveBlending, opacity: 0.9 }),
  )
  haloPlane.rotation.x = -Math.PI / 2
  floor.add(haloPlane)

  const ringMat = new THREE.LineBasicMaterial({ color: 0x22d3ee, transparent: true, opacity: 0.34 })
  const ringMat2 = new THREE.LineBasicMaterial({ color: 0x22d3ee, transparent: true, opacity: 0.14 })
  for (const rr of [0.32, 0.52, 0.72, 0.92]) {
    const pts: THREE.Vector3[] = []
    const R = (Math.max(SPAN_E, SPAN_N) * 0.5) / 0.92 * rr
    for (let i = 0; i <= 96; i++) {
      const a = (i / 96) * Math.PI * 2
      pts.push(new THREE.Vector3(Math.cos(a) * R, 0, Math.sin(a) * R))
    }
    floor.add(new THREE.Line(new THREE.BufferGeometry().setFromPoints(pts), rr > 0.7 ? ringMat2 : ringMat))
  }
  // 十字准线 + 网格（稀疏，只作"米"的参照）
  const gridPts: THREE.Vector3[] = []
  const half = Math.max(SPAN_E, SPAN_N) * 0.72
  for (let v = -half; v <= half; v += 100) {
    gridPts.push(new THREE.Vector3(v, 0, -half), new THREE.Vector3(v, 0, half))
    gridPts.push(new THREE.Vector3(-half, 0, v), new THREE.Vector3(half, 0, v))
  }
  floor.add(new THREE.LineSegments(new THREE.BufferGeometry().setFromPoints(gridPts), new THREE.LineBasicMaterial({ color: 0x1e5f80, transparent: true, opacity: 0.8 })))
  const crossMat = new THREE.LineBasicMaterial({ color: 0x67e8f9, transparent: true, opacity: 0.5 })
  floor.add(new THREE.Line(new THREE.BufferGeometry().setFromPoints([new THREE.Vector3(-half, 0, 0), new THREE.Vector3(half, 0, 0)]), crossMat))
  floor.add(new THREE.Line(new THREE.BufferGeometry().setFromPoints([new THREE.Vector3(0, 0, -half), new THREE.Vector3(0, 0, half)]), crossMat))

  /* ---- 孔身：内芯（深度渐变）+ 外辉光壳 ---- */
  // 直孔/斜孔仍要能一眼分开，所以做两份渐变几何：直孔 青→深蓝，斜孔 紫→靛。
  // 渐变写在顶点色里（沿 +Y 从孔口到孔底），42 个孔共用几何，缩放/旋转各自独立。
  function gradCyl(top: number, bottom: number, capped = false): THREE.CylinderGeometry {
    const geo = capped ? new THREE.CylinderGeometry(1, 1, 1, 14, 1, false) : unitCyl(14)
    const pos = geo.getAttribute('position') as THREE.BufferAttribute
    const col = new Float32Array(pos.count * 3)
    const c0 = new THREE.Color(top)
    const c1 = new THREE.Color(bottom)
    for (let i = 0; i < pos.count; i++) {
      const t = 1 - (pos.getY(i) + 0.5) // 0=孔口 1=孔底
      const c = c0.clone().lerp(c1, Math.min(1, t * 1.15)).multiplyScalar(1 - 0.1 * t)
      col[i * 3] = c.r
      col[i * 3 + 1] = c.g
      col[i * 3 + 2] = c.b
    }
    geo.setAttribute('color', new THREE.BufferAttribute(col, 3))
    return geo
  }
  const coreGeoV = gradCyl(0x67e8f9, 0x2563eb, true)
  const coreGeoI = gradCyl(0xd8b4fe, 0x4f46e5, true)
  const glowGeo = unitCyl(10)

  const haloMat = (() => {
    const N = 128
    const cv = document.createElement('canvas')
    cv.width = cv.height = N
    const ctx = cv.getContext('2d')!
    const rg = ctx.createRadialGradient(N / 2, N / 2, 0, N / 2, N / 2, N / 2)
    rg.addColorStop(0, 'rgba(165,243,252,0.9)')
    rg.addColorStop(0.3, 'rgba(34,211,238,0.5)')
    rg.addColorStop(1, 'rgba(34,211,238,0)')
    ctx.fillStyle = rg
    ctx.fillRect(0, 0, N, N)
    const t = new THREE.CanvasTexture(cv)
    t.colorSpace = THREE.SRGBColorSpace
    return new THREE.SpriteMaterial({ map: t, transparent: true, depthWrite: false, blending: THREE.AdditiveBlending })
  })()

  const octGeo = new THREE.OctahedronGeometry(1, 0)
  const ringGeo = new THREE.TorusGeometry(1, 0.1, 4, 20)

  const parts: {
    core: THREE.Mesh
    glow: THREE.Mesh
    sprite: THREE.Sprite
    spriteMat: THREE.SpriteMaterial
    oct: THREE.Mesh
    collarRing: THREE.Mesh
    mCore: THREE.MeshBasicMaterial
    mGlow: THREE.MeshBasicMaterial
    mOct: THREE.MeshBasicMaterial
    mRing: THREE.MeshBasicMaterial
    /** 孔别本色（直孔青 / 斜孔紫） */
    tint: number
  }[] = []

  const baseCore = new THREE.Color(0xffffff)
  const selCore = new THREE.Color(0xffffff)

  for (const sg of segs) {
    const tint = sg.vertical ? 0x22d3ee : 0x8b5cf6
    const mCore = new THREE.MeshBasicMaterial({ color: baseCore.clone(), vertexColors: true, transparent: true, opacity: 1 })
    const mGlow = new THREE.MeshBasicMaterial({
      color: tint, transparent: true, opacity: 0.12, depthWrite: false, blending: THREE.AdditiveBlending, side: THREE.DoubleSide,
    })
    const core = new THREE.Mesh(sg.vertical ? coreGeoV : coreGeoI, mCore)
    core.position.copy(sg.mid)
    core.quaternion.copy(sg.qy)
    g.add(core)

    const glow = new THREE.Mesh(glowGeo, mGlow)
    glow.position.copy(sg.mid)
    glow.quaternion.copy(sg.qy)
    g.add(glow)

    const spriteMat = haloMat.clone()
    spriteMat.color.setHex(tint)
    const sprite = new THREE.Sprite(spriteMat)
    sprite.position.copy(sg.p0)
    g.add(sprite)

    const mOct = new THREE.MeshBasicMaterial({ color: tint, transparent: true, opacity: 0.95 })
    const oct = new THREE.Mesh(octGeo, mOct)
    oct.position.copy(sg.p1)
    oct.quaternion.copy(sg.qz)
    g.add(oct)

    const mRing = new THREE.MeshBasicMaterial({ color: tint, transparent: true, opacity: 0.85 })
    const collarRing = new THREE.Mesh(ringGeo, mRing)
    collarRing.position.copy(sg.p0)
    collarRing.quaternion.copy(sg.qz)
    g.add(collarRing)

    parts.push({ core, glow, sprite, spriteMat, oct, collarRing, mCore, mGlow, mOct, mRing, tint })
  }

  /* ---- 刻度环（叠加发光） ---- */
  const ticks = makeTicks(segs, {
    geo: new THREE.TorusGeometry(1, 0.09, 4, 16),
    mat: new THREE.MeshBasicMaterial({
      color: 0xffffff, transparent: true, opacity: 0.6, depthWrite: false, blending: THREE.AdditiveBlending,
    }),
    px: 4.6,
    colors: ['#a5f3fc', '#3b82f6'],
  })
  g.add(ticks.mesh)

  /* ---- 全息容器：包围盒线框 ---- */
  const cage = new THREE.LineSegments(
    new THREE.EdgesGeometry(new THREE.BoxGeometry(BOX.max.x - BOX.min.x + 40 * s, BOX.max.y - BOX.min.y + 40 * s, BOX.max.z - BOX.min.z + 40 * s)),
    new THREE.LineBasicMaterial({ color: 0x22d3ee, transparent: true, opacity: 0.14 }),
  )
  cage.position.set((BOX.max.x + BOX.min.x) / 2, (BOX.max.y + BOX.min.y) / 2, (BOX.max.z + BOX.min.z) / 2)
  g.add(cage)

  /* ---- 标高光尺 ---- */
  const ruler = buildRuler({
    x: BOX.max.x + 30 * s,
    z: BOX.min.z - 30 * s,
    tickLen: 12 * s,
    color: 0x22d3ee,
    label: { color: '#a5f3fc', bg: 'rgba(4,16,30,0.72)', border: 'rgba(34,211,238,0.45)', mono: true, px: 11, weight: 600, glow: 'rgba(34,211,238,0.8)' },
  })
  g.add(ruler.group)

  const labelGroup = new THREE.Group()
  labelGroup.visible = false
  g.add(labelGroup)
  let labelsBuilt = false
  const labelTags: THREE.Sprite[] = []
  function buildLabels() {
    if (labelsBuilt) return
    for (const sg of segs) {
      const t = makeTag(sg.no, {
        color: '#a5f3fc', bg: 'rgba(5,18,34,0.7)', border: 'rgba(34,211,238,0.5)', mono: true, px: 10.5, weight: 600, glow: 'rgba(34,211,238,0.85)',
      })
      t.position.copy(sg.p0).addScaledVector(UP, 18 * s)
      labelGroup.add(t)
      labelTags.push(t)
    }
    labelsBuilt = true
  }

  const selGroup = new THREE.Group()
  g.add(selGroup)
  let selTag: THREE.Sprite | null = null
  let selected: number | null = null
  let ticksOn = true
  let rulerOn = true

  function paint() {
    for (let i = 0; i < segs.length; i++) {
      const p = parts[i]
      const isSel = selected === segs[i].id
      const dim = selected !== null && !isSel
      p.mCore.color.copy(isSel ? selCore : baseCore)
      p.mCore.opacity = dim ? 0.42 : 1
      p.mGlow.color.setHex(isSel ? 0xffffff : p.tint)
      p.mGlow.opacity = dim ? 0.03 : isSel ? 0.3 : 0.12
      p.mOct.color.setHex(isSel ? 0xffffff : p.tint)
      p.mOct.opacity = dim ? 0.3 : 0.95
      p.mRing.color.setHex(isSel ? 0xffffff : p.tint)
      p.mRing.opacity = dim ? 0.12 : 0.85
      p.spriteMat.opacity = dim ? 0.08 : isSel ? 1 : 0.72
    }
    ticks.mesh.visible = ticksOn
    ;(ticks.mesh.material as THREE.Material).opacity = selected === null ? 0.6 : 0.16
  }

  return {
    group: g,
    setSelected(id) {
      selected = id
      paint()
      selGroup.clear()
      selTag = null
      if (id === null) return
      const sg = segs.find((x) => x.id === id)
      if (!sg) return
      selTag = makeTag(`${sg.no}  ${fmt(sg.depth, 1)}m`, {
        color: '#ecfeff', bg: 'rgba(4,22,40,0.86)', border: 'rgba(165,243,252,0.8)', mono: true, px: 13.5, weight: 700, glow: 'rgba(34,211,238,1)',
      })
      selTag.position.copy(sg.p0).addScaledVector(UP, 32 * s)
      selGroup.add(selTag)
    },
    setLabels(v) {
      if (v && !labelsBuilt) buildLabels()
      labelGroup.visible = v && labelsBuilt
    },
    setTicks(v) {
      ticksOn = v
      ticks.mesh.visible = v
    },
    setRuler(v) {
      rulerOn = v
      ruler.group.visible = v
    },
    sync(cam, hPx) {
      for (let i = 0; i < segs.length; i++) {
        const sg = segs[i]
        const p = parts[i]
        const k = worldPerPx(cam, hPx, cam.position.distanceTo(sg.mid))
        const r = Math.max(1.5 * k, 1e-4)
        p.core.scale.set(r, sg.len, r)
        // 辉光壳别开太宽：3.6 倍时 42 根杆的雾气会连成一片，整库视角糊成一根烟囱
        p.glow.scale.set(r * 2.7, sg.len, r * 2.7)
        p.oct.scale.setScalar(Math.max(5 * k, 1e-4))
        p.collarRing.scale.setScalar(Math.max(5.6 * k, 1e-4))
        // 孔口光晕：世界尺寸按屏幕 46 px 给，拉远不糊成一片
        const halo = 46 * worldPerPx(cam, hPx, cam.position.distanceTo(sg.p0))
        p.sprite.scale.set(halo, halo, 1)
      }
      if (ticksOn) ticks.sync(cam, hPx)
      for (const t of labelTags) if (labelGroup.visible) syncTag(t, cam, hPx)
      if (selTag) syncTag(selTag, cam, hPx)
      if (rulerOn) for (const t of ruler.tags) syncTag(t, cam, hPx)
    },
  }
}

/* ============================================================================
 * 7. 方案 C · 简洁专业风
 *    白纸细线 + 制图符号（孔口空心圆/孔底实心点）+ 50 m 短刻度 + 投影虚线
 * ============================================================================ */

function buildC(segs: Seg[]): Visual {
  const g = new THREE.Group()
  const s = DIAG / 555

  /* ---- 地面：浅灰方格（50 m / 100 m 两级）+ 边框 ---- */
  const half = Math.max(SPAN_E, SPAN_N) * 0.78
  const finePts: THREE.Vector3[] = []
  const boldPts: THREE.Vector3[] = []
  for (let v = -half; v <= half + 0.01; v += 50) {
    const arr = v % 100 === 0 ? boldPts : finePts
    arr.push(new THREE.Vector3(v, FLOOR_Y, -half), new THREE.Vector3(v, FLOOR_Y, half))
    arr.push(new THREE.Vector3(-half, FLOOR_Y, v), new THREE.Vector3(half, FLOOR_Y, v))
  }
  g.add(new THREE.LineSegments(new THREE.BufferGeometry().setFromPoints(finePts), new THREE.LineBasicMaterial({ color: 0xdbe4ef })))
  g.add(new THREE.LineSegments(new THREE.BufferGeometry().setFromPoints(boldPts), new THREE.LineBasicMaterial({ color: 0xbfcbdb })))
  const border = new THREE.LineSegments(
    new THREE.BufferGeometry().setFromPoints([
      new THREE.Vector3(-half, FLOOR_Y, -half), new THREE.Vector3(half, FLOOR_Y, -half),
      new THREE.Vector3(half, FLOOR_Y, -half), new THREE.Vector3(half, FLOOR_Y, half),
      new THREE.Vector3(half, FLOOR_Y, half), new THREE.Vector3(-half, FLOOR_Y, half),
      new THREE.Vector3(-half, FLOOR_Y, half), new THREE.Vector3(-half, FLOOR_Y, -half),
    ]),
    new THREE.LineBasicMaterial({ color: 0xcbd5e1 }),
  )
  g.add(border)

  /* ---- 孔身：细管 + 孔口空心圆 + 孔底实心点 ---- */
  const bodyGeo = unitCyl(10)
  const collarGeo = new THREE.RingGeometry(1, 1.55, 22)
  const dotGeo = new THREE.SphereGeometry(1, 10, 8)

  interface Part {
    body: THREE.Mesh
    collar: THREE.Mesh
    dot: THREE.Mesh
    m1: THREE.MeshBasicMaterial
    m2: THREE.MeshBasicMaterial
  }
  const parts: Part[] = []

  const C_VERT = new THREE.Color(0x1d4ed8)
  const C_INCL = new THREE.Color(0x5b21b6)
  const C_SEL = new THREE.Color(0x0f172a)

  for (const sg of segs) {
    const base = sg.vertical ? C_VERT : C_INCL
    const m1 = new THREE.MeshBasicMaterial({ color: base.clone(), transparent: true, opacity: 1 })
    const m2 = new THREE.MeshBasicMaterial({ color: base.clone(), transparent: true, opacity: 1, side: THREE.DoubleSide })

    const body = new THREE.Mesh(bodyGeo, m1)
    body.position.copy(sg.mid)
    body.quaternion.copy(sg.qy)
    g.add(body)

    const collar = new THREE.Mesh(collarGeo, m2)
    collar.position.copy(sg.p0)
    collar.quaternion.copy(sg.qz)
    g.add(collar)

    const dot = new THREE.Mesh(dotGeo, m1)
    dot.position.copy(sg.p1)
    g.add(dot)

    parts.push({ body, collar, dot, m1, m2 })
  }

  /* ---- 50 m 短刻度：跟卷尺一样，读深靠它 ---- */
  const ticks = makeTicks(segs, {
    geo: new THREE.TorusGeometry(1, 0.115, 4, 12),
    mat: new THREE.MeshBasicMaterial({ color: 0xffffff, transparent: true, opacity: 0.55 }),
    px: 3.4,
    colors: ['#7b8ba2', '#b3bfd0'],
  })
  g.add(ticks.mesh)

  /* ---- 标高标尺 ---- */
  const ruler = buildRuler({
    x: BOX.min.x - 30 * s,
    z: BOX.max.z + 30 * s,
    tickLen: 12 * s,
    color: 0x94a3b8,
    label: { color: '#64748b', bg: 'rgba(255,255,255,0.92)', border: '#e2e8f0', mono: true, px: 10.5, weight: 500 },
  })
  g.add(ruler.group)

  /* ---- 投影虚线：选中孔从孔底垂直投到承影面，标出偏移 ---- */
  const projGroup = new THREE.Group()
  g.add(projGroup)
  let projLabel: THREE.Sprite | null = null

  const labelGroup = new THREE.Group()
  labelGroup.visible = false
  g.add(labelGroup)
  let labelsBuilt = false
  const labelTags: THREE.Sprite[] = []
  function buildLabels() {
    if (labelsBuilt) return
    for (const sg of segs) {
      const t = makeTag(sg.no, { color: '#334155', bg: 'rgba(255,255,255,0.94)', border: '#dbe3ee', mono: true, px: 10, weight: 600 })
      t.position.copy(sg.p0).addScaledVector(UP, 15 * s)
      labelGroup.add(t)
      labelTags.push(t)
    }
    labelsBuilt = true
  }

  const selGroup = new THREE.Group()
  g.add(selGroup)
  let selTag: THREE.Sprite | null = null
  let selected: number | null = null
  let ticksOn = true
  let rulerOn = true

  function paint() {
    for (let i = 0; i < segs.length; i++) {
      const p = parts[i]
      const isSel = selected === segs[i].id
      const dim = selected !== null && !isSel
      p.m1.color.copy(isSel ? C_SEL : segs[i].vertical ? C_VERT : C_INCL)
      p.m2.color.copy(isSel ? C_SEL : segs[i].vertical ? C_VERT : C_INCL)
      p.m1.opacity = dim ? 0.62 : 1
      p.m2.opacity = dim ? 0.5 : 1
    }
    ticks.mesh.visible = ticksOn
    ;(ticks.mesh.material as THREE.Material).opacity = selected === null ? 0.95 : 0.12
  }

  return {
    group: g,
    setSelected(id) {
      selected = id
      paint()
      selGroup.clear()
      projGroup.clear()
      selTag = null
      projLabel = null
      if (id === null) return
      const sg = segs.find((x) => x.id === id)
      if (!sg) return

      selTag = makeTag(`${sg.no} · ${fmt(sg.depth, 1)}m`, {
        color: '#0f172a', bg: 'rgba(255,255,255,0.97)', border: '#94a3b8', mono: true, px: 12, weight: 600,
      })
      selTag.position.copy(sg.p0).addScaledVector(UP, 28 * s)
      selGroup.add(selTag)

      // 投影虚线：孔底 → 水平面同点 + 到孔口的水平虚线（ΔL）
      const foot = new THREE.Vector3(sg.p1.x, FLOOR_Y, sg.p1.z)
      const dashMat = new THREE.LineDashedMaterial({ color: 0x94a3b8, dashSize: 9 * s, gapSize: 7 * s, transparent: true, opacity: 0.95 })
      const vline = new THREE.Line(new THREE.BufferGeometry().setFromPoints([sg.p1.clone(), foot]), dashMat)
      vline.computeLineDistances()
      projGroup.add(vline)
      const hMat = new THREE.LineDashedMaterial({ color: 0x94a3b8, dashSize: 9 * s, gapSize: 7 * s, transparent: true, opacity: 0.7 })
      const hline = new THREE.Line(
        new THREE.BufferGeometry().setFromPoints([foot, new THREE.Vector3(sg.p0.x, FLOOR_Y, sg.p0.z)]),
        hMat,
      )
      hline.computeLineDistances()
      projGroup.add(hline)
      const sv = new THREE.Mesh(new THREE.SphereGeometry(1, 8, 6), new THREE.MeshBasicMaterial({ color: 0x94a3b8 }))
      sv.position.copy(foot)
      sv.scale.setScalar(Math.max(2.4 * s, 1))
      projGroup.add(sv)

      projLabel = makeTag(`偏移 ${fmt(sg.dev, 1)} m`, {
        color: '#475569', bg: 'rgba(255,255,255,0.94)', border: '#e2e8f0', mono: true, px: 10, weight: 500,
      })
      projLabel.position.copy(foot).add(new THREE.Vector3(0, 14 * s, 0))
      projGroup.add(projLabel)
    },
    setLabels(v) {
      if (v && !labelsBuilt) buildLabels()
      labelGroup.visible = v && labelsBuilt
    },
    setTicks(v) {
      ticksOn = v
      ticks.mesh.visible = v
    },
    setRuler(v) {
      rulerOn = v
      ruler.group.visible = v
    },
    sync(cam, hPx) {
      for (let i = 0; i < segs.length; i++) {
        const sg = segs[i]
        const p = parts[i]
        const k = worldPerPx(cam, hPx, cam.position.distanceTo(sg.mid))
        const r = Math.max(2.3 * k, 1e-4)
        p.body.scale.set(r, sg.len, r)
        p.collar.scale.setScalar(Math.max(4.2 * k, 1e-4))
        p.dot.scale.setScalar(Math.max(2.2 * k, 1e-4))
      }
      if (ticksOn) ticks.sync(cam, hPx)
      for (const t of labelTags) if (labelGroup.visible) syncTag(t, cam, hPx)
      if (selTag) syncTag(selTag, cam, hPx)
      if (projLabel) syncTag(projLabel, cam, hPx)
      if (rulerOn) for (const t of ruler.tags) syncTag(t, cam, hPx)
    },
  }
}

/* ============================================================================
 * 8. HUD：三套共用的骨架，配色由 CSS 按 data-style 覆盖
 * ============================================================================ */

/**
 * 图例：三项编码在四套方案里含义完全一致（直孔 / 斜孔 / 选中）+ 第 4 项"50 m 刻度"，
 * 只换画法。图例不一致等于悄悄改数据含义，这条在三套里必须对齐。
 */
const LEGEND: Record<string, [string, string][]> = {
  A: [['#b6c3d2', `直孔 ${V_COUNT}`], ['#9aa5b2', `斜孔 ${SEGS.length - V_COUNT}`], ['#d8a13c', '选中'], ['#e2cfa4', '50 m 刻度']],
  B: [['#22d3ee', `直孔 ${V_COUNT}`], ['#8b5cf6', `斜孔 ${SEGS.length - V_COUNT}`], ['#ffffff', '选中'], ['#a5f3fc', '50 m 刻度']],
  C: [['#2563eb', `直孔 ${V_COUNT}`], ['#6d28d9', `斜孔 ${SEGS.length - V_COUNT}`], ['#0f172a', '选中'], ['#94a3b8', '50 m 刻度']],
}

function el<K extends keyof HTMLElementTagNameMap>(tag: K, cls: string, html = ''): HTMLElementTagNameMap[K] {
  const n = document.createElement(tag)
  n.className = cls
  if (html) n.innerHTML = html
  return n
}

function mountHUD(card: HTMLElement, kind: 'A' | 'B' | 'C'): { sel: HTMLElement } {
  const vp = card.querySelector('.vp') as HTMLElement

  const stats = el('div', 'hud hud-stats')
  const items: [string, string][] = [
    [`${SEGS.length}`, '孔'],
    [fmt(TOTAL_LEN, 0), '总进尺 m'],
    [`${fmt(SPAN_E, 0)}×${fmt(SPAN_N, 0)}`, '跨度 m'],
    [`${fmt(minZ, 0)}–${fmt(maxZ, 0)}`, '孔口标高'],
  ]
  for (const [v, k] of items) stats.appendChild(el('div', 'st', `<b>${v}</b><span>${k}</span>`))
  vp.appendChild(stats)

  const legend = el('div', 'hud hud-legend')
  for (const [c, t] of LEGEND[kind]) {
    legend.appendChild(el('span', '', `<i style="background:${c}"></i>${t}`))
  }
  vp.appendChild(legend)

  const sel = el('div', 'hud hud-sel', '点选钻孔查看读数')
  vp.appendChild(sel)

  vp.appendChild(el('div', 'hud hud-tip', '拖拽旋转 · 滚轮缩放'))
  return { sel }
}

/* ============================================================================
 * 9. 装配：三块舞台 + 联动 + 工具栏
 * ============================================================================ */

interface Card {
  el: HTMLElement
  kind: 'A' | 'B' | 'C'
  stage: Stage
  visual: Visual
  hud: { sel: HTMLElement }
}

const stageRoot = document.getElementById('stage') as HTMLElement
const cards: Card[] = []
const BUILDERS = { A: buildA, B: buildB, C: buildC } as const
const STAGE_OPTS = {
  A: { tone: 'aces' as const, shadows: true, fog: 0xd9d2c0 },
  B: { tone: 'none' as const },
  C: { tone: 'none' as const },
}

for (const cardEl of Array.from(stageRoot.querySelectorAll<HTMLElement>('.card'))) {
  const kind = cardEl.dataset.style as 'A' | 'B' | 'C'
  const host = cardEl.querySelector('.host') as HTMLElement
  const stage = createStage(host, STAGE_OPTS[kind])
  const visual = BUILDERS[kind](SEGS)
  stage.scene.add(visual.group)
  stage.hooks.add((cam, h) => visual.sync(cam, h))
  const hud = mountHUD(cardEl, kind)
  cards.push({ el: cardEl, kind, stage, visual, hud })
}

/* ---- 初始视角：轴测 + 框住整库 ---- */
for (const c of cards) c.stage.fit(BOX_PAD, 1.06)

/* ---- 相机联动：谁在动就广播给另外两个 ---- */
let syncing = false
for (const c of cards) {
  c.stage.controls.addEventListener('change', () => {
    // 隐藏的那两块一律不参与：它们被 display:none 后画布尺寸为 0，但 OrbitControls 的阻尼
    // 仍在跑，change 事件会把切换前的旧机位广播回可见那块（表现为切单栏后画面被怼到脸上）
    if (syncing || c.el.hidden) return
    syncing = true
    const p = c.stage.pose()
    for (const o of cards) if (o !== c && !o.el.hidden) o.stage.applyPose(p)
    syncing = false
  })
}

/* ---- 点选 ---- */

function screenOf(c: Card, v: THREE.Vector3): { x: number; y: number } | null {
  const r = c.stage.host.getBoundingClientRect()
  if (!r.width || !r.height) return null
  const p = v.clone().project(c.stage.camera)
  return { x: ((p.x + 1) / 2) * r.width, y: ((1 - p.y) / 2) * r.height }
}

function distToSeg(p: { x: number; y: number }, a: { x: number; y: number }, b: { x: number; y: number }): number {
  const dx = b.x - a.x
  const dy = b.y - a.y
  const l2 = dx * dx + dy * dy
  if (l2 < 1e-6) return Math.hypot(p.x - a.x, p.y - a.y)
  let t = ((p.x - a.x) * dx + (p.y - a.y) * dy) / l2
  t = Math.max(0, Math.min(1, t))
  return Math.hypot(p.x - (a.x + t * dx), p.y - (a.y + t * dy))
}

function pick(c: Card, clientX: number, clientY: number): number | null {
  const r = c.stage.host.getBoundingClientRect()
  const m = { x: clientX - r.left, y: clientY - r.top }
  let best: number | null = null
  let bestD = 16
  for (const sg of SEGS) {
    const a = screenOf(c, sg.p0)
    const b = screenOf(c, sg.p1)
    if (!a || !b) continue
    const d = distToSeg(m, a, b)
    if (d <= bestD) {
      bestD = d
      best = sg.id
    }
  }
  return best
}

function select(id: number | null) {
  for (const c of cards) c.visual.setSelected(id)
  const sg = id === null ? undefined : SEGS.find((x) => x.id === id)
  for (const c of cards) {
    c.hud.sel.innerHTML = sg
      ? `<b>${sg.no}</b> · ${fmt(sg.depth, 1)} m<br>倾角 ${fmt(sg.dip, 1)}° · 方位 ${fmt(sg.az, 1)}°<br>孔底 Z ${fmt(sg.endZ, 1)} · 偏移 ${fmt(sg.dev, 1)} m`
      : '点选钻孔查看读数'
  }
}

for (const c of cards) {
  const dom = c.stage.controls.domElement
  let down: { x: number; y: number } | null = null
  dom.addEventListener('pointerdown', (e) => {
    down = { x: e.clientX, y: e.clientY }
  })
  dom.addEventListener('pointerup', (e) => {
    if (!down) return
    const moved = Math.hypot(e.clientX - down.x, e.clientY - down.y)
    down = null
    if (moved > 4) return // 拖动就是转视角，不选孔
    select(pick(c, e.clientX, e.clientY))
  })
  dom.style.cursor = 'grab'
}

/* ---- 工具栏 ---- */
type Layout = 'compare' | 'A' | 'B' | 'C'
let view: 'iso' | 'top' | 'front' = 'iso'

function applyLayout(next: Layout) {
  stageRoot.classList.toggle('solo', next !== 'compare')
  for (const c of cards) {
    const hide = next !== 'compare' && c.kind !== next
    c.el.hidden = hide
    // 关掉隐藏视口的交互：否则阻尼会继续更新相机并触发 change
    c.stage.controls.enabled = !hide
    if (hide) c.stage.controls.autoRotate = false
  }
  // 尺寸变了要重算画布 + 重新框选。
  // **必须先 resize 再 applyView**：fit 依赖 camera.aspect，而 aspect 只有 resize 才更新；
  // 顺序反过来会用三栏时的窄长宽比去解距离，切到单栏（宽高比 2 倍）后画面直接被怼到脸上。
  // （用 rAF 等一帧也不行——ResizeObserver 与 rAF 谁先跑没有保证，踩过）
  requestAnimationFrame(() => {
    for (const c of cards) {
      if (c.el.hidden) continue
      c.stage.resize()
    }
    applyView(view)
  })
}

function applyView(v: 'iso' | 'top' | 'front') {
  view = v
  for (const c of cards) {
    if (c.el.hidden) continue
    c.stage.camera.fov = v === 'iso' ? 42 : 14
    c.stage.camera.updateProjectionMatrix()
    c.stage.setView(v)
    c.stage.fit(BOX_PAD, v === 'iso' ? 1.06 : 1.12)
  }
}

const q = <T extends HTMLElement>(sel: string) => document.querySelector<T>(sel) as T

for (const b of Array.from(document.querySelectorAll<HTMLButtonElement>('[data-layout]'))) {
  b.addEventListener('click', () => {
    for (const x of Array.from(document.querySelectorAll('[data-layout]'))) x.classList.toggle('on', x === b)
    applyLayout(b.dataset.layout as Layout)
  })
}
for (const b of Array.from(document.querySelectorAll<HTMLButtonElement>('[data-view]'))) {
  b.addEventListener('click', () => {
    for (const x of Array.from(document.querySelectorAll('[data-view]'))) x.classList.toggle('on', x === b)
    applyView(b.dataset.view as 'iso' | 'top' | 'front')
  })
}

const labelsBox = q<HTMLInputElement>('[data-toggle="labels"]')
const ticksBox = q<HTMLInputElement>('[data-toggle="ticks"]')
const rulerBox = q<HTMLInputElement>('[data-toggle="ruler"]')
const spinBox = q<HTMLInputElement>('[data-toggle="spin"]')

labelsBox.addEventListener('change', () => {
  for (const c of cards) c.visual.setLabels(labelsBox.checked)
  for (const c of cards) c.stage.dirty()
})
ticksBox.addEventListener('change', () => {
  for (const c of cards) c.visual.setTicks(ticksBox.checked)
  for (const c of cards) c.stage.dirty()
})
rulerBox.addEventListener('change', () => {
  for (const c of cards) c.visual.setRuler(rulerBox.checked)
  for (const c of cards) c.stage.dirty()
})
// 自转只让"领队"转，其余靠相机联动跟随——三块各转各的会因为 rAF 相位不同而互相拉扯
spinBox.addEventListener('change', () => {
  const leader = cards.find((c) => !c.el.hidden)
  for (const c of cards) c.stage.controls.autoRotate = spinBox.checked && c === leader
})
q<HTMLButtonElement>('[data-action="reset"]').addEventListener('click', () => {
  const leader = cards.find((c) => !c.el.hidden)
  if (!leader) return
  leader.stage.camera.fov = 42
  leader.stage.camera.updateProjectionMatrix()
  leader.stage.setView('iso')
  leader.stage.fit(BOX_PAD, 1.06)
  const p = leader.stage.pose()
  for (const c of cards) if (c !== leader) c.stage.applyPose(p)
  for (const b of Array.from(document.querySelectorAll('[data-view]'))) b.classList.toggle('on', b.getAttribute('data-view') === 'iso')
})

// 调试钩子：样张页方便在控制台/无头环境里核对相机、阴影、材质状态
;(window as unknown as { __hs: unknown }).__hs = { cards, SEGS, BOX_PAD }

// 默认选中一个斜孔，让"选中态"的差异一打开就能看到
select(SEGS.find((s) => s.no === 'ZK14')?.id ?? null)

// 窗口尺寸变化：重算画布后重新框选，避免窄屏下孔被裁掉
let resizeTimer = 0
window.addEventListener('resize', () => {
  window.clearTimeout(resizeTimer)
  resizeTimer = window.setTimeout(() => {
    for (const c of cards) {
      if (!c.el.hidden) c.stage.resize()
    }
    applyView(view)
  }, 180)
})
