<script setup lang="ts">
import { ref } from 'vue'
import { loginApi, monitorSummary, type MonitorSummary } from './api/system'
import { saveAuth, hasAuth, clearAuth, ApiError } from './api/request'
import { toast, Toaster } from './ui/toast'

// ===== 状态 =====
const loggedIn = ref(hasAuth())
const username = ref('demo')
const password = ref('123456')
const mineId = ref('1')
const summary = ref<MonitorSummary | null>(null)
const loading = ref(false)
const errorMsg = ref('')

// ===== 登录 =====
async function handleLogin() {
  loading.value = true
  errorMsg.value = ''
  try {
    const result = await loginApi(username.value, password.value)
    saveAuth({ accessToken: result.tokens.accessToken, refreshToken: result.tokens.refreshToken, user: result.user })
    loggedIn.value = true
    toast({ variant: 'success', title: '登录成功', description: `欢迎回来，${result.user.name}` })
    await loadSummary()
  } catch (e) {
    errorMsg.value = e instanceof ApiError ? e.message : String(e)
  } finally {
    loading.value = false
  }
}

// ===== 拉取监测汇总（需 X-Mine-Id）=====
async function loadSummary() {
  loading.value = true
  errorMsg.value = ''
  try {
    summary.value = await monitorSummary(Number(mineId.value))
  } catch (e) {
    errorMsg.value = e instanceof ApiError ? e.message : String(e)
  } finally {
    loading.value = false
  }
}

function handleLogout() {
  clearAuth()
  loggedIn.value = false
  summary.value = null
  toast({ variant: 'default', title: '已退出登录' })
}
</script>

<template>
  <div class="min-h-screen bg-muted/40 p-8">
    <div class="mx-auto max-w-2xl space-y-6">
      <!-- 标题 -->
      <div class="flex items-center justify-between">
        <div>
          <h1 class="text-2xl font-bold text-foreground">webMine 技术框架验证</h1>
          <p class="mt-1 text-sm text-muted-foreground">Go 后端 :8080 + Vue 3 前端，端到端链路打通</p>
        </div>
        <button
          v-if="loggedIn"
          class="rounded-md border border-border bg-card px-3 py-1.5 text-sm text-muted-foreground hover:bg-muted"
          @click="handleLogout"
        >
          退出登录
        </button>
      </div>

      <!-- 登录卡片 -->
      <div v-if="!loggedIn" class="rounded-lg border border-border bg-card p-6 shadow-card">
        <h2 class="mb-4 text-lg font-semibold text-card-foreground">登录</h2>
        <div class="space-y-3">
          <input v-model="username" class="w-full rounded-md border border-input bg-background px-3 py-2 text-sm" placeholder="账号" />
          <input v-model="password" type="password" class="w-full rounded-md border border-input bg-background px-3 py-2 text-sm" placeholder="密码" />
          <button
            class="w-full rounded-md bg-primary px-4 py-2 text-sm font-medium text-primary-foreground disabled:opacity-50"
            :disabled="loading"
            @click="handleLogin"
          >
            {{ loading ? '登录中…' : '登录' }}
          </button>
          <p class="text-xs text-muted-foreground">演示账号：demo / 123456</p>
        </div>
      </div>

      <!-- 监测汇总卡片 -->
      <div v-if="loggedIn" class="space-y-6">
        <div class="rounded-lg border border-border bg-card p-6 shadow-card">
          <div class="mb-4 flex items-center gap-3">
            <h2 class="text-lg font-semibold text-card-foreground">数据监测汇总</h2>
            <input v-model="mineId" class="w-20 rounded-md border border-input bg-background px-2 py-1 text-sm" placeholder="矿山ID" />
            <button class="rounded-md bg-primary px-3 py-1.5 text-sm text-primary-foreground" :disabled="loading" @click="loadSummary">
              刷新
            </button>
          </div>

          <div v-if="summary" class="grid grid-cols-3 gap-4">
            <div class="rounded-md bg-muted/60 p-4 text-center">
              <div class="text-2xl font-bold text-foreground">{{ summary.online }}</div>
              <div class="mt-1 text-xs text-muted-foreground">在线设备</div>
            </div>
            <div class="rounded-md bg-warning/20 p-4 text-center">
              <div class="text-2xl font-bold text-warning">{{ summary.warning }}</div>
              <div class="mt-1 text-xs text-muted-foreground">预警</div>
            </div>
            <div class="rounded-md bg-destructive/20 p-4 text-center">
              <div class="text-2xl font-bold text-destructive">{{ summary.alarm }}</div>
              <div class="mt-1 text-xs text-muted-foreground">告警</div>
            </div>
          </div>
          <p v-if="summary" class="mt-4 text-xs text-muted-foreground">
            矿山 ID：{{ summary.mineId }} · 更新时间：{{ summary.updatedAt }}
          </p>
        </div>
      </div>

      <!-- 错误提示 -->
      <div v-if="errorMsg" class="rounded-md border border-destructive/30 bg-destructive/10 p-4 text-sm text-destructive">
        {{ errorMsg }}
      </div>
    </div>

    <Toaster />
  </div>
</template>
