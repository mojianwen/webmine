package surface

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/platform/httpx"
)

// surfaceRoutes M4 第一批的接口清单（方法 + 路径 + 权限码）。
//
// 这张表是"对外契约"：前端 PG-50/51/52、CI 的接口对账都以它为准。
// 与设计 7.2.6 的差异（补充 5 条点集/载荷接口）在 http.go 文件头与 docs/12 登记。
var surfaceRoutes = []struct {
	Method string
	Path   string
	Perm   string
	Name   string
}{
	{"GET", "/api/v1/surface/point-sets", "surface:point:read", "点集列表 PG-51"},
	{"POST", "/api/v1/surface/point-sets/import", "surface:point:create", "点集导入（补充）"},
	{"GET", "/api/v1/surface/point-sets/:id", "surface:point:read", "点集详情（补充）"},
	{"GET", "/api/v1/surface/point-sets/:id/points", "surface:point:read", "点预览（补充）"},
	{"DELETE", "/api/v1/surface/point-sets/:id", "surface:point:delete", "删点集（补充）"},

	{"GET", "/api/v1/surface/dtms", "surface:dtm:read", "DTM 列表 API-125"},
	{"POST", "/api/v1/surface/dtms", "surface:dtm:run", "构网 API-126"},
	{"GET", "/api/v1/surface/dtms/:id", "surface:dtm:read", "DTM 详情 API-127"},
	{"GET", "/api/v1/surface/dtms/:id/chunks", "surface:dtm:read", "分块清单 API-128"},
	{"GET", "/api/v1/surface/dtms/:id/preview", "surface:dtm:read", "网格预览（补充）"},
	{"GET", "/api/v1/surface/dtms/:id/mesh", "surface:dtm:read", "三维整网（补充）"},
	{"DELETE", "/api/v1/surface/dtms/:id", "surface:dtm:delete", "删 DTM（补充）"},

	{"GET", "/api/v1/surface/mesh-chunks/:id/payload", "surface:dtm:read", "分块载荷 WMTIN1（补充）"},

	// B-04 体积算量（API-131/132/133 + 补充的列表与删除）
	{"POST", "/api/v1/surface/volumes/tin", "surface:volume:run", "三角网法体积 API-131"},
	{"POST", "/api/v1/surface/volumes/grid", "surface:volume:run", "格网法体积+分层 API-132"},
	{"GET", "/api/v1/surface/volumes", "surface:volume:read", "体积结果列表（补充）"},
	{"GET", "/api/v1/surface/volumes/:id", "surface:volume:read", "体积结果详情 API-133"},
	{"DELETE", "/api/v1/surface/volumes/:id", "surface:volume:delete", "删体积结果（补充）"},

	// B-05 土方平衡（设计未给 API；权限码复用 surface:volume:*）
	{"POST", "/api/v1/surface/balances", "surface:volume:run", "土方平衡求解（补充）"},
	{"GET", "/api/v1/surface/balances", "surface:volume:read", "平衡结果列表（补充）"},
	{"GET", "/api/v1/surface/balances/:id", "surface:volume:read", "平衡结果详情（补充）"},
	{"DELETE", "/api/v1/surface/balances/:id", "surface:volume:delete", "删平衡结果（补充）"},

	// B-07 等高线与剖面导出（设计未给 API；权限码复用 surface:dtm:read）
	{"GET", "/api/v1/surface/dtms/:id/contours", "surface:dtm:read", "等高线生成（导出用）"},
	{"GET", "/api/v1/surface/dtms/:id/profile", "surface:dtm:read", "剖面计算（导出用）"},
	{"POST", "/api/v1/surface/dtms/:id/export/contour-dxf", "surface:dtm:read", "等高线 DXF 导出"},
	{"POST", "/api/v1/surface/dtms/:id/export/section-dxf", "surface:dtm:read", "剖面 DXF 导出"},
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

// TestRoutesMatchContract 逐条对账 M4 第一批接口表。
func TestRoutesMatchContract(t *testing.T) {
	r := buildEngine(t)
	got := make(map[string]bool, len(r.Routes()))
	for _, rt := range r.Routes() {
		got[rt.Method+" "+rt.Path] = true
	}
	if len(got) != len(surfaceRoutes) {
		t.Errorf("注册了 %d 条路由，清单是 %d 条", len(got), len(surfaceRoutes))
	}
	for _, d := range surfaceRoutes {
		key := d.Method + " " + d.Path
		if !got[key] {
			t.Errorf("%s 缺失：%s（%s）", d.Name, key, d.Perm)
		}
	}
}

// TestPermissionCodesExistInSeed 校验权限码在 0009 种子里有基码且动作可展开。
func TestPermissionCodesExistInSeed(t *testing.T) {
	root := repoRoot(t)
	seed, err := os.ReadFile(filepath.Join(root, "migrations", "0009_seed.up.sql"))
	if err != nil {
		t.Fatalf("读 0009_seed 失败：%v", err)
	}
	baseCodes := map[string]bool{}
	for _, m := range regexp.MustCompile(`'([a-z]+:[a-z]+):read'`).FindAllStringSubmatch(string(seed), -1) {
		baseCodes[m[1]+":read"] = true
	}
	expandable := map[string]bool{"read": true, "create": true, "update": true, "delete": true, "run": true}

	for _, d := range surfaceRoutes {
		parts := strings.Split(d.Perm, ":")
		if len(parts) != 3 {
			t.Fatalf("%s 的权限码 %q 不是三段式", d.Name, d.Perm)
		}
		base := parts[0] + ":" + parts[1] + ":read"
		if !baseCodes[base] {
			t.Errorf("%s 的基码 %q 不在 0009_seed 的基码里", d.Name, base)
		}
		if !expandable[parts[2]] {
			t.Errorf("%s 用了 %q，它不是档位展开动作，且无显式授权", d.Name, d.Perm)
		}
	}
}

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
