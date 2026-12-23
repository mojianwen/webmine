/**
 * 三维场景底座（three.js 封装）
 *
 * 只做「一个能转、能缩放、能自适应、能干净销毁」的空场景，不含任何业务几何。
 * 业务几何由各页面自己往上挂——底座一旦掺业务，第二个页面就得复制粘贴。
 *
 * 几个刻意选择：
 *   ① **透明画布**：背景交给 CSS（深空渐变），这样明暗主题都能用同一套渲染，
 *      且截图/打印时背景可控；场景雾的颜色与 CSS 底色保持一致，避免"远处发白"。
 *   ② **按需渲染**：只有相机变化/数据变化/尺寸变化时才画一帧。钻孔页不是动画片，
 *      60fps 常驻会让笔记本风扇转起来，也会和页面滚动抢主线程。
 *   ③ **相对坐标**：调用方必须先把坐标归一（见 frame.ts）。这里不再做二次换算，
 *      否则同一份数据在不同页面的"原点"会不一致。
 *   ④ **销毁即彻底**：几何/材质/纹理/渲染上下文全部释放。这个页面会被反复进出，
 *      漏一次就是一次 GPU 内存泄漏，表现为"看几个孔之后越来越卡"。
 */

import * as THREE from 'three'
import { OrbitControls } from 'three/addons/controls/OrbitControls.js'

export type ViewPreset = 'iso' | 'top' | 'front' | 'side'

export interface Viewer {
  readonly scene: THREE.Scene
  readonly camera: THREE.PerspectiveCamera
  readonly renderer: THREE.WebGLRenderer
  readonly controls: OrbitControls
  /** 主动请求重绘（数据变了之后调用）。 */
  requestRender(): void
  /** 让相机框住给定包围盒（padding = 视野留白比例）。 */
  fit(box: THREE.Box3, padding?: number): void
  /** 预设视角：轴测 / 俯视 / 正视（南往北）/ 侧视（西往东）。 */
  setView(preset: ViewPreset, box?: THREE.Box3): void
  /** 容器尺寸变化时手动触发（一般由 ResizeObserver 自动处理）。 */
  resize(): void
  /**
   * 注册"真正要绘制的那一帧"之前的回调（拿到相机与画布像素尺寸），返回取消函数。
   *
   * 用途：屏幕恒定粗细的图元（管状柱、圆环）必须知道"当前 1 像素等于多少米"，
   * 而这个值随相机距离和 fov 变化，只能在渲染前算。闲置时不会触发，不额外耗电。
   */
  onBeforeRender(cb: FrameHook): () => void
  dispose(): void
}

/** 每帧渲染前回调：相机 + 画布像素尺寸 */
export type FrameHook = (
  camera: THREE.PerspectiveCamera,
  size: { width: number; height: number },
) => void

export interface ViewerOptions {
  /** 背景/雾色，需与容器 CSS 底色一致（默认深空 navy） */
  background?: number
  /** 是否显示地面网格 */
  grid?: boolean
  /** 网格尺寸（米），默认按包围盒自适应 */
  gridSize?: number
  minDistance?: number
  maxDistance?: number
  /**
   * 色调映射。默认 `'aces'`（深底三维场景用，高光不会直接烧白）；
   * 白纸制图场景传 `'none'`——ACES 会把 #1d4ed8 这类纯线色压灰压暗，细线就没了"墨线"的挺括。
   */
  toneMapping?: 'aces' | 'none'
  /**
   * 是否启用雾（默认 true）。雾能让大场景远处淡出，但白纸制图下它会把远处的细线
   * 冲淡成背景色，整张图像"褪墨"，所以制图风格关掉。
   */
  fog?: boolean
}

const DEFAULT_BG = 0x0a1220

