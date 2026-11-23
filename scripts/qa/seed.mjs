#!/usr/bin/env node
/**
 * webMine 业务测试数据播种（QA Seed）
 * ----------------------------------------------------------------------------
 * 目标：为「M0~M3 全面业务测试」准备一套可点击、可对账的数据，覆盖
 *   数据集 → 钻孔/样品/品位 → 数据集版本 → 工业指标方案 → 圈矿 → 块段划分 →
 *   块段计算（计算链）→ 断面系列 → 断面轮廓 → 断面法计算 → 两法对比 →
 *   储量成果（草稿/已提交/已审批/已发布）
 *
 * 为什么走 HTTP 而不是直接写库：
 *   直接 INSERT 能造出「表里有行」的假数据，但绕过 manifest 哈希、计算链快照、
 *   审计留痕、金额舍入口径——这些恰恰是最容易出错、最该被测的地方。走接口造数
 *   相当于先跑一遍主干回归：造不出来，说明主干已经断了。
 *
 * 幂等策略：
 *   数据集按 code 复用、钻孔按孔号跳过、方案/系列/成果按 code 复用；
 *   重跑不会把数据翻倍，但会新增计算链（每次计算都是一次真实计算，符合预期）。
 *
 * 用法：
 *   node scripts/qa/seed.mjs                     # 默认 http://127.0.0.1:8080
 *   node scripts/qa/seed.mjs --base http://x:8080 --mine 2 --project 1
 *   node scripts/qa/seed.mjs --dry-run           # 只打印将要执行的动作
 *
 * 前置：
 *   1) 服务已启动且 /health 的 schemaVersion == requiredSchemaVersion
 *   2) 已执行 scripts/qa/01_accounts.sql（提供 qa_geo / qa_chief 等账号）
 */

const argv = process.argv.slice(2)
const argOf = (name, dflt) => {
  const i = argv.indexOf(`--${name}`)
  return i >= 0 && argv[i + 1] ? argv[i + 1] : dflt
}
const BASE = argOf('base', process.env.WEBMINE_BASE || 'http://127.0.0.1:8080')
const MINE = Number(argOf('mine', 2))
const PROJECT = Number(argOf('project', 1))
const PASSWORD = argOf('password', 'Admin@123456')
const DRY = argv.includes('--dry-run')

/* ===== 常量：与设计/DDL 对齐的口径 ===== */
const TAG = 'QA'
const DATASET_CODE = 'QA-AU-2026'
const ELEMENT = 'Au'
const GRADE_UNIT = 'g/t'
const ORE_DIP = 45            // 设计算例倾角，别改成 90（block 配对与断面换算都用它）
const DENSITY = 2.7           // t/m³，必须落在 (1,5)
const CUTOFF = 1.0            // 边界品位 g/t
const INDUSTRIAL = 1.5        // 工业品位 g/t，必须 ≥ 边界品位
const MIN_THICK = 2.0         // 最小可采厚度 m
const MAX_WASTE = 2.0         // 最大夹石厚度 m
const PARTING = 4.0           // 夹石剔除厚度 m，必须 ≥ 最大夹石厚度

/* ===== 终端小工具 ===== */
const C = { dim: '\x1b[2m', red: '\x1b[31m', green: '\x1b[32m', yellow: '\x1b[33m', cyan: '\x1b[36m', reset: '\x1b[0m' }
const step = (s) => console.log(`\n${C.cyan}▶ ${s}${C.reset}`)
const ok = (s) => console.log(`  ${C.green}✓${C.reset} ${s}`)
const skip = (s) => console.log(`  ${C.dim}· ${s}（已存在，复用）${C.reset}`)
const warn = (s) => console.log(`  ${C.yellow}!${C.reset} ${s}`)

/* ===== HTTP ===== */
const tokens = new Map()

