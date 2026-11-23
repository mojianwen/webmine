<script setup lang="ts">
import { useRouter } from 'vue-router'
import { Button } from '@mo/components'

const props = defineProps<{
  code: string
  title: string
  description: string
}>()

const router = useRouter()
</script>

<template>
  <div class="flex min-h-[70vh] items-center justify-center">
    <div class="w-full max-w-lg rounded-xl border border-border bg-card p-10 text-center shadow-card">
      <p class="text-5xl font-bold tracking-tight text-primary/30">{{ props.code }}</p>
      <h1 class="mt-4 text-xl font-semibold">{{ props.title }}</h1>
      <p class="mt-2 text-sm text-muted-foreground">{{ props.description }}</p>
      <div class="mt-6 flex flex-wrap justify-center gap-2">
        <Button @click="router.push('/')">返回门户主页</Button>
        <Button variant="outline" @click="router.back()">返回上一页</Button>
      </div>
    </div>
  </div>
</template>
