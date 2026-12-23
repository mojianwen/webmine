/**
 * 三类端到端业务场景的测试数据生成器（确定性，无随机数）
 *
 * 设计原则：
 *   1) 几何自洽——钻孔由"倾斜板状矿体 + 射线求交"反算孔口位置，保证每个孔真的穿矿，
 *      理论穿矿长度可逐孔核算，而不是"看起来像矿"的假数据。
 *   2) 解析真值——地表两期是常数高差（-5 m），体积 = 投影面积 × 高差，可精确断言；
 *      巷道断面是矩形/半圆拱，面积与体积可闭式核算。
 *   3) 覆盖异常——重复点、超界高程、坏行、夹石、特高品位、近垂直孔（≥80°）都在数据里。
 *
 * 用法：node scripts/qa/e2e/gen-data.mjs
 * 产出：scripts/qa/e2e/data/*.csv + *.json + manifest.json
 */
import fs from 'node:fs/promises'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const HERE = path.dirname(fileURLToPath(import.meta.url))
const OUT = path.join(HERE, 'data')
const DEG = Math.PI / 180
const r3 = (v) => Math.round(v * 1000) / 1000
const r2 = (v) => Math.round(v * 100) / 100

/* ===================== 场景一：倾斜板状金矿体 ===================== */

// 走向 60°，倾向 150°，倾角 45°，真厚度 20 m。坐标系 EPSG:4543（中央子午线 102°）。
const STRIKE_AZ = 60
const DIP_AZ = 150
const ORE_DIP = 45
const TRUE_THICK = 20
const HALF_T = TRUE_THICK / 2
const P0 = [500300, 3200300, 1010] // 矿体中心面上一点
const S_MAX = 450 // 矿体模型走向半长（勘探控制 800 m，外扩 50 m 避免边界效应）
const U_MIN = -200 // 矿体模型上倾边界（孔位只到 -160，留 40 m 余量）
const U_MAX = 240 // 矿体模型下倾边界（孔位只到 +200）

const T = [Math.sin(STRIKE_AZ * DEG), Math.cos(STRIKE_AZ * DEG), 0]
const D = [
  Math.sin(DIP_AZ * DEG) * Math.cos(ORE_DIP * DEG),
  Math.cos(DIP_AZ * DEG) * Math.cos(ORE_DIP * DEG),
  -Math.sin(ORE_DIP * DEG),
]
let N = [
  T[1] * D[2] - T[2] * D[1],
  T[2] * D[0] - T[0] * D[2],
  T[0] * D[1] - T[1] * D[0],
]
if (N[2] < 0) N = N.map((v) => -v)

const add = (a, b) => [a[0] + b[0], a[1] + b[1], a[2] + b[2]]
const mul = (a, k) => [a[0] * k, a[1] * k, a[2] * k]
const sub = (a, b) => [a[0] - b[0], a[1] - b[1], a[2] - b[2]]
const dot = (a, b) => a[0] * b[0] + a[1] * b[1] + a[2] * b[2]

/** 地表高程（缓丘，1185~1245）。 */
function surfZ(e, n) {
  return 1215 + 18 * Math.sin((e - 500000) / 180) + 12 * Math.cos((n - 3200000) / 210)
}

/** 矿体局部坐标：s 走向、u 下倾、w 法向（面上为正）。 */
function oreCoord(p) {
  const v = sub(p, P0)
  return { s: dot(v, T), u: dot(v, D), w: dot(v, N) }
}

function inOre(p) {
  const { s, u, w } = oreCoord(p)
  return Math.abs(w) <= HALF_T && Math.abs(s) <= S_MAX && u >= U_MIN && u <= U_MAX
}

/**
 * 已知矿体上一点 M，沿倾向（方位 150°）以 dip 打孔，求孔口：使射线正好穿过 M。
 * 孔口必须落在地表，故解 f(t)=surfZ(Mh - t·uh·h) - (Mz + t·|uz|) = 0，二分。
 * t 是沿孔长（不是水平距离）——把两者混用会让孔口退到矿体正上方，射线打不到矿。
 */
