// M7-2 平台运维四件套集成测试（审计检索 / 通知 / 字典 / 系统参数）。
//
// 盯的四条规则：
//   - 审计可见性由权限码推导：管理员看全租户（含平台级），矿长只看自己矿；
//   - 参数乐观锁必须用调用方传的版本号，过期版本回 10005；
//   - db.schema_version 不可改（改它服务会带着旧库结构启动）；
//   - 通知只能标记自己的（否则"某某的方案已审批"能被别人提前消掉）。
//
// 运行：
//
//	WEBMINE_TEST_DSN='postgres://postgres:***@127.0.0.1:5432/webmine_test?sslmode=disable' \
//	  go test ./internal/platform/ -run TestIntegrationOps -v
package platform_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/platform"
	"github.com/daoyuntech/webmine/internal/platform/task"
)

type opsFixture struct {
	svc    platform.OpsService
	db     *sql.DB
	gdb    *gorm.DB
	mineA  int64
	mineB  int64
	userA  int64 // 只授 A
	userB  int64 // 只授 B
	suffix string
}

func newOpsFixture(t *testing.T, db *sql.DB, gdb *gorm.DB) *opsFixture {
	t.Helper()
	suf := suffix()

	if _, err := db.Exec(`
		INSERT INTO sys_tenant (id, code, name) OVERRIDING SYSTEM VALUE
		VALUES (1, 'T-OPS-TEST', 'M7-2 测试租户') ON CONFLICT (id) DO NOTHING`); err != nil {
		t.Fatalf("准备租户失败：%v", err)
	}
	// 同 admin fixture：OVERRIDING SYSTEM VALUE 不推进序列，不补这一步会让
	// 后跑的 project 测试拿 nextval=1 撞主键（23505），而那是全量回归才看得见的错。
	if _, err := db.Exec(`SELECT setval(pg_get_serial_sequence('sys_tenant', 'id'),
		GREATEST((SELECT COALESCE(MAX(id), 0) FROM sys_tenant), 1))`); err != nil {
		t.Fatalf("推进租户序列失败：%v", err)
	}

	newMine := func(tag string) int64 {
		var id int64
		if err := db.QueryRow(`
			INSERT INTO sys_mine (tenant_id, code, name, mineral_type, mining_mode)
			VALUES (1, $1, $2, 'Au', 'underground') RETURNING id`,
			"OPS"+tag+"-"+suf, "M72测试矿"+tag+suf).Scan(&id); err != nil {
			t.Fatalf("建矿山失败：%v", err)
		}
		return id
	}
	newUser := func(tag string) int64 {
		var id int64
		if err := db.QueryRow(`
			INSERT INTO sys_user (tenant_id, username, display_name, password_hash)
			VALUES (1, $1, $2, 'placeholder') RETURNING id`,
			"ops"+tag+"_"+suf, "运维测试"+tag).Scan(&id); err != nil {
			t.Fatalf("建用户失败：%v", err)
		}
		return id
	}

	f := &opsFixture{
		svc: platform.NewOpsService(platform.NewOpsRepo(gdb)),
		db:  db, gdb: gdb, suffix: suf,
	}
	f.mineA, f.mineB = newMine("A"), newMine("B")
	f.userA, f.userB = newUser("a"), newUser("b")

	// 只把 A 用户授到 A 矿（B 矿不授），用来验证"看不见别矿"。
	if _, err := db.Exec(`
		INSERT INTO sys_mine_member (tenant_id, mine_id, user_id, scope_type, scope_id)
		VALUES (1, $1, $2, 'mine', $1)`, f.mineA, f.userA); err != nil {
		t.Fatalf("授矿失败：%v", err)
	}

	t.Cleanup(func() {
		db.Exec(`DELETE FROM sys_notification WHERE mine_id IN ($1,$2)`, f.mineA, f.mineB)
		db.Exec(`DELETE FROM sys_audit_log WHERE mine_id IN ($1,$2)`, f.mineA, f.mineB)
		// 字典要按 code 清：全局项 mine_id 是 NULL，`mine_id IN (...)` 一条也删不掉，
		// 下一轮跑就会撞 uq_sys_dict_item（唯一索引带 COALESCE(mine_id,0)）。
		db.Exec(`DELETE FROM sys_dict_item WHERE mine_id IN ($1,$2) OR code LIKE 'OPS_TEST_%'`, f.mineA, f.mineB)
		db.Exec(`DELETE FROM sys_setting WHERE mine_id IN ($1,$2)`, f.mineA, f.mineB)
		db.Exec(`DELETE FROM sys_mine_member WHERE user_id IN ($1,$2)`, f.userA, f.userB)
		db.Exec(`DELETE FROM sys_user WHERE id IN ($1,$2)`, f.userA, f.userB)
		db.Exec(`DELETE FROM sys_mine WHERE id IN ($1,$2)`, f.mineA, f.mineB)
	})
	return f
}

