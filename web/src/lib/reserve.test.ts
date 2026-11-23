import { describe, expect, it } from 'vitest'
import {
  blockAreaTypeLabel,
  blockAreaSumOf,
  blockCalcStatusLabel,
  blockChainTypeLabel,
  blockSourceModeLabel,
  blockThicknessSourceLabel,
  coverageText,
  cutoffSchemeIssues,
  formatArea,
  formatMetal,
  formatTonnage,
  formatVolume,
  pairingIssue,
  parseCoordText,
  pendingBlockCountOf,
  volumeFormulaLabel,
  delineateModeLabel,
  densityModeLabel,
  formatDepth,
  formatGrade,
  formatRange,
  isBelowCutoffLabel,
  midDepth,
  isThinRich,
  manualCountOf,
  overwritePolicyLabel,
  reasonKindLabel,
  reserveCategoryLabel,
  reserveErrorHintOf,
  segmentStatusLabel,
  thicknessTypeLabel,
  totalLengthOf,
  wasteRatio,
  weightedGradeOf,
  zoneDimLabel,
  // 断面法（M3 主线3）
  compareNoteIssue,
  formatRate,
  formulaUsageSummary,
  gradePolicyLabel,
  netAreaOf,
  parsePolygonText,
  parsePolygonWKT,
  polygonAreaUV,
  rateOverTolerance,
  sectionClosedText,
  sectionCountOf,
  sectionDirectionLabel,
  sectionFormulaLabel,
  taperBasisLabel,
  // 储量成果版本（M3 主线4）
  calcMethodLabel,
  versionNextStepText,
  versionStatusLabel,
  versionStatusVariant,
  versionTwoMethodHint,
} from './reserve'

describe('枚举标签', () => {
  it('圈定方式与储量类别有中文标签', () => {
    expect(delineateModeLabel('grade')).toBe('品位圈定')
    expect(delineateModeLabel('combined')).toBe('品位+岩性')
    expect(delineateModeLabel('manual')).toBe('手工圈定')
    expect(delineateModeLabel('unknown')).toBe('unknown')
    expect(reserveCategoryLabel('measured')).toBe('探明')
    expect(reserveCategoryLabel('indicated')).toBe('控制')
    expect(reserveCategoryLabel('inferred')).toBe('推断')
  })

  it('状态、覆盖策略、厚度口径、体重方式、分区维度、理由类型都有标签', () => {
    expect(segmentStatusLabel('superseded')).toBe('已被取代')
    expect(overwritePolicyLabel('supersede')).toBe('取代旧段（保留历史）')
    expect(thicknessTypeLabel('true')).toBe('真厚度')
    expect(densityModeLabel('lith_avg')).toBe('按岩性平均')
    expect(zoneDimLabel('lithology')).toBe('岩性')
    expect(reasonKindLabel('waste')).toBe('夹石处理')
  })
})

describe('错误码提示（50xxx）', () => {
  it('五条 M3 错误码都能给出「下一步」而不是复述', () => {
    const codes = [50009, 50020, 50021, 50023, 50024]
    for (const c of codes) {
      const h = reserveErrorHintOf(c)
      expect(h, `码 ${c} 应有提示`).toBeTruthy()
      expect(h!.title.length).toBeGreaterThan(0)
      // 提示里必须给出可执行动作（不是纯描述）
      expect(h!.hint.length).toBeGreaterThan(10)
    }
  })

  it('50021 明确说明「不是故障」', () => {
    expect(reserveErrorHintOf(50021)!.hint).toContain('不是故障')
  })

  it('非 5xxxx 码返回 undefined（交给其他模块的翻译层）', () => {
    expect(reserveErrorHintOf(40001)).toBeUndefined()
    expect(reserveErrorHintOf(0)).toBeUndefined()
  })
})

