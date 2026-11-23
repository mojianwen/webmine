/**
 * 钻孔三维总览的**效果样张**页（不是业务页面，不进生产构建）。
 *
 * 为什么不直接挂 HoleOverview3D.vue：那个组件第一件事是"自己拉整库钻孔"，
 * 样张页没有登录态也没有后端。这里绕过组件、直接调 `buildHoleOverview` + `measure`，
 * 用一份"像真的一样"的造数把几何、配色、测量图元跑一遍。
 * **样张只验证"画得对不对、好不好看"**；搜索/定位/面板这些交互由
 * HoleOverview3D.test.ts 与真实页面负责。
 *
 * 造数覆盖三种真实形态：
 *   · 勘探网：6×5 的竖直孔（孔深 120~260 m 起伏），这是"整库分布"的主体；
 *   · 一个斜孔扇：同一机台上 6 个方位不同的斜孔（孔深 300 m），这是"往哪边打"；
 *   · 一根超范围孔（孔口离矿区 30 km 的残留数据）——它会被**自动隐藏**并在样例里报出来。
 *
 * 测量图元画两组：三角（吸附三个孔口）+ 面积（吸附四个孔口，含半透明填充）。
 * 两个数值都是用 measure.ts 现算的，和页面上量出来的是同一套口径。
 *
 * 跑 `npm run dev` 后访问 /demo/hole-overview.html，支持 ?view=iso|top|front&labels=1。
 */
import * as THREE from 'three'
import { createApp, h, ref } from 'vue'
import '../src/index.css'
import { buildHoleOverview, type OverviewHole } from '../src/three/hole-overview'
import { measurePolygon, measureTriangle } from '../src/three/measure'
import { createViewer, makeLabel } from '../src/three/viewer'

/* ===== 造数 ===== */

const BASE_E = 500000
const BASE_N = 3200000
const holes: OverviewHole[] = []
let id = 0

/** 勘探网：6 列 × 5 行，孔距 80 m，孔深随位置起伏（中间深、边缘浅）。 */
for (let r = 0; r < 5; r++) {
  for (let c = 0; c < 6; c++) {
    const e = BASE_E + c * 80
    const n = BASE_N + r * 80
    const centre = Math.hypot(c - 2.5, r - 2)
    holes.push({
      id: ++id,
      holeNo: `ZK-${String(id).padStart(2, '0')}`,
      holeType: 'vertical',
      collar: { e, n, z: 1120 + 12 * Math.sin(c * 0.9 + r * 1.3) },
      depthMax: Math.round(260 - centre * 26),
      azimuth: 0,
      dip: -90,
    })
  }
}

/** 斜孔扇：同一机台（东南角）向不同方位打 6 个孔。 */
for (let i = 0; i < 6; i++) {
  const az = 20 + i * 26
  holes.push({
    id: ++id,
    holeNo: `XK-${String(i + 1).padStart(2, '0')}`,
    holeType: 'inclined',
    collar: { e: BASE_E + 440, n: BASE_N - 40, z: 1126 },
    depthMax: 300,
    azimuth: az,
    dip: -58,
  })
}

/** 一根超范围孔：孔口在 30 km 外（早期测试残留），会被自动隐藏。 */
holes.push({
  id: ++id,
  holeNo: 'ZK-FAR',
  holeType: 'vertical',
  collar: { e: BASE_E + 30000, n: BASE_N, z: 1300 },
  depthMax: 200,
  azimuth: 0,
  dip: -90,
})

/* ===== 页面 ===== */

const statLine = ref('')

const app = createApp({
  render: () =>
    h('div', { class: 'mx-auto max-w-[1560px] p-6' }, [
      h('div', { class: 'mb-3 flex flex-wrap items-end justify-between gap-2' }, [
        h('div', {}, [
          h('div', { class: 'text-[11px] uppercase tracking-widest text-cyan-500/80' }, 'PG-20 钻孔库总览 · 三维视图（只读）'),
          h('h1', { class: 'mt-1 text-xl font-semibold text-slate-100' }, '6×5 勘探网 + 一组斜孔扇 + 两组吸附测量'),
        ]),
        h('div', { class: 'text-right text-[11px] leading-5 text-slate-500' }, [
          h('div', {}, '孔深 120~300 m · 孔距 80 m · 斜孔方位 20~150°、倾角 -58°'),
          h('div', {}, statLine.value),
        ]),
      ]),
      h('div', {
        id: 'viewport',
        class: 'relative overflow-hidden rounded-xl border border-slate-800/70',
        style:
          'height: 76vh; background: radial-gradient(120% 90% at 30% 0%, #10233c 0%, #0a1220 45%, #05080f 100%)',
      }),
      h('div', { class: 'mt-2 flex flex-wrap items-center gap-4 text-[11px] text-slate-500' }, [
        ...([
          ['#22d3ee', '直孔'],
          ['#a78bfa', '斜孔'],
          ['#f59e0b', '超范围'],
          ['#fde047', '测量'],
        ] as [string, string][]).map(([color, label]) =>
          h('span', { class: 'flex items-center gap-1.5' }, [
            h('span', { class: 'inline-block h-2 w-2 rounded-sm', style: `background:${color}` }),
            label,
          ]),
        ),
        h('span', {}, '孔底按「孔口 + 方位/倾角 + 孔深」推算 · 三角形面积按叉积、多边形按 Newell 法'),
      ]),
    ]),
})
app.mount('#demo')

