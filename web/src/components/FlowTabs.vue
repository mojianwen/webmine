<script setup lang="ts">
import { computed, ref } from 'vue'
import { Route as RouteIcon } from 'lucide-vue-next'
import { PageSection } from '@mo/components'
import FlowBoard from './FlowBoard.vue'
import { flowBoards } from '../config/flowBoards'

/**
 * 业务流程图解页签：页签切换 + 原生画板渲染（FlowBoard）。
 *
 * 演进说明：早期方案是 iframe 嵌 docs/ 文档——先因 Go 侧 SPA 兜底把应用嵌进
 * iframe（改 srcdoc 治标），后因「画板等比缩放必然留边、无法真正布满」弃用。
 * 现在画板数据由 scripts/gen-flow-boards.mjs 从 docs/ 逐字提取（flowBoards.ts），
 * FlowBoard 流式布局随容器拉伸，横纵布满且不出滚动条。
 */
const active = ref(flowBoards[0]!.key)

const activeBoard = computed(() => flowBoards.find((f) => f.key === active.value)!)
</script>

<template>
  <!-- 区块占满父容器（lg 起锁一屏）：p-4 覆盖 PageSection 默认 p-6，纵向省出图解空间；
       compact 头部收窄下边距，矮视口下给画板让高度 -->
  <PageSection
    title="业务流程图解"
    description="三大核心业务全流程图解，步骤顺序与节点关系一目了然。"
    compact
    class="p-4 lg:flex lg:h-full lg:min-h-0 lg:flex-col"
  >
    <template #icon>
      <RouteIcon class="h-5 w-5 text-primary" />
    </template>

    <!-- 页签与说明同行（宽屏），窄屏只留页签：省一行的垂直开销 -->
    <div class="mb-1 flex shrink-0 flex-wrap items-center justify-between gap-2" role="tablist" aria-label="业务流程图解">
      <div class="flex flex-wrap gap-2">
        <button
          v-for="f in flowBoards"
          :key="f.key"
          type="button"
          role="tab"
          :aria-selected="active === f.key"
          :class="
            active === f.key
              ? 'bg-primary text-primary-foreground shadow-sm'
              : 'border border-border bg-muted/30 text-muted-foreground hover:border-primary/50 hover:text-foreground'
          "
          class="rounded-lg px-4 py-1.5 text-sm font-medium transition-colors"
          @click="active = f.key"
        >
          {{ f.label }}
        </button>
      </div>
      <p class="hidden shrink-0 text-[13px] text-muted-foreground xl:block xl:max-w-[48%] xl:truncate">
        {{ activeBoard.desc }}
      </p>
    </div>

    <!-- 画板舞台：桌面端占满剩余高度；移动端给固定高度（画板随容器流式布局） -->
    <div class="relative h-[30rem] min-h-0 flex-1 overflow-hidden rounded-lg bg-white lg:h-auto">
      <FlowBoard :key="activeBoard.key" :data="activeBoard" />
    </div>
  </PageSection>
</template>
