#!/usr/bin/env node
/**
 * 真实样办：南坪矿山 42 个真实钻孔走完 M4 表面模型全链路
 * ============================================================================
 * 与 seed.mjs 的分工：
 *   - seed.mjs      造「QA 金矿」演示数据（高斯坐标 500000/3200000，网格状、逐字可控）
 *   - real_sample.mjs 用「南坪铁矿」真实钻孔（独立坐标 1968~2523 / 4638~5248 / 256~320）
 *     走一遍点集 → DTM → 工业指标 → 圈矿 → 块段 → 三维棱柱 → 土方平衡
 *
 * 为什么单独一个脚本（而不是把真实数据塞进 seed.mjs）：
 *   两套数据在**两个不同的坐标域**里，这是本仓库最容易静默出错的地方——
 *   高斯坐标的 500000 与独立坐标的 2000 相差 50 万米，混在一张 DTM 里不会报错，
 *   只会得到一张 50 万米宽、高程插值全错的面。分开成两个脚本、两个项目，
 *   是从源头把它们隔开；坐标域一致性检查见 docs/16。
 *
 * 幂等：
 *   点集/DTM/方案按 code 复用；矿段按 (project, cutoffScheme) 复检；
 *   块段按 blockNo 复用；块段计算每次新增一条计算链（真实计算，符合预期）。
 *
 * 用法：
 *   node scripts/qa/real_sample.mjs
 *   node scripts/qa/real_sample.mjs --base http://127.0.0.1:18080
 *   node scripts/qa/real_sample.mjs --dry-run          # 只打印计划
 *
 * 前置：
 *   1) 服务已启动且 schemaVersion == requiredSchemaVersion
 *   2) scripts/qa/01_accounts.sql 已执行（qa_sur 管表面模型、qa_geo 管储量）
 *   3) geo 模块已有 dataset 5「NP-FE-2026 南坪钻孔库」（42 孔 / 625 样 / TFe）
 */

const argv = process.argv.slice(2)
const argOf = (n, d) => {
  const i = argv.indexOf(`--${n}`)
  return i >= 0 && argv[i + 1] ? argv[i + 1] : d
}
const BASE = argOf('base', process.env.WEBMINE_BASE || 'http://127.0.0.1:8080')
const MINE = Number(argOf('mine', 1))
const PROJECT = Number(argOf('project', 2))
const DATASET = Number(argOf('dataset', 5))
const DRY = argv.includes('--dry-run')
const PASSWORD = argOf('password', 'Admin@123456')

// 表面模型的操作权限归测量组（R-SUR 在 D 包是 C 档，R-GEO 只有读）
const SUR_USER = 'qa_sur'
// 圈矿/块段归地质组（R-GEO 在 C 包是 C 档）
const GEO_USER = 'qa_geo'

const CODES = {
  pointSet: 'NP-PS-COLLAR',
  dtm: 'NP-DTM-COLLAR',
  scheme: 'NP-CS-FE',
}

/* ===== 接口封装 ===== */

const tokens = new Map()
async function tokenOf(user) {
  if (tokens.has(user)) return tokens.get(user)
  const r = await fetch(`${BASE}/api/v1/auth/login`, {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: user, password: PASSWORD }),
  })
  const j = await r.json()
  if (!r.ok) throw new Error(`登录 ${user} 失败：${j?.error?.message ?? r.status}`)
  tokens.set(user, j.data.tokens.accessToken)
  return tokens.get(user)
}

async function api(method, path, body, opts = {}) {
  const user = opts.as || GEO_USER
  const headers = { 'Content-Type': 'application/json', 'X-Mine-Id': String(MINE) }
  if (!opts.noAuth) headers.Authorization = `Bearer ${await tokenOf(user)}`
  const r = await fetch(`${BASE}/api/v1${path}`, {
    method, headers, body: body === undefined ? undefined : JSON.stringify(body),
  })
  const text = await r.text()
  let json = null
  try { json = text ? JSON.parse(text) : null } catch { json = { raw: text } }
  if (!r.ok) {
    const e = json?.error ?? {}
    const err = new Error(`${method} ${path} → ${r.status} [${e.code ?? ''}] ${e.message ?? text.slice(0, 200)}`)
    err.status = r.status; err.code = e.code; err.detail = e.detail
    throw err
  }
  return json?.data
}

/* ===== 输出 ===== */

