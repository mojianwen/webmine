<script setup lang="ts">
/**
 * 矿山切换器（侧栏顶部）。
 *
 * 放在"公司信息"下面的原因：矿山是除公司之外唯一会改变**所有页面数据**的上下文，
 * 它必须比菜单更早被看到。放进用户菜单里，用户会切完菜单才发现数据没变。
 *
 * 只有一个矿时保留控件但不给下拉（显示锁定的矿山名）：隐藏控件会让用户
 * 在换矿后找不到"我现在看的是哪个矿"，而这是矿山系统里最容易搞错的事。
 */
import { computed } from 'vue'
import { Check, ChevronsUpDown, MapPin } from 'lucide-vue-next'
import { DropdownMenuRoot } from 'reka-ui'
import {
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@mo/components'
import { useMine } from '../composables/useMine'

const { mines, mineId, currentMine, switchMine } = useMine()

const title = computed(() => currentMine.value?.name ?? '未选择矿山')
const subtitle = computed(() => {
  const m = currentMine.value
  if (!m) return mines.value.length ? '选择矿山' : '无矿山授权'
  const parts = [m.code, m.crsName].filter((s) => s && s.length > 0)
  return parts.length ? parts.join(' · ') : m.mineralType || '—'
})
const multiple = computed(() => mines.value.length > 1)
</script>

<template>
  <DropdownMenuRoot>
    <DropdownMenuTrigger as-child>
      <button
        type="button"
        :disabled="!multiple"
        class="flex w-full items-center gap-2 rounded-lg bg-white px-2 py-2 text-left shadow-sm transition hover:bg-white/90 disabled:cursor-default dark:bg-card dark:hover:bg-card/90"
        :aria-label="`当前矿山：${title}`"
      >
        <span
          class="flex h-9 w-9 shrink-0 items-center justify-center rounded-md bg-primary/10 text-primary"
        >
          <MapPin class="h-4.5 w-4.5" />
        </span>
        <span class="min-w-0 flex-1">
          <span class="block truncate text-sm font-medium">{{ title }}</span>
          <span class="block truncate text-xs text-muted-foreground">{{ subtitle }}</span>
        </span>
        <ChevronsUpDown
          v-if="multiple"
          class="h-3.5 w-3.5 shrink-0 text-muted-foreground"
          aria-hidden="true"
        />
      </button>
    </DropdownMenuTrigger>

    <DropdownMenuContent align="start" class="w-64">
      <DropdownMenuItem
        v-for="m in mines"
        :key="m.id"
        class="flex items-start gap-2"
        @select="switchMine(m.id)"
      >
        <Check
          class="mt-0.5 h-4 w-4 shrink-0"
          :class="m.id === mineId ? 'opacity-100' : 'opacity-0'"
          aria-hidden="true"
        />
        <span class="min-w-0">
          <span class="block truncate text-sm">{{ m.name }}</span>
          <span class="block truncate text-xs text-muted-foreground">
            {{ [m.code, m.crsName].filter(Boolean).join(' · ') || m.mineralType }}
          </span>
        </span>
      </DropdownMenuItem>
    </DropdownMenuContent>
  </DropdownMenuRoot>
</template>
