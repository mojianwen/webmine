/**
 * 断面切片墙三维的**效果样张**页（不是业务页面，不进生产构建）。
 *
 * 为什么不直接挂 SectionWall3D.vue：那个组件的职责里包含"自己拉 /wall 接口"，
 * 样张页没有登录态也没有后端。这里绕过组件、直接调 `buildSectionWall`，
 * 用一份"像真的一样"的造数把几何与材质跑一遍——**样张只验证"画得对不对、好不好看"**，
 * 组件外壳（工具条、HUD、降级提示）由 SectionWall3D.test.ts 与真实页面负责。
 *
 * 造数刻意包含三种真实形态：
 *   · 矿体沿走向**收敛**（两端薄、中间厚），这是断面法里最常见的形态；
 *   · 部分断面夹**两层夹石**，且夹石贴着矿体边界（考验共面/半透明叠加）；
 *   · 最东侧一条断面**还没画轮廓**——墙上会画成虚线位置线，正是"漏画一眼看见"。
 *
 * 跑 `npm run dev` 后访问 /demo/section-wall.html；
 * 支持 ?view=iso|front|top|side，便于无头浏览器复现同一张截图。
 */
import { createApp, h } from 'vue'
import '../src/index.css'
import { buildSectionWall, type WallSectionInput } from '../src/three/section-wall'
import { createViewer } from '../src/three/viewer'
import { signedArea } from '../src/three/wkt'

/** 系列参数：断面沿东西向（方位 90°），桩号沿正北推进，间距 80 m。 */
const STATIONS = [0, 80, 160, 240, 320, 400, 480, 560, 640]
const AZIMUTH = 90
const CUT_THICKNESS = 3
const TRACE_CENTER_E = 500300
const ORIGIN_N = 3200000
const TRACE_LEN = 300
/**
 * 断面局部坐标里的矿体中心：U=0 就是位置线中点（后端切制时也是这么定原点的），
 * V 是绝对高程（矿山地表 1200 m 上下，矿体在 1000 m）。
 */
const CENTER_U = 0
const CENTER_V = 1000

const round = (v: number) => Math.round(v * 100) / 100

/**
 * 一个"透镜状"轮廓：椭圆 + 两级起伏，让边界不那么像 CAD 画的圆。
 * 真实矿体边界本来就带锯齿，纯椭圆看起来假；但也不该乱到像脏数据。
 */
function lens(
  cu: number,
  cv: number,
  ru: number,
  rv: number,
  seed: number,
  n = 40,
): [number, number][] {
  const pts: [number, number][] = []
  for (let i = 0; i < n; i++) {
    const t = (i / n) * Math.PI * 2
    const wob = 1 + 0.09 * Math.sin(3 * t + seed) + 0.055 * Math.sin(7 * t + seed * 2.3)
    pts.push([round(cu + ru * wob * Math.cos(t)), round(cv + rv * wob * Math.sin(t))])
  }
  return pts
}

/** 断面局部坐标 → WKT（第三位恒为 0 的占位，与后端 ST_AsText 输出一致）。 */
function toPolygonWKT(points: [number, number][]): string {
  const ring = [...points, points[0]].map(([u, v]) => `${u} ${v} 0`).join(',')
  return `POLYGON((${ring}))`
}

/** 位置线：过断面中点、沿方位 90°（正东）世界坐标 LINESTRING。 */
function traceAt(station: number): string {
  const n = ORIGIN_N + station
  const e0 = TRACE_CENTER_E - TRACE_LEN / 2
  const e1 = TRACE_CENTER_E + TRACE_LEN / 2
  return `LINESTRING(${e0} ${n} 0,${e1} ${n} 0)`
}

/** 沿走向收敛：中间最厚、两端变薄（1 → 0.28），这就是尖灭趋势。 */
function taperAt(station: number): number {
  const mid = STATIONS[Math.floor(STATIONS.length / 2)] ?? 0
  const half = Math.max(mid - STATIONS[0], 1)
  const t = Math.abs(station - mid) / half
  return 1 - 0.72 * t * t
}

