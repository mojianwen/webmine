/**
 * 从 docs/ 三份流程图解 HTML 提取画板数据，生成 web/src/config/flowBoards.ts。
 *
 * 为什么用生成脚本而不是手抄：节点示意图是几十行手绘 SVG，手抄必然走样；
 * 脚本逐字提取保证与原图一致。docs 文档更新后重跑本脚本即可同步。
 *
 * 用法：node scripts/gen-flow-boards.mjs
 */
import { readFileSync, writeFileSync } from 'node:fs'
import { resolve, dirname } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')

// 数组顺序即页签顺序与默认展示项：三维矿体建模排第一并默认显示
const DOCS = [
  {
    key: 'orebody',
    label: '三维矿体建模',
    file: 'docs/三维矿体建模-图纸报表自动出图-流程图解.html',
    desc: '勘查准备 → 矿体建模 → 出图报表：钻孔入库、剖面连体、块体估算后模板化批量出图。',
  },
  {
    key: 'tunnel',
    label: '巷道测量数字化',
    file: 'docs/巷道测量数字化-储量断面一键出数-流程图解.html',
    desc: '外业采集 → 数字化成图 → 算量出数：断面套绘与储量收方一键出数，成果反哺测量台账。',
  },
  {
    key: 'surface',
    label: '表面模型算量',
    file: 'docs/表面模型算量-流程图解-V2.html',
    desc: '数据准备 → 建模分析 → 算量出图：六节点沿数据链流转，成果反哺地表模型迭代闭环。',
  },
]

function pick(re, text, group = 1) {
  const m = text.match(re)
  if (!m) throw new Error(`未匹配到：${re}`)
  return m[group]
}

function pickAll(re, text) {
  const out = [...text.matchAll(re)]
  if (!out.length) throw new Error(`未匹配到任何：${re}`)
  return out
}

/** 文档里的换行拆成行数组（渲染时用 v-for + <br> 语义等价） */
function toLines(html) {
  return decodeEntities(
    html
      .replace(/<br\s*\/?>/gi, '\n')
      .replace(/<[^>]+>/g, ''),
  )
    .split('\n')
    .map((s) => s.trim())
    .filter(Boolean)
}

/** 原文档是 HTML，文案字段会带实体（如 DIGITIZE &amp; DRAW），TS 数据里必须是明文 */
function decodeEntities(s) {
  return s
    .replaceAll('&amp;', '&')
    .replaceAll('&lt;', '<')
    .replaceAll('&gt;', '>')
    .replaceAll('&quot;', '"')
    .replaceAll('&#39;', "'")
    .replaceAll('&nbsp;', ' ')
}

function parseDoc(html) {
  // 三张阶段卡：cat a/b/c 依次出现（label 内含 <br/>）
  const catBlocks = pickAll(
    /<div class="cat [abc]">([\s\S]*?)<div class="cat-en">(.*?)<\/div>/g,
    html,
  )
  const stages = catBlocks.map((m) => {
    const block = m[1]
    const icon = pick(/<div class="cat-icon">\s*(<svg[\s\S]*?<\/svg>)/, block)
    const label = pick(/<div class="cat-label">([\s\S]*?)<\/div>/, block)
    return { label: toLines(label), en: decodeEntities(m[2].trim()), icon }
  })

  // 六个节点卡：以 badge 结尾定界
  const nodeBlocks = pickAll(
    /<div class="node n\d" style="left:\d+px;top:\d+px;">([\s\S]*?)<span class="badge">\d<\/span>/g,
    html,
  )
  const nodes = nodeBlocks.map((m) => {
    const block = m[1]
    const pic = pick(/(<svg viewBox="0 0 216 112">[\s\S]*?<\/svg>)/, block)
    const title = pick(/<div class="title">(.*?)<\/div>/, block)
    const sub = pick(/<div class="sub">([\s\S]*?)<\/div>/, block)
    return { title: decodeEntities(title.trim()), sub: toLines(sub), pic }
  })
  if (nodes.length !== 6) throw new Error(`节点数 ${nodes.length} ≠ 6`)

  // 三个成果盒：以 a-tag 结尾定界
  const artifactBlocks = pickAll(
    /<div class="artifact k\d" style="left:\d+px;top:\d+px;">([\s\S]*?)<span class="a-tag">(.*?)<\/span>/g,
    html,
  )
  const artifacts = artifactBlocks.map((m) => {
    const block = m[1]
    const icon = pick(/<div class="a-icon">\s*(<svg[\s\S]*?<\/svg>)/, block)
    const title = pick(/<div class="a-title">(.*?)<\/div>/, block)
    const sub = pick(/<div class="a-sub">(.*?)<\/div>/, block)
    return {
      title: decodeEntities(title.trim()),
      sub: decodeEntities(sub.trim()),
      tag: decodeEntities(m[2].trim()),
      icon,
    }
  })
  if (artifacts.length !== 3) throw new Error(`成果盒数 ${artifacts.length} ≠ 3`)

  const feedback = decodeEntities(pick(/<div class="feedback-tag">(.*?)<\/div>/, html).trim())
  return { stages, nodes, artifacts, feedback }
}

const boards = DOCS.map((doc) => {
  const html = readFileSync(resolve(root, doc.file), 'utf8')
  const parsed = parseDoc(html)
  return { key: doc.key, label: doc.label, desc: doc.desc, ...parsed }
})

const out = `/**
 * 业务流程图解画板数据 —— 由 scripts/gen-flow-boards.mjs 从 docs/ 三份流程图解
 * HTML 逐字提取生成，**不要手改**；文档更新后重跑脚本同步。
 *
 * 三份文档画板同构：三阶段（左卡）× 每阶段两节点 × 每阶段一个成果盒，
 * 连线拓扑一致，差异只有文案与节点示意图（pic/icon 为原图 SVG 原文）。
 */

export interface FlowStage {
  /** 阶段名（原图两行排版） */
  label: string[]
  en: string
  /** 阶段图标（原图 SVG） */
  icon: string
}

export interface FlowNode {
  title: string
  /** 说明（原图最多两行） */
  sub: string[]
  /** 节点示意图（原图 SVG，viewBox 216x112） */
  pic: string
}

export interface FlowArtifact {
  title: string
  sub: string
  tag: string
  icon: string
}

export interface FlowBoardData {
  key: string
  label: string
  desc: string
  feedback: string
  stages: FlowStage[]
  nodes: FlowNode[]
  artifacts: FlowArtifact[]
}

export const flowBoards: FlowBoardData[] = ${JSON.stringify(boards, null, 2)}
`

const target = resolve(root, 'web/src/config/flowBoards.ts')
writeFileSync(target, out, 'utf8')
console.log(`OK -> ${target} (${out.length} chars)`)
