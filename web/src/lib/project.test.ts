import { describe, expect, it } from 'vitest'
import {
  codeTemplateIssue,
  crsSummary,
  currentYear,
  disciplineLabel,
  errorHintOf,
  formatDate,
  formatElevation,
  formatFactor,
  hexColorToInt,
  intToHexColor,
  layerCodeIssue,
  levelTypeLabel,
  lineTypeLabel,
  lineWeightIssue,
  mapDirectionLabel,
  nextVersionCode,
  parseKnownPoints,
  previewCode,
  projectStatusMeta,
  projectTypeLabel,
  resetScopeLabel,
  ruleTypeLabel,
  unitComboIssue,
  validateBasics,
  validateBindings,
  vdatumTypeLabel,
  type ProjectForm,
} from './project'

describe('枚举标签', () => {
  it('已知枚举译成中文', () => {
    expect(projectTypeLabel('reserve')).toBe('储量计算')
    expect(projectTypeLabel('survey')).toBe('井下测量')
    expect(vdatumTypeLabel('1985_national')).toBe('1985 国家高程')
    expect(ruleTypeLabel('project_no')).toBe('工程号')
    expect(disciplineLabel('geology')).toBe('地质')
    expect(lineTypeLabel('DASHED')).toBe('虚线')
    expect(mapDirectionLabel('both')).toBe('双向')
    expect(levelTypeLabel('bench')).toBe('台阶')
    expect(resetScopeLabel('year')).toBe('按年重置')
  })

  it('未知值原样返回，不显示空白', () => {
    expect(projectTypeLabel('weird')).toBe('weird')
    expect(lineTypeLabel('PHANTOM')).toBe('PHANTOM')
    expect(levelTypeLabel('')).toBe('')
  })
})

describe('projectStatusMeta', () => {
  it('三种状态各有配色与提示', () => {
    expect(projectStatusMeta('active')).toMatchObject({ label: '在办', tone: 'ok' })
    expect(projectStatusMeta('historical')).toMatchObject({ label: '历史', tone: 'warn' })
    expect(projectStatusMeta('archived')).toMatchObject({ label: '已归档', tone: 'muted' })
  })

  it('历史状态要说明"仅可查询"', () => {
    expect(projectStatusMeta('historical').hint).toContain('仅可查询')
  })
})

describe('errorHintOf（设计 T624 的 30xxx 段）', () => {
  it('四个 409 类错误都给出可直接点的去处或动作', () => {
    expect(errorHintOf(30001)?.jumpTo).toBe('settings-crs')
    expect(errorHintOf(30002)?.hint).toContain('新建版本')
    expect(errorHintOf(30004)?.jumpTo).toBe('settings-units')
    expect(errorHintOf(30607)?.jumpTo).toBe('settings-layers')
  })

  it('30601 的处置要点是"带号未剥离"', () => {
    expect(errorHintOf(30601)?.hint).toContain('带号')
  })

  it('30602 明确"不能删到通过"', () => {
    expect(errorHintOf(30602)?.hint).toContain('删到通过')
  })

  it('非 30xxx 段返回 undefined（交给通用错误处理）', () => {
    expect(errorHintOf(40001)).toBeUndefined()
    expect(errorHintOf(10001)).toBeUndefined()
    expect(errorHintOf(0)).toBeUndefined()
  })

  it('30003 不给"强制通过"的错觉', () => {
    expect(errorHintOf(30003)?.hint).toContain('强制通过')
  })
})