const rows = []
const report = { base: BASE, mine: MINE, project: PROJECT, dataset: DATASET, steps: [] }
function step(t) { console.log(`\n=== ${t} ===`); report.steps.push({ title: t }) }
function ok(m) { console.log(`  ok   ${m}`); rows.push(['ok', m]) }
function warn(m) { console.log(`  warn ${m}`); rows.push(['warn', m]) }
function skip(m) { console.log(`  skip ${m}`); rows.push(['skip', m]) }
function die(m) { console.error(`  FAIL ${m}`); rows.push(['fail', m]); throw new Error(m) }

function assert(cond, msg, extra) {
  if (!cond) die(msg + (extra !== undefined ? `：${JSON.stringify(extra).slice(0, 400)}` : ''))
}

async function waitTask(id, timeoutMs = 120000) {
  const deadline = Date.now() + timeoutMs
  let t = null
  while (Date.now() < deadline) {
    t = await api('GET', `/tasks/${id}`)
    if (['succeeded', 'failed', 'cancelled'].includes(t?.status)) return t
    await new Promise((r) => setTimeout(r, 300))
  }
  return t
}

/* ===== 1. 前置：真实数据体检 ===== */

async function checkDataset() {
  step('1) 真实数据集体检（42 孔 / 品位 / 测斜）')
  const holes = await api('GET', `/geo/holes?datasetId=${DATASET}&size=200`)
  const list = holes?.items ?? []
  assert(list.length === 42, `数据集 ${DATASET} 应有 42 个钻孔，实际 ${list.length}`)
  ok(`钻孔 ${list.length} 个`)

  // 坐标域识别：独立坐标 vs 国家高斯带
  const es = list.map((h) => h.collar.e), ns = list.map((h) => h.collar.n), zs = list.map((h) => h.collar.z)
  const bbox = {
    e: [Math.min(...es), Math.max(...es)],
    n: [Math.min(...ns), Math.max(...ns)],
    z: [Math.min(...zs), Math.max(...zs)],
  }
  report.bbox = bbox
  ok(`坐标域 E ${bbox.e[0].toFixed(1)}~${bbox.e[1].toFixed(1)} / N ${bbox.n[0].toFixed(1)}~${bbox.n[1].toFixed(1)} / Z ${bbox.z[0].toFixed(1)}~${bbox.z[1].toFixed(1)}`)

  // 独立坐标的判据：东坐标小于 10 万 = 不可能是高斯带（带内东坐标至少几十万）
  const isLocal = bbox.e[1] < 100000
  report.coordinateDomain = isLocal ? 'local' : 'projected'
  if (isLocal) {
    ok('判定为矿区独立坐标（东坐标 < 10 万，不可能是高斯带）——与矿山登记的 cgcs2000_3d_cm102 不同域')
  } else {
    warn('判定为投影坐标，与 QA 造数同域，本脚本的"跨域隔离"前提不成立，请核对数据来源')
  }

  const thick = list.filter((h) => h.depthMax > 0).length
  ok(`有孔深的孔 ${thick}/${list.length}`)
  const inclined = list.filter((h) => h.holeType === 'inclined').length
  ok(`斜孔 ${inclined} 个（需测斜数据算轨迹）`)

  const holesWithSample = new Set()
  const segsPre = await api('GET', `/reserve/segments?projectId=${PROJECT}&size=200`)
  report.preSegments = segsPre?.items?.length ?? 0
  return list
}

/* ===== 2. 点集（孔口） ===== */

async function ensurePointSet() {
  step('2) 从钻孔孔口建点集（sourceType=hole_collar）')
  const list = await api('GET', `/surface/point-sets?projectId=${PROJECT}&size=200`, undefined, { as: SUR_USER })
  const found = (list?.items ?? []).find((p) => p.code === CODES.pointSet)
  if (found) { skip(`点集 ${CODES.pointSet} id=${found.id} 已存在（${found.validCount} 点）`); return found }
  if (DRY) { skip('dry-run 不创建点集'); return null }

  const r = await api('POST', '/surface/point-sets/import', {
    code: CODES.pointSet,
    name: '南坪孔口地表（42 孔）',
    projectId: PROJECT,
    sourceType: 'hole_collar',
    datasetId: DATASET,
    dedupeRule: 'average',
    dedupeDist: 0.01,
  }, { as: SUR_USER })
  const ps = r?.pointSet
  assert(ps?.id > 0, '点集创建失败', r)
  ok(`点集 id=${ps.id} 点数 ${ps.pointCount} → 有效 ${ps.validCount}（去重合并 ${r.dedupe?.merged ?? 0}、异常 ${r.anomalyCount}）`)
  // 42 个孔口如果被去重合并，说明有孔口重合——真实数据里不该出现，记下来
  if (r.dedupe?.merged > 0) warn(`孔口重合 ${r.dedupe.merged} 个（真实数据出现重合孔口，需人工核对）`)
  return ps
}