describe('格式化', () => {
  it('深度与区间统一两位小数', () => {
    expect(formatDepth(4.4)).toBe('4.40 m')
    expect(formatRange(0, 4.4)).toBe('[0.00, 4.40]')
    expect(formatDepth(Number.NaN)).toBe('—')
  })

  it('品位空值显示为破折号而不是 0', () => {
    expect(formatGrade(null)).toBe('—')
    expect(formatGrade(undefined)).toBe('—')
    expect(formatGrade(2.2955)).toBe('2.2955')
    expect(formatGrade(2.2955, 2)).toBe('2.30')
  })

  it('表外矿标签', () => {
    expect(isBelowCutoffLabel(true)).toBe('表外矿')
    expect(isBelowCutoffLabel(false)).toBe('表内矿')
  })
})

describe('拆分点默认值', () => {
  it('取段中点并保留两位小数', () => {
    expect(midDepth(0, 2.2)).toBe(1.1)
    expect(midDepth(2.2, 4.4)).toBe(3.3)
    expect(midDepth(0, 4.4)).toBe(2.2)
    // 0.1+0.2 类的浮点误差不能漏到输入框里
    expect(midDepth(0.1, 0.2)).toBe(0.15)
  })

  it('非法输入返回 0 而不是 NaN', () => {
    expect(midDepth(Number.NaN, 1)).toBe(0)
    expect(midDepth(0, Number.POSITIVE_INFINITY)).toBe(0)
  })
})

describe('派生量', () => {
  it('段内夹石占比夹在 0~1 之间（脏数据不炸页面）', () => {
    expect(wasteRatio(1.2, 4.4)).toBeCloseTo(0.2727, 3)
    expect(wasteRatio(5, 4)).toBe(1)
    expect(wasteRatio(-1, 4)).toBe(0)
    expect(wasteRatio(1, 0)).toBe(0)
    expect(wasteRatio(Number.NaN, 4)).toBe(0)
  })

  it('薄而富判定：段长小于最小可采厚度', () => {
    expect(isThinRich({ segLength: 0.8 }, 1.0)).toBe(true)
    expect(isThinRich({ segLength: 1.0 }, 1.0)).toBe(false)
    expect(isThinRich({ segLength: 0 }, 1.0)).toBe(false)
  })

  it('列表页脚的总长与加权品位', () => {
    const items = [
      { segLength: 4.4, grades: { Au: 2.2955 } },
      { segLength: 1.0, grades: { Au: 3.0 } },
    ]
    expect(totalLengthOf(items)).toBeCloseTo(5.4, 6)
    // 长度加权：(4.4×2.2955 + 1.0×3.0) / 5.4
    expect(weightedGradeOf(items, 'Au')).toBeCloseTo((4.4 * 2.2955 + 3.0) / 5.4, 6)
    expect(weightedGradeOf(items, 'Ag')).toBe(0)
    expect(totalLengthOf([])).toBe(0)
  })

  it('加权品位不能被算术平均替代（算例刻意让两者不同）', () => {
    const items = [
      { segLength: 9.0, grades: { Au: 1.0 } },
      { segLength: 1.0, grades: { Au: 5.0 } },
    ]
    const weighted = weightedGradeOf(items, 'Au')
    const arithmetic = (1.0 + 5.0) / 2
    expect(weighted).toBeCloseTo(1.4, 6)
    expect(Math.abs(weighted - arithmetic)).toBeGreaterThan(1)
  })

  it('手工段计数', () => {
    expect(manualCountOf([{ isManual: true }, { isManual: false }, { isManual: true }])).toBe(2)
    expect(manualCountOf([])).toBe(0)
  })
})

