package reserve

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/platform/httpx"
)

// designRoutes 是 M3 主线1 的接口清单（方法 + 路径 + 权限码）。
//
// 这张表是"对外契约"：前端 PG-40/PG-41/PG-42 三个页面、CI 的接口对账都以它为准。
// 改了路由必须先改这里。
//
// 与设计 7.2.5 的一处路径偏离已在此处体现（并在 http.go 文件头记了原因）：
//
//	API-102 设计为 POST /reserve/segments/actions/merge，
//	实际挂 POST /reserve/segments/:id/actions/merge —— Gin 同一位置不允许
//	静态段与通配段共存（注册即 panic），merge 与 split 形状对齐。
//
// routeSpec 一条对外契约：方法 + 路径 + 权限码 + 人话说明。
type routeSpec struct {
	Method string
	Path   string
	Perm   string
	Name   string
}

// allRoutes 是本期已注册的全部对外契约（主线1 矿段 + 主线2 块段 + 主线3 断面法）。
//
// 路由对账与权限码检查都针对这张合并表：新增路由忘了登记，这里就会红。
func allRoutes() []routeSpec {
	out := make([]routeSpec, 0, len(designRoutes)+len(blockRoutes)+len(sectionRoutes)+len(versionRoutes))
	out = append(out, designRoutes...)
	out = append(out, blockRoutes...)
	out = append(out, sectionRoutes...)
	out = append(out, versionRoutes...)
	return out
}

var designRoutes = []routeSpec{
	// PG-41 工业指标方案（F-C01）
	{"GET", "/api/v1/reserve/cutoff-schemes", "res:cutoff:read", "方案列表 API-097 PG-41"},
	{"POST", "/api/v1/reserve/cutoff-schemes", "res:cutoff:create", "建方案 API-098 PG-41"},
	{"POST", "/api/v1/reserve/cutoff-schemes/preview", "res:cutoff:read", "未保存指标预演 SF-12"},
	{"POST", "/api/v1/reserve/cutoff-schemes/:id/actions/preview", "res:cutoff:read", "已保存方案预演 API-099 PG-41"},

	// PG-40 圈矿工作台（F-C02~C05）
	{"POST", "/api/v1/reserve/delineations", "res:segment:update", "圈定矿段 API-100 PG-40"},

	// PG-40/PG-42 矿段（F-C06）
	{"GET", "/api/v1/reserve/segments", "res:segment:read", "矿段列表 API-101 PG-42"},
	{"GET", "/api/v1/reserve/segments/:id", "res:segment:read", "矿段详情（含理由链）"},
	{"POST", "/api/v1/reserve/segments/:id/actions/merge", "res:segment:update", "合并矿段 API-102 PG-40"},
	{"POST", "/api/v1/reserve/segments/:id/actions/split", "res:segment:update", "拆分矿段 API-103 PG-40"},
	{"PATCH", "/api/v1/reserve/segments/:id", "res:segment:update", "手工改边界 API-104 PG-40"},
}

// buildEngine 只装路由，不装鉴权：测试只关心"路由表长什么样"。
func buildEngine(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	mw := httpx.NewMiddleware(nil)
	defer func() {
		if rec := recover(); rec != nil {
			t.Fatalf("注册路由时 panic（多半是 gin 通配符冲突）：%v", rec)
		}
	}()
	Mount(nil)(r, mw)
	return r
}

// TestRoutesMatchDesign 逐条对账接口表（主线1 + 主线2）。
func TestRoutesMatchDesign(t *testing.T) {
	r := buildEngine(t)
	want := allRoutes()

	got := make(map[string]bool, len(r.Routes()))
	for _, rt := range r.Routes() {
		got[rt.Method+" "+rt.Path] = true
	}

	if len(got) != len(want) {
		names := make([]string, 0, len(got))
		for k := range got {
			names = append(names, k)
		}
		t.Errorf("注册了 %d 条路由，契约表是 %d 条：%v", len(got), len(want), names)
	}
	for _, d := range want {
		key := d.Method + " " + d.Path
		if !got[key] {
			t.Errorf("%s 缺失：%s（%s）", d.Name, key, d.Perm)
		}
	}
}