describe('crsSummary / nextVersionCode', () => {
  it('把投影参数拼成一句话', () => {
    expect(crsSummary({ id: 1, code: 'A', name: 'A', zoneWidth: 3, zoneNo: 38, yContainsZone: true })).toBe(
      '3 度带 · 第 38 带 · Y 含带号',
    )
  })

  it('Y 不含带号时明确写出来（这是最常见的配错点）', () => {
    expect(crsSummary({ id: 1, code: 'A', name: 'A', zoneNo: 38, yContainsZone: false })).toContain('Y 不含带号')
  })

  it('全空时给出提示而不是空串', () => {
    expect(crsSummary({ id: 1, code: 'A', name: 'A' })).toBe('未填写投影参数')
  })

  it('升版编码不叠加 -vN', () => {
    expect(nextVersionCode('CGCS2000-38', 2)).toBe('CGCS2000-38-v2')
    expect(nextVersionCode('CGCS2000-38-v2', 3)).toBe('CGCS2000-38-v3')
  })
})

describe('parseKnownPoints', () => {
  it('逗号分隔的 5 列被解析', () => {
    const r = parseKnownPoints('G01,412345.123,3123456.789,412345.200,3123456.800')
    expect(r.errors).toHaveLength(0)
    expect(r.points).toHaveLength(1)
    expect(r.points[0]).toEqual({
      name: 'G01',
      source: { e: 412345.123, n: 3123456.789 },
      target: { e: 412345.2, n: 3123456.8 },
    })
  })

  it('制表符与中文逗号都能分隔（从 Excel 粘过来就是这两种）', () => {
    const r = parseKnownPoints('G01\t1\t2\t3\t4\nG02，5，6，7，8')
    expect(r.errors).toHaveLength(0)
    expect(r.points.map((p) => p.name)).toEqual(['G01', 'G02'])
  })

  it('单空格分隔也接受', () => {
    const r = parseKnownPoints('G01 412345.12 3123456.78 412345.20 3123456.80')
    expect(r.errors).toHaveLength(0)
    expect(r.points[0].source.e).toBeCloseTo(412345.12)
  })

  it('空行与 # 注释被跳过，且行号仍按原文计', () => {
    const r = parseKnownPoints('# 已知点表\n\nG01,1,2,3,4')
    expect(r.errors).toHaveLength(0)
    expect(r.points).toHaveLength(1)
  })

  it('列数不足报出实际列数与行号', () => {
    const r = parseKnownPoints('G01,1,2\nG02,1,2,3,4')
    expect(r.points).toHaveLength(1)
    expect(r.errors).toHaveLength(1)
    expect(r.errors[0].line).toBe(1)
    expect(r.errors[0].message).toContain('实际 3 列')
  })

  it('非数字列被指出是第几列、什么值', () => {
    const r = parseKnownPoints('G01,1,abc,3,4')
    expect(r.points).toHaveLength(0)
    expect(r.errors[0].message).toContain('第 3 列')
    expect(r.errors[0].message).toContain('abc')
  })

  it('科学计数法与负号被接受', () => {
    const r = parseKnownPoints('G01,-1.2e3,+4.5E-2,3,4')
    expect(r.errors).toHaveLength(0)
    expect(r.points[0].source.e).toBeCloseTo(-1200)
    expect(r.points[0].source.n).toBeCloseTo(0.045)
  })

  it('空文本返回空结果而不是报错', () => {
    expect(parseKnownPoints('')).toEqual({ points: [], errors: [] })
  })
})

describe('validateBasics', () => {
  const base: ProjectForm = { name: '2026 储量核实', projectType: 'reserve', calcYear: 2026 }

  it('完整表单通过', () => {
    expect(validateBasics(base)).toEqual({ ok: true, errors: [] })
  })

  it('名称必填且不超 128 字', () => {
    expect(validateBasics({ ...base, name: '  ' }).errors).toContain('项目名称必填')
    expect(validateBasics({ ...base, name: 'x'.repeat(129) }).ok).toBe(false)
    expect(validateBasics({ ...base, name: 'x'.repeat(128) }).ok).toBe(true)
  })

  it('类型必须在白名单内', () => {
    expect(validateBasics({ ...base, projectType: '' }).errors).toContain('请选择项目类型')
    expect(validateBasics({ ...base, projectType: 'mining' }).ok).toBe(false)
  })

  it('年度必须是 2000~2100 的整数', () => {
    expect(validateBasics({ ...base, calcYear: 1999 }).ok).toBe(false)
    expect(validateBasics({ ...base, calcYear: 2101 }).ok).toBe(false)
    expect(validateBasics({ ...base, calcYear: 2026.5 }).ok).toBe(false)
    expect(validateBasics({ ...base, calcYear: 2000 }).ok).toBe(true)
  })

  it('备注超 500 字被拒', () => {
    expect(validateBasics({ ...base, remark: 'y'.repeat(501) }).ok).toBe(false)
  })
})

