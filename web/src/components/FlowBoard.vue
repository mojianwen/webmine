<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import type { FlowBoardData } from '../config/flowBoards'
/**
 * 业务流程画板（原生编码渲染，替代原 iframe 方案）：
 * - 三阶段行 × [阶段卡 | 节点×2 | 成果盒]，CSS Grid 流式布局，
 *   数据来自 flowBoards.ts，与 docs/ 原图逐字一致；
 * - 连线不写死坐标：挂载/尺寸变化时实测各卡片位置，动态生成 SVG
 *   虚线路径（行内横箭头、跨行转折箭头、成果反哺闭环）。坐标原点取
 *   SVG 层自身矩形——画板带内边距后，用画板外框作原点会让连线整体偏移；
 * - 整体缩放：.stage 宽高同时取画板可用区的 80%（等比，卡片不会被压扁），
 *   画板 padding 保证图形与四周 ≥60px 呼吸空间；行高上限 141px = 176×0.8，
 *   字号/图标/徽标/间距/线宽同比 ×0.8。分辨率变化时按同一规则缩放；
 * - 高度自适应（矮视口兜底）：画板设为 size 容器，尺寸与字号用 cqh +
 *   clamp 取值，空间不足时整体压缩；卡片内图区不足时自动收起、退化为
 *   纯文字卡（带序号前缀），任何视口都不出滚动条、不裁切内容。
 *   所有内嵌 SVG 均带 viewBox，按 meet 等比缩放，不拉伸不变形。
 */
const props = defineProps<{ data: FlowBoardData }>()

const ROW_THEMES = ['teal', 'purple', 'blue'] as const
const STAGE_NUMS = ['一', '二', '三'] as const

/** 箭头 marker 填充色（与行主题一致） */
const MARKER_FILL: Record<string, string> = {
  teal: '#0e8f9b',
  purple: '#8b5fc9',
  blue: '#2f6fd6',
  green: '#2ba05a',
}

const boardRef = ref<HTMLElement | null>(null)
const linksRef = ref<SVGSVGElement | null>(null)
/**
 * 矮画板退让：画板高度不足 440px 时，60px 内边距 + 80% 舞台会把卡片压到
 * 40px 以下（文字必然裁切）。此时自动放宽留白、放大舞台，保证内容可读。
 */
const compact = ref(false)
const COMPACT_THRESHOLD = 440
const catEls = ref<HTMLElement[]>([])
const nodeEls = ref<HTMLElement[]>([])
const artifactEls = ref<HTMLElement[]>([])
const pillRef = ref<HTMLElement | null>(null)

interface FlowPath {
  d: string
  theme: (typeof ROW_THEMES)[number] | 'green'
}

const paths = ref<FlowPath[]>([])

function setCatEl(el: unknown, i: number) {
  if (el instanceof HTMLElement) catEls.value[i] = el
}
function setNodeEl(el: unknown, i: number) {
  if (el instanceof HTMLElement) nodeEls.value[i] = el
}
function setArtifactEl(el: unknown, i: number) {
  if (el instanceof HTMLElement) artifactEls.value[i] = el
}

/** 相对连线层的卡片矩形（含中心点） */
interface Rect {
  l: number
  t: number
  r: number
  b: number
  cx: number
  cy: number
}

function measure(el: HTMLElement | undefined, origin: DOMRect): Rect | null {
  if (!el) return null
  const r = el.getBoundingClientRect()
  if (!r.width || !r.height) return null
  return {
    l: r.left - origin.left,
    t: r.top - origin.top,
    r: r.right - origin.left,
    b: r.bottom - origin.top,
    cx: r.left - origin.left + r.width / 2,
    cy: r.top - origin.top + r.height / 2,
  }
}

