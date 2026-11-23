/**
 * 矿山上下文（M1 页面共用）。
 *
 * 三个 M1 页面（项目/坐标系/单位）都要"先拿授权矿山，再按 X-Mine-Id 拉数据"，
 * 复制三遍必然出现"某页忘了判空导致 20011"。这里统一：
 *   - 只有一个矿时直接用；
 *   - 一个都没有时给出明确文案，并且**不发请求**（避免打一串无意义的 403）。
 *
 * 为什么不做"矿山切换器"：M0 阶段顶部还没有切换器，切换属于平台级功能，
 * 这里只做"取第一个授权矿山"，等切换器落地后把 chooseMine 换掉即可。
 */
import { computed, ref } from 'vue'
import { myMinesApi } from '../api/system'
import { presentError, type PresentedError } from '../lib/apiError'

export function useMine() {
  const mineId = ref<number | null>(null)
  const loading = ref(true)
  const error = ref<PresentedError | null>(null)

  /** 载入授权矿山；返回是否可用。 */
  async function ensureMine(): Promise<boolean> {
    loading.value = true
    error.value = null
    try {
      const { items } = await myMinesApi()
      mineId.value = items[0] ?? null
      if (!mineId.value) {
        error.value = { message: '当前账号没有矿山授权，无法查看项目数据', code: -1 }
        return false
      }
      return true
    } catch (e) {
      error.value = presentError(e, '读取矿山授权失败')
      return false
    } finally {
      loading.value = false
    }
  }

  const ready = computed(() => mineId.value !== null && !error.value)

  return { mineId, loading, error, ensureMine, ready }
}
