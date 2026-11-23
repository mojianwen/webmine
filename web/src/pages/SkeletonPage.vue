<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import { Construction } from 'lucide-vue-next'
import { Badge, Card, PageSection } from '@mo/components'

/**
 * 页面骨架占位（M0-d）。
 *
 * 设计 3.1.1 给每个页面标了骨架类型 A/B/C/D/E，这里按类型渲染不同的结构，
 * 目的是让 49 条路由「有真实的版式轮廓」，而不是 49 个长得一样的"建设中"。
 * 业务模块接入时把路由的 component 换成真实页面即可，版式与路由解耦。
 */
const route = useRoute()

const title = computed(() => String(route.meta.title ?? '功能模块'))
const description = computed(() => String(route.meta.description ?? ''))
const pg = computed(() => String(route.meta.pg ?? ''))
const module = computed(() => String(route.meta.module ?? ''))
const skeleton = computed(() => String(route.meta.skeleton ?? 'A'))

const skeletonLabel = computed(
  () =>
    ({
      A: '列表页',
      B: '详情页',
      C: '画布工作台',
      D: '向导表单',
      E: '报表',
    })[skeleton.value] ?? '列表页',
)

const moduleLabel = computed(() => {
  const map: Record<string, string> = {
    M0: 'M0 工程骨架',
    M1: 'M1 项目与坐标系',
    M2: 'M2 数据接入',
    M3: 'M3 两法储量',
    M4: 'M4 表面模型',
    M5: 'M5 地下测量',
    M6: 'M6 成图出表',
    M7: 'M7 试运行',
  }
  return map[module.value] ?? module.value
})
</script>