func (f *opsFixture) addAudit(t *testing.T, mineID sql.NullInt64, action, objectType string) int64 {
	t.Helper()
	var id int64
	if err := f.db.QueryRow(`
		INSERT INTO sys_audit_log (mine_id, user_id, user_name, source, action, object_type, object_id)
		VALUES ($1, $2, 'ops-probe', 'web', $3, $4, '1') RETURNING id`,
		mineID, f.userA, action, objectType).Scan(&id); err != nil {
		t.Fatalf("写审计失败：%v", err)
	}
	return id
}

// admin 与 chief 两种调用者：判据是权限码，不是角色名。
func adminCaller(f *opsFixture) *platform.AuthUser {
	return &platform.AuthUser{
		UserID: f.userA, Username: "ops-admin",
		Permissions: []string{"platform:audit:read", "platform:user:update", "platform:setting:update"},
	}
}
func chiefCaller(f *opsFixture) *platform.AuthUser {
	return &platform.AuthUser{
		UserID: f.userA, Username: "ops-chief",
		Permissions: []string{"platform:audit:read"},
	}
}

// TestIntegrationOpsAuditScope 审计可见性：管理员全租户，矿长只看自己矿。
func TestIntegrationOpsAuditScope(t *testing.T) {
	db := openExistingDB(t, testDSN(t))
	t.Cleanup(func() { db.Close() })
	f := newOpsFixture(t, db, mustGorm(t))
	ctx := context.Background()

	f.addAudit(t, sql.NullInt64{Int64: f.mineA, Valid: true}, "user.create", "sys_user")
	f.addAudit(t, sql.NullInt64{Int64: f.mineB, Valid: true}, "user.create", "sys_user")
	// 平台级：mine_id 为空（改账号、改角色这类不属于任何矿山）
	f.addAudit(t, sql.NullInt64{}, "role.update", "sys_role")

	q := platform.AuditQuery{Operator: "ops-probe", Size: 50}

	// 管理员：三条都能看到（含平台级）。
	res, err := f.svc.ListAudit(ctx, adminCaller(f), q)
	if err != nil {
		t.Fatalf("管理员检索失败：%v", err)
	}
	if res.Scope != "all" {
		t.Fatalf("管理员 scope 应为 all，实际 %q", res.Scope)
	}
	if res.Total < 3 {
		// 失败时把"看到了哪几条"打出来，否则只知道数字不对、不知道少的是哪一类。
		got := make([]string, 0, len(res.Items))
		for _, it := range res.Items {
			if it.MineID == nil {
				got = append(got, "null:"+it.Action)
			} else {
				got = append(got, fmt.Sprintf("%d:%s", *it.MineID, it.Action))
			}
		}
		t.Fatalf("管理员应看到 3 条（A/B/平台级），实际 %d；mineA=%d mineB=%d items=%v",
			res.Total, f.mineA, f.mineB, got)
	}
	var sawNull, sawB bool
	for _, it := range res.Items {
		if it.MineID == nil {
			sawNull = true
		}
		if it.MineID != nil && *it.MineID == f.mineB {
			sawB = true
		}
	}
	if !sawNull {
		t.Fatal("管理员必须能看到平台级记录（mine_id IS NULL）——这是审计最重要的部分")
	}
	if !sawB {
		t.Fatal("管理员应看到 B 矿的记录")
	}

	// 矿长：只看得到 A 的，看不到 B 与平台级。
	res, err = f.svc.ListAudit(ctx, chiefCaller(f), q)
	if err != nil {
		t.Fatalf("矿长检索失败：%v", err)
	}
	if res.Scope != "mines" {
		t.Fatalf("矿长 scope 应为 mines，实际 %q", res.Scope)
	}
	for _, it := range res.Items {
		if it.MineID == nil {
			t.Fatal("矿长不该看到平台级记录")
		}
		if *it.MineID == f.mineB {
			t.Fatal("矿长不该看到未授权矿山的记录")
		}
	}

	// 矿长指定未授权的矿 → 403，而不是静默返回全部。
	_, err = f.svc.ListAudit(ctx, chiefCaller(f), platform.AuditQuery{MineID: f.mineB})
	if codeOf(t, err) != errs.CodeForbidden {
		t.Fatalf("指定未授权矿山应 20010/403，实际 %v", err)
	}

	// 时间窗超限 → 10001 且点明上限。
	_, err = f.svc.ListAudit(ctx, adminCaller(f), platform.AuditQuery{
		From: time.Now().AddDate(-2, 0, 0), To: time.Now(),
	})
	if codeOf(t, err) != errs.CodeBadParam {
		t.Fatalf("超长窗口应 10001，实际 %v", err)
	}

	// 空集合必须是 []，不是 null（前端 .map 会炸）。
	if res.Items == nil || res.ObjectTypes == nil || res.Actions == nil {
		t.Fatal("items/objectTypes/actions 必须是空切片而不是 nil")
	}
}

