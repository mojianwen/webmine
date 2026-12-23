package project

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/platform/httpx"
)

// designRoutes 是设计 7.3 / API-036~060 的 25 条接口清单（方法 + 路径）。
//
// 这张表是"契约"而不是"实现细节"：前端 6 个页面、后端的权限码、CI 的接口对账
// 都以它为准。改了路由必须先改这里——测试失败就是在提醒"你动了对外契约"。
var designRoutes = []struct {
	Method  string
	Path    string
	Perm    string
	APIName string
}{
	{"GET", "/api/v1/projects", "project:project:read", "API-036"},
	{"POST", "/api/v1/projects", "project:project:create", "API-037"},
	{"GET", "/api/v1/projects/:id", "project:project:read", "API-038"},
	{"PATCH", "/api/v1/projects/:id", "project:project:update", "API-039"},
	{"POST", "/api/v1/projects/:id/actions/archive", "project:project:archive", "API-040"},
	{"GET", "/api/v1/crs", "project:crs:read", "API-041"},
	{"POST", "/api/v1/crs", "project:crs:create", "API-042"},
	{"POST", "/api/v1/crs/:id/actions/new-version", "project:crs:update", "API-043"},
	{"POST", "/api/v1/crs/actions/validate-known-points", "project:crs:update", "API-044"},
	{"POST", "/api/v1/crs/actions/compare", "project:crs:read", "API-045"},
	{"GET", "/api/v1/vdatums", "project:datum:read", "API-046"},
	{"POST", "/api/v1/vdatums", "project:datum:create", "API-047"},
	{"POST", "/api/v1/vdatums/:id/actions/set-current", "project:datum:update", "API-047a"},
	{"GET", "/api/v1/unit-schemes", "project:unit:read", "API-048"},
	{"POST", "/api/v1/unit-schemes", "project:unit:create", "API-049"},
	{"POST", "/api/v1/unit-schemes/:id/actions/new-version", "project:unit:update", "API-050"},
	{"GET", "/api/v1/unit-schemes/:id/factors", "project:unit:read", "API-051"},
	{"GET", "/api/v1/layers", "project:layer:read", "API-052"},
	{"POST", "/api/v1/layers", "project:layer:create", "API-053"},
	{"PUT", "/api/v1/layers/:id", "project:layer:update", "API-054"},
	{"GET", "/api/v1/layer-maps", "project:layer:read", "API-055"},
	{"POST", "/api/v1/layer-maps", "project:layer:update", "API-056"},
	{"PUT", "/api/v1/layer-maps/:id", "project:layer:update", "API-056a"},
	{"GET", "/api/v1/levels", "project:layer:read", "API-057"},
	{"POST", "/api/v1/levels", "project:layer:update", "API-058"},
	{"PUT", "/api/v1/levels/:id", "project:layer:update", "API-058a"},
	{"GET", "/api/v1/code-rules", "project:layer:read", "API-059"},
	{"PUT", "/api/v1/code-rules/:id", "project:layer:update", "API-060"},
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

// TestRoutesMatchDesign 逐条对账设计接口表。
func TestRoutesMatchDesign(t *testing.T) {
	r := buildEngine(t)

	got := make(map[string]bool, len(r.Routes()))
	for _, rt := range r.Routes() {
		got[rt.Method+" "+rt.Path] = true
	}

	if len(got) != len(designRoutes) {
		t.Errorf("注册了 %d 条路由，设计是 %d 条", len(got), len(designRoutes))
	}
	for _, d := range designRoutes {
		key := d.Method + " " + d.Path
		if !got[key] {
			t.Errorf("%s 缺失：%s（%s）", d.APIName, key, d.Perm)
		}
	}
}

// TestStaticAndParamSiblingsCoexist 回归：/crs/actions/* 与 /crs/:id/* 必须能共存。
//
// gin 早期版本在同一层出现「静态段」与「通配段」时会 panic（conflicts with existing
// wildcard）。API-044/045 是 /crs/actions/...，API-043 是 /crs/:id/actions/...，
// 一旦升级/降级 gin 版本踩回老行为，这条用例会第一时间炸出来。
func TestStaticAndParamSiblingsCoexist(t *testing.T) {
	r := buildEngine(t)
	var static, param int
	for _, rt := range r.Routes() {
		switch {
		case strings.Contains(rt.Path, "/crs/actions/"):
			static++
		case strings.Contains(rt.Path, "/crs/:id/"):
			param++
		}
	}
	if static != 2 || param != 1 {
		t.Fatalf("crs 静态路由 %d 条、参数路由 %d 条，期望 2/1", static, param)
	}
}

// TestPermissionCodesExistInSeed 逐条校验权限码在种子数据里真的存在。
//
// 为什么这条测试重要：权限码是"字符串对字符串"的契约，写错了不会编译报错，
// 只会在运行时表现为"按钮永远不显示/接口永远 403"，且极难定位。
// 0009_seed 的权限码是「45 个 baseread + 档位展开」生成的，所以判定规则是：
//
//	① 基码 module:resource:read 必须出现在 0009 的 perms 列表里；
//	② 动作属于展开表 read/create/update/delete/run；
//	③ 不在展开表里的动作（archive）必须由后续迁移显式授权。
func TestPermissionCodesExistInSeed(t *testing.T) {
	root := repoRoot(t)
	seed, err := os.ReadFile(filepath.Join(root, "migrations", "0009_seed.up.sql"))
	if err != nil {
		t.Fatalf("读 0009_seed 失败：%v", err)
	}
	patch, err := os.ReadFile(filepath.Join(root, "migrations", "0010_m1_seed.up.sql"))
	if err != nil {
		t.Fatalf("读 0010_m1_seed 失败：%v", err)
	}

	baseCodes := map[string]bool{}
	for _, m := range regexp.MustCompile(`'([a-z]+:[a-z]+):read'`).FindAllStringSubmatch(string(seed), -1) {
		baseCodes[m[1]+":read"] = true
	}
	if len(baseCodes) != 45 {
		t.Fatalf("0009 里的基码 %d 个，期望 45 个（种子改过就要同步这条断言）", len(baseCodes))
	}

	expandable := map[string]bool{"read": true, "create": true, "update": true, "delete": true, "run": true}
	explicit := map[string]bool{}
	for _, m := range regexp.MustCompile(`'((?:project|geo|res|surface|survey|output|platform):[a-z]+:[a-z]+)'`).
		FindAllStringSubmatch(string(patch), -1) {
		explicit[m[1]] = true
	}

	for _, d := range designRoutes {
		parts := strings.Split(d.Perm, ":")
		if len(parts) != 3 {
			t.Fatalf("%s 的权限码 %q 不是三段式", d.APIName, d.Perm)
		}
		base := parts[0] + ":" + parts[1] + ":read"
		action := parts[2]
		if !baseCodes[base] {
			t.Errorf("%s 的基码 %q 不在 0009_seed 的 45 个基码里", d.APIName, base)
			continue
		}
		if expandable[action] {
			continue
		}
		if !explicit[d.Perm] {
			t.Errorf("%s 用了 %q，它不在档位展开动作里，且 0010 没有显式授权——"+
				"该权限对所有人都不存在，接口会永远 403", d.APIName, d.Perm)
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
