import { computed, reactive } from 'vue'
import { loginApi, logoutApi, meApi } from '../api/system'
import { ApiError, clearAuth, hasAuth, readStoredUser, saveAuth } from '../api/request'
import { roleLabelOf } from '../lib/portal'

export interface SessionUser {
  id: number
  name: string
  permissions: string[]
}

interface SessionState {
  /** 当前用户；null = 未登录（或凭证已失效） */
  user: SessionUser | null
  /** 是否已尝试过恢复会话（路由守卫只恢复一次） */
  ready: boolean
  /** 正在用 /auth/me 校准权限 */
  restoring: boolean
}

const state = reactive<SessionState>({ user: null, ready: false, restoring: false })

/** 读取会话状态（响应式只读对象由调用方自行约束，勿直接改动 user） */
export function useSession(): SessionState {
  return state
}

export const isLoggedIn = computed(() => state.user !== null || hasAuth())

/** 是否持有某权限码（未登录一律 false） */
export function hasPermission(code: string): boolean {
  return state.user?.permissions.includes(code) ?? false
}

/** 展示用角色名（由权限码反推） */
export const roleLabel = computed(() => roleLabelOf(state.user?.permissions ?? []))

/** 登录：保存双 Token（access 进内存 / refresh 进 localStorage）并落地用户信息 */
export async function login(username: string, password: string): Promise<SessionUser> {
  const result = await loginApi(username.trim(), password)
  const user: SessionUser = {
    id: result.user.id,
    name: result.user.name,
    permissions: result.user.permissions,
  }
  state.user = user
  saveAuth({
    accessToken: result.tokens.accessToken,
    refreshToken: result.tokens.refreshToken,
    user,
  })
  return user
}

/** 登出：先作废服务端 refresh，再清本地凭证（服务端不可达也要能退出） */
export async function logout(): Promise<void> {
  try {
    await logoutApi()
  } catch {
    // 忽略：本地凭证照常清理
  }
  clearSession()
}

export function clearSession(): void {
  clearAuth()
  state.user = null
}

/**
 * 刷新页面后恢复会话：
 * 先用 localStorage 里的用户信息渲染（避免白屏），再用 /auth/me 校准权限。
 * 网络异常时保留缓存用户，不把用户踢回登录页；仅 401 才视为凭证失效。
 */
export async function restoreSession(): Promise<void> {
  if (state.ready) return
  state.ready = true
  if (!hasAuth()) return

  const cached = readStoredUser<SessionUser>()
  if (cached?.permissions) state.user = cached
  state.restoring = true
  try {
    const me = await meApi()
    const user: SessionUser = {
      id: me.id,
      name: cached?.name ?? me.username,
      permissions: me.permissions,
    }
    state.user = user
    saveAuth({ user })
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) state.user = null
  } finally {
    state.restoring = false
  }
}
