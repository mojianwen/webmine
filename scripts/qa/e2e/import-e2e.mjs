#!/usr/bin/env node
/**
 * 端到端测试数据灌库（场景一：勘查准备 → 矿体建模）
 *
 * 只做「数据进得去、圈得出来」这一段，因为它是三条链路里唯一有真实解析对口的部分：
 * 100 孔几何自洽 → 圈矿总长应接近理论穿矿总长 4477 m（夹石剔除后约 95%）。
 *
 * 幂等：数据集按 code、钻孔按孔号、指标方案按 code、矿段按 supersede 复用/重建。
 *
 * 用法：
 *   node scripts/qa/e2e/import-e2e.mjs --limit 5     # 先小批验证接口
 *   node scripts/qa/e2e/import-e2e.mjs               # 全量 100 孔 + 圈矿
 */
import fs from 'node:fs/promises'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const HERE = path.dirname(fileURLToPath(import.meta.url))
const argv = process.argv.slice(2)
const argOf = (k, d) => {
  const i = argv.indexOf(`--${k}`)
  return i >= 0 && argv[i + 1] ? argv[i + 1] : d
}
const BASE = argOf('base', 'http://127.0.0.1:8080')
const MINE = Number(argOf('mine', 2))
const PROJECT = Number(argOf('project', 1))
const USER = argOf('user', 'qa_geo')
const PASS = argOf('password', 'Admin@123456')
const LIMIT = Number(argOf('limit', 0))
const DATASET = 'E2E-AU-100'
const SCHEME = 'E2E-CS-AU'

const C = { d: '\x1b[2m', r: '\x1b[31m', g: '\x1b[32m', y: '\x1b[33m', c: '\x1b[36m', x: '\x1b[0m' }
const step = (s) => console.log(`\n${C.c}▶ ${s}${C.x}`)
const ok = (s) => console.log(`  ${C.g}✓${C.x} ${s}`)
const warn = (s) => console.log(`  ${C.y}!${C.x} ${s}`)

