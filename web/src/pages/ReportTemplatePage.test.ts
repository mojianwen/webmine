import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import ReportTemplatePage from './ReportTemplatePage.vue'

/**
 * 报表模板映射（PG-70）挂载测试。
 *
 * 守四件"后端对了、页面却把用户堵死"的事：
 *   ① 打开就要选中一套模板并显示它的列映射——空白表单会让用户以为模板都没了；
 *   ② 缺必需列时**保存按钮必须不可用**，并明确说是哪几列（80001 的前端前置）；
 *   ③ "按字段顺序铺满"要真的能一键补齐（这是新建模板最常用的动作）；
 *   ④ 内置模板不给"停用"入口——删了下次补种又回来，用户会以为删除失效。
 */
const api = vi.hoisted(() => ({
  listTemplatesApi: vi.fn(),
  saveTemplateApi: vi.fn(),
  deleteTemplateApi: vi.fn(),
  myMinesApi: vi.fn(),
}))

vi.mock('../api/output', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/output')>()
  return {
    ...actual,
    listTemplatesApi: api.listTemplatesApi,
    saveTemplateApi: api.saveTemplateApi,
    deleteTemplateApi: api.deleteTemplateApi,
  }
})

vi.mock('../api/system', () => ({
  myMinesApi: api.myMinesApi,
  loginApi: vi.fn(),
  logoutApi: vi.fn(),
  meApi: vi.fn(),
  changePasswordApi: vi.fn(),
  monitorSummary: vi.fn(),
}))

vi.mock('../stores/session', () => ({
  hasPermission: () => true,
  isLoggedIn: { value: true },
  session: { value: null },
  restoreSession: vi.fn(),
  useSession: vi.fn(),
  logout: vi.fn(),
  roleLabel: vi.fn(),
}))

const blockFields = [
  { key: 'blockNo', label: '块段号', kind: 'text', decimals: 0, required: true, summable: false },
  { key: 'volume', label: '体积(m³)', kind: 'numeric', decimals: 2, required: true, summable: true },
  { key: 'tonnage', label: '吨位(t)', kind: 'numeric', decimals: 2, required: true, summable: true },
  { key: 'grade', label: '品位', kind: 'numeric', decimals: 2, required: true, summable: false },
  { key: 'metal', label: '金属量(t)', kind: 'numeric', decimals: 4, required: true, summable: true },
]

function tpl(over: Record<string, unknown> = {}) {
  return {
    id: 3,
    code: 'STD-BLOCK',
    name: '块段法储量表（标准）',
    dataSource: 'block',
    dataSourceLabel: '块段法块段表',
    fileId: null,
    sheetName: '',
    mapping: { A5: 'blockNo', B5: 'volume', C5: 'tonnage', D5: 'grade', E5: 'metal' },
    summaryDims: [{ by: 'level', label: '中段' }],
    headerFields: { mineName: 'A1', reportName: 'A2', crsName: 'A3' },
    isDefault: true,
    version: 1,
    builtin: true,
    missingFields: [],
    rowStart: 5,
    columnCount: 5,
    columns: [
      { cell: 'A5', col: 1, field: 'blockNo', label: '块段号', kind: 'text' },
      { cell: 'B5', col: 2, field: 'volume', label: '体积(m³)', kind: 'numeric' },
      { cell: 'C5', col: 3, field: 'tonnage', label: '吨位(t)', kind: 'numeric' },
      { cell: 'D5', col: 4, field: 'grade', label: '品位', kind: 'numeric' },
      { cell: 'E5', col: 5, field: 'metal', label: '金属量(t)', kind: 'numeric' },
    ],
    updatedAt: '2026-11-26 10:00',
    ...over,
  }
}

const listResult = {
  items: [tpl()],
  dataSources: [
    {
      code: 'block',
      label: '块段法块段表',
      unit: '',
      fields: blockFields,
    },
  ],
  dimensions: [
    { by: 'level', label: '中段' },
    { by: 'category', label: '储量类别' },
    { by: 'period', label: '期间' },
  ],
}

function buttonByText(wrapper: ReturnType<typeof mount>, text: string) {
  const hit = wrapper.findAll('button').find((b) => b.text().includes(text))
  if (!hit) throw new Error('找不到按钮：' + text)
  return hit
}

