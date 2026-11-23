package reserve

import (
	"strings"
	"testing"
)

// blockRoutes 是 M3 主线2 的接口清单（方法 + 路径 + 权限码）。
//
// 与 designRoutes 一样，这是"对外契约"：前端 PG-43/PG-44/PG-45 三个页面
// 与 CI 的接口对账都以它为准。改了路由必须先改这里。
//
// 两条偏离设计 7.3 表的补充路由（原因见 block_http.go 文件头）：
//
//	合并 / 分解（F-C11）：设计给了功能与页面，却没给 API 行，补 merge / split。
//	块段 id 放 body 而不是路径，因为 /reserve/blocks 下面已经挂了静态段
//	divide / calc，再挂 :id 通配段 gin 注册即 panic（矿段那边踩过）。
var blockRoutes = []routeSpec{
	// PG-43 块段划分工作台（F-C07~C09）
	{"POST", "/api/v1/reserve/blocks/divide", "res:block:run", "块段划分 API-105 PG-43"},
	// PG-44 块段计算（F-C10，ALG-10 / ALG-15）
	{"POST", "/api/v1/reserve/blocks/calc", "res:block:run", "块段计算 API-106 PG-44"},
	// PG-43 / PG-44 列表
	{"GET", "/api/v1/reserve/blocks", "res:block:read", "块段列表 API-107 PG-43/44"},
	// PG-44 / PG-45 整批结果
	{"GET", "/api/v1/reserve/blocks/calc/:calcId", "res:block:read", "计算结果整批 API-108 PG-44/45"},
	// PG-45 块段报告：计算链快照 + 历史链列表
	{"GET", "/api/v1/reserve/calc-chains/:id", "res:block:read", "计算链快照 API-109 PG-45"},
	{"GET", "/api/v1/reserve/calc-chains", "res:block:read", "计算链列表（补，PG-45 选历史）"},
	// F-C11 块段合并分解（设计无 API 行，补）
	{"POST", "/api/v1/reserve/blocks/merge", "res:block:run", "合并块段 F-C11"},
	{"POST", "/api/v1/reserve/blocks/split", "res:block:run", "分解块段 F-C11"},
	// B-06：三维棱柱的竖向定位来源。设计 7.3 表没有这条，属 S3 增强补口。
	{"POST", "/api/v1/reserve/blocks/fill-floor", "res:block:run", "底板高程回填 B-06"},
	// PG-43 块段体三维（补：S3 一次取整项目的块段 + 中段标高 + 计算厚度 + 重叠对）
	{"GET", "/api/v1/reserve/blocks/prisms", "res:block:read", "块段棱柱三维（补：S3）"},
}

// TestBlockRoutesNoWildcardConflict 锁住「块段 id 走 body，不走路径」这个有意偏离。
//
// 若哪天有人把 merge 改成 /reserve/blocks/:id/actions/merge，
// 它会和 /reserve/blocks/divide 在同一位置冲突，gin 注册就 panic。
// buildEngine 里已有 recover 兜住，这里再给一条能读懂的红：
func TestBlockRoutesNoWildcardConflict(t *testing.T) {
	r := buildEngine(t)

	want := map[string]bool{
		"POST /api/v1/reserve/blocks/divide": true,
		"POST /api/v1/reserve/blocks/calc":   true,
		"POST /api/v1/reserve/blocks/merge":  true,
		"POST /api/v1/reserve/blocks/split":  true,
	}
	for _, rt := range r.Routes() {
		if want[rt.Method+" "+rt.Path] {
			delete(want, rt.Method+" "+rt.Path)
		}
		// 任何 /reserve/blocks/:xxx 形状都应报错（calc/:calcId 挂在静态段 calc 之下，不算）
		if strings.HasPrefix(rt.Path, "/api/v1/reserve/blocks/:") {
			t.Fatalf("出现了通配段路由 %s %s：它会与 /reserve/blocks/divide 冲突", rt.Method, rt.Path)
		}
	}
	for k := range want {
		t.Errorf("缺少 %s", k)
	}
}
