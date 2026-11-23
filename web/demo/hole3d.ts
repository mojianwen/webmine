/**
 * 单孔轨迹三维的**效果样张**页（不是业务页面，不进生产构建）。
 *
 * 为什么留这个文件：
 *   三维效果没法靠单测钉住，也不方便让同事每次都登系统、翻到某个孔去比对。
 *   这里用一份"像真的一样"的造数直接挂**真实组件**（HoleTrajectory3D.vue），
 *   跑 `npm run dev` 后访问 /demo/hole3d.html 就能看效果；改渲染代码立即生效。
 *
 * 边界：
 *   · 只挂组件、只喂假数据，**不接后端、不写库**；
 *   · `vite build` 只以 index.html 为入口，所以这个页不会进 dist；
 *   · 造数刻意包含三类真实脏数据：6 m 夹石（超 ALG-08 最大夹石）、
 *     一段无品位样品（null）、以及倾角/方位全程变化（考验轨迹插值）。
 */
import { createApp, h } from 'vue'
import '../src/index.css'
import HoleTrajectory3D from '../src/components/HoleTrajectory3D.vue'
import type { HoleDetail, SampleViewRow, TrajectoryResult } from '../src/api/geo'

const COLLAR = { e: 500000, n: 3200000, z: 1285.4 }
const DEPTH_MAX = 320
const ISO = '2026-03-01T09:00:00+08:00'

/** 测斜：每 40 m 一个测点，倾角 68°→60° 渐缓，方位 112°→118° 渐转（真实斜孔的样子） */
const SURVEYS = [
  { d: 0, dip: -68, az: 112 },
  { d: 40, dip: -68.4, az: 112.6 },
  { d: 80, dip: -67.5, az: 113.4 },
  { d: 120, dip: -66.2, az: 114.2 },
  { d: 160, dip: -65.1, az: 115.1 },
  { d: 200, dip: -63.8, az: 116.0 },
  { d: 240, dip: -62.4, az: 116.8 },
  { d: 280, dip: -61.2, az: 117.5 },
  { d: 320, dip: -60, az: 118 },
]

/** 按段恒定倾角/方位累加，得到孔口到孔底的轨迹点（与后端最小曲率法形状一致） */
function buildTrajectory(): TrajectoryResult {
  const points = [{ ...COLLAR }]
  for (let i = 1; i < SURVEYS.length; i++) {
    const a = SURVEYS[i - 1]
    const b = SURVEYS[i]
    const len = b.d - a.d
    const dip = (Math.abs((a.dip + b.dip) / 2) * Math.PI) / 180
    const az = (((a.az + b.az) / 2) * Math.PI) / 180
    const hor = len * Math.cos(dip)
    const prev = points[points.length - 1]
    points.push({
      e: prev.e + hor * Math.sin(az),
      n: prev.n + hor * Math.cos(az),
      z: prev.z - len * Math.sin(dip),
    })
  }
  return { method: 'min_curvature', points, doglegWarnings: [{ segment: 4, degrees: 3.2 }] }
}

/** 采样：0.2~4.6 g/t 的矿化分层，中间夹 6 m 夹石，另有一段无品位 */
const INTERVALS: { from: number; to: number; grade: number | null }[] = [
  { from: 0, to: 18, grade: 0.12 },
  { from: 18, to: 40, grade: 0.28 },
  { from: 40, to: 62, grade: 0.86 },
  { from: 62, to: 96, grade: 2.1 },
  { from: 96, to: 120, grade: 2.68 },
  { from: 120, to: 148, grade: 3.12 },
  { from: 148, to: 154, grade: 0.34 }, // 6 m 夹石（>2 m，圈矿时必须切开）
  { from: 154, to: 186, grade: 2.94 },
  { from: 186, to: 210, grade: 3.42 },
  { from: 210, to: 236, grade: 4.18 },
  { from: 236, to: 258, grade: 4.62 },
  { from: 258, to: 282, grade: 2.24 },
  { from: 282, to: 292, grade: null }, // 无化验结果：三维里显示为暗色，不猜值
  { from: 292, to: 320, grade: 0.42 },
]