function sectionAt(station: number, index: number): WallSectionInput {
  // 最东侧一条刻意留空：墙上会是一条虚线位置线（"漏画了哪条一眼看见"）
  if (station === STATIONS[STATIONS.length - 1]) {
    return {
      id: 9000 + index,
      sectionNo: `${station}线`,
      station,
      azimuth: AZIMUTH,
      cutThickness: CUT_THICKNESS,
      areaTotal: null,
      trace: traceAt(station),
      polygons: [],
    }
  }

  const k = taperAt(station)
  // 宽度 220、间距 80：让每片墙能分开看，又保持"连成一挂"的观感
  const ru = 110 * k
  const rv = 66 * k
  const orePts = lens(CENTER_U, CENTER_V, ru, rv, index * 0.7)

  const polygons: WallSectionInput['polygons'] = [
    {
      id: 8000 + index * 10,
      polygonNo: 'P1',
      kind: 'ore',
      areaValue: round(Math.abs(signedArea(orePts))),
      isSelfIntersect: false,
      geometry: toPolygonWKT(orePts),
    },
  ]

  // 夹石：只在中段的几条断面里出现，贴着矿体下缘
  if (station === 160 || station === 400) {
    const w1 = lens(CENTER_U - ru * 0.35, CENTER_V - rv * 0.45, 34 * k, 15 * k, 2.1 + index)
    polygons.push({
      id: 8000 + index * 10 + 1,
      polygonNo: 'P2',
      kind: 'waste',
      areaValue: round(Math.abs(signedArea(w1))),
      isSelfIntersect: false,
      geometry: toPolygonWKT(w1),
    })
  }
  if (station === 240) {
    const w2 = lens(CENTER_U + ru * 0.3, CENTER_V + rv * 0.35, 26 * k, 13 * k, 5.7 + index)
    polygons.push({
      id: 8000 + index * 10 + 2,
      polygonNo: 'P3',
      kind: 'waste',
      areaValue: round(Math.abs(signedArea(w2))),
      isSelfIntersect: false,
      geometry: toPolygonWKT(w2),
    })
  }

  return {
    id: 9000 + index,
    sectionNo: `${station}线`,
    station,
    azimuth: AZIMUTH,
    cutThickness: CUT_THICKNESS,
    areaTotal: round(polygons.reduce((s, p) => s + (p.kind === 'ore' ? (p.areaValue ?? 0) : -(p.areaValue ?? 0)), 0)),
    trace: traceAt(station),
    polygons,
  }
}

const sections = STATIONS.map((s, i) => sectionAt(s, i))

const app = createApp({
  render: () =>
    h('div', { class: 'mx-auto max-w-[1560px] p-6' }, [
      h('div', { class: 'mb-3 flex flex-wrap items-end justify-between gap-2' }, [
        h('div', {}, [
          h('div', { class: 'text-[11px] uppercase tracking-widest text-cyan-500/80' }, 'S2 断面切片墙 · PG-47 断面编辑（只读）'),
          h('h1', { class: 'mt-1 text-xl font-semibold text-slate-100' }, 'SS1 0~640 线 · 矿体沿走向收敛、局部夹石'),
        ]),
        h('div', { class: 'text-right text-[11px] leading-5 text-slate-500' }, [
          h('div', {}, '9 条断面 · 间距 80 m · 方位 90° · 切图厚度 3 m'),
          h('div', {}, '最东一条未画轮廓（虚线位置线）· 中段两条双层夹石'),
        ]),
      ]),
      h('div', {
        id: 'viewport',
        class: 'relative overflow-hidden rounded-xl border border-slate-800/70',
        style: 'height: 74vh; background: radial-gradient(120% 90% at 30% 0%, #10233c 0%, #0a1220 45%, #05080f 100%)',
      }),
      h('div', { class: 'mt-2 flex flex-wrap items-center gap-4 text-[11px] text-slate-500' }, [
        h('span', { class: 'flex items-center gap-1.5' }, [
          h('span', { class: 'inline-block h-2 w-2 rounded-sm', style: 'background:#22d3ee' }),
          '矿体',
        ]),
        h('span', { class: 'flex items-center gap-1.5' }, [
          h('span', { class: 'inline-block h-2 w-2 rounded-sm', style: 'background:#f97316' }),
          '夹石',
        ]),
        h('span', {}, '拖拽旋转 · 滚轮缩放 · 右键平移'),
        h('span', { class: 'text-slate-600' }, '凸多边形/凹多边形都走 earcut；自交轮廓降级为线框'),
      ]),
    ]),
})
app.mount('#demo')

/* ---- 场景装配：等 DOM 挂好再量尺寸 ---- */
window.setTimeout(() => {
  const host = document.getElementById('viewport')
  if (!host) return
  const q = new URLSearchParams(window.location.search)
  // 正视/俯视时九条断面的标签会沿纵深叠在一条线上（这是正投影的必然结果，
  // 页面上用户转个角度就散了）。截图时用 ?labels=0 关掉，拍"纯净剖面"。
  const labels = q.get('labels') !== '0'
  const viewer = createViewer(host)
  const wall = buildSectionWall(sections, { labels })
  viewer.scene.add(wall.group)

  const view = (q.get('view') ?? 'iso') as 'iso' | 'front' | 'top' | 'side'
  viewer.setView(view)
  viewer.fit(wall.box, 1.08)
  viewer.requestRender()

  // 只读样张：几何降级/数据提醒只在**真出现时**warn（这是给人看的信号，不是日志噪音）
  if (wall.issues.length) console.warn('[section-wall demo] 数据提醒', wall.issues)
}, 60)
