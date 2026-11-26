// M7-1 用户/角色/矿山授权集成测试（PG-16 的 11 条接口）。
//
// 这组测试盯的是"规则"，不是"能不能跑通"：
//   - 停用自己 / 撤自己的矿 → 必须拒（否则只能改库救回来）；
//   - 摘掉最后一条 platform:role:update → 必须拒；
//   - 用户名重复 → 10006 而不是 10999（前端要显示"换个名字"）。
//
// 运行：
//
//	WEBMINE_TEST_DSN='postgres://postgres:***@127.0.0.1:5432/webmine_test?sslmode=disable' \
//	  go test ./internal/platform/ -run TestIntegrationAdmin -v
package platform_test

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/platform"
	"gorm.io/gorm"
)

// adminFixture 测试用的最小数据集：一个矿山 + 一个用户。
type adminFixture struct {
	svc    platform.AdminService
	mineID int64
	userID int64
	// roleIDs 按 code 索引（R-ADM / R-GEO / R-SUR ...）。
	roleIDs map[string]int64
}

// suffix 让每次运行的数据互不冲突（测试库是共享的，跑第二次不能撞唯一索引）。
func suffix() string {
	return fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000_000)
}

func newAdminFixture(t *testing.T, db *sql.DB) *adminFixture {
	t.Helper()
	suf := suffix()

	// 测试库每次从零迁移，没有正式库的 tenant 1；但服务固定用 defaultTenant=1
	// （与登录同源）。这里补一条 id=1 的租户，让测试跑在与生产相同的租户上下文里——
	// 改成"service 传别的 tenant"就测不出"登录租户与用户管理租户不一致"这类问题了。
	// 用 OVERRIDING SYSTEM VALUE 显式指定 IDENTITY 列，ON CONFLICT 保证可重复运行。
	if _, err := db.Exec(`
		INSERT INTO sys_tenant (id, code, name) OVERRIDING SYSTEM VALUE
		VALUES (1, 'T-ADM-TEST', 'M7 测试租户') ON CONFLICT (id) DO NOTHING`); err != nil {
		t.Fatalf("准备测试租户失败：%v", err)
	}
	// 必须把 IDENTITY 序列推到 max(id)+1：OVERRIDING SYSTEM VALUE 插入**不会**推进序列，
	// 于是别的测试包（project）插新租户时 nextval 又给出 1，直接撞主键 23505。
	// 这个坑只在"platform 先跑、project 后跑"的顺序下暴露，单跑任一包都看不出来。
	if _, err := db.Exec(`SELECT setval(pg_get_serial_sequence('sys_tenant', 'id'),
		GREATEST((SELECT COALESCE(MAX(id), 0) FROM sys_tenant), 1))`); err != nil {
		t.Fatalf("推进租户序列失败：%v", err)
	}

	var mineID int64
	err := db.QueryRow(`
		INSERT INTO sys_mine (tenant_id, code, name, mineral_type, mining_mode)
		VALUES (1, $1, $2, 'Au', 'underground') RETURNING id`,
		"ADM-"+suf, "M7测试矿"+suf).Scan(&mineID)
	if err != nil {
		t.Fatalf("建测试矿山失败：%v", err)
	}

	var userID int64
	err = db.QueryRow(`
		INSERT INTO sys_user (tenant_id, username, display_name, password_hash)
		VALUES (1, $1, $2, 'placeholder') RETURNING id`,
		"adm_"+suf, "测试管理员"+suf).Scan(&userID)
	if err != nil {
		t.Fatalf("建测试用户失败：%v", err)
	}

	roles := map[string]int64{}
	rows, err := db.Query(`SELECT code, id FROM sys_role WHERE deleted_at IS NULL`)
	if err != nil {
		t.Fatalf("读角色失败：%v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var code string
		var id int64
		if err := rows.Scan(&code, &id); err != nil {
			t.Fatalf("扫角色失败：%v", err)
		}
		roles[code] = id
	}

	t.Cleanup(func() {
		// 顺序不能反：先删引用，再删主体（sys_mine 到 sys_user 都是 RESTRICT/CASCADE 混合）
		db.Exec(`DELETE FROM sys_user_role WHERE user_id = $1`, userID)
		db.Exec(`DELETE FROM sys_mine_member WHERE user_id = $1 OR mine_id = $2`, userID, mineID)
		db.Exec(`DELETE FROM sys_user WHERE id = $1`, userID)
		db.Exec(`DELETE FROM sys_mine WHERE id = $1`, mineID)
	})

	gdb := mustGorm(t)
	return &adminFixture{
		svc:     platform.NewAdminService(platform.NewAdminRepo(gdb), 0),
		mineID:  mineID,
		userID:  userID,
		roleIDs: roles,
	}
}

func codeOf(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	if e, ok := err.(*errs.Error); ok {
		return e.Code
	}
	t.Fatalf("错误不是 *errs.Error，无法判定业务码：%T %v", err, err)
	return 0
}

// mustGorm 给 service 用的 GORM 连接（repo 全是原生 SQL，这里只借它的连接池）。
func mustGorm(t *testing.T) *gorm.DB {
	t.Helper()
	gdb, err := platform.OpenDB(platform.DBConfig{DSN: testDSN(t)})
	if err != nil {
		t.Fatalf("打开 GORM 连接失败：%v", err)
	}
	t.Cleanup(func() {
		if sqlDB, e := gdb.DB(); e == nil {
			sqlDB.Close()
		}
	})
	return gdb
}

// TestIntegrationAdminUserListAndCreate 用户列表 + 新建 + 重复名。
func TestIntegrationAdminUserListAndCreate(t *testing.T) {
	db := openExistingDB(t, testDSN(t))
	t.Cleanup(func() { db.Close() })
	f := newAdminFixture(t, db)
	ctx := context.Background()

	// 列表能查到这个用户，且 roles/mines 是空切片而不是 null（PG-42）
	res, err := f.svc.ListUsers(ctx, platform.UserQuery{Keyword: "adm_"})
	if err != nil {
		t.Fatalf("列表失败：%v", err)
	}
	if res.Total < 1 || len(res.Items) == 0 {
		t.Fatalf("按关键字应查到刚建的用户，实际 total=%d items=%d", res.Total, len(res.Items))
	}
	if res.Items[0].Roles == nil || res.Items[0].Mines == nil {
		t.Fatalf("roles/mines 必须是空切片而不是 nil：%+v", res.Items[0])
	}

	suf := suffix()
	created, err := f.svc.CreateUser(ctx, f.userID, platform.UserCreateInput{
		Username:    "new_" + suf,
		DisplayName: "新同事",
		Password:    "Init@123456",
		RoleIDs:     []int64{f.roleIDs["R-GEO"]},
		MineIDs:     []int64{f.mineID},
	})
	if err != nil {
		t.Fatalf("建用户失败：%v", err)
	}
	t.Cleanup(func() {
		db.Exec(`DELETE FROM sys_user_role WHERE user_id = $1`, created.ID)
		db.Exec(`DELETE FROM sys_mine_member WHERE user_id = $1`, created.ID)
		db.Exec(`DELETE FROM sys_user WHERE id = $1`, created.ID)
	})
	// 新建账号必须要求首次改密：管理员代设的初始密码只有管理员知道，
	// 不改密等于这个密码永久有效，审计里也分不清是谁在操作。
	if !created.MustChangePassword {
		t.Fatal("新建用户 mustChangePassword 应为 true")
	}
	if len(created.Roles) != 1 || created.Roles[0].Code != "R-GEO" {
		t.Fatalf("角色未落库：%+v", created.Roles)
	}
	// 建账号时带的矿山授权要生效——否则"建好了却进不去"，用户只会认为系统坏了
	if len(created.Mines) != 1 || created.Mines[0].ID != f.mineID {
		t.Fatalf("矿山授权未落库：%+v", created.Mines)
	}

	// 重名 → 10006（不是 10999）
	_, err = f.svc.CreateUser(ctx, f.userID, platform.UserCreateInput{
		Username: "new_" + suf, DisplayName: "撞名的", Password: "Init@123456",
	})
	if got := codeOf(t, err); got != errs.CodeUserDup {
		t.Fatalf("重名应回 %d，实际 %d（%v）", errs.CodeUserDup, got, err)
	}

	// 密码不足 10 位 → 10001
	_, err = f.svc.CreateUser(ctx, f.userID, platform.UserCreateInput{
		Username: "pw_" + suf, DisplayName: "短密码", Password: "12345678",
	})
	if got := codeOf(t, err); got != errs.CodeBadParam {
		t.Fatalf("短密码应回 %d，实际 %d（%v）", errs.CodeBadParam, got, err)
	}
}

// TestIntegrationAdminUpdateUserGuards 自锁保护 + 乐观锁 + 重置密码踢会话。
func TestIntegrationAdminUpdateUserGuards(t *testing.T) {
	db := openExistingDB(t, testDSN(t))
	t.Cleanup(func() { db.Close() })
	f := newAdminFixture(t, db)
	ctx := context.Background()

	before, err := f.svc.GetUser(ctx, f.userID)
	if err != nil {
		t.Fatalf("读用户失败：%v", err)
	}

	// ① 停用自己 → 10007
	inactive := false
	_, err = f.svc.UpdateUser(ctx, f.userID, platform.UserUpdateInput{
		ID: f.userID, IsActive: &inactive, Version: before.Version,
	})
	if got := codeOf(t, err); got != errs.CodeLastAdmin {
		t.Fatalf("停用自己应回 %d，实际 %d（%v）", errs.CodeLastAdmin, got, err)
	}

	// ② 过期版本 → 10005
	name := "改名了"
	updated, err := f.svc.UpdateUser(ctx, f.userID, platform.UserUpdateInput{
		ID: f.userID, DisplayName: &name, Version: before.Version,
	})
	if err != nil {
		t.Fatalf("改名失败：%v", err)
	}
	if updated.Version != before.Version+1 {
		t.Fatalf("版本应 +1：前 %d 后 %d", before.Version, updated.Version)
	}
	_, err = f.svc.UpdateUser(ctx, f.userID, platform.UserUpdateInput{
		ID: f.userID, DisplayName: &name, Version: before.Version,
	})
	if got := codeOf(t, err); got != errs.CodeStateConflict {
		t.Fatalf("过期版本应回 %d，实际 %d（%v）", errs.CodeStateConflict, got, err)
	}

	// ③ 重置密码：token_version 必须 +1（否则旧会话照样能用）
	var tvBefore int64
	db.QueryRow(`SELECT token_version FROM sys_user WHERE id = $1`, f.userID).Scan(&tvBefore)
	reset, err := f.svc.UpdateUser(ctx, f.userID, platform.UserUpdateInput{
		ID: f.userID, NewPassword: "Reset@123456", Version: updated.Version,
	})
	if err != nil {
		t.Fatalf("重置密码失败：%v", err)
	}
	var tvAfter int64
	db.QueryRow(`SELECT token_version FROM sys_user WHERE id = $1`, f.userID).Scan(&tvAfter)
	if tvAfter != tvBefore+1 {
		t.Fatalf("重置密码后 token_version 应 +1：前 %d 后 %d", tvBefore, tvAfter)
	}
	if !reset.MustChangePassword {
		t.Fatal("重置密码后 mustChangePassword 应为 true")
	}
}

// TestIntegrationAdminRolePermGuard 摘掉最后一条管理权限必须被拒。
//
// 这条是整个 M7-1 最要紧的一条：放过去之后，界面上再也没有入口把权限加回来，
// 只能改库。测试结束后把 R-ADM 的权限按原样写回。
func TestIntegrationAdminRolePermGuard(t *testing.T) {
	db := openExistingDB(t, testDSN(t))
	t.Cleanup(func() { db.Close() })
	f := newAdminFixture(t, db)
	ctx := context.Background()

	admID, ok := f.roleIDs["R-ADM"]
	if !ok {
		t.Skip("测试库缺 R-ADM 角色，跳过")
	}
	roles, err := f.svc.ListRoles(ctx)
	if err != nil {
		t.Fatalf("读角色失败：%v", err)
	}
	var original []string
	for _, r := range roles.Items {
		if r.ID == admID {
			original = r.Permissions
		}
	}
	if len(original) == 0 {
		t.Fatalf("R-ADM 没有任何权限，测试库种子不完整")
	}
	t.Cleanup(func() {
		// 直接写库恢复，不走 service：service 会走守卫，恢复本身可能被挡
		db.Exec(`DELETE FROM sys_role_permission WHERE role_id = $1`, admID)
		for _, c := range original {
			db.Exec(`INSERT INTO sys_role_permission (role_id, perm_code) VALUES ($1, $2)
			         ON CONFLICT DO NOTHING`, admID, c)
		}
	})

	// 只留 read：platform:role:update 与 platform:user:update 都会消失
	var readOnly []string
	for _, c := range original {
		if len(c) > 4 && c[len(c)-4:] == "read" {
			readOnly = append(readOnly, c)
		}
	}
	_, err = f.svc.SetRolePermissions(ctx, f.userID, admID, readOnly)
	if got := codeOf(t, err); got != errs.CodeLastAdmin {
		t.Fatalf("摘掉最后一条管理权限应回 %d，实际 %d（%v）", errs.CodeLastAdmin, got, err)
	}
	// 被拒之后权限必须原样还在（事务回滚）
	var n int64
	db.QueryRow(`SELECT count(1) FROM sys_role_permission WHERE role_id = $1`, admID).Scan(&n)
	if int(n) != len(original) {
		t.Fatalf("被拒后权限被改动了：期望 %d 条，实际 %d 条", len(original), n)
	}

	// 未知权限码 → 10001（打错一个字不能静默保存）
	_, err = f.svc.SetRolePermissions(ctx, f.userID, admID, []string{"platform:role:reed"})
	if got := codeOf(t, err); got != errs.CodeBadParam {
		t.Fatalf("未知权限码应回 %d，实际 %d（%v）", errs.CodeBadParam, got, err)
	}
}

// TestIntegrationAdminMembers 矿山授权：加、列、重复、撤自己、撤别人。
func TestIntegrationAdminMembers(t *testing.T) {
	db := openExistingDB(t, testDSN(t))
	t.Cleanup(func() { db.Close() })
	f := newAdminFixture(t, db)
	ctx := context.Background()

	if _, err := f.svc.AddMember(ctx, f.userID, f.mineID, platform.MemberAddInput{UserID: f.userID}); err != nil {
		t.Fatalf("授权失败：%v", err)
	}
	// 重复授权 → 10005（幂等提示，不是 10999）
	_, err := f.svc.AddMember(ctx, f.userID, f.mineID, platform.MemberAddInput{UserID: f.userID})
	if got := codeOf(t, err); got != errs.CodeStateConflict {
		t.Fatalf("重复授权应回 %d，实际 %d（%v）", errs.CodeStateConflict, got, err)
	}

	list, err := f.svc.ListMembers(ctx, f.mineID)
	if err != nil {
		t.Fatalf("读授权失败：%v", err)
	}
	if len(list) != 1 || list[0].UserID != f.userID {
		t.Fatalf("授权列表不对：%+v", list)
	}
	if list[0].ScopeType != "mine" || list[0].ScopeID != f.mineID {
		t.Fatalf("整矿授权的 scope 应为 mine/%d：%+v", f.mineID, list[0])
	}

	// 撤自己 → 10007
	if got := codeOf(t, f.svc.RemoveMember(ctx, f.userID, f.mineID, f.userID)); got != errs.CodeLastAdmin {
		t.Fatalf("撤自己的矿授权应回 %d，实际 %d", errs.CodeLastAdmin, got)
	}

	// 换个操作人撤 → 成功
	if err := f.svc.RemoveMember(ctx, 0, f.mineID, f.userID); err != nil {
		t.Fatalf("撤销授权失败：%v", err)
	}
	list, _ = f.svc.ListMembers(ctx, f.mineID)
	if len(list) != 0 {
		t.Fatalf("撤销后列表应为空：%+v", list)
	}
}

// TestIntegrationAdminMineSummary 矿山列表带三个摘要名（切换器要显示"CGCS2000 3度带"）。
func TestIntegrationAdminMineSummary(t *testing.T) {
	db := openExistingDB(t, testDSN(t))
	t.Cleanup(func() { db.Close() })
	f := newAdminFixture(t, db)
	ctx := context.Background()

	all, err := f.svc.AllMines(ctx)
	if err != nil {
		t.Fatalf("矿山列表失败：%v", err)
	}
	if len(all) == 0 {
		t.Fatal("至少应有一个矿山")
	}
	found := false
	for _, m := range all {
		if m.ID == f.mineID {
			found = true
		}
	}
	if !found {
		t.Fatalf("新建的矿山没出现在列表里")
	}

	// 未授权时 MyMines 为空；授权后出现
	mine, err := f.svc.MyMines(ctx, f.userID)
	if err != nil {
		t.Fatalf("MyMines 失败：%v", err)
	}
	if len(mine) != 0 {
		t.Fatalf("未授权时不应有可访问矿山：%+v", mine)
	}
	if _, err := f.svc.AddMember(ctx, 0, f.mineID, platform.MemberAddInput{UserID: f.userID}); err != nil {
		t.Fatalf("授权失败：%v", err)
	}
	mine, _ = f.svc.MyMines(ctx, f.userID)
	if len(mine) != 1 || mine[0].ID != f.mineID {
		t.Fatalf("授权后可访问矿山不对：%+v", mine)
	}
}

// TestIntegrationNewUserTokenUsableImmediately 新建账号当场登录，token 必须立即可用。
//
// 这条锁的是 2026-11-26 冒烟抓到的真 bug：JWT 的 iat 是**整秒**，
// password_changed_at 是 now() 的**微秒**值，直接 Before 比较会把"同一秒内签发"
// 的 token 判成"早于改密"→ 第一个请求就 20003。表现是：
//   - 管理员建完账号说"可以登录了"，用户一登进去所有接口都 401；
//   - 改完密码立刻重登也一样。
//
// 判据已改成"按秒对齐后再比"（auth.go 的两处 Verify）。
func TestIntegrationNewUserTokenUsableImmediately(t *testing.T) {
	db := openExistingDB(t, testDSN(t))
	t.Cleanup(func() { db.Close() })
	f := newAdminFixture(t, db)
	ctx := context.Background()

	auth := platform.NewAuthService(platform.Deps{
		Secret: strings.Repeat("t", 32),
		Repo:   platform.NewAuthRepo(mustGorm(t)),
	})

	uname := "tok_" + suffix()
	created, err := f.svc.CreateUser(ctx, f.userID, platform.UserCreateInput{
		Username: uname, DisplayName: "秒内登录", Password: "Init@123456",
	})
	if err != nil {
		t.Fatalf("建用户失败：%v", err)
	}
	t.Cleanup(func() {
		db.Exec(`DELETE FROM sys_user_role WHERE user_id = $1`, created.ID)
		db.Exec(`DELETE FROM sys_mine_member WHERE user_id = $1`, created.ID)
		db.Exec(`DELETE FROM sys_user WHERE id = $1`, created.ID)
	})

	res, err := auth.Login(ctx, uname, "Init@123456")
	if err != nil {
		t.Fatalf("新账号登录失败：%v", err)
	}
	if _, err := auth.Verify(ctx, res.Tokens.AccessToken); err != nil {
		t.Fatalf("新账号登录后 token 应立即可用（同一秒内签发不能被判过期）：%v", err)
	}
}
