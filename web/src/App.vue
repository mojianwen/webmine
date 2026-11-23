<script setup lang="ts">
import { onMounted, onUnmounted } from 'vue'
import { RouterView, useRouter } from 'vue-router'
import { Toaster, toast } from '@mo/components'
import { clearSession, isLoggedIn } from './stores/session'
import { initTheme } from './stores/theme'

const router = useRouter()

/**
 * 凭证彻底失效（改密 / 被踢下线 / refresh 已作废）时，请求层会广播该事件。
 * 这里统一回登录页；登录接口自身的 401 不会误报，因为此时仍处于未登录态。
 */
function onUnauthorized() {
  if (!isLoggedIn.value) return
  clearSession()
  toast({ variant: 'error', title: '登录状态已失效', description: '请重新登录' })
  router.replace({
    name: 'login',
    query: { redirect: router.currentRoute.value.fullPath },
  })
}

onMounted(() => {
  initTheme()
  window.addEventListener('webmine:unauthorized', onUnauthorized)
})

onUnmounted(() => {
  window.removeEventListener('webmine:unauthorized', onUnauthorized)
})
</script>

<template>
  <RouterView />
  <Toaster />
</template>
