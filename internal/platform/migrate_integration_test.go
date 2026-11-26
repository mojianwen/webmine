// 迁移集成测试（M0 验收判据①：migrate up 建全表、down 可回退）。
//
// 为什么用环境变量门控而不是直接引入 testcontainers-go：
//  1. 本地开发机不一定装得动 Docker（本机 dockerDesktopLinuxEngine 管道就不存在），
//     硬依赖容器会让 `go test ./...` 在没有 Docker 的机器上直接红，等于逼人 -short 跳过；
//  2. 断言的实质是「对真实 PostgreSQL 执行 up/down 后结构正确」，
//     CI 里 postgres service 容器已经提供了真实 PG，再套一层 testcontainers 只是多一层代理；
//  3. 少一个重量级依赖，单机形态原则同样适用（10.2「少一个组件就少一个现场失败点」）。
//
// 运行方式：
//
//	WEBMINE_TEST_DSN='postgres://user:pass@127.0.0.1:5432/webmine_test?sslmode=disable' \
//	  go test ./internal/platform/ -run TestMigrate -v
//
// 未设置该环境变量时整组跳过（本地 `go test ./...` 因此保持绿色）。
package platform_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/lib/pq" // database/sql 驱动（随 golang-migrate 的 postgres 驱动一并引入）

	"github.com/daoyuntech/webmine/internal/platform"
)

// migrationsDir 返回仓库内的迁移目录（测试工作目录是 internal/platform）。
func migrationsDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "migrations"))
	if err != nil {
		t.Fatalf("定位迁移目录失败：%v", err)
	}
	if _, statErr := os.Stat(dir); statErr != nil {
		t.Fatalf("迁移目录不可用 %s：%v", dir, statErr)
	}
	return dir
}

// testDSN 取集成测试库连接串，并对"误连生产库"做了硬保护。
func testDSN(t *testing.T) string {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("WEBMINE_TEST_DSN"))
	if dsn == "" {
		t.Skip("未设置 WEBMINE_TEST_DSN，跳过迁移集成测试（CI 里由 postgres service 提供）")
	}
	// 这个测试会 DROP SCHEMA public，绝不允指到正式库上。
	// 判定方式：库名必须含 test —— 比"靠人记住别指错"可靠。
	if !strings.Contains(dsn, "test") {
		t.Fatalf("WEBMINE_TEST_DSN 指向的库名不含 test，拒绝执行破坏性测试：%s", maskDSN(dsn))
	}
	return dsn
}

func maskDSN(dsn string) string {
	// 只保留库名与用户，避免把密码打进日志
	if i := strings.Index(dsn, "@"); i > 0 {
		return "***@" + dsn[i+1:]
	}
	return dsn
}