let token = ''
async function api(method, p, body) {
  const res = await fetch(`${BASE}/api/v1${p}`, {
    method,
    headers: {
      'X-Mine-Id': String(MINE),
      ...(token ? { Authorization: `Bearer ${token}` } : {}),
      ...(body === undefined ? {} : { 'Content-Type': 'application/json' }),
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  const text = await res.text()
  let json = null
  try { json = text ? JSON.parse(text) : null } catch { json = { raw: text } }
  if (res.status >= 400) {
    const e = json?.error ?? {}
    throw new Error(`${method} ${p} → ${res.status} ${e.code ?? ''} ${e.message ?? text.slice(0, 200)}`)
  }
  return json?.data
}

function parseCsv(text) {
  const lines = text.replace(/^\uFEFF/, '').trim().split(/\r?\n/)
  const head = lines[0].split(',')
  return lines.slice(1).map((l) => {
    const cols = l.split(',')
    return Object.fromEntries(head.map((h, i) => [h, cols[i]]))
  })
}

async function main() {
  const dataDir = path.join(HERE, 'data')
  const manifest = JSON.parse(await fs.readFile(path.join(dataDir, 'manifest.json'), 'utf8'))
  const collar = parseCsv(await fs.readFile(path.join(dataDir, '01_collar.csv'), 'utf8'))
  const survey = parseCsv(await fs.readFile(path.join(dataDir, '02_survey.csv'), 'utf8'))
  const samples = parseCsv(await fs.readFile(path.join(dataDir, '03_sample.csv'), 'utf8'))
  const holes = LIMIT > 0 ? collar.slice(0, LIMIT) : collar
  const keep = new Set(holes.map((h) => h['孔号']))

  step('0) 健康检查')
  const health = await (await fetch(`${BASE}/health`)).json()
  if (health.schemaVersion !== health.requiredSchemaVersion) {
    throw new Error(`schema ${health.schemaVersion} ≠ ${health.requiredSchemaVersion}`)
  }
  ok(`schema=${health.schemaVersion} mine=${MINE} project=${PROJECT}`)

  step('1) 登录')
  const login = await api('POST', '/auth/login', { username: USER, password: PASS })
  token = login?.tokens?.accessToken
  if (!token) throw new Error(`登录响应没有 tokens.accessToken：${JSON.stringify(login).slice(0, 200)}`)
  ok(`${USER} 已登录`)

  step('2) 数据集')
  let ds = (await api('GET', '/geo/datasets'))?.items?.find((d) => d.code === DATASET)
  if (ds) ok(`复用 ${DATASET} id=${ds.id}`)
  else {
    ds = await api('POST', '/geo/datasets', {
      projectId: PROJECT, code: DATASET, name: 'E2E 金矿钻孔库（100 孔）',
      datasetType: 'drillhole', elementCodes: ['Au'], primaryElement: 'Au',
      remark: '由 scripts/qa/e2e/gen-data.mjs 生成，几何自洽',
    })
    ok(`新建 ${DATASET} id=${ds.id}`)
  }

  step(`3) 钻孔导入（${holes.length} 孔）`)
  const existing = (await api('GET', `/geo/holes?datasetId=${ds.id}&size=200`))?.items ?? []
  const existSet = new Set(existing.map((h) => h.holeNo))
  let created = 0
  let skipped = 0
  const t0 = Date.now()
  for (const h of holes) {
    const no = h['孔号']
    if (existSet.has(no)) { skipped++; continue }
    const sv = survey.filter((s) => s['孔号'] === no).map((s) => ({
      depth: Number(s['深度']), azimuth: Number(s['方位角']), dip: Number(s['倾角']),
    }))
    const sp = samples.filter((s) => s['孔号'] === no).map((s) => ({
      sampleNo: s['样品号'],
      depthFrom: Number(s['自']),
      depthTo: Number(s['至']),
      lithCode: s['岩性'],
      assayNo: s['样品号'].replace('-S', '-AS'),
      grades: [{ elementCode: 'Au', value: Number(s['Au']), unit: 'g/t' }],
    }))
    await api('POST', '/geo/holes', {
      datasetId: ds.id,
      holeNo: no,
      holeType: h['孔型'],
      collarE: Number(h['开孔坐标E']),
      collarN: Number(h['开孔坐标N']),
      collarZ: Number(h['开孔坐标Z']),
      depthMax: Number(h['最大孔深']),
      azimuth: Number(h['方位角']),
      dip: Number(h['倾角']),
      trajectoryMethod: 'min_curvature',
      surveys: sv,
      samples: sp,
    })
    created++
    if (created % 10 === 0) console.log(`  ${C.d}… ${created}/${holes.length}${C.x}`)
  }
  ok(`新建 ${created} 孔，复用 ${skipped} 孔，耗时 ${((Date.now() - t0) / 1000).toFixed(1)} s`)

  step('4) 数据集版本')
  let versions = (await api('GET', `/geo/versions?datasetId=${ds.id}`))?.items ?? []
  if (!versions.length) {
    await api('POST', '/geo/versions', { datasetId: ds.id, note: 'E2E 初始快照（100 孔）' })
    versions = (await api('GET', `/geo/versions?datasetId=${ds.id}`))?.items ?? []
  }
  const ver = versions[0]
  ok(`版本 v${ver.versionNo ?? ver.id} id=${ver.id}`)

  step('5) 工业指标方案')
  let scheme = (await api('GET', `/reserve/cutoff-schemes?projectId=${PROJECT}&size=200`))?.items?.find((s) => s.code === SCHEME)
  if (!scheme) {
    scheme = await api('POST', '/reserve/cutoff-schemes', {
      projectId: PROJECT, code: SCHEME, name: 'E2E 金矿工业指标',
      elementCode: 'Au',
      cutoffGrade: 1.0, industrialGrade: 1.5,
      minMinableThickness: 2.0,
      wastePartingThickness: 4.0, maxInternalWasteThickness: 2.0,
      oreDip: 45, thicknessType: 'true', projectionType: 'horizontal',
      densityMode: 'manual', densityValue: 2.7, setCurrent: false,
    })
  }
  ok(`方案 ${SCHEME} id=${scheme.id}`)

  step('6) 圈矿')
  const r = await api('POST', '/reserve/delineations', {
    projectId: PROJECT, datasetVersionId: ver.id, cutoffSchemeId: scheme.id,
    mode: 'grade', reserveCategory: 'indicated',
    overwritePolicy: 'supersede', splitByLevel: false,
  })
  ok(`圈矿：${r.segmentCount} 段，总长 ${r.totalLength} m，平均品位 ${Number(r.avgGrade).toFixed(3)} g/t`)
  if (r.warnings?.length) warn(r.warnings.join('；'))

  const segs = (await api('GET', `/reserve/segments?projectId=${PROJECT}&cutoffSchemeId=${scheme.id}&status=valid&size=200`))?.items ?? []
  const sumLen = segs.reduce((a, s) => a + Number(s.segLength ?? 0), 0)
  const theory = LIMIT > 0
    ? manifest.scene1.holeStats.slice(0, LIMIT).reduce((a, h) => a + h.theoryLen, 0)
    : manifest.scene1.holes.theoryOreLengthTotal
  console.log(`\n${C.c}── 对照（这是本脚本唯一的目的）──${C.x}`)
  console.log(`  理论穿矿总长（几何求交）      ${theory.toFixed(2)} m`)
  console.log(`  圈矿矿段总长（系统实际输出）  ${sumLen.toFixed(2)} m`)
  console.log(`  比值                          ${(sumLen / theory).toFixed(4)}  （夹石剔除后期望 0.90~1.00）`)
  console.log(`  矿段数                        ${segs.length}（100 孔，期望 100~160：夹石劈段）`)
  // 列表接口不返品位，这里用样品独立加权（Σ样长×品位/Σ样长）作参考，细节需在单孔详情核对
  const oreS = samples.filter((s) => keep.has(s['孔号']) && s['岩性'] === 'ORE')
  const wg = oreS.reduce((a, s) => a + 2 * Number(s['Au']), 0) / Math.max(1, oreS.length * 2)
  console.log(`  样品加权品位（独立基准）      ${wg.toFixed(3)} g/t（${oreS.length} 个矿石样）`)
}

main().catch((e) => {
  console.error(`\n${C.r}✗ ${e.message}${C.x}`)
  process.exit(1)
})
