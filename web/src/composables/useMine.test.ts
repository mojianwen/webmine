import { beforeEach, describe, expect, it, vi } from 'vitest'
import { __resetMineState, useMine } from './useMine'

/**
 * 矿山上下文（切换器）单测。
 *
 * 四条行为都会真的伤人：
 *   ① 后端只回裸 ID 数组时必须还能用（版本错配时全站业务页会一起白屏）；
 *   ② 第二次 ensureMine 不许再发请求（三十多个页面各发一次，一次点击打十条）；
 *   ③ 刷新页面要记住上次选的矿（现场只干一个矿，跳回第一个等于每次刷新都要重点）；
 *   ④ switchMine 只接受授权过的 id（否则会带着一个 403 的矿山去请求所有接口）。
 */
const api = vi.hoisted(() => ({ myMinesApi: vi.fn() }))

vi.mock('../api/system', () => ({
  myMinesApi: api.myMinesApi,
  loginApi: vi.fn(),
  logoutApi: vi.fn(),
  meApi: vi.fn(),
  changePasswordApi: vi.fn(),
  monitorSummary: vi.fn(),
}))

function mine(id: number, name: string) {
  return {
    id,
    code: `M${id}`,
    name,
    mineralType: 'Au',
    miningMode: 'underground',
    originX: 0,
    originY: 0,
    originZ: 0,
    currentCrsId: null,
    vdatumId: null,
    unitSchemeId: null,
    crsName: 'CGCS2000',
    vdatumName: '',
    unitSchemeName: '',
    isActive: true,
    version: 1,
  }
}

describe('useMine', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    __resetMineState()
  })

  it('兼容旧后端的裸 ID 数组（items: [1, 2]）', async () => {
    api.myMinesApi.mockResolvedValue({ items: [7, 9] })
    const { ensureMine, mineId, mines, currentMine } = useMine()
    expect(await ensureMine()).toBe(true)
    expect(mineId.value).toBe(7)
    expect(mines.value).toHaveLength(2)
    // 名字兜底成「矿山 #7」：宁可显示得粗糙，也不能让切换器空白
    expect(currentMine.value?.name).toBe('矿山 #7')
  })

  it('第二次 ensureMine 走缓存，不再发请求', async () => {
    api.myMinesApi.mockResolvedValue({ items: [mine(2, 'QA金矿')] })
    const a = useMine()
    await a.ensureMine()
    const b = useMine()
    expect(await b.ensureMine()).toBe(true)
    expect(api.myMinesApi).toHaveBeenCalledTimes(1)
  })

  it('并发调用只发一条请求', async () => {
    api.myMinesApi.mockResolvedValue({ items: [mine(2, 'QA金矿')] })
    const { ensureMine } = useMine()
    await Promise.all([ensureMine(), ensureMine(), ensureMine()])
    expect(api.myMinesApi).toHaveBeenCalledTimes(1)
  })

  it('切换后记住选择；只接受授权过的矿山', async () => {
    api.myMinesApi.mockResolvedValue({ items: [mine(2, 'QA金矿'), mine(5, '南坪金矿')] })
    const first = useMine()
    await first.ensureMine()
    expect(first.mineId.value).toBe(2)

    expect(first.switchMine(5)).toBe(true)
    expect(first.mineId.value).toBe(5)
    expect(first.currentMine.value?.name).toBe('南坪金矿')
    // 未授权的 id 不许切：切过去只会让所有接口回 403
    expect(first.switchMine(99)).toBe(false)
    expect(first.mineId.value).toBe(5)

    // 模拟刷新：模块状态重来、localStorage 还在 → 仍选中 5
    __resetMineStateKeepStorage()
    const second = useMine()
    await second.ensureMine()
    expect(second.mineId.value).toBe(5)
  })

  it('没有授权矿山时给出可操作的提示，且不选中任何矿', async () => {
    api.myMinesApi.mockResolvedValue({ items: [] })
    const { ensureMine, mineId, error } = useMine()
    expect(await ensureMine()).toBe(false)
    expect(mineId.value).toBeNull()
    expect(error.value?.message).toContain('没有矿山授权')
  })
})

/** 只重置内存状态，保留 localStorage（模拟刷新页面）。 */
function __resetMineStateKeepStorage() {
  const saved = localStorage.getItem('webmine-mine-id')
  __resetMineState()
  if (saved) localStorage.setItem('webmine-mine-id', saved)
}
