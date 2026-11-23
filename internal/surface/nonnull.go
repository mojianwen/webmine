// nonnull.go 「空集合必须是 []，不能是 null」的统一出口。
//
// 与 reserve/geo 同一契约：GORM 命中零行时切片保持 nil，encoding/json 会序列化成
// null，前端 `items.filter(...)` 直接崩。空集合在协议语义里天然是 []。
// 护栏只放在服务层返回口一处，避免前端到处写 `?? []`。
package surface

// nonNil 把 nil 切片换成同类型的空切片（元素不变，只为消除 JSON null）。
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
