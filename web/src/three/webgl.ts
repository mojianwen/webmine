/**
 * WebGL 可用性探测（S1 / S2 共用）
 *
 * 单独成文件的原因：探测逻辑本身只有几行，但"什么时候**不能**调 getContext"这件事
 * 很反直觉，写在每个组件里就等于每个组件都可能抄错一遍。
 *
 * 两处细节：
 *   ① **先查构造函数**再 `getContext`：jsdom（页面单测环境）没有
 *      `WebGLRenderingContext`，直接调 getContext 会往控制台刷一串
 *      "Not implemented: HTMLCanvasElement.prototype.getContext"，把单测输出淹掉。
 *   ② 探测用的 canvas **不挂到 DOM 上**，用完即弃——它只为拿一次上下文，
 *      不需要参与布局，也不需要显式释放（没有引用即被回收）。
 */
export function supportsWebGL(): boolean {
  if (typeof WebGLRenderingContext === 'undefined') return false
  try {
    const c = document.createElement('canvas')
    return !!(c.getContext('webgl2') || c.getContext('webgl'))
  } catch {
    return false
  }
}