describe('指标自检（前端提前拦一次往返）', () => {
  const base = {
    cutoffGrade: 1.0,
    industrialGrade: 2.0,
    minMinableThickness: 1.0,
    wastePartingThickness: 2.0,
    maxInternalWasteThickness: 1.0,
    oreDip: 30,
    densityValue: null as number | null,
  }

  it('合理指标无问题', () => {
    expect(cutoffSchemeIssues(base)).toEqual([])
  })

  it('边界品位高于工业品位', () => {
    expect(cutoffSchemeIssues({ ...base, cutoffGrade: 3 })).toContain('最低工业品位不能低于边界品位')
  })

  it('最小可采厚度为 0', () => {
    expect(cutoffSchemeIssues({ ...base, minMinableThickness: 0 })).toContain(
      '最小可采厚度必须大于 0',
    )
  })

  it('夹石两个厚度含义颠倒', () => {
    expect(
      cutoffSchemeIssues({ ...base, wastePartingThickness: 0.5, maxInternalWasteThickness: 1.0 }),
    ).toContain('夹石剔除厚度不能小于最大允许夹石厚度（两者含义不能颠倒）')
  })

  it('倾角 0 或 90 都不行', () => {
    expect(cutoffSchemeIssues({ ...base, oreDip: 0 })).toContain(
      '矿体倾角必须严格介于 0° 与 90° 之间',
    )
    expect(cutoffSchemeIssues({ ...base, oreDip: 90 })).toContain(
      '矿体倾角必须严格介于 0° 与 90° 之间',
    )
  })

  it('体重填成 kg/m³ 会被拦', () => {
    expect(cutoffSchemeIssues({ ...base, densityValue: 2700 })).toContain(
      '体重应在 1.0~5.0 t/m³（填 2700 多半是 kg/m³）',
    )
    expect(cutoffSchemeIssues({ ...base, densityValue: 2.7 })).toEqual([])
  })

  it('多个问题一次列全（不要改一个报一个）', () => {
    const issues = cutoffSchemeIssues({
      cutoffGrade: -1,
      industrialGrade: -1,
      minMinableThickness: 0,
      maxInternalWasteThickness: -1,
      wastePartingThickness: 0,
      oreDip: 0,
      densityValue: 2700,
    })
    expect(issues.length).toBeGreaterThanOrEqual(4)
  })
})

// 回归：PG-42 矿段列表"空列表即白屏"事故。
// 后端曾经把零行结果序列化成 items:null，页脚汇总在渲染期调 .filter() 抛
// "Cannot read properties of null (reading 'filter')"，整页崩掉。
describe('汇总函数对 null / 非数组免疫', () => {
  it('null 与 undefined 都当空列表', () => {
    expect(totalLengthOf(null)).toBe(0)
    expect(totalLengthOf(undefined)).toBe(0)
    expect(manualCountOf(null)).toBe(0)
    expect(manualCountOf(undefined)).toBe(0)
    expect(weightedGradeOf(null, 'Au')).toBe(0)
    expect(weightedGradeOf(undefined, 'Au')).toBe(0)
  })

  it('正常数组结果不变（护栏不能改变业务口径）', () => {
    const items = [
      { segLength: 4.4, isManual: false, grades: { Au: 2.0 } },
      { segLength: 1.6, isManual: true, grades: { Au: 3.0 } },
    ]
    expect(totalLengthOf(items)).toBeCloseTo(6.0, 6)
    expect(manualCountOf(items)).toBe(1)
    expect(weightedGradeOf(items, 'Au')).toBeCloseTo((4.4 * 2.0 + 1.6 * 3.0) / 6.0, 6)
  })
})

// ===== 块段（M3 主线2，PG-43/44/45）=====

describe('块段枚举标签', () => {
  it('划分方式、计算状态、面积口径、厚度来源、体积公式都有中文标签', () => {
    expect(blockSourceModeLabel('manual')).toBe('手工划块')
    expect(blockSourceModeLabel('tin')).toBe('三角网块段')
    expect(blockCalcStatusLabel('pending')).toBe('待计算')
    expect(blockCalcStatusLabel('stale')).toBe('需重算')
    expect(blockAreaTypeLabel('vertical_long')).toBe('垂直纵投影面积')
    expect(blockAreaTypeLabel('true')).toBe('真面积')
    expect(blockThicknessSourceLabel('measured_avg')).toBe('矿段实测平均')
    expect(blockChainTypeLabel('block')).toBe('块段法')
  })

  it('体积公式翻成人话：报表里只写 A_h*Tv 等于没解释', () => {
    expect(volumeFormulaLabel('A_h*Tv')).toBe('水平投影面积 × 垂直厚度')
    expect(volumeFormulaLabel('A_v*Th')).toBe('垂直纵投影面积 × 水平厚度')
    expect(volumeFormulaLabel('A_t*Tm')).toBe('真面积 × 真厚度')
    // 未知公式原样返回，不吞掉信息
    expect(volumeFormulaLabel('whatever')).toBe('whatever')
    expect(volumeFormulaLabel(null)).toBe('—')
  })
})