// openDB 打开连接并清空 public schema，保证每次从零开始。
func openDB(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("连接测试库失败：%v", err)
	}
	if pingErr := db.Ping(); pingErr != nil {
		db.Close()
		t.Fatalf("测试库不可达：%v", pingErr)
	}
	if _, execErr := db.Exec(`DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); execErr != nil {
		db.Close()
		t.Fatalf("重置 public schema 失败：%v", execErr)
	}
	// 新建的 schema 默认不给 PUBLIC 任何权限（PG 15 起 CREATE 本来就不给，
	// 这里是连 USAGE 都没有）。不补回来的话，后续任何非超级用户角色
	// 都会看到「关系不存在」，排查起来非常误导。
	if _, grantErr := db.Exec(`GRANT USAGE ON SCHEMA public TO PUBLIC`); grantErr != nil {
		db.Close()
		t.Fatalf("恢复 public schema 的 PUBLIC USAGE 失败：%v", grantErr)
	}
	return db
}

func countPublicTables(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	// 只数"我们自己的"表：
	//   ① PostGIS 自带的 spatial_ref_sys 属于扩展对象，down 到 0 也不会消失
	//      （扩展不是迁移建的，也不该由迁移删）
	//   ② schema_migrations 是 golang-migrate 自己的账本
	// 不排除这两张，"down 到底应为 0"这条断言永远不可能成立。
	err := db.QueryRow(`
		SELECT count(*)
		FROM information_schema.tables t
		WHERE t.table_schema = 'public'
		  AND t.table_type = 'BASE TABLE'
		  AND t.table_name <> 'schema_migrations'
		  AND NOT EXISTS (
		    SELECT 1
		    FROM pg_depend d
		    JOIN pg_extension e ON e.oid = d.refobjid
		    WHERE d.classid = 'pg_class'::regclass
		      AND d.deptype = 'e'
		      AND d.objid = (quote_ident(t.table_schema) || '.' || quote_ident(t.table_name))::regclass
		  )`).Scan(&n)
	if err != nil {
		t.Fatalf("统计表数量失败：%v", err)
	}
	return n
}

// TestMigrateUpDown 覆盖 up → 再 up（幂等）→ down → 再 up（可恢复）。
func TestMigrateUpDown(t *testing.T) {
	dsn := testDSN(t)
	dir := migrationsDir(t)
	db := openDB(t, dsn)
	t.Cleanup(func() { db.Close() })

	// ① 空库 up：版本必须等于代码要求，且表数量达到设计规模（判据①：建 80 表）
	version, changed, err := platform.MigrateUp(dir, dsn)
	if err != nil {
		t.Fatalf("migrate up 失败：%v", err)
	}
	if !changed {
		t.Fatal("空库执行 migrate up 应报告「有变更」")
	}
	if version != platform.RequiredSchemaVersion {
		t.Fatalf("up 后版本 %d，期望 %d（改了迁移文件却没同步 RequiredSchemaVersion？）",
			version, platform.RequiredSchemaVersion)
	}

	tables := countPublicTables(t, db)
	t.Logf("up 后 public schema 有 %d 张基础表", tables)
	// 设计 5.x 各包表数：15+9+18+16+7+11+4 = 80，外加 schema_migrations
	if tables < 80 {
		t.Fatalf("up 后只有 %d 张表，低于设计的 80 张", tables)
	}

	// 关键表必须存在（按里程碑覆盖一遍，防止"表数够了但少的是核心表"）。
	// 表名以 migrations/0001~0007 的实际建表语句为准，并与设计 5.x 一致：
	//   地表用 srf_、测量用 sur_、出表用 rpt_/drw_。
	required := []string{
		"sys_user", "sys_role", "sys_role_permission", "sys_mine", "sys_tenant", // M0/M7
		"prj_project", "prj_crs", "prj_vdatum", "prj_unit_factor", "prj_code_rule", // M1
		"geo_hole", "geo_sample", "geo_dataset", // M2
		"res_segment", "res_block", "res_section", // M3
		"srf_dtm", "srf_volume_result", "srf_volume_layer", // M4
		"sur_tunnel", "sur_tunnel_section", // M5
		"rpt_template", "drw_drawing", // M6
		"sys_task", "sys_file", // M0 任务中心与文件存储
	}
	for _, name := range required {
		var exists bool
		qErr := db.QueryRow(`SELECT EXISTS (
			SELECT 1 FROM information_schema.tables
			WHERE table_schema='public' AND table_name=$1)`, name).Scan(&exists)
		if qErr != nil {
			t.Fatalf("查询表 %s 是否存在失败：%v", name, qErr)
		}
		if !exists {
			t.Errorf("迁移后缺少关键表 %s", name)
		}
	}

	// ② 再 up 一次：必须幂等（判据①要求可重复执行不炸）
	version2, changed2, err := platform.MigrateUp(dir, dsn)
	if err != nil {
		t.Fatalf("重复 migrate up 失败：%v", err)
	}
	if changed2 {
		t.Error("重复 migrate up 不应再有变更")
	}
	if version2 != version {
		t.Errorf("重复 up 后版本漂移：%d → %d", version, version2)
	}

	// ③ down 到底：版本回 0，业务表全部消失且不留 dirty
	afterDown, err := platform.MigrateDown(dir, dsn, 0)
	if err != nil {
		t.Fatalf("migrate down 失败：%v", err)
	}
	if afterDown != 0 {
		t.Fatalf("down 到底后版本应为 0，实际 %d", afterDown)
	}
	leftTables := countPublicTables(t, db)
	if leftTables != 0 {
		t.Fatalf("down 到底后 public schema 仍有 %d 张表", leftTables)
	}

	// ④ 再 up：证明确实可回退也可重来（现场升级回滚后重跑的关键路径）
	version3, _, err := platform.MigrateUp(dir, dsn)
	if err != nil {
		t.Fatalf("回滚后重新 up 失败：%v", err)
	}
	if version3 != platform.RequiredSchemaVersion {
		t.Fatalf("重新 up 后版本 %d，期望 %d", version3, platform.RequiredSchemaVersion)
	}
}