function collarFor(M, dipDeg) {
  const az = DIP_AZ * DEG
  const uz = Math.sin(dipDeg * DEG) // 负值
  const uh = Math.cos(dipDeg * DEG)
  if (uh < 1e-9) {
    return { e: M[0], n: M[1], z: surfZ(M[0], M[1]) }
  }
  const hx = uh * Math.sin(az)
  const hy = uh * Math.cos(az)
  const f = (t) => {
    const e = M[0] - t * hx
    const n = M[1] - t * hy
    return surfZ(e, n) - (M[2] - t * uz) // uz<0 → Mz + t|uz|
  }
  let lo = 0
  let hi = 5000
  if (f(lo) < 0) throw new Error('孔口求解失败：矿体高于地表（应调整 U 范围）')
  if (f(hi) > 0) throw new Error('孔口求解失败：5 km 内未找到地表交点')
  for (let k = 0; k < 80; k++) {
    const mid = (lo + hi) / 2
    if (f(mid) > 0) lo = mid
    else hi = mid
  }
  const t = (lo + hi) / 2
  return { e: M[0] - t * hx, n: M[1] - t * hy, z: surfZ(M[0] - t * hx, M[1] - t * hy) }
}

/** 射线与矿体上下盘求交，返回沿孔长的进入/穿出深度。 */
function intersectOre(C, dir) {
  const w0 = dot(sub(C, P0), N)
  const un = dot(dir, N)
  if (Math.abs(un) < 1e-9) return null
  const t1 = (HALF_T - w0) / un
  const t2 = (-HALF_T - w0) / un
  const tin = Math.min(t1, t2)
  const tout = Math.max(t1, t2)
  if (tin < 0 || tout <= tin) return null
  return { tin, tout, len: tout - tin }
}

const holes = []
const lines = 9
for (let i = 0; i < lines; i++) {
  const s = -400 + i * 100
  for (let j = 0; j < 11; j++) {
    const u = -160 + j * 36 // 孔位沿倾向 -160 → 200，步 36（不贴矿体边界）
    // 倾角组合：以 -70° 为主，混入 -65°/-80°，并留 1 个 -90° 垂直孔
    let dip = -70
    if (j % 5 === 0) dip = -80
    else if (j % 7 === 0) dip = -65
    holes.push({ line: `L${String(i + 1).padStart(2, '0')}`, s, u, dip })
  }
}
holes.push({ line: 'L05', s: 0, u: 20, dip: -90, special: 'vertical' }) // 第 100 孔

const holeRows = []
const sampleRows = []
const surveyRows = []
const holeStats = []

