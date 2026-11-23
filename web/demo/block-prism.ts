/**
 * 块段棱柱体三维的**效果样张**页（不是业务页面，不进生产构建）。
 *
 * 为什么不直接挂 BlockPrisms3D.vue：那个组件的第一件事是"自己拉 /blocks/prisms 接口"，
 * 样张页没有登录态也没有后端。这里绕过组件、直接调 `buildBlockPrisms`，
 * 用一份"像真的一样"的造数把几何、材质、重叠配色跑一遍。
 * **样张只验证"画得对不对、好不好看"**；组件外壳（工具条/HUD/降级提示）由
 * BlockPrisms3D.test.ts 与真实页面负责。
 *
 * 造数刻意覆盖四种真实形态（也是四类只有三维才看得出来的问题）：
 *   · 四个中段自下而上**收敛**（顶部中段只留核心几块），这是剖面法最典型的形态；
 *   · 有一块**重复划分**的块段压在三个块上——「同一块矿算两遍」的直接证据；
 *   · 有一块**没挂中段**（进未定位层，暗黄，不猜标高），故意摆在西侧外面——
 *     摆在体里会被上面三层盖住，等于白造；
 *   · 有一块**没算过厚度**（只画虚线轮廓），挑的是**顶中段的外缘块**：
 *     虚线画在块段底面上，放体中间就与邻块底面共面、隔着半透明体看不见。
 *
 * 跑 `npm run dev` 后访问 /demo/block-prism.html；
 * 支持 ?view=iso|top|front 与 ?labels=0，便于无头浏览器复现同一张截图。
 */
import { createApp, h, ref } from 'vue'
import '../src/index.css'
import { buildBlockPrisms, type PrismBlockInput } from '../src/three/block-prism'
import { createViewer } from '../src/three/viewer'

/* ===== 造数参数：一个 5×4 的块段网格，格子 60 m，四个中段 ===== */

const ORIGIN_E = 500000
const ORIGIN_N = 3200000
const CELL = 60
const COLS = 5
const ROWS = 4

interface LevelSpec {
  id: number
  code: string
  elevation: number
  /** 该中段的"收敛系数"：1 = 全网格，越小则只保留核心（顶部尖灭）。 */
  spread: number
  /** 该中段的基础厚度（m）；真实数据里也是越靠上越薄。 */
  thickness: number
  /** 相对基底网格的东/北偏移（m）——矿体侧伏，中段越往上整体往东北挪一点。 */
  shiftE: number
  shiftN: number
}

/**
 * 中段间距 50 m，块段竖直厚度 17~34 m：刻意留出空隙，让四个中段在图上"一层一层"。
 *
 * 还有一件比配色更关键的事：**各中段要错开**（shiftE / shiftN）。
 * 四层若严格上下对齐，从轴测方向看过去，四层的前立面连成一张平墙，
 * 再多的透明度和棱线也救不回来——看到的就是"一个玻璃方块"。
 * 真实矿体本来也侧伏，中段之间天然错位，所以这个造数既好看又是对的。
 */
const LEVELS: LevelSpec[] = [
  { id: 11, code: '1000中段', elevation: 1000, spread: 1, thickness: 34, shiftE: -30, shiftN: -22 },
  { id: 12, code: '1050中段', elevation: 1050, spread: 1, thickness: 32, shiftE: -10, shiftN: -7 },
  { id: 13, code: '1100中段', elevation: 1100, spread: 0.85, thickness: 30, shiftE: 12, shiftN: 8 },
  { id: 14, code: '1150中段', elevation: 1150, spread: 0.6, thickness: 24, shiftE: 34, shiftN: 22 },
]

const shiftOf = (lv: LevelSpec) => ({ e: lv.shiftE, n: lv.shiftN })

/** 归一化椭圆半径：网格中心在 (2, 1.5)，让边界自然成"透镜"而不是方块。 */
function rhoOf(c: number, r: number): number {
  const x = (c - 2) / 2.6
  const y = (r - 1.5) / 2.2
  return Math.sqrt(x * x + y * y)
}

const round = (v: number) => Math.round(v * 100) / 100

/** 格子矩形 → WKT（与后端 ST_AsText 同形：第三位恒 0）。 */
function rectWKT(e0: number, n0: number, e1: number, n1: number): string {
  const ring = [
    [e0, n0],
    [e1, n0],
    [e1, n1],
    [e0, n1],
    [e0, n0],
  ]
    .map(([e, n]) => `${round(e)} ${round(n)} 0`)
    .join(',')
  return `POLYGON((${ring}))`
}

function categoryOf(rho: number): 'measured' | 'indicated' | 'inferred' {
  if (rho < 0.45) return 'measured'
  if (rho < 0.8) return 'indicated'
  return 'inferred'
}

let seq = 7100
const blocks: PrismBlockInput[] = []

for (const lv of LEVELS) {
  const sh = shiftOf(lv)
  for (let r = 0; r < ROWS; r++) {
    for (let c = 0; c < COLS; c++) {
      const rho = rhoOf(c, r)
      if (rho > lv.spread) continue
      const e0 = ORIGIN_E + c * CELL + sh.e
      const n0 = ORIGIN_N + r * CELL + sh.n
      const cat = categoryOf(rho)
      // 厚度随"离中心多远"变化：中心厚、边缘薄，符合矿体收敛
      const thickness = round(lv.thickness * (1 - 0.28 * rho))
      blocks.push({
        id: seq++,
        blockNo: `B${lv.elevation}-${c}${r}`,
        boundary: rectWKT(e0, n0, e0 + CELL, n0 + CELL),
        reserveCategory: cat,
        calcStatus: 'calculated',
        isExtrapolated: rho > 0.9,
        levelId: lv.id,
        levelCode: lv.code,
        levelElevation: lv.elevation,
        areaHorizontal: CELL * CELL,
        thicknessVertical: thickness,
        overlaps: [],
      })
    }
  }
}

