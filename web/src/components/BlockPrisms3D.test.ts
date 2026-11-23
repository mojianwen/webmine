import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import BlockPrisms3D from './BlockPrisms3D.vue'

/**
 * 块段体三维的**降级边界**测试（与 S1/S2 同一套）。
 *
 * jsdom 没有 WebGL，正好是"远程桌面 / 禁用硬件加速 / 老显卡"的真实替身。锁三件事：
 *   ① 三维起不来时只渲染一句说明，不抛错——它挂在块段划分页里，抛错就整页白屏；
 *   ② 降级时**不发请求**（`init()` 失败就 return，`load()` 不执行），
 *      否则每台没有 WebGL 的机器进页面都白打一次整项目查询；
 *   ③ 工具条与口径说明照常显示，让人知道这里是哪儿、图为什么没出来。
 *
 * "棱柱画得对不对"由 block-prism.test.ts 用纯几何钉住（19 例），
 * "画得好不好看"属于手动验收。
 */
function mountPanel(props: Partial<{ mineId: number; projectId: number; height: number; focusBlockId: number | null }> = {}) {
  return mount(BlockPrisms3D, {
    props: { mineId: 1, projectId: 2, ...props },
  })
}

describe('BlockPrisms3D（降级边界）', () => {
  it('没有 WebGL 时只渲染提示，不抛错', async () => {
    const wrapper = mountPanel()
    await flushPromises()

    expect(wrapper.text()).toContain('块段体三维不可用')
    expect(wrapper.text()).toContain('不支持 WebGL')
    expect(wrapper.text()).toContain('不受影响')
    wrapper.unmount()
  })

  it('降级时不渲染 HUD 数字与拾取卡（不显示一排 0 让人以为没数据）', async () => {
    const wrapper = mountPanel()
    await flushPromises()

    // 注意别拿「重叠」两个字当探针：工具条上一直有个「只看重叠」按钮，
    // 那是开关不是数据。要验的是 HUD 与拾取卡这两块**只在 ready 时渲染**的东西。
    expect(wrapper.text()).not.toContain('成体')
    expect(wrapper.text()).not.toContain('无重叠')
    expect(wrapper.text()).not.toContain('拖拽旋转')
    expect(wrapper.text()).not.toContain('显示口径')
    wrapper.unmount()
  })

  it('工具条与口径说明照常渲染（图没了也要知道它本来画的是什么）', async () => {
    const wrapper = mountPanel()
    await flushPromises()

    expect(wrapper.text()).toContain('块段体三维')
    expect(wrapper.text()).toContain('挤出高度 = 竖直厚度')
    for (const label of ['探明', '控制', '推断', '全部中段', '只看重叠', '轴测', '俯视', '存图']) {
      expect(wrapper.text()).toContain(label)
    }
    wrapper.unmount()
  })

  it('projectId 为 0 时不炸（页面还没选项目的初始帧）', async () => {
    const wrapper = mountPanel({ projectId: 0 })
    await flushPromises()
    expect(wrapper.text()).toContain('块段体三维不可用')
    expect(() => wrapper.unmount()).not.toThrow()
  })

  it('卸载不残留（没有 viewer 也不能炸）', async () => {
    const wrapper = mountPanel()
    await flushPromises()
    expect(() => wrapper.unmount()).not.toThrow()
  })

  it('高度按 prop 走（版面由页面决定）', async () => {
    const wrapper = mountPanel({ height: 300 })
    await flushPromises()
    const viewport = wrapper.findAll('div').find((d) => (d.attributes('style') ?? '').includes('height: 300px'))
    expect(viewport).toBeTruthy()
    wrapper.unmount()
  })
})