for (let h = 0; h < holes.length; h++) {
  const spec = holes[h]
  const M = add(add(P0, mul(T, spec.s)), mul(D, spec.u))
  const collar = collarFor(M, spec.dip)
  const az = spec.dip > -89.999 ? DIP_AZ : 0
  const dir = [
    Math.cos(spec.dip * DEG) * Math.sin(az * DEG),
    Math.cos(spec.dip * DEG) * Math.cos(az * DEG),
    Math.sin(spec.dip * DEG),
  ]
  const hit = intersectOre([collar.e, collar.n, collar.z], dir)
  if (!hit) throw new Error(`孔 ${h + 1} 未穿矿体（s=${spec.s},u=${spec.u},dip=${spec.dip}）`)

  const depth = Math.ceil((hit.tout + 30) / 2) * 2
  const holeNo = `ZK${String(h + 1).padStart(3, '0')}`

  // 测斜：每 50 m 一点，方位/倾角按固定相位缓慢漂移（确定性）
  const survey = []
  for (let d = 0; d <= depth; d += 50) {
    const phase = (h * 7 + d) / 97
    const azRaw = az + 1.2 * Math.sin(phase)
    survey.push({
      depth: Math.min(d, depth),
      // 方位归一到 [0,360)、倾角夹到 [-90,90]：垂直孔漂移会被接口直接拒（10001）
      az: r2(((azRaw % 360) + 360) % 360),
      dip: r2(Math.max(-90, Math.min(90, spec.dip + 0.8 * Math.cos(phase)))),
    })
  }
  if (survey[survey.length - 1].depth !== depth) {
    survey.push({ depth, az: survey[0].az, dip: survey[0].dip })
  }

  // 样品：2 m 连续，末段补到孔深（保证偶数孔深可整除，这里 depth 已取偶）
  const samples = []
  let n = 0
  let oreLen = 0
  const oreIdx = []
  for (let d = 0; d < depth; d += 2) {
    const mid = d + 1
    const p = [collar.e + dir[0] * mid, collar.n + dir[1] * mid, collar.z + dir[2] * mid]
    const isOre = inOre(p)
    const { w, s } = oreCoord(p)
    let lith = isOre ? 'ORE' : 'WASTE'
    let grade = isOre
      ? 2.0 + 1.2 * (1 - Math.abs(w) / HALF_T) + 0.35 * Math.sin(s / 37 + h)
      : 0.08 + 0.1 * Math.abs(Math.sin((h + d) / 11))
    n++
    if (isOre) {
      oreLen += 2
      oreIdx.push(samples.length)
    }
    samples.push({
      no: `${holeNo}-S${String(n).padStart(3, '0')}`,
      from: d,
      to: d + 2,
      lith,
      grade: r2(grade),
    })
  }

  // 夹石：矿段中部插 1 段 2 m；每 23 孔加厚到 4 m（> 最大夹石 2 m，验证劈段）
  if (oreIdx.length >= 6) {
    const at = oreIdx[Math.floor(oreIdx.length * 0.45)]
    const thickness = h % 23 === 0 ? 2 : 1
    for (let k = 0; k < thickness && at + k < samples.length; k++) {
      samples[at + k].lith = 'WASTE'
      samples[at + k].grade = 0.35
      oreLen -= 2
    }
  }

  // 特高品位：3 个孔各 1 个样品（> 阈值 20 g/t，用于特高品位处理链路）
  const highGradeHoles = [7, 41, 88]
  const hi = highGradeHoles.indexOf(h)
  if (hi >= 0 && oreIdx.length > 4) {
    const at = oreIdx[Math.floor(oreIdx.length * 0.7)]
    if (samples[at].lith === 'ORE') samples[at].grade = r2(28.5 + hi * 3.1)
  }

  holeRows.push({
    holeNo,
    type: spec.dip === -90 ? 'vertical' : 'inclined',
    e: r3(collar.e),
    n: r3(collar.n),
    z: r3(collar.z),
    depth,
    az,
    dip: spec.dip,
    line: spec.line,
    oreFrom: r2(hit.tin),
    oreLen: r2(hit.len),
  })
  surveyRows.push(...survey.map((s) => ({ holeNo, ...s })))
  sampleRows.push(...samples.map((s) => ({ holeNo, ...s })))
  holeStats.push({
    holeNo,
    line: spec.line,
    dip: spec.dip,
    depth,
    oreFrom: r2(hit.tin),
    theoryLen: r2(hit.len),
    oreLen: r2(oreLen),
    samples: samples.length,
    oreSamples: samples.filter((s) => s.lith === 'ORE').length,
    avgGrade: r2(
      samples.filter((s) => s.lith === 'ORE').reduce((a, s) => a + s.grade, 0) /
        Math.max(1, samples.filter((s) => s.lith === 'ORE').length),
    ),
  })
}

/* ===================== 场景二：地表点集（三期） ===================== */

