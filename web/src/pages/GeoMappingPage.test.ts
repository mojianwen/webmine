import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import GeoMappingPage from './GeoMappingPage.vue'

/**
 * 建库与字段映射页（PG-21）测试。
 *
 * 本轮补的三件事，都是"只有真点过才发现"的：
 *   ① 映射方案列表要有编辑入口，且编辑态必须回填（编码/名称/目标表/JSON 四项）；
 *   ② 编辑保存走 PUT 并带 version，不能悄悄走成 POST 建一条新方案；
 *   ③ 映射 JSON 的样例必须与后端导入解析器读的标准字段名一致——
 *      样例写错一个键，客户导入时只会"这一列没进来"，什么都不报。
 */
const api = vi.hoisted(() => ({
  listDatasetsApi: vi.fn(),
  createDatasetApi: vi.fn(),
  listFieldMappingsApi: vi.fn(),
  createFieldMappingApi: vi.fn(),
  updateFieldMappingApi: vi.fn(),
  myMinesApi: vi.fn(),
}))

vi.mock('../api/geo', () => ({
  listDatasetsApi: api.listDatasetsApi,
  createDatasetApi: api.createDatasetApi,
  listFieldMappingsApi: api.listFieldMappingsApi,
  createFieldMappingApi: api.createFieldMappingApi,
  updateFieldMappingApi: api.updateFieldMappingApi,
}))

vi.mock('../api/system', () => ({
  myMinesApi: api.myMinesApi,
  monitorSummary: vi.fn(),
  loginApi: vi.fn(),
  logoutApi: vi.fn(),
  meApi: vi.fn(),
  changePasswordApi: vi.fn(),
}))

/**
 * 弹窗内容必须渲染进 wrapper：DialogContent 内部是 reka-ui 的 DialogPortal，
 * `stubs: { teleport: true }` 只留一个空的 <teleport-stub>，把插槽整个丢掉。
 */
const teleportStub = { name: 'teleport', template: '<div class="teleport-stub"><slot /></div>' }

function mapping(over: Record<string, unknown> = {}) {
  return {
    id: 7,
    mineId: 1,
    datasetId: null,
    code: 'MAP-001',
    name: '孔口表映射',
    tableType: 'collar',
    mapping: { 钻孔号: 'hole_no', 东坐标: 'collar_e' },
    typeMap: {},
    unitMap: {},
    isReusable: false,
    createdAt: '2026-11-14T08:00:00Z',
    updatedAt: '2026-11-14T08:00:00Z',
    version: 4,
    ...over,
  }
}

async function mountPage() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/geo/mapping', name: 'geo-mapping', component: { template: '<div />' } }],
  })
  router.push('/geo/mapping')
  await router.isReady()

  const wrapper = mount(GeoMappingPage, {
    global: { plugins: [router], stubs: { teleport: teleportStub } },
  })
  await flushPromises()
  return wrapper
}

function buttonByText(wrapper: Awaited<ReturnType<typeof mountPage>>, text: string) {
  const found = wrapper.findAll('button').filter((b) => b.text().includes(text))
  if (!found.length) throw new Error(`找不到按钮：${text}（现有：${wrapper.findAll('button').map((b) => b.text()).join(' | ')}）`)
  return found[0]
}

function textareaOf(wrapper: Awaited<ReturnType<typeof mountPage>>) {
  const list = wrapper.findAll('textarea')
  if (!list.length) throw new Error('找不到映射 JSON 输入框')
  return list[0]
}

beforeEach(() => {
  api.myMinesApi.mockReset().mockResolvedValue({ items: [1] })
  api.listDatasetsApi.mockReset().mockResolvedValue({ items: [] })
  api.listFieldMappingsApi.mockReset().mockResolvedValue({ items: [mapping()] })
  api.createFieldMappingApi.mockReset().mockResolvedValue(mapping({ id: 8, code: 'MAP-NEW' }))
  api.updateFieldMappingApi.mockReset().mockResolvedValue(mapping({ version: 5 }))
})