describe('面积口径 × 厚度口径配对（ALG-10 / ck_blockcalc_pairing）', () => {
  it('三组合法配对', () => {
    expect(pairingIssue('horizontal', 'vertical')).toBeNull()
    expect(pairingIssue('vertical_long', 'horizontal')).toBeNull()
    expect(pairingIssue('vertical_cross', 'horizontal')).toBeNull()
  })

  it('真厚度自成一路，配任何投影都合法', () => {
    expect(pairingIssue('horizontal', 'true')).toBeNull()
    expect(pairingIssue('vertical_long', 'true')).toBeNull()
  })

  it('同向配同向必须拦下——体积会错 30%~200% 却看不出来', () => {
    expect(pairingIssue('horizontal', 'horizontal')).toContain('垂直厚度')
    expect(pairingIssue('vertical_long', 'vertical')).toContain('水平厚度')
  })

  it('投影方式写错时给出可选值', () => {
    expect(pairingIssue('diagonal', 'vertical')).toContain('horizontal')
  })
})

describe('坐标文本解析（PG-43 粘贴框）', () => {
  it('逗号 / 空格 / 全角逗号 / 制表符 / 分号 都能解析', () => {
    for (const text of ['0,0\n10,0\n10,10', '0 0\n10 0\n10 10', '0，0\n10，0\n10，10', '0\t0\n10\t0\n10\t10', '0;0\n10;0\n10;10']) {
      const r = parseCoordText(text)
      expect(r.error).toBeUndefined()
      expect(r.points).toHaveLength(3)
      expect(r.points[0]).toEqual([0, 0])
    }
  })

  it('带高程列时忽略第三列', () => {
    const r = parseCoordText('452010.5 3000020.25 1080.5\n452090 3000020 1081\n452090 3000090 1082')
    expect(r.points).toHaveLength(3)
    expect(r.points[0]).toEqual([452010.5, 3000020.25])
  })

  it('空行与前后空格不干扰', () => {
    const r = parseCoordText('\n 0,0 \n\n10,0\n  \n10,10\n')
    expect(r.points).toHaveLength(3)
  })

  it('报错能定位到行与列', () => {
    expect(parseCoordText('0,0\n10,10').error).toContain('不足 3 个')
    expect(parseCoordText('0\n10\n20').error).toContain('第 1 行')
    const bad = parseCoordText('0,0\nxx,5\n10,10')
    expect(bad.error).toContain('第 2 行')
    expect(bad.error).toContain('东坐标')
    expect(parseCoordText('').error).toContain('不足 3 个')
  })

  it('北坐标不是数字时报北坐标', () => {
    const r = parseCoordText('0,0\n10,yy\n10,10')
    expect(r.error).toContain('北坐标')
  })
})

describe('块段派生量与格式化', () => {
  it('面积合计只累计有值的行（空面积不当作 0 参与覆盖判断）', () => {
    expect(blockAreaSumOf([{ areaHorizontal: 100 }, { areaHorizontal: null }, { areaHorizontal: 50.5 }])).toBe(150.5)
    expect(blockAreaSumOf(null)).toBe(0)
    expect(blockAreaSumOf(undefined)).toBe(0)
  })

  it('待计算块段数：划分完没算的要能数出来', () => {
    const rows = [{ calcStatus: 'pending' }, { calcStatus: 'calculated' }, { calcStatus: 'pending' }]
    expect(pendingBlockCountOf(rows)).toBe(2)
    expect(pendingBlockCountOf(null)).toBe(0)
  })

  it('面积保留 2 位、吨位上万吨取整、金属量最多 3 位', () => {
    expect(formatArea(1234.567)).toContain('1,234.57')
    expect(formatArea(null)).toBe('—')
    expect(formatTonnage(1234.567)).toContain('1,234.57')
    expect(formatTonnage(123456.789)).toContain('123,457')
    expect(formatVolume(1000)).toContain('m³')
    expect(formatMetal(4.364768)).toBe('4.365')
    expect(formatMetal(undefined)).toBe('—')
  })

  it('覆盖校验结论把差额与容差都写出来', () => {
    const ok = coverageText({
      sumArea: 200, targetArea: 200, diffRate: 0, tolerance: 0.001, passed: true,
    })
    expect(ok).toContain('覆盖通过')
    expect(ok).toContain('容差 0.1%')

    const bad = coverageText({
      sumArea: 180, targetArea: 200, diffRate: 0.1, tolerance: 0.001, passed: false,
    })
    expect(bad).toContain('覆盖不足')
    expect(bad).toContain('10.00%')
    expect(bad).toContain('请补块')

    expect(coverageText(null)).toContain('未做覆盖校验')
  })
})