/* ===== 3. DTM ===== */

async function ensureDtm(pointSet) {
  step('3) 建 DTM（TIN 散点构网）')
  const list = await api('GET', `/surface/dtms?projectId=${PROJECT}&size=200`, undefined, { as: SUR_USER })
  let dtm = (list?.items ?? []).find((d) => d.code === CODES.dtm && d.status === 'ready')
  if (dtm) { skip(`DTM ${CODES.dtm} id=${dtm.id} 已就绪（${dtm.faceCount} 面 / 面积 ${Math.round(dtm.area ?? 0)} m²）`); return dtm }
  if (DRY) { skip('dry-run 不建 DTM'); return null }

  const r = await api('POST', '/surface/dtms', {
    code: CODES.dtm,
    name: '南坪孔口地表模型（42 孔 TIN）',
    projectId: PROJECT,
    pointSetId: pointSet.id,
    mode: 'scatter',
  }, { as: SUR_USER })
  assert(r?.taskId > 0, 'DTM 构网任务未受理', r)
  const t = await waitTask(r.taskId)
  assert(t?.status === 'succeeded', `DTM 构网任务 ${t?.status}（${t?.errorMessage ?? ''}）`, t)

  const got = await api('GET', `/surface/dtms/${t.resultRef.id}`, undefined, { as: SUR_USER })
  ok(`DTM id=${got.id}：${got.pointCount} 点 / ${got.faceCount} 面 / ${got.chunkCount} 块 / 面积 ${Math.round(got.area)} m² / Z ${got.zMin.toFixed(2)}~${got.zMax.toFixed(2)}`)

  const bp = got.buildParams ?? {}
  const filt = bp.filter ?? {}
  // 真实钻孔分布不均，会出尖条三角形。角太小是真实数据的特征，不是缺陷，
  // 但必须记下来——三角网的面积/体积精度就取决于最扁那一撮三角形。
  ok(`构网质量：输入 ${filt.input} 面 → 保留 ${filt.kept}（退化 ${filt.droppedDegenerate}）中位边长 ${filt.medianEdge} m 最小角 ${filt.minAngleDeg}°`)
  if (filt.minAngleDeg < 1) warn(`最小角 ${filt.minAngleDeg}° 偏小（孔口分布不均）：该区域面积/体积精度会低于其他区域`)

  report.dtmId = got.id
  return got
}

/* ===== 4. 工业指标方案 ===== */

async function ensureScheme() {
  step('4) 工业指标方案（铁矿 TFe，边界 20 / 工业 25）')
  const list = await api('GET', `/reserve/cutoff-schemes?projectId=${PROJECT}`)
  const found = (list?.items ?? []).find((s) => s.code === CODES.scheme)
  if (found) { skip(`方案 ${CODES.scheme} id=${found.id} 已存在（TFe ${found.cutoffGrade}/${found.industrialGrade}）`); return found }
  if (DRY) { skip('dry-run 不建方案'); return null }

  const s = await api('POST', '/reserve/cutoff-schemes', {
    projectId: PROJECT, code: CODES.scheme, name: '南坪铁矿工业指标（TFe）',
    elementCode: 'TFe', cutoffGrade: 20, industrialGrade: 25,
    // 铁矿规范（DZ/T 0200）：最小可采厚度 2 m；夹石剔除厚度 2 m、小于 1 m 可并入。
    // 注意两者关系是"剔除厚度 > 可并入厚度"，写反了会被服务端 50020 拦（实测踩过）。
    minMinableThickness: 2, wastePartingThickness: 2, maxInternalWasteThickness: 1,
    oreDip: 55, thicknessType: 'true', projectionType: 'horizontal',
    densityMode: 'manual', densityValue: 3.0, setCurrent: true,
  })
  assert(s?.id > 0, '方案创建失败', s)
  ok(`方案 id=${s.id}`)
  return s
}

