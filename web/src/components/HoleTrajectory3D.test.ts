import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import HoleTrajectory3D from './HoleTrajectory3D.vue'
import type { HoleDetail } from '../api/geo'

/**
 * 单孔轨迹三维的**降级边界**测试。
 *
 * jsdom 里没有 WebGL（连 WebGLRenderingContext 构造函数都没有），正好是
 * "远程桌面 / 禁用硬件加速 / 老显卡" 的真实替身。这条用例锁的是：
 *   三维起不来时，组件只渲染一句说明，绝不抛错、也不偷偷把页面搞坏——
 *   因为它是挂在 PG-22 详情页里的子组件，一旦抛错整页白屏，连数据表都看不了了。
 *
 * 反过来，"三维渲染得好不好"没法在 jsdom 里验，那属于手动验收范围。
 */

function detail(): HoleDetail {
  return {
    hole: {
      id: 7,
      mineId: 1,
      datasetId: 1,
      holeNo: 'ZK-001',
      holeType: 'inclined',
      collar: { e: 500000, n: 3200000, z: 1200 },
      depthMax: 250,
      azimuth: 90,
      dip: -60,
      trajectoryMethod: 'min_curvature',
      drilledAt: '2026-01-01',
      finalLithCode: null,
      levelId: null,
      isOutOfRange: false,
      outOfRangeNote: null,
      dataVer: 1,
      createdAt: '2026-01-01T00:00:00+08:00',
      updatedAt: '2026-01-01T00:00:00+08:00',
      version: 1,
    },
    surveys: [],
    samples: [
      {
        sample: {
          id: 1,
          mineId: 1,
          datasetId: 1,
          holeId: 7,
          sampleNo: 'ZK-001-1',
          depthFrom: 0,
          depthTo: 10,
          lithCode: null,
          assayNo: null,
          sampleMethod: null,
          sampledAt: null,
          dataVer: 1,
          createdAt: '2026-01-01T00:00:00+08:00',
          updatedAt: '2026-01-01T00:00:00+08:00',
          version: 1,
        },
        grades: [
          {
            id: 1,
            mineId: 1,
            datasetId: 1,
            sampleId: 1,
            elementCode: 'Au',
            gradeRaw: 1.2,
            gradeValue: 1.2,
            gradeUnit: 'g/t',
            isProcessed: false,
            processNote: null,
            topgradeMode: null,
            dataVer: 1,
          },
        ],
        densities: [],
      },
    ],
  }
}

describe('HoleTrajectory3D（降级边界）', () => {
  it('没有 WebGL 时只渲染提示，不抛错', async () => {
    const wrapper = mount(HoleTrajectory3D, {
      props: { detail: detail(), trajectory: null },
    })
    await flushPromises()

    expect(wrapper.text()).toContain('三维视图不可用')
    expect(wrapper.text()).toContain('已回退为数据表展示')
    // 关键：提示里要明确"下面的表还能用"，避免用户以为整页坏了
    expect(wrapper.text()).toContain('不受影响')
  })

  it('降级时不渲染 HUD 与色标（不显示一堆空数字）', async () => {
    const wrapper = mount(HoleTrajectory3D, {
      props: { detail: detail(), trajectory: null },
    })
    await flushPromises()

    expect(wrapper.text()).not.toContain('加权品位')
    expect(wrapper.text()).not.toContain('色标')
  })

  it('工具条与孔号照常渲染（三维挂了也要能看出这是哪个孔）', async () => {
    const wrapper = mount(HoleTrajectory3D, {
      props: { detail: detail(), trajectory: null },
    })
    await flushPromises()

    expect(wrapper.text()).toContain('轨迹三维')
    expect(wrapper.text()).toContain('ZK-001')
    expect(wrapper.text()).toContain('斜孔')
    expect(wrapper.text()).toContain('min_curvature')
  })

  it('卸载时不残留（没有 viewer 也不能炸）', async () => {
    const wrapper = mount(HoleTrajectory3D, {
      props: { detail: detail(), trajectory: null },
    })
    await flushPromises()
    expect(() => wrapper.unmount()).not.toThrow()
  })

  it('空样品也不崩（三维尽力而为，数据完整性由 M2 体检负责）', async () => {
    const d = detail()
    d.samples = []
    const wrapper = mount(HoleTrajectory3D, { props: { detail: d, trajectory: null } })
    await flushPromises()
    expect(wrapper.text()).toContain('三维视图不可用')
  })
})
