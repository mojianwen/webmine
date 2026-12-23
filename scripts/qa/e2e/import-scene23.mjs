#!/usr/bin/env node
/**
 * 端到端测试数据灌库（场景二/三：地表算量、井下测量算量）
 *
 * 场景二：两期规则网 → DTM → TIN 体积（解析值 2,450,000 m³，容差 1e-6）
 * 场景三：3 条矩形巷道 → 支距导入 → 蒙皮实体 → 体积（4080 / 612 / 2856 m³）
 *
 * 用法：node scripts/qa/e2e/import-scene23.mjs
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
const USER = argOf('user', 'qa_sur')
const PASS = argOf('password', 'Admin@123456')
const RUN = String(Date.now()).slice(-5)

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
    throw new Error(`${method} ${p} → ${res.status} ${e.code ?? ''} ${e.message ?? text.slice(0, 160)}`)
  }
  return json?.data
}
async function upload(name, content) {
  const fd = new FormData()
  fd.append('purpose', 'geo_import')
  fd.append('file', new Blob([Buffer.from(content, 'utf8')], { type: 'text/csv' }), name)
  const res = await fetch(`${BASE}/api/v1/files`, {
    method: 'POST',
    headers: { 'X-Mine-Id': String(MINE), Authorization: `Bearer ${token}` },
    body: fd,
  })
  const json = await res.json()
  if (res.status >= 400) throw new Error(`上传 ${name} → ${res.status} ${JSON.stringify(json).slice(0, 160)}`)
  return json?.data?.fileId
}
const sleep = (ms) => new Promise((r) => setTimeout(r, ms))
async function waitTask(id, timeout = 120000) {
  const end = Date.now() + timeout
  let t = null
  while (Date.now() < end) {
    t = await api('GET', `/tasks/${id}`)
    if (['succeeded', 'failed', 'cancelled'].includes(t?.status)) return t
    await sleep(300)
  }
  return t
}
async function waitDtm(id, timeout = 60000) {
  const end = Date.now() + timeout
  let d = null
  while (Date.now() < end) {
    d = await api('GET', `/surface/dtms/${id}`)
    if (['ready', 'failed'].includes(d?.status)) return d
    await sleep(300)
  }
  return d
}

const C = { d: '\x1b[2m', r: '\x1b[31m', g: '\x1b[32m', y: '\x1b[33m', c: '\x1b[36m', x: '\x1b[0m' }
const step = (s) => console.log(`\n${C.c}▶ ${s}${C.x}`)
const ok = (s) => console.log(`  ${C.g}✓${C.x} ${s}`)
const bad = (s) => console.log(`  ${C.r}✗${C.x} ${s}`)

async function main() {
  const dir = path.join(HERE, 'data')
  const manifest = JSON.parse(await fs.readFile(path.join(dir, 'manifest.json'), 'utf8'))

  step('0) 登录（测量技术员，场景二/三都在测量权限域内）')
  const login = await api('POST', '/auth/login', { username: USER, password: PASS })
  token = login?.tokens?.accessToken
  if (!token) throw new Error('登录失败')
  ok(`${USER} 已登录`)

  /* ---------------- 场景二 ---------------- */
  step('1) 场景二：两期点集导入 + 构网')
  const dtmIds = {}
  for (const tag of ['a', 'b']) {
    const file = tag === 'a' ? '04_points_a.csv' : '05_points_b.csv'
    const fileId = await upload(file, await fs.readFile(path.join(dir, file), 'utf8'))
    const ps = await api('POST', '/surface/point-sets/import', {
      code: `E2E-PS-${tag.toUpperCase()}-${RUN}`,
      name: `E2E 地表点集（${tag.toUpperCase()} 期）`,
      projectId: PROJECT,
      sourceType: 'csv',
      fileId,
      mapping: { no: '点号', code: '编码', e: 'E', n: 'N', z: 'Z' },
      dedupeRule: 'first',
      dedupeDist: 0.01,
      zMin: 800,
      zMax: 1200,
    })
    ok(`${tag.toUpperCase()} 期点集 id=${ps.pointSet.id} 有效点 ${ps.pointSet.validCount}`)
    const br = await api('POST', '/surface/dtms', {
      code: `E2E-DTM-${tag.toUpperCase()}-${RUN}`,
      name: `E2E DTM（${tag.toUpperCase()} 期）`,
      projectId: PROJECT,
      pointSetId: ps.pointSet.id,
      mode: 'scatter',
    })
    const d = await waitDtm(br.dtmId)
    ok(`DTM id=${br.dtmId} status=${d.status} 面数=${d.faceCount}（期望 392）`)
    dtmIds[tag] = br.dtmId
  }

  step('2) 场景二：TIN 体积（解析值 = 490000 m² × 5 m = 2450000 m³）')
  const vr = await api('POST', '/surface/volumes/tin', {
    projectId: PROJECT, upperDtmId: dtmIds.b, lowerDtmId: dtmIds.a, minThickness: 0.01,
  })
  const tk = await waitTask(vr.taskId)
  if (tk?.status !== 'succeeded') throw new Error(`体积任务 ${tk?.status}`)
  const vid = tk.resultRef?.id
  const vol = await api('GET', `/surface/volumes/${vid}`)
  const clip = Number(vol.clipVolume)
  const fill = Number(vol.fillVolume)
  const want = manifest.scene2.expectedVolumeAB
  const diff = Math.abs(clip - want) / want
  ok(`体积 id=${vid} 挖方=${clip} 填方=${fill} 净=${vol.netVolume}`)
  diff < 1e-6 ? ok(`与解析值偏差 ${(diff * 100).toExponential(2)}% ≤ 1e-6`) : bad(`偏差 ${(diff * 100).toFixed(4)}% 超差`)
  if (fill !== 0) bad(`填方应为 0，实际 ${fill}`)

  /* ---------------- 场景三 ---------------- */
  step('3) 场景三：3 条导线（主巷 / 穿脉 / 沿脉）')
  const stations = JSON.parse(await fs.readFile(path.join(dir, '09_stations.json'), 'utf8'))
  const travIds = {}
  const existing = (await api('GET', '/survey/traverses?size=200'))?.items ?? []
  for (const code of ['T500-1', 'T500-3', 'T500-2']) {
    const hit = existing.find((t) => t.code === code)
    if (hit) {
      travIds[code] = hit.id
      ok(`复用 ${code} id=${hit.id}`)
      continue
    }
    const s = stations[code]
    const r = await api('POST', '/survey/traverses', {
      code, tunnelName: s.name, projectId: PROJECT, traverseType: s.type,
      stations: s.stations,
    })
    travIds[code] = r.traverse?.id ?? r.id
    ok(`新建 ${code} id=${travIds[code]}（${s.stations.length} 站 / ${s.length} m）`)
  }

  step('4) 场景三：支距 CSV 导入（异步任务）')
  for (const code of ['T500-1', 'T500-3', 'T500-2']) {
    const id = travIds[code]
    const offs = (await api('GET', `/survey/traverses/${id}/offsets?limit=1`))?.items ?? []
    if (offs.length) { ok(`${code} 已有支距，跳过`); continue }
    const fileId = await upload(`08_offsets_${code}.csv`, await fs.readFile(path.join(dir, `08_offsets_${code}.csv`), 'utf8'))
    const r = await api('POST', '/survey/offset-imports', { traverseId: id, fileId, sectionType: 'rect' })
    const t = await waitTask(r.taskId)
    ok(`${code} 导入 ${t?.status}（${t?.resultRef?.url ?? ''}）`)
    if (t?.status !== 'succeeded') bad(`${code} 导入失败：${JSON.stringify(t).slice(0, 300)}`)
  }

  step('5) 场景三：蒙皮实体 + 体积')
  const solids = []
  for (const code of ['T500-1', 'T500-3', 'T500-2']) {
    const r = await api('POST', '/survey/solids', {
      projectId: PROJECT, traverseIds: [travIds[code]],
      resampleCount: 0, mergeCrossing: false, checkExits: true,
    })
    const t = await waitTask(r.taskId)
    if (t?.status !== 'succeeded') { bad(`${code} 实体生成 ${t?.status}`); continue }
    const list = (await api('GET', '/survey/solids?size=200'))?.items ?? []
    const row = list.filter((s) => s.traverseCode === code || s.code?.includes(code)).pop()
    solids.push({ code, row })
    ok(`${code} 实体 ${row ? `id=${row.id} 体积=${row.volumeAfter ?? row.volumeBefore}` : '（列表未找到，需按 traverseIds 过滤）'}`)
  }

  console.log(`\n${C.c}── 场景三对照（解析体积）──${C.x}`)
  for (const t of manifest.scene3.traverses.filter((x) => x.code !== 'T500-4')) {
    console.log(`  ${t.code}  长度 ${t.length} m × 断面 ${t.sectionArea} m² = ${t.expectedVolume} m³`)
  }
  console.log(`  主巷 + 穿脉 交集裁剪后应为 ${manifest.scene3.expectedMainPlusCrossCut} m³（交叠 30.6）`)
}

main().catch((e) => {
  console.error(`\n${C.r}✗ ${e.message}${C.x}`)
  process.exit(1)
})