const GRID = { x0: 500000, y0: 3200000, step: 50, nx: 15, ny: 15 }
const basePts = []
for (let i = 0; i < GRID.nx; i++) {
  for (let j = 0; j < GRID.ny; j++) {
    const e = GRID.x0 + i * GRID.step
    const n = GRID.y0 + j * GRID.step
    const z = 1000 + 30 * Math.sin(i / 3) + 20 * Math.cos(j / 4)
    basePts.push({ no: `P${String(i * GRID.ny + j + 1).padStart(4, '0')}`, e, n, z })
  }
}
const areaA = (GRID.nx - 1) * GRID.step * ((GRID.ny - 1) * GRID.step) // 490000 m²

const ptsA = basePts.map((p) => ({ ...p, z: r3(p.z) }))
const ptsB = basePts.map((p) => ({ ...p, z: r3(p.z - 5) }))
// C 期：中心 3×3 顶点再下沉 3 m（局部采坑），用于验证"局部变化"下的增量
const ptsC = basePts.map((p, k) => {
  const i = Math.floor(k / GRID.ny)
  const j = k % GRID.ny
  const pit = i >= 5 && i <= 7 && j >= 5 && j <= 7 ? 3 : 0
  return { ...p, z: r3(p.z - 5 - pit) }
})

// 异常点集：3 个重复点（水平距 0.004 m）+ 1 个高程越界 + 1 行缺列
const ptsBad = ptsA.slice(0, 40).map((p) => ({ ...p }))
ptsBad.push({ no: 'DUP1', e: GRID.x0, n: GRID.y0, z: r3(ptsA[0].z + 7) })
ptsBad.push({ no: 'DUP2', e: GRID.x0 + 0.004, n: GRID.y0, z: r3(ptsA[0].z + 9) })
ptsBad.push({ no: 'DUP3', e: GRID.x0 + 0.002, n: GRID.y0 + 0.003, z: r3(ptsA[0].z + 5) })
ptsBad.push({ no: 'HIGH1', e: GRID.x0 + 100, n: GRID.y0 + 100, z: 2000 })

/** 独立基准：逐三角棱柱积分（不复用后端算法）。规则网格按固定对角线剖分。 */
function tinVolume(upper, lower) {
  const idx = (i, j) => i * GRID.ny + j
  let vol = 0
  const tri = (a, b, c) => {
    const A = [upper[a], upper[b], upper[c]]
    const B = [lower[a], lower[b], lower[c]]
    // 水平投影面积（绝对值）
    const ux = A[1].e - A[0].e, uy = A[1].n - A[0].n
    const vx = A[2].e - A[0].e, vy = A[2].n - A[0].n
    const area = Math.abs(ux * vy - uy * vx) / 2
    // 线性插值下，三棱柱体积 = 面积 × 三个顶点高差的平均
    const dh = (A[0].z - B[0].z + A[1].z - B[1].z + A[2].z - B[2].z) / 3
    vol += area * dh
  }
  for (let i = 0; i < GRID.nx - 1; i++) {
    for (let j = 0; j < GRID.ny - 1; j++) {
      const a = idx(i, j), b = idx(i + 1, j), c = idx(i, j + 1), d = idx(i + 1, j + 1)
      if ((i + j) % 2 === 0) {
        tri(a, b, d)
        tri(a, d, c)
      } else {
        tri(a, b, c)
        tri(b, d, c)
      }
    }
  }
  return vol
}
const volAB = tinVolume(ptsA, ptsB)
const volAC = tinVolume(ptsA, ptsC)
// 格网法（5 m 格心、重心内插）对常数高差同样精确，局部坑略有偏差
const layerSum = volAB

/* ===================== 场景三：巷道导线与支距 ===================== */

const LEVEL = 500
const SURVEY = []

