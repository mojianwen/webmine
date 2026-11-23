// 门户展示用纯函数：不依赖 Vue / 网络 / localStorage，便于单测与复用。

/** 问候语：欢迎回来，老莫！ */
export function greeting(name?: string | null): string {
  return `欢迎回来，${name?.trim() || '朋友'}！`
}

/** 今日日期：2026年11月8日星期日 */
export function formatToday(date: Date): string {
  return date.toLocaleDateString('zh-CN', {
    year: 'numeric',
    month: 'long',
    day: 'numeric',
    weekday: 'long',
  })
}

/**
 * 指标占位：拿不到数据时显示破折号。
 * 监测接口未返回与「真实为 0」是两件事，不能用 0 顶替。
 */
export function statText(value: number | null | undefined): string {
  return typeof value === 'number' && Number.isFinite(value) ? String(value) : '—'
}

/**
 * 由权限码推导展示用角色名。
 * 登录响应目前不返回角色名（只有权限码），展示层按权限反推，避免前端写死。
 *
 * M0-d 修正：原来判断用的 platform:role:write / platform:user:write / monitor:view /
 * project:read 四个码在后端权限集里一个都不存在（0009 种子只派生 create/update/delete/run，
 * 没有 write 这一档），结果所有人永远显示"普通用户"。
 * 现按 6 个内置角色的权限签名判定，签名取自 0009 种子的角色×能力包矩阵：
 *   R-ADM  平台包 C 档 → 唯一持有 platform:role:update
 *   R-CHIEF 储量包 A 档 → 唯一持有 res:reserve:approve
 *   R-SUR  测量包 C 档 → 持有 survey:tunnel:run
 *   R-IMP  表面包 C 档 + 测量包 R 档 → 持有 surface:dtm:run 但不持有 survey:tunnel:run
 *   R-GEO  地质包 C 档 → 持有 geo:import:run
 *   R-MGR  全 R 档 → 无任何写权限，落到最后一档
 * 判定顺序即优先级，调整顺序会改变结果，勿随意调换。
 */
export function roleLabelOf(permissions: readonly string[]): string {
  const has = (code: string) => permissions.includes(code)
  if (has('platform:role:update')) return '系统管理员'
  if (has('res:reserve:approve')) return '总工程师'
  if (has('survey:tunnel:run')) return '测量技术员'
  if (has('surface:dtm:run')) return '实施工程师'
  if (has('geo:import:run')) return '地质技术员'
  if (has('platform:task:read')) return '矿长'
  return '普通用户'
}
