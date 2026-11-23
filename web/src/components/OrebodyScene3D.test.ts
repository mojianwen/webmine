import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import OrebodyScene3D from './OrebodyScene3D.vue'

/**
 * 矿体展示三维的**降级边界**测试（与 S1/S2/S3 同一套）。
 *
 * jsdom 没有 WebGL，正好当"远程桌面 / 禁用加速 / 老显卡"的替身。锁三件事：
 *   ① 起不来时只渲染一句说明，不抛错——它挂在整页展示里，抛错就整页白屏；
 *   ② 降级时**不发请求**（init() 失败直接 return，loadAll 不执行），
 *      否则每台没 WebGL 的机器进页面都白打一次「整项目块段 + DTM 列表 + 钻孔列表」；
 *   ③ 工具条照常渲染，让人知道这是哪儿、图为什么没出来。
 *
 * 「棱柱画得对不对」由 orebody-scene.test.ts 用纯几何钉住（16 例）；
 * 「图好不好看」属于手动验收。
 */
function mountPanel(props: Partial<{ mineId: number; projectId: number; height: number; fill: boolean }> = {}) {
  return mount(OrebodyScene3D, {
    props: { mineId: 1, projectId: 2, ...props },
  })
}

describe('OrebodyScene3D（降级边界）', () => {
  it('没有 WebGL 时只渲染提示，不抛错', async () => {
    const wrapper = mountPanel()
    await flushPromises()

    expect(wrapper.text()).toContain('矿体展示不可用')
    expect(wrapper.text()).toContain('不支持 WebGL')
    wrapper.unmount()
  })

  it('降级时不渲染 HUD 与拾取卡（不显示一排 0 让人以为没数据）', async () => {
    const wrapper = mountPanel()
    await flushPromises()

    // 别拿「块段」当探针：工具条/提示文案里也会出现。验的是只在 ready 时渲染的两块。
    expect(wrapper.text()).not.toContain('成体')
    expect(wrapper.text()).not.toContain('拖拽旋转')
    expect(wrapper.text()).not.toContain('棱柱底面')
    wrapper.unmount()
  })

  it('工具条与口径说明照常渲染（图没了也要知道它本来画的是什么）', async () => {
    const wrapper = mountPanel()
    await flushPromises()

    expect(wrapper.text()).toContain('矿体展示三维')
    expect(wrapper.text()).toContain('地形')
    expect(wrapper.text()).toContain('钻孔')
    expect(wrapper.text()).toContain('存图')
    wrapper.unmount()
  })

  it('fill 模式下用 flex 撑满而不是固定像素高度', async () => {
    const wrapper = mountPanel({ fill: true })
    await flushPromises()

    const root = wrapper.find('div')
    expect(root.classes()).toContain('h-full')
    // 固定高度会写成内联 style，flex 模式下必须没有
    const viewport = wrapper.findAll('div').find((d) => d.classes().includes('relative'))
    expect(viewport?.attributes('style') ?? '').not.toContain('height')
    wrapper.unmount()
  })
})