// TestIntegrationOpsSettingLock 参数：只读键被拦、乐观锁按调用方版本号判定。
func TestIntegrationOpsSettingLock(t *testing.T) {
	db := openExistingDB(t, testDSN(t))
	t.Cleanup(func() { db.Close() })
	f := newOpsFixture(t, db, mustGorm(t))
	ctx := context.Background()

	caller := adminCaller(f)

	// 全局参数里一定有 geo.maxImportRows（0009 种子）。
	list, err := f.svc.Settings(ctx, 0)
	if err != nil {
		t.Fatalf("读参数失败：%v", err)
	}
	var target *platform.SettingView
	for gi := range list.Groups {
		for i := range list.Groups[gi].Items {
			if list.Groups[gi].Items[i].Key == "geo.maxImportRows" {
				target = &list.Groups[gi].Items[i]
			}
		}
	}
	if target == nil {
		t.Fatal("种子参数 geo.maxImportRows 不存在，0009 种子可能没跑")
	}
	if !target.Editable {
		t.Fatal("geo.maxImportRows 应可编辑")
	}

	// db.schema_version 要展示库里真实的迁移版本，而不是 0009 种下的死副本（9）。
	// 参数页是运维判断"这套库配不配得上这个二进制"的入口，显示一个永远不动的数字，
	// 会让刚从 9 升到 28 的人以为升级没生效。
	var schemaView *platform.SettingView
	for gi := range list.Groups {
		for i := range list.Groups[gi].Items {
			if list.Groups[gi].Items[i].Key == "db.schema_version" {
				schemaView = &list.Groups[gi].Items[i]
			}
		}
	}
	if schemaView == nil {
		t.Fatal("参数里缺 db.schema_version")
	}
	gotVer, convErr := strconv.Atoi(strings.Trim(string(schemaView.Value), `"`))
	if convErr != nil {
		t.Fatalf("db.schema_version 应是数字，实际 %s", string(schemaView.Value))
	}
	if gotVer < int(platform.RequiredSchemaVersion) {
		t.Fatalf("db.schema_version 应 ≥ 代码要求 %d，实际 %d（是不是又读了种子值？）",
			platform.RequiredSchemaVersion, gotVer)
	}
	if schemaView.Editable {
		t.Fatal("db.schema_version 必须只读")
	}

	// 用当前版本号改 → 成功且版本 +1。
	v1 := target.Version
	upd, err := f.svc.UpdateSetting(ctx, caller, platform.SettingUpdateInput{
		Key: "geo.maxImportRows", Value: json.RawMessage(`60000`), Version: v1,
	})
	if err != nil {
		t.Fatalf("首次修改失败：%v", err)
	}
	if upd.Version != v1+1 {
		t.Fatalf("版本号应 +1（%d → %d），实际 %d", v1, v1+1, upd.Version)
	}

	// 再用过期版本号改 → 10005/409。
	_, err = f.svc.UpdateSetting(ctx, caller, platform.SettingUpdateInput{
		Key: "geo.maxImportRows", Value: json.RawMessage(`70000`), Version: v1,
	})
	if codeOf(t, err) != errs.CodeStateConflict {
		t.Fatalf("过期版本应 10005，实际 %v", err)
	}

	// 漏传版本号 → 10001 且文案点到"版本号"（不是含糊的"参数非法"）。
	_, err = f.svc.UpdateSetting(ctx, caller, platform.SettingUpdateInput{
		Key: "geo.maxImportRows", Value: json.RawMessage(`80000`),
	})
	if codeOf(t, err) != errs.CodeBadParam {
		t.Fatalf("漏传版本应 10001，实际 %v", err)
	}

	// 数值参数填字符串 → 拒绝（否则系统静默回落默认值）。
	_, err = f.svc.UpdateSetting(ctx, caller, platform.SettingUpdateInput{
		Key: "geo.maxImportRows", Value: json.RawMessage(`"90000"`), Version: upd.Version,
	})
	if codeOf(t, err) != errs.CodeBadParam {
		t.Fatalf("数值参数填字符串应 10001，实际 %v", err)
	}

	// db.schema_version 恒只读。
	_, err = f.svc.UpdateSetting(ctx, caller, platform.SettingUpdateInput{
		Key: "db.schema_version", Value: json.RawMessage(`99`), Version: 1,
	})
	if codeOf(t, err) != errs.CodeBadParam {
		t.Fatalf("改 db.schema_version 应 10001，实际 %v", err)
	}

	// 不存在的键 → 10001，不是 10999。
	_, err = f.svc.UpdateSetting(ctx, caller, platform.SettingUpdateInput{
		Key: "geo.notExists", Value: json.RawMessage(`1`), Version: 1,
	})
	if codeOf(t, err) != errs.CodeBadParam {
		t.Fatalf("不存在的参数应 10001，实际 %v", err)
	}

	// 改完要留痕：审计里应有一条 setting.update（带 before/after）。
	var n int64
	if err := db.QueryRow(
		`SELECT count(*) FROM sys_audit_log WHERE action = 'setting.update' AND object_id = 'geo.maxImportRows' AND user_id = $1`,
		caller.UserID).Scan(&n); err != nil {
		t.Fatalf("查审计失败：%v", err)
	}
	if n < 1 {
		t.Fatal("改参数必须留痕")
	}

	// 恢复现场，避免污染后续测试运行（同一条参数被越改越大）。
	_, _ = f.svc.UpdateSetting(ctx, caller, platform.SettingUpdateInput{
		Key: "geo.maxImportRows", Value: json.RawMessage(`50000`), Version: upd.Version + 1,
	})
}