describe('块段错误码提示（50022/50031/50032/50033）', () => {
  it('每条都回答「下一步点哪里」', () => {
    expect(reserveErrorHintOf(50022)?.title).toContain('配套')
    expect(reserveErrorHintOf(50022)?.hint).toContain('水平面积配垂直厚度')
    expect(reserveErrorHintOf(50031)?.hint).toContain('单位方案')
    // 50032 是系统内部一致性问题，必须明确让用户别引用结果
    expect(reserveErrorHintOf(50032)?.hint).toContain('不要引用')
    expect(reserveErrorHintOf(50033)?.hint).toContain('BR-24')
  })

  it('没登记过的码返回 undefined，由调用方兜底', () => {
    expect(reserveErrorHintOf(50099)).toBeUndefined()
  })
})

// ===== 断面法（M3 主线3）=====

describe('断面条数估算（与后端 sectionCountOf 同口径）', () => {
  it('0~1500 按 50 m 间距是 31 条（浮点容差没生效就会变 32）', () => {
    expect(sectionCountOf(0, 1500, 50)).toBe(31)
    expect(sectionCountOf(0, 50, 50)).toBe(2)
    expect(sectionCountOf(0, 100, 50)).toBe(3)
  })

  it('区间不够 / 参数非法算 0 条', () => {
    expect(sectionCountOf(0, 40, 50)).toBe(1)
    expect(sectionCountOf(0, 0, 50)).toBe(0)
    expect(sectionCountOf(100, 0, 50)).toBe(0)
    expect(sectionCountOf(0, 100, 0)).toBe(0)
    expect(sectionCountOf(0, 100, -5)).toBe(0)
  })
})

describe('断面轮廓的净面积（ALG-11 算例：66 − 6 = 60）', () => {
  it('鞋带面积：矩形 11×6 = 66，绕向反转不改变绝对值', () => {
    const rect: [number, number][] = [
      [0, 0],
      [11, 0],
      [11, 6],
      [0, 6],
    ]
    expect(polygonAreaUV(rect)).toBeCloseTo(66, 9)
    expect(polygonAreaUV([...rect].reverse())).toBeCloseTo(66, 9)
    expect(polygonAreaUV([[0, 0], [11, 0]])).toBe(0)
    expect(polygonAreaUV(null)).toBe(0)
  })

  it('夹石从矿体里扣，扣成负数要被发现（说明标反了）', () => {
    const ok = netAreaOf([
      { kind: 'ore', area: 66 },
      { kind: 'waste', area: 6 },
      { kind: 'outline', area: 100 },
    ])
    expect(ok.ore).toBe(66)
    expect(ok.waste).toBe(6)
    expect(ok.net).toBe(60)

    const bad = netAreaOf([
      { kind: 'ore', area: 20 },
      { kind: 'waste', area: 30 },
    ])
    expect(bad.net).toBe(-10)
  })
})