function buildDetail(): HoleDetail {
  const samples: SampleViewRow[] = INTERVALS.map((it, i) => ({
    sample: {
      id: 1000 + i,
      mineId: 1,
      datasetId: 4,
      holeId: 1802,
      sampleNo: `ZK-1802-${String(i + 1).padStart(2, '0')}`,
      depthFrom: it.from,
      depthTo: it.to,
      lithCode: it.grade === null ? null : 'L2',
      assayNo: it.grade === null ? null : `A-${2000 + i}`,
      sampleMethod: '锯切',
      sampledAt: '2026-02-20',
      dataVer: 1,
      createdAt: ISO,
      updatedAt: ISO,
      version: 1,
    },
    grades:
      it.grade === null
        ? []
        : [
            {
              id: 5000 + i,
              mineId: 1,
              datasetId: 4,
              sampleId: 1000 + i,
              elementCode: 'Au',
              gradeRaw: it.grade,
              gradeValue: it.grade,
              gradeUnit: 'g/t',
              isProcessed: false,
              processNote: null,
              topgradeMode: null,
              dataVer: 1,
            },
          ],
    densities: [],
  }))

  return {
    hole: {
      id: 1802,
      mineId: 1,
      datasetId: 4,
      holeNo: 'ZK-1802',
      holeType: 'inclined',
      collar: { ...COLLAR },
      depthMax: DEPTH_MAX,
      azimuth: 112,
      dip: -68,
      trajectoryMethod: 'min_curvature',
      drilledAt: '2026-02-18',
      finalLithCode: 'L2',
      levelId: null,
      isOutOfRange: false,
      outOfRangeNote: null,
      dataVer: 1,
      createdAt: ISO,
      updatedAt: ISO,
      version: 1,
    },
    surveys: SURVEYS.map((s, i) => ({
      id: 9000 + i,
      mineId: 1,
      holeId: 1802,
      depth: s.d,
      azimuth: s.az,
      dip: s.dip,
      createdAt: ISO,
      updatedAt: ISO,
    })),
    samples,
  }
}

const trajectory = buildTrajectory()
const detail = buildDetail()

const app = createApp({
  render: () =>
    h('div', { class: 'mx-auto max-w-[1560px] p-6' }, [
      h('div', { class: 'mb-3 flex flex-wrap items-end justify-between gap-2' }, [
        h('div', {}, [
          h('div', { class: 'text-[11px] uppercase tracking-widest text-cyan-500/80' }, 'S1 场景底座 · PG-22 单孔轨迹三维（只读）'),
          h('h1', { class: 'mt-1 text-xl font-semibold text-slate-100' }, 'ZK-1802 斜孔 · 样品色带、深度刻度与偏移参考'),
        ]),
        h(
          'div',
          { class: 'text-right text-[11px] leading-5 text-slate-500' },
          [
            h('div', {}, '孔深 320 m · 倾角 −68°→−60° · 方位 112°→118°'),
            h('div', {}, '造数含 6 m 夹石与 10 m 无品位段（刻意留脏）'),
          ],
        ),
      ]),
      h(HoleTrajectory3D, { detail, trajectory, height: 720 }),
      h(
        'p',
        { class: 'mt-2 text-[11px] leading-5 text-slate-600' },
        '拖拽旋转 · 滚轮缩放 · 右键平移 · 悬停查看样品；按钮可切轴测/俯视/正视、只看矿段、自转与存图。三维只负责"看清楚"，所有数值均来自后端，不做任何重算。',
      ),
    ]),
})
app.mount('#demo')

/* 样张支持 ?view=front|top|side 与 ?ore=1：
   无头浏览器没法点按钮，靠这个参数把"换个视角"变成可复现的截图命令。 */
const VIEW_BTN = { iso: '轴测', top: '俯视', front: '正视', side: '侧视' } as const

function clickByText(text: string): boolean {
  const btn = [...document.querySelectorAll('button')].find((b) => (b.textContent ?? '').trim() === text)
  if (!btn) return false
  btn.click()
  return true
}

/** 改"矿体 ≥"输入框的值（v-model 是 input 事件，直接赋 value 不触发） */
function setCutoff(v: string): boolean {
  const el = document.querySelector('input[type="number"]')
  if (!(el instanceof HTMLInputElement)) return false
  el.value = v
  el.dispatchEvent(new Event('input', { bubbles: true }))
  return true
}

const q = new URLSearchParams(window.location.search)
const viewKey = q.get('view') ?? ''
const wantView = Object.prototype.hasOwnProperty.call(VIEW_BTN, viewKey) ? VIEW_BTN[viewKey as keyof typeof VIEW_BTN] : ''
const wantOre = q.get('ore') === '1'
const wantCutoff = q.get('cutoff') ?? ''

if (wantView || wantOre || wantCutoff) {
  // 等 three 动态 import 完成、首帧画出来再操作；否则按钮点了也还没有 viewer
  window.setTimeout(() => {
    if (wantCutoff) setCutoff(wantCutoff)
    if (wantOre) clickByText('只看矿段')
    if (wantView) clickByText(wantView)
  }, 1500)
}