// TestIntegrationOpsDictOverlay 字典：矿山级覆盖全局，且只返回覆盖后的那一条。
func TestIntegrationOpsDictOverlay(t *testing.T) {
	db := openExistingDB(t, testDSN(t))
	t.Cleanup(func() { db.Close() })
	f := newOpsFixture(t, db, mustGorm(t))
	ctx := context.Background()

	if _, err := db.Exec(`
		INSERT INTO sys_dict_item (mine_id, dict_type, code, name, sort_no)
		VALUES (NULL, 'lithology', 'OPS_TEST_ROCK', '全局岩性', 900),
		       ($1,   'lithology', 'OPS_TEST_ROCK', '本矿岩性', 900)`, f.mineA); err != nil {
		t.Fatalf("准备字典失败：%v", err)
	}

	// 矿 A 视角：拿到矿山级那条。
	items, err := f.svc.DictItems(ctx, f.mineA, "lithology")
	if err != nil {
		t.Fatalf("读字典失败：%v", err)
	}
	var hit *platform.DictItemView
	for i := range items {
		if items[i].Code == "OPS_TEST_ROCK" {
			hit = &items[i]
		}
	}
	if hit == nil {
		t.Fatal("应能读到 OPS_TEST_ROCK")
	}
	if hit.Name != "本矿岩性" || hit.Scope != "mine" {
		t.Fatalf("应取矿山级覆盖（本矿岩性/mine），实际 %s/%s", hit.Name, hit.Scope)
	}

	// 全局视角（mineId=0）：只有全局那条。
	items, err = f.svc.DictItems(ctx, 0, "lithology")
	if err != nil {
		t.Fatalf("读全局字典失败：%v", err)
	}
	for _, it := range items {
		if it.Code == "OPS_TEST_ROCK" && (it.Name != "全局岩性" || it.Scope != "global") {
			t.Fatalf("全局视角应取全局值，实际 %s/%s", it.Name, it.Scope)
		}
	}

	// 类型清单带中文名，未知类型回落 type 本身。
	types, err := f.svc.DictTypes(ctx, 0)
	if err != nil {
		t.Fatalf("读类型清单失败：%v", err)
	}
	var lith bool
	for _, tp := range types {
		switch tp.Type {
		case "lithology":
			lith = tp.Name == "岩性"
		}
		if tp.Name == "" {
			t.Fatalf("类型 %s 的显示名不能为空", tp.Type)
		}
	}
	if !lith {
		t.Fatal("lithology 的显示名应为「岩性」")
	}
}

