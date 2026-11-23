<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { Boxes, RefreshCw } from 'lucide-vue-next'
import { Button, PageSection } from '@mo/components'
import { listProjectsApi, type ProjectView } from '../api/project'
import { projectTypeLabel } from '../lib/project'
import OrebodyScene3D from '../components/OrebodyScene3D.vue'
import { useMine } from '../composables/useMine'

/**
 * 矿体展示（PG-72 / M3 展示级）。
 *
 * 一句话：给客户/评审看的那张图——矿体按品位着色，和地形、钻孔孔口套在真实位置上。
 * 与「块段划分工作台」里的块段体三维不是同一件事：
 *   · 那边是作业图（按中段叠放、标重叠、找错）；
 *   · 这边是展示图（连续品位色、带地形与钻孔、可存图）。
 *
 * 边界：**只读**。不改边界、不算储量、不写库。所有数字来自后端已算好的结果。
 */

const { mineId, error: mineError, ensureMine } = useMine()

const projects = ref<ProjectView[]>([])
const projectId = ref(0)
const sceneRef = ref<InstanceType<typeof OrebodyScene3D> | null>(null)

onMounted(async () => {
  if (await ensureMine()) await loadProjects()
})

async function loadProjects() {
  if (!mineId.value) return
  try {
    // 不按 projectType 过滤。这个页面的本质是「按块段画矿体」，与项目类型无关：
    // 有的矿山把块段划分做在「三维建模」类项目下（南坪就是这样，project_type=model
    // 却挂着 64 个块段），写死 reserve 会让这类矿山的矿体直接查不到——页面上
    // 只会显示「暂无储量项目」，看起来像数据丢了，其实数据都在。
    const { items } = await listProjectsApi(mineId.value, { size: 100 })
    // 排序：储量计算 > 三维建模 > 其他。
    // 块段只可能挂在储量计算或三维建模类项目下（井下测量/成图出表不画块），
    // 不排序的话默认可能选中「井下测量」，进来先看到一句「这个项目还没有块段」，
    // 用户会以为数据没做，其实只是选错了项目。
    const rank = (t: string) => (t === 'reserve' ? 0 : t === 'model' ? 1 : 2)
    const sorted = [...items].sort((a, b) => rank(a.projectType) - rank(b.projectType))
    projects.value = sorted
    // 默认选第一个：展示页没有「必须先选才能看」的理由，进来就该有图。
    if (sorted.length && !projectId.value) projectId.value = sorted[0].id
  } catch {
    projects.value = []
  }
}

function refresh() {
  void sceneRef.value?.reload()
}
</script>

<template>
  <PageSection
    title="矿体展示"
    description="矿体按品位连续着色，与地形、钻孔孔口同场景套合。只读视图：数字全部来自已算好的块段结果，不在这里改任何东西。"
    bare
  >
    <template #icon>
      <Boxes class="h-5 w-5 text-primary" />
    </template>

    <template #actions>
      <div class="flex flex-wrap items-center gap-2">
        <select v-model.number="projectId" class="h-8 rounded-md border border-border bg-card px-2 text-xs">
          <option v-if="!projects.length" :value="0">暂无项目</option>
          <option v-for="p in projects" :key="p.id" :value="p.id">{{ p.name }}（{{ projectTypeLabel(p.projectType) }}）</option>
        </select>
        <Button variant="outline" size="sm" @click="refresh">
          <RefreshCw class="h-3.5 w-3.5" />
          刷新
        </Button>
      </div>
    </template>

    <div v-if="mineError" class="rounded-lg border border-rose-500/40 bg-rose-500/10 px-3 py-2 text-xs text-rose-200">
      {{ mineError }}
    </div>
    <div v-else-if="!projects.length" class="rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-amber-200">
      当前矿山还没有项目。先到「项目管理」建一个项目，再到「块段划分」画块、算一次储量，这里才有矿体可看。
    </div>
    <div v-else class="flex min-h-0 flex-col lg:h-[calc(100vh-11rem)]">
      <OrebodyScene3D ref="sceneRef" :mine-id="mineId || 0" :project-id="projectId" fill />
    </div>
  </PageSection>
</template>
