<script setup lang="ts">
import type { HTMLAttributes } from 'vue'
import { computed } from 'vue'
import { Info } from 'lucide-vue-next'
import { cn } from '@mo/components/lib/utils'
import Tooltip from '../ui/tooltip/Tooltip.vue'
import TooltipContent from '../ui/tooltip/TooltipContent.vue'
import TooltipTrigger from '../ui/tooltip/TooltipTrigger.vue'

/**
 * 页面区块卡片：标题 + 描述（悬停标题显示提示）+ 右侧操作区 + 内容
 * padded=true 时内容自带内边距（表单/弹窗类）；bare 用于表格等通栏内容
 */
export interface PageSectionProps {
  id?: string
  title?: string
  description?: string
  bare?: boolean
  /** 紧凑头部：标题区下边距收窄，给正文让高度（满屏页面用） */
  compact?: boolean
  /** 满屏卡片：桌面端锁一屏，正文在卡片内滚动（表单/长内容页用，表格页用 Table 自滚） */
  fill?: boolean
  class?: HTMLAttributes['class']
}

const props = withDefaults(defineProps<PageSectionProps>(), {
  bare: false,
  compact: false,
  fill: false,
})

const slots = defineSlots<{
  icon?: () => unknown
  description?: () => unknown
  actions?: () => unknown
  default?: () => unknown
}>()

/** 有功能描述时，标题悬停（含名称旁的小提示图标）展示说明，不再常驻占一行高度 */
const hasDescription = computed(() => Boolean(props.description || slots.description))

const sectionCls = computed(() =>
  cn(
    'scroll-mt-20 rounded-xl border border-border bg-card shadow-card',
    !props.bare && 'p-6',
    props.fill && 'flex min-h-0 flex-col overflow-hidden lg:h-full',
    props.class,
  ),
)
</script>

<template>
  <section :id="id" :class="sectionCls">
    <div
      v-if="title || $slots.actions"
      :class="
        bare
          ? 'flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border px-6 py-2.5'
          : props.compact
            ? 'mb-3 shrink-0'
            : 'mb-4 shrink-0'
      "
      :style="bare ? { marginBottom: '5px' } : undefined"
    >
      <div class="min-w-0">
        <Tooltip v-if="hasDescription">
          <TooltipTrigger as-child>
            <h2
              class="flex w-fit max-w-full cursor-help items-center gap-2 text-lg font-semibold leading-tight"
            >
              <slot name="icon" />
              <span class="truncate">{{ title }}</span>
              <Info class="h-3.5 w-3.5 shrink-0 text-muted-foreground/70" aria-hidden="true" />
            </h2>
          </TooltipTrigger>
          <TooltipContent side="bottom" class="max-w-sm text-xs leading-relaxed">
            <slot name="description">{{ description }}</slot>
          </TooltipContent>
        </Tooltip>
        <h2 v-else class="flex items-center gap-2 text-lg font-semibold leading-tight">
          <slot name="icon" />
          {{ title }}
        </h2>
      </div>
      <slot name="actions" />
    </div>
    <!-- fill：正文作为卡片内滚动区，页面本身不再出现滚动条 -->
    <div v-if="fill" class="min-h-0 flex-1 overflow-y-auto">
      <slot />
    </div>
    <slot v-else />
  </section>
</template>