describe('validateBindings', () => {
  const full: ProjectForm = { name: 'x', projectType: 'reserve', calcYear: 2026, crsId: 1, vdatumId: 1, unitSchemeId: 1 }

  it('三件套齐全才通过', () => {
    expect(validateBindings(full).ok).toBe(true)
  })

  it('缺哪个就报哪个，一次报全', () => {
    const r = validateBindings({ name: 'x', projectType: 'reserve', calcYear: 2026 })
    expect(r.ok).toBe(false)
    expect(r.errors).toHaveLength(3)
    expect(r.errors.join()).toContain('坐标系')
    expect(r.errors.join()).toContain('高程基准')
    expect(r.errors.join()).toContain('单位方案')
  })
})

describe('unitComboIssue', () => {
  it('标准组合不拦', () => {
    expect(unitComboIssue('g/t', 'kg')).toBeUndefined()
    expect(unitComboIssue('%', 't')).toBeUndefined()
    expect(unitComboIssue('g/m3', 'kg')).toBeUndefined()
  })

  it('oz 只能配 g/t 或 g/m3', () => {
    expect(unitComboIssue('%', 'oz')).toBeTruthy()
    expect(unitComboIssue('g/t', 'oz')).toBeUndefined()
  })

  it('% 不能配 g / oz', () => {
    expect(unitComboIssue('%', 'g')).toBeTruthy()
    expect(unitComboIssue('%', 'kg')).toBeUndefined()
  })
})

describe('formatFactor', () => {
  it('10 的整数次幂用上标', () => {
    expect(formatFactor(1)).toBe('1')
    expect(formatFactor(10)).toBe('10¹')
    expect(formatFactor(100)).toBe('10²')
    expect(formatFactor(1000)).toBe('10³')
    expect(formatFactor(0.1)).toBe('10⁻¹')
  })

  it('负指数连字符被替换成上标减号', () => {
    expect(formatFactor(0.0001)).toBe('10⁻⁴')
    expect(formatFactor(1e-7)).toBe('10⁻⁷')
  })

  it('非整次幂原样输出', () => {
    expect(formatFactor(2.5)).toBe('2.5')
    expect(formatFactor(0.03125)).toBe('0.03125')
  })

  it('0 单独处理', () => {
    expect(formatFactor(0)).toBe('0')
  })
})

describe('日期与数值格式化', () => {
  it('date 列只取日期部分，不做时区换算', () => {
    expect(formatDate('2026-03-01')).toBe('2026-03-01')
    expect(formatDate('2026-03-01T00:00:00Z')).toBe('2026-03-01')
  })

  it('空值与非法值显示破折号', () => {
    expect(formatDate(null)).toBe('—')
    expect(formatDate('')).toBe('—')
    expect(formatDate('2026/03/01')).toBe('—')
  })

  it('标高固定 3 位小数 + 单位', () => {
    expect(formatElevation(1400)).toBe('1400.000 m')
    expect(formatElevation(-50.5)).toBe('-50.500 m')
    expect(formatElevation(null)).toBe('—')
    expect(formatElevation(Number.NaN)).toBe('—')
  })

  it('currentYear 取本地年（不跨时区漂移）', () => {
    expect(currentYear(new Date('2026-12-31T23:00:00+08:00'))).toBe(2026)
  })
})