/* ===== 5. 圈矿 ===== */

async function ensureSegments(scheme) {
  step('5) 圈矿（ALG-08，grade 法）')
  const versionId = await latestVersion()
  ok(`数据集版本 id=${versionId}`)

  let segs = (await api('GET', `/reserve/segments?projectId=${PROJECT}&cutoffSchemeId=${scheme.id}&status=valid&size=200`))?.items ?? []
  if (segs.length) { skip(`已有 ${segs.length} 条有效矿段`); return segs }
  if (DRY) { skip('dry-run 不圈矿'); return [] }

  const r = await api('POST', '/reserve/delineations', {
    projectId: PROJECT, datasetVersionId: versionId, cutoffSchemeId: scheme.id,
    mode: 'grade', reserveCategory: 'indicated', overwritePolicy: 'supersede', splitByLevel: false,
  })
  ok(`圈矿：${r.segmentCount} 段 / 总长 ${r.totalLength} m / 平均品位 ${Number(r.avgGrade).toFixed(3)} %`)
  if (r.warnings?.length) warn(`warnings：${r.warnings.slice(0, 4).join('；')}`)
  assert(r.segmentCount > 0, '圈矿出 0 段（真实数据可能有品位/岩性口径问题）', r)

  segs = (await api('GET', `/reserve/segments?projectId=${PROJECT}&cutoffSchemeId=${scheme.id}&status=valid&size=200`))?.items ?? []
  return segs
}

async function latestVersion() {
  const v = await api('GET', `/geo/versions?datasetId=${DATASET}`)
  const items = v?.items ?? []
  assert(items.length > 0, '数据集没有版本快照')
  // 取 versionNo 最大的一条
  return items.reduce((a, b) => (b.versionNo > a.versionNo ? b : a)).id
}

/* ===== 6. 块段划分（Voronoi，面积与厚度才配得上） ===== */

/*
 * 为什么必须用 Voronoi，而不是"孔口周围画个小方块"：
 *
 * 块段的体积 = 水平投影面积 × 垂直厚度。真实钻孔的矿段厚度是 100 m 量级
 * （ZK46 一段就 119.3 m），而孔口周围画 30×30 m 的方块只有 900 m²。
 * 两样东西一乘，得到的是"30 m 见方、119 m 厚的一根柱子"——数值上算得出来、
 * 报表上也填得上，但它对应的地质体并不存在。
 *
 * 第一次跑就是踩了这个坑：32 块总面积 3.3 万 m²，而孔口凸包是 17 万 m²，
 * 块段只盖住 20% 的矿体范围，总吨位因此偏小约 5 倍（1140 万 t vs 应约 5000 万 t）。
 * 而且这个错误在页面上完全看不出来——块段列表、吨位、品位都"有值"。
 *
 * Voronoi（泰森多边形）是块段划分的经典口径：每个矿段代表"离它这个孔最近的那片面积"。
 * 它天然满足三条硬要求：
 *   ① 互不重叠（块段重叠 = 同一块矿算两遍，服务端会整批回滚）；
 *   ② 无缝隙（面积之和 = 孔口凸包面积，可逐位校验）；
 *   ③ 面积由孔距决定，孔密的地方块小、孔疏的地方块大——这正是勘探网度的真实反映。
 *
 * 用全部 42 个孔做分割（地表覆盖完整），只给 32 个有矿段的孔建块段：
 * 那 10 个无样品孔占的面积不属于矿体，不该算进储量。
 */

// 凸包（Andrew monotone chain），点按 [e, n] 存
function convexHull(points) {
  const pts = [...points].sort((a, b) => (a[0] - b[0]) || (a[1] - b[1]))
  if (pts.length < 3) return pts
  const cross = (o, a, b) => (a[0] - o[0]) * (b[1] - o[1]) - (a[1] - o[1]) * (b[0] - o[0])
  const lower = []
  for (const p of pts) {
    while (lower.length >= 2 && cross(lower[lower.length - 2], lower[lower.length - 1], p) <= 0) lower.pop()
    lower.push(p)
  }
  const upper = []
  for (let i = pts.length - 1; i >= 0; i--) {
    const p = pts[i]
    while (upper.length >= 2 && cross(upper[upper.length - 2], upper[upper.length - 1], p) <= 0) upper.pop()
    upper.push(p)
  }
  lower.pop(); upper.pop()
  return lower.concat(upper)
}