function makeTraverse({ code, name, type, pts, z0, slope, section, offsets }) {
  // pts: 水平折线顶点 [[e,n],...]；沿折线每 20 m 一个测站
  const segs = []
  let total = 0
  for (let k = 1; k < pts.length; k++) {
    const dx = pts[k][0] - pts[k - 1][0]
    const dy = pts[k][1] - pts[k - 1][1]
    const L = Math.hypot(dx, dy)
    segs.push({ from: pts[k - 1], to: pts[k], len: L, dir: [dx / L, dy / L] })
    total += L
  }
  const at = (d) => {
    let rest = d
    for (const s of segs) {
      if (rest <= s.len + 1e-9) {
        return [s.from[0] + s.dir[0] * rest, s.from[1] + s.dir[1] * rest]
      }
      rest -= s.len
    }
    const s = segs[segs.length - 1]
    return [s.to[0], s.to[1]]
  }
  const stations = []
  for (let d = 0; d <= total + 1e-9; d += 20) {
    const [e, n] = at(d)
    const z = z0 + slope * d
    stations.push({
      stationNo: `${code}-C${String(Math.round(d / 20) + 1).padStart(2, '0')}`,
      e: r3(e),
      n: r3(n),
      z: r3(z),
      roofElev: r3(z + section.up),
      floorElev: r3(z - section.down),
    })
  }
  const rows = []
  let seq = 0
  for (let d = 0; d <= total + 1e-9; d += 5) {
    seq++
    rows.push({
      seq,
      step: r2(d),
      left: section.left,
      right: section.right,
      up: section.up,
      down: section.down,
    })
  }
  return { code, name, type, level: LEVEL, length: r2(total), stations, rows, section }
}

const SEC_RECT = { left: 1.5, right: 1.5, up: 1.8, down: 1.6 } // 3.0 × 3.4 = 10.2 m²
const SEC_ARCH = { left: 1.5, right: 1.5, up: 1.6, down: 1.5 } // 直墙 1.6 + 半圆拱 1.5 → 全高 3.1（与 h1 = 全高 − B/2 自洽）

const traverses = [
  makeTraverse({
    code: 'T500-1',
    name: '500 中段主运输巷',
    type: 'main',
    pts: [[500050, 3200050], [500450, 3200050]],
    z0: 950,
    slope: 0.005,
    section: SEC_RECT,
    offsets: true,
  }),
  makeTraverse({
    code: 'T500-3',
    name: '500 中段穿脉（与主巷十字交叉）',
    type: 'branch',
    pts: [[500250, 3200020], [500250, 3200080]],
    z0: 951,
    slope: 0,
    section: SEC_RECT,
    offsets: true,
  }),
  makeTraverse({
    code: 'T500-2',
    name: '500 中段沿脉（含 45° 转弯）',
    type: 'branch',
    pts: [[500050, 3200150], [500150, 3200150], [500206.57, 3200206.57], [500306.57, 3200206.57]],
    z0: 952,
    slope: 0,
    section: SEC_RECT,
    offsets: true,
  }),
  makeTraverse({
    code: 'T500-4',
    name: '500 中段拱形短巷',
    type: 'branch',
    pts: [[500050, 3200250], [500110, 3200250]],
    z0: 953,
    slope: 0,
    section: SEC_ARCH,
    offsets: true,
  }),
]

const RECT_AREA = (SEC_RECT.left + SEC_RECT.right) * (SEC_RECT.up + SEC_RECT.down)
const ARCH_AREA = 3.0 * SEC_ARCH.up + (Math.PI * 1.5 * 1.5) / 2

/* ===================== 写文件 ===================== */

async function writeCsv(name, header, rows) {
  const body = [header.join(','), ...rows.map((r) => r.map((v) => (v === undefined || v === null ? '' : v)).join(','))].join('\n')
  await fs.writeFile(path.join(OUT, name), '\uFEFF' + body + '\n', 'utf8')
}