describe('断面轮廓坐标解析（PG-47 粘贴框）', () => {
  it('每行一个点，支持逗号/空格/制表符/全角逗号，首尾重复自动去掉', () => {
    const r1 = parsePolygonText('0,0\n11,0\n11,6\n0,6')
    expect(r1.error).toBeUndefined()
    expect(r1.points).toHaveLength(4)
    expect(r1.points[2]).toEqual([11, 6])

    const r2 = parsePolygonText('0 0\n11 0\n11 6\n0 6\n0 0')
    expect(r2.points).toHaveLength(4)

    const r3 = parsePolygonText('0，0\n11\t0\n11 6 100')
    expect(r3.error).toBeUndefined()
    expect(r3.points).toEqual([
      [0, 0],
      [11, 0],
      [11, 6],
    ])
  })

  it('顶点不足或某行不是数字时给到行号的错误', () => {
    const few = parsePolygonText('0,0\n11,0')
    expect(few.error).toContain('构不成闭合多边形')

    const bad = parsePolygonText('0,0\n11,abc\n0,6')
    expect(bad.error).toContain('第 2 行')
    expect(bad.error).toContain('不是数字')
  })

  it('WKT 回显：丢弃闭合点与高程分量', () => {
    const pts = parsePolygonWKT('POLYGON((0 0 0,11 0 0,11 6 0,0 6 0,0 0 0))')
    expect(pts).toHaveLength(4)
    expect(pts[0]).toEqual([0, 0])
    expect(pts[3]).toEqual([0, 6])
    expect(parsePolygonWKT('')).toEqual([])
    expect(parsePolygonWKT('not a polygon')).toEqual([])
  })
})

describe('两法差异率与说明（ALG-14）', () => {
  it('带符号百分比：正数=块段法偏大，负数=块段法偏小', () => {
    expect(formatRate(0.0318)).toBe('+3.18%')
    expect(formatRate(-0.031773)).toBe('-3.18%')
    expect(formatRate(0)).toBe('0.00%')
    expect(formatRate(null)).toBe('—')
  })

  it('阈值判定用绝对值的严格大于', () => {
    expect(rateOverTolerance(0.06, 0.05)).toBe(true)
    expect(rateOverTolerance(-0.06, 0.05)).toBe(true)
    expect(rateOverTolerance(0.05, 0.05)).toBe(false)
    expect(rateOverTolerance(null, 0.05)).toBe(false)
  })

  it('超差时说明必须 ≥ 20 字，未超差时不要求', () => {
    expect(compareNoteIssue(0.2, 0.05, '')).toContain('不少于 20 字')
    expect(compareNoteIssue(0.2, 0.05, '差一点')).toContain('至少要 20 字')
    expect(compareNoteIssue(0.2, 0.05, '块段边界按见方外扩到无矿边界，断面法两端只到首末断面，已核实')).toBeNull()
    expect(compareNoteIssue(0.01, 0.05, '')).toBeNull()
  })
})

describe('断面法的标签与汇总文案', () => {
  it('公式标签覆盖 auto 与五个分支', () => {
    expect(sectionFormulaLabel('auto')).toContain('自动判')
    expect(sectionFormulaLabel('trapezoid')).toContain('梯形')
    expect(sectionFormulaLabel('frustum')).toContain('截锥')
    expect(sectionFormulaLabel('wedge')).toContain('楔形')
    expect(sectionFormulaLabel('cone')).toContain('锥形')
    expect(sectionFormulaLabel('subdivided')).toContain('分段梯形')
    expect(sectionFormulaLabel(null)).toBe('—')
  })

  it('其余枚举不留英文原值', () => {
    expect(sectionDirectionLabel('azimuth')).toBe('按方位等间距')
    expect(taperBasisLabel('fault')).toBe('断层')
    expect(gradePolicyLabel('hole_weighted')).toBe('钻孔长度加权')
    expect(sectionDirectionLabel('weird')).toBe('weird')
  })

  it('公式分布文案要说清"哪几种、各几段"', () => {
    const text = formulaUsageSummary({ trapezoid: 2, cone: 1 })
    expect(text).toContain('梯形')
    expect(text).toContain('2 段')
    expect(text).toContain('锥形')
    expect(formulaUsageSummary({})).toContain('无线段')
    expect(formulaUsageSummary(null)).toContain('无线段')
  })

  it('系列闭合文案：全画完与只画一部分是两种说法', () => {
    expect(sectionClosedText({ sectionCount: 3, closedCount: 3, areaTotal: 3200 })).toContain('全部已画')
    const partial = sectionClosedText({ sectionCount: 3, closedCount: 1, areaTotal: 1200 })
    expect(partial).toContain('已画 1/3')
    expect(partial).toContain('尖灭')
    expect(sectionClosedText(null)).toBe('—')
  })
})