function computePaths() {
  const svg = linksRef.value
  if (!svg) return
  const b = svg.getBoundingClientRect()
  if (!b.width || !b.height) return

  const out: FlowPath[] = []
  for (let i = 0; i < 3; i++) {
    const n1 = measure(nodeEls.value[i * 2], b)
    const n2 = measure(nodeEls.value[i * 2 + 1], b)
    const a = measure(artifactEls.value[i], b)
    if (!n1 || !n2 || !a) return
    const theme = ROW_THEMES[i]!
    // 行内：节点→节点、节点→成果盒
    out.push({ d: `M${r(n1.r)},${r(n1.cy)} H${r(n2.l - 3)}`, theme })
    out.push({ d: `M${r(n2.r)},${r(n2.cy)} H${r(a.l - 3)}`, theme })
    // 跨行：本行末节点底部 → 下折 → 平移 → 上折进入下一行首节点顶部
    if (i < 2) {
      const n3 = measure(nodeEls.value[(i + 1) * 2], b)
      if (!n3) return
      const midY = (n2.b + n3.t) / 2
      out.push({
        d: `M${r(n2.cx)},${r(n2.b)} V${r(midY)} H${r(n3.cx)} V${r(n3.t - 3)}`,
        theme: ROW_THEMES[i + 1]!,
      })
    }
  }

  // 成果反哺闭环：末成果盒 → 底部通道 → 左移 → 上折 → 回到首行节点 1
  const a3 = measure(artifactEls.value[2], b)
  const n1 = measure(nodeEls.value[0], b)
  const pill = pillRef.value
  if (a3 && n1 && pill) {
    const pr = pill.getBoundingClientRect()
    const laneY = pr.top - b.top + pr.height / 2
    out.push({
      d: `M${r(a3.cx)},${r(a3.b)} V${r(laneY)} H${r(n1.cx)} V${r(n1.cy)} H${r(n1.l - 3)}`,
      theme: 'green',
    })
  }
  paths.value = out
}

function r(v: number) {
  return Math.round(v)
}

let ro: ResizeObserver | null = null

onMounted(() => {
  void nextTick(() => {
    syncCompact()
    computePaths()
  })
  // 字体加载/容器伸缩都会改变卡片位置，统一由画板尺寸变化触发重算
  if (boardRef.value && typeof ResizeObserver !== 'undefined') {
    ro = new ResizeObserver(() => {
      syncCompact()
      computePaths()
    })
    ro.observe(boardRef.value)
  } else {
    // 尺寸不再变化的退化环境（jsdom），延后一帧兜底量一次
    void nextTick(computePaths)
  }
})

/** 画板过矮时切换到紧凑模式（值不变时 Vue 不重排，不会触发 RO 死循环） */
function syncCompact() {
  const el = boardRef.value
  if (!el) return
  compact.value = el.getBoundingClientRect().height < COMPACT_THRESHOLD
}

onBeforeUnmount(() => ro?.disconnect())
</script>

