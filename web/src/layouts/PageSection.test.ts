import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import PageSection from './PageSection.vue'
import Tooltip from '../ui/tooltip/Tooltip.vue'

/**
 * 页面区块头部：功能描述不再常驻一行，改成标题的悬停提示（节省标题栏高度）。
 */
describe('PageSection 标题描述', () => {
  it('有描述时：正文不显示描述文本，标题挂上 Tooltip 触发器', () => {
    const wrapper = mount(PageSection, {
      props: {
        title: '任务中心',
        description: '异步任务列表、进度追踪与一键重试。',
      },
      slots: { default: '<div>正文</div>' },
      global: { stubs: { teleport: true } },
    })

    expect(wrapper.find('h2').text()).toContain('任务中心')
    expect(wrapper.find('h2').classes()).toContain('cursor-help')
    expect(wrapper.findComponent(Tooltip).exists()).toBe(true)
    // 描述文本不在页面正文里（只有悬停时才由 Tooltip 展示）
    expect(wrapper.text()).not.toContain('异步任务列表')
    expect(wrapper.text()).toContain('正文')
  })

  it('没有描述时不挂 Tooltip，也不出现提示图标', () => {
    const wrapper = mount(PageSection, {
      props: { title: '系统参数' },
      global: { stubs: { teleport: true } },
    })

    expect(wrapper.findComponent(Tooltip).exists()).toBe(false)
    expect(wrapper.find('h2').classes()).not.toContain('cursor-help')
    expect(wrapper.find('h2 svg').exists()).toBe(false)
  })

  it('未传 description 但给了 description 插槽时同样走提示', async () => {
    const wrapper = mount(PageSection, {
      props: { title: '坐标系配置' },
      slots: { description: '<span>平面坐标系与投影参数</span>' },
      global: { stubs: { teleport: true } },
    })
    await wrapper.vm.$nextTick()

    expect(wrapper.findComponent(Tooltip).exists()).toBe(true)
    expect(wrapper.text()).not.toContain('平面坐标系与投影参数')
  })
})