// TestIntegrationOpsNotification 通知：只能读/标记自己的，未读数不受筛选影响。
func TestIntegrationOpsNotification(t *testing.T) {
	db := openExistingDB(t, testDSN(t))
	t.Cleanup(func() { db.Close() })
	f := newOpsFixture(t, db, mustGorm(t))
	ctx := context.Background()

	newNotify := func(userID, mineID int64, title string) int64 {
		var id int64
		if err := db.QueryRow(`
			INSERT INTO sys_notification (mine_id, user_id, category, title, body, link_route, biz_type, biz_id)
			VALUES ($1, $2, 'task', $3, '正文', '/tasks', 'task', 1) RETURNING id`,
			mineID, userID, title).Scan(&id); err != nil {
			t.Fatalf("写通知失败：%v", err)
		}
		return id
	}

	n1 := newNotify(f.userA, f.mineA, "任务甲已完成")
	newNotify(f.userA, f.mineB, "任务乙已完成") // 跨矿：通知不按矿过滤
	nOther := newNotify(f.userB, f.mineB, "别人的通知")

	callerA := &platform.AuthUser{UserID: f.userA, Username: "ops-a", Permissions: []string{"platform:notice:read"}}
	callerB := &platform.AuthUser{UserID: f.userB, Username: "ops-b", Permissions: []string{"platform:notice:read"}}

	res, err := f.svc.ListNotifications(ctx, callerA, platform.NotifyQuery{Size: 50})
	if err != nil {
		t.Fatalf("读通知失败：%v", err)
	}
	if res.Total != 2 {
		t.Fatalf("A 应有 2 条通知（跨矿都要看到），实际 %d", res.Total)
	}
	if res.UnreadCount != 2 {
		t.Fatalf("未读应为 2，实际 %d", res.UnreadCount)
	}
	if res.Items[0].MineName == "" {
		t.Fatal("通知应带矿山名，否则抽屉里两条一样的标题分不清是哪的")
	}

	// 只看已读：未读数仍是全量 2（不受筛选影响）。
	res, err = f.svc.ListNotifications(ctx, callerA, platform.NotifyQuery{UnreadOnly: true, Size: 50})
	if err != nil {
		t.Fatalf("按未读筛选失败：%v", err)
	}
	if len(res.Items) != 2 || res.UnreadCount != 2 {
		t.Fatalf("未读筛选：items=%d unread=%d", len(res.Items), res.UnreadCount)
	}

	// 标记别人的通知 → 拒。
	if err := f.svc.MarkNotificationRead(ctx, callerA, nOther); codeOf(t, err) != errs.CodeBadParam {
		t.Fatalf("标记他人通知应 10001，实际 %v", err)
	}
	// 标记自己的 → 成功，且幂等（第二次不报错）。
	if err := f.svc.MarkNotificationRead(ctx, callerA, n1); err != nil {
		t.Fatalf("标记自己通知失败：%v", err)
	}
	if err := f.svc.MarkNotificationRead(ctx, callerA, n1); err != nil {
		t.Fatalf("重复标记应幂等，实际 %v", err)
	}

	res, _ = f.svc.ListNotifications(ctx, callerA, platform.NotifyQuery{Size: 50})
	if res.UnreadCount != 1 {
		t.Fatalf("标记一条后未读应为 1，实际 %d", res.UnreadCount)
	}

	// 全部已读：只影响自己。
	n, err := f.svc.MarkAllNotificationsRead(ctx, callerA)
	if err != nil || n != 1 {
		t.Fatalf("全部已读应更新 1 条，实际 n=%d err=%v", n, err)
	}
	resB, _ := f.svc.ListNotifications(ctx, callerB, platform.NotifyQuery{Size: 50})
	if resB.UnreadCount != 1 {
		t.Fatalf("A 的全部已读不应影响 B，B 未读实际 %d", resB.UnreadCount)
	}
}

