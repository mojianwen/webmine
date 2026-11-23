#!/usr/bin/env node
/**
 * M4 第一批（B-01 点集导入 + B-02 DTM 构网）HTTP 验收
 * ----------------------------------------------------------------------------
 * 为什么要有这个脚本：
 *   `go test` 里的集成用例是"在一个进程内直接调 service"，它绕过了 HTTP 绑定、
 *   权限中间件、multipart 流式解析、二进制响应头——而这三处恰恰是最容易在
 *   真实请求下翻车的地方（字段名对不上、普通字段没放在 file 之前、
 *   gin 把 octet-stream 当 JSON 序列化）。所以验收必须走真实请求。
 *
 * 覆盖：
 *   正向：健康检查 → 登录 → 上传 CSV → 导入点集（去重/异常/跳行）→ 点集详情/点预览
 *        → 构网(scatter, 202) → 轮询至 ready → 分块清单 → 分块二进制载荷（校验
 *        WMTIN1 头 + CRC32）→ 预览网格 → 版本递增 → 删除
 *   边界：inside（闭合线内）构网，面数应变少且顶点不出边界
 *   异常：DXF 来源被拒、缺 fileId、inside 缺边界、不存在的点集/分块 → 4xx
 *
 * 用法：
 *   node scripts/qa/m4_accept.mjs                        # 默认 http://127.0.0.1:8080
 *   node scripts/qa/m4_accept.mjs --base http://127.0.0.1:18080
 *   node scripts/qa/m4_accept.mjs --keep                 # 保留下游数据（默认保留）
 *
 * 前置：服务已启动、schemaVersion == requiredSchemaVersion、qa_geo 账号已建
 *      （scripts/qa/01_accounts.sql，密码 Admin@123456）。
 */

import { createHash } from 'node:crypto'

/* ===== 参数 ===== */
const argv = process.argv.slice(2)
const argOf = (name, dflt) => {
  const i = argv.indexOf(`--${name}`)
  return i >= 0 && argv[i + 1] ? argv[i + 1] : dflt
}
const BASE = argOf('base', process.env.WEBMINE_BASE || 'http://127.0.0.1:8080')
// 默认 2 = QA 测试矿山（A-15 拆分后，M4 造数与验收都在这里跑）
const MINE = Number(argOf('mine', 2))
const PROJECT = Number(argOf('project', 1))
const PASSWORD = argOf('password', 'Admin@123456')
// 默认用 qa_sur：surface 属 D 包，R-SUR/R-IMP 是 C 档（可写），R-GEO 只有 R 档（只读）。
// 这个差异本身在第 12 步当作验收项——权限错配的症状是"接口 403 但看起来像业务失败"。
const USER = argOf('user', 'qa_sur')
const READONLY_USER = argOf('readonlyUser', 'qa_geo')
// 每次跑用独立的编码后缀：点集/DTM 的 code 在库里有唯一约束，
// 写死编码会让"第二次验收"在第一步就撞 1000x 唯一冲突，看起来像功能坏了。
const RUN = String(Date.now()).slice(-6)

/* ===== 终端输出 ===== */
const C = { dim: '\x1b[2m', red: '\x1b[31m', green: '\x1b[32m', yellow: '\x1b[33m', cyan: '\x1b[36m', reset: '\x1b[0m' }
const step = (s) => console.log(`\n${C.cyan}▶ ${s}${C.reset}`)
const ok = (s) => console.log(`  ${C.green}✓${C.reset} ${s}`)
const warn = (s) => console.log(`  ${C.yellow}!${C.reset} ${s}`)

let failures = 0
/** 断言：失败只记账不中断，让一轮跑完拿到全部问题（比"挂在哪一步"有用得多）。 */
function expect(cond, label, detail) {
  if (cond) { ok(label); return true }
  failures++
  console.log(`  ${C.red}✗ ${label}${C.reset}${detail === undefined ? '' : `\n      ${C.dim}${JSON.stringify(detail)}${C.reset}`}`)
  return false
}
const near = (a, b, tol = 1e-6) => Math.abs(a - b) <= tol

/* ===== HTTP ===== */
const tokens = new Map()   // user → accessToken
let token = ''             // 当前默认令牌（主流程用 qa_sur）
const headers = (extra = {}) => ({
  'X-Mine-Id': String(MINE),
  ...(token ? { Authorization: `Bearer ${token}` } : {}),
  ...extra,
})

