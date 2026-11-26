/**
 * 矿山上下文（全站共用，模块级单例）。
 *
 * 从 M1 的"每页各取第一个授权矿山"升级成真正的切换器：
 *   - 授权矿山列表只取一次，所有页面共享（原先每个页面进 onMounted 都发一次 /auth/mines，
 *     一次点击要打四五条一模一样的请求）；
 *   - 选中矿山存 localStorage：刷新页面不该跳回第一个矿——现场往往只干一个矿的活，
 *     跳回去等于每次刷新都要重点一次；
 *   - 切换由 MainLayout 的切换器调 switchMine()，页面靠 `<RouterView :key="mineId">`
 *     整棵重建（页面 onMounted 重跑就会用新的 X-Mine-Id 重新取数）。
 *     不这么做的话，切完矿山页面数据纹丝不动，用户会以为切换没生效——
 *     这比没有切换器更糟。
 */
import { computed, ref } from 'vue'
import type { MineOption } from '../api/admin'
import { myMinesApi } from '../api/system'
import { presentError, type PresentedError } from '../lib/apiError'

const STORAGE_KEY = 'webmine-mine-id'

const mineId = ref<number | null>(null)
const mines = ref<MineOption[]>([])
const loading = ref(false)
const error = ref<PresentedError | null>(null)

/** 是否已成功加载过（成功后不再重复拉；新增授权后由 refreshMines 强制重来）。 */
let loaded = false
/** 并发合并：一屏同时挂 4 个页面时只发一条请求。 */
let inflight: Promise<boolean> | null = null

function readSaved(): number | null {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    if (!raw) return null
    const n = Number(raw)
    return Number.isFinite(n) && n > 0 ? n : null
  } catch {
    return null
  }
}

function writeSaved(id: number | null) {
  try {
    if (id && id > 0) localStorage.setItem(STORAGE_KEY, String(id))
    else localStorage.removeItem(STORAGE_KEY)
  } catch {
    // 隐私模式下 localStorage 会抛异常：记不住就记不住，不能因此让整页挂掉
  }
}

/**
 * 归一化矿山列表。
 *
 * 后端 M7 之前只回 `[1, 2]`，现在回 `[{id, name, crsName, ...}]`。
 * 两种都接住：前后端版本错配时，矿山上下文失效会让**所有业务页**一起白屏。
 */
function normalize(items: Array<MineOption | number>): MineOption[] {
  return items.map((it) =>
    typeof it === 'number'
      ? ({
          id: it,
          code: '',
          name: `矿山 #${it}`,
          mineralType: '',
          miningMode: '',
          originX: 0,
          originY: 0,
          originZ: 0,
          currentCrsId: null,
          vdatumId: null,
          unitSchemeId: null,
          crsName: '',
          vdatumName: '',
          unitSchemeName: '',
          isActive: true,
          version: 0,
        } satisfies MineOption)
      : it,
  )
}

/** 选矿优先级：上次用的 → 第一个授权的。 */
function pick(list: MineOption[]): number | null {
  const saved = readSaved()
  if (saved && list.some((m) => m.id === saved)) return saved
  return list[0]?.id ?? null
}

async function load(): Promise<boolean> {
  loading.value = true
  error.value = null
  try {
    const { items } = await myMinesApi()
    const list = normalize(items ?? [])
    mines.value = list
    if (list.length === 0) {
      mineId.value = null
      writeSaved(null)
      error.value = {
        message: '当前账号没有矿山授权，无法查看业务数据。请联系管理员在「用户与角色」里授权。',
        code: -1,
      }
      return false
    }
    mineId.value = pick(list)
    writeSaved(mineId.value)
    loaded = true
    return mineId.value !== null
  } catch (e) {
    error.value = presentError(e, '读取矿山授权失败')
    return false
  } finally {
    loading.value = false
  }
}

export function useMine() {
  /** 载入授权矿山；返回是否可用。成功后走缓存，不再发请求。 */
  async function ensureMine(): Promise<boolean> {
    if (loaded && mineId.value !== null) return true
    if (inflight) return inflight
    inflight = load().finally(() => {
      inflight = null
    })
    return inflight
  }

  /** 切换当前矿山（只接受已授权列表里的 id）。 */
  function switchMine(id: number): boolean {
    if (!mines.value.some((m) => m.id === id)) return false
    if (mineId.value === id) return true
    mineId.value = id
    writeSaved(id)
    return true
  }

  /** 强制重新拉授权列表（管理员刚给自己加了矿之后用）。 */
  async function refreshMines(): Promise<boolean> {
    loaded = false
    return load()
  }

  /** 当前矿山对象（切换器显示"南坪金矿 · CGCS2000 3度带"）。 */
  const currentMine = computed<MineOption | null>(
    () => mines.value.find((m) => m.id === mineId.value) ?? null,
  )

  const ready = computed(() => mineId.value !== null && !error.value)

  return {
    mineId,
    mines,
    currentMine,
    loading,
    error,
    ready,
    ensureMine,
    switchMine,
    refreshMines,
  }
}

/** 仅测试用：重置模块级状态。 */
export function __resetMineState() {
  mineId.value = null
  mines.value = []
  loading.value = false
  error.value = null
  loaded = false
  inflight = null
  try {
    localStorage.removeItem(STORAGE_KEY)
  } catch {
    /* 忽略 */
  }
}
