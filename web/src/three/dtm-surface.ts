/**
 * 地形曲面（DTM）三维渲染
 *
 * 一句话：把三角网变成一张"能看出高低"的地形，并支持等高线、剖切与线框。
 *
 * 几个刻意选择：
 *   ① **色带而非贴图**：高程按顶点色映射到分段色标（低绿高棕白），
 *      不需要纹理、不依赖外部资源，读数靠右侧色标图例即可。
 *   ② **等高线走 shader**：在片元里按 `fract(高程 / 间距)` 画线。
 *      几何法（marching squares）在 2 万面上会产生几十万段线，且每次改间距都要重算；
 *      shader 只改一个 uniform。r170 只支持 WebGL2，`fwidth` 一定可用。
 *   ③ **坐标先归一**：复用 frame.ts 的轴向约定（x=东、y=高程、z=-北）。
 *      500000 量级的坐标直接进 float32 缓冲会产生"面闪烁"，见 frame.ts 的说明。
 *   ④ **剖切只切不改几何**：用 three 的 clippingPlanes。地形是曲面不是实体，
 *      剖开后看到的是另一侧曲面——这是"看坑底"要的效果，不要指望它给出剖面填充。
 *
 * 故意**不**做的事：不算法线之外的法线、不做跨块顶点合并、不做拾取。
 * 顶点在块边界重复是构网分块的既有事实，合并需要全局哈希而渲染并不需要。
 */
import * as THREE from 'three'
import { makeFrame, type LocalFrame } from './frame'

export interface DtmMeshData {
  /** [东, 北, 高程]，原始工程坐标 */
  vertices: [number, number, number][]
  /** 顶点索引三元组 */
  faces: [number, number, number][]
}

export interface DtmSurfaceOptions {
  /** 等高线间距（m）；0 表示只上色不画线 */
  contourInterval?: number
  /** 半透明度（1 = 不透明）。看叠加图层时可以调低 */
  opacity?: number
}

export interface DtmSurfaceStats {
  vertexCount: number
  faceCount: number
  zMin: number
  zMax: number
  /** 投影面积（m²），按索引逐三角形累加，用于与后端 DTM 面积对账 */
  area: number
  contourInterval: number
}

/** 剖切方向：东西向（切掉东侧）/ 南北向 / 水平（切掉上部，看坑底） */
export type ClipAxis = 'east' | 'north' | 'level' | 'off'

export interface DtmSurfaceScene {
  group: THREE.Group
  box: THREE.Box3
  frame: LocalFrame
  stats: DtmSurfaceStats
  /** 改等高线间距（0 关闭）。不会重编译 shader。 */
  setContourInterval(metres: number): void
  /** 剖切：ratio ∈ [0,1] 是该方向的保留比例（0.5 = 切一半）。 */
  setClip(axis: ClipAxis, ratio: number): void
  setWireframe(on: boolean): void
  dispose(): void
}

/** 高程色标：低 → 高。地形图通行配色（低处植被绿、高处裸岩棕、山顶近白）。 */
const ELEVATION_STOPS: { t: number; rgb: [number, number, number] }[] = [
  { t: 0.0, rgb: [0x14 / 255, 0x53 / 255, 0x2d / 255] },
  { t: 0.18, rgb: [0x2f / 255, 0x7d / 255, 0x4f / 255] },
  { t: 0.38, rgb: [0x86 / 255, 0xb8 / 255, 0x4a / 255] },
  { t: 0.55, rgb: [0xd9 / 255, 0xc9 / 255, 0x4b / 255] },
  { t: 0.72, rgb: [0xb8 / 255, 0x76 / 255, 0x3f / 255] },
  { t: 0.86, rgb: [0x8c / 255, 0x6a / 255, 0x55 / 255] },
  { t: 1.0, rgb: [0xf0 / 255, 0xec / 255, 0xe4 / 255] },
]

/**
 * 高程 → RGB（各分量 0~1）。
 *
 * 纯函数，单测钉的就是它：色标错位不会报错，只会让"900 米和 950 米一个颜色"，
 * 而人眼对同色系的高低差几乎无感——那这地形就白看了。
 */
export function elevationColor(z: number, zMin: number, zMax: number): [number, number, number] {
  if (!Number.isFinite(z)) return [0.5, 0.5, 0.5]
  const span = zMax - zMin
  const t = span > 1e-9 ? Math.min(1, Math.max(0, (z - zMin) / span)) : 0.5
  for (let i = 1; i < ELEVATION_STOPS.length; i++) {
    const hi = ELEVATION_STOPS[i]
    if (t <= hi.t) {
      const lo = ELEVATION_STOPS[i - 1]
      const k = hi.t - lo.t > 1e-9 ? (t - lo.t) / (hi.t - lo.t) : 0
      return [
        lo.rgb[0] + (hi.rgb[0] - lo.rgb[0]) * k,
        lo.rgb[1] + (hi.rgb[1] - lo.rgb[1]) * k,
        lo.rgb[2] + (hi.rgb[2] - lo.rgb[2]) * k,
      ]
    }
  }
  const last = ELEVATION_STOPS[ELEVATION_STOPS.length - 1]
  return [...last.rgb]
}

