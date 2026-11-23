import { createApp } from 'vue'
import { toast } from './ui/toast'
import App from './App.vue'
import router from './router'
import './index.css'

const app = createApp(App)

app.use(router)

// 全局异常兜底
app.config.errorHandler = (err) => {
  console.error('[全局异常]', err)
  toast({
    variant: 'error',
    title: '页面异常',
    description: err instanceof Error ? err.message : String(err),
  })
}

app.mount('#app')