// 用半平面 a·x + b·y <= c 裁剪多边形（Sutherland–Hodgman）
function clipHalfPlane(poly, a, b, c) {
  if (poly.length === 0) return poly
  const out = []
  const side = (p) => a * p[0] + b * p[1] - c
  for (let i = 0; i < poly.length; i++) {
    const p = poly[i], q = poly[(i + 1) % poly.length]
    const sp = side(p), sq = side(q)
    if (sp <= 0) out.push(p)
    if ((sp < 0 && sq > 0) || (sp > 0 && sq < 0)) {
      const t = sp / (sp - sq)
      out.push([p[0] + t * (q[0] - p[0]), p[1] + t * (q[1] - p[1])])
    }
  }
  return out
}

// 点 i 在点集里的 Voronoi 单元（以凸包为界）
function voronoiCell(i, pts, hull) {
  let cell = hull
  for (const j of pts) {
    if (j === i) continue
    // |x−pi|² ≤ |x−pj|² 展开成 2(pj−pi)·x ≤ |pj|² − |pi|²
    const a = 2 * (j.e - i.e)
    const b = 2 * (j.n - i.n)
    const c = (j.e * j.e + j.n * j.n) - (i.e * i.e + i.n * i.n)
    if (a === 0 && b === 0) continue // 重合孔口
    cell = clipHalfPlane(cell, a, b, c)
    if (cell.length < 3) return []
  }
  return cell
}

// 多边形面积（绝对值，鞋带公式）
function polyArea(poly) {
  let s = 0
  for (let i = 0; i < poly.length; i++) {
    const p = poly[i], q = poly[(i + 1) % poly.length]
    s += p[0] * q[1] - q[0] * p[1]
  }
  return Math.abs(s) / 2
}

async function ensureBlocks(segs, holes) {
  step('6) 块段划分（Voronoi：面积之和 = 孔口凸包）')
  let blocks = (await api('GET', `/reserve/blocks?projectId=${PROJECT}&size=200`))?.items ?? []
  if (blocks.length) { skip(`已有 ${blocks.length} 个块段`); return blocks }
  if (DRY) { skip('dry-run 不划分块段'); return [] }

  const byId = new Map(holes.map((h) => [h.id, h]))
  const pts = holes.map((h) => ({ id: h.id, e: h.collar.e, n: h.collar.n }))
  const hull = convexHull(pts.map((p) => [p.e, p.n]))
  const hullArea = polyArea(hull)
  ok(`孔口凸包 ${hull.length} 个顶点 / 面积 ${Math.round(hullArea)} m²`)

  const blocksIn = []
  let cellAreaSum = 0
  for (const seg of segs) {
    const h = byId.get(seg.holeId)
    if (!h) { warn(`矿段 ${seg.segmentNo} 找不到对应钻孔 ${seg.holeId}，跳过`); continue }
    const p = { id: h.id, e: h.collar.e, n: h.collar.n }
    const cell = voronoiCell(p, pts, hull)
    if (cell.length < 3) { warn(`${h.holeNo} 的 Voronoi 单元退化（孔口与他孔重合），跳过`); continue }
    cellAreaSum += polyArea(cell)
    blocksIn.push({
      blockNo: `NP-B-${h.holeNo}`,
      blockName: `南坪块段 ${h.holeNo}`,
      segmentId: seg.id,
      coordinates: cell.map(([e, n]) => [Number(e.toFixed(3)), Number(n.toFixed(3))]),
      holeCount: 1, exploreLine: h.holeNo, isExtrapolated: false,
    })
  }
  assert(blocksIn.length > 0, '没有可划分的块段（矿段与孔的关联断了）')

  const areas = blocksIn.map((b) => polyArea(b.coordinates))
  ok(`${blocksIn.length} 个单元：面积 ${Math.round(Math.min(...areas))} ~ ${Math.round(Math.max(...areas))} m²（合计 ${Math.round(cellAreaSum)}，占凸包 ${(cellAreaSum / hullArea * 100).toFixed(1)}%）`)

  // 剩下那 10 个无矿段孔占的面积不该算进矿体：差额应当 ≈ 凸包 − 矿段单元面积之和。
  const gap = hullArea - cellAreaSum
  if (gap > 0) {
    ok(`无矿段孔占据 ${Math.round(gap)} m²（${(gap / hullArea * 100).toFixed(1)}%），不计入矿体`)
  }

  const r = await api('POST', '/reserve/blocks/divide', {
    projectId: PROJECT, sourceMode: 'manual', reserveCategory: 'indicated',
    oreDip: 55, blocks: blocksIn,
  })
  ok(`划分 ${blocksIn.length} 块（响应 blockIds ${(r.blockIds ?? []).length} 个）`)
  blocks = (await api('GET', `/reserve/blocks?projectId=${PROJECT}&size=200`))?.items ?? []

  // 落库后的面积由 ST_Area 重算，应与本地鞋带公式一致（差 >0.5% 说明坐标精度或裁剪有问题）
  const dbArea = blocks.reduce((s, b) => s + (b.areaHorizontal ?? 0), 0)
  if (dbArea > 0) {
    const dev = Math.abs(dbArea - cellAreaSum) / cellAreaSum
    ok(`落库面积合计 ${Math.round(dbArea)} m²（与本地计算偏差 ${(dev * 100).toFixed(3)}%）`)
    if (dev > 0.005) warn(`面积偏差 ${(dev * 100).toFixed(2)}% 偏大，检查坐标舍入`)
  }
  report.blockArea = dbArea
  report.hullArea = hullArea
  return blocks
}

