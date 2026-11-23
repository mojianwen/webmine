package geo

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/platform/httpx"
)

// designRoutes 是 M2 主线1 的接口清单（方法 + 路径 + 权限码）。
//
// 这张表是"对外契约"：前端 PG-20/21/22 三个页面、CI 的接口对账都以它为准。
// 改了路由必须先改这里。
var designRoutes = []struct {
	Method string
	Path   string
	Perm   string
	Name   string
}{
	{"GET", "/api/v1/geo/holes", "geo:hole:read", "钻孔库总览 PG-20"},
	{"GET", "/api/v1/geo/holes/:id", "geo:hole:read", "单孔详情 PG-22"},
	{"GET", "/api/v1/geo/holes/:id/trajectory", "geo:hole:read", "轨迹推算 ALG-05"},
	{"POST", "/api/v1/geo/holes", "geo:hole:create", "单孔录入 F-B08"},
	{"GET", "/api/v1/geo/datasets", "geo:hole:read", "数据集列表"},
	{"POST", "/api/v1/geo/datasets", "geo:mapping:update", "建库 F-B01"},
	{"POST", "/api/v1/geo/datasets/:id/lith-backfill", "geo:sample:update", "补全岩性代号（数据清理）"},
	{"POST", "/api/v1/geo/datasets/:id/survey-infer", "geo:hole:update", "补推算测斜（数据完善）"},
	{"GET", "/api/v1/geo/field-mappings", "geo:mapping:read", "字段映射列表"},
	{"POST", "/api/v1/geo/field-mappings", "geo:mapping:update", "建字段映射 F-B01"},
	{"PUT", "/api/v1/geo/field-mappings/:id", "geo:mapping:update", "改字段映射（乐观锁）"},
	{"POST", "/api/v1/geo/imports", "geo:import:run", "批量导入 F-B07/15/16 PG-23"},
	{"GET", "/api/v1/geo/imports", "geo:import:read", "导入批次列表"},
	{"GET", "/api/v1/geo/imports/:id", "geo:import:read", "导入批次详情"},
	{"POST", "/api/v1/geo/imports/:id/transform-confirm", "geo:import:run", "坐标转换确认 BR-06"},
	{"POST", "/api/v1/geo/excel/inspect", "geo:import:read", "Excel 页签探测（多页签识别）"},
	{"POST", "/api/v1/geo/excel/workbook", "geo:import:run", "工作簿一键导入（按页签逐表落库）"},

	// 主线3 治理与统计（PG-24~29）
	{"POST", "/api/v1/geo/checks", "geo:check:run", "执行数据体检 F-B09 PG-24"},
	{"GET", "/api/v1/geo/checks", "geo:check:read", "体检批次列表"},
	{"GET", "/api/v1/geo/checks/:id", "geo:check:read", "体检批次详情"},
	{"POST", "/api/v1/geo/check-issues/:id/ignore", "geo:check:update", "忽略体检问题"},
	{"GET", "/api/v1/geo/topgrade-schemes", "geo:topgrade:read", "特高品位方案列表"},
	{"POST", "/api/v1/geo/topgrade-schemes", "geo:topgrade:run", "建特高品位方案 F-B10"},
	{"POST", "/api/v1/geo/topgrade-schemes/:id/preview", "geo:topgrade:run", "特高品位预演 PG-25"},
	{"POST", "/api/v1/geo/topgrade-schemes/:id/apply", "geo:topgrade:run", "应用特高品位处理"},
	{"GET", "/api/v1/geo/composite-schemes", "geo:composite:read", "组合方案列表"},
	{"POST", "/api/v1/geo/composite-schemes", "geo:composite:run", "建组合方案 F-B13"},
	{"POST", "/api/v1/geo/composite-schemes/:id/run", "geo:composite:run", "执行组合样 PG-28"},
	{"GET", "/api/v1/geo/composite-samples", "geo:composite:read", "组合样列表"},
	{"POST", "/api/v1/geo/stats", "geo:stat:run", "执行统计 F-B11/F-B12"},
	{"GET", "/api/v1/geo/stats", "geo:stat:read", "统计结果 PG-26/27"},
	{"POST", "/api/v1/geo/quality-reports", "geo:quality:run", "生成质量报告 F-B14"},
	{"GET", "/api/v1/geo/quality-reports", "geo:quality:read", "质量报告列表 PG-29"},
	{"GET", "/api/v1/geo/quality-reports/:id", "geo:quality:read", "质量报告详情"},
	{"GET", "/api/v1/geo/versions", "geo:version:read", "数据集版本列表 PG-32"},
	{"POST", "/api/v1/geo/versions", "geo:version:create", "提交数据集版本 F-B17"},

	// 主线4 版本对比/回滚/锁定 + 导出（PG-32）
	{"GET", "/api/v1/geo/versions/diff", "geo:version:read", "版本对比（重放 delta）"},
	{"POST", "/api/v1/geo/versions/:id/rollback", "geo:version:create", "回滚到历史版本 F-B17"},
	{"POST", "/api/v1/geo/versions/:id/lock", "geo:version:update", "锁定版本"},
	{"GET", "/api/v1/geo/datasets/:id/manifest", "geo:version:read", "计算输入凭据 API-064"},
	{"POST", "/api/v1/geo/exports", "geo:export:run", "数据导出/反向导出 F-B18"},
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

// TestRoutesMatchDesign 逐条对账主线1 接口表。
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
			t.Errorf("%s 缺失：%s（%s）", d.Name, key, d.Perm)
		}
	}
}

// TestPermissionCodesExistInSeed 校验 M2 权限码在种子数据里真的存在。
//
// M2 的权限码 base 是 geo:hole / geo:mapping（都在 0009 的 B 包 11 资源里），
// R-GEO 在 B 包是 'C' 档 → read/create/update/delete/run 五动作齐全。
// 所以 geo:hole:create、geo:mapping:update 都应由 0009 的 regexp_replace 展开生成。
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

	for _, d := range designRoutes {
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
		if !expandable[action] {
			t.Errorf("%s 用了 %q，它不是档位展开动作，且无显式授权——该权限对所有人都不存在", d.Name, d.Perm)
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