async function api(method, path, body, opts = {}) {
  const user = opts.as || 'qa_geo'
  const headers = { 'Content-Type': 'application/json', 'X-Mine-Id': String(opts.mine ?? MINE) }
  if (!opts.noAuth) headers.Authorization = `Bearer ${await tokenOf(user)}`
  const res = await fetch(`${BASE}/api/v1${path}`, {
    method, headers, body: body === undefined ? undefined : JSON.stringify(body),
  })
  const text = await res.text()
  let json = null
  try { json = text ? JSON.parse(text) : null } catch { json = { raw: text } }
  if (!res.ok) {
    const e = json?.error ?? {}
    const err = new Error(`${method} ${path} → ${res.status} ${e.code ?? ''} ${e.message ?? text.slice(0, 200)}`)
    err.status = res.status
    err.code = e.code
    err.detail = e.detail
    throw err
  }
  return json?.data
}

async function tokenOf(user) {
  if (tokens.has(user)) return tokens.get(user)
  const d = await api('POST', '/auth/login', { username: user, password: PASSWORD }, { noAuth: true })
  tokens.set(user, d.tokens.accessToken)
  return tokens.get(user)
}

/* ===== 造数：地形与矿体几何 =====
 * 12 个直孔排成 4×3 网格，孔距 100 m；样品 2 m 一个，矿体埋深 60~130 m。
 * 为什么要留夹石：ALG-08 的难点就在「夹石剔除 + 尾端夹石按品位回退」，
 * 全是很厚的富矿样品是测不出问题的。
 */
const HOLES = []
for (let i = 0; i < 12; i++) {
  HOLES.push({
    holeNo: `QA-ZK${String(i + 1).padStart(2, '0')}`,
    collarE: 500000 + (i % 4) * 100,
    collarN: 3200000 + Math.floor(i / 4) * 100,
    collarZ: 1200 - Math.floor(i / 4) * 5,
    depthMax: 250,
  })
}

/** 样品序列：40~150 m，2 m 一个；矿段 [60,90] 与 [110,130]，中间夹石 2 m；
 *  第 3 个孔（下标 2）故意放 6 m 厚夹石（> 最大夹石厚度 2 m），用于验证「劈成两段」。 */
function samplesOf(hole, idx) {
  const out = []
  const oreRuns = [[60, 90], [110, 130]]
  const bigParting = idx === 2
  let n = 0
  for (let d = 40; d < 150; d += 2) {
    const inOre = oreRuns.some(([a, b]) => d >= a && d < b)
    let isWaste = !inOre
    // 矿体内部夹石：普通孔 2 m，第 3 孔 6 m
    if (inOre && d >= 74 && d < (bigParting ? 80 : 76)) isWaste = true
    // 尾端 1 m 夹石（等于允许值），专门压 ALG-08 的尾端回退分支
    if (idx === 5 && d === 130) isWaste = true
    const grade = isWaste ? 0.25 : Number((2.0 + (idx % 5) * 0.3 + ((d % 6) === 0 ? 0.4 : 0)).toFixed(2))
    n++
    out.push({
      sampleNo: `${hole.holeNo}-S${String(n).padStart(3, '0')}`,
      depthFrom: d, depthTo: d + 2,
      lithCode: isWaste ? 'WASTE' : 'ORE',
      assayNo: `AS${hole.holeNo.slice(-2)}-${String(n).padStart(3, '0')}`,
      grades: [{ elementCode: ELEMENT, value: grade, unit: GRADE_UNIT }],
    })
  }
  return out
}

/* ===== 主流程 ===== */
const result = {
  base: BASE, mine: MINE, project: PROJECT, generatedAt: new Date().toISOString(),
  accounts: ['qa_geo', 'qa_chief', 'qa_sur', 'qa_mgr', 'qa_imp'], password: PASSWORD,
  ids: {},
}