// TestIntegrationOpsNotifyTerminal 任务终结写通知：标题/正文截断不越界。
func TestIntegrationOpsNotifyTerminal(t *testing.T) {
	db := openExistingDB(t, testDSN(t))
	t.Cleanup(func() { db.Close() })
	f := newOpsFixture(t, db, mustGorm(t))

	repo := task.NewRepo(f.gdb)
	longTitle := strings.Repeat("长", 200)
	tk := &task.Task{
		ID: 999999, MineID: f.mineA, UserID: f.userA,
		Title: longTitle, Type: "test.notify",
	}

	if err := repo.NotifyTerminal(context.Background(), tk, false, longTitle); err != nil {
		t.Fatalf("写终结通知失败（title/body 超长被 PG 拒？）：%v", err)
	}

	var title, body string
	if err := db.QueryRow(`
		SELECT title, body FROM sys_notification
		WHERE user_id = $1 AND mine_id = $2 ORDER BY id DESC LIMIT 1`,
		f.userA, f.mineA).Scan(&title, &body); err != nil {
		t.Fatalf("读回通知失败：%v", err)
	}
	if n := len([]rune(title)); n > 128 {
		t.Fatalf("标题超 128 字符：%d", n)
	}
	if n := len([]rune(body)); n > 500 {
		t.Fatalf("正文超 500 字符：%d", n)
	}
	if !strings.Contains(title, "执行失败") {
		t.Fatalf("失败任务的标题要点明失败，实际：%s", title)
	}
	if !strings.Contains(body, "仍未成功") {
		t.Fatalf("失败任务的正文要点明原因，实际：%s", body)
	}
}