<template>
  <div ref="boardRef" class="board" :class="{ 'board-compact': compact }">
    <!-- 连线层：压在卡片下方。无 viewBox：用户坐标 = 连线层像素，路径按实测坐标绘制 -->
    <svg ref="linksRef" class="links" aria-hidden="true">
      <defs>
        <marker
          v-for="t in [...ROW_THEMES, 'green']"
          :key="t"
          :id="`fb-arrow-${t}`"
          viewBox="0 0 10 10"
          refX="8"
          refY="5"
          markerWidth="6.4"
          markerHeight="6.4"
          orient="auto-start-reverse"
        >
          <path d="M0 0L10 5L0 10z" :fill="MARKER_FILL[t]" />
        </marker>
      </defs>
      <path
        v-for="(p, i) in paths"
        :key="i"
        class="flow"
        :class="p.theme"
        :d="p.d"
        :marker-end="`url(#fb-arrow-${p.theme})`"
      />
    </svg>

    <!-- 舞台：占画板可用区的 80%，宽高同比缩放，卡片不被压扁 -->
    <div class="stage">
      <div class="rows">
        <div
          v-for="(stage, i) in props.data.stages"
          :key="i"
          class="row"
          :class="`row-${ROW_THEMES[i]}`"
        >
          <!-- 阶段卡 -->
          <div :ref="(el) => setCatEl(el, i)" class="cat" :class="`cat-${ROW_THEMES[i]}`">
            <span class="cat-step" :class="`step-${ROW_THEMES[i]}`">
              阶段{{ STAGE_NUMS[i] }}
            </span>
            <div class="cat-icon" :class="`cat-icon-${ROW_THEMES[i]}`" v-html="stage.icon" />
            <div class="cat-label">
              <span v-for="(line, li) in stage.label" :key="li">{{ line }}</span>
            </div>
            <div class="cat-en">{{ stage.en }}</div>
          </div>

          <!-- 节点卡 ×2（栅格自动排列在 2、3 列） -->
          <div
            v-for="ni in [i * 2, i * 2 + 1]"
            :key="ni"
            :ref="(el) => setNodeEl(el, ni)"
            class="node"
            :class="`node-${ROW_THEMES[i]}`"
          >
            <div class="card">
              <div class="pic">
                <div class="pic-inner" v-html="props.data.nodes[ni]!.pic" />
                <span class="badge" :class="`badge-${ROW_THEMES[i]}`">{{ ni + 1 }}</span>
              </div>
              <div class="accent" />
              <div class="txt">
                <div class="title" :data-no="ni + 1">{{ props.data.nodes[ni]!.title }}</div>
                <div class="sub">
                  <span v-for="(line, li) in props.data.nodes[ni]!.sub" :key="li" class="block">
                    {{ line }}
                  </span>
                </div>
              </div>
            </div>
          </div>

          <!-- 成果盒 -->
          <div
            :ref="(el) => setArtifactEl(el, i)"
            class="artifact"
            :class="`artifact-${ROW_THEMES[i]}`"
          >
            <div
              class="a-icon"
              :class="`a-icon-${ROW_THEMES[i]}`"
              v-html="props.data.artifacts[i]!.icon"
            />
            <div class="a-txt">
              <div class="a-title">{{ props.data.artifacts[i]!.title }}</div>
              <div class="a-sub">{{ props.data.artifacts[i]!.sub }}</div>
            </div>
            <span class="a-tag" :class="`a-tag-${ROW_THEMES[i]}`">
              {{ props.data.artifacts[i]!.tag }}
            </span>
          </div>
        </div>
      </div>

      <div ref="pillRef" class="feedback-tag">{{ props.data.feedback }}</div>
    </div>
  </div>
</template>

<style scoped>
.board {
  --ink-2: #4a5d6e;
  --ink-3: #8595a5;
  --teal: #0e8f9b;
  --teal-deep: #0b6f78;
  --teal-bg: #e6f6f3;
  --teal-line: #7fdcc8;
  --purple: #8b5fc9;
  --purple-deep: #6f46a8;
  --purple-bg: #f1eafb;
  --purple-line: #c3a6ea;
  --blue: #2f6fd6;
  --blue-deep: #255ab3;
  --blue-bg: #e8f0fb;
  --blue-line: #9cc4ef;
  --green: #2ba05a;
  --green-bg: #e9f7ef;
  --card-shadow: 0 10px 26px rgba(20, 60, 70, 0.1);

  /* size 容器：内部 cqh 单位随画板实际高度伸缩（高度自适应的关键） */
  container-type: size;
  position: relative;
  display: flex;
  align-items: center;
  justify-content: center;
  /* 图形与画板四周保留 60px 呼吸空间（画板过窄时按 6% 退让，避免挤压内容） */
  padding: min(60px, 6%);
  width: 100%;
  height: 100%;
  overflow: hidden;
  border-radius: 18px;
  background: #fff;
  background-image: linear-gradient(rgba(13, 148, 136, 0.045) 1px, transparent 1px),
    linear-gradient(90deg, rgba(13, 148, 136, 0.045) 1px, transparent 1px);
  background-size: 28px 28px;
}

.links {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  z-index: 1;
  pointer-events: none;
}

/* 舞台：宽度取可用区的 80%（等比缩放，图形不变形）；高度按内容自然撑开
   并封顶 537px = 三行 141 + 行间距 40×2 + 上下内距，空间不足时才压缩 */
.stage {
  position: relative;
  display: flex;
  width: min(80%, 1088px);
  height: min(100%, 537px);
  min-height: 0;
  z-index: 2;
}

/* 矮画板（<440px）退让：留白收到 12px、舞台放到 96%，优先保证字不裁切。
   这类视口下物理空间放不下 60px 边距 + 80% 舞台，属必要的降级。 */
