import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import ReserveBlocksCalcPage from './ReserveBlocksCalcPage.vue'
import { calcBlocksApi } from '../api/reserve'

vi.mock('../composables/useMine', () => ({
  useMine: () => ({ mineId: { value: 2 }, ensureMine: async () => true }),
}))
vi.mock('../stores/session', () => ({ hasPermission: () => true }))
vi.mock('../api/project', () => ({ listProjectsApi: async () => ({ items: [{ id: 1 }] }) }))
vi.mock('../api/geo', () => ({
  listDatasetsApi: async () => ({ items: [{ id: 1, datasetType: 'drillhole' }] }),
  listVersionsApi: async () => ({ items: [{ id: 2, status: 'committed' }] }),
}))
vi.mock('../api/reserve', () => ({
  listCutoffSchemesApi: async () => ({ items: [{ id: 3, oreDip: 20 }, { id: 4, oreDip: 30 }] }),
  listCalcChainsApi: async () => ({ items: [] }),
  listBlocksApi: async () => ({ items: [{ id: 5, blockNo: 'B01' }] }),
  calcBlocksApi: vi.fn(() => new Promise(() => {})),
}))

it('斜孔倾向拒绝 360°，切换方案清空，正北 0° 按数字提交', async () => {
  const wrapper = mount(ReserveBlocksCalcPage)
  try {
    await flushPromises()
    const direction = wrapper.get('input[placeholder*="正北"]')
    const submit = wrapper.findAll('button').find(button => button.text().includes('开始计算'))!
    await direction.setValue('360')
    expect(submit.attributes('disabled')).toBeDefined()
    const scheme = wrapper.findAll('select').find(select => select.find('option[value="4"]').exists())!
    await scheme.setValue('4')
    expect((direction.element as HTMLInputElement).value).toBe('')
    await direction.setValue('0')
    await submit.trigger('click')
    expect(calcBlocksApi).toHaveBeenCalledWith(2, expect.objectContaining({ oreDipDirection: 0 }))
  } finally {
    wrapper.unmount()
  }
})