/* ---- ① 重复划分：一块压在三个块上（重叠 = 储量重复计算的直接证据） ---- */

const centerBlock = blocks.find((b) => b.blockNo === 'B1100-21')
if (centerBlock) {
  const lv1100 = LEVELS.find((l) => l.id === 13)!
  const sh = shiftOf(lv1100)
  const e0 = ORIGIN_E + 2 * CELL + sh.e + 18
  const n0 = ORIGIN_N + 1 * CELL + sh.n + 14
  const dup: PrismBlockInput = {
    ...centerBlock,
    id: 7999,
    blockNo: 'B1100-补',
    boundary: rectWKT(e0, n0, e0 + CELL, n0 + CELL),
    thicknessVertical: 28,
    overlaps: [centerBlock.id],
  }
  // 被压住的三块（原块 + 东邻 + 北邻）也要反向记上，后端就是双向给的
  const hit = blocks.filter((b) => ['B1100-21', 'B1100-31', 'B1100-22'].includes(b.blockNo))
  for (const b of hit) {
    b.overlaps = [...b.overlaps, dup.id]
    dup.overlaps = [...dup.overlaps, b.id]
  }
  blocks.push(dup)
}

/* ---- ② 没挂中段：进未定位层，摆到西侧外面（摆在里面会被矿体盖住，摆南侧会在正视图里糊在体上） ---- */

blocks.push({
  id: 7998,
  blockNo: 'B-未定位',
  boundary: rectWKT(ORIGIN_E - 150, ORIGIN_N + 50, ORIGIN_E - 60, ORIGIN_N + 120),
  reserveCategory: 'inferred',
  calcStatus: 'pending',
  isExtrapolated: true,
  levelId: null,
  levelCode: '',
  levelElevation: null,
  areaHorizontal: 6300,
  thicknessVertical: 32,
  overlaps: [],
})

/* ---- ③ 没算过厚度：只画虚线轮廓。**必须挑顶中段的外缘块**：放在体中间，
        虚线轮廓与邻块底面共面，隔着半透明体根本看不见，等于没造 ---- */

const topRim = blocks.find((b) => b.blockNo === 'B1150-31')
if (topRim) topRim.thicknessVertical = null

/* ===== 页面 ===== */

const statLine = ref('')

const statsText = () =>
  '按中段标高叠放 · 挤出高度 = 竖直厚度 · 暗黄 = 未定位（标高未推断）· 玫红 = 重叠（储量被重复计算）'

const app = createApp({
  render: () =>
    h('div', { class: 'mx-auto max-w-[1560px] p-6' }, [
      h('div', { class: 'mb-3 flex flex-wrap items-end justify-between gap-2' }, [
        h('div', {}, [
          h('div', { class: 'text-[11px] uppercase tracking-widest text-cyan-500/80' }, 'S3 块段棱柱体 · PG-43 块段划分（只读）'),
          h('h1', { class: 'mt-1 text-xl font-semibold text-slate-100' }, `4 个中段 · ${blocks.length} 块段 · 一块重复划分压三块`),
        ]),
        h('div', { class: 'text-right text-[11px] leading-5 text-slate-500' }, [
          h('div', {}, '格子 60 m · 中段间距 50 m · 竖直厚度 17~34 m'),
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
          ['#22d3ee', '探明'],
          ['#a78bfa', '控制'],
          ['#64748b', '推断'],
          ['#f43f5e', '重叠'],
          ['#b45309', '未定位'],
        ] as [string, string][]).map(([color, label]) =>
          h('span', { class: 'flex items-center gap-1.5' }, [
            h('span', { class: 'inline-block h-2 w-2 rounded-sm', style: `background:${color}` }),
            label,
          ]),
        ),
        h('span', {}, statsText()),
      ]),
    ]),
})
app.mount('#demo')

/* ---- 场景装配：等 DOM 挂好再量尺寸 ---- */
window.setTimeout(() => {
  const host = document.getElementById('viewport')
  if (!host) return
  const q = new URLSearchParams(window.location.search)
  const labels = q.get('labels') === '1'
  const view = (q.get('view') ?? 'iso') as 'iso' | 'front' | 'top' | 'side'
  // 正视图里网格会被看成"一条条横贯画面的划痕"（GridHelper 正好侧对镜头），关掉。
  const viewer = createViewer(host, { grid: view !== 'front' })
  const scene = buildBlockPrisms(blocks, { labels })
  viewer.scene.add(scene.group)

  viewer.setView(view)
  // 底座的 fit 按"8 角点各自投影到自己的深度"求解，对厚块体偏保守（留白约 40%）。
  // 样张是给人看效果的，轴测比业务页面（1.1）更紧一点。
  // 正视/俯视反而要**大于 1**：这两个方向上包围盒最外沿正好落在画面边缘，
  // padding 给到 1.0 就会贴着边框被裁掉一条（实测底下一排块段少了两三个像素）。
  viewer.fit(scene.box, view === 'iso' ? 0.88 : 1.06)
  viewer.requestRender()

  const s = scene.stats
  statLine.value = `${s.blockCount} 块 · 成体 ${s.prismCount} · 仅轮廓 ${s.outlineOnlyCount} · 未定位 ${s.unlocatedCount} · 重叠 ${s.overlapPairCount} 对`
  // 只读样张：几何降级/数据提醒只在**真出现时**warn（这是给人看的信号，不是日志噪音）
  if (scene.issues.length) console.warn('[block-prism demo] 数据提醒', scene.issues)
}, 60)