<template>
  <PageSection :title="title" :description="description">
    <template #icon>
      <Construction class="h-5 w-5 text-primary" />
    </template>

    <div class="mb-3 flex flex-wrap items-center gap-2">
      <Badge variant="secondary">{{ pg }}</Badge>
      <Badge variant="outline">骨架 {{ skeleton }} · {{ skeletonLabel }}</Badge>
      <Badge variant="outline">{{ moduleLabel }}</Badge>
      <span class="text-xs text-muted-foreground">
        本页为 M0 交付的版式骨架，功能随 {{ module }} 接入。
      </span>
    </div>

    <!-- A 列表页：筛选条 + 表格 -->
    <Card v-if="skeleton === 'A'" class="p-4">
      <div class="mb-3 flex flex-wrap gap-2">
        <div class="h-8 w-40 animate-pulse rounded-md bg-muted" />
        <div class="h-8 w-28 animate-pulse rounded-md bg-muted" />
        <div class="h-8 w-24 animate-pulse rounded-md bg-muted" />
        <div class="ml-auto h-8 w-24 animate-pulse rounded-md bg-primary/20" />
      </div>
      <div class="space-y-2">
        <div class="h-9 rounded bg-muted/70" />
        <div v-for="i in 7" :key="i" class="h-10 rounded bg-muted/40" />
      </div>
      <div class="mt-3 flex items-center justify-between text-xs text-muted-foreground">
        <span>共 0 条</span>
        <div class="h-7 w-40 animate-pulse rounded bg-muted" />
      </div>
    </Card>

    <!-- B 详情页：左信息卡 + 右内容 -->
    <div v-else-if="skeleton === 'B'" class="grid gap-4 lg:grid-cols-[320px_1fr]">
      <Card class="space-y-3 p-4">
        <div class="h-5 w-32 animate-pulse rounded bg-muted" />
        <div v-for="i in 6" :key="i" class="flex items-center justify-between gap-3">
          <div class="h-3 w-16 animate-pulse rounded bg-muted/70" />
          <div class="h-3 w-24 animate-pulse rounded bg-muted/40" />
        </div>
      </Card>
      <Card class="space-y-3 p-4">
        <div class="h-5 w-24 animate-pulse rounded bg-muted" />
        <div class="h-56 rounded bg-muted/40" />
        <div class="h-4 w-2/3 animate-pulse rounded bg-muted/50" />
        <div class="h-4 w-1/2 animate-pulse rounded bg-muted/40" />
      </Card>
    </div>

    <!-- C 画布工作台：工具条 + 画布 + 属性面板 -->
    <div v-else-if="skeleton === 'C'" class="grid gap-3 lg:grid-cols-[56px_1fr_280px]">
      <Card class="flex flex-col items-center gap-3 py-4">
        <div v-for="i in 6" :key="i" class="h-9 w-9 animate-pulse rounded-md bg-muted" />
      </Card>
      <Card class="relative min-h-[420px] overflow-hidden p-0">
        <div
          class="absolute inset-0"
          style="
            background-image:
              linear-gradient(to right, hsl(var(--border) / 0.5) 1px, transparent 1px),
              linear-gradient(to bottom, hsl(var(--border) / 0.5) 1px, transparent 1px);
            background-size: 28px 28px;
          "
        />
        <div class="absolute inset-0 flex items-center justify-center">
          <div class="rounded-lg border border-dashed border-border bg-background/80 px-6 py-4 text-center">
            <p class="text-sm font-medium">画布区</p>
            <p class="mt-1 text-xs text-muted-foreground">
              接入后为 SVG / Canvas2D 双档渲染（设计 2.6 画布四档）
            </p>
          </div>
        </div>
      </Card>
      <Card class="space-y-3 p-4">
        <div class="h-4 w-20 animate-pulse rounded bg-muted" />
        <div v-for="i in 5" :key="i" class="h-8 rounded bg-muted/40" />
        <div class="h-24 rounded bg-muted/30" />
      </Card>
    </div>

    <!-- D 向导表单：步骤条 + 表单块 -->
    <Card v-else-if="skeleton === 'D'" class="p-5">
      <div class="mb-6 flex items-center gap-2">
        <template v-for="i in 4" :key="i">
          <div class="flex items-center gap-2">
            <div
              class="flex h-7 w-7 items-center justify-center rounded-full text-xs"
              :class="i === 1 ? 'bg-primary text-primary-foreground' : 'bg-muted text-muted-foreground'"
            >
              {{ i }}
            </div>
            <span class="text-xs" :class="i === 1 ? 'text-foreground' : 'text-muted-foreground'">
              步骤 {{ i }}
            </span>
          </div>
          <div v-if="i < 4" class="h-px flex-1 bg-border" />
        </template>
      </div>
      <div class="grid gap-4 md:grid-cols-2">
        <div v-for="i in 6" :key="i" class="space-y-2">
          <div class="h-3 w-20 animate-pulse rounded bg-muted/70" />
          <div class="h-9 rounded-md border border-border bg-muted/30" />
        </div>
      </div>
      <div class="mt-6 flex justify-end gap-2">
        <div class="h-9 w-20 animate-pulse rounded-md bg-muted" />
        <div class="h-9 w-24 animate-pulse rounded-md bg-primary/20" />
      </div>
    </Card>

    <!-- E 报表：标题 + 表格 + 页脚 -->
    <Card v-else class="p-6">
      <div class="mb-4 flex items-center justify-between">
        <div class="h-5 w-40 animate-pulse rounded bg-muted" />
        <div class="flex gap-2">
          <div class="h-8 w-20 animate-pulse rounded bg-muted" />
          <div class="h-8 w-20 animate-pulse rounded bg-muted" />
        </div>
      </div>
      <div class="space-y-1.5">
        <div class="h-9 rounded bg-muted/70" />
        <div v-for="i in 8" :key="i" class="h-8 rounded bg-muted/30" />
      </div>
      <div class="mt-4 flex items-center justify-between border-t border-border pt-3 text-xs text-muted-foreground">
        <span>制表：— · 审核：—</span>
        <span>第 1 页 / 共 1 页</span>
      </div>
    </Card>
  </PageSection>
</template>
