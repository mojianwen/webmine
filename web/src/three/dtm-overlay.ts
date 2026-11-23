/**
 * 地形图上的叠加层：钻孔孔口/进尺柱、块段棱柱。
 *
 * 为什么单独一层：DTM 页要回答的第一个问题是"这张地形跟我的数据对不对得上"。
 * 对得上的最低证据是——钻孔孔口落在地表上（不是浮在半空或埋在地下）、
 * 块段落在它们该在的中段标高附近。这两件事只能靠同场景套合看出来。
 *
 * 刻意保持轻量：
 *   · 钻孔只用"孔口点 + 一条竖直进尺柱"，不拉轨迹（几十个孔各发一次 trajectory 请求，
 *     在只看套合关系时是纯浪费；要看真实轨迹请去 PG-22 单孔页或三维总览）。
 *   · 进尺柱长度封顶 200 m：斜孔的真实轨迹本来就不是竖直的，画长了反而是错的引导。
 */
import * as THREE from 'three'
import type { LocalFrame } from './frame'

export interface HolePointInput {
  holeNo: string
  e: number
  n: number
  z: number
  /** 孔深（m）；缺省按 30 m 画，仅作"朝下"的方向指示 */
  depthMax?: number | null
}

export interface HoleOverlay {
  group: THREE.Group
  holeCount: number
  dispose(): void
}

/** 进尺柱最大长度（m）：超过这个数离地表太远，套合关系已经看不出来了。 */
const MAX_STICK = 200

export function buildHoleOverlay(holes: HolePointInput[], frame: LocalFrame): HoleOverlay {
  const group = new THREE.Group()
  group.name = 'dtm-hole-overlay'
  const valid = holes.filter((h) => Number.isFinite(h.e) && Number.isFinite(h.n) && Number.isFinite(h.z))
  if (!valid.length) {
    return { group, holeCount: 0, dispose: () => group.clear() }
  }

  const linePos = new Float32Array(valid.length * 6)
  const pointPos = new Float32Array(valid.length * 3)
  valid.forEach((h, i) => {
    const depth = Math.min(Math.abs(h.depthMax ?? 30) || 30, MAX_STICK)
    const top = frame.toScene({ e: h.e, n: h.n, z: h.z })
    const bottom = frame.toScene({ e: h.e, n: h.n, z: h.z - depth })
    linePos[i * 6] = top.x
    linePos[i * 6 + 1] = top.y
    linePos[i * 6 + 2] = top.z
    linePos[i * 6 + 3] = bottom.x
    linePos[i * 6 + 4] = bottom.y
    linePos[i * 6 + 5] = bottom.z
    pointPos[i * 3] = top.x
    pointPos[i * 3 + 1] = top.y
    pointPos[i * 3 + 2] = top.z
  })

  const lineGeo = new THREE.BufferGeometry()
  lineGeo.setAttribute('position', new THREE.BufferAttribute(linePos, 3))
  const lineMat = new THREE.LineBasicMaterial({ color: 0x22d3ee, transparent: true, opacity: 0.7 })
  const lines = new THREE.LineSegments(lineGeo, lineMat)
  lines.name = 'hole-sticks'
  group.add(lines)

  const pointGeo = new THREE.BufferGeometry()
  pointGeo.setAttribute('position', new THREE.BufferAttribute(pointPos, 3))
  // sizeAttenuation=false：孔口标记保持屏幕像素大小。远处缩成一个点、近处糊一个大球，
  // 都会让人误判"孔口是不是落在地表上"。
  const pointMat = new THREE.PointsMaterial({
    color: 0x9be7ff,
    size: 5,
    sizeAttenuation: false,
    transparent: true,
    opacity: 0.95,
  })
  const points = new THREE.Points(pointGeo, pointMat)
  points.name = 'hole-collars'
  group.add(points)

  return {
    group,
    holeCount: valid.length,
    dispose() {
      lineGeo.dispose()
      lineMat.dispose()
      pointGeo.dispose()
      pointMat.dispose()
      group.clear()
    },
  }
}

/**
 * 有多少个孔口落在地形的平面范围内（只看 XY）。
 *
 * 为什么要数：矿区的钻孔常常混着局部坐标与工程坐标（Z 只有几百米的那批就是典型），
 * 叠加后画面上一个青点都没有——用户只会认为"叠加功能坏了"，
 * 而真相是"这 54 个孔都不在这张地形上"。这个计数是唯一能说清楚这件事的证据。
 */
export function countHolesInside(
  holes: HolePointInput[],
  frame: LocalFrame,
  box: THREE.Box3,
): number {
  if (box.isEmpty()) return 0
  let n = 0
  for (const h of holes) {
    if (!Number.isFinite(h.e) || !Number.isFinite(h.n)) continue
    const p = frame.toScene({ e: h.e, n: h.n, z: h.z })
    if (p.x >= box.min.x && p.x <= box.max.x && p.z >= box.min.z && p.z <= box.max.z) n += 1
  }
  return n
}

/**
 * 把"自带局部原点"的子场景挪到目标坐标系里。
 *
 * block-prism.ts 用自己的 frame 建几何（原点 = 第一个块段顶点），
 * 直接 add 到地形场景会整体平移几百米——而画面里仍然是一个"整齐的块段群"，
 * 看起来不像错的。这个偏移量必须显式算出来。
 */
export function relocateTo(
  obj: THREE.Object3D,
  from: LocalFrame,
  to: LocalFrame,
): void {
  obj.position.set(
    from.origin.e - to.origin.e,
    from.origin.z - to.origin.z,
    -(from.origin.n - to.origin.n),
  )
}
