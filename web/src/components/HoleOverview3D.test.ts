import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import HoleOverview3D from './HoleOverview3D.vue'

/**
 * 钻孔三维总览的**降级边界**测试（与 S1/S2/S3 同一套）。
 *
 * jsdom 没有 WebGL，正好是"远程桌面 / 禁用硬件加速"的真实替身。锁三件事：
 *   ① 三维起不来时只渲染一句说明，不抛错——它挂在钻孔库总览页里，抛错就整页白屏；
 *   ② 降级时**不发任何请求**（`init()` 失败就 return），否则每台没有 WebGL 的机器
 *      进页面都白打一次"整库钻孔"查询（最多 20 页）；
 *   ③ 工具条与口径说明照常显示，让人知道这里是哪儿、图为什么没出来。
 *
 * "孔画得对不对 / 量得准不准"由 hole-overview.test.ts 与 measure.test.ts 钉住。
 */
const api = vi.hoisted(() => ({ listHolesApi: vi.fn() }))

vi.mock('../api/geo', () => ({ listHolesApi: api.listHolesApi }))

function mountPanel(props: Partial<{ mineId: number | null; datasetId: number; height: number }> = {}) {
  return mount(HoleOverview3D, {
    props: { mineId: 1, datasetId: 2, ...props },
  })
}

describe('HoleOverview3D（降级边界）', () => {
  it('没有 WebGL 时只渲染提示，不抛错，也不发请求', async () => {
    api.listHolesApi.mockReset()
    const wrapper = mountPanel()
    await flushPromises()

    expect(wrapper.text()).toContain('钻孔三维总览不可用')
    expect(wrapper.text()).toContain('不支持 WebGL')
    expect(wrapper.text()).toContain('列表视图')
    expect(api.listHolesApi).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('降级时不渲染 HUD 数字与测量按钮（不显示一排 0 让人以为没数据）', async () => {
    const wrapper = mountPanel()
    await flushPromises()

    // 探针只挑"只在 ready 时才会渲染"的 HUD 文案。
    // 别用「在工作平面」这种词：它出现在右栏固定的口径说明里，属控件不是数据。
    expect(wrapper.text()).not.toContain('总进尺')
    expect(wrapper.text()).not.toContain('直孔/斜孔')
    expect(wrapper.text()).not.toContain('拖拽旋转')
    wrapper.unmount()
  })

  it('工具条与口径说明照常渲染（图没了也要知道它本来画什么）', async () => {
    const wrapper = mountPanel()
    await flushPromises()

    expect(wrapper.text()).toContain('钻孔三维总览')
    expect(wrapper.text()).toContain('孔底按')
    for (const label of ['轴测', '俯视', '正视', '孔号', '刻度', '自转', '复位']) {
      expect(wrapper.text()).toContain(label)
    }
    // 右栏的搜索/测量面板属"控件"，降级时仍在（用户可以先看懂这里能做什么）
    expect(wrapper.text()).toContain('搜索与定位')
    expect(wrapper.text()).toContain('测量')
    wrapper.unmount()
  })

  it('mineId 为 null / datasetId 为 0 时不炸（页面首帧）', async () => {
    const wrapper = mountPanel({ mineId: null, datasetId: 0 })
    await flushPromises()
    expect(wrapper.text()).toContain('钻孔三维总览不可用')
    expect(() => wrapper.unmount()).not.toThrow()
  })

  it('卸载不残留（没有 viewer 也不能炸）', async () => {
    const wrapper = mountPanel()
    await flushPromises()
    expect(() => wrapper.unmount()).not.toThrow()
  })

  it('高度按 prop 走（版面由页面决定）', async () => {
    const wrapper = mountPanel({ height: 480 })
    await flushPromises()
    const viewport = wrapper.findAll('div').find((d) => (d.attributes('style') ?? '').includes('height: 480px'))
    expect(viewport).toBeTruthy()
    wrapper.unmount()
  })

  const tokens = (el: { attributes: (n: string) => string | undefined }) =>
    (el.attributes('class') ?? '').split(/\s+/).filter(Boolean)

  it('fill 模式：窄屏视口保留固定高度，且不能带裸 flex-1', async () => {
    // 真实踩过的坑：视口同时带 flex-1 + h-[420px] 时，窄屏是竖向 flex，
    // flex-basis:0 会盖掉 height → 视口被压成 0，绝对定位的 HUD 溢出去糊在工具条上。
    const wrapper = mount(HoleOverview3D, { props: { mineId: 1, datasetId: 2, fill: true } })
    await flushPromises()
    const viewport = wrapper.findAll('div').find((d) => tokens(d).includes('h-[420px]'))
    expect(viewport).toBeTruthy()
    const t = tokens(viewport!)
    expect(t).toContain('lg:flex-1')
    expect(t).not.toContain('flex-1')
    wrapper.unmount()
  })

  it('fill 模式：定高链只挂在 lg 上（窄屏回自然高度，不带裸 flex/flex-1）', async () => {
    const wrapper = mount(HoleOverview3D, { props: { mineId: 1, datasetId: 2, fill: true } })
    await flushPromises()
    const t = tokens(wrapper.find('div'))
    expect(t).toContain('lg:flex')
    expect(t).toContain('lg:min-h-0')
    expect(t).not.toContain('flex')
    expect(t).not.toContain('min-h-0')
    wrapper.unmount()
  })

  it('非 fill 模式不引入任何定高链（详情页/嵌入用法完全不受影响）', async () => {
    const wrapper = mountPanel({ height: 480 })
    await flushPromises()
    const t = tokens(wrapper.find('div'))
    expect(t.some((c) => c.startsWith('lg:flex'))).toBe(false)
    expect(t).not.toContain('lg:min-h-0')
    wrapper.unmount()
  })
})
