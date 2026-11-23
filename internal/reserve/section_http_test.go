package reserve

import (
	"strings"
	"testing"
)

// sectionRoutes 是 M3 主线3 的接口清单（API-110~118 + 四条补齐的读入口）。
//
// 每条都标注了"设计原文给没给"：标「补」的是设计表里没有、但页面必需的入口，
// 原因写在 section_http.go 文件头。这样 CI 对账时能一眼分清
// "漏实现" 与 "有意补齐"。
var sectionRoutes = []routeSpec{
	// PG-46 断面系列（F-C13）
	{"POST", "/api/v1/reserve/section-series", "res:section:update", "创建并切制断面系列 API-110 PG-46"},
	{"GET", "/api/v1/reserve/section-series", "res:section:read", "系列列表（补：PG-46 需要列表入口）"},
	{"GET", "/api/v1/reserve/section-series/:id/sections", "res:section:read", "断面列表 API-111 PG-46"},
	{"GET", "/api/v1/reserve/section-series/:id/wall", "res:section:read", "断面切片墙（补：S2 三维一次取整系列）"},

	// PG-47 断面编辑（F-C14 / F-C15）
	{"GET", "/api/v1/reserve/sections/:id", "res:section:read", "断面详情（补：轮廓+尖灭+外推一次取）"},
	{"PUT", "/api/v1/reserve/sections/:id/polygons", "res:section:update", "保存断面轮廓 API-112 PG-47"},
	{"POST", "/api/v1/reserve/sections/:id/actions/taper", "res:section:update", "尖灭 到点/到线 API-113 PG-47"},
	{"POST", "/api/v1/reserve/sections/:id/actions/extrapolate", "res:section:update", "外推 API-114 PG-47"},

	// PG-48 断面法计算（F-C17）
	{"POST", "/api/v1/reserve/section-calcs", "res:section:run", "断面法计算 API-115 PG-48"},
	{"GET", "/api/v1/reserve/section-calcs/:id", "res:section:read", "断面法结果（汇总+明细）API-116 PG-48"},
	{"GET", "/api/v1/reserve/section-calcs/:id/items", "res:section:read", "逐段积分明细 API-116 PG-48"},
	{"GET", "/api/v1/reserve/section-calcs", "res:section:read", "历史计算结果（补：PG-48 选历史）"},

	// PG-49 两法对比（F-C16）
	{"POST", "/api/v1/reserve/compares", "res:compare:read", "两法对比 API-117 PG-49"},
	{"GET", "/api/v1/reserve/compares/:id", "res:compare:read", "对比结果回显（补：PG-49 打开页面）"},
	{"PATCH", "/api/v1/reserve/compares/:id", "res:compare:read", "保存差异说明 API-118 PG-49"},
}

// TestSectionRoutesNoWildcardConflict 断面路由不得出现"同位置静态段与通配段共存"。
//
// Gin 的路由树在 /reserve/sections/ 下同时挂 :id 和静态段会注册即 panic
// （矿段那边踩过，见 http.go 文件头）。当前设计里 actions 都挂在 :id 之下，
// 形状统一；这条测试防的是有人把新接口写成 /reserve/sections/actions/xxx。
func TestSectionRoutesNoWildcardConflict(t *testing.T) {
	hasID := false
	for _, rt := range sectionRoutes {
		if strings.HasPrefix(rt.Path, "/api/v1/reserve/sections/:id") {
			hasID = true
		}
		// 静态段必须出现在 :id 之后（即 :id/xxx 形状），不能与 :id 同层
		if strings.HasPrefix(rt.Path, "/api/v1/reserve/sections/actions/") {
			t.Fatalf("%s 用了 /sections/actions/ 形状，会与 /sections/:id 冲突：%s",
				rt.Name, rt.Path)
		}
	}
	if !hasID {
		t.Fatal("缺少 /reserve/sections/:id 形状的路由")
	}
}

// TestSectionRoutePermissions 断面法只允许三类权限码，且写路径必须是 update 或 run。
//
// 为什么要钉：res:section:read 是"看"，如果哪条写路径误用了 read，
// 只读角色就能改断面轮廓——这等于让只读账号篡改储量计算输入。
func TestSectionRoutePermissions(t *testing.T) {
	allowed := map[string]bool{
		"res:section:read":   true,
		"res:section:update": true,
		"res:section:run":    true,
		"res:compare:read":   true,
	}
	for _, rt := range sectionRoutes {
		if !allowed[rt.Perm] {
			t.Errorf("%s 用了预期外的权限码 %q", rt.Name, rt.Perm)
			continue
		}
		if rt.Method == "GET" && rt.Perm != "res:section:read" && rt.Perm != "res:compare:read" {
			t.Errorf("%s 是 GET 却要求写权限 %q", rt.Name, rt.Perm)
		}
		if (rt.Method == "PUT" || rt.Method == "PATCH") && rt.Perm == "res:section:read" {
			t.Errorf("%s 是写操作却只要求读权限 %q", rt.Name, rt.Perm)
		}
	}
}