async function api(method, path, body, asToken) {
  const auth = asToken === undefined ? token : asToken
  const res = await fetch(`${BASE}/api/v1${path}`, {
    method,
    headers: {
      'X-Mine-Id': String(MINE),
      ...(auth ? { Authorization: `Bearer ${auth}` } : {}),
      ...(body === undefined ? {} : { 'Content-Type': 'application/json' }),
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  const text = await res.text()
  let json = null
  try { json = text ? JSON.parse(text) : null } catch { json = { raw: text } }
  return { status: res.status, body: json, data: json?.data }
}

/** 期望失败的调用：返回 {status, code} 供断言细分"是不是错成了别的原因"。 */
async function expectFail(method, path, body, label, wantStatus) {
  const r = await api(method, path, body)
  const code = r.body?.error?.code
  const good = wantStatus ? r.status === wantStatus : r.status >= 400 && r.status < 500
  expect(good, `${label} → ${r.status} ${code ?? ''} ${r.body?.error?.message ?? ''}`, r.body)
  return r
}

/** 上传一个 CSV 并返回 fileId（普通字段在前、file 在后的顺序不能改）。 */
async function uploadCsv(name, content) {
  const bytes = Buffer.from(content, 'utf8')
  const fd = new FormData()
  fd.append('purpose', 'geo_import')
  fd.append('file', new Blob([bytes], { type: 'text/csv' }), name)
  const res = await fetch(`${BASE}/api/v1/files`, { method: 'POST', headers: headers(), body: fd })
  const json = await res.json()
  return { fileId: json?.data?.fileId ?? 0, status: res.status }
}

/* ===== 造数：15×15 规则网 + 3 个重复点 + 1 个异常点 + 1 行坏数据 =====
 * 规则网是刻意的：凸包面积、三角面数都能手算对账（196 格 × 2 = 392 个三角）。
 * 起伏用正弦叠加而不是随机数——验收结果要能复现，随机高程会让面积/高程断言跳。
 */
const X0 = 500000, Y0 = 4000000, STEP_M = 50, NX = 15, NY = 15
const lines = ['点号,编码,E,N,Z']
let no = 0
const gridPts = []
for (let i = 0; i < NX; i++) {
  for (let j = 0; j < NY; j++) {
    const e = X0 + i * STEP_M
    const n = Y0 + j * STEP_M
    const z = 1000 + 30 * Math.sin(i / 3) + 20 * Math.cos(j / 4)
    no++
    const p = { e, n, z, i, j }
    gridPts.push(p)
    lines.push(`P${no},TIN,${e.toFixed(3)},${n.toFixed(3)},${z.toFixed(3)}`)
  }
}
const validGridCount = gridPts.length
// 重复点：与已有点水平距离 0.004 m（< 默认去重距离 0.01），高程不同 → 验证合并规则
lines.push(`DUP1,CHK,${X0.toFixed(3)},${Y0.toFixed(3)},${(gridPts[0].z + 7).toFixed(3)}`)
lines.push(`DUP2,CHK,${(X0 + 0.004).toFixed(3)},${Y0.toFixed(3)},${(gridPts[0].z + 9).toFixed(3)}`)
lines.push(`DUP3,CHK,${(X0 + 0.002).toFixed(3)},${(Y0 + 0.003).toFixed(3)},${(gridPts[0].z + 5).toFixed(3)}`)
// 异常点：高程远超围栏（导入时传 zMin/zMax=900/1200）→ 标记 anomaly，且不参与构网。
// 位置刻意放在网格**内部**（首格中心）：若它没被排除，三角面数会多于 392，
// 放在网格外则会被凸包天然排除，等于什么都没验到。
lines.push(`OUT1,CHK,${(X0 + 25).toFixed(3)},${(Y0 + 25).toFixed(3)},5000.000`)
// 坏行（列数不足）：应计入 skippedLines 而不是整批失败——导出文件尾随残缺行很常见
lines.push('BAD1,CHK')
const CSV = lines.join('\n') + '\n'
const CSV_BYTES = Buffer.from(CSV, 'utf8')

/* ===== CRC32（与 Go 的 hash/crc32 IEEE 一致）===== */
const CRC_TABLE = (() => {
  const t = new Uint32Array(256)
  for (let i = 0; i < 256; i++) {
    let c = i
    for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1
    t[i] = c >>> 0
  }
  return t
})()
function crc32(buf) {
  let c = 0xffffffff
  for (let i = 0; i < buf.length; i++) c = CRC_TABLE[(c ^ buf[i]) & 0xff] ^ (c >>> 8)
  return (c ^ 0xffffffff) >>> 0
}

/* ===== WMTIN1 解码 =====
 * 注意：头部只存 minX/minY/minZ/maxZ（设计 4.4.3 的字段表如此，maxX/maxY 不落盘），
 * 所以 maxX/maxY 只能从顶点区反算。顺带用它交叉校验头里的 minX/minY 有没有写错。
 */
function decodeTin(buf) {
  if (buf.length < 64) return { err: `长度 ${buf.length} < 64` }
  const magic = buf.subarray(0, 7).toString('latin1')
  if (magic !== 'WMTIN1\u0000') return { err: `magic=${JSON.stringify(magic)}` }
  const version = buf.readUInt16LE(8)
  const flags = buf.readUInt16LE(10)
  const vertexCount = buf.readUInt32LE(12)
  const faceCount = buf.readUInt32LE(16)
  const minX = buf.readDoubleLE(20), minY = buf.readDoubleLE(28)
  const minZ = buf.readDoubleLE(36), maxZ = buf.readDoubleLE(44)
  const chunkNo = buf.readUInt32LE(52)
  const crc = buf.readUInt32LE(56)
  const want = 64 + vertexCount * 24 + faceCount * 12
  const payload = buf.subarray(64)
  const actual = crc32(payload)

  // 从顶点区反算包围盒（头里没有 maxX/maxY）
  let cx0 = Infinity, cy0 = Infinity, cz0 = Infinity, cx1 = -Infinity, cy1 = -Infinity, cz1 = -Infinity
  let idxBad = 0
  if (buf.length === want) {
    for (let i = 0; i < vertexCount; i++) {
      const o = 64 + i * 24
      const x = buf.readDoubleLE(o), y = buf.readDoubleLE(o + 8), z = buf.readDoubleLE(o + 16)
      if (x < cx0) cx0 = x
      if (y < cy0) cy0 = y
      if (z < cz0) cz0 = z
      if (x > cx1) cx1 = x
      if (y > cy1) cy1 = y
      if (z > cz1) cz1 = z
    }
    // 面索引越界会让三维端直接崩，这里顺手扫一遍（二进制里最容易悄悄错的地方）
    const fb = 64 + vertexCount * 24
    for (let i = 0; i < faceCount * 3; i++) {
      if (buf.readUInt32LE(fb + i * 4) >= vertexCount) idxBad++
    }
  }

  return {
    version, flags, vertexCount, faceCount, minX, minY, minZ, maxZ, chunkNo,
    lenOK: buf.length === want, wantLen: want, crcOK: actual === crc, crc, actual,
    maxX: cx1, maxY: cy1, bz0: cz0, bz1: cz1, idxBad,
  }
}

/* ===== 主流程 ===== */
const t0 = Date.now()

step('0) 健康检查（schema 必须跟上代码）')
{
  const res = await fetch(`${BASE}/health`)
  const h = await res.json()
  expect(res.status === 200 && h.status === 'ok', `GET /health → 200`, h)
  expect(h.schemaVersion === h.requiredSchemaVersion,
    `schema ${h.schemaVersion} == required ${h.requiredSchemaVersion}`, h)
}

step('1) 登录（写账号 + 只读账号各一）')
{
  const r = await api('POST', '/auth/login', { username: USER, password: PASSWORD })
  token = r.data?.tokens?.accessToken ?? ''
  tokens.set(USER, token)
  expect(r.status === 200 && token.length > 20, `POST /auth/login (${USER}) → 200，拿到 accessToken`)
  const ro = await api('POST', '/auth/login', { username: READONLY_USER, password: PASSWORD })
  const roToken = ro.data?.tokens?.accessToken ?? ''
  tokens.set(READONLY_USER, roToken)
  expect(ro.status === 200 && roToken.length > 20, `POST /auth/login (${READONLY_USER}) → 200`)
  if (!token) { console.log(`${C.red}登录失败，后续无意义，终止${C.reset}`); process.exit(1) }
}

step('2) 上传 CSV（purpose 等普通字段必须在 file 之前）')
let fileId = 0
{
  const fd = new FormData()
  fd.append('purpose', 'geo_import')      // ← 顺序是有意的，改动会让服务端读不到 purpose
  fd.append('bizType', 'surface_point_set')
  fd.append('sha256', createHash('sha256').update(CSV_BYTES).digest('hex'))
  fd.append('file', new Blob([CSV_BYTES], { type: 'text/csv' }), 'm4-accept-points.csv')
  const res = await fetch(`${BASE}/api/v1/files`, { method: 'POST', headers: headers(), body: fd })
  const json = await res.json()
  fileId = json?.data?.fileId ?? 0
  expect(res.status === 201 && fileId > 0, `POST /files → 201，fileId=${fileId}`, json)
  expect(json?.data?.origName === 'm4-accept-points.csv', `原始文件名回显 ${json?.data?.origName}`)
}

step('3) 导入点集（去重 + 异常标记 + 坏行容错）')
let pointSetId = 0
const expectLines = validGridCount + 4 // 网格 + 3 重复 + 1 异常（坏行不计）
{
  const r = await api('POST', '/surface/point-sets/import', {
    code: `M4-PS-${RUN}`,
    name: 'M4 验收点集（15×15 规则网）',
    projectId: PROJECT,
    sourceType: 'csv',
    fileId,
    mapping: { no: '点号', code: '编码', e: 'E', n: 'N', z: 'Z' },
    dedupeRule: 'average',
    dedupeDist: 0.01,
    zMin: 900,
    zMax: 1200,
  })
  pointSetId = r.data?.pointSet?.id ?? 0
  expect(r.status === 201 && pointSetId > 0, `POST /surface/point-sets/import → 201 id=${pointSetId}`, r.body)
  const d = r.data?.dedupe
  expect(d?.input === expectLines, `去重输入 ${d?.input} == ${expectLines}（坏行未计入）`, d)
  expect(d?.output === validGridCount + 1, `去重输出 ${d?.output} == ${validGridCount + 1}（3 个重复点合并为 1）`, d)
  expect(r.data?.anomalyCount === 1, `异常点 ${r.data?.anomalyCount} == 1（Z=5000 超围栏）`, r.data)
  expect(r.data?.skippedLines === 1, `跳过行 ${r.data?.skippedLines} == 1（缺坐标的坏行）`, r.data)
}

step('4) 点集详情与点预览')
{
  const r = await api('GET', `/surface/point-sets/${pointSetId}`)
  // point_count 是「原始点数」（DDL 注释口径），去重后的才叫 valid_count
  expect(r.status === 200 && r.data?.pointCount === expectLines,
    `GET /surface/point-sets/:id → pointCount=${r.data?.pointCount}（原始 ${expectLines}）`, r.data)
  expect(r.data?.validCount === validGridCount,
    `有效点数 ${r.data?.validCount} == ${validGridCount}（去重 + 排除异常后）`, r.data)

  const p = await api('GET', `/surface/point-sets/${pointSetId}/points?limit=3`)
  expect(p.status === 200 && p.data?.items?.length === 3, `GET .../points?limit=3 → 3 条`)
  const one = p.data?.items?.[0] ?? {}
  expect(typeof one.e === 'number' && typeof one.n === 'number' && typeof one.z === 'number',
    `点预览带数值坐标 (e=${one.e}, n=${one.n}, z=${one.z})`, one)

  const list = await api('GET', `/surface/point-sets?projectId=${PROJECT}`)
  expect(list.status === 200 && Array.isArray(list.data?.items) && list.data.items.length > 0,
    `GET /surface/point-sets → ${list.data?.items?.length} 条（空集合也是 [] 不是 null）`)
  expect(JSON.stringify(list.body).includes('"items":null') === false, '列表接口未出现 "items":null')
}

step('5) 构网（scatter，202 异步受理）')
const buildStart = Date.now()
let dtmID = 0, taskID = 0
{
  const r = await api('POST', '/surface/dtms', {
    code: `M4-DTM-${RUN}`,
    name: 'M4 验收 DTM（散点）',
    projectId: PROJECT,
    pointSetId: pointSetId,
    mode: 'scatter',
    maxEdge: 0,
  })
  dtmID = r.data?.dtmId ?? 0
  taskID = r.data?.taskId ?? 0
  expect(r.status === 202 && dtmID > 0 && taskID > 0,
    `POST /surface/dtms → 202 dtmId=${dtmID} taskId=${taskID} status=${r.data?.status}`, r.body)
  expect(r.data?.status === 'building', `受理时状态为 building`)
}

step('6) 轮询构网任务至完成')
let dtm = null
{
  const deadline = Date.now() + 30000
  let last = ''
  while (Date.now() < deadline) {
    const r = await api('GET', `/surface/dtms/${dtmID}`)
    dtm = r.data
    last = dtm?.status ?? '?'
    if (last === 'ready' || last === 'failed') break
    await new Promise((r2) => setTimeout(r2, 400))
  }
  const elapsed = Date.now() - buildStart
  expect(dtm?.status === 'ready', `构网完成 status=${dtm?.status}（${elapsed} ms）`, dtm)
  if (dtm?.status !== 'ready') {
    const t = await api('GET', `/tasks/${taskID}`)
    console.log(`  ${C.dim}任务详情：${JSON.stringify(t.data)}${C.reset}`)
    process.exit(1)
  }
  const task = await api('GET', `/tasks/${taskID}`)
  expect(task.data?.status === 'succeeded', `任务 ${taskID} status=${task.data?.status}`, task.data)
  // 任务结果落在 resultRef（jsonb 原文），不是 result
  const ref = task.data?.resultRef ?? {}
  expect(ref.kind === 'dtm' && ref.table === 'srf_dtm',
    `任务结果指向 srf_dtm（kind=${ref.kind} url=${ref.url}）`, ref)
}

step('7) DTM 成果核对（面数/面积/高程区间可手算）')
{
  const wantFaces = (NX - 1) * (NY - 1) * 2
  expect(dtm?.faceCount === wantFaces, `三角面 ${dtm?.faceCount} == ${wantFaces}（14×14 格 × 2）`, dtm?.faceCount)
  expect(dtm?.pointCount === validGridCount, `参与构网点数 ${dtm?.pointCount} == ${validGridCount}（异常点被排除）`)
  // 凸包 = 15×15 规则网的外框，面积正好 700×700
  expect(near(dtm?.area, 700 * 700, 1e-3), `面积 ${dtm?.area} == ${700 * 700}`, dtm?.area)
  // 高程落库保留 3 位小数（显示口径），所以按 1e-3 比对，不能要求 bit 级相等
  const zs = gridPts.map((p) => p.z)
  expect(near(dtm?.zMin, Math.min(...zs), 1e-3), `zMin ${dtm?.zMin} ≈ ${Math.min(...zs).toFixed(6)}（3 位小数）`)
  expect(near(dtm?.zMax, Math.max(...zs), 1e-3), `zMax ${dtm?.zMax} ≈ ${Math.max(...zs).toFixed(6)}（3 位小数）`)
  expect(dtm?.hasHole === false, `散点构网无空洞（hasHole=${dtm?.hasHole}）`)
  expect(dtm?.versionNo === 1, `首个版本 versionNo=${dtm?.versionNo}`)
  expect((dtm?.chunkCount ?? 0) >= 1, `分块数 ${dtm?.chunkCount} >= 1`)
}

step('8) 分块清单 + 二进制载荷（WMTIN1 头与 CRC）')
let firstChunkId = 0
{
  const r = await api('GET', `/surface/dtms/${dtmID}/chunks`)
  const items = r.data?.items ?? []
  expect(r.status === 200 && items.length === dtm?.chunkCount,
    `GET .../chunks → ${items.length} 块 == chunkCount ${dtm?.chunkCount}`)
  const sumFaces = items.reduce((a, c) => a + (c.faceCount ?? 0), 0)
  expect(sumFaces === dtm?.faceCount, `分块面数合计 ${sumFaces} == faceCount ${dtm?.faceCount}`)
  firstChunkId = items[0]?.id ?? 0
  expect(firstChunkId > 0, `首块 id=${firstChunkId}`)
  // chunkNo 从 0 开始且连续：前端按 ChunkNo 组 URL/日志，跳号会指向不存在的块
  expect(items.every((c, i) => c.chunkNo === i), `chunkNo 从 0 连续（${items.map((c) => c.chunkNo).join(',')}）`)

  const res = await fetch(`${BASE}/api/v1/surface/mesh-chunks/${firstChunkId}/payload`, { headers: headers() })
  const buf = Buffer.from(await res.arrayBuffer())
  expect(res.status === 200, `GET .../mesh-chunks/:id/payload → 200 (${buf.length} B)`)
  expect((res.headers.get('content-type') ?? '').includes('application/octet-stream'),
    `Content-Type=${res.headers.get('content-type')}`)
  expect(res.headers.get('content-disposition')?.includes(`chunk-${items[0]?.chunkNo}.wmtin`) === true,
    `Content-Disposition=${res.headers.get('content-disposition')}`)

  const h = decodeTin(buf)
  expect(!h.err, `WMTIN1 头解析通过（version=${h.version} flags=${h.flags}）`, h)
  expect(h.version === 1, `版本 = 1`)
  expect(h.vertexCount === Number(res.headers.get('x-chunk-vertices')),
    `头内顶点数 ${h.vertexCount} == X-Chunk-Vertices ${res.headers.get('x-chunk-vertices')}`)
  expect(h.faceCount === Number(res.headers.get('x-chunk-faces')),
    `头内面数 ${h.faceCount} == X-Chunk-Faces ${res.headers.get('x-chunk-faces')}`)
  expect(h.chunkNo === items[0]?.chunkNo, `头内 chunkNo ${h.chunkNo} == 清单 ${items[0]?.chunkNo}`)
  expect(h.lenOK, `字节长度 ${buf.length} == 64 + ${h.vertexCount}×24 + ${h.faceCount}×12 = ${h.wantLen}`)
  expect(h.crcOK, `CRC32 校验一致（0x${(h.crc ?? 0).toString(16)}）`, { want: h.crc, got: h.actual })
  expect(h.minX >= 500000 - 1e-6 && h.minY >= 4000000 - 1e-6, `分块包围盒落在测区范围内（minX=${h.minX} minY=${h.minY}）`)
  expect(h.minX <= h.maxX && h.minY <= h.maxY,
    `包围盒有序（X ${h.minX?.toFixed?.(1)}~${h.maxX?.toFixed?.(1)}，Y ${h.minY?.toFixed?.(1)}~${h.maxY?.toFixed?.(1)}）`)
  expect(h.minZ <= h.maxZ, `头内高程带有序 ${h.minZ.toFixed(2)} ~ ${h.maxZ.toFixed(2)}`)
  expect(near(h.minZ, h.bz0, 1e-9) && near(h.maxZ, h.bz1, 1e-9),
    `头内高程带与顶点区一致（顶点区 ${h.bz0?.toFixed(2)} ~ ${h.bz1?.toFixed(2)}）`)
  expect(h.idxBad === 0, `面索引全部 < ${h.vertexCount}（越界 ${h.idxBad} 个）`)
}

step('9) 预览网格（合并块，供快速核对）')
{
  const r = await api('GET', `/surface/dtms/${dtmID}/preview`)
  const p = r.data
  expect(r.status === 200 && p?.faces?.length === dtm?.faceCount,
    `GET .../preview → faces=${p?.faces?.length} == faceCount ${dtm?.faceCount}`)
  // 预览是"按块拼起来"，块与块之间的公共顶点各存一份（重映射是按块独立做的），
  // 所以顶点数 >= 有效点数；关键是索引自洽、面数对得上。
  expect(p?.vertices?.length >= validGridCount,
    `预览顶点 ${p?.vertices?.length} >= ${validGridCount}（块间共享顶点按块各存一份）`)
  const idxMax = Math.max(...(p?.faces ?? []).flat())
  expect(idxMax === p.vertices.length - 1, `面索引上界 ${idxMax} == 顶点数-1（${p.vertices.length - 1}，无越界）`)
  const zz = p.vertices.map((v) => v[2])
  expect(near(Math.min(...zz), dtm.zMin, 1e-3) && near(Math.max(...zz), dtm.zMax, 1e-3),
    `预览高程区间 ${Math.min(...zz).toFixed(2)}~${Math.max(...zz).toFixed(2)} 与元数据一致`)
}

step('10) inside（闭合线内）构网：边界外的点不参与')
let insideID = 0
{
  // 只覆盖网格西半侧（E ≤ 500350）的矩形边界
  const wkt = `POLYGON((499950 3999950, 500350 3999950, 500350 4000750, 499950 4000750, 499950 3999950))`
  const r = await api('POST', '/surface/dtms', {
    code: `M4-DTM-${RUN}-IN`, name: 'M4 验收 DTM（线内）', projectId: PROJECT,
    pointSetId: pointSetId, mode: 'inside', boundaryWkt: wkt,
  })
  insideID = r.data?.dtmId ?? 0
  expect(r.status === 202 && insideID > 0, `POST /surface/dtms (inside) → 202 dtmId=${insideID}`, r.body)

  const deadline = Date.now() + 30000
  let d = null
  while (Date.now() < deadline) {
    d = (await api('GET', `/surface/dtms/${insideID}`)).data
    if (d?.status === 'ready' || d?.status === 'failed') break
    await new Promise((r2) => setTimeout(r2, 400))
  }
  expect(d?.status === 'ready', `线内构网完成 status=${d?.status}`, d)
  expect(d?.faceCount > 0 && d.faceCount < dtm.faceCount,
    `线内面数 ${d?.faceCount} < 散点 ${dtm.faceCount}（边界外点被排除）`)
  expect(d?.buildMethod === 'tin', `构网方式记为 tin（inside 作为参数存 buildParams）`, d?.buildMethod)
  expect(d?.buildParams?.mode === 'inside', `buildParams.mode=${d?.buildParams?.mode}`, d?.buildParams)

  const p = (await api('GET', `/surface/dtms/${insideID}/preview`)).data
  const outside = (p?.vertices ?? []).filter((v) => v[0] < 499950 - 1e-6 || v[0] > 500350 + 1e-6).length
  expect(outside === 0, `预览顶点全部落在边界经度区间内（越界 ${outside} 个）`)
}

step('11) 版本递增 + 删除（软删除后不可见）')
{
  // 同编号重算 → version_no 自增（uq_srf_dtm_code 是 (mine_id, code, version_no) 部分唯一索引）
  const r = await api('POST', '/surface/dtms', {
    code: `M4-DTM-${RUN}`, name: 'M4 验收 DTM（散点·重算）', projectId: PROJECT,
    pointSetId: pointSetId, mode: 'scatter',
  })
  const id3 = r.data?.dtmId ?? 0
  expect(r.status === 202 && id3 > 0, `同编号重算 → 202 dtmId=${id3}`)
  const d3 = (await api('GET', `/surface/dtms/${id3}`)).data
  expect(d3?.versionNo === 2, `新版本 versionNo=${d3?.versionNo}（首版为 1）`, d3?.versionNo)

  const del = await api('DELETE', `/surface/dtms/${id3}`)
  expect(del.status === 200 && del.data?.deleted === true, `DELETE /surface/dtms/:id → 200`)

  // 删除要顺手取消它的在飞任务：旧行为是 worker 对着已删 DTM 构网 → 10001 →
  // 重试到上限 → dead，任务中心里多一条假故障。终态只接受 canceled/succeeded。
  let dtmTask = null
  for (let i = 0; i < 40; i++) {
    dtmTask = (await api('GET', `/tasks/${r.data.taskId}`)).data
    if (['succeeded', 'canceled', 'failed', 'dead'].includes(dtmTask?.status)) break
    await new Promise((res) => setTimeout(res, 250))
  }
  expect(dtmTask?.status === 'canceled' || dtmTask?.status === 'succeeded',
    `构网任务 ${r.data.taskId} 终态 ${dtmTask?.status}（不是 dead/failed）`, dtmTask)
  const gone = await api('GET', `/surface/dtms/${id3}`)
  // 项目既有约定：跨矿/不存在一律 10001 + 400（geo、reserve 同口径，
  // 不区分 403/404 是为了不泄露"别的矿山有没有这条数据"）
  expect(gone.status === 400 && gone.body?.error?.code === 10001,
    `删除后 GET → ${gone.status}/${gone.body?.error?.code}（对外等同不存在）`, gone.body)
  const list = await api('GET', `/surface/dtms?projectId=${PROJECT}`)
  expect((list.data?.items ?? []).every((x) => x.id !== id3), '列表不再包含已删除 DTM')
  const keep = await api('GET', `/surface/dtms/${dtmID}`)
  expect(keep.status === 200 && keep.data?.status === 'ready', `删 v2 不影响 v1（${dtmID} 仍 ready）`)
}

step('12) 异常输入（4xx + 可读原因）')
{
  await expectFail('POST', '/surface/point-sets/import',
    { code: `M4-BAD-${RUN}`, sourceType: 'dxf', fileId }, 'sourceType=dxf 被拒（B-07 才支持）', 400)
  await expectFail('POST', '/surface/point-sets/import',
    { code: `M4-BAD-${RUN}`, sourceType: 'csv' }, 'sourceType=csv 但缺 fileId', 400)
  await expectFail('POST', '/surface/point-sets/import',
    { code: `M4-BAD-${RUN}`, sourceType: 'csv', fileId, dedupeRule: 'median' }, '去重规则非法', 400)
  await expectFail('POST', '/surface/dtms',
    { code: 'M4-DTM-BAD', pointSetId: pointSetId, mode: 'inside' }, 'inside 缺 boundaryWkt', 400)
  await expectFail('POST', '/surface/dtms',
    { code: 'M4-DTM-BAD', pointSetId: 99999999, mode: 'scatter' }, '不存在的点集（10001/400，与 geo 同口径）', 400)
  await expectFail('GET', '/surface/dtms/99999999', undefined, '不存在的 DTM', 400)
  await expectFail('GET', '/surface/mesh-chunks/99999999/payload', undefined, '不存在的分块载荷', 400)
  await expectFail('POST', '/surface/dtms', { code: 'M4-DTM-BAD', pointSetId: pointSetId, mode: 'grid' }, '未知构网方式', 400)

  // 权限档位差异：surface 属 D 包，R-GEO 只有 R 档 → 写接口 403 / 20010，读接口正常。
  // 这条必须验：权限没授到位时，前端只会看到"业务处理失败"，根因在鉴权中间件。
  const ro = tokens.get(READONLY_USER)
  const roWrite = await api('POST', '/surface/dtms', { code: 'M4-DTM-RO', pointSetId: pointSetId, mode: 'scatter' }, ro)
  expect(roWrite.status === 403 && roWrite.body?.error?.code === 20010,
    `${READONLY_USER} 构网 → 403/20010（D 包只有 R 档）`, roWrite.body)
  const roRead = await api('GET', `/surface/dtms/${dtmID}`, undefined, ro)
  expect(roRead.status === 200 && roRead.data?.id === dtmID, `${READONLY_USER} 读 DTM → 200（读权限不受影响）`)

  // 文件里"有列但值非法"必须整批拒（60005 + 行号），不能静默跳过：
  // 列错位/轴向选错时每行都"少一个数字"，静默跳过等于把整份文件吞掉还回 201。
  const bad = await uploadCsv('m4-bad-coord.csv', '点号,编码,E,N,Z\nP1,TIN,500000,,1000\n')
  const badImp = await api('POST', '/surface/point-sets/import', {
    code: `M4-BADC-${RUN}`, sourceType: 'csv', fileId: bad.fileId,
    mapping: { no: '点号', code: '编码', e: 'E', n: 'N', z: 'Z' },
  })
  expect(badImp.status === 400 && badImp.body?.error?.code === 60005,
    `坐标列为空 → 400/60005（不是 10999 内部错误）`, badImp.body)
  expect(String(badImp.body?.error?.detail ?? '').includes('第 2 行'),
    `错误细节带行号：${badImp.body?.error?.detail}`, badImp.body?.error?.detail)
}

step('13) 规模验收：1 万点（计划 B-01 导入 <3s、B-02 建网 <2s）')
{
  // 100×100 规则网 = 10000 点，间距 30 m（约 3 km 见方，接近一个采区的量级）。
  const N = 100
  const big = ['点号,编码,E,N,Z']
  for (let i = 0; i < N; i++) {
    for (let j = 0; j < N; j++) {
      const e = X0 + i * 30
      const n = Y0 + j * 30
      const z = 1000 + 25 * Math.sin(i / 9) + 15 * Math.cos(j / 7)
      big.push(`B${i * N + j},TIN,${e.toFixed(2)},${n.toFixed(2)},${z.toFixed(3)}`)
    }
  }
  const csv = big.join('\n') + '\n'
  const up = await uploadCsv('m4-10k-points.csv', csv)
  expect(up.status === 201 && up.fileId > 0, `上传 1 万点文件（${(csv.length / 1024).toFixed(0)} KB）→ 201`)

  let t = Date.now()
  const imp = await api('POST', '/surface/point-sets/import', {
    code: `M4-BIG-${RUN}`, name: 'M4 规模验收（1 万点）', projectId: PROJECT,
    sourceType: 'csv', fileId: up.fileId,
    mapping: { no: '点号', code: '编码', e: 'E', n: 'N', z: 'Z' },
  })
  const importMs = Date.now() - t
  expect(imp.status === 201 && imp.data?.pointSet?.validCount === N * N,
    `导入 ${N * N} 点 → ${imp.data?.pointSet?.validCount} 个有效点`, imp.body)
  expect(importMs < 3000, `导入耗时 ${importMs} ms < 3000 ms（计划口径）`)

  t = Date.now()
  const b = await api('POST', '/surface/dtms', {
    code: `M4-BIG-DTM-${RUN}`, name: 'M4 规模验收 DTM', projectId: PROJECT,
    pointSetId: imp.data?.pointSet?.id, mode: 'scatter',
  })
  const bigId = b.data?.dtmId ?? 0
  expect(b.status === 202 && bigId > 0, `构网受理 dtmId=${bigId}`)
  let bd = null
  const deadline = Date.now() + 60000
  while (Date.now() < deadline) {
    bd = (await api('GET', `/surface/dtms/${bigId}`)).data
    if (bd?.status === 'ready' || bd?.status === 'failed') break
    await new Promise((r2) => setTimeout(r2, 300))
  }
  const buildMs = Date.now() - t
  const wantFaces = (N - 1) * (N - 1) * 2
  expect(bd?.status === 'ready' && bd?.faceCount === wantFaces,
    `建网完成 type=ready，面数 ${bd?.faceCount} == ${wantFaces}`, { status: bd?.status, faces: bd?.faceCount })
  // 计划口径是"1 万点建网 <2s"，这里含任务排队与异步轮询开销，按 2000 ms 判会更严
  expect(buildMs < 2000, `建网耗时 ${buildMs} ms < 2000 ms（计划口径，含任务调度）`)
  console.log(`  ${C.dim}规模数据：面数 ${bd?.faceCount}，分块 ${bd?.chunkCount}，面积 ${bd?.area?.toFixed(0)} m²${C.reset}`)
}

/* ===== B-04 体积算量（API-131/132/133）===== */

/** 轮询 DTM 直到 ready/failed。 */
async function waitDtmReady(id, timeoutMs = 60000) {
  const deadline = Date.now() + timeoutMs
  let d = null
  while (Date.now() < deadline) {
    d = (await api('GET', `/surface/dtms/${id}`)).data
    if (d?.status === 'ready' || d?.status === 'failed') return d
    await new Promise((r) => setTimeout(r, 300))
  }
  return d
}

/** 轮询任务直到终态。 */
async function waitTaskDone(id, timeoutMs = 120000) {
  const deadline = Date.now() + timeoutMs
  let t = null
  while (Date.now() < deadline) {
    t = (await api('GET', `/tasks/${id}`)).data
    if (t?.status === 'succeeded' || t?.status === 'failed' || t?.status === 'cancelled') return t
    await new Promise((r) => setTimeout(r, 300))
  }
  return t
}

step('14) 造体积算例的两期 DTM（干净规则网，解析值可逐位对账）')
const VOL_AREA = 700 * 700   // 15×15 规则网凸包面积
const VOL_DROP = 5           // 两期高差（常数）
const VOL_WANT_CLIP = VOL_AREA * VOL_DROP
/*
 * 为什么另造两期，而不是复用步骤 11 建的那张 DTM：
 * 那一期的 CSV 里有 3 个与网格角点重合的重复点，dedupeRule=average 会把
 * z、z+7、z+9、z+5 四点平均成 z+5.25；而该角点在这套三角化里只属于 1 个三角，
 * 于是体积凭空多出 5.25 × (50×50/2)/3 = 2187.5 m³ —— 实测 tin 法正是
 * 2452187.5（= 2450000 + 2187.5），格网法 2452165.625，两法互校仅差 0.0009%。
 * 即算法本身没问题，是"被平均过的角点高程"顶着解析值。去重语义留给步骤 5 的
 * 用例；体积算例另用两期干净网，这样 2450000 可以直接按 1e-6 断言。
 */
async function buildCleanDtm(tag, drop) {
  const rows = ['点号,编码,E,N,Z']
  gridPts.forEach((p, k) => {
    rows.push(`V${k + 1},TIN,${p.e.toFixed(3)},${p.n.toFixed(3)},${(p.z - drop).toFixed(3)}`)
  })
  const up = await uploadCsv(`m4-accept-vol-${tag}.csv`, rows.join('\n') + '\n')
  expect(up.status === 201 && up.fileId > 0, `${tag} 期 CSV 上传 fileId=${up.fileId}`)

  const imp = await api('POST', '/surface/point-sets/import', {
    code: `M4-VPS-${tag.toUpperCase()}-${RUN}`,
    name: `M4 体积算例点集（${tag} 期）`,
    projectId: PROJECT,
    sourceType: 'csv',
    fileId: up.fileId,
    mapping: { no: '点号', code: '编码', e: 'E', n: 'N', z: 'Z' },
    dedupeRule: 'first',
    dedupeDist: 0.01,
    zMin: 800,
    zMax: 1200,
  })
  expect(imp.status === 201 && imp.data?.pointSet?.validCount === validGridCount,
    `${tag} 期导入 → 有效点 ${imp.data?.pointSet?.validCount} == ${validGridCount}`, imp.body)

  const br = await api('POST', '/surface/dtms', {
    code: `M4-VDTM-${tag.toUpperCase()}-${RUN}`,
    name: `M4 体积算例 DTM（${tag} 期）`,
    projectId: PROJECT,
    pointSetId: imp.data.pointSet.id,
    mode: 'scatter',
  })
  const id = br.data?.dtmId ?? 0
  expect(br.status === 202 && id > 0, `${tag} 期构网受理 dtmId=${id}`)
  const d = await waitDtmReady(id)
  expect(d?.status === 'ready' && d?.faceCount === (NX - 1) * (NY - 1) * 2,
    `${tag} 期 DTM ready，面数 ${d?.faceCount}`, d)
  return id
}
const volLowerID = await buildCleanDtm('lower', 0)
const volUpperID = await buildCleanDtm('upper', VOL_DROP)

step('15) 三角网法体积（API-131，逐三角棱柱积分）')
let tinVolID = 0
{
  const started = Date.now()
  const r = await api('POST', '/surface/volumes/tin', {
    projectId: PROJECT,
    upperDtmId: volUpperID,
    lowerDtmId: volLowerID,
    minThickness: 0.01,
  })
  expect(r.status === 202 && r.data?.taskId > 0,
    `POST /surface/volumes/tin → 202 taskId=${r.data?.taskId} code=${r.data?.code}`, r.body)
  // 设计 7.3.28 的响应里有 volumeId，但结果表没有 status 列，无法安全预落行；
  // 这里刻意不给 volumeId，改由任务 resultRef 提供（偏离已在 docs/13 登记）。
  expect(r.data?.volumeId === undefined, `202 不返回 volumeId（结果只在成功时落库）`)

  const tk = await waitTaskDone(r.data.taskId)
  expect(tk?.status === 'succeeded', `体积任务 succeeded（${Date.now() - started} ms）`, tk)
  const ref = tk?.resultRef ?? {}
  expect(ref.kind === 'volume' && ref.table === 'srf_volume_result',
    `任务结果指向 srf_volume_result（url=${ref.url}）`, ref)
  tinVolID = ref.id ?? 0
  expect(tinVolID > 0, `resultRef 带 volumeId=${tinVolID}`)

  const v = (await api('GET', `/surface/volumes/${tinVolID}`)).data
  const clip = parseFloat(v?.clipVolume), fill = parseFloat(v?.fillVolume)
  expect(v?.method === 'tin', `方法记为 ${v?.method}`)
  expect(Math.abs(clip - VOL_WANT_CLIP) / VOL_WANT_CLIP < 1e-6,
    `挖方 ${v?.clipVolume} ≈ ${VOL_WANT_CLIP}（${VOL_AREA} m² × ${VOL_DROP} m，容差 1e-6）`, v)
  expect(fill === 0, `填方为 0（新地表整体更低）`)
  expect(Math.abs(parseFloat(v?.netVolume) - (clip - fill)) < 1e-6,
    `净方量 = 挖 − 填 = ${v?.netVolume}（与库生成列同口径）`)
  expect(v?.boundarySource === 'intersection', `边界来源 ${v?.boundarySource}（未指定时取两期交集）`)
  expect(near(v?.boundaryArea ?? 0, VOL_AREA, 1),
    `重叠区面积 ${v?.boundaryArea} == ${VOL_AREA}`, v?.boundaryArea)
  expect(v?.upperDtmVersion === 1 && v?.lowerDtmVersion === 1,
    `结果记录两期版本号 ${v?.upperDtmVersion}/${v?.lowerDtmVersion}`)
}

step('16) 格网法体积 + 分层报量（API-132）')
let gridVolID = 0
{
  const r = await api('POST', '/surface/volumes/grid', {
    projectId: PROJECT,
    upperDtmId: volUpperID,
    lowerDtmId: volLowerID,
    gridSpacing: 5,
    minThickness: 0.01,
    layerDsl: '900 10 1100 ; sum(net_volume)',
  })
  expect(r.status === 202 && r.data?.taskId > 0, `POST /surface/volumes/grid → 202 taskId=${r.data?.taskId}`, r.body)
  const tk = await waitTaskDone(r.data.taskId)
  expect(tk?.status === 'succeeded', `格网法任务 succeeded`, tk)
  gridVolID = tk?.resultRef?.id ?? 0

  const v = (await api('GET', `/surface/volumes/${gridVolID}`)).data
  const clip = parseFloat(v?.clipVolume)
  expect(v?.method === 'grid' && v?.gridSpacing === '5.000', `方法 ${v?.method}，格距 ${v?.gridSpacing}`)
  expect(Math.abs(clip - VOL_WANT_CLIP) / VOL_WANT_CLIP < 1e-6,
    `格网法挖方 ${v?.clipVolume} == ${VOL_WANT_CLIP}（5 m 格距 × 140×140 格，应精确）`, v?.clipVolume)

  // 900~1100 每 10 m 一层 = 20 层
  expect(v?.layers?.length === 20, `分层展开 ${v?.layers?.length} == 20 层`, v?.layers?.length)
  expect(v?.layerSumMatches === true, `layerSumMatches=${v?.layerSumMatches}（Σ层必须等于总方量）`)
  const sumClip = (v?.layers ?? []).reduce((acc, l) => acc + parseFloat(l.clipVolume), 0)
  expect(Math.abs(sumClip - clip) < 1e-3, `Σ层挖方 ${sumClip.toFixed(3)} == 总量 ${clip.toFixed(3)}`)
  expect(v?.layers?.[19]?.isLastClosed === true, `最后一层标记闭区间`)
  expect(v?.layers?.[0]?.layerFrom === '900.000' && v?.layers?.[0]?.layerTo === '910.000',
    `首层区间 ${v?.layers?.[0]?.layerFrom}~${v?.layers?.[0]?.layerTo}`)

  // 两法互校：GET 时查同 pair 的另一种方法结果（不重算）
  expect(v?.crossCheck?.method === 'tin', `互校对象为 tin 法（volumeId=${v?.crossCheck?.volumeId}）`, v?.crossCheck)
  expect(v?.crossCheck?.withinTol === true,
    `两法差 ${v?.crossCheck?.diffPct}% 在 3% 阈值内`, v?.crossCheck)
}

step('17) 体积结果列表与删除')
{
  const list = await api('GET', `/surface/volumes?projectId=${PROJECT}&limit=10`)
  expect(list.status === 200 && (list.data?.items ?? []).length >= 2,
    `GET /surface/volumes → ${list.data?.items?.length} 条`)
  expect(JSON.stringify(list.body).includes('"items":null') === false, '列表未出现 "items":null')

  const del = await api('DELETE', `/surface/volumes/${tinVolID}`)
  expect(del.status === 200 && del.data?.deleted === true, `DELETE /surface/volumes/:id → 200`)
  const gone = await api('GET', `/surface/volumes/${tinVolID}`)
  expect(gone.status === 400 && gone.body?.error?.code === 10001,
    `删除后 GET → ${gone.status}/${gone.body?.error?.code}（项目约定：不存在=10001/400）`)
}

step('18) 体积算量异常输入（7 类）')
{
  await expectFail('POST', '/surface/volumes/tin',
    { upperDtmId: volUpperID, lowerDtmId: volUpperID }, '上下期同一个 DTM', 400)
  await expectFail('POST', '/surface/volumes/tin',
    { upperDtmId: volUpperID, lowerDtmId: volLowerID, gridSpacing: 2 }, '三角网法不接受格距', 400)
  await expectFail('POST', '/surface/volumes/tin',
    { upperDtmId: volUpperID, lowerDtmId: volLowerID, layerDsl: '900 10 1100' }, '三角网法不支持分层', 400)
  await expectFail('POST', '/surface/volumes/grid',
    { upperDtmId: volUpperID, lowerDtmId: volLowerID, gridSpacing: 0.05 }, '格距低于 0.1 m', 400)
  const zeroStep = await expectFail('POST', '/surface/volumes/grid',
    { upperDtmId: volUpperID, lowerDtmId: volLowerID, layerDsl: '900 0 1100' }, '分层步距为 0', 400)
  expect(zeroStep.body?.error?.code === 60008,
    `分层步距为 0 → 400/60008（语义错，受理阶段就拦），实际 ${zeroStep.status}/${zeroStep.body?.error?.code}`, zeroStep.body)
  const noOverlap = await expectFail('POST', '/surface/volumes/grid',
    { upperDtmId: volUpperID, lowerDtmId: volLowerID, boundaryWkt: 'POLYGON((0 0, 10 0, 10 10, 0 10, 0 0))' },
    '计算范围与两期无交集', 400)
  expect(noOverlap.body?.error?.code === 60004,
    `无交集 → 400/60004（受理阶段就拦，不排队等失败），实际 ${noOverlap.status}/${noOverlap.body?.error?.code}`, noOverlap.body)
  await expectFail('POST', '/surface/volumes/grid',
    { upperDtmId: 99999999, lowerDtmId: volLowerID }, '不存在的 DTM', 400)

  const roTok = tokens.get(READONLY_USER)
  const ro = await api('POST', '/surface/volumes/grid',
    { upperDtmId: volUpperID, lowerDtmId: volLowerID }, roTok)
  expect(ro.status === 403 && ro.body?.error?.code === 20010,
    `${READONLY_USER} 调体积计算 → ${ro.status}/${ro.body?.error?.code}（surface:volume:run 只对 C 档开放）`, ro.body)
  const roRead = await api('GET', `/surface/volumes/${gridVolID}`, undefined, roTok)
  expect(roRead.status === 200, `${READONLY_USER} 读体积结果 → 200（读权限不受影响）`)
}

step('19) 构网重算 → 既有体积结果失格（is_valid=false）')
{
  // 同编号重算会生成版本 2、替换图形；基于旧图形算出来的方量必须失格，
  // 否则报表会一直引用一个"看着有效、其实按旧图算"的数字。
  const up = (await api('GET', `/surface/dtms/${volUpperID}`)).data
  const r = await api('POST', '/surface/dtms', {
    code: up.code, name: `${up.name}（重算）`, projectId: PROJECT,
    pointSetId: up.pointSetId, mode: 'scatter',
  })
  const rebuildID = r.data?.dtmId ?? 0
  expect(r.status === 202 && rebuildID > 0, `同编号重算上期 DTM → 202 dtmId=${rebuildID}`)
  const nd = await waitDtmReady(rebuildID)
  expect(nd?.status === 'ready' && nd?.versionNo === 2,
    `重算后的版本号 ${nd?.versionNo}（首版为 1）`, nd)

  const v = (await api('GET', `/surface/volumes/${gridVolID}`)).data
  expect(v?.isValid === false, `体积结果已失格：isValid=${v?.isValid}`, v)
  expect(typeof v?.invalidReason === 'string' && v.invalidReason.length > 0,
    `失格原因：${v?.invalidReason}`)
  const clip = parseFloat(v?.clipVolume)
  expect(Math.abs(clip - VOL_WANT_CLIP) / VOL_WANT_CLIP < 1e-6,
    `失格不改数值（仍为 ${v?.clipVolume}，历史留痕）`)
}

step('20) 三维整网接口（GET /surface/dtms/:id/mesh）')
{
  const detail = (await api('GET', `/surface/dtms/${dtmID}`)).data
  const r = await api('GET', `/surface/dtms/${dtmID}/mesh`)
  expect(r.status === 200, `整网 → 200（实际 ${r.status}）`, r.body)
  const m = r.data ?? {}
  expect(Array.isArray(m.vertices) && m.vertices.length > 0, `顶点数 ${m.vertices?.length}`)
  expect(Array.isArray(m.faces) && m.faces.length > 0, `三角面数 ${m.faces?.length}`)
  expect(m.faces?.length === detail?.faceCount,
    `面数与元数据一致（网格 ${m.faces?.length} / 元数据 ${detail?.faceCount}）`)

  // 索引越界时 three 不报错，只把那个面丢掉——画面上就是"地形少一块"
  let maxIdx = -1
  for (const f of m.faces ?? []) for (const i of f) if (i > maxIdx) maxIdx = i
  expect(maxIdx >= 0 && maxIdx < (m.vertices?.length ?? 0),
    `索引上界 ${maxIdx} < 顶点数 ${m.vertices?.length}`)

  expect(typeof m.zMin === 'number' && typeof m.zMax === 'number' && m.zMax > m.zMin,
    `高程范围 ${m.zMin} ~ ${m.zMax}`)
  // 顶点必须是原始工程坐标：服务端归一化会让"同一份数据在不同页面原点不同"
  expect(Math.abs(m.vertices?.[0]?.[0] ?? 0) > 1000,
    `顶点保留原始坐标（首点 E=${m.vertices?.[0]?.[0]}），归一化由前端做`)

  const tooMany = await expectFail('GET', `/surface/dtms/${dtmID}/mesh?maxFaces=10`, undefined, '面数超限')
  expect(tooMany.body?.error?.code === 60001,
    `面数超限 → 60001，不截断（错误码 ${tooMany.body?.error?.code}）`)

  const badArg = await expectFail('GET', `/surface/dtms/${dtmID}/mesh?maxFaces=abc`, undefined, 'maxFaces 非数字')
  expect(badArg.body?.error?.code === 10001,
    `maxFaces 非数字 → 10001（错误码 ${badArg.body?.error?.code}）`)
}

step('21) 土方平衡求平衡标高（B-05，srf_balance）')
let balID = 0
let balElev = 0
{
  const started = Date.now()
  const r = await api('POST', '/surface/balances', { projectId: PROJECT, dtmId: volLowerID })
  expect(r.status === 202 && r.data?.taskId > 0,
    `POST /surface/balances → 202 taskId=${r.data?.taskId} code=${r.data?.code}`, r.body)
  // 同 B-04：结果表无 status 列，不能预落行，因此 202 不回 balanceId
  expect(r.data?.balanceId === undefined, `202 不返回 balanceId（结果只在成功时落库）`)
  expect(r.data?.targetMode === 'balance', `默认目标模式 ${r.data?.targetMode}`)

  const tk = await waitTaskDone(r.data.taskId)
  expect(tk?.status === 'succeeded', `平衡任务 succeeded（${Date.now() - started} ms）`, tk)
  const ref = tk?.resultRef ?? {}
  expect(ref.kind === 'balance' && ref.table === 'srf_balance',
    `任务结果指向 srf_balance（url=${ref.url}）`, ref)
  balID = ref.id ?? 0
  expect(balID > 0, `resultRef 带 balanceId=${balID}`)

  const v = (await api('GET', `/surface/balances/${balID}`)).data
  const clip = parseFloat(v?.clipVolume), fill = parseFloat(v?.fillVolume)
  balElev = parseFloat(v?.balanceElevation)
  expect(v?.isConverged === true, `已收敛（${v?.iterations} 轮，误差 ${v?.balanceErrorPct}%）`, v)
  expect(v?.iterations > 0 && v?.iterations <= 30, `迭代次数 ${v?.iterations} 在 (0,30] 内`)
  // F-D10 规则②：不允许宣称"完全平衡"，误差必须照样给出且低于容差
  expect(typeof v?.balanceError === 'string' && parseFloat(v.balanceError) >= 0,
    `必须输出平衡误差 ${v?.balanceError}`)
  expect((v?.balanceErrorPct ?? 99) <= 0.5,
    `相对误差 ${v?.balanceErrorPct}% ≤ 容差 0.5%`)
  expect(Math.abs(clip - fill) / Math.max(1, clip + fill) <= 0.005,
    `挖填基本相等（挖 ${v?.clipVolume} / 填 ${v?.fillVolume}）`)
  expect(Math.abs(parseFloat(v?.netVolume) - (clip - fill)) < 1e-6,
    `净方量 = 挖 − 填 = ${v?.netVolume}`)
  // 高程必须落在地形起伏区间内（step 5 的规则网 z = 1000 + 30sin + 20cos → 950~1050）
  expect(balElev > 950 && balElev < 1050, `平衡标高 ${v?.balanceElevation} 落在地形高程区间内`)
  expect(near(v?.boundaryArea ?? 0, VOL_AREA, 1),
    `计算范围面积 ${v?.boundaryArea} == ${VOL_AREA}（未指定范围时取 DTM 边界）`, v?.boundaryArea)
  expect(v?.boundarySource === 'dtm', `范围来源 ${v?.boundarySource}`)
  expect(v?.dtmCode?.length > 0 && v?.dtmVersion === 1,
    `结果可追溯：${v?.dtmCode} v${v?.dtmVersion}`)
  expect(v?.isValid === true, `新结果有效`)
}

step('22) 平衡点真伪自校：标高 ±5 m 必须分别偏填 / 偏挖（指定标高模式）')
{
  // 这一组是"平衡标高是不是真的平衡点"的判据：
  // 平衡点上方必然填多于挖、下方必然挖多于填。单看"挖≈填"抓不到
  // "挖填两列写反"和"标高求反方向"这两类错——它们都能让挖≈填成立。
  const up = balElev + 5
  const down = balElev - 5
  const mk = async (code, elev) => {
    if (!Number.isFinite(elev)) {
      // 上一环失败时基准标高会是 NaN，再发请求只会得到一串"参数缺失"的误报。
      expect(false, `缺少可用的基准标高，跳过 ${code}`)
      return {}
    }
    const r = await api('POST', '/surface/balances', {
      projectId: PROJECT, dtmId: volLowerID, code, targetMode: 'elevation', targetElevation: elev,
    })
    if (!expect(r.status === 202 && r.data?.taskId > 0,
      `targetElevation=${elev.toFixed(3)} → 202 taskId=${r.data?.taskId}`, r.body)) return {}
    const tk = await waitTaskDone(r.data.taskId)
    if (!expect(tk?.status === 'succeeded', `${code} 任务 succeeded`, tk)) return {}
    return (await api('GET', `/surface/balances/${tk?.resultRef?.id}`)).data ?? {}
  }

  const hi = await mk(`M4-BAL-UP-${RUN}`, up)
  const hiClip = parseFloat(hi?.clipVolume), hiFill = parseFloat(hi?.fillVolume)
  expect(hi?.iterations === 0, `指定标高模式不迭代（iterations=${hi?.iterations}）`)
  expect(hiFill > hiClip, `平衡点上方 ${up.toFixed(2)} m 应填多于挖（填 ${hi?.fillVolume} / 挖 ${hi?.clipVolume}）`)
  expect(Math.abs(parseFloat(hi?.balanceElevation) - up) < 1e-3,
    `结果回显 targetElevation=${hi?.balanceElevation}`)

  const lo = await mk(`M4-BAL-DOWN-${RUN}`, down)
  const loClip = parseFloat(lo?.clipVolume), loFill = parseFloat(lo?.fillVolume)
  expect(loClip > loFill, `平衡点下方 ${down.toFixed(2)} m 应挖多于填（挖 ${lo?.clipVolume} / 填 ${lo?.fillVolume}）`)

  // 单调性：标高越高，挖越少、填越多（二分全靠这条，日反了就求不到平衡点）
  expect(hiClip < loClip && hiFill > loFill,
    `挖填随标高单调：挖 ${hi?.clipVolume} < ${lo?.clipVolume}、填 ${hi?.fillVolume} > ${lo?.fillVolume}`)

  // 极端：把设计面抬到地形最高点之上 → 只填不挖
  const above = await mk(`M4-BAL-TOP-${RUN}`, 1200)
  expect(parseFloat(above?.clipVolume) === 0,
    `设计面 1200 m 高于全部地表 → 挖方为 0（实际 ${above?.clipVolume}）`)
  expect(parseFloat(above?.fillVolume) > 0, `填方 ${above?.fillVolume} > 0`)
}

step('23) 土方平衡异常输入（6 类）')
{
  await expectFail('POST', '/surface/balances', { projectId: PROJECT }, '缺 dtmId')
  await expectFail('POST', '/surface/balances',
    { dtmId: volLowerID, targetMode: 'balance', targetElevation: 1000 },
    '求平衡却带 targetElevation')
  await expectFail('POST', '/surface/balances',
    { dtmId: volLowerID, targetMode: 'elevation' }, '指定标高却没给值')
  await expectFail('POST', '/surface/balances',
    { dtmId: volLowerID, tolerance: 1e-12 }, '容差小到双精度分辨不了')
  await expectFail('POST', '/surface/balances',
    { dtmId: volLowerID, targetMode: 'balanced' }, '未知目标模式')
  const outside = await expectFail('POST', '/surface/balances',
    { dtmId: volLowerID, boundaryWkt: 'POLYGON((0 0,10 0,10 10,0 10,0 0))' },
    '范围与 DTM 无重叠')
  expect(outside.body?.error?.code === 60004,
    `无重叠 → 60004（错误码 ${outside.body?.error?.code}）`)
  const missing = await api('GET', '/surface/balances/99999999')
  expect(missing.status === 400 && missing.body?.error?.code === 10001,
    `取不存在的结果 → 400/10001（实际 ${missing.status}/${missing.body?.error?.code}）`)
}

step('24) 构网重算 → 既有平衡结果失格（is_valid=false）')
{
  // 平衡标高是"这块地形的平均值"；地形重算后那个标高不再是平衡点，
  // 留着有效只会让报表继续引用一个按旧图算出来的数。
  const low = (await api('GET', `/surface/dtms/${volLowerID}`)).data
  const r = await api('POST', '/surface/dtms', {
    code: low.code, name: `${low.name}（重算）`, projectId: PROJECT,
    pointSetId: low.pointSetId, mode: 'scatter',
  })
  const rebuildID = r.data?.dtmId ?? 0
  expect(r.status === 202 && rebuildID > 0, `同编号重算 → 202 dtmId=${rebuildID}`)
  const nd = await waitDtmReady(rebuildID)
  expect(nd?.status === 'ready' && nd?.versionNo === 2, `重算后版本号 ${nd?.versionNo}`, nd)

  const v = (await api('GET', `/surface/balances/${balID}`)).data
  expect(v?.isValid === false, `平衡结果已失格：isValid=${v?.isValid}`, v)
  expect(typeof v?.invalidReason === 'string' && v.invalidReason.length > 0,
    `失格原因：${v?.invalidReason}`)
  expect(Math.abs(parseFloat(v?.balanceElevation) - balElev) < 1e-6,
    `失格不改数值（仍为 ${v?.balanceElevation}，历史留痕）`)
}

step('25) 平衡结果权限、列表与删除')
{
  const roTok = tokens.get(READONLY_USER)
  const roWrite = await api('POST', '/surface/balances', { dtmId: volLowerID }, roTok)
  expect(roWrite.status === 403 && roWrite.body?.error?.code === 20010,
    `${READONLY_USER} 求平衡 → 403/20010（D 包只有 R 档）`, roWrite.body)
  const roRead = await api('GET', `/surface/balances/${balID}`, undefined, roTok)
  expect(roRead.status === 200 && roRead.data?.id === balID,
    `${READONLY_USER} 读平衡结果 → 200（读权限不受影响）`)

  const list = await api('GET', `/surface/balances?dtmId=${volLowerID}&limit=10`)
  expect(list.status === 200 && Array.isArray(list.data?.items),
    `GET /surface/balances → ${list.data?.items?.length} 条`)
  expect(list.data?.items?.length >= 1, `至少含刚算的那条`)

  const del = await api('DELETE', `/surface/balances/${balID}`)
  expect(del.status === 200 && del.data?.deleted === true, `DELETE /surface/balances/:id → 200`)
  const gone = await api('GET', `/surface/balances/${balID}`)
  expect(gone.status === 400 && gone.body?.error?.code === 10001,
    `删除后不可见 → 400/10001（实际 ${gone.status}/${gone.body?.error?.code}）`)
}

step('26) 等高线生成 + DXF 导出（B-07）')
{
  const dtm = (await api('GET', `/surface/dtms/${dtmID}`)).data
  const zmin = dtm?.zMin, zmax = dtm?.zMax

  const r = await api('GET', `/surface/dtms/${dtmID}/contours?interval=5&indexEvery=5`)
  expect(r.status === 200, `GET /contours → 200`, r.body)
  const lines = r.data?.lines ?? []
  expect(lines.length > 0, `等高线条数 ${lines.length} > 0`)
  expect(r.data?.interval === 5, `interval 回显 ${r.data?.interval}`)

  // 每条线的高程必须是等高距整数倍（这是"等高线"的定义，不是实现细节）
  const badLevel = lines.filter((l) => Math.abs(l.elevation / 5 - Math.round(l.elevation / 5)) > 1e-9)
  expect(badLevel.length === 0, `所有高程都是 5 的整数倍（异常 ${badLevel.length} 条）`)

  // 高程不能超出地形范围（超了说明层索引算错，会画出"悬空等高线"）
  const outOfRange = lines.filter((l) => zmin != null && (l.elevation < zmin - 1e-6 || l.elevation > zmax + 1e-6))
  expect(outOfRange.length === 0, `高程都在 [${zmin}, ${zmax}] 内（越界 ${outOfRange.length} 条）`)

  // 平面位置必须在 DTM 范围里（半个网格外的等高线说明插值/串线走飞了）
  let outside = 0
  for (const l of lines) {
    for (const p of l.points) {
      if (p[0] < X0 - 60 || p[0] > X0 + (NX - 1) * STEP_M + 60 ||
          p[1] < Y0 - 60 || p[1] > Y0 + (NY - 1) * STEP_M + 60) outside++
    }
  }
  expect(outside === 0, `等高线点都在网格范围内（越界 ${outside} 个）`)

  const closed = lines.filter((l) => l.closed).length
  const idx = lines.filter((l) => l.index).length
  const pts = lines.reduce((a, l) => a + l.points.length, 0)
  expect(idx > 0, `计曲线 ${idx} 条（每 5 条一条）`)
  expect(pts > 50, `总点数 ${pts}（闭合 ${closed} 条）`)

  // ---- DXF ----
  const res = await fetch(`${BASE}/api/v1/surface/dtms/${dtmID}/export/contour-dxf`, {
    method: 'POST',
    headers: { ...headers(), 'Content-Type': 'application/json' },
    body: JSON.stringify({ interval: 5, indexEvery: 5 }),
  })
  const buf = Buffer.from(await res.arrayBuffer())
  expect(res.status === 200, `导出等高线 DXF → 200`, res.status)
  expect((res.headers.get('content-type') || '').includes('dxf'), `Content-Type=${res.headers.get('content-type')}`)
  const cd = res.headers.get('content-disposition') || ''
  expect(cd.includes("filename*=UTF-8''"), `中文文件名走 RFC 5987：${cd.slice(0, 80)}`)

  const text = buf.toString('latin1')
  expect(text.startsWith('0\nSECTION'), 'DXF 以 SECTION 开头')
  expect(text.endsWith('0\nEOF\n'), 'DXF 以 0/EOF 收尾')
  expect(text.includes('AC1009'), 'DXF 版本 AC1009（R12，兼容性最好）')
  expect(text.includes('$EXTMIN') && text.includes('$EXTMAX'), '写了 $EXTMIN/$EXTMAX（否则 CAD 打开停在原点）')
  expect(text.includes('DGX-CONTOUR') && text.includes('DGX-INDEX'), '图层规范：DGX-CONTOUR / DGX-INDEX')
  // 科学计数法是 DXF 的头号杀手
  expect(!/\d[eE][+-]?\d/.test(text), 'DXF 内无科学计数法')

  const polyCount = (text.match(/(^|\n)0\nPOLYLINE\n/g) || []).length
  expect(polyCount === lines.length, `DXF 多段线数 ${polyCount} == 等高线条数 ${lines.length}（${buf.length} 字节）`)
}

step('27) 剖面切线与 DXF 导出（B-07）')
{
  const dtm = (await api('GET', `/surface/dtms/${dtmID}`)).data
  const midN = Y0 + ((NY - 1) * STEP_M) / 2
  const e0 = X0, e1 = X0 + (NX - 1) * STEP_M

  const r = await api('GET', `/surface/dtms/${dtmID}/profile?x1=${e0}&y1=${midN}&x2=${e1}&y2=${midN}`)
  expect(r.status === 200, `GET /profile → 200`, r.body)
  const prof = r.data
  expect(near(prof?.length, e1 - e0, 1e-6), `剖面长 ${prof?.length} == ${e1 - e0}`)
  expect((prof?.points?.length ?? 0) >= 2, `剖面点数 ${prof?.points?.length} >= 2`)
  expect(near(prof.points[0].dist, 0, 1e-6), `首点 dist=${prof.points[0].dist}（应为 0）`)
  expect(near(prof.points[prof.points.length - 1].dist, prof.length, 1e-6),
    `末点 dist=${prof.points[prof.points.length - 1].dist}（应为全长）`)
  // dist 必须单调递增：不单调说明交点排序错了，剖面会自己折回去
  let mono = true
  for (let i = 1; i < prof.points.length; i++) if (prof.points[i].dist < prof.points[i - 1].dist) mono = false
  expect(mono, '剖面点的累计距离单调递增')
  expect(near(prof.outRange, 0, 1e-6), `剖面完全在地形内（超出 ${prof.outRange}）`)
  // 高程必须落在 DTM 高程区间内（留 1 m 容差给抽稀）
  const zOk = prof.points.every((p) => p.z >= dtm.zMin - 1 && p.z <= dtm.zMax + 1)
  expect(zOk, `剖面高程都在 [${dtm.zMin?.toFixed(2)}, ${dtm.zMax?.toFixed(2)}] 内`)

  // ---- 剖面 DXF ----
  const res = await fetch(`${BASE}/api/v1/surface/dtms/${dtmID}/export/section-dxf`, {
    method: 'POST',
    headers: { ...headers(), 'Content-Type': 'application/json' },
    body: JSON.stringify({ x1: e0, y1: midN, x2: e1, y2: midN }),
  })
  const buf = Buffer.from(await res.arrayBuffer())
  expect(res.status === 200, `导出剖面 DXF → 200`, res.status)
  const text = buf.toString('latin1')
  expect(text.startsWith('0\nSECTION') && text.endsWith('0\nEOF\n'), '剖面 DXF 结构完整')
  expect(text.includes('AC1009'), '剖面 DXF 为 R12')
  expect(text.includes('DMX-SURFACE') && text.includes('DMX-GRID') && text.includes('DMX-FRAME'),
    '图层规范：DMX-SURFACE / DMX-GRID / DMX-FRAME')
  expect(!/[\u4e00-\u9fa5]/.test(text), '图内文字全 ASCII（R12 写中文必乱码）')
  // 剖面图是局部坐标：X ∈ [0, length] 量级，绝不能出现 500000 这类工程坐标
  // （混用两套坐标系会让 CAD 的 zoom extents 把剖面压成一条线）
  const xs = [...text.matchAll(/\n10\n(-?\d+(?:\.\d+)?)/g)].map((m) => parseFloat(m[1]))
  const huge = xs.filter((x) => Math.abs(x) > 1e4)
  expect(huge.length === 0, `剖面 DXF 用局部坐标（无工程坐标，异常 ${huge.length} 个）`)

  // ---- 参数校验 ----
  const bad1 = await api('GET', `/surface/dtms/${dtmID}/contours?interval=0`)
  expect(bad1.status >= 400 && bad1.status < 500, `等高距 0 → ${bad1.status}/${bad1.body?.error?.code}`)
  const bad2 = await api('GET', `/surface/dtms/${dtmID}/profile?x1=1&y1=1&x2=1&y2=1`)
  expect(bad2.status >= 400 && bad2.status < 500, `零长剖切线 → ${bad2.status}/${bad2.body?.error?.code}`)

  // ---- 权限：只读账号也能导出（复用 surface:dtm:read） ----
  const roTok = tokens.get(READONLY_USER)
  const ro = await fetch(`${BASE}/api/v1/surface/dtms/${dtmID}/export/contour-dxf`, {
    method: 'POST',
    headers: { 'X-Mine-Id': String(MINE), Authorization: `Bearer ${roTok}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ interval: 5 }),
  })
  expect(ro.status === 200, `${READONLY_USER} 导出等高线 DXF → 200（读权限即可导出）`, ro.status)
}

/* ===== 汇总 ===== */
const total = Date.now() - t0
console.log('')
if (failures === 0) {
  console.log(`${C.green}全部通过${C.reset}（${total} ms）`)
  console.log(`${C.dim}留档：pointSetId=${pointSetId} dtmId=${dtmID} insideDtmId=${insideID} fileId=${fileId}${C.reset}`)
} else {
  console.log(`${C.red}${failures} 项未通过${C.reset}（${total} ms）`)
  process.exit(1)
}
