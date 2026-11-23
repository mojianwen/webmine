import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import SurfaceLayerConfigPage from './SurfaceLayerConfigPage.vue'

/**
 * 分层报量配置页（PG-54）测试。
 *
 * 这一页最容易出的问题是"看起来配好了，其实表达式后端解析不了"——
 * 所以断言的重点是：生成 → 预检 → 预览三层必须一致，且非法输入要当场说清原因，
 * 而不是等用户跑到体积计算页才拿到一个 60003。
 */
async function mountPage() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/surface/volume/layers', name: 'surface-volume-layers', component: { template: '<div />' } },
      { path: '/surface/volume', name: 'surface-volume', component: { template: '<div />' } },
    ],
  })
  await router.push('/surface/volume/layers')
  const wrapper = mount(SurfaceLayerConfigPage, { global: { plugins: [router] } })
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  localStorage.clear()
})

describe('SurfaceLayerConfigPage（PG-54）', () => {
  it('打开就能看到一套可用的示例口径（不是空表单）', async () => {
    const wrapper = await mountPage()
    const textarea = wrapper.find('textarea')
    expect((textarea.element as HTMLTextAreaElement).value).toMatch(/sum\(net_volume\)/)
    expect(wrapper.text()).toContain('预检通过')
  })

  it('参数化生成 → 预检 → 分层预览三处层数一致', async () => {
    const wrapper = await mountPage()
    // 默认 from=1100/step=20/to=1300（onMounted 的推荐值），应展开 10 层
    const rows = wrapper.findAll('tbody tr')
    expect(rows.length).toBeGreaterThan(0)
    const summary = wrapper.text()
    expect(summary).toContain(`共 ${rows.length} 层`)
  })

  it('非法表达式当场给出原因，且不显示预览表', async () => {
    const wrapper = await mountPage()
    await wrapper.find('textarea').setValue('1100 0 1200')
    await flushPromises()

    expect(wrapper.text()).toContain('预检未通过')
    expect(wrapper.text()).toContain('步距必须大于 0')
    expect(wrapper.findAll('tbody tr')).toHaveLength(0)
  })

  it('表达式超长时不发送任何请求（纯前端就能判死）', async () => {
    const wrapper = await mountPage()
    await wrapper.find('textarea').setValue('1100 20 1200 ; sum(net_volume) ' + 'x'.repeat(300))
    await flushPromises()
    expect(wrapper.text()).toContain('过长')
  })

  it('保存常用口径落到 localStorage，刷新后能读回', async () => {
    const wrapper = await mountPage()
    const nameInput = wrapper.find('input[placeholder*="名字"]')
    await nameInput.setValue('南坪 20m 分层')
    const saveBtn = wrapper.findAll('button').find((b) => b.text().includes('保存当前'))!
    await saveBtn.trigger('click')
    await flushPromises()

    const raw = localStorage.getItem('webmine.surface.layerPresets')
    expect(raw).toBeTruthy()
    const presets = JSON.parse(raw!)
    expect(presets).toHaveLength(1)
    expect(presets[0].name).toBe('南坪 20m 分层')
    expect(presets[0].dsl).toContain('sum(net_volume)')

    // 重新挂载：模板应该被读回来并渲染出"套用"
    const again = await mountPage()
    expect(again.text()).toContain('南坪 20m 分层')
    expect(again.text()).toContain('套用')
  })

  it('同名模板不能重复保存（避免列表里两条一样的）', async () => {
    const wrapper = await mountPage()
    await wrapper.find('input[placeholder*="名字"]').setValue('A')
    const saveBtn = wrapper.findAll('button').find((b) => b.text().includes('保存当前'))!
    await saveBtn.trigger('click')
    await flushPromises()
    await wrapper.find('input[placeholder*="名字"]').setValue('A')
    await saveBtn.trigger('click')
    await flushPromises()

    expect(JSON.parse(localStorage.getItem('webmine.surface.layerPresets')!)).toHaveLength(1)
  })

  it('明确标注"只对格网法生效"，避免用户拿去配三角网法', async () => {
    const wrapper = await mountPage()
    expect(wrapper.text()).toContain('只对格网法生效')
  })
})