describe('图层颜色换算', () => {
  it('整数与 hex 双向一致', () => {
    expect(intToHexColor(16711680)).toBe('#ff0000')
    expect(hexColorToInt('#ff0000')).toBe(16711680)
    expect(hexColorToInt('00FF00')).toBe(65280)
  })

  it('默认白色 = 16777215（与 DB 默认值一致）', () => {
    expect(intToHexColor(16777215)).toBe('#ffffff')
    expect(hexColorToInt('')).toBe(16777215)
    expect(hexColorToInt('not-a-color')).toBe(16777215)
    expect(hexColorToInt('#fff')).toBe(16777215)
  })

  it('越界整数被夹到合法区间而非溢出成非 hex', () => {
    expect(intToHexColor(-1)).toBe('#000000')
    expect(intToHexColor(99999999)).toBe('#ffffff')
  })

  it('小数被截断（颜色不接受半格）', () => {
    expect(intToHexColor(0.9)).toBe('#000000')
  })
})

describe('layerCodeIssue（禁止中文进 DXF）', () => {
  it('合法代号通过', () => {
    expect(layerCodeIssue('KZ-1400')).toBeUndefined()
    expect(layerCodeIssue('CL_$1')).toBeUndefined()
  })

  it('空与中文被拒', () => {
    expect(layerCodeIssue('  ')).toBe('图层代号必填')
    expect(layerCodeIssue('开采中段')).toContain('中文请填到')
  })

  it('空格与点号等非法字符被拒', () => {
    expect(layerCodeIssue('KZ 1400')).toBeTruthy()
    expect(layerCodeIssue('KZ.1400')).toBeTruthy()
  })
})

describe('lineWeightIssue', () => {
  it('DXF 合法区间 0~211', () => {
    expect(lineWeightIssue(0)).toBeUndefined()
    expect(lineWeightIssue(25)).toBeUndefined()
    expect(lineWeightIssue(211)).toBeUndefined()
  })

  it('超出区间与小数被拒', () => {
    expect(lineWeightIssue(212)).toBeTruthy()
    expect(lineWeightIssue(-1)).toBeTruthy()
    expect(lineWeightIssue(25.5)).toContain('整数')
    expect(lineWeightIssue(Number.NaN)).toBeTruthy()
  })
})

describe('codeTemplateIssue（对应 30607）', () => {
  it('含 {seq} 的模板通过', () => {
    expect(codeTemplateIssue('{mine}-{type}-{year}-{seq}')).toBeUndefined()
    expect(codeTemplateIssue('{seq}')).toBeUndefined()
    expect(codeTemplateIssue('GC-{level}-{seq}')).toBeUndefined()
  })

  it('空模板被拒', () => {
    expect(codeTemplateIssue('')).toBe('编号模板不能为空')
  })

  it('缺 {seq} 被拒——没有流水位必然重号', () => {
    expect(codeTemplateIssue('{mine}-{type}')).toContain('{seq}')
  })

  it('未知变量被指出名字并列出可用集合', () => {
    const msg = codeTemplateIssue('{mine}-{abc}-{seq}')
    expect(msg).toContain('{abc}')
    expect(msg).toContain('{level}')
  })
})

describe('previewCode', () => {
  it('按位宽补零', () => {
    expect(previewCode('{seq}', 7, 3)).toBe('007')
    expect(previewCode('{seq}', 7, 1)).toBe('7')
  })

  it('变量全部替换', () => {
    expect(previewCode('{mine}-{type}-{year}-{seq}', 1, 4, { mine: 'M001', type: 'KC', year: 2026 })).toBe(
      'M001-KC-2026-0001',
    )
  })

  it('位宽越界被夹到 1~8（避免 padStart 撑出超长号）', () => {
    expect(previewCode('{seq}', 1, 0)).toBe('1')
    expect(previewCode('{seq}', 1, 99)).toBe('00000001')
  })

  it('未知变量原样留在串里（便于用户看出写错了）', () => {
    expect(previewCode('{foo}-{seq}', 1, 1)).toBe('{foo}-1')
  })
})