export function createViewer(host: HTMLElement, opts: ViewerOptions = {}): Viewer {
  const background = opts.background ?? DEFAULT_BG

  const renderer = new THREE.WebGLRenderer({
    antialias: true,
    alpha: true,
    powerPreference: 'high-performance',
    // 报告页要能把三维截成图片（P7），没有它 toDataURL 拿到的是空白画布。
    // 单孔场景三角面很少，这点开销可以忽略。
    preserveDrawingBuffer: true,
  })
  renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2))
  renderer.setClearAlpha(0)
  renderer.outputColorSpace = THREE.SRGBColorSpace
  renderer.toneMapping = opts.toneMapping === 'none' ? THREE.NoToneMapping : THREE.ACESFilmicToneMapping
  renderer.toneMappingExposure = 1.05
  renderer.domElement.style.display = 'block'
  renderer.domElement.style.width = '100%'
  renderer.domElement.style.height = '100%'
  host.appendChild(renderer.domElement)

  const scene = new THREE.Scene()
  if (opts.fog !== false) scene.fog = new THREE.Fog(background, 100, 1000)

  const camera = new THREE.PerspectiveCamera(42, 1, 0.5, 20000)
  camera.position.set(160, 140, 200)

  const controls = new OrbitControls(camera, renderer.domElement)
  controls.enableDamping = true
  controls.dampingFactor = 0.08
  controls.rotateSpeed = 0.85
  controls.zoomSpeed = 0.9
  controls.panSpeed = 0.7
  controls.minDistance = opts.minDistance ?? 5
  controls.maxDistance = opts.maxDistance ?? 8000
  controls.autoRotateSpeed = 0.6

  /* ---- 灯光：一主一辅一环境，兼顾"矿体有体积感"与"深色底不发闷" ---- */
  const hemi = new THREE.HemisphereLight(0xbfe9ff, 0x0a1220, 0.55)
  const key = new THREE.DirectionalLight(0xffffff, 1.9)
  key.position.set(1, 2.2, 1.4)
  const fill = new THREE.DirectionalLight(0x22d3ee, 0.65)
  fill.position.set(-1.2, 0.6, -0.9)
  const ambient = new THREE.AmbientLight(0xffffff, 0.18)
  scene.add(hemi, key, fill, ambient)

  /* ---- 地面网格：帮助建立"米"的空间感，没有它旋转时容易失去方向 ---- */
  const gridGroup = new THREE.Group()
  scene.add(gridGroup)
  const gridVisible = opts.grid !== false
  let grid: THREE.GridHelper | null = null

  function ensureGrid(size: number) {
    if (!gridVisible) return
    if (grid && Math.abs((grid.userData.size as number) - size) < size * 0.4) return
    if (grid) {
      gridGroup.remove(grid)
      grid.geometry.dispose()
      ;(grid.material as THREE.Material).dispose()
    }
    const divisions = 20
    grid = new THREE.GridHelper(size, divisions, 0x1e3a5f, 0x14243a)
    grid.userData.size = size
    const gm = grid.material as THREE.Material
    gm.transparent = true
    gm.opacity = 0.55
    gridGroup.add(grid)
  }

  /* ---- 渲染循环：rAF 常驻只用来驱动阻尼，真正的 draw call 仍按需触发 ---- */
  let raf = 0
  let dirty = true
  let disposed = false
  const frameHooks = new Set<FrameHook>()

  function render() {
    if (disposed) return
    if (frameHooks.size) {
      const size = { width: lastW, height: lastH }
      for (const cb of frameHooks) cb(camera, size)
    }
    renderer.render(scene, camera)
  }

  function loop() {
    if (disposed) return
    raf = requestAnimationFrame(loop)
    // update() 返回 true 表示相机被阻尼/惯性改动过，需要重绘；
    // 只在"真的变了"时 render，闲置时整帧只剩一次矩阵判断。
    const moved = controls.update()
    if (moved || dirty) {
      dirty = false
      render()
    }
  }

  function requestRender() {
    dirty = true
    if (!raf && !disposed) raf = requestAnimationFrame(loop)
  }

  controls.addEventListener('change', () => {
    dirty = true
  })

  /* ---- 尺寸自适应 ---- */
  let lastW = 0
  let lastH = 0
  function resize() {
    const w = host.clientWidth || 1
    const h = host.clientHeight || 1
    if (w === lastW && h === lastH) return
    lastW = w
    lastH = h
    renderer.setSize(w, h, false)
    camera.aspect = w / h
    camera.updateProjectionMatrix()
    requestRender()
  }

  const ro = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(resize) : null
  ro?.observe(host)
  resize()

  /* ---- 相机自适应 ---- */
  function fit(box: THREE.Box3, padding = 1.35) {
    if (box.isEmpty()) return
    const size = box.getSize(new THREE.Vector3())
    const center = box.getCenter(new THREE.Vector3())

    // 保持当前视线方向，只调距离：旋转后再 fit 不会把视角重置
    const dir = camera.position.clone().sub(controls.target)
    if (dir.lengthSq() < 1e-6) dir.set(1, 1, 1)
    dir.normalize()

    /* 精确框选：把 8 个角点投到相机的「右 / 上 / 视线」三轴上，分别解出
       "垂直装得下"与"水平装得下"所需的距离，取大者：
         |c·right| ≤ (d − c·dir)·tanH   ⇒   d ≥ |c·right|/tanH + c·dir
       不用包围球是因为它对**细长物体**（钻孔就是一根 320 m 的杆）会算小一大截：
       球半径按对角线取 167 m，而真正的约束只有半高 160 m，等于白留 60% 的空白——
       表现就是"整根孔缩在画面中间一小条"。单测钉不住，只能靠这里的几何推导。 */
    const right = new THREE.Vector3().crossVectors(camera.up, dir).normalize()
    if (right.lengthSq() < 1e-6) right.set(1, 0, 0)
    const up = new THREE.Vector3().crossVectors(dir, right).normalize()

    const tanV = Math.tan((camera.fov * Math.PI) / 360)
    const tanH = tanV * Math.max(camera.aspect, 1e-3)

    let need = 0
    const c = new THREE.Vector3()
    for (let i = 0; i < 8; i++) {
      c.set(
        i & 1 ? box.max.x : box.min.x,
        i & 2 ? box.max.y : box.min.y,
        i & 4 ? box.max.z : box.min.z,
      ).sub(center)
      const along = c.dot(dir)
      need = Math.max(
        need,
        Math.abs(c.dot(right)) / tanH + along,
        Math.abs(c.dot(up)) / tanV + along,
      )
    }
    const dist = Math.max(need * padding, 1, camera.near * 2)

    camera.near = Math.max(0.05, dist / 5000)
    camera.far = Math.max(dist * 40, 2000)
    camera.updateProjectionMatrix()

    controls.target.copy(center)
    camera.position.copy(center).add(dir.multiplyScalar(dist))
    controls.update()

    // 雾与网格跟随场景尺度，避免大场景"远处全白"、小场景"看不见网格"
    const radius = Math.max(size.length() * 0.5, 1)
    // 显式收窄类型：scene.fog 是 Fog | FogExp2，只有线性雾有 near/far（本文件只会建 Fog，
    // 但 `fog: false` 之后它可能是 null，所以必须判空而不是直接断言）
    const fog = scene.fog as THREE.Fog | null
    if (fog) {
      fog.near = dist * 0.4
      fog.far = dist * 4
    }
    ensureGrid(Math.max(radius * 3, 20))
    if (grid) {
      grid.position.y = box.min.y
      grid.position.x = center.x
      grid.position.z = center.z
    }
    requestRender()
  }

  function setView(preset: ViewPreset, box?: THREE.Box3) {
    const target = controls.target.clone()
    const dist = camera.position.distanceTo(target) || 100
    const pos: Record<ViewPreset, THREE.Vector3> = {
      iso: new THREE.Vector3(0.75, 0.62, 1).normalize().multiplyScalar(dist),
      top: new THREE.Vector3(0, 1, 0.0001).normalize().multiplyScalar(dist),
      front: new THREE.Vector3(0, 0.02, 1).normalize().multiplyScalar(dist),
      side: new THREE.Vector3(1, 0.02, 0).normalize().multiplyScalar(dist),
    }
    // 先定方向、再按该方向重新框选。反过来的话 fit 会用**旧方向**算距离，
    // 转完视角物体就跑到画面外或缩成一小点（"点俯视，孔没了"就是这么来的）。
    camera.position.copy(target).add(pos[preset])
    controls.update()
    if (box) fit(box, 1.2)
    requestRender()
  }

  requestRender()

  return {
    scene,
    camera,
    renderer,
    controls,
    requestRender,
    fit,
    setView,
    resize,
    onBeforeRender(cb: FrameHook) {
      frameHooks.add(cb)
      return () => frameHooks.delete(cb)
    },
    dispose() {
      disposed = true
      frameHooks.clear()
      if (raf) cancelAnimationFrame(raf)
      raf = 0
      ro?.disconnect()
      controls.dispose()
      scene.traverse((obj) => {
        const anyObj = obj as THREE.Mesh
        if (anyObj.geometry) anyObj.geometry.dispose()
        const mat = (anyObj as THREE.Mesh).material
        const disposeMat = (m: THREE.Material) => {
          const mm = m as THREE.MeshStandardMaterial
          mm.map?.dispose()
          m.dispose()
        }
        if (Array.isArray(mat)) mat.forEach(disposeMat)
        else if (mat) disposeMat(mat)
      })
      scene.clear()
      renderer.dispose()
      renderer.forceContextLoss()
      if (renderer.domElement.parentNode === host) host.removeChild(renderer.domElement)
    },
  }
}

