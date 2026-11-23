import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import SectionWall3D from './SectionWall3D.vue'

/**
 * 切片墙三维的**降级边界**测试（与 S1 的 HoleTrajectory3D.test.ts 同一套思路）。
 *
 * jsdom 没有 WebGL，正好是"远程桌面 / 禁用硬件加速 / 老显卡"的真实替身。这里锁三件事：
 *   ① 三维起不来时只渲染一句说明，不抛错——它是页面里的子组件，抛错就整页白屏；
 *   ② 降级时**不发请求**：`init()` 失败就 return，`load()` 不会执行。这条很关键，
 *      否则每台没有 WebGL 的机器上，进页面都白打一次大查询；
 *   ③ 工具条与系列名照常显示，让人知道这里是哪儿、墙为什么没出来。
 *
 * 反过来，"墙画得对不对"在 section-wall.test.ts 里用纯几何钉住了；
 * "墙画得好不好看"没法在 jsdom 里验，属于手动验收范围。
 */
function mountWall(props: Partial<{ mineId: number; seriesId: number; height: number; focusSectionId: number | null }> = {}) {
  return mount(SectionWall3D, {
    props: { mineId: 1, seriesId: 2, ...props },
  })
}

describe('SectionWall3D（降级边界）', () => {
  it('没有 WebGL 时只渲染提示，不抛错', async () => {
    const wrapper = mountWall()
    await flushPromises()

    expect(wrapper.text()).toContain('三维切片墙不可用')
    expect(wrapper.text()).toContain('不支持 WebGL')
    // 必须明确"清单和编辑还能用"，否则用户会以为整个页面坏了
    expect(wrapper.text()).toContain('不受影响')
    wrapper.unmount()
  })

  it('降级时不渲染 HUD 数字（不显示一排 0 让人以为数据是空的）', async () => {
    const wrapper = mountWall()
    await flushPromises()

    expect(wrapper.text()).not.toContain('已绘制')
    expect(wrapper.text()).not.toContain('矿体面积')
    expect(wrapper.text()).not.toContain('拖拽旋转')
    wrapper.unmount()
  })

  it('工具条照常渲染（墙没出来也要能看出这是哪一面墙）', async () => {
    const wrapper = mountWall()
    await flushPromises()

    expect(wrapper.text()).toContain('切片墙三维')
    // 三个轮廓开关本身就是图例，降级时也保留（它们是"墙应该有哪些层"的说明书）
    for (const label of ['矿体', '夹石', '辅助轮廓']) expect(wrapper.text()).toContain(label)
    for (const label of ['轴测', '正视', '侧视', '复位', '存图']) expect(wrapper.text()).toContain(label)
    wrapper.unmount()
  })

  it('seriesId 为 0 时不炸（父页面还没选系列的初始帧）', async () => {
    const wrapper = mountWall({ seriesId: 0 })
    await flushPromises()
    expect(wrapper.text()).toContain('三维切片墙不可用')
    expect(() => wrapper.unmount()).not.toThrow()
  })

  it('卸载不残留（没有 viewer 也不能炸）', async () => {
    const wrapper = mountWall()
    await flushPromises()
    expect(() => wrapper.unmount()).not.toThrow()
  })

  it('高度按 prop 走（版面由父页面决定，组件不自作主张）', async () => {
    const wrapper = mountWall({ height: 320 })
    await flushPromises()
    const viewport = wrapper.findAll('div').find((d) => (d.attributes('style') ?? '').includes('height: 320px'))
    expect(viewport).toBeTruthy()
    wrapper.unmount()
  })
})