.board-compact {
  padding: 12px;
}
.board-compact .stage {
  width: 96%;
  height: 96%;
}
/* 矮画板里 40px 行距会吃掉三行一半的高度，退到 8px 优先保证卡片可读 */
.board-compact .rows {
  gap: 8px;
}

.flow {
  fill: none;
  stroke-width: 2.2;
  stroke-dasharray: 7 5.5;
  animation: fb-march 1s linear infinite;
}
.flow.teal {
  stroke: var(--teal);
}
.flow.purple {
  stroke: var(--purple);
}
.flow.blue {
  stroke: var(--blue);
}
.flow.green {
  stroke: var(--green);
  stroke-dasharray: 9.5 7;
  animation: fb-march 1.5s linear infinite;
}
@keyframes fb-march {
  to {
    stroke-dashoffset: -12.5;
  }
}

.rows {
  position: relative;
  z-index: 2;
  display: flex;
  flex: 1;
  flex-direction: column;
  /* min-height:0：矮视口下允许整体压缩，不把内容顶出画板 */
  min-height: 0;
  width: 100%;
  /* 内容不足舞台高度时上下均分留白 */
  justify-content: center;
  /* 行间距 40px：跨行转折箭头（下折→横移→上折）要有通道，间距过窄会
     被上下两行卡片压扁、箭头贴边看不清 */
  gap: 40px;
  padding: clamp(4px, 0.85cqh, 10px) 11px clamp(16px, 3.4cqh, 24px);
}

/* 阶段色带：随行拉伸（原图为固定坐标渐变带） */
.row {
  display: grid;
  flex: 1 1 0;
  /* 行高封顶 = 原 176px × 0.8；再收 10px 给卡片腾呼吸空间（卡片高 = 行高） */
  max-height: 131px;
  /* 列宽：整体缩小后成果盒最容易挤（标题+标签同排），给它多分一点宽度，
     节点卡仅让出 1fr，保证“数字化测量台账”这类 6 字标题不折行 */
  grid-template-columns: 14fr 16fr 16fr 26fr;
  /* 箭头通道：连线舒展，但不至于让左右卡片断开 */
  column-gap: 5.5%;
  grid-template-rows: 1fr;
  align-items: center;
  border-radius: 16px;
  min-height: 0;
}
.row-teal {
  background: linear-gradient(90deg, var(--teal-bg) 0%, rgba(230, 246, 243, 0) 62%);
}
.row-purple {
  background: linear-gradient(90deg, var(--purple-bg) 0%, rgba(241, 234, 251, 0) 62%);
}
.row-blue {
  background: linear-gradient(90deg, var(--blue-bg) 0%, rgba(232, 240, 251, 0) 62%);
}
.spacer {
  min-width: 12px;
}

