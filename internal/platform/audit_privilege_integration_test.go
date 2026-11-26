// M1 判据⑤：审计表在数据库层收回 UPDATE/DELETE 后，写入仍成功、篡改失败。
//
// 为什么必须连真库、造真角色来测：
//   - 超级用户绕过一切权限检查，用 postgres 连上去写什么都成功，
//     这条判据在超级用户下"永远通过"，等于没测；
//   - SET ROLE 到非超级用户后，会话的权限按该角色计算，
//     这才是应用账号在现场的真实处境。
//
// 运行方式（与迁移测试同一套门控）：
//
//	WEBMINE_TEST_DSN='postgres://user:pass@127.0.0.1:5432/webmine_test?sslmode=disable' \
//	  go test ./internal/platform/ -run TestIntegrationAuditAppendOnly -v
package platform_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/lib/pq"

	"github.com/daoyuntech/webmine/internal/platform"
)

// auditProbeRole 探针角色名。用完即删，不留在库里。
const auditProbeRole = "webmine_audit_probe"

// openExistingDB 连测试库但**不清库**：给"结构必须已就绪"的断言类测试用。
//
// 与 openDB 的区别只有一个——openDB 会 DROP SCHEMA 从零开始，
// 这里要的是"迁移到当前版本"的库，因为被测对象是迁移与种子数据本身。
func openExistingDB(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	ensureMigrated(t, dsn)
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("连接测试库失败：%v", err)
	}
	if pingErr := db.Ping(); pingErr != nil {
		db.Close()
		t.Fatalf("测试库不可达：%v", pingErr)
	}
	return db
}

// ensureMigrated 把测试库迁到代码要求的版本（幂等，不破坏既有数据）。
func ensureMigrated(t *testing.T, dsn string) {
	t.Helper()
	version, _, err := platform.MigrateUp(migrationsDir(t), dsn)
	if err != nil {
		t.Fatalf("测试库迁移失败：%v", err)
	}
	if version < platform.RequiredSchemaVersion {
		t.Fatalf("测试库版本 %d 低于代码要求 %d（迁移没跑完？）", version, platform.RequiredSchemaVersion)
	}
}

func mustExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatalf("执行失败：%s\n%v", query, err)
	}
}

// dropProbeRole 回收探针角色。
//
// 必须先 DROP OWNED BY：只要角色还被授过权限，DROP ROLE 就会因依赖而失败，
// 而失败的角色名会留在库里，导致下一次跑测试 CREATE ROLE 直接撞车。
func dropProbeRole(db *sql.DB) {
	_, _ = db.Exec(`DROP OWNED BY ` + auditProbeRole)
	_, _ = db.Exec(`DROP ROLE IF EXISTS ` + auditProbeRole)
}

// TestIntegrationAuditAppendOnly 覆盖判据⑤。
func TestIntegrationAuditAppendOnly(t *testing.T) {
	dsn := testDSN(t)
	db := openExistingDB(t, dsn)
	t.Cleanup(func() { db.Close() })

	dropProbeRole(db)
	if _, err := db.Exec(`CREATE ROLE ` + auditProbeRole + ` NOLOGIN`); err != nil {
		t.Fatalf("创建探针角色失败：%v", err)
	}
	t.Cleanup(func() { dropProbeRole(db) })

	// 现场做法：应用账号只拿 SELECT + INSERT；UPDATE/DELETE 在库层收回，
	// 应用代码再怎么写也删不掉历史审计。
	//
	// schema 的 USAGE 也要给：没有它，任何非超级用户连表都"看不见"，
	// 报出来是「关系不存在」而不是权限错误，排查时极易走错方向。
	mustExec(t, db, `GRANT USAGE ON SCHEMA public TO `+auditProbeRole)
	mustExec(t, db, `GRANT SELECT, INSERT ON sys_audit_log TO `+auditProbeRole)
	mustExec(t, db, `REVOKE UPDATE, DELETE ON sys_audit_log FROM `+auditProbeRole)

	// 自增序列的 USAGE 必须先给：不给的话 INSERT 会先在 nextval 上被拒，
	// 表现成"写入失败"，把真正要验的 INSERT 权限掩盖掉。
	var seq sql.NullString
	if err := db.QueryRow(`SELECT pg_get_serial_sequence('sys_audit_log', 'id')`).Scan(&seq); err != nil {
		t.Fatalf("取审计表自增序列失败：%v", err)
	}
	if seq.Valid && seq.String != "" {
		mustExec(t, db, `GRANT USAGE ON SEQUENCE `+seq.String+` TO `+auditProbeRole)
	}

	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("取独占连接失败：%v", err)
	}
	defer conn.Close()

	// SET ROLE 是会话级的，必须固定在同一条连接上做三件事
	if _, err := conn.ExecContext(ctx, `SET ROLE `+auditProbeRole); err != nil {
		t.Fatalf("切换探针角色失败：%v", err)
	}

	marker := fmt.Sprintf("audit-probe-%d", time.Now().UnixNano())
	_, err = conn.ExecContext(ctx, `INSERT INTO sys_audit_log
		(user_id, user_name, source, action, object_type, object_id)
		VALUES (0, 'probe', 'system', 'create', 'prj_project', $1)`, marker)
	if err != nil {
		t.Fatalf("收回 UPDATE/DELETE 后写入应当成功，实际失败：%v", err)
	}

	_, err = conn.ExecContext(ctx, `UPDATE sys_audit_log SET user_name = 'hacked' WHERE object_id = $1`, marker)
	assertPermissionDenied(t, "UPDATE", err)

	_, err = conn.ExecContext(ctx, `DELETE FROM sys_audit_log WHERE object_id = $1`, marker)
	assertPermissionDenied(t, "DELETE", err)

	if _, err := conn.ExecContext(ctx, `RESET ROLE`); err != nil {
		t.Fatalf("恢复超级用户角色失败：%v", err)
	}

	// 篡改被拒之后，行必须还在且内容未被改——这才叫"追加写、不可改"
	var (
		rows int
		name string
	)
	if err := conn.QueryRowContext(ctx,
		`SELECT count(*), coalesce(min(user_name), '') FROM sys_audit_log WHERE object_id = $1`,
		marker).Scan(&rows, &name); err != nil {
		t.Fatalf("回查审计行失败：%v", err)
	}
	if rows != 1 || name != "probe" {
		t.Fatalf("审计行被篡改：count=%d user_name=%q，期望 1 / \"probe\"", rows, name)
	}

	if _, err := conn.ExecContext(ctx, `DELETE FROM sys_audit_log WHERE object_id = $1`, marker); err != nil {
		t.Fatalf("清理探针审计行失败：%v", err)
	}
}

// assertPermissionDenied 断言操作被数据库以 insufficient_privilege(42501) 拒绝。
//
// 只看"报错了"不够：语法错误、连接断了都会让 err 非空，
// 那样的绿灯说明不了权限收住了。
func assertPermissionDenied(t *testing.T, op string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s 应当被拒绝（判据⑤：篡改必须失败），实际执行成功", op)
	}
	var pgErr *pq.Error
	if !errors.As(err, &pgErr) {
		t.Fatalf("%s 的报错不是 PostgreSQL 错误，无法断定是权限拒绝：%v", op, err)
	}
	if pgErr.Code != "42501" {
		t.Fatalf("%s 报错码 %s（%s），期望 42501 insufficient_privilege", op, pgErr.Code, pgErr.Message)
	}
}
