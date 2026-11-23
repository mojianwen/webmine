import { describe, expect, it } from 'vitest'
import { buildMapping, invertMapping, sameMapping } from './importMapping'

/**
 * 导入页映射互转（PG-23）。
 *
 * 这里钉的是三条曾经出过事或即将出事的规则：
 *   ① 方向不能反——后端 `{源列名:标准字段}`、表单 `{标准字段:源列名}`；
 *   ② 空值要丢掉，否则会往后端送 `{"": "hole_no"}`，报成「表头里找不到该列」；
 *   ③ 比对必须忽略空格差异，否则「套用了没改」会被误判成「改过」，
 *      批次上的 mapping_id 就白丢了（审计从此断链）。
 */
describe('importMapping', () => {
  it('后端契约反转成表单，同一标准字段以第一条为准', () => {
    const form = invertMapping({
      钻孔号: 'hole_no',
      孔号: 'hole_no', // 表头重名列，不能覆盖第一条
      东坐标: 'collar_e',
      空列: '',
    })
    expect(form.hole_no).toBe('钻孔号')
    expect(form.collar_e).toBe('东坐标')
    expect(Object.keys(form)).toHaveLength(2)
  })

  it('品位列原样保留为表单键（前端据此回填 grade:TFe）', () => {
    const form = invertMapping({ TFe: 'grade:TFe', 从: 'depth_from' })
    expect(form['grade:TFe']).toBe('TFe')
    expect(form.depth_from).toBe('从')
  })

  it('表单转契约时去空格、丢空行', () => {
    const contract = buildMapping({
      hole_no: ' 钻孔号 ',
      collar_e: '东坐标',
      collar_n: '', // 留空 = 不从文件取
      depth_max: '   ',
    })
    expect(contract).toEqual({ 钻孔号: 'hole_no', 东坐标: 'collar_e' })
  })

  it('契约 → 表单 → 契约 应还原（除空值）', () => {
    const contract = {
      钻孔号: 'hole_no',
      东坐标: 'collar_e',
      北坐标: 'collar_n',
      高程: 'collar_z',
      孔深: 'depth_max',
    }
    expect(buildMapping(invertMapping(contract))).toEqual(contract)
  })

  it('逐字段一致（仅空格差异）判定为未改动', () => {
    expect(
      sameMapping(
        { hole_no: '钻孔号', collar_e: '东坐标' },
        { hole_no: ' 钻孔号', collar_e: '东坐标 ' },
      ),
    ).toBe(true)
  })

  it('改动任意一格即判定为已改动', () => {
    expect(
      sameMapping(
        { hole_no: '钻孔号', collar_e: '东坐标' },
        { hole_no: '钻孔号', collar_e: 'X坐标' },
      ),
    ).toBe(false)
  })

  it('一边多出空字段不影响判定，多出有值的字段算改动', () => {
    expect(
      sameMapping({ hole_no: '钻孔号' }, { hole_no: '钻孔号', collar_e: '' }),
    ).toBe(true)
    expect(
      sameMapping({ hole_no: '钻孔号' }, { hole_no: '钻孔号', collar_e: '东坐标' }),
    ).toBe(false)
  })
})