async function main() {
  if (DRY) warn('dry-run：只打印计划，不写数据')

  // 0. 健康检查：版本不一致时所有接口都会 500，先挡住
  step('0/10 服务健康检查')
  // /health 挂在根路径上，不在 /api/v1 下（设计里它是探针，不给前端用）
  const healthRes = await fetch(`${BASE}/health`)
  const health = await healthRes.json()
  if (health.schemaVersion !== health.requiredSchemaVersion) {
    throw new Error(`数据库版本 ${health.schemaVersion} ≠ 代码要求 ${health.requiredSchemaVersion}，先跑 migrate up`)
  }
  ok(`schema=${health.schemaVersion} db=${health.db} env=${health.env}`)

  // 1. 数据集
  step('1/10 数据集（datasetType=drillhole）')
  let dataset = (await api('GET', '/geo/datasets'))?.items?.find((d) => d.code === DATASET_CODE)
  if (dataset) skip(`dataset ${DATASET_CODE} id=${dataset.id}`)
  else if (DRY) warn(`将新建数据集 ${DATASET_CODE}`)
  else {
    dataset = await api('POST', '/geo/datasets', {
      code: DATASET_CODE, name: 'QA 金矿钻孔库', datasetType: 'drillhole',
      elementCodes: [ELEMENT], primaryElement: ELEMENT, projectId: PROJECT,
      remark: '业务测试数据，由 scripts/qa/seed.mjs 生成',
    })
    ok(`dataset id=${dataset.id}`)
  }
  result.ids.datasetId = dataset?.id ?? 0

  // 2. 钻孔 + 样品 + 品位
  step('2/10 钻孔与样品（12 孔 × 55 样）')
  const existingHoles = dataset ? (await api('GET', `/geo/holes?datasetId=${dataset.id}&size=200`))?.items ?? [] : []
  const holeIds = []
  for (let i = 0; i < HOLES.length; i++) {
    const h = HOLES[i]
    const found = existingHoles.find((x) => x.holeNo === h.holeNo)
    if (found) { holeIds.push(found.id); continue }
    if (DRY) { warn(`将新建 ${h.holeNo}`); continue }
    const samples = samplesOf(h, i)
    const r = await api('POST', '/geo/holes', {
      datasetId: dataset.id, holeNo: h.holeNo, holeType: 'vertical',
      collarE: h.collarE, collarN: h.collarN, collarZ: h.collarZ,
      depthMax: h.depthMax, azimuth: 0, dip: -90, trajectoryMethod: 'linear',
      drilledAt: '2026-03-01', finalLithCode: 'WASTE',
      surveys: [
        { depth: 0, azimuth: 0, dip: -90 },
        { depth: h.depthMax / 2, azimuth: 0, dip: -90 },
        { depth: h.depthMax, azimuth: 0, dip: -90 },
      ],
      samples,
    })
    holeIds.push(r.holeId)
  }
  ok(`钻孔 ${holeIds.length} 个：${HOLES[0].holeNo} ~ ${HOLES[HOLES.length - 1].holeNo}`)
  result.ids.holeIds = holeIds

  // 3. 数据集版本（圈矿/计算的输入快照）
  step('3/10 数据集版本')
  let versionId = 0
  const versions = (await api('GET', `/geo/versions?datasetId=${dataset.id}`))?.items ?? []
  if (versions.length) {
    versionId = versions[versions.length - 1].id
    skip(`version id=${versionId} v${versions[versions.length - 1].versionNo}`)
  } else if (!DRY) {
    const v = await api('POST', '/geo/versions', { datasetId: dataset.id, note: 'QA 造数：初始快照' })
    versionId = v.id
    ok(`version id=${versionId}`)
  }
  result.ids.datasetVersionId = versionId

  // 4. 工业指标方案
  step('4/10 工业指标方案')
  const schemeCode = `${TAG}-CS-AU`
  let scheme = (await api('GET', `/reserve/cutoff-schemes?projectId=${PROJECT}`))?.items?.find((x) => x.code === schemeCode)
  if (scheme) skip(`scheme ${schemeCode} id=${scheme.id}`)
  else if (!DRY) {
    scheme = await api('POST', '/reserve/cutoff-schemes', {
      projectId: PROJECT, code: schemeCode, name: 'QA 金矿工业指标',
      elementCode: ELEMENT,
      cutoffGrade: CUTOFF, industrialGrade: INDUSTRIAL,
      minMinableThickness: MIN_THICK,
      wastePartingThickness: PARTING, maxInternalWasteThickness: MAX_WASTE,
      oreDip: ORE_DIP, thicknessType: 'true', projectionType: 'horizontal',
      densityMode: 'manual', densityValue: DENSITY, setCurrent: true,
    })
    ok(`scheme id=${scheme.id}`)
  }
  result.ids.cutoffSchemeId = scheme?.id ?? 0

  // 5. 圈矿（ALG-08）
  step('5/10 圈矿（grade 法）')
  let segments = (await api('GET', `/reserve/segments?projectId=${PROJECT}&cutoffSchemeId=${scheme.id}&status=valid&size=200`))?.items ?? []
  if (segments.length) skip(`${segments.length} 条有效矿段`)
  else if (!DRY) {
    const r = await api('POST', '/reserve/delineations', {
      projectId: PROJECT, datasetVersionId: versionId, cutoffSchemeId: scheme.id,
      mode: 'grade', reserveCategory: 'indicated',
      overwritePolicy: 'supersede', splitByLevel: false,
    })
    // 圈矿响应只回统计量（segmentCount/avgGrade/warnings），矿段明细要另查一次
    ok(`圈矿完成：${r.segmentCount} 段，总长 ${r.totalLength} m，平均品位 ${Number(r.avgGrade).toFixed(3)} g/t`)
    if (r.warnings?.length) warn(`warnings: ${r.warnings.join('；')}`)
    segments = (await api('GET', `/reserve/segments?projectId=${PROJECT}&cutoffSchemeId=${scheme.id}&status=valid&size=200`))?.items ?? []
  }
  result.ids.segmentIds = segments.map((s) => s.id)

  // 6. 块段划分（手工，每块挂一个矿段取厚度）
  step('6/10 块段划分')
  let blocks = (await api('GET', `/reserve/blocks?projectId=${PROJECT}&size=200`))?.items ?? []
  if (blocks.length) skip(`${blocks.length} 个块段`)
  else if (!DRY) {
    const pick = []
    for (let h = 0; h < 4; h++) {
      const seg = segments.find((s) => s.holeId === holeIds[h] || s.holeNo === HOLES[h].holeNo)
      if (seg) pick.push({ h, seg })
    }
    if (!pick.length) throw new Error('没有可关联的矿段，圈矿可能失败')
    const blocksIn = pick.map(({ h, seg }, k) => {
      const { collarE: e, collarN: n } = HOLES[h]
      return {
        blockNo: `${TAG}-B${k + 1}`,
        blockName: `QA 块段 ${k + 1}`,
        segmentId: seg.id,
        coordinates: [[e - 45, n - 45], [e + 45, n - 45], [e + 45, n + 45], [e - 45, n + 45]],
        holeCount: 1, exploreLine: 'E0', isExtrapolated: false,
      }
    })
    const r = await api('POST', '/reserve/blocks/divide', {
      projectId: PROJECT, sourceMode: 'manual', reserveCategory: 'indicated',
      oreDip: ORE_DIP, blocks: blocksIn,
    })
    blocks = (await api('GET', `/reserve/blocks?projectId=${PROJECT}&size=200`))?.items ?? []
    ok(`划分 ${blocksIn.length} 块（响应 blockIds=${(r.blockIds ?? []).join(',')}）`)
  }
  result.ids.blockIds = blocks.map((b) => b.id)

  // 7. 块段计算 → 计算链
  step('7/10 块段计算（ALG-10 / ALG-15）')
  let blockChainId = (await api('GET', `/reserve/calc-chains?projectId=${PROJECT}&limit=50`))?.items?.find((c) => c.calcType === 'block')?.id ?? 0
  if (blockChainId) skip(`blockChainId=${blockChainId}`)
  else if (!DRY) {
    const r = await api('POST', '/reserve/blocks/calc', {
      projectId: PROJECT, blockIds: blocks.map((b) => b.id),
      datasetVersionId: versionId, cutoffSchemeId: scheme.id,
      thicknessType: 'true', projectionType: 'horizontal', oreDip: ORE_DIP,
      thicknessSource: 'measured_avg',
      densityMode: 'manual', densityValue: DENSITY, elementCode: ELEMENT,
    })
    blockChainId = r.chainId ?? r.chain?.id
    ok(`chainId=${blockChainId} 吨位=${r.summary?.totalTonnage ?? r.totalTonnage ?? '?'}`)
  }
  result.ids.blockChainId = blockChainId

  // 8. 断面系列 + 轮廓（断面法，ALG-12/13）
  step('8/10 断面系列与轮廓')
  let series = (await api('GET', `/reserve/section-series?projectId=${PROJECT}`))?.items?.find((s) => s.name === 'QA 0线系列')
  if (series) skip(`series id=${series.id}`)
  else if (!DRY) {
    const r = await api('POST', '/reserve/section-series', {
      projectId: PROJECT, name: 'QA 0线系列', directionMode: 'azimuth',
      azimuth: 90, spacing: 50, startStation: 0, endStation: 200,
      cutThickness: 3, datasetVersionId: versionId,
    })
    series = r.series
    ok(`series id=${series.id}，切出 ${r.sections?.length ?? 0} 条断面`)
  }
  result.ids.sectionSeriesId = series?.id ?? 0

  let sections = (await api('GET', `/reserve/section-series/${series.id}/sections`))?.items ?? []
  if (sections.length) ok(`断面 ${sections.length} 条，其中 ${sections.filter((s) => s.polygonCount > 0).length} 条已画轮廓`)
  if (!DRY) {
    // 前 3 条断面画「矿体 + 夹石」，其余留空当尖灭
    for (let i = 0; i < Math.min(3, sections.length); i++) {
      const sec = sections[i]
      if (sec.polygonCount > 0) continue
      await api('PUT', `/reserve/sections/${sec.id}/polygons`, {
        version: sec.version ?? 1,
        polygons: [
          { polygonNo: 'P1', kind: 'ore', coordinates: [[0, 500], [80, 500], [80, 560], [0, 540]] },
          { polygonNo: 'P2', kind: 'waste', coordinates: [[20, 515], [40, 515], [40, 535], [20, 535]] },
        ],
      })
    }
    sections = (await api('GET', `/reserve/section-series/${series.id}/sections`))?.items ?? []
    ok(`轮廓已写入：${sections.filter((s) => s.polygonCount > 0).length} 条`)
  }

  // 9. 断面法计算 → 断面链
  step('9/10 断面法计算（ALG-12 五分支）')
  let sectionCalcId = 0
  let sectionChainId = (await api('GET', `/reserve/calc-chains?projectId=${PROJECT}&limit=50`))?.items?.find((c) => c.calcType === 'section')?.id ?? 0
  if (sectionChainId) skip(`sectionChainId=${sectionChainId}`)
  else if (!DRY) {
    const r = await api('POST', '/reserve/section-calcs', {
      seriesId: series.id, datasetVersionId: versionId, cutoffSchemeId: scheme.id,
      formulaPolicy: 'auto', gradePolicy: 'block_avg',
      densityMode: 'manual', densityValue: DENSITY, elementCode: ELEMENT,
    })
    sectionCalcId = r.summary?.calcId ?? r.calcId
    sectionChainId = r.summary?.chainId ?? r.chainId ?? r.chain?.id
    ok(`sectionCalcId=${sectionCalcId} chainId=${sectionChainId} 吨位=${r.summary?.totalTonnage ?? '?'}`)
  }
  // 复用链时 calcId 也要捞回来：两法对比要的是 sectionCalcId，不是 chainId
  if (!sectionCalcId && sectionChainId) {
    const calcs = (await api('GET', `/reserve/section-calcs?seriesId=${series.id}&limit=50`))?.items ?? []
    const hit = calcs.find((c) => (c.chainId ?? c.chain_id) === sectionChainId)
    if (hit) sectionCalcId = hit.id
  }
  result.ids.sectionCalcId = sectionCalcId
  result.ids.sectionChainId = sectionChainId

  // 9.5 两法对比（ALG-14 四同校验 + 差异率）
  //   故意让两法差异很大：块段法按真厚度×真面积，断面法只画了 3 条断面。
  //   差异率 > 5% 时接口强制要求 diffNote ≥ 20 字，正好用来验证这条护栏。
  step('9.5/10 两法对比')
  let compareId = 0
  if (sectionCalcId && blockChainId) {    try {
      const r = await api('POST', '/reserve/compares', {
        projectId: PROJECT, blockChainId, sectionCalcId,
        diffNote: 'QA 造数：块段法按真厚度×真面积统计全部 4 个块段，断面法只在 3 条断面上画了轮廓，末端按尖灭处理，故断面法偏小；差异属口径范围差异，不是计算错误。',
      })
      compareId = r.compareId ?? r.id ?? 0
      const rate = r.tonnageDiffRate ?? r.diffRate
      ok(`compareId=${compareId} 吨位差异率=${typeof rate === 'number' ? (rate * 100).toFixed(2) + '%' : rate}`)
    } catch (e) {
      warn(`两法对比未建立：${e.message}`)
    }
  }
  result.ids.compareId = compareId

  // 10. 储量成果：草稿 → 提交 → 审批 → 发布，再各留一条中间态
  step('10/10 储量成果（SF-18）')
  const year = new Date().getFullYear()
  const mk = async (code, name, method, chainB, chainS) => {
    const existing = (await api('GET', `/reserve/versions?projectId=${PROJECT}&size=100`))?.items?.find((v) => v.code === code)
    if (existing) { skip(`version ${code} id=${existing.id} status=${existing.status}`); return existing }
    if (DRY) return null
    const v = await api('POST', '/reserve/versions', {
      projectId: PROJECT, code, name, calcMethod: method,
      blockChainId: chainB || 0, sectionChainId: chainS || 0,
    })
    ok(`version ${code} id=${v.id} status=${v.status}`)
    return v
  }

  // 10.1 两法成果：走完整生命周期到「已发布」
  const vBoth = await mk(`RV-QA-BOTH`, `${year} 年度储量（两法）`, 'both', blockChainId, sectionChainId)
  if (vBoth && !DRY) {
    const cur = await api('GET', `/reserve/versions/${vBoth.id}`)
    if (cur.status === 'draft') {
      await api('POST', `/reserve/versions/${vBoth.id}/actions/submit`, { version: 0, comment: 'QA：汇总完成，提交审批' }, { as: 'qa_geo' })
      ok('提交审批（qa_geo）')
    }
    if ((await api('GET', `/reserve/versions/${vBoth.id}`)).status === 'submitted') {
      await api('POST', `/reserve/versions/${vBoth.id}/actions/approve`, { version: 0, approve: true, comment: 'QA：数据核对无误' }, { as: 'qa_chief' })
      ok('审批通过（qa_chief）')
    }
    if ((await api('GET', `/reserve/versions/${vBoth.id}`)).status === 'approved') {
      await api('POST', `/reserve/versions/${vBoth.id}/actions/publish`, { version: 0 }, { as: 'qa_chief' })
      ok('发布只读（qa_chief）')
    }
  }

  // 10.2 块段法成果：停在「已提交」，用于测审批权限与驳回
  const vBlock = await mk('RV-QA-BLOCK', `${year} 年度储量（块段法）`, 'block', blockChainId, 0)
  if (vBlock && !DRY && (await api('GET', `/reserve/versions/${vBlock.id}`)).status === 'draft') {
    await api('POST', `/reserve/versions/${vBlock.id}/actions/submit`, { version: 0, comment: 'QA：块段法口径提交' }, { as: 'qa_geo' })
    ok('块段法成果置为「已提交」（用于测驳回/审批权限）')
  }

  // 10.3 纯草稿：用于测「未审批导出带水印」
  await mk('RV-QA-DRAFT', `${year} 年度储量（草稿）`, 'section', 0, sectionChainId)

  const versions2 = (await api('GET', `/reserve/versions?projectId=${PROJECT}&size=100`))?.items ?? []
  result.ids.versions = versions2.filter((v) => String(v.code).startsWith('RV-QA')).map((v) => ({ id: v.id, code: v.code, status: v.status }))

  /* ===== 收尾：落结果文件 ===== */
  step('汇总')
  console.log(JSON.stringify(result.ids, null, 2))
  const fs = await import('node:fs')
  const path = await import('node:path')
  const out = path.resolve(process.cwd(), 'scripts/qa/seed-result.json')
  fs.writeFileSync(out, JSON.stringify(result, null, 2), 'utf8')
  ok(`结果已写入 ${out}`)
  console.log(`\n${C.green}造数完成。${C.reset} 用 qa_geo / ${PASSWORD} 登录，矿山选「演示矿山」。`)
}

main().catch((e) => {
  console.error(`\n${C.red}造数中断：${e.message}${C.reset}`)
  if (e.detail) console.error('detail:', JSON.stringify(e.detail, null, 2))
  process.exit(1)
})