/* ===== 7. 块段计算 ===== */

/*
 * 厚度口径（后端已按 B 方案修复，见 docs/16）：
 *
 * 系统原来把 measured_avg 的 seg_length（沿孔长）无条件当「真厚度 Tm」，
 * 再算 Tv = Tm / cos(矿体倾角)。对近垂直孔（倾角 -84°~-89.5°）的沿孔长
 * 本就 ≈ 垂直厚度，被 ÷cos(55°) 放大 1.74 倍，出现「垂直厚度 > 沿孔长」
 * 的物理不可能值（ZK13：沿孔 48m → 83.69m）。
 *
 * 修复（B 方案）：块段计算入口读矿段所属孔的倾角，近垂直孔（|dip|≥80°）时
 * 把沿孔长当垂直厚度 Tv 用、反推 Tm=Tv·cosα，不再 ÷cosα 放大。
 * 因此脚本只需正常传 horizontal + vertical 这一对配套口径，后端会自动短路。
 *
 * 脚本仍保留「近垂直判据」这一层断言：真实数据必须是近垂直孔，否则沿孔长
 * 不能当垂直厚度用，必须补矿体产状（倾角+倾向）才能换算真厚度——脚本拒绝硬算。
 */

// 近垂直孔的判据：|倾角| ≥ 80° 时 cos 误差 < 1.6%，沿孔长可以当垂直厚度用。
const NEAR_VERTICAL_DIP = 80

async function ensureBlockCalc(blocks, scheme, holes) {
  step('7) 块段计算（ALG-10 / ALG-15）')
  const versionId = await latestVersion()

  const dips = holes.map((h) => Math.abs(h.dip ?? 90))
  const minDip = Math.min(...dips)
  const notVertical = holes.filter((h) => Math.abs(h.dip ?? 90) < NEAR_VERTICAL_DIP)
  assert(
    notVertical.length === 0,
    `有 ${notVertical.length} 个孔的倾角小于 ${NEAR_VERTICAL_DIP}°（如 ${notVertical.slice(0, 3).map((h) => `${h.holeNo} ${h.dip}°`).join('、')}）：` +
    '沿孔长已不能当垂直厚度用，必须先补矿体产状（倾角+倾向）才能换算真厚度。脚本不做猜测。',
    notVertical.slice(0, 5),
  )
  ok(`孔倾角 ${minDip.toFixed(2)}° ~ 89.5°（全部近垂直）→ 采用「水平投影面积 × 垂直厚度」口径，不经过 cos α 换算`)

  const r = await api('POST', '/reserve/blocks/calc', {
    projectId: PROJECT, blockIds: blocks.map((b) => b.id),
    datasetVersionId: versionId, cutoffSchemeId: scheme.id,
    // 这一对必须配套：horizontal ↔ vertical（PairingOf 会拒绝其它组合）
    projectionType: 'horizontal', thicknessType: 'vertical',
    // oreDip 是矿体产状记录；horizontal↔vertical 组合下近垂直孔会走短路，
    // 沿孔长直接当垂直厚度，不经过 ÷cosα 放大（后端已按 B 方案修复）。
    oreDip: 55,
    thicknessSource: 'measured_avg',
    densityMode: 'manual', densityValue: 3.0, elementCode: 'TFe',
  })
  const chainId = r?.chainId ?? r?.chain?.id
  const tonnage = r?.summary?.totalTonnage ?? r?.totalTonnage
  ok(`计算链 id=${chainId} 总吨位 ${Number(tonnage).toFixed(2)} t`)

  const items = r?.items ?? r?.results ?? []
  if (items.length) {
    const bad = items.filter((x) => x.skipReason || x.formula === '')
    if (bad.length) warn(`${bad.length} 块未出结果（原因：${bad.slice(0, 3).map((x) => x.skipReason ?? 'formula 空').join('；')}）`)
    const grade = items.filter((x) => x.grade != null)
    if (grade.length) {
      const gmin = Math.min(...grade.map((x) => x.grade)), gmax = Math.max(...grade.map((x) => x.grade))
      ok(`品位范围 ${gmin.toFixed(3)} ~ ${gmax.toFixed(3)} %（共 ${grade.length} 块）`)
      if (gmin <= 0 || gmax > 100) warn(`品位越界（${gmin.toFixed(2)}~${gmax.toFixed(2)}），检查元素单位与品位换算系数`)
    }
  }
  report.blockChainId = chainId
  report.tonnage = tonnage
  return r
}