/* ===== 通用小工具：文字标签（billboard） ===== */

/**
 * 生成始终朝向相机的文字标签。
 *
 * 不用 HTML overlay 的原因：几十个刻度标签跟着相机做投影计算，反而更贵，
 * 而且会被页面容器裁剪；Sprite 在 WebGL 里天然面向相机，还自带深度关系。
 */
export function makeLabel(text: string, opts: { color?: string; size?: number; bg?: string } = {}): THREE.Sprite {
  const dpr = Math.min(window.devicePixelRatio || 1, 2)
  const fontPx = 44
  const padX = 16
  const canvas = document.createElement('canvas')
  const ctx = canvas.getContext('2d')
  if (!ctx) throw new Error('无法创建 2D 画布上下文')

  ctx.font = `600 ${fontPx}px ui-sans-serif, system-ui, "Microsoft YaHei", sans-serif`
  const w = Math.ceil(ctx.measureText(text).width) + padX * 2
  const h = fontPx + 22
  canvas.width = w * dpr
  canvas.height = h * dpr
  ctx.scale(dpr, dpr)

  if (opts.bg) {
    ctx.fillStyle = opts.bg
    ctx.beginPath()
    const r = 10
    ctx.roundRect(0, 0, w, h, r)
    ctx.fill()
  }
  // 重设字体：canvas 尺寸变化会重置上下文状态
  ctx.font = `600 ${fontPx}px ui-sans-serif, system-ui, "Microsoft YaHei", sans-serif`
  ctx.fillStyle = opts.color ?? '#dbeafe'
  ctx.textBaseline = 'middle'
  ctx.fillText(text, padX, h / 2)

  const tex = new THREE.CanvasTexture(canvas)
  tex.colorSpace = THREE.SRGBColorSpace
  tex.minFilter = THREE.LinearFilter
  tex.needsUpdate = true

  const mat = new THREE.SpriteMaterial({ map: tex, transparent: true, depthWrite: false })
  const sprite = new THREE.Sprite(mat)
  const scale = (opts.size ?? 12) / fontPx
  sprite.scale.set(w * scale, h * scale, 1)
  return sprite
}
