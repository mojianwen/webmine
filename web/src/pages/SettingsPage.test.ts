import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import SettingsPage from './SettingsPage.vue'

/**
 * 系统参数（PG-80）挂载测试。
 *
 * 守四件事：
 *   ① **数值输入框必须是 type="text"**。Vue 的 v-model 遇到 type="number" 会把输入
 *      强转成 number，用户敲 "-" 或 "1." 的瞬间值变成 NaN、输入框清空。
 *      这条只能用测试锁，靠 code review 一定会被"顺手改成 number 更语义化"。
 *   ② 只读项（db.schema_version / app.version）看得见、改不了，且写明"系统维护"；
 *   ③ 保存时回传的是**界面这一行的版本号**，不做任何兜底；
 *   ④ 保存成功后用响应里的新版本就地更新，连改两次不会第二次报"已被他人修改"。
 */
const api = vi.hoisted(() => ({
  getSettingsApi: vi.fn(),
  updateSettingApi: vi.fn(),
  listMinesApi: vi.fn(),
}))

vi.mock('../api/ops', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/ops')>()
  return {
    ...actual,
    getSettingsApi: api.getSettingsApi,
    updateSettingApi: api.updateSettingApi,
  }
})

vi.mock('../api/admin', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/admin')>()
  return { ...actual, listMinesApi: api.listMinesApi }
})

vi.mock('../composables/useMine', () => ({
  useMine: () => ({ mineId: { value: 2 }, ensureMine: vi.fn() }),
}))

function settingRow(over: Record<string, unknown> = {}) {
  return {
    key: 'geo.maxImportRows',
    value: 50000,
    valueType: 'number',
    note: '单次导入行数上限',
    editable: true,
    mineId: null,
    version: 1,
    updatedAt: '2026-11-01T09:00:00+08:00',
    updatedBy: 'admin',
    ...over,
  }
}

function settings(over: Record<string, unknown> = {}) {
  return {
    groups: [
      {
        key: 'geo',
        label: '地质数据',
        items: [
          settingRow(),
          settingRow({ key: 'geo.topgrade.percentile', value: 97.5, note: '特高品位分位数' }),
        ],
      },
      {
        key: 'db',
        label: '数据库',
        items: [
          settingRow({
            key: 'db.schema_version',
            value: 28,
            valueType: 'number',
            note: '数据库迁移序号',
            editable: false,
          }),
        ],
      },
    ],
    mineId: 2,
    ...over,
  }
}

beforeEach(() => {
  api.getSettingsApi.mockReset()
  api.updateSettingApi.mockReset()
  api.listMinesApi.mockReset()
  api.getSettingsApi.mockResolvedValue(settings())
  api.listMinesApi.mockResolvedValue({ items: [{ id: 2, name: 'QA金矿' }] })
  api.updateSettingApi.mockResolvedValue(
    settingRow({ value: 60000, version: 2, updatedBy: 'admin' }),
  )
})

describe('系统参数页（PG-80）', () => {
  it('按分组渲染，页头带当前矿山', async () => {
    const w = mount(SettingsPage)
    await flushPromises()

    expect(api.getSettingsApi).toHaveBeenCalledTimes(1)
    // 勾了"只看当前矿山"就应把 mineId 传下去
    expect(api.getSettingsApi.mock.calls[0][0]).toBe(2)
    expect(w.text()).toContain('地质数据')
    expect(w.text()).toContain('数据库')
    expect(w.findAll('[data-test="setting-row"]')).toHaveLength(3)
  })

  it('数值参数用 text 输入框，不是 number', async () => {
    const w = mount(SettingsPage)
    await flushPromises()

    const inputs = w.findAll('input[type="number"]')
    expect(inputs, 'type="number" 会被 Vue 强转成 number，用户敲 "-" 或 "1." 时输入框会被清空').toHaveLength(0)

    // 数值项应当是 text + inputmode=decimal
    const numeric = w.findAll('[data-test="setting-row"]')[0].find('input[type="text"]')
    expect(numeric.exists()).toBe(true)
    expect(numeric.attributes('inputmode')).toBe('decimal')
  })

  it('只读项看得见但改不了，并标注「系统维护」', async () => {
    const w = mount(SettingsPage)
    await flushPromises()

    const rows = w.findAll('[data-test="setting-row"]')
    const dbRow = rows[2]
    expect(dbRow.text()).toContain('db.schema_version')
    expect(dbRow.text()).toContain('系统维护')
    // 只读项不应给保存按钮（给了也只是点了报错）
    expect(dbRow.findAll('[data-test="setting-save"]')).toHaveLength(0)
    expect(dbRow.find('input').attributes('disabled')).toBeDefined()
  })

  it('未改动时保存按钮禁用，改了才可点', async () => {
    const w = mount(SettingsPage)
    await flushPromises()

    const saveBtn = w.findAll('[data-test="setting-save"]')[0]
    expect(saveBtn.attributes('disabled')).toBeDefined()

    await w.findAll('[data-test="setting-row"]')[0].find('input').setValue('60000')
    expect(w.findAll('[data-test="setting-save"]')[0].attributes('disabled')).toBeUndefined()
  })

  it('保存回传界面上的版本号，并用响应的新版本就地更新', async () => {
    const w = mount(SettingsPage)
    await flushPromises()

    const input = w.findAll('[data-test="setting-row"]')[0].find('input')
    await input.setValue('60000')
    await w.findAll('[data-test="setting-save"]')[0].trigger('click')
    await flushPromises()

    expect(api.updateSettingApi).toHaveBeenCalledTimes(1)
    const [key, payload] = api.updateSettingApi.mock.calls[0]
    expect(key).toBe('geo.maxImportRows')
    // version 必须是界面上那条的（1），不能兜底成别的值
    expect(payload.version).toBe(1)
    expect(payload.value).toBe(60000)
    expect(payload.mineId).toBe(2)

    // 就地更新后按钮重新变灰（值已与草稿一致），版本号也跟着走
    expect(w.findAll('[data-test="setting-save"]')[0].attributes('disabled')).toBeDefined()
    expect(w.text()).toContain('v2')
  })

  it('数值填非数字时拦住，不发请求', async () => {
    const w = mount(SettingsPage)
    await flushPromises()

    await w.findAll('[data-test="setting-row"]')[0].find('input').setValue('abc')
    await w.findAll('[data-test="setting-save"]')[0].trigger('click')
    await flushPromises()

    expect(api.updateSettingApi).not.toHaveBeenCalled()
  })

  it('关键字过滤后仍能定位到具体参数', async () => {
    const w = mount(SettingsPage)
    await flushPromises()

    await w.find('[data-test="setting-search"]').setValue('percentile')
    const rows = w.findAll('[data-test="setting-row"]')
    expect(rows).toHaveLength(1)
    expect(rows[0].text()).toContain('geo.topgrade.percentile')
  })
})