/* ===== 场景装配 ===== */

window.setTimeout(() => {
  const host = document.getElementById('viewport')
  if (!host) return
  const q = new URLSearchParams(window.location.search)
  const viewer = createViewer(host)
  const scene = buildHoleOverview(holes, { labels: q.get('labels') === '1' })
  viewer.scene.add(scene.group)
  // 孔身是屏幕恒定粗细的管状柱，半径得跟着相机算（与业务页面同一条链路）
  viewer.onBeforeRender((cam, size) => scene.updateScreenScale(cam, size.height))

  /* 测量图元：和组件里同一套画法（点 + 线 + 半透明面 + 数值标签） */
  const measureGroup = new THREE.Group()
  viewer.scene.add(measureGroup)
  const yellow = 0xfde047

  function drawMeasure(no: string, collars: { e: number; n: number; z: number }[], label: string, closed: boolean) {
    const pts = collars.map((c) => {
      const s = scene.frame.toScene(c)
      return new THREE.Vector3(s.x, s.y, s.z)
    })
    for (const p of pts) {
      const m = new THREE.Mesh(new THREE.SphereGeometry(3, 10, 8), new THREE.MeshBasicMaterial({ color: yellow }))
      m.position.copy(p)
      measureGroup.add(m)
    }
    const ring = closed ? [...pts, pts[0]] : pts
    const line = new THREE.Line(
      new THREE.BufferGeometry().setFromPoints(ring),
      new THREE.LineBasicMaterial({ color: yellow, depthWrite: false }),
    )
    measureGroup.add(line)
    if (closed && pts.length >= 3) {
      const c = pts.reduce((a, p) => a.add(p.clone()), new THREE.Vector3()).divideScalar(pts.length)
      const verts: number[] = []
      for (let i = 0; i < pts.length; i++) {
        const p = pts[i]
        const r = pts[(i + 1) % pts.length]
        verts.push(c.x, c.y, c.z, p.x, p.y, p.z, r.x, r.y, r.z)
      }
      const geo = new THREE.BufferGeometry()
      geo.setAttribute('position', new THREE.Float32BufferAttribute(verts, 3))
      measureGroup.add(
        new THREE.Mesh(
          geo,
          new THREE.MeshBasicMaterial({ color: yellow, transparent: true, opacity: 0.16, side: THREE.DoubleSide, depthWrite: false }),
        ),
      )
    }
    const mid = pts.reduce((a, p) => a.add(p.clone()), new THREE.Vector3()).divideScalar(pts.length)
    const tag = makeLabel(`${no} ${label}`, { size: 13, color: '#fef3c7', bg: 'rgba(8,25,45,0.82)' })
    tag.position.set(mid.x, mid.y + 8, mid.z)
    measureGroup.add(tag)
  }

  // 三角：吸三个相邻孔口（两条直角边各 80 m，面积正好 3 200 m²，方便心算核对）
  const t3 = [holes[0], holes[1], holes[7]].map((x) => x.collar)
  // 面积：吸下一行四个孔口围成 160×80 的矩形（与三角形错开，两个标签才不会叠在一起）
  const q4 = [holes[18], holes[20], holes[26], holes[24]].map((x) => x.collar)

  const sceneTri = t3.map((c) => {
    const s = scene.frame.toScene(c)
    return { x: s.x, y: s.y, z: s.z }
  })
  const sceneQuad = q4.map((c) => {
    const s = scene.frame.toScene(c)
    return { x: s.x, y: s.y, z: s.z }
  })
  const tri = measureTriangle(sceneTri[0], sceneTri[1], sceneTri[2])
  const quad = measurePolygon(sceneQuad)

  drawMeasure('① 三角', t3, tri ? `面积 ${tri.area.toFixed(0)} m²` : '—', false)
  drawMeasure('② 面积', q4, quad ? `${quad.area.toFixed(0)} m² · 水平 ${quad.areaHorizontal.toFixed(0)} m²` : '—', true)

  const view = (q.get('view') ?? 'iso') as 'iso' | 'front' | 'top' | 'side'
  // 俯视/正视用长焦压透视，否则深处的孔底会被推离孔口，图上像"每个孔都歪了一截"
  viewer.camera.fov = view === 'iso' ? 42 : 14
  viewer.camera.updateProjectionMatrix()
  viewer.setView(view)
  // 孔是细线：fit 的 8 角点解法对线状几何近乎精确，padding 给到 1 以下就会真的裁掉孔底
  // （0.82 试过，斜孔扇的下半截被切在画面外）。这里轴测 0.95、正俯视 1.06。
  viewer.fit(scene.box, view === 'iso' ? 0.95 : 1.06)
  viewer.requestRender()

  const s = scene.stats
  statLine.value = `${s.holeCount} 孔（隐藏离群 ${s.droppedCount}）· 总进尺 ${Math.round(s.totalLength)} m · 直孔 ${s.verticalCount} / 斜孔 ${s.inclinedCount} · 跨度 ${Math.round(s.spanE)}×${Math.round(s.spanN)} m`
}, 60)