/**
 * 建议等高线间距：让全图落 6~14 条线。
 *
 * 固定间距（比如永远 10 m）在 5 m 高差的场地上画不出线、在 300 m 落差的场地上糊成一片。
 * 取 1/2/5×10^n 这些"好看"的档位，是因为读图的人习惯在 5、10、20 这种数上找台阶。
 */
export function suggestContourInterval(zMin: number, zMax: number): number {
  const span = zMax - zMin
  if (!Number.isFinite(span) || span <= 1e-9) return 1
  const raw = span / 10
  const mag = Math.pow(10, Math.floor(Math.log10(raw)))
  const norm = raw / mag
  const step = norm <= 1 ? 1 : norm <= 2 ? 2 : norm <= 5 ? 5 : 10
  return step * mag
}

/** 投影面积（m²）：按索引逐三角形累加，不要按"每 3 个顶点一组"读。 */
export function projectedArea(mesh: DtmMeshData): number {
  let sum = 0
  for (const [ia, ib, ic] of mesh.faces) {
    const a = mesh.vertices[ia]
    const b = mesh.vertices[ib]
    const c = mesh.vertices[ic]
    if (!a || !b || !c) continue
    const cross = (b[0] - a[0]) * (c[1] - a[1]) - (c[0] - a[0]) * (b[1] - a[1])
    sum += Math.abs(cross) / 2
  }
  return sum
}

/**
 * 构建地形场景。
 *
 * 空网格不抛错，返回一个空 group + 全 0 的 stats：DTM 刚建完还没分块、
 * 或载荷被清理，页面应该显示"没有可渲染的三角面"而不是白屏 + 控制台红字。
 */
