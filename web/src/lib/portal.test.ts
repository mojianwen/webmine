import { describe, expect, it } from 'vitest'
import { formatToday, greeting, roleLabelOf, statText } from './portal'

describe('greeting', () => {
  it('带用户名', () => {
    expect(greeting('老莫')).toBe('欢迎回来，老莫！')
  })

  it('缺失或空白时用「朋友」兜底', () => {
    expect(greeting('')).toBe('欢迎回来，朋友！')
    expect(greeting('   ')).toBe('欢迎回来，朋友！')
    expect(greeting(null)).toBe('欢迎回来，朋友！')
    expect(greeting(undefined)).toBe('欢迎回来，朋友！')
  })
})

describe('formatToday', () => {
  it('输出「年月日 + 星期」的中文日期', () => {
    expect(formatToday(new Date(2026, 10, 8))).toBe('2026年11月8日星期日')
  })
})

describe('statText', () => {
  it('数值原样输出', () => {
    expect(statText(12)).toBe('12')
    expect(statText(0)).toBe('0')
  })

  it('无数据用破折号，避免与真实的 0 混淆', () => {
    expect(statText(null)).toBe('—')
    expect(statText(undefined)).toBe('—')
    expect(statText(Number.NaN)).toBe('—')
  })
})

describe('roleLabelOf', () => {
  it('按 6 个内置角色的权限签名识别', () => {
    expect(roleLabelOf(['platform:role:update', 'platform:user:read'])).toBe('系统管理员')
    expect(roleLabelOf(['res:reserve:approve'])).toBe('总工程师')
    expect(roleLabelOf(['survey:tunnel:run', 'surface:dtm:run'])).toBe('测量技术员')
    // 实施工程师：表面包 C 档但测量包只有读，故不命中测量技术员
    expect(roleLabelOf(['surface:dtm:run', 'geo:import:run'])).toBe('实施工程师')
    expect(roleLabelOf(['geo:import:run', 'platform:task:create'])).toBe('地质技术员')
    // 矿长：全只读
    expect(roleLabelOf(['platform:task:read', 'geo:hole:read'])).toBe('矿长')
    expect(roleLabelOf([])).toBe('普通用户')
  })

  it('管理员的优先级高于总工程师（两者权限可能叠加）', () => {
    expect(roleLabelOf(['res:reserve:approve', 'platform:role:update'])).toBe('系统管理员')
  })
})
