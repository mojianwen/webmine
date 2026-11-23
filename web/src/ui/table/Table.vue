<script setup lang="ts">
import type { HTMLAttributes } from 'vue'
import { cn } from '../../lib/utils'

const props = defineProps<{
  class?: HTMLAttributes['class']
  /**
   * 落在滚动容器（根 div.overflow-auto）上的类，默认不传＝行为与以前完全一致。
   *
   * 只在「页面锁死一屏高度、表格自己滚」的满屏布局里才需要：
   * class 是给 <table> 的，撑不起滚动容器的高度；滚动容器没有确定高度时，
   * 它的 scrollHeight 恒等于内容高度，永远不会滚，超出的行会被外层 overflow-hidden 直接裁掉。
   */
  containerClass?: HTMLAttributes['class']
}>()
</script>

<template>
  <div :class="cn('relative w-full overflow-auto', props.containerClass)">
    <table :class="cn('w-full caption-bottom text-sm', props.class)">
      <slot />
    </table>
  </div>
</template>