describe('GeoMappingPage 映射方案编辑', () => {
  it('列表每行都有编辑入口，点击后回填四项并显示版本号', async () => {
    const wrapper = await mountPage()

    const edit = buttonByText(wrapper, '编辑')
    await edit.trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('编辑字段映射方案')
    const inputs = wrapper.findAll('input')
    expect(inputs[0].element.value).toBe('MAP-001')
    expect(inputs[1].element.value).toBe('孔口表映射')

    const select = wrapper.find('select').element as HTMLSelectElement
    expect(select.value).toBe('collar')

    // JSON 要按可读格式回填，而不是压成一行
    const raw = textareaOf(wrapper).element.value
    expect(raw.split('\n').length).toBeGreaterThan(1)
    expect(JSON.parse(raw)).toEqual({ 钻孔号: 'hole_no', 东坐标: 'collar_e' })

    expect(wrapper.text()).toContain('版本 v4')
    wrapper.unmount()
  })

  it('编辑保存走 PUT，带上方案 id 与乐观锁版本号', async () => {
    const wrapper = await mountPage()
    await buttonByText(wrapper, '编辑').trigger('click')
    await flushPromises()

    await wrapper.findAll('input')[1].setValue('孔口表映射（修订）')
    await buttonByText(wrapper, '保存修改').trigger('click')
    await flushPromises()

    expect(api.updateFieldMappingApi).toHaveBeenCalledTimes(1)
    const [mineId, id, payload] = api.updateFieldMappingApi.mock.calls[0]
    expect(mineId).toBe(1)
    expect(id).toBe(7)
    expect(payload).toMatchObject({
      code: 'MAP-001',
      name: '孔口表映射（修订）',
      tableType: 'collar',
      version: 4,
    })
    expect(payload.mapping).toEqual({ 钻孔号: 'hole_no', 东坐标: 'collar_e' })
    expect(api.createFieldMappingApi).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('编辑时先开新弹窗再关掉，不会把上一份内容留在新建里', async () => {
    const wrapper = await mountPage()
    await buttonByText(wrapper, '编辑').trigger('click')
    await flushPromises()
    await buttonByText(wrapper, '取消').trigger('click')
    await flushPromises()

    await buttonByText(wrapper, '新建映射方案').trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('新建字段映射方案')
    expect(wrapper.findAll('input')[0].element.value).toBe('')
    expect(wrapper.findAll('input')[1].element.value).toBe('')
    expect(textareaOf(wrapper).element.value).toBe('{}')
    expect(wrapper.text()).not.toContain('版本 v')
    wrapper.unmount()
  })

  it('新建保存走 POST，不带 version', async () => {
    const wrapper = await mountPage()
    await buttonByText(wrapper, '新建映射方案').trigger('click')
    await flushPromises()

    await wrapper.findAll('input')[0].setValue('MAP-COLLAR-02')
    await wrapper.findAll('input')[1].setValue('孔口表映射第二版')
    await buttonByText(wrapper, '保存').trigger('click')
    await flushPromises()

    expect(api.createFieldMappingApi).toHaveBeenCalledTimes(1)
    const [, payload] = api.createFieldMappingApi.mock.calls[0]
    expect(payload.code).toBe('MAP-COLLAR-02')
    expect(payload).not.toHaveProperty('version')
    expect(api.updateFieldMappingApi).not.toHaveBeenCalled()
    wrapper.unmount()
  })
})

describe('GeoMappingPage 映射 JSON 样例', () => {
  it('孔口表样例覆盖全部必填标准字段', async () => {
    const wrapper = await mountPage()
    await buttonByText(wrapper, '新建映射方案').trigger('click')
    await flushPromises()

    await buttonByText(wrapper, '填入「孔口表」样例').trigger('click')
    await flushPromises()

    const sample = JSON.parse(textareaOf(wrapper).element.value) as Record<string, string>
    expect(Object.keys(sample)).toContain('钻孔号')
    // 后端 RequiredCollarFields 逐个对上：少一个，导入时直接报「映射缺少必填字段」
    for (const field of ['hole_no', 'collar_e', 'collar_n', 'collar_z', 'depth_max']) {
      expect(Object.values(sample)).toContain(field)
    }
    wrapper.unmount()
  })

  it('切到测斜表再填，样例跟着换（不是永远给孔口那套）', async () => {
    const wrapper = await mountPage()
    await buttonByText(wrapper, '新建映射方案').trigger('click')
    await flushPromises()

    await wrapper.find('select').setValue('survey')
    await buttonByText(wrapper, '填入「测斜表」样例').trigger('click')
    await flushPromises()

    const sample = JSON.parse(textareaOf(wrapper).element.value) as Record<string, string>
    for (const field of ['hole_no', 'depth', 'azimuth', 'dip']) {
      expect(Object.values(sample)).toContain(field)
    }
    expect(Object.values(sample)).not.toContain('collar_z')
    wrapper.unmount()
  })

  it('映射 JSON 不是对象时本地拦住，不发请求', async () => {
    const wrapper = await mountPage()
    await buttonByText(wrapper, '编辑').trigger('click')
    await flushPromises()

    await textareaOf(wrapper).setValue('["hole_no"]')
    await buttonByText(wrapper, '保存修改').trigger('click')
    await flushPromises()

    expect(api.updateFieldMappingApi).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('JSON 语法错误时本地拦住，不发请求', async () => {
    const wrapper = await mountPage()
    await buttonByText(wrapper, '编辑').trigger('click')
    await flushPromises()

    await textareaOf(wrapper).setValue('{"钻孔号":')
    await buttonByText(wrapper, '保存修改').trigger('click')
    await flushPromises()

    expect(api.updateFieldMappingApi).not.toHaveBeenCalled()
    wrapper.unmount()
  })
})
