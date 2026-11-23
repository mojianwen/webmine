/**
 * 接口错误 → 界面提示的翻译层。
 *
 * 后端 message 是给调用方看的（"该坐标系已被 3 个项目引用，不能修改，请新建版本"），
 * 界面上还需要三层信息：一句话结论（标题）、为什么（原因）、下一步点哪里（跳转）。
 * 这三层由 lib/project.ts 的 errorHintOf 提供，这里只负责把 ApiError 拆开。
 */
import { ApiError } from '../api/request'
import { errorHintOf, type ErrorHint } from './project'
import { geoErrorHintOf } from './geo'
import { reserveErrorHintOf } from './reserve'

export interface PresentedError {
  /** 直接可显示的一句话（优先后端 message） */
  message: string
  /** 业务错误码，-1 表示网络异常 */
  code: number
  /** 30xxx / 40xxx 段才有结构化建议 */
  hint?: ErrorHint
  /** 后端 detail（用于展开"详情"，不直接往主提示里塞） */
  detail?: unknown
}

export function presentError(e: unknown, fallback = '操作失败，请稍后重试'): PresentedError {
  if (e instanceof ApiError) {
    return {
      message: e.message || fallback,
      code: e.code,
      hint: hintOf(e.code),
      detail: e.detail,
    }
  }
  if (e instanceof Error && e.message) {
    return { message: e.message, code: -1 }
  }
  return { message: fallback, code: -1 }
}

/**
 * 合并三段错误码的提示：30xxx（项目/坐标系）+ 40xxx（地质数据）+ 50xxx（圈矿与储量），
 * 外加通用的 10004（接口不存在，属"前后端版本不一致"，不是业务错误）。
 * 返回类型统一为 ErrorHint（GeoErrorHint / ReserveErrorHint 结构一致）。
 */
function hintOf(code: number): ErrorHint | undefined {
  if (code <= 0) return undefined
  // 10004 排在业务段前面：它一旦出现，问题一定不在业务逻辑里
  if (code === 10004) {
    return {
      title: '后端没有这个接口',
      hint: '前后端版本不一致：前端已经用了新接口，后端进程还是旧的二进制。重新 go build -o webmine-api.exe ./cmd/webmine-api 后重启服务即可（数据不受影响）。',
    }
  }
  const project = errorHintOf(code)
  if (project) return project
  const geo = geoErrorHintOf(code)
  if (geo) return geo
  const reserve = reserveErrorHintOf(code)
  if (reserve) return reserve
  return undefined
}

/** 一句话串起"标题 + 原因"，用于 toast（Toast 只有两行位置）。 */
export function toastText(e: unknown, fallback = '操作失败'): string {
  const p = presentError(e, fallback)
  if (p.hint) return `${p.hint.title}：${p.message}`
  return p.message
}