/* 阶段卡 */
.cat {
  /* size 容器：按行高自适应——行高不足时收起英文副标、缩小图标，保证中文名完整 */
  container-type: size;
  container-name: fbcat;
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: clamp(3px, 0.8cqh, 6px);
  height: 100%;
  min-width: 0;
  min-height: 0;
  /* 卡片宽 -10px（左右各让 5px） */
  margin: 0 5px;
  /* 允许“阶段一/二/三”徽标骑在卡片上边框上（不被裁掉） */
  overflow: visible;
  /* 层级最低：细边 + 无投影，只作阶段标识，不与节点卡抢视线 */
  border: 1.5px solid;
  border-radius: 14px;
}
@container fbcat (height < 62px) {
  .cat-en {
    display: none;
  }
  .cat-icon {
    width: 17px;
    height: 17px;
    border-radius: 5px;
  }
  .cat-icon :deep(svg) {
    width: 11px;
    height: 11px;
  }
}
.cat-teal {
  background: linear-gradient(165deg, #ffffff 55%, var(--teal-bg));
  border-color: var(--teal-line);
}
.cat-purple {
  background: linear-gradient(165deg, #ffffff 55%, var(--purple-bg));
  border-color: var(--purple-line);
}
.cat-blue {
  background: linear-gradient(165deg, #ffffff 55%, var(--blue-bg));
  border-color: var(--blue-line);
}
.cat-icon {
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  width: clamp(17px, 2.9cqh, 26px);
  height: clamp(17px, 2.9cqh, 26px);
  border-radius: clamp(5px, 1cqh, 9px);
  box-shadow:
    0 2px 6px rgba(20, 60, 70, 0.07),
    inset 0 1px 0 #fff;
}
.cat-icon-teal {
  background: var(--teal-bg);
}
.cat-icon-purple {
  background: var(--purple-bg);
}
.cat-icon-blue {
  background: var(--blue-bg);
}
.cat-icon :deep(svg) {
  width: clamp(11px, 1.9cqh, 16px);
  height: clamp(11px, 1.9cqh, 16px);
}
.cat-label {
  font-size: clamp(13px, calc(1.6cqh + 3px), 16px);
  font-weight: 800;
  letter-spacing: 0.4px;
  line-height: 1.25;
  text-align: center;
  color: #1c2b39;
}
.cat-en {
  font-size: clamp(7px, 0.85cqh, 8px);
  font-weight: 600;
  letter-spacing: 1.2px;
  color: var(--ink-3);
}
.cat-step {
  position: absolute;
  top: clamp(-7px, -0.9cqh, -5px);
  left: 50%;
  transform: translateX(-50%);
  padding: clamp(2px, 0.32cqh, 3px) clamp(7px, 1.2cqh, 10px);
  font-size: clamp(9px, calc(0.9cqh + 2px), 10px);
  font-weight: 800;
  letter-spacing: 0.4px;
  color: #fff;
  white-space: nowrap;
  border-radius: 999px;
}
.step-teal {
  background: var(--teal);
}
.step-purple {
  background: var(--purple);
}
.step-blue {
  background: var(--blue);
}

/* 节点卡 */
.node {
  position: relative;
  height: 100%;
  min-width: 0;
  min-height: 0;
  /* 卡片宽 -10px（左右各让 5px） */
  margin: 0 5px;
}
.node .card {
  display: flex;
  flex-direction: column;
  justify-content: center;
  /* 卡片自成 size 容器：矮卡（图放不下）时整块收起图区，退化为纯文字卡 */
  container-type: size;
  container-name: fbcard;
  height: 100%;
  overflow: hidden;
  border: 1px solid #e6eff2;
  border-radius: clamp(8px, 1.3cqh, 11px);
  background: linear-gradient(180deg, #ffffff 0%, #fcfefd 100%);
  /* 投影减淡：三行九卡的阴影叠加是“拥挤感”的主要来源之一 */
  box-shadow:
    0 3px 10px rgba(20, 60, 70, 0.06),
    0 1px 2px rgba(20, 60, 70, 0.04),
    inset 0 1px 0 #fff;
  transition:
    transform 0.3s ease,
    box-shadow 0.3s ease;
}
.node:hover .card {
  transform: translateY(-3px);
  box-shadow: 0 11px 21px rgba(20, 60, 70, 0.12);
}
.pic {
  /* 图区自成 size 容器：徽标按图区实际高度决定显隐（图被压没时不叠到文字上） */
  container-type: size;
  container-name: fbpic;
  position: relative;
  display: flex;
  flex: 1;
  align-items: center;
  justify-content: center;
  min-height: 0;
  overflow: hidden;
  /* 图不贴边：四周留气口，与卡片边线形成呼吸间距 */
  padding: clamp(3px, 0.8cqh, 8px) clamp(3px, 0.8cqh, 10px);
}
/* 图区高度不足 38px 时徽标隐藏（矮视口下图区让位给文字区） */
@container fbpic (height < 38px) {
  .badge {
    display: none;
  }
}
.node-teal .pic {
  background: linear-gradient(180deg, #d9f3ee 0%, #f2fbf9 100%);
}
.node-purple .pic {
  background: linear-gradient(180deg, #e3d9f7 0%, #f7f4fd 100%);
}
.node-blue .pic {
  background: linear-gradient(180deg, #d8e7fa 0%, #f2f7fe 100%);
}
.pic::before {
  content: '';
  position: absolute;
  inset: 0;
  pointer-events: none;
  background-image: linear-gradient(rgba(255, 255, 255, 0.5) 1px, transparent 1px),
    linear-gradient(90deg, rgba(255, 255, 255, 0.5) 1px, transparent 1px);
  background-size: 16px 16px;
}
.pic-inner {
  display: flex;
  align-items: center;
  justify-content: center;
  box-sizing: border-box;
  width: 100%;
  height: 100%;
  padding: 5% 6%;
}
/* 示意图四边再收 10px */
.pic-inner :deep(svg) {
  width: calc(100% - 10px);
  height: calc(100% - 10px);
}
.pic-inner :deep(svg) {
  position: relative;
  filter: drop-shadow(0 6px 8px rgba(15, 60, 70, 0.19));
  animation: fb-floaty 4.5s ease-in-out infinite alternate;
}
@keyframes fb-floaty {
  from {
    transform: translateY(0);
  }
  to {
    transform: translateY(-3px);
  }
}
.badge {
  position: absolute;
  bottom: clamp(-11px, -1.4cqh, -7px);
  left: 50%;
  z-index: 4;
  display: flex;
  align-items: center;
  justify-content: center;
  width: clamp(14px, 2.3cqh, 19px);
  height: clamp(14px, 2.3cqh, 19px);
  font-size: clamp(8px, 1.2cqh, 10px);
  font-weight: 800;
  color: #fff;
  border: clamp(1.5px, 0.24cqh, 2px) solid #fff;
  border-radius: 50%;
  transform: translateX(-50%);
}
.badge::after {
  content: '';
  position: absolute;
  inset: -6px;
  border: 1.6px dashed rgba(255, 255, 255, 0.9);
  border-radius: 50%;
  opacity: 0.35;
  animation: fb-spin 9s linear infinite;
}
@keyframes fb-spin {
  to {
    transform: rotate(360deg);
  }
}
.badge-teal {
  background: var(--teal);
  box-shadow: 0 4px 10px rgba(14, 143, 155, 0.36);
}
.badge-purple {
  background: var(--purple);
  box-shadow: 0 4px 10px rgba(139, 95, 201, 0.36);
}
.badge-blue {
  background: var(--blue);
  box-shadow: 0 4px 10px rgba(47, 111, 214, 0.36);
}
.accent {
  position: relative;
  height: clamp(2px, 0.4cqh, 3px);
  flex-shrink: 0;
  overflow: hidden;
}
.accent::after {
  content: '';
  position: absolute;
  inset: 0;
  background: linear-gradient(90deg, transparent 0%, rgba(255, 255, 255, 0.6) 50%, transparent 100%);
  background-size: 60px 100%;
  background-position: -60px 0;
  animation: fb-sheen 3s linear infinite;
}
@keyframes fb-sheen {
  to {
    background-position: 180px 0;
  }
}
.node-teal .accent {
  background: var(--teal);
}
.node-purple .accent {
  background: var(--purple);
}
.node-blue .accent {
  background: var(--blue);
}
.txt {
  flex-shrink: 0;
  padding: clamp(2px, 0.55cqh, 5px) 8px clamp(3px, 0.7cqh, 7px);
  text-align: center;
}
.title {
  font-size: clamp(10.5px, calc(1.3cqh + 0.5px), 12.5px);
  font-weight: 800;
  letter-spacing: 0.2px;
  line-height: 1.3;
}
/* 矮卡收起图区后，用序号前缀补上原徽标的步骤信息 */
@container fbcard (height < 80px) {
  .pic {
    display: none;
  }
  .title::before {
    content: attr(data-no) ' · ';
    opacity: 0.75;
  }
}
.node-teal .title {
  color: var(--teal-deep);
}
.node-purple .title {
  color: var(--purple-deep);
}
.node-blue .title {
  color: var(--blue-deep);
}
.sub {
  margin-top: clamp(1px, 0.25cqh, 3px);
  font-size: clamp(8px, 1cqh, 9px);
  line-height: 1.35;
  color: var(--ink-2);
}

/* 成果盒 */
.artifact {
  /* size 容器：矮行时标签挪到右上角绝对定位，宽度让给副文减少换行 */
  container-type: size;
  container-name: fbart;
  position: relative;
  display: flex;
  gap: clamp(5px, 0.8cqh, 8px);
  align-items: center;
  /* 与节点卡等高：右侧成果列上下对齐，不出现“矮一截”的错位感 */
  height: 100%;
  min-width: 0;
  min-height: 0;
  /* 卡片宽 -10px（左右各让 5px） */
  margin: 0 5px;
  overflow: hidden;
  padding: 0 clamp(8px, 1.1cqh, 11px);
  border: 1px solid #e6eff2;
  border-left-width: 4px;
  border-radius: clamp(8px, 1.3cqh, 11px);
  background: linear-gradient(165deg, #ffffff 60%, rgba(255, 255, 255, 0));
  box-shadow:
    0 2px 8px rgba(20, 60, 70, 0.05),
    inset 0 1px 0 #fff;
}
@container fbart (height < 51px) {
  .a-tag {
    position: absolute;
    top: 3px;
    right: 6px;
    margin-left: 0;
    padding: 1px 6px;
    font-size: 11px;
  }
  .a-sub {
    line-height: 1.3;
  }
}
.artifact-teal {
  border-left-color: var(--teal);
}
.artifact-purple {
  border-left-color: var(--purple);
}
.artifact-blue {
  border-left-color: var(--blue);
}
.a-icon {
  display: flex;
  align-items: center;
  justify-content: center;
  flex: 0 0 auto;
  width: clamp(17px, 2.9cqh, 24px);
  height: clamp(17px, 2.9cqh, 24px);
  border-radius: clamp(5px, 0.9cqh, 8px);
}
.a-icon-teal {
  background: var(--teal-bg);
}
.a-icon-purple {
  background: var(--purple-bg);
}
.a-icon-blue {
  background: var(--blue-bg);
}
.a-icon :deep(svg) {
  width: clamp(10px, 1.7cqh, 13px);
  height: clamp(10px, 1.7cqh, 13px);
}
.a-txt {
  min-width: 0;
}
.a-title {
  font-size: clamp(13px, calc(1.2cqh + 3px), 14px);
  font-weight: 800;
  line-height: 1.3;
  color: #1c2b39;
}
.a-sub {
  margin-top: clamp(1px, 0.25cqh, 2px);
  font-size: clamp(8px, 0.95cqh, 9px);
  line-height: 1.35;
  color: var(--ink-3);
}
.a-tag {
  flex: 0 0 auto;
  margin-left: auto;
  padding: clamp(1px, 0.32cqh, 2.4px) clamp(6px, 0.8cqh, 7px);
  font-size: clamp(10px, calc(0.85cqh + 3px), 11px);
  font-weight: 700;
  border-radius: 999px;
  white-space: nowrap;
}
.a-tag-teal {
  color: var(--teal-deep);
  background: var(--teal-bg);
}
.a-tag-purple {
  color: var(--purple-deep);
  background: var(--purple-bg);
}
.a-tag-blue {
  color: var(--blue-deep);
  background: var(--blue-bg);
}

/* 反哺标签：压在舞台底部闭环通道上 */
.feedback-tag {
  position: absolute;
  bottom: 0;
  left: 50%;
  z-index: 2;
  padding: clamp(2px, 0.44cqh, 4px) clamp(7px, 1.2cqh, 10px);
  font-size: clamp(8px, 1.05cqh, 10px);
  font-weight: 700;
  color: var(--green);
  background: var(--green-bg);
  border: 1.2px dashed var(--green);
  border-radius: 999px;
  transform: translateX(-50%);
  white-space: nowrap;
}

/* 入场动画：按行递进（与原图节奏一致） */
.row {
  animation: fb-enter 0.6s ease backwards;
}
.row:nth-child(1) {
  animation-delay: 0.05s;
}
.row:nth-child(2) {
  animation-delay: 0.2s;
}
.row:nth-child(3) {
  animation-delay: 0.35s;
}
@keyframes fb-enter {
  from {
    opacity: 0;
    transform: translateY(11px);
  }
  to {
    opacity: 1;
    transform: translateY(0);
  }
}
</style>
