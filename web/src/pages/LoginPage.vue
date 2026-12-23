<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Box, Eye, EyeOff, Layers, Route, Users } from 'lucide-vue-next'
import { toast } from '@mo/components'
import { ApiError } from '../api/request'
import { login } from '../stores/session'
import loginBg from '../assets/login-bg.png'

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

/** 左侧卖点文案：icon + 一句话（与原型一致） */
const features = [
  { icon: Layers, text: '表面模型+体积计算，土方平衡自动算量' },
  { icon: Route, text: '巷道测量数字化，储量断面一键出数' },
  { icon: Box, text: '三维矿体建模，图纸报表自动出图' },
  { icon: Users, text: '多矿山多角色平台，细粒度权限管控' },
]
</script>

<template>
  <!-- 品牌背景：雾境露天矿全景（左亮右透，右侧保留山体层次） -->
  <div
    class="relative min-h-screen overflow-x-hidden bg-[#eef4f4] text-[#16283a]"
    :style="{ backgroundImage: `url(${loginBg})`, backgroundSize: 'cover', backgroundPosition: 'center' }"
  >
    <!-- 左侧提亮遮罩：保证文案可读，不遮背景层次 -->
    <div
      class="pointer-events-none fixed inset-0 bg-[linear-gradient(90deg,rgba(255,255,255,0.82)_0%,rgba(255,255,255,0.55)_38%,rgba(255,255,255,0.18)_62%,rgba(255,255,255,0.10)_100%)]"
      aria-hidden="true"
    />

    <div class="relative z-[1] flex min-h-screen flex-col">
      <!-- 顶部品牌标识 -->
      <header class="flex items-center gap-2.5 px-7 py-[22px] lg:px-12 lg:py-[30px]">
        <svg width="26" height="26" viewBox="0 0 26 26" fill="none" aria-hidden="true">
          <path
            d="M3 16 L8 16 L11 7 L15 21 L18 12 L23 12"
            stroke="#14b8a6"
            stroke-width="2.4"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
        </svg>
        <span class="text-xl font-bold tracking-wide">webMine</span>
      </header>

      <!-- 主区域：左文案 + 右登录卡片 -->
      <main
        class="mx-auto grid w-full max-w-[1320px] flex-1 grid-cols-1 items-center gap-8 px-7 py-6 lg:grid-cols-[1.15fr_0.85fr] lg:gap-12 lg:px-16"
      >
        <!-- 区域 1：系统标题与特性说明 -->
        <section class="max-w-[560px]">
          <h1 class="text-[32px] font-extrabold leading-tight tracking-wide lg:text-[42px] lg:leading-[1.25]">
            地质工程管理系统
          </h1>
          <p class="mt-4 max-w-[520px] text-[15px] leading-relaxed text-[#47596b] lg:mt-5 lg:text-[17px] lg:leading-[1.9]">
            让地质、储量、测量与出图在同一条数据链上流转，把分散的矿山数据变成可决策的信息。
          </p>
          <ul class="mt-6 space-y-4 lg:mt-9 lg:space-y-5">
            <li v-for="f in features" :key="f.text" class="flex items-center gap-3.5 text-[15px] text-[#47596b]">
              <span
                class="flex h-[38px] w-[38px] shrink-0 items-center justify-center rounded-[11px] bg-teal-500/10 text-[#0e8f9b]"
              >
                <component :is="f.icon" class="h-[19px] w-[19px]" />
              </span>
              {{ f.text }}
            </li>
          </ul>
        </section>

        <!-- 区域 2：登录卡片 -->
        <section class="flex justify-center lg:justify-end">
          <div
            class="w-full max-w-[410px] rounded-[22px] border border-white/85 bg-white/70 p-7 pb-5 shadow-[0_24px_60px_rgba(13,84,96,0.16)] backdrop-blur-[18px]"
          >
            <h2 class="text-[26px] font-bold">登录</h2>
            <p class="mb-7 mt-2 text-sm text-[#71849a]">使用平台账号访问地质工程管理系统</p>

            <form novalidate @submit.prevent="onSubmit">
              <div class="mb-[22px]">
                <label for="login-account" class="mb-[9px] block text-sm font-medium text-[#47596b]">账号</label>
                <input
                  id="login-account"
                  v-model="account"
                  type="text"
                  placeholder="请输入账号"
                  autocomplete="username"
                  autofocus
                  class="h-12 w-full rounded-xl border border-transparent bg-[#f1f7fa]/85 px-4 text-[15px] outline-none transition placeholder:text-[#93a5b8] focus:border-teal-400 focus:bg-white focus:ring-4 focus:ring-teal-500/15"
                />
              </div>

              <div class="mb-[22px]">
                <label for="login-password" class="mb-[9px] block text-sm font-medium text-[#47596b]">密码</label>
                <div class="relative">
                  <input
                    id="login-password"
                    v-model="password"
                    :type="showPwd ? 'text' : 'password'"
                    placeholder="请输入密码"
                    autocomplete="current-password"
                    class="h-12 w-full rounded-xl border border-transparent bg-[#f1f7fa]/85 py-3 pl-4 pr-11 text-[15px] outline-none transition placeholder:text-[#93a5b8] focus:border-teal-400 focus:bg-white focus:ring-4 focus:ring-teal-500/15"
                  />
                  <button
                    type="button"
                    class="absolute right-3.5 top-1/2 -translate-y-1/2 text-[#71849a] transition-colors hover:text-[#0e8f9b]"
                    :aria-label="showPwd ? '隐藏密码' : '显示密码'"
                    @click="showPwd = !showPwd"
                  >
                    <EyeOff v-if="showPwd" class="h-5 w-5" />
                    <Eye v-else class="h-5 w-5" />
                  </button>
                </div>
              </div>

              <p
                v-if="errorMsg"
                role="alert"
                class="mb-3.5 rounded-[10px] bg-red-50/90 px-3.5 py-2.5 text-[13.5px] leading-relaxed text-[#b42318]"
              >
                {{ errorMsg }}
              </p>

              <button
                type="submit"
                class="mt-1.5 h-[50px] w-full rounded-xl bg-gradient-to-br from-teal-400 via-[#0e8f9b] to-[#0b6f7e] text-base font-semibold tracking-[2px] text-white shadow-[0_12px_24px_rgba(14,143,155,0.32)] transition hover:brightness-105 active:translate-y-px disabled:cursor-not-allowed disabled:opacity-70"
                :disabled="loading"
              >
                {{ loading ? '登录中…' : '登 录' }}
              </button>
            </form>

            <p class="mt-5 rounded-[10px] bg-[#f1f7fa]/70 px-3.5 py-3 text-[12.5px] leading-relaxed text-[#71849a]">
              演示账号：demo · 密码：123456（接真实后端后此提示移除）
            </p>
          </div>
        </section>
      </main>

      <!-- 区域 3：版权信息 -->
      <footer class="px-7 pb-6 pt-[22px] text-[13px] text-[#71849a] lg:px-12">
        © 2026 天河道云科技 · 内部演示环境
      </footer>
    </div>
  </div>
</template>
