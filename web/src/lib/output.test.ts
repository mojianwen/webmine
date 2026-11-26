import { describe, expect, it } from 'vitest'
import { outputErrorHintOf } from './output'
import { hintForCode, presentError } from './apiError'
import { ApiError } from '../api/request'

/**
 * 出图错误码提示的断言。
 *
 * 这类测试容易被写成"把实现抄一遍"（断言 title 等于代码里那串字），
 * 价值不在"字对不对"，而在三件事：
 *   ① 四条码都真的有提示（漏一条，用户就只看到后端那句技术话）；
 *   ② 提示里给的是**可执行的下一步**，不是"请联系管理员"；
 *   ③ 80004 这类码的语义必须在提示里被纠正过来——它叫"图幅/比例不支持"，
 *      实际含义是"这张纸装不下"，照着"比例不合法"去改只会越改越错。
 */
describe('出图（80xxx）错误提示', () => {
  it('四条码都有提示，且都说了去哪儿改', () => {
    const codes = [80001, 80003, 80004, 80005]
    for (const code of codes) {
      const h = outputErrorHintOf(code)
      expect(h, `${code} 没有提示`).toBeTruthy()
      expect(h!.title.length).toBeGreaterThan(0)
      // 提示必须包含"动作词"，否则等于没说
      expect(h!.hint).toMatch(/请|把|换|按|去|先|再/)
    }
  })

  it('80004 把"装不下"说清楚，而不是让用户以为比例填错了', () => {
    const h = outputErrorHintOf(80004)!
    // 用户最容易误解的一句："图幅/比例不支持"听起来像"比例填错了"，
    // 实际是"这张纸装不下这批要素"。提示里必须把"放不下/装不下"说出来。
    expect(h.hint).toMatch(/放不下|装不下/)
    expect(h.hint).toMatch(/比例分母|图幅/)
  })

  it('未登记的码返回 undefined（不劫持别的段）', () => {
    expect(outputErrorHintOf(40001)).toBeUndefined()
    expect(outputErrorHintOf(99999)).toBeUndefined()
  })

  it('presentError 会把 80xxx 挂到 hint 上（页面直接显示 hint.hint）', () => {
    const p = presentError(new ApiError('图签缺少内容：审核', 80001, 400))
    expect(p.code).toBe(80001)
    expect(p.hint?.title).toContain('图签')
  })

  it('hintForCode 给异步任务失败用（手上没有 ApiError 时）', () => {
    expect(hintForCode(80003)?.title).toContain('体检')
    expect(hintForCode(12345)).toBeUndefined()
  })
})
