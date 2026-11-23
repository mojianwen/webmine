<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Activity, Eye, EyeOff, Layers, ShieldCheck, Waves, Zap } from 'lucide-vue-next'
import { Button, Input, Label, toast } from '@mo/components'
import { ApiError } from '../api/request'
import { login } from '../stores/session'

const router = useRouter()
const route = useRoute()

const account = ref('')
const password = ref('')
const showPwd = ref(false)
const loading = ref(false)
const errorMsg = ref('')

/** 只接受站内路径，避免 ?redirect=//evil 造成开放重定向 */
const redirectTo = computed(() => {
  const target = typeof route.query.redirect === 'string' ? route.query.redirect : ''
  return target.startsWith('/') && !target.startsWith('//') ? target : '/'
})

async function onSubmit() {
  if (!account.value.trim()) {
    errorMsg.value = '请输入账号'
    return
  }
  if (!password.value) {
    errorMsg.value = '请输入密码'
    return
  }
  loading.value = true
  errorMsg.value = ''
  try {
    const user = await login(account.value, password.value)
    toast({ variant: 'success', title: '登录成功', description: `欢迎回来，${user.name}` })
    router.push(redirectTo.value)
  } catch (e) {
    errorMsg.value = e instanceof ApiError ? e.message : '登录失败，请重试'
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="flex min-h-screen bg-background text-foreground">
    <!-- 品牌区（桌面端） -->
    <div class="relative hidden flex-1 flex-col justify-between overflow-hidden bg-card p-10 lg:flex">
      <div
        class="pointer-events-none absolute -right-24 -top-24 h-96 w-96 rounded-full bg-primary/10 blur-3xl"
      />
      <div
        class="pointer-events-none absolute -bottom-32 -left-16 h-96 w-96 rounded-full bg-primary/5 blur-3xl"
      />

      <div class="relative flex items-center gap-2 font-semibold">
        <Activity class="h-6 w-6 text-primary" />
        <span>webMine</span>
      </div>

      <div class="relative">
        <h1 class="text-3xl font-bold leading-snug">矿山综合管控平台</h1>
        <p class="mt-3 max-w-md text-muted-foreground">
          让地质、储量、测量与出图在同一条数据链上流转，把分散的矿山数据变成可决策的信息。
        </p>
        <ul class="mt-8 space-y-3 text-sm text-muted-foreground">
          <li class="flex items-center gap-2">
            <ShieldCheck class="h-4 w-4 shrink-0 text-primary" />
            统一登录鉴权，权限码与矿山隔离双重把关
          </li>
          <li class="flex items-center gap-2">
            <Zap class="h-4 w-4 shrink-0 text-primary" />
            监测数据实时汇总，异常情况快速触达
          </li>
          <li class="flex items-center gap-2">
            <Layers class="h-4 w-4 shrink-0 text-primary" />
            项目、地质与储量成果一体化管理
          </li>
          <li class="flex items-center gap-2">
            <Waves class="h-4 w-4 shrink-0 text-primary" />
            大屏 · 桌面 · 移动端统一体验
          </li>
        </ul>
      </div>

      <p class="relative text-xs text-muted-foreground">© 2026 天河道云科技 · 内部演示环境</p>
    </div>

    <!-- 表单区 -->
    <div class="flex flex-1 items-center justify-center p-6">
      <div class="w-full max-w-sm">
        <div class="mb-8 flex items-center gap-2 font-semibold lg:hidden">
          <Activity class="h-5 w-5 text-primary" />
          <span>webMine 综合管控平台</span>
        </div>

        <h2 class="text-2xl font-semibold">登录</h2>
        <p class="mt-1 text-sm text-muted-foreground">使用平台账号访问综合管控平台</p>

        <form class="mt-8 space-y-4" novalidate @submit.prevent="onSubmit">
          <div class="space-y-1.5">
            <Label for="login-account">账号</Label>
            <Input
              id="login-account"
              v-model="account"
              placeholder="请输入账号"
              autocomplete="username"
              autofocus
            />
          </div>

          <div class="space-y-1.5">
            <Label for="login-password">密码</Label>
            <div class="relative">
              <Input
                id="login-password"
                v-model="password"
                :type="showPwd ? 'text' : 'password'"
                placeholder="请输入密码"
                autocomplete="current-password"
                class="pr-10"
              />
              <button
                type="button"
                class="absolute right-3 top-1/2 -translate-y-1/2 text-muted-foreground transition-colors hover:text-foreground"
                :aria-label="showPwd ? '隐藏密码' : '显示密码'"
                @click="showPwd = !showPwd"
              >
                <EyeOff v-if="showPwd" class="h-4 w-4" />
                <Eye v-else class="h-4 w-4" />
              </button>
            </div>
          </div>

          <p v-if="errorMsg" class="text-xs text-destructive" role="alert">{{ errorMsg }}</p>

          <Button type="submit" class="w-full" :disabled="loading">
            {{ loading ? '登录中…' : '登 录' }}
          </Button>
        </form>

        <p
          class="mt-6 rounded-md border border-border bg-muted/30 px-3 py-2 text-xs text-muted-foreground"
        >
          演示账号：demo · 密码：123456（接真实后端后此提示移除）
        </p>
      </div>
    </div>
  </div>
</template>