async function mountPage() {
  const wrapper = mount(ReportTemplatePage)
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  vi.clearAllMocks()
  api.myMinesApi.mockResolvedValue({ items: [2] })
  api.listTemplatesApi.mockResolvedValue(listResult)
})

describe('ReportTemplatePage', () => {
  it('打开页面选中第一套模板并列出它的列映射', async () => {
    const wrapper = await mountPage()
    // 左侧列表
    expect(wrapper.text()).toContain('块段法储量表（标准）')
    // 右侧列映射：5 行（与 columns 数一致）
    const selects = wrapper.findAll('select').filter((s) => s.text().includes('块段号'))
    expect(selects.length).toBeGreaterThan(0)
    // 表头字段落位带出了模板里配的 A1/A2/A3
    const inputs = wrapper.findAll('input')
    const values = inputs.map((i) => (i.element as HTMLInputElement).value)
    expect(values).toContain('A1')
    expect(values).toContain('A2')
    expect(values).toContain('A3')
  })

  it('缺必需列时禁用保存并列出缺的列', async () => {
    const partial = tpl({
      missingFields: ['tonnage', 'metal'],
      columns: [
        { cell: 'A5', col: 1, field: 'blockNo', label: '块段号', kind: 'text' },
        { cell: 'B5', col: 2, field: 'volume', label: '体积(m³)', kind: 'numeric' },
        { cell: 'C5', col: 3, field: 'grade', label: '品位', kind: 'numeric' },
      ],
      columnCount: 3,
    })
    api.listTemplatesApi.mockResolvedValue({ ...listResult, items: [partial] })
    const wrapper = await mountPage()

    expect(wrapper.text()).toContain('还缺必需列')
    expect(wrapper.text()).toContain('吨位')
    expect(wrapper.text()).toContain('金属量')
    const save = buttonByText(wrapper, '保存')
    expect(save.attributes('disabled')).toBeDefined()
  })

  it('按字段顺序铺满后补齐全部必需列', async () => {
    const partial = tpl({
      missingFields: ['tonnage', 'metal'],
      columns: [{ cell: 'A5', col: 1, field: 'blockNo', label: '块段号', kind: 'text' }],
      columnCount: 1,
    })
    api.listTemplatesApi.mockResolvedValue({ ...listResult, items: [partial] })
    const wrapper = await mountPage()
    expect(wrapper.text()).toContain('还缺必需列')

    await buttonByText(wrapper, '按字段顺序铺满').trigger('click')
    await flushPromises()

    expect(wrapper.text()).not.toContain('还缺必需列')
    expect(buttonByText(wrapper, '保存').attributes('disabled')).toBeUndefined()
  })

  it('保存时把列映射转成"单元格→字段"的对象（并大写单元格）', async () => {
    api.saveTemplateApi.mockResolvedValue(tpl({ name: '改过的名字' }))
    const wrapper = await mountPage()

    const nameInput = wrapper.find('#tpl-name')
    await nameInput.setValue('改过的名字')
    await buttonByText(wrapper, '保存').trigger('click')
    await flushPromises()

    expect(api.saveTemplateApi).toHaveBeenCalledTimes(1)
    const [, payload] = api.saveTemplateApi.mock.calls[0]
    expect(payload.name).toBe('改过的名字')
    expect(payload.mapping).toMatchObject({ A5: 'blockNo', B5: 'volume' })
    // 更新必须带版本号，否则后端当作新建（撞唯一索引）
    expect(payload.version).toBe(1)
  })

  it('内置模板不给停用入口', async () => {
    const wrapper = await mountPage()
    expect(wrapper.text()).toContain('内置')
    expect(wrapper.findAll('button').some((b) => b.text().includes('停用'))).toBe(false)
  })

  it('「新建模板」在模板列表标题行，点击后进入新建态', async () => {
    const wrapper = await mountPage()
    const btn = buttonByText(wrapper, '新建模板')
    // 入口与「模板（n）」标题同处左侧列表卡片头部
    expect(btn.element.parentElement?.textContent).toContain('模板（1）')
    await btn.trigger('click')
    await flushPromises()
    // 编码/数据源放开可填，保存因缺名称与必需列保持禁用
    expect(wrapper.find('#tpl-code').attributes('disabled')).toBeUndefined()
    expect(buttonByText(wrapper, '保存').attributes('disabled')).toBeDefined()
  })
})