describe('断面法错误码提示（50004~50030）', () => {
  it('每条都说清原因与下一步', () => {
    expect(reserveErrorHintOf(50004)?.title).toContain('未闭合')
    expect(reserveErrorHintOf(50004)?.hint).toContain('整批拒绝')
    expect(reserveErrorHintOf(50007)?.hint).toContain('自交')
    expect(reserveErrorHintOf(50011)?.hint).toContain('至少需要 2 条')
    expect(reserveErrorHintOf(50012)?.hint).toContain('20 字')
    expect(reserveErrorHintOf(50025)?.hint).toContain('不要引用')
    expect(reserveErrorHintOf(50026)?.hint).toContain('33%')
    expect(reserveErrorHintOf(50030)?.hint).toContain('mismatchedFields')
    expect(reserveErrorHintOf(50005)?.hint).toContain('工程间距')
  })
})

describe('储量成果版本（M3 主线4）', () => {
  it('状态与计算路径都有中文标签，未知值原样返回', () => {
    expect(versionStatusLabel('draft')).toBe('草稿')
    expect(versionStatusLabel('submitted')).toBe('待审批')
    expect(versionStatusLabel('approved')).toBe('已审批')
    expect(versionStatusLabel('published')).toBe('已发布')
    expect(versionStatusLabel('obsolete')).toBe('已作废')
    expect(versionStatusLabel('weird')).toBe('weird')

    expect(calcMethodLabel('block')).toBe('块段法')
    expect(calcMethodLabel('section')).toBe('断面法')
    expect(calcMethodLabel('both')).toBe('两法')
  })

  it('状态徽章样式：草稿中性、待审批警告、已审批已发布成功、作废危险', () => {
    expect(versionStatusVariant('draft')).toBe('secondary')
    expect(versionStatusVariant('submitted')).toBe('warning')
    expect(versionStatusVariant('approved')).toBe('success')
    expect(versionStatusVariant('published')).toBe('success')
    expect(versionStatusVariant('obsolete')).toBe('destructive')
    expect(versionStatusVariant('unknown')).toBe('secondary')
  })

  it('下一步文案说清"卡在哪、找谁"，不是空话', () => {
    expect(versionNextStepText('draft')).toContain('提交审批')
    expect(versionNextStepText('submitted')).toContain('R-CHIEF')
    expect(versionNextStepText('approved')).toContain('发布')
    expect(versionNextStepText('published')).toContain('只读')
    expect(versionNextStepText('published')).toContain('新建')
    expect(versionNextStepText('obsolete')).toContain('不可导出')
    expect(versionNextStepText('whatever')).toBe('')
  })

  it('两法差异提示：5% 以内说在容差内，超过要点出去填说明', () => {
    // (1020-1000)/1000 = 2%
    expect(versionTwoMethodHint(1020, 1000)).toContain('2.00%')
    expect(versionTwoMethodHint(1020, 1000)).toContain('容差内')
    // (1100-1000)/1000 = 10%
    const over = versionTwoMethodHint(1100, 1000)
    expect(over).toContain('10.00%')
    expect(over).toContain('超过 5%')
    expect(over).toContain('差异说明')
    // 缺一侧就不比较，不猜
    expect(versionTwoMethodHint(null, 1000)).toBe('')
    expect(versionTwoMethodHint(1000, null)).toBe('')
    expect(versionTwoMethodHint(0, 1000)).toBe('')
  })

  it('成果版本的错误码提示：状态冲突与无审批权限各说各的处置', () => {
    expect(reserveErrorHintOf(10005)?.title).toContain('状态')
    expect(reserveErrorHintOf(10005)?.hint).toContain('不要重复点击')
    expect(reserveErrorHintOf(50010)?.title).toContain('审批权限')
    expect(reserveErrorHintOf(50010)?.hint).toContain('R-CHIEF')
    expect(reserveErrorHintOf(50010)?.hint).toContain('没有改变任何状态')
  })
})