async function main() {
  await fs.mkdir(OUT, { recursive: true })

  await writeCsv(
    '01_collar.csv',
    ['孔号', '孔型', '开孔坐标E', '开孔坐标N', '开孔坐标Z', '最大孔深', '方位角', '倾角', '勘探线', '见矿深度', '穿矿长度'],
    holeRows.map((h) => [h.holeNo, h.type, h.e, h.n, h.z, h.depth, h.az, h.dip, h.line, h.oreFrom, h.oreLen]),
  )
  await writeCsv(
    '02_survey.csv',
    ['孔号', '深度', '方位角', '倾角'],
    surveyRows.map((s) => [s.holeNo, s.depth, s.az, s.dip]),
  )
  await writeCsv(
    '03_sample.csv',
    ['孔号', '样品号', '自', '至', '岩性', 'Au'],
    sampleRows.map((s) => [s.holeNo, s.no, s.from, s.to, s.lith, s.grade]),
  )
  await writeCsv(
    '04_points_a.csv',
    ['点号', '编码', 'E', 'N', 'Z'],
    ptsA.map((p) => [p.no, 'TIN', p.e, p.n, p.z]),
  )
  await writeCsv(
    '05_points_b.csv',
    ['点号', '编码', 'E', 'N', 'Z'],
    ptsB.map((p) => [p.no, 'TIN', p.e, p.n, p.z]),
  )
  await writeCsv(
    '06_points_c.csv',
    ['点号', '编码', 'E', 'N', 'Z'],
    ptsC.map((p) => [p.no, 'TIN', p.e, p.n, p.z]),
  )
  await writeCsv(
    '07_points_bad.csv',
    ['点号', '编码', 'E', 'N', 'Z'],
    [...ptsBad.map((p) => [p.no, 'CHK', p.e, p.n, p.z]), ['BAD1', 'CHK', 500100, '', 1000]],
  )
  for (const t of traverses) {
    await writeCsv(
      `08_offsets_${t.code}.csv`,
      ['站序', '步距', '左距', '右距', '上高', '下高'],
      t.rows.map((r) => [r.seq, r.step, r.left, r.right, r.up, r.down]),
    )
  }

  const stationsJson = Object.fromEntries(
    traverses.map((t) => [t.code, { name: t.name, type: t.type, level: t.level, length: t.length, stations: t.stations }]),
  )
  await fs.writeFile(path.join(OUT, '09_stations.json'), JSON.stringify(stationsJson, null, 2), 'utf8')

  // 人工核对样例：3 个孔的完整样品（文档里贴前 30 行）
  const sampleHoles = ['ZK001', 'ZK050', 'ZK100']
  const samplePreview = Object.fromEntries(
    sampleHoles.map((no) => [no, sampleRows.filter((s) => s.holeNo === no && s.from >= (holeRows.find((h) => h.holeNo === no).oreFrom - 10)).slice(0, 30)]),
  )

  const dipMix = {}
  for (const h of holeRows) dipMix[h.dip] = (dipMix[h.dip] || 0) + 1

  const manifest = {
    generatedAt: new Date().toISOString(),
    coordinateSystem: 'EPSG:4543（CGCS2000 / 3° GK CM 102E，假东 500000）',
    scene1: {
      orebody: {
        strikeAzimuth: STRIKE_AZ,
        dipAzimuth: DIP_AZ,
        dip: ORE_DIP,
        trueThickness: TRUE_THICK,
        strikeLength: S_MAX * 2,
        downDipExtent: U_MAX - U_MIN,
        center: P0.map(r3),
        density: 2.7,
      },
      holes: {
        count: holeRows.length,
        lines,
        holesPerLine: 11,
        spacingAlongStrike: 100,
        spacingAlongDip: 36,
        dipMix,
        collarZRange: [r3(Math.min(...holeRows.map((h) => h.z))), r3(Math.max(...holeRows.map((h) => h.z)))],
        depthRange: [Math.min(...holeRows.map((h) => h.depth)), Math.max(...holeRows.map((h) => h.depth))],
        sampleCount: sampleRows.length,
        oreSampleCount: sampleRows.filter((s) => s.lith === 'ORE').length,
        surveyCount: surveyRows.length,
        theoryOreLengthTotal: r2(holeStats.reduce((a, h) => a + h.theoryLen, 0)),
        highGradeSamples: sampleRows.filter((s) => s.grade >= 20).length,
        holesWithNoOre: holeStats.filter((h) => h.oreLen === 0).map((h) => h.holeNo),
      },
      holeStats,
      samplePreview,
      // 标定块段：90×90、真厚度 20、体重 2.7，可闭式核算
      calibrationBlocks: {
        count: 4,
        areaEach: 8100,
        thickness: 20,
        density: 2.7,
        volumeEach: 8100 * 20,
        tonnageEach: 8100 * 20 * 2.7,
        volumeTotal: 4 * 8100 * 20,
        tonnageTotal: 4 * 8100 * 20 * 2.7,
      },
    },
    scene2: {
      grid: GRID,
      pointCount: basePts.length,
      area: areaA,
      drop: 5,
      expectedVolumeAB: r3(volAB),
      expectedVolumeAC: r3(volAC),
      expectedDeltaC: r3(volAC - volAB),
      layerDsl: '940 21 1045',
      layerCount: 5,
      // 9 个顶点下沉 3 m，影响范围大于坑底投影：等效面积 = 增量体积 / 下沉量
      affectedAreaApprox: r3((volAC - volAB) / 3),
      pitDepth: 3,
      badPointSet: { validCandidates: 40, duplicates: 3, outOfRange: 1, badLines: 1 },
    },
    scene3: {
      level: LEVEL,
      traverses: traverses.map((t) => ({
        code: t.code,
        name: t.name,
        type: t.type,
        length: t.length,
        stationCount: t.stations.length,
        offsetCount: t.rows.length,
        sectionArea: r2(t.code === 'T500-4' ? ARCH_AREA : RECT_AREA),
        expectedVolume: r3(t.length * (t.code === 'T500-4' ? ARCH_AREA : RECT_AREA)),
      })),
      rectArea: r2(RECT_AREA),
      archArea: r2(ARCH_AREA),
      crossOverlapVolume: r3(3.0 * 3.0 * 3.4),
      expectedMainPlusCrossCut: r3(400 * RECT_AREA + 60 * RECT_AREA - 3.0 * 3.0 * 3.4),
    },
  }
  await fs.writeFile(path.join(OUT, 'manifest.json'), JSON.stringify(manifest, null, 2), 'utf8')

  /* 自检：数据必须自洽，否则不要拿去测 */
  const problems = []
  if (holeRows.length !== 100) problems.push(`钻孔数 ${holeRows.length} != 100`)
  if (manifest.scene1.holes.holesWithNoOre.length) problems.push(`存在无矿孔：${manifest.scene1.holes.holesWithNoOre.join(',')}`)
  const ratio = manifest.scene1.holes.theoryOreLengthTotal
  if (!(ratio > 0)) problems.push('理论穿矿总长为 0')
  if (Math.abs(volAB - areaA * 5) > 1e-6) problems.push(`AB 期体积 ${volAB} != ${areaA * 5}`)
  for (const t of manifest.scene3.traverses) {
    if (!(t.length > 0) || !(t.sectionArea > 0)) problems.push(`${t.code} 几何异常`)
  }
  if (problems.length) {
    console.error('✗ 自检失败：\n  ' + problems.join('\n  '))
    process.exit(1)
  }

  console.log('✓ 数据生成完成 →', OUT)
  console.log(`  场景1：${holeRows.length} 孔 / ${sampleRows.length} 样 / ${surveyRows.length} 测斜点；` +
    `孔深 ${manifest.scene1.holes.depthRange.join('~')} m；理论穿矿总长 ${manifest.scene1.holes.theoryOreLengthTotal} m`)
  console.log(`  场景2：${basePts.length} 点 ×3 期；AB 期体积 ${volAB.toFixed(0)} m³（解析 ${areaA * 5}）`)
  console.log(`  场景3：${traverses.length} 条巷道 / ${traverses.reduce((a, t) => a + t.rows.length, 0)} 组支距；` +
    `矩形断面 ${RECT_AREA} m²，半圆拱 ${ARCH_AREA.toFixed(3)} m²`)
}

main().catch((e) => {
  console.error(e)
  process.exit(1)
})
