import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import AuditLogPage from './AuditLogPage.vue'

/**
 * 审计日志（PG-17）挂载测试。
 *
 * 守四件事：
 *   ① 打开就带时间范围（默认最近 7 天）——不带范围查分区表等于全表扫；
 *   ② 可见范围提示必须按后端返回的 scope 显示，不能前端自己猜：
 *      矿长看不到平台级记录是**设计如此**，不说明就成了"系统丢数据"；
 *   ③ 改前/改后要能展开看到原始 JSON（审计的价值在留痕，不在摘要）；
 *   ④ 空结果给可用的话术，不是一片空白。
 */
const api = vi.hoisted(() => ({
  listAuditApi: vi.fn(),
  listMinesApi: vi.fn(),
}))

vi.mock('../api/ops', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/ops')>()
  return { ...actual, listAuditApi: api.listAuditApi }
})

vi.mock('../api/admin', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/admin')>()
  return { ...actual, listMinesApi: api.listMinesApi }
})

function row(over: Record<string, unknown> = {}) {
  return {
    id: 11,
    mineId: 2,
    mineName: 'QA金矿',
    userId: 3,
    userName: 'qa_geo',
    source: 'web',
    action: 'user.create',
    objectType: 'sys_user',
    objectId: '7',
    before: null,
    after: { username: 'newbie' },
    ip: '127.0.0.1',
    userAgent: 'vitest',
    traceId: 'tr-1',
    createdAt: '2026-11-26T09:00:00+08:00',
    ...over,
  }
}

function result(over: Record<string, unknown> = {}) {
  return {
    items: [row()],
    total: 1,
    page: 1,
    size: 20,
    objectTypes: ['sys_user', 'sys_role'],
    actions: ['user.create', 'user.update'],
    scope: 'all',
    mineIds: [2],
    ...over,
  }
}

beforeEach(() => {
  api.listAuditApi.mockReset()
  api.listMinesApi.mockReset()
  api.listAuditApi.mockResolvedValue(result())
  api.listMinesApi.mockResolvedValue({ items: [] })
})

describe('审计日志页（PG-17）', () => {
  it('打开即加载，且带默认时间范围', async () => {
    const w = mount(AuditLogPage)
    await flushPromises()

    expect(api.listAuditApi).toHaveBeenCalledTimes(1)
    const q = api.listAuditApi.mock.calls[0][0]
    // 时间范围必须真的传下去：不传就是全分区扫描
    expect(q.from).toMatch(/^\d{4}-\d{2}-\d{2}$/)
    expect(q.to).toMatch(/^\d{4}-\d{2}-\d{2}$/)
    expect(q.page).toBe(1)

    expect(w.findAll('[data-test="audit-row"]')).toHaveLength(1)
    expect(w.text()).toContain('qa_geo')
    expect(w.text()).toContain('user.create')
  })

  it('管理员看到的范围提示写明「含平台级操作」', async () => {
    const w = mount(AuditLogPage)
    await flushPromises()
    const hint = w.find('[data-test="audit-scope"]')
    expect(hint.exists()).toBe(true)
    expect(hint.text()).toContain('平台级')
  })

  it('矿长的范围提示换成「仅自己所属矿山」', async () => {
    api.listAuditApi.mockResolvedValue(result({ scope: 'mines', mineIds: [2] }))
    const w = mount(AuditLogPage)
    await flushPromises()
    const hint = w.find('[data-test="audit-scope"]')
    expect(hint.text()).toContain('自己所属矿山')
    // 不能出现"含平台级"字样，否则矿长会去问"为什么我查不到改账号的记录"
    expect(hint.text()).not.toContain('含不属于任何矿山的平台级操作')
  })

  it('展开行能看到改后快照', async () => {
    const w = mount(AuditLogPage)
    await flushPromises()

    expect(w.find('[data-test="audit-after"]').exists()).toBe(false)
    await w.findAll('[data-test="audit-row"] button')[0].trigger('click')
    const pre = w.find('[data-test="audit-after"]')
    expect(pre.exists()).toBe(true)
    expect(pre.text()).toContain('newbie')
  })

  it('查询会把页码重置回第 1 页（否则筛完停在第 5 页会像空结果）', async () => {
    api.listAuditApi.mockResolvedValue(result({ total: 200, items: [row()] }))
    const w = mount(AuditLogPage)
    await flushPromises()

    // 先翻到第 2 页
    await w.find('[data-test="audit-next"]').trigger('click')
    await flushPromises()
    expect(api.listAuditApi.mock.calls.at(-1)?.[0].page).toBe(2)

    await w.find('[data-test="audit-search"]').trigger('click')
    await flushPromises()
    expect(api.listAuditApi.mock.calls.at(-1)?.[0].page).toBe(1)
  })

  it('空结果显示可操作的提示，而不是一片空白', async () => {
    api.listAuditApi.mockResolvedValue(result({ items: [], total: 0 }))
    const w = mount(AuditLogPage)
    await flushPromises()
    expect(w.find('[data-test="audit-empty"]').exists()).toBe(true)
    expect(w.text()).toContain('没有审计记录')
    // 空的时候不该画表头，否则看起来像"加载失败"
    expect(w.findAll('[data-test="audit-row"]')).toHaveLength(0)
  })
})