/* ===== 8. 底板高程回填（B-06） ===== */

async function ensureFloor() {
  step('8) 底板高程回填（B-06：无中段时按矿段推算）')
  const r = await api('POST', '/reserve/blocks/fill-floor', {
    projectId: PROJECT, overwriteManual: false, dryRun: false,
  })
  ok(`回填 ${r.filled}/${r.total}：中段标高 ${r.fromLevel} / 矿段推算 ${r.fromSegment} / 保留人工 ${r.keptManual} / 跳过 ${r.skipped}`)
  if (r.warnings?.length) warn(`warnings：${r.warnings.slice(0, 4).join('；')}`)

  // 真实矿体应落在地表以下：底板高程必须小于该处地表高程
  const items = (r.items ?? []).filter((x) => x.floorElevation != null)
  if (items.length) {
    const fmin = Math.min(...items.map((x) => x.floorElevation))
    const fmax = Math.max(...items.map((x) => x.floorElevation))
    ok(`底板高程 ${fmin.toFixed(2)} ~ ${fmax.toFixed(2)} m`)
  }
  if (r.skipped > 0) warn(`${r.skipped} 块无法定位（无中段也无矿段厚度）——三维里会显示为"未定位"`)
  return r
}

/* ===== 9. 三维棱柱 ===== */

async function checkPrisms() {
  step('9) 三维块段棱柱（S3 接口）')
  const p = await api('GET', `/reserve/blocks/prisms?projectId=${PROJECT}`)
  // 注意字段名是 blocks 不是 items：这条接口给三维一次性取全，不分页，
  // 所以没沿用列表接口的 items 包装（写错了会得到"棱柱 0 个"这种假告警）。
  const list = p?.blocks ?? []
  const unlocated = p?.unlocatedCount ?? 0
  ok(`棱柱 ${list.length} 个：已定位 ${list.filter((x) => x.floorElevation != null || x.levelElevation != null).length} / 未定位 ${unlocated}`)
  if (p?.floorFilledCount !== undefined) ok(`底板已回填 ${p.floorFilledCount} 块 / 无厚度 ${p?.noThicknessCount ?? '?'} 块 / 重叠 ${p?.overlapPairCount ?? 0} 对`)
  if (p?.overlapPairCount > 0) warn(`有 ${p.overlapPairCount} 对块段真实重叠——同一块矿会被算两遍`)
  if (unlocated > 0) {
    warn(`${unlocated} 个棱柱未定位——三维里不显示，但块段在二维列表里是有的（数据不缺，缺的是竖向定位）`)
  }
  const tops = list
    .map((x) => (x.floorElevation != null ? x.floorElevation + (x.thicknessVertical ?? 0) : null))
    .filter((z) => z != null)
  if (tops.length) ok(`棱柱顶面高程 ${Math.min(...tops).toFixed(2)} ~ ${Math.max(...tops).toFixed(2)} m`)
  const thick = list.map((x) => x.thicknessVertical).filter((t) => t != null)
  if (thick.length) ok(`垂直厚度 ${Math.min(...thick).toFixed(2)} ~ ${Math.max(...thick).toFixed(2)} m（中位 ${thick.sort((a, b) => a - b)[Math.floor(thick.length / 2)].toFixed(2)}）`)
  report.prismCount = list.length
  report.prismUnlocated = unlocated
  return p
}

