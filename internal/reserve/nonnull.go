// nonnull.go 「空集合必须是 []，不能是 null」的统一处理。
//
// 起因（PG-42 矿段列表事故）：
//
//	GORM 的 Scan/Find 命中零行时，目标切片保持 nil；encoding/json 再把 nil 切片
//	序列化成 JSON 的 null。前端 `res.items` 拿到 null 后执行 `items.filter(...)`，
//	直接抛 `Cannot read properties of null (reading 'filter')`，整页渲染崩掉。
//
//	而「没有数据」恰恰是最常见的状态：新建项目还没圈矿、刚切了筛选条件、翻到最后一页。
//	空集合在协议语义里天然是 []，不是"值缺失"。
//
// 这条契约钉在 repo 层的返回口：只要方法签名返回切片，就保证非 nil。
// 这样服务层不用逐个兜底，前端也不必到处写 `?? []`——真正的护栏只该有一处，
// 散落的多处兜底最后往往只兜住了记得写的那几处。
package reserve

// nonNil 把 nil 切片换成同类型的空切片（元素不变，只为消除 JSON null）。
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
