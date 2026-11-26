package output

import "testing"

// 这两条是 M6-2 冒烟里真踩出来的回归，锁在这里比留在脚本里便宜：
// 冒烟要连库连服务，跑一次两分钟；这两个判定是纯函数，一毫秒。

// TestTemplateIDOfUsesID 新建/更新由 id 决定，不由 version 决定。
//
// 曾经的写法是 `if in.Version > 0 { return in.ID }`，于是前端漏传 version（或传 0）
// 时，一条更新被当成新建执行：INSERT 撞上 (mine_id, code) 唯一索引，
// 用户看到的是「模板编码已被占用，请换一个」。他手里明明就是那一套模板，
// 于是去改编码，改完变成两套同名模板，谁都不知道哪套在出货。
func TestTemplateIDOfUsesID(t *testing.T) {
	cases := []struct {
		name string
		in   TemplateInput
		want int64
	}{
		{"新建：无 id 无版本", TemplateInput{}, 0},
		{"新建：只填了编码", TemplateInput{Code: "BLOCK-2026"}, 0},
		{"更新：id + 正确版本", TemplateInput{ID: 12, Version: 3}, 12},
		{"更新：id 有、版本漏传（旧实现会误判成新建）", TemplateInput{ID: 12}, 12},
		{"更新：id 有、版本被前端填成 0", TemplateInput{ID: 12, Version: 0}, 12},
	}
	for _, c := range cases {
		if got := templateIDOf(c.in); got != c.want {
			t.Errorf("%s：templateIDOf=%d，期望 %d", c.name, got, c.want)
		}
	}
}

// TestIsBuiltinCode 内置标记只认 STD- 前缀。
//
// 为什么值得写：列表里的「内置」字样是从编码推出来的，不是一个独立字段。
// 认错了的后果是用户自建的模板被标成内置、失去停用入口（前端对内置不给删除按钮），
// 或者内置模板被当成自建、删掉之后下次打开又回来。
func TestIsBuiltinCode(t *testing.T) {
	yes := []string{"STD-BLOCK", "STD-SECTION", "STD-QUALITY", "STD-QUANTITY"}
	no := []string{"BLOCK-2026", "std-block", "SMK-QTY-123456", "", "XSTD-BLOCK"}
	for _, code := range yes {
		if !isBuiltinCode(code) {
			t.Errorf("%q 应判为内置", code)
		}
	}
	for _, code := range no {
		if isBuiltinCode(code) {
			t.Errorf("%q 不应判为内置", code)
		}
	}
}