// TestMergeRouteIsUnderID 锁住「merge 挂在 :id 下」这个有意偏离。
//
// 若哪天有人按设计原文改成 /reserve/segments/actions/merge，gin 会 panic
// （静态段与 :id 通配段冲突）。这里提前给一条能读懂的红：
func TestMergeRouteIsUnderID(t *testing.T) {
	r := buildEngine(t)
	var hasIDStyle, hasStatic bool
	for _, rt := range r.Routes() {
		switch rt.Path {
		case "/api/v1/reserve/segments/:id/actions/merge":
			hasIDStyle = true
		case "/api/v1/reserve/segments/actions/merge":
			hasStatic = true
		}
	}
	if hasStatic {
		t.Fatal("出现了 /segments/actions/merge：它会与 /segments/:id 冲突（gin 注册即 panic）")
	}
	if !hasIDStyle {
		t.Fatal("缺少 /segments/:id/actions/merge")
	}
}

// TestPermissionCodesExistInSeed 校验全部权限码在种子数据里真的存在。
//
// 两条通路，缺一不可：
//  1. 档位展开：0009 的 perms 里声明基码 :read + 角色档位（C/R/A），
//     能机械展开出 read/create/update/delete/run 五个动作（res:block:run 走这条）；
//  2. 显式授权：动作名不在上面五个里（approve/submit/publish/export），
//     必须在某个迁移里被单独 INSERT 进 sys_role_permission，
//     否则这条路由挂上去就是**对所有人永久 403**，而报错长得像"角色配错了"。
//
// 第 2 条的典型受害者就是本模块：res:reserve:submit / publish 是档位展开不出来的，
// 由迁移 0016 补授权；res:reserve:approve 由 0009 手工补授给 R-CHIEF。
func TestPermissionCodesExistInSeed(t *testing.T) {
	root := repoRoot(t)
	seedPath := filepath.Join(root, "migrations", "0009_seed.up.sql")
	seed, err := os.ReadFile(seedPath)
	if err != nil {
		t.Fatalf("读 0009_seed 失败：%v", err)
	}

	baseCodes := map[string]bool{}
	for _, m := range regexp.MustCompile(`'([a-z]+:[a-z]+):read'`).FindAllStringSubmatch(string(seed), -1) {
		baseCodes[m[1]+":read"] = true
	}

	expandable := map[string]bool{"read": true, "create": true, "update": true, "delete": true, "run": true}

	// 扫全部迁移里出现过的三段式权限码，作为"显式授权"的候选集。
	// 这类字符串在 SQL 里只会出现在 sys_role_permission.perm_code 的位置，
	// 不会与业务字典值混淆（字典值没有 module:resource:action 这种形状）。
	explicit := map[string]bool{}
	permRe := regexp.MustCompile(`'([a-z]+:[a-z_]+:[a-z]+)'`)
	files, gerr := filepath.Glob(filepath.Join(root, "migrations", "*.sql"))
	if gerr != nil {
		t.Fatalf("扫描迁移目录失败：%v", gerr)
	}
	for _, f := range files {
		b, rerr := os.ReadFile(f)
		if rerr != nil {
			t.Fatalf("读迁移 %s 失败：%v", f, rerr)
		}
		for _, m := range permRe.FindAllStringSubmatch(string(b), -1) {
			explicit[m[1]] = true
		}
	}

	for _, d := range allRoutes() {
		parts := strings.Split(d.Perm, ":")
		if len(parts) != 3 {
			t.Fatalf("%s 的权限码 %q 不是三段式", d.Name, d.Perm)
		}
		base := parts[0] + ":" + parts[1] + ":read"
		action := parts[2]
		if !baseCodes[base] {
			t.Errorf("%s 的基码 %q 不在 0009_seed 的基码里", d.Name, base)
			continue
		}
		if expandable[action] {
			continue
		}
		if !explicit[d.Perm] {
			t.Errorf("%s 用了 %q，它既不是档位展开动作，也没有在迁移里显式授权——该权限对所有人都不存在", d.Name, d.Perm)
		}
	}
}

// repoRoot 从测试工作目录往上找 go.mod。
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		dir = filepath.Dir(dir)
	}
	t.Fatal("找不到仓库根目录（go.mod）")
	return ""
}
