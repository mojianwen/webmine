/**
 * 导入页「字段映射」的方向互转与快照比对（纯函数，便于单测）。
 *
 * 两个方向很容易搞混，这里固定下来：
 *   - 后端契约：`{ 源列名: 标准字段 }`（例如 `{ 钻孔号: "hole_no" }`）；
 *   - 页面表单：`{ 标准字段: 源列名 }`（一行一个标准字段，右边填 Excel 列名）。
 * 历史 bug 就是把两者当同一个东西用，套用方案后一个字段都填不上。
 *
 * `sameMapping` 只为一件事存在：决定本次导入要不要把 mappingId 报给后端。
 * 批次上的 mapping_id 是审计证据（「这批按哪套方案对列」），套用后又手改过
 * 还记这个 id，就是在说谎。
 */

/** 后端契约 → 表单。同一标准字段出现多次时以第一条为准（表头重名已加 _2 后缀）。 */
export function invertMapping(m: Record<string, string>): Record<string, string> {
  const out: Record<string, string> = {}
  for (const [header, std] of Object.entries(m)) {
    if (!std || out[std]) continue
    out[std] = header
  }
  return out
}

/** 表单 → 后端契约：去掉空行（留空表示该字段不从文件取）。 */
export function buildMapping(form: Record<string, string>): Record<string, string> {
  const out: Record<string, string> = {}
  for (const [std, header] of Object.entries(form)) {
    const h = (header ?? '').trim()
    if (h) out[h] = std
  }
  return out
}

/**
 * 两份表单是否等价（逐字段比较，忽略首尾空格与空值差异）。
 *
 * 用「表单 → 表单」比较而不是「契约 → 契约」：契约里品位列是 `grade:TFe`，
 * 表单里是原列名，比契约会误判成"改过"。
 */
export function sameMapping(a: Record<string, string>, b: Record<string, string>): boolean {
  const keys = new Set([...Object.keys(a), ...Object.keys(b)])
  for (const k of keys) {
    if ((a[k] ?? '').trim() !== (b[k] ?? '').trim()) return false
  }
  return true
}
