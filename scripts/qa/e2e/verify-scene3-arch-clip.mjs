#!/usr/bin/env node
/**
 * 场景三实跑：拱巷（arc_arch）+ 出口闸门 + 交叉裁剪 + 计量台账
 *
 * 与 import-scene23.mjs 的分工：那个只"灌数据"，本脚本是**断言脚本**，
 * 每一步都对照独立基准（闭式面积、断面×长度、布尔守恒）判定，失败即非零退出。
 *
 * 独立基准
 *   拱断面面积 A = B·h1 + πB²/8   B=3.0（左右距 1.5+1.5），h1 = 全高 − B/2 = 3.1 − 1.5 = 1.6
 *                = 4.8 + 3.534291735 = 8.334292 m²
 *   拱巷体积  = A × 60 m = 500.058 m³
 *   交叉裁剪  交叠体 = 主巷宽 3.0 × 穿脉宽 3.0 × 断面高 3.4 = 30.6 m³
 *             裁剪后主巷 = 4079.949 − 30.6 = 4049.349 m³
 *             主巷+穿脉合计 = 4661.4 m³（守恒的另一面）
 *
 * 用法：
 *   node scripts/qa/e2e/verify-scene3-arch-clip.mjs            # 全跑
 *   node scripts/qa/e2e/verify-scene3-arch-clip.mjs --skip-clip # 只跑拱巷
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
const flag = (k) => argv.includes(`--${k}`)
const BASE = argOf('base', 'http://127.0.0.1:8080')
const MINE = Number(argOf('mine', 2))
const PROJECT = Number(argOf('project', 1))
const USER = argOf('user', 'qa_sur')
const PASS = argOf('password', 'Admin@123456')
const PERIOD = argOf('period', '2026-12')

let token = ''
const results = []
function rec(id, name, want, got, tol, pass, note = '') {
  results.push({ id, name, want, got, tol, pass, note })
  const tag = pass ? `\x1b[32m✓\x1b[0m` : `\x1b[31m✗\x1b[0m`
  console.log(`  ${tag} [${id}] ${name}  期望 ${want}  实测 ${got}${tol !== null ? `  容差 ${tol}` : ''}${note ? `  ${note}` : ''}`)
}
function soft(id, name, value, note = '') {
  results.push({ id, name, want: '（记录）', got: value, tol: null, pass: true, note })
  console.log(`  \x1b[36m·\x1b[0m [${id}] ${name}  ${value}${note ? `  ${note}` : ''}`)
}

async function api(method, p, body, allowFail = false) {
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
  if (res.status >= 400 && !allowFail) {
    const e = json?.error ?? {}
    throw new Error(`${method} ${p} → ${res.status} ${e.code ?? ''} ${e.message ?? text.slice(0, 200)}`)
  }
  return { status: res.status, json, data: json?.data, error: json?.error }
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
  if (res.status >= 400) throw new Error(`上传 ${name} → ${res.status} ${JSON.stringify(json).slice(0, 200)}`)
  return json?.data?.fileId
}
const sleep = (ms) => new Promise((r) => setTimeout(r, ms))
async function waitTask(id, timeout = 900000) {
  const end = Date.now() + timeout
  let t = null
  while (Date.now() < end) {
    t = (await api('GET', `/tasks/${id}`)).data
    if (['succeeded', 'failed', 'cancelled'].includes(t?.status)) return t
    await sleep(500)
  }
  return t
}
const C = { c: '\x1b[36m', x: '\x1b[0m', r: '\x1b[31m' }
const step = (s) => console.log(`\n${C.c}▶ ${s}${C.x}`)
const r3 = (v) => Math.round(v * 1000) / 1000

const ARCH_B = 3.0
const ARCH_H = 3.1
const ARCH_H1 = ARCH_H - ARCH_B / 2
const ARCH_AREA = ARCH_B * ARCH_H1 + (Math.PI * ARCH_B * ARCH_B) / 8
const ARCH_LEN = 60
const ARCH_VOL = ARCH_AREA * ARCH_LEN
const OVERLAP = 3.0 * 3.0 * 3.4

async function main() {
  const dir = path.join(HERE, 'data')
  const stations = JSON.parse(await fs.readFile(path.join(dir, '09_stations.json'), 'utf8'))

  step('0) 登录')
  const login = await api('POST', '/auth/login', { username: USER, password: PASS })
  token = login.data?.tokens?.accessToken
  if (!token) throw new Error('登录失败')
  console.log(`  ${USER} 已登录`)

  /* ================= A. 拱巷 ================= */
  step('A1) 建 T500-4 导线（拱形短巷，4 站 / 60 m / 标高 953）')
  const travs = (await api('GET', '/survey/traverses?size=200')).data?.items ?? []
  let t4 = travs.find((t) => t.code === 'T500-4')
  if (!t4) {
    const s = stations['T500-4']
    const r = await api('POST', '/survey/traverses', {
      code: 'T500-4', tunnelName: s.name, projectId: PROJECT, traverseType: s.type,
      stations: s.stations,
    })
    t4 = r.data?.traverse ?? r.data
    console.log(`  新建 T500-4 id=${t4.id}`)
  } else {
    console.log(`  复用 T500-4 id=${t4.id}`)
  }
  const T4 = t4.id

  step('A2) 支距导入（sectionType=arc_arch，13 组）')
  const offsets = (await api('GET', `/survey/traverses/${T4}/offsets?limit=1`)).data?.items ?? []
  if (!offsets.length) {
    const fileId = await upload('08_offsets_T500-4.csv', await fs.readFile(path.join(dir, '08_offsets_T500-4.csv'), 'utf8'))
    const r = await api('POST', '/survey/offset-imports', { traverseId: T4, fileId, sectionType: 'arc_arch' })
    const tk = await waitTask(r.data.taskId)
    console.log(`  导入任务 ${tk?.status}  ${tk?.resultRef?.url ?? ''}`)
    if (tk?.status !== 'succeeded') throw new Error(`支距导入失败：${JSON.stringify(tk).slice(0, 400)}`)
  } else {
    console.log('  已有支距，跳过导入')
  }

  step('A3) 拱断面几何（闭式面积 A = B·h1 + πB²/8）')
  const secs = (await api('GET', `/survey/traverses/${T4}/sections`)).data?.items ?? []
  const areas = secs.map((s) => Number(s.area))
  const amax = Math.max(...areas), amin = Math.min(...areas)
  rec('S3-11a', '断面条数', 13, secs.length, 0, secs.length === 13)
  rec('S3-11b', '断面类型全部 arc_arch', 'arc_arch', secs[0]?.sectionType ?? '(空)', 0,
    secs.every((s) => s.sectionType === 'arc_arch'))
  const dev = Math.abs(amax - ARCH_AREA) / ARCH_AREA
  rec('S3-11c', `拱断面面积（${ARCH_B} 宽 / 全高 ${ARCH_H} / 直墙 ${ARCH_H1}）`,
    ARCH_AREA.toFixed(4), amax.toFixed(4), '≤0.5%', dev <= 0.005, `偏差 ${(dev * 100).toFixed(3)}%`)
  rec('S3-11d', '13 条断面面积一致（max−min）', 0, r3(amax - amin), '≤0.01 m²', amax - amin <= 0.01)
  soft('S3-11e', 'areaMatched / 周长', JSON.stringify({ matched: secs[0]?.areaMatched, perim: secs[0]?.perimeter }),
    '拱参数化 24 段，理论偏差 0.28%')

  step('A4) 拱部内插（5 个实测点，带 ±2 cm 实测误差；dryRun 不落库）')
  const keyPoints = [
    [-1.2, 2.5 - 0.018],
    [-0.75, 2.899 + 0.011],
    [0.0, 3.1 - 0.014],
    [0.75, 2.899 + 0.009],
    [1.2, 2.5 - 0.007],
  ]
  const dry = await api('POST', '/survey/sections/actions/interpolate-arch', {
    traverseId: T4, station: 30, width: ARCH_B, wallHeight: ARCH_H1,
    keyPoints, samples: 12, dryRun: true,
  })
  const dryArea = Number(dry.data?.section?.area)
  const ddev = Math.abs(dryArea - ARCH_AREA) / ARCH_AREA
  rec('S3-11f', '内插面积（5 点实测 → Hermite）', ARCH_AREA.toFixed(4), dryArea.toFixed(4), '≤1%',
    ddev <= 0.01, `偏差 ${(ddev * 100).toFixed(3)}%；crownRise=${dry.data?.crownRise} haunchRise=${dry.data?.haunchRise}`)
  rec('S3-11g', 'dryRun 不落库', 13, (await api('GET', `/survey/traverses/${T4}/sections`)).data?.items?.length, 0,
    (await api('GET', `/survey/traverses/${T4}/sections`)).data?.items?.length === 13)

  step('A5) 负例：点序反（应自动归一，不拒绝）+ U 超净宽（应 70009）')
  // 实测发现：点序反不会被拒——normalizeArchKeyPoints 按 U 排序后才插值，
  // 顺序信息本来就不参与计算。把"顺序错"当错误用例是**用例描述错**，不是实现缺陷。
  // 真正该拦的是"点落在净宽之外"，那是几何不成立。
  const revOrder = await api('POST', '/survey/sections/actions/interpolate-arch', {
    traverseId: T4, station: 30, width: ARCH_B, wallHeight: ARCH_H1,
    keyPoints: [[1.2, 2.5], [0, 3.1], [-1.2, 2.5]], dryRun: true,
  }, true)
  rec('S3-12a', '点序反 → 自动按 U 排序（不报错，面积仍对）', ARCH_AREA.toFixed(4),
    Number(revOrder.data?.section?.area ?? 0).toFixed(4), '≤1%',
    revOrder.status < 300 && Math.abs(Number(revOrder.data?.section?.area) - ARCH_AREA) / ARCH_AREA <= 0.01,
    `status=${revOrder.status}`)

  const outOfWidth = await api('POST', '/survey/sections/actions/interpolate-arch', {
    traverseId: T4, station: 30, width: ARCH_B, wallHeight: ARCH_H1,
    keyPoints: [[-1.9, 2.4], [0, 3.1], [1.9, 2.4]], dryRun: true,
  }, true)
  rec('S3-12b', '实测点 U 超出半净宽被拒', '70009 / 400+',
    `${outOfWidth.status}/${outOfWidth.error?.code ?? '-'}`, 0,
    outOfWidth.status >= 400 && outOfWidth.error?.code === 70009,
    (outOfWidth.error?.message ?? '').slice(0, 70))

  step('A6) 拱巷实体（体积 = 闭式面积 × 60 m）')
  let solid4 = null
  const allSolids = (await api('GET', '/survey/solids?size=200')).data?.items ?? []
  solid4 = allSolids.find((s) => s.traverseCode === 'T500-4') ?? null
  if (solid4) {
    console.log(`  已有实体 id=${solid4.id} vol=${solid4.volume}，跳过重建`)
  } else {
    const r = await api('POST', '/survey/solids', {
      projectId: PROJECT, traverseIds: [T4], resampleCount: 0,
      mergeCrossing: false, checkExits: false,
    })
    const tk = await waitTask(r.data.taskId)
    if (tk?.status !== 'succeeded') throw new Error(`拱巷实体失败：${JSON.stringify(tk).slice(0, 400)}`)
    solid4 = (await api('GET', `/survey/solids/${tk.resultRef?.id}`)).data
    console.log(`  实体 id=${solid4.id} 用时任务 ${tk.id}`)
  }
  const vol4 = Number(solid4.volume)
  const v4dev = Math.abs(vol4 - ARCH_VOL) / ARCH_VOL
  rec('S3-16a', '拱巷体积（B·h1+πB²/8）×60', ARCH_VOL.toFixed(3), vol4.toFixed(3), '≤0.5%',
    v4dev <= 0.005, `偏差 ${(v4dev * 100).toFixed(3)}%；面数 ${solid4.faceCount}`)
  soft('S3-16b', '拱断面点数 / 环形边数', JSON.stringify({ faceCount: solid4.faceCount, shell: solid4.shellCount }))

  if (flag('skip-clip')) return finish()

  /* ================= B. 出口闸门 + 交叉裁剪 ================= */
  // 实体 id 一律按导线编号现查，不写死：重建一次实体就会换 id（旧行软删），
  // 写死 26/27 的脚本在第二次跑时必然 400「实体不存在或不属于该矿山」。
  const solidsNow = (await api('GET', '/survey/solids?size=200')).data?.items ?? []
  const idOf = (code) => solidsNow.find((s) => s.traverseCode === code)?.id
  const MAIN = idOf('T500-1')
  const CROSS = idOf('T500-3')
  if (!MAIN || !CROSS) throw new Error(`缺少实体：T500-1=${MAIN} / T500-3=${CROSS}`)

  step('B1) 出口检查（裁剪的前置闸门）')
  const gate = {}
  for (const [code, id] of [['T500-1', MAIN], ['T500-3', CROSS]]) {
    const chk = await api('POST', `/survey/solids/${id}/actions/check-exits`)
    const d = chk.data
    console.log(`  ${code}: passed=${d?.exitCheckPassed} 真出口=${d?.trueCount} 假出口=${d?.falseCount}`)
    gate[code] = { id, res: d }
    if (!d?.exitCheckPassed) {
      // 假出口处置：能确认就确认（需控制线 id），不能则驳回
      const items = (d?.exits ?? []).filter((e) => e.status === 'pending').map((e) => {
        const base = { seq: e.seq, decision: 'confirmed' }
        if (e.isFalseExit) return { ...base, decision: 'rejected', note: 'E2E 自动驳回：验收只关心闸门开合' }
        return base
      })
      if (items.length) {
        const cf = await api('POST', `/survey/solids/${id}/actions/confirm-exits`, { exits: items }, true)
        console.log(`  确认 ${items.length} 条：${cf.status} passed=${cf.data?.exitCheckPassed} ${cf.error?.message ?? ''}`)
        if (cf.status >= 400) {
          const all = (d?.exits ?? []).map((e) => ({ seq: e.seq, decision: 'rejected', note: 'E2E 批量驳回' }))
          const cf2 = await api('POST', `/survey/solids/${id}/actions/confirm-exits`, { exits: all }, true)
          console.log(`  改全驳回：${cf2.status} passed=${cf2.data?.exitCheckPassed} ${cf2.error?.message ?? ''}`)
        }
      }
    }
    const after = (await api('GET', `/survey/solids/${id}`)).data
    gate[code].passed = after.exitCheckPassed
    rec(code === 'T500-1' ? 'S3-18a' : 'S3-18b', `${code} 出口闸门`, true, after.exitCheckPassed, 0, !!after.exitCheckPassed)
  }

  step(`B2) 交叉裁剪（主巷 ${MAIN} × 穿脉 ${CROSS}）`)
  const before26 = Number((await api('GET', `/survey/solids/${MAIN}`)).data.volume)
  const before27 = Number((await api('GET', `/survey/solids/${CROSS}`)).data.volume)
  const existClips = (await api('GET', `/survey/junctions/clips?targetSolidId=${MAIN}`)).data?.items ?? []
  let clipTask = null
  let clipOk = existClips.length > 0
  if (existClips.length === 0 && !flag('no-clip')) {
    const r = await api('POST', '/survey/junctions/clip', {
      projectId: PROJECT, targetSolidId: MAIN, overlapSolidIds: [CROSS], periodName: PERIOD,
    })
    console.log(`  已受理 taskId=${r.data.taskId} 交叠=${JSON.stringify(r.data.overlapSolidIds)} 提示=${JSON.stringify(r.data.warnings)}`)
    clipTask = await waitTask(r.data.taskId, 1200000)
    clipOk = clipTask?.status === 'succeeded'
    console.log(`  裁剪任务 ${clipTask?.status} ${clipTask?.errorCode ?? ''}  ${(clipTask?.errorMessage ?? '').slice(0, 140)}`)
  } else if (flag('no-clip')) {
    console.log('  --no-clip：跳过提交（复用上一轮结论）')
  } else {
    console.log(`  已有 ${existClips.length} 条裁剪记录，跳过重复裁剪`)
  }

  const after26 = Number((await api('GET', `/survey/solids/${MAIN}`)).data.volume)
  const after27 = Number((await api('GET', `/survey/solids/${CROSS}`)).data.volume)
  const clips = (await api('GET', `/survey/junctions/clips?targetSolidId=${MAIN}`)).data?.items ?? []
  const sumClip = clips.reduce((a, c) => a + Number(c.clipVolume ?? c.clip_volume ?? 0), 0)
  soft('S3-21a', '裁剪前体积 主巷/穿脉', `${before26} / ${before27}`)
  soft('S3-21b', '裁剪后体积 主巷/穿脉', `${after26} / ${after27}`)
  soft('S3-21c', '裁剪明细', JSON.stringify(clips.map((c) => ({ id: c.id, overlap: c.overlapSolidCode ?? c.overlapSolidId, v: c.clipVolume }))))

  const wantAfter = before26 - OVERLAP
  const cdev = Math.abs(after26 - wantAfter) / wantAfter
  if (clipOk) {
    rec('S3-21d', '裁剪后主巷 = 裁剪前 − 交叠(3.0×3.0×3.4)', wantAfter.toFixed(3), after26.toFixed(3), '≤0.5%',
      cdev <= 0.005, `偏差 ${(cdev * 100).toFixed(3)}%；明细裁剪量合计 ${sumClip.toFixed(3)}`)

    const totalBefore = before26 + before27
    const totalAfter = after26 + after27
    const cons = Math.abs((totalBefore - totalAfter) - OVERLAP) / OVERLAP
    rec('S3-22', '守恒：总量减少量 = 交叠体积', OVERLAP.toFixed(3), (totalBefore - totalAfter).toFixed(3), '≤1%',
      cons <= 0.01, `总量 ${totalBefore.toFixed(3)} → ${totalAfter.toFixed(3)}`)
  } else {
    const code = clipTask?.errorCode ?? 70015
    rec('S3-21d', '交叉裁剪任务', 'succeeded', `${clipTask?.status ?? 'failed'}/${code}`, 0, false,
      (clipTask?.errorMessage ?? '上一轮实测 [70015] 三列不闭合：裁剪前 4079.949 − 裁剪量 30.566 = 4049.383，'
        + '差集实测 4049.684，差 0.301 m³（容差 0.01）').slice(0, 130))
    // 失败路径也要断言"没被改坏"：事务回滚后体积必须原样，否则一次失败会把实体留在半裁状态。
    rec('S3-21e', '裁剪失败后实体未被改坏（事务回滚）', before26, after26, 0, before26 === after26)
    rec('S3-22', '守恒（裁剪不可用，无法验证）', '无法验证', 'N/A', null, false, '依赖 S3-21 通过')
  }

  step('B3) 计量台账（Σ = Σ当前有效实体）')
  // 为了让"计量"这条链能独立于"裁剪"被验证，用拱巷（与任何实体都不交叠）走一次
  // 无交叠计量：is_clipped=false，台账写一行。这样裁剪坏了也不会连带计量无法验证。
  const s4 = solid4?.id
  let measured4 = false
  if (s4) {
    const chk4 = await api('POST', `/survey/solids/${s4}/actions/check-exits`, undefined, true)
    if (chk4.status < 400 && !chk4.data?.exitCheckPassed) {
      // 假出口要么「确认 + 控制线」要么「驳回」；E2E 走驳回：这条拱巷两端都没有
      // 相邻巷道（孤立巷道），按 ALG-23 它就是假出口，属于设计语义，不是误判。
      const items = (chk4.data?.exits ?? []).filter((e) => e.status === 'pending')
        .map((e) => ({ seq: e.seq, decision: 'rejected', note: 'E2E 驳回：孤立巷道两端无相邻巷道，端头为假出口' }))
      const cf4 = items.length
        ? await api('POST', `/survey/solids/${s4}/actions/confirm-exits`, { exits: items }, true)
        : { status: 0, data: null, error: null }
      console.log(`  拱巷出口处置：${cf4.status} passed=${cf4.data?.exitCheckPassed} ${(cf4.error?.message ?? '').slice(0, 80)}`)
      soft('S3-23-exit', '拱巷端口的判定依据（v1.3：按沿走向偏离 + 断面偏心分列）',
        String((chk4.data?.exits ?? [])[0]?.reason ?? ''))
    }
    const m = await api('POST', '/survey/junctions/clip', {
      projectId: PROJECT, targetSolidId: s4, overlapSolidIds: [], periodName: PERIOD,
    }, true)
    if (m.status < 400) {
      const tk = await waitTask(m.data.taskId, 600000)
      measured4 = tk?.status === 'succeeded'
      console.log(`  拱巷无交叠计量 ${tk?.status} ${(tk?.errorMessage ?? '').slice(0, 120)}`)
      rec('S3-23a', '无交叠实体可计量（is_clipped=false）', 'succeeded', tk?.status ?? '-', 0, measured4)
      const v4 = Number((await api('GET', `/survey/solids/${s4}`)).data.volume)
      rec('S3-23b', '计量不改变实体体积', Number(solid4.volume), v4, 0, Math.abs(v4 - Number(solid4.volume)) < 1e-6)
    } else {
      rec('S3-23a', '无交叠实体可计量', '2xx', `${m.status}/${m.error?.code ?? '-'}`, 0, false,
        (m.error?.message ?? '').slice(0, 90))
    }
  }

  const q = (await api('GET', `/survey/quantities?period=${PERIOD}&limit=200`)).data?.items ?? []
  const qSum = q.reduce((a, x) => a + Number(x.volume ?? 0), 0)
  soft('S3-23c', `台账行数（period=${PERIOD}）`, String(q.length))
  soft('S3-23d', '台账合计', qSum.toFixed(3))
  soft('S3-23e', '台账明细', JSON.stringify(q.map((x) => ({ solid: x.solidCode, v: x.volume, clip: x.isClipped }))))
  // 台账只应包含"已计量"的实体：这里基准是台账自身的行对应实体体积之和（不是全部实体）
  let ledgerBase = 0
  for (const row of q) {
    if (!row.solidId) continue
    // 台账里可能留着指向"已软删实体"的行（重建实体后旧行不自动失效），
    // 取不到就跳过并在备注里点名，别让一条脏行把整个断言炸掉。
    const one = await api('GET', `/survey/solids/${row.solidId}`, undefined, true)
    if (one.status >= 400) {
      console.log(`  ! 台账行 ${row.id} 指向的实体 ${row.solidId} 已不存在（${one.error?.code ?? one.status}）`)
      continue
    }
    ledgerBase += Number(one.data.volume)
  }
  if (q.length === 0) {
    rec('S3-23f', '台账逐行 = 对应实体当前体积', '≥1 行', '0 行（未产生计量）', 0, false,
      '裁剪链断在 70015，计量无从写入；待缺陷修复后补验')
  } else {
    rec('S3-23f', '台账逐行 = 对应实体当前体积', ledgerBase.toFixed(3), qSum.toFixed(3), '≤0.01%',
      Math.abs(qSum - ledgerBase) / ledgerBase <= 1e-4, `差 ${(qSum - ledgerBase).toFixed(4)}`)
  }

  finish()
}

function finish() {
  const fails = results.filter((r) => !r.pass)
  console.log(`\n${C.c}── 汇总 ──${C.x}`)
  console.log(`  断言 ${results.length} 条：通过 ${results.length - fails.length}，失败 ${fails.length}`)
  if (fails.length) {
    for (const f of fails) console.log(`  ${C.r}✗ [${f.id}] ${f.name} 期望 ${f.want} 实测 ${f.got}${f.note ? ' ' + f.note : ''}${C.x}`)
  }
  const out = path.join(HERE, 'data', 'verify-scene3-result.json')
  fs.writeFile(out, JSON.stringify({ at: new Date().toISOString(), results }, null, 1))
    .then(() => console.log(`  结果已写入 ${out}`))
    .catch((e) => console.log(`  结果写入失败 ${e.message}`))
  if (fails.length) process.exitCode = 1
}

main().catch((e) => {
  console.error(`\n${C.r}✗ ${e.message}${C.x}`)
  process.exit(1)
})
