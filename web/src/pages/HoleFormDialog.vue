<script setup lang="ts">
import { ref } from 'vue'
import { DialogRoot } from 'reka-ui'
import { Plus, Trash2 } from 'lucide-vue-next'
import {
  Button,
  DialogContent,
  DialogDescription,
  DialogTitle,
  Input,
  toast,
} from '@mo/components'
import { upsertHoleApi, type DatasetView, type SampleUpsert, type SurveyUpsert } from '../api/geo'
import { toastText } from '../lib/apiError'
import { gradeUnits, holeTypes, trajectoryMethods } from '../lib/geo'

/**
 * 单孔录入弹窗（F-B08）。
 *
 * 孔口 + 测斜 + 样品（含品位）一次提交，后端同事务落库。
 * 测斜至少一条（depth=0 首点）；样品可多条，每条带品位。
 */

const props = defineProps<{
  mineId: number
  dataset: DatasetView
}>()
const emit = defineEmits<{ created: [holeId: number] }>()

const open = ref(false)
const saving = ref(false)

const form = ref({
  holeNo: '',
  holeType: 'vertical',
  collarE: 0,
  collarN: 0,
  collarZ: 0,
  depthMax: 100,
  azimuth: 0,
  dip: -90,
  trajectoryMethod: 'min_curvature',
  drilledAt: '',
})

const surveys = ref<SurveyUpsert[]>([{ depth: 0, azimuth: 0, dip: -90 }])
const samples = ref<SampleUpsert[]>([])

function addSurvey() {
  surveys.value.push({ depth: 0, azimuth: 0, dip: -90 })
}

function removeSurvey(i: number) {
  if (surveys.value.length > 1) surveys.value.splice(i, 1)
}

function addSample() {
  samples.value.push({
    sampleNo: `S-${samples.value.length + 1}`,
    depthFrom: 0,
    depthTo: 10,
    grades: [{ elementCode: props.dataset.elementCodes[0] ?? 'Au', value: null, unit: 'g/t' }],
  })
}

function removeSample(i: number) {
  samples.value.splice(i, 1)
}

function addGrade(s: SampleUpsert) {
  s.grades.push({
    elementCode: props.dataset.elementCodes[0] ?? 'Au',
    value: null,
    unit: 'g/t',
  })
}

function removeGrade(s: SampleUpsert, gi: number) {
  s.grades.splice(gi, 1)
}

async function submit() {
  if (!props.mineId) return
  if (!form.value.holeNo.trim()) {
    toast({ title: '孔号必填', variant: 'error' })
    return
  }
  saving.value = true
  try {
    const res = await upsertHoleApi(props.mineId, {
      datasetId: props.dataset.id,
      holeNo: form.value.holeNo.trim(),
      holeType: form.value.holeType,
      collarE: form.value.collarE,
      collarN: form.value.collarN,
      collarZ: form.value.collarZ,
      depthMax: form.value.depthMax,
      azimuth: form.value.azimuth,
      dip: form.value.dip,
      trajectoryMethod: form.value.trajectoryMethod,
      drilledAt: form.value.drilledAt || undefined,
      surveys: surveys.value,
      samples: samples.value.filter((s) => s.sampleNo.trim()),
    })
    toast({ title: '已保存', description: form.value.holeNo, variant: 'success' })
    open.value = false
    emit('created', res.holeId)
  } catch (e) {
    toast({ title: '保存失败', description: toastText(e, '保存失败'), variant: 'error' })
  } finally {
    saving.value = false
  }
}

function reset() {
  form.value = {
    holeNo: '',
    holeType: 'vertical',
    collarE: 0,
    collarN: 0,
    collarZ: 0,
    depthMax: 100,
    azimuth: 0,
    dip: -90,
    trajectoryMethod: 'min_curvature',
    drilledAt: '',
  }
  surveys.value = [{ depth: 0, azimuth: 0, dip: -90 }]
  samples.value = []
}

defineExpose({ open: (v: boolean) => (open.value = v) })
</script>