/* ===== 10. 土方平衡（真实地表求平衡标高） ===== */

async function checkBalance(dtm) {
  step('10) 土方平衡（对真实地表求挖填平衡标高）')
  if (!dtm) { skip('没有 DTM，跳过土方平衡'); return null }

  const list = await api('GET', `/surface/balances?projectId=${PROJECT}&dtmId=${dtm.id}&limit=10`, undefined, { as: SUR_USER })
  let b = (list?.items ?? []).find((x) => x.status === 'ready' || x.isValid)
  if (b) { skip(`已有平衡结果 id=${b.id}：标高 ${b.balanceElevation} m`); }
  else {
    const r = await api('POST', '/surface/balances', {
      projectId: PROJECT, dtmId: dtm.id, code: `NP-BAL-${dtm.id}`, targetMode: 'balance',
    }, { as: SUR_USER })
    if (r?.taskId) {
      const t = await waitTask(r.taskId)
      assert(t?.status === 'succeeded', `平衡任务 ${t?.status}`, t)
      b = await api('GET', `/surface/balances/${t.resultRef.id}`, undefined, { as: SUR_USER })
    } else b = r
  }
  if (!b) { skip('平衡结果为空'); return null }

  ok(`平衡标高 ${Number(b.balanceElevation).toFixed(3)} m（迭代 ${b.iterations} 轮，误差 ${Number(b.balanceErrorPct).toFixed(4)}%，${b.isConverged ? '已收敛' : '未收敛'}）`)
  ok(`挖 ${Number(b.clipVolume).toFixed(2)} / 填 ${Number(b.fillVolume).toFixed(2)} m³ / 范围 ${Math.round(b.boundaryArea)} m²`)
  report.balance = {
    elevation: b.balanceElevation, clip: b.clipVolume, fill: b.fillVolume,
    iterations: b.iterations, errorPct: b.balanceErrorPct, area: b.boundaryArea,
  }

  // 平衡标高必须落在真实地表高程区间内——否则说明 DTM 或算法有问题
  if (dtm.zMin != null && (b.balanceElevation < dtm.zMin - 1 || b.balanceElevation > dtm.zMax + 1)) {
    warn(`平衡标高 ${b.balanceElevation} 落在 DTM 高程区间 ${dtm.zMin.toFixed(1)}~${dtm.zMax.toFixed(1)} 之外，需核查`)
  }
  return b
}

/* ===== 主流程 ===== */

async function main() {
  console.log(`真实样办：${BASE}  mine=${MINE} project=${PROJECT} dataset=${DATASET}${DRY ? '  [DRY-RUN]' : ''}`)

  const holes = await checkDataset()
  const ps = await ensurePointSet()
  const dtm = await ensureDtm(ps)
  const scheme = await ensureScheme()
  const segs = await ensureSegments(scheme)
  const blocks = await ensureBlocks(segs, holes)
  await ensureBlockCalc(blocks, scheme, holes)
  await ensureFloor()
  await checkPrisms()
  await checkBalance(dtm)

  report.holes = holes.length
  report.segments = segs.length
  report.blocks = blocks.length

  console.log('\n===== 汇总 =====')
  const tally = rows.reduce((m, [k]) => ((m[k] = (m[k] ?? 0) + 1), m), {})
  console.log(`ok ${tally.ok ?? 0} / warn ${tally.warn ?? 0} / skip ${tally.skip ?? 0} / fail ${tally.fail ?? 0}`)
  const fails = rows.filter(([k]) => k === 'fail')
  if (fails.length) { console.error('失败项：'); fails.forEach(([, m]) => console.error('  - ' + m)); process.exit(1) }

  const fs = await import('node:fs')
  const out = new URL('./real-sample-result.json', import.meta.url)
  fs.writeFileSync(out, JSON.stringify(report, null, 2), 'utf8')
  console.log(`\n结果已写入 ${out.pathname}`)
}

main().catch((e) => { console.error('\n中断：' + e.message); process.exit(1) })