export function buildDtmSurface(
  mesh: DtmMeshData,
  opts: DtmSurfaceOptions = {},
): DtmSurfaceScene {
  const group = new THREE.Group()
  group.name = 'dtm-surface'

  const vertices = mesh.vertices ?? []
  const faces = mesh.faces ?? []
  let zMin = Infinity
  let zMax = -Infinity
  let sumE = 0
  let sumN = 0
  for (const v of vertices) {
    if (v[2] < zMin) zMin = v[2]
    if (v[2] > zMax) zMax = v[2]
    sumE += v[0]
    sumN += v[1]
  }
  if (!vertices.length || !faces.length) {
    return {
      group,
      box: new THREE.Box3(),
      frame: makeFrame([]),
      stats: { vertexCount: 0, faceCount: 0, zMin: 0, zMax: 0, area: 0, contourInterval: 0 },
      setContourInterval: () => {},
      setClip: () => {},
      setWireframe: () => {},
      dispose: () => group.clear(),
    }
  }

  // 原点取顶点均值而不是第一个顶点：地形第一点常在最西南角，
  // 拿它当原点会让整张图落在 +X/+Z 象限，旋转时的轨道中心偏得很远。
  const origin = { e: sumE / vertices.length, n: sumN / vertices.length, z: (zMin + zMax) / 2 }
  const frame = makeFrame([origin])

  const count = vertices.length
  const positions = new Float32Array(count * 3)
  const colors = new Float32Array(count * 3)
  for (let i = 0; i < count; i++) {
    const v = vertices[i]
    const p = frame.toScene({ e: v[0], n: v[1], z: v[2] })
    positions[i * 3] = p.x
    positions[i * 3 + 1] = p.y
    positions[i * 3 + 2] = p.z
    const c = elevationColor(v[2], zMin, zMax)
    colors[i * 3] = c[0]
    colors[i * 3 + 1] = c[1]
    colors[i * 3 + 2] = c[2]
  }

  const indices = new Uint32Array(faces.length * 3)
  for (let i = 0; i < faces.length; i++) {
    const f = faces[i]
    indices[i * 3] = f[0]
    indices[i * 3 + 1] = f[1]
    indices[i * 3 + 2] = f[2]
  }

  const geometry = new THREE.BufferGeometry()
  geometry.setAttribute('position', new THREE.BufferAttribute(positions, 3))
  geometry.setAttribute('color', new THREE.BufferAttribute(colors, 3))
  // Uint32 是必需的：一块 5 万面的网格顶点过万，Uint16 会静默回绕成错乱的三角面。
  geometry.setIndex(new THREE.BufferAttribute(indices, 1))
  geometry.computeVertexNormals()
  geometry.computeBoundingBox()

  const interval = opts.contourInterval ?? suggestContourInterval(zMin, zMax)
  const material = new THREE.MeshStandardMaterial({
    vertexColors: true,
    roughness: 0.86,
    metalness: 0.02,
    transparent: (opts.opacity ?? 1) < 1,
    opacity: opts.opacity ?? 1,
    // 双面：剖切后要能看到曲面背面，否则切口处是"空的"，像地形凭空断掉
    side: THREE.DoubleSide,
    clippingPlanes: [],
  })

  const contourUniforms = {
    uContourInterval: { value: interval },
    uContourColor: { value: new THREE.Color('#0b1220') },
    uContourStrength: { value: interval > 0 ? 0.55 : 0 },
    uOriginZ: { value: origin.z },
  }
  // 只在编译期注入一次；改间距改 uniform，不重编译（重编译会卡顿一两百毫秒）。
  material.onBeforeCompile = (shader) => {
    shader.uniforms.uContourInterval = contourUniforms.uContourInterval
    shader.uniforms.uContourColor = contourUniforms.uContourColor
    shader.uniforms.uContourStrength = contourUniforms.uContourStrength
    shader.uniforms.uOriginZ = contourUniforms.uOriginZ

    shader.vertexShader = shader.vertexShader
      .replace(
        '#include <common>',
        '#include <common>\nuniform float uOriginZ;\nvarying float vElevAbs;',
      )
      .replace(
        '#include <begin_vertex>',
        '#include <begin_vertex>\n  vElevAbs = (modelMatrix * vec4(transformed, 1.0)).y + uOriginZ;',
      )

    shader.fragmentShader = shader.fragmentShader
      .replace(
        '#include <common>',
        [
          '#include <common>',
          'uniform float uContourInterval;',
          'uniform vec3 uContourColor;',
          'uniform float uContourStrength;',
          'varying float vElevAbs;',
        ].join('\n'),
      )
    // 注入点必须探测：r155 起 `output_fragment` 改名为 `opaque_fragment`。
    // 写死任一名字都会在另一版本上**静默**失配（replace 找不到就原样返回），
    // 表现是"地形画出来了，就是没有等高线"——不报错、不警告。
    const anchor = shader.fragmentShader.includes('#include <opaque_fragment>')
      ? '#include <opaque_fragment>'
      : '#include <output_fragment>'
    shader.fragmentShader = shader.fragmentShader.replace(
      anchor,
      [
        'if (uContourStrength > 0.001 && uContourInterval > 0.001) {',
        '  float f = vElevAbs / uContourInterval;',
        '  float d = abs(fract(f + 0.5) - 0.5);',
        '  float aa = max(fwidth(f) * 1.1, 0.0035);',
        '  float line = (1.0 - smoothstep(0.0, aa, d)) * uContourStrength;',
        '  outgoingLight = mix(outgoingLight, uContourColor, line);',
        '}',
        anchor,
      ].join('\n'),
    )
  }

  const surface = new THREE.Mesh(geometry, material)
  surface.name = 'dtm-surface-mesh'
  group.add(surface)

  const box = geometry.boundingBox?.clone() ?? new THREE.Box3()
  const area = projectedArea({ vertices, faces })

  const setClipPlanes = (planes: THREE.Plane[]) => {
    material.clippingPlanes = planes
  }
  setClipPlanes([])

  const api: DtmSurfaceScene = {
    group,
    box,
    frame,
    stats: {
      vertexCount: count,
      faceCount: faces.length,
      zMin,
      zMax,
      area,
      contourInterval: interval,
    },
    setContourInterval(metres: number) {
      const m = Number.isFinite(metres) && metres > 0 ? metres : 0
      // uniform 改了就生效，不需要 needsUpdate（那会触发整份 shader 重编译）
      contourUniforms.uContourInterval.value = m > 0 ? m : 1
      contourUniforms.uContourStrength.value = m > 0 ? 0.55 : 0
      api.stats.contourInterval = m
    },
    setClip(axis: ClipAxis, ratio: number) {
      if (axis === 'off') {
        setClipPlanes([])
        return
      }
      const r = Math.min(1, Math.max(0, ratio))
      // 平面常量语义：保留 n·p + c >= 0 的一侧。
      // east  → 法线 +X，保留 x <= 切点；north → 法线 -Z（+Z 是南），保留北侧；
      // level → 法线 -Y，保留高程低于切点的一侧（看坑底最常用的方向）。
      if (axis === 'east') {
        const cut = box.min.x + (box.max.x - box.min.x) * r
        setClipPlanes([new THREE.Plane(new THREE.Vector3(-1, 0, 0), cut)])
      } else if (axis === 'north') {
        const cut = box.min.z + (box.max.z - box.min.z) * r
        setClipPlanes([new THREE.Plane(new THREE.Vector3(0, 0, 1), -cut)])
      } else {
        const cut = box.min.y + (box.max.y - box.min.y) * r
        setClipPlanes([new THREE.Plane(new THREE.Vector3(0, -1, 0), cut)])
      }
    },
    setWireframe(on: boolean) {
      material.wireframe = on
      material.needsUpdate = true
    },
    dispose() {
      geometry.dispose()
      material.dispose()
      group.clear()
    },
  }
  return api
}