<template>
  <DialogRoot v-model:open="open" @update:open="(v) => !v && reset()">
    <DialogContent class="max-w-2xl">
      <DialogTitle>录入钻孔</DialogTitle>
      <DialogDescription>
        一次录入孔口、测斜与样品（含品位），后端同事务落库。直孔倾角固定 -90°。
      </DialogDescription>

      <div class="mt-4 grid grid-cols-2 gap-3">
        <label class="block text-sm">
          <span class="text-muted-foreground">钻孔号</span>
          <Input v-model="form.holeNo" class="mt-1" maxlength="32" placeholder="ZK-001" />
        </label>
        <label class="block text-sm">
          <span class="text-muted-foreground">孔别</span>
          <select v-model="form.holeType" class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm">
            <option v-for="t in holeTypes" :key="t" :value="t">{{ t }}</option>
          </select>
        </label>
        <label class="block text-sm">
          <span class="text-muted-foreground">孔口 E</span>
          <Input v-model.number="form.collarE" type="number" class="mt-1" />
        </label>
        <label class="block text-sm">
          <span class="text-muted-foreground">孔口 N</span>
          <Input v-model.number="form.collarN" type="number" class="mt-1" />
        </label>
        <label class="block text-sm">
          <span class="text-muted-foreground">孔口 Z</span>
          <Input v-model.number="form.collarZ" type="number" class="mt-1" />
        </label>
        <label class="block text-sm">
          <span class="text-muted-foreground">孔深（m）</span>
          <Input v-model.number="form.depthMax" type="number" class="mt-1" />
        </label>
        <label class="block text-sm">
          <span class="text-muted-foreground">方位角（°）</span>
          <Input v-model.number="form.azimuth" type="number" class="mt-1" />
        </label>
        <label class="block text-sm">
          <span class="text-muted-foreground">倾角（°）</span>
          <Input v-model.number="form.dip" type="number" class="mt-1" :disabled="form.holeType === 'vertical'" />
        </label>
        <label class="block text-sm">
          <span class="text-muted-foreground">轨迹方法</span>
          <select v-model="form.trajectoryMethod" class="mt-1 h-9 w-full rounded-md border border-border bg-card px-2 text-sm">
            <option v-for="t in trajectoryMethods" :key="t" :value="t">{{ t }}</option>
          </select>
        </label>
        <label class="block text-sm">
          <span class="text-muted-foreground">开孔日期</span>
          <Input v-model="form.drilledAt" class="mt-1" placeholder="YYYY-MM-DD" />
        </label>
      </div>

      <!-- 测斜 -->
      <div class="mt-4">
        <div class="flex items-center justify-between">
          <span class="text-sm font-medium">测斜</span>
          <Button variant="ghost" size="sm" class="h-7 px-2 text-xs" @click="addSurvey">
            <Plus class="h-3.5 w-3.5" /> 加测点
          </Button>
        </div>
        <div v-for="(s, i) in surveys" :key="i" class="mt-2 grid grid-cols-4 items-center gap-2">
          <Input v-model.number="s.depth" type="number" placeholder="深度" class="h-7 text-xs" />
          <Input v-model.number="s.azimuth" type="number" placeholder="方位" class="h-7 text-xs" />
          <Input v-model.number="s.dip" type="number" placeholder="倾角" class="h-7 text-xs" />
          <Button variant="ghost" size="sm" class="h-7 px-2" :disabled="surveys.length <= 1" @click="removeSurvey(i)">
            <Trash2 class="h-3.5 w-3.5" />
          </Button>
        </div>
      </div>

      <!-- 样品 -->
      <div class="mt-4">
        <div class="flex items-center justify-between">
          <span class="text-sm font-medium">样品</span>
          <Button variant="ghost" size="sm" class="h-7 px-2 text-xs" @click="addSample">
            <Plus class="h-3.5 w-3.5" /> 加样品
          </Button>
        </div>
        <div v-for="(s, i) in samples" :key="i" class="mt-2 rounded-md border border-border p-2">
          <div class="grid grid-cols-5 items-center gap-2">
            <Input v-model="s.sampleNo" placeholder="样号" class="h-7 text-xs" />
            <Input v-model.number="s.depthFrom" type="number" placeholder="自" class="h-7 text-xs" />
            <Input v-model.number="s.depthTo" type="number" placeholder="至" class="h-7 text-xs" />
            <Input v-model="s.lithCode" placeholder="岩性" class="h-7 text-xs" />
            <Button variant="ghost" size="sm" class="h-7 px-2" @click="removeSample(i)">
              <Trash2 class="h-3.5 w-3.5" />
            </Button>
          </div>
          <div v-for="(g, gi) in s.grades" :key="gi" class="mt-1 flex items-center gap-2">
            <Input v-model="g.elementCode" placeholder="元素" class="h-7 w-24 text-xs" />
            <Input
              :model-value="g.value === null ? '' : String(g.value)"
              type="number"
              placeholder="品位"
              class="h-7 flex-1 text-xs"
              @update:model-value="(v) => (g.value = v === '' || v === null || v === undefined ? null : Number(v))"
            />
            <select v-model="g.unit" class="h-7 rounded-md border border-border bg-card px-2 text-xs">
              <option v-for="u in gradeUnits" :key="u" :value="u">{{ u }}</option>
            </select>
            <Button variant="ghost" size="sm" class="h-7 px-2" @click="removeGrade(s, gi)">
              <Trash2 class="h-3.5 w-3.5" />
            </Button>
          </div>
          <Button variant="ghost" size="sm" class="mt-1 h-7 px-2 text-xs" @click="addGrade(s)">
            <Plus class="h-3.5 w-3.5" /> 加元素
          </Button>
        </div>
      </div>

      <div class="mt-5 flex justify-end gap-2">
        <Button variant="outline" size="sm" @click="open = false">取消</Button>
        <Button size="sm" :disabled="saving || !form.holeNo.trim()" @click="submit">
          {{ saving ? '保存中…' : '保存' }}
        </Button>
      </div>
    </DialogContent>
  </DialogRoot>
</template>
