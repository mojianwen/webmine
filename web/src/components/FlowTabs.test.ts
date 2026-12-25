import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import FlowTabs from './FlowTabs.vue'

describe('FlowTabs', () => {
  it('渲染三业务页签，默认展示三维矿体建模画板', () => {
    const wrapper = mount(FlowTabs)

    const tabs = wrapper.findAll('[role="tab"]')
    expect(tabs.map((t) => t.text())).toEqual(['三维矿体建模', '巷道测量数字化', '表面模型算量'])
    expect(tabs[0]!.attributes('aria-selected')).toBe('true')

    // 原生画板：阶段卡 / 节点徽标 / 成果盒 / 反哺标签齐全，不再有 iframe
    expect(wrapper.find('iframe').exists()).toBe(false)
    expect(wrapper.text()).toContain('勘查准备')
    expect(wrapper.text()).toContain('勘查数据整编')
    expect(wrapper.text()).toContain('阶段成果 ①')
    expect(wrapper.text()).toContain('成果反哺')
    expect(wrapper.findAll('.badge')).toHaveLength(6)
    expect(wrapper.findAll('.artifact')).toHaveLength(3)
  })

  it('切换页签渲染对应画板内容', async () => {
    const wrapper = mount(FlowTabs)

    await wrapper.findAll('[role="tab"]')[1]!.trigger('click')
    expect(wrapper.text()).toContain('外业采集')
    expect(wrapper.text()).toContain('断面测量采集')
    expect(wrapper.text()).toContain('算量出数')

    await wrapper.findAll('[role="tab"]')[2]!.trigger('click')
    expect(wrapper.text()).toContain('数据准备')
    expect(wrapper.text()).toContain('建模分析')
    expect(wrapper.text()).toContain('算量出图')
  })

  it('画板节点示意图来自原始文档（SVG 原文注入）', () => {
    const wrapper = mount(FlowTabs)

    // 每个节点一张 216x112 示意图，三阶段图标 + 成果盒图标各三张
    expect(wrapper.findAll('.pic-inner svg')).toHaveLength(6)
    expect(wrapper.findAll('.cat-icon svg')).toHaveLength(3)
    expect(wrapper.findAll('.a-icon svg')).toHaveLength(3)
  })
})
