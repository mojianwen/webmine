// M7-1 用户、角色与矿山授权的数据访问层。
//
// 两个必须遵守的边界：
//   - 本文件的表都是**租户级**（sys_user / sys_role / sys_mine_member），没有 mine_id 过滤，
//     隔离靠 tenant_id + 认证中间件（10.4.4 的 sys_* 豁免项）；
//   - prj_crs / prj_vdatum / prj_unit_scheme 只做只读 JOIN（取矿山配置的显示名）。
//     这是底座读业务表的唯一场景：sys_mine 的三个外键本来就指向它们（0002 迁移补的），
//     再包一层端口只会多一层空转。写操作一律不碰业务表。
package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/scope"
)

// adminRepo 平台管理仓储接口（不导出）。
type adminRepo interface {
	ListUsers(ctx context.Context, tenantID int64, q UserQuery) ([]UserView, int64, error)
	GetUser(ctx context.Context, tenantID, userID int64) (*UserView, error)
	UsernameTaken(ctx context.Context, tenantID int64, username string, excludeID int64) (bool, error)
	CreateUser(ctx context.Context, tenantID, operatorID int64, in UserCreateInput, passwordHash string) (int64, error)
	UpdateUser(ctx context.Context, tenantID, operatorID int64, in UserUpdateInput, passwordHash string) (int64, error)
	SetUserRoles(ctx context.Context, tenantID, operatorID, userID int64, roleIDs []int64) error
	// BumpTokenVersion 递增 token_version：角色变更后旧 access 立即失效（10.4.1）。
	BumpTokenVersion(ctx context.Context, userID int64) error

	ListRoles(ctx context.Context) ([]RoleView, error)
	AllPermCodes(ctx context.Context) ([]string, error)
	// SetRolePermissionsGuarded 覆盖式设置权限码，并在**同一事务内**校验
	// guardCodes 每条至少还被一个角色持有——事务外校验挡不住并发：
	// 两个管理员同时把自己那个角色的权限摘掉，各自预检都通过，结果谁都不剩。
	SetRolePermissionsGuarded(ctx context.Context, roleID int64, codes, guardCodes []string) error
	// RolesHoldingPerm 当前仍持有某权限码的角色 ID 集合（"最后一个管理员"保护用）。
	RolesHoldingPerm(ctx context.Context, code string) ([]int64, error)
	RoleExists(ctx context.Context, roleID int64) (bool, error)
	RoleCodesExist(ctx context.Context, roleIDs []int64) (int, error)

	AllMinesOfTenant(ctx context.Context, tenantID int64) ([]MineView, error)
	MinesOfUser(ctx context.Context, userID int64) ([]MineView, error)
	MineOfTenant(ctx context.Context, tenantID, mineID int64) (*MineView, error)
	UpdateMine(ctx context.Context, tenantID, operatorID int64, in MineUpdateInput) (int64, error)
	RefBelongsToMine(ctx context.Context, table string, mineID, refID int64) (bool, error)

	ListMembers(ctx context.Context, mineID int64) ([]MemberView, error)
	AddMember(ctx context.Context, tenantID, mineID, operatorID int64, in MemberAddInput) (int64, error)
	RemoveMember(ctx context.Context, mineID, userID int64) (int64, error)
	ProjectOfMine(ctx context.Context, mineID, projectID int64) (bool, error)

	// Audit 平台级审计（mine_id 为 NULL：改账号/改角色不属于任何一个矿山）。
	Audit(ctx context.Context, operatorID, mineID int64, userName, action, objectType, objectID string,
		before, after map[string]any) error
	UserNameByID(ctx context.Context, userID int64) string
}

type gormAdminRepo struct{ db *gorm.DB }

// NewAdminRepo 构造平台管理仓储（导出给装配层）。
func NewAdminRepo(db *gorm.DB) adminRepo { return &gormAdminRepo{db: db} }

// ---------------------------------------------------------------- 用户

func (r *gormAdminRepo) ListUsers(ctx context.Context, tenantID int64, q UserQuery) ([]UserView, int64, error) {
	// 过滤条件三选一（关键字/角色/矿山）都写在 WHERE 里，计数与取页共用同一段 SQL——
	// 两处各写一遍必然出现"翻到第 3 页总数不对"。
	const where = `
		FROM sys_user u
		WHERE u.tenant_id = ?
		  AND u.deleted_at IS NULL
		  AND (NOT ? OR u.is_active)
		  AND (? = '' OR u.username ILIKE ? OR u.display_name ILIKE ?)
		  AND (? = '' OR EXISTS (
		        SELECT 1 FROM sys_user_role ur JOIN sys_role r2 ON r2.id = ur.role_id AND r2.deleted_at IS NULL
		        WHERE ur.user_id = u.id AND r2.code = ?))
		  AND (? = 0 OR EXISTS (
		        SELECT 1 FROM sys_mine_member mm
		        WHERE mm.user_id = u.id AND mm.mine_id = ? AND mm.scope_type = 'mine'
		          AND mm.is_active AND mm.deleted_at IS NULL))`
	like := "%" + q.Keyword + "%"
	args := []any{tenantID, q.ActiveOnly, q.Keyword, like, like, q.RoleCode, q.RoleCode, q.MineID, q.MineID}

	var total int64
	if err := r.db.WithContext(ctx).Raw("SELECT count(1) "+where, args...).Scan(&total).Error; err != nil {
		return nil, 0, err
	}

	var rows []struct {
		ID                 int64
		Username           string
		DisplayName        string
		Phone              *string
		Email              *string
		IsActive           bool
		MustChangePassword bool
		CreatedAt          time.Time
		Version            int
	}
	sel := "SELECT u.id, u.username, u.display_name, u.phone, u.email, u.is_active, " +
		"u.must_change_password, u.created_at, u.version " + where + " ORDER BY u.id LIMIT ? OFFSET ?"
	pageArgs := append(append([]any{}, args...), q.Size, (q.Page-1)*q.Size)
	if err := r.db.WithContext(ctx).Raw(sel, pageArgs...).Scan(&rows).Error; err != nil {
		return nil, 0, err
	}

	items := make([]UserView, 0, len(rows))
	ids := make([]int64, 0, len(rows))
	for _, x := range rows {
		items = append(items, UserView{
			ID: x.ID, Username: x.Username, DisplayName: x.DisplayName,
			Phone: x.Phone, Email: x.Email, IsActive: x.IsActive,
			MustChangePassword: x.MustChangePassword, CreatedAt: x.CreatedAt, Version: x.Version,
		})
		ids = append(ids, x.ID)
	}
	if len(ids) == 0 {
		return items, total, nil
	}
	if err := r.fillRoles(ctx, items); err != nil {
		return nil, 0, err
	}
	if err := r.fillMines(ctx, items); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// fillRoles / fillMines 批量补两类关联（各一条 SQL）。
//
// 不用 LATERAL + json_agg 一次查完：那需要把 jsonb 扫进 []byte 再手工反序列化，
// 多写一倍代码，只换来省一次往返。列表只有几十行，三条简单查询读起来清楚得多。
func (r *gormAdminRepo) fillRoles(ctx context.Context, items []UserView) error {
	ids := make([]int64, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	var rows []struct {
		UserID int64
		ID     int64
		Code   string
		Name   string
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT ur.user_id, r.id, r.code, r.name
		FROM sys_user_role ur JOIN sys_role r ON r.id = ur.role_id AND r.deleted_at IS NULL
		WHERE ur.user_id IN ? ORDER BY r.sort_no, r.id`, ids).Scan(&rows).Error
	if err != nil {
		return err
	}
	byUser := make(map[int64][]RoleBrief, len(items))
	for _, x := range rows {
		byUser[x.UserID] = append(byUser[x.UserID], RoleBrief{ID: x.ID, Code: x.Code, Name: x.Name})
	}
	for i := range items {
		// 空集合给 []，不给 nil：前端 .map/.length 遇 null 直接崩（PG-42）。
		items[i].Roles = byUser[items[i].ID]
		if items[i].Roles == nil {
			items[i].Roles = []RoleBrief{}
		}
	}
	return nil
}

func (r *gormAdminRepo) fillMines(ctx context.Context, items []UserView) error {
	ids := make([]int64, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	var rows []struct {
		UserID int64
		ID     int64
		Code   string
		Name   string
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT mm.user_id, m.id, m.code, m.name
		FROM sys_mine_member mm JOIN sys_mine m ON m.id = mm.mine_id AND m.deleted_at IS NULL
		WHERE mm.user_id IN ? AND mm.scope_type = 'mine' AND mm.is_active AND mm.deleted_at IS NULL
		ORDER BY m.id`, ids).Scan(&rows).Error
	if err != nil {
		return err
	}
	byUser := make(map[int64][]MineBrief, len(items))
	for _, x := range rows {
		byUser[x.UserID] = append(byUser[x.UserID], MineBrief{ID: x.ID, Code: x.Code, Name: x.Name})
	}
	for i := range items {
		items[i].Mines = byUser[items[i].ID]
		if items[i].Mines == nil {
			items[i].Mines = []MineBrief{}
		}
	}
	return nil
}

func (r *gormAdminRepo) GetUser(ctx context.Context, tenantID, userID int64) (*UserView, error) {
	var x struct {
		ID                 int64
		Username           string
		DisplayName        string
		Phone              *string
		Email              *string
		IsActive           bool
		MustChangePassword bool
		CreatedAt          time.Time
		Version            int
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT id, username, display_name, phone, email, is_active, must_change_password, created_at, version
		FROM sys_user WHERE id = ? AND tenant_id = ? AND deleted_at IS NULL`, userID, tenantID).Scan(&x).Error
	if err != nil {
		return nil, err
	}
	if x.ID == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	items := []UserView{{
		ID: x.ID, Username: x.Username, DisplayName: x.DisplayName, Phone: x.Phone,
		Email: x.Email, IsActive: x.IsActive, MustChangePassword: x.MustChangePassword,
		CreatedAt: x.CreatedAt, Version: x.Version,
	}}
	if err := r.fillRoles(ctx, items); err != nil {
		return nil, err
	}
	if err := r.fillMines(ctx, items); err != nil {
		return nil, err
	}
	return &items[0], nil
}

func (r *gormAdminRepo) UsernameTaken(ctx context.Context, tenantID int64, username string, excludeID int64) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Raw(`
		SELECT count(1) FROM sys_user
		WHERE tenant_id = ? AND username = ? AND deleted_at IS NULL AND id <> ?`,
		tenantID, username, excludeID).Scan(&n).Error
	return n > 0, err
}

// CreateUser 建账号 + 角色 + 矿山授权，同一事务。
//
// 三件事必须一起成功：只建了 user 没建 mine_member，账号能登录但什么都看不到，
// 用户只会认为"系统坏了"，而管理员看到的是"创建成功"。
func (r *gormAdminRepo) CreateUser(ctx context.Context, tenantID, operatorID int64, in UserCreateInput, passwordHash string) (int64, error) {
	var id int64
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Raw(`
			INSERT INTO sys_user (tenant_id, username, display_name, password_hash, phone, email,
			                      must_change_password, is_active, created_by, updated_by)
			VALUES (?, ?, ?, ?, ?, ?, true, true, ?, ?) RETURNING id`,
			tenantID, in.Username, in.DisplayName, passwordHash, in.Phone, in.Email,
			operatorID, operatorID).Scan(&id).Error; err != nil {
			return err
		}
		for _, rid := range in.RoleIDs {
			if err := tx.Exec(`INSERT INTO sys_user_role (user_id, role_id) VALUES (?, ?)`, id, rid).Error; err != nil {
				return err
			}
		}
		for _, mid := range in.MineIDs {
			// scope_id 与 mine_id 都写 mid：scope_type='mine' 时两者恒等，
			// 但查询端（MinesOf / MineMemberExists）用的是 scope_id，漏写就是"授权了却进不去"。
			if err := tx.Exec(`
				INSERT INTO sys_mine_member (tenant_id, mine_id, user_id, scope_type, scope_id, is_active, created_by)
				VALUES (?, ?, ?, 'mine', ?, true, ?)
				ON CONFLICT DO NOTHING`, tenantID, mid, id, mid, operatorID).Error; err != nil {
				return err
			}
		}
		return nil
	})
	return id, err
}

// UpdateUser 改用户（含重置密码）。返回受影响行数，0 表示版本过期或用户不存在。
func (r *gormAdminRepo) UpdateUser(ctx context.Context, tenantID, operatorID int64, in UserUpdateInput, passwordHash string) (int64, error) {
	// 动态拼 SET 而不是写成一条巨型 CASE WHEN：后者七个参数要重复传，
	// 少传一个就是"改姓名顺手把密码清了"，而且没人看得出来。
	sets := []string{"updated_at = now()", "updated_by = ?", "version = version + 1"}
	args := []any{operatorID}
	if in.DisplayName != nil {
		sets = append(sets, "display_name = ?")
		args = append(args, *in.DisplayName)
	}
	if in.Phone != nil {
		sets = append(sets, "phone = ?")
		args = append(args, *in.Phone)
	}
	if in.Email != nil {
		sets = append(sets, "email = ?")
		args = append(args, *in.Email)
	}
	if in.IsActive != nil {
		sets = append(sets, "is_active = ?")
		args = append(args, *in.IsActive)
	}
	if in.NewPassword != "" {
		// 重置密码必须踢掉所有旧会话：token_version+1 让 access 立即 20003，
		// 清 refresh 让"用旧 refresh 续一条新的"也走不通。
		// 不改 token_version 的重置只是改了下次登录的密码，等于没锁住门。
		sets = append(sets,
			"password_hash = ?", "must_change_password = true",
			"password_changed_at = now()", "token_version = token_version + 1",
			"refresh_jti = NULL", "refresh_expires_at = NULL")
		args = append(args, passwordHash)
	}
	args = append(args, in.ID, tenantID, in.Version)
	sql := "UPDATE sys_user SET " + strings.Join(sets, ", ") +
		" WHERE id = ? AND tenant_id = ? AND deleted_at IS NULL AND version = ?"
	res := r.db.WithContext(ctx).Exec(sql, args...)
	return res.RowsAffected, res.Error
}

// SetUserRoles 覆盖式设置角色，同一事务换完并踢掉旧会话。
func (r *gormAdminRepo) SetUserRoles(ctx context.Context, tenantID, operatorID, userID int64, roleIDs []int64) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`DELETE FROM sys_user_role WHERE user_id = ?`, userID).Error; err != nil {
			return err
		}
		for _, rid := range roleIDs {
			if err := tx.Exec(`INSERT INTO sys_user_role (user_id, role_id) VALUES (?, ?)`, userID, rid).Error; err != nil {
				return err
			}
		}
		// 角色变了，旧 access 里携带的 perms 就是错的：必须 +1 让旧 token 失效。
		// 副作用是"给自己改角色会把自己踢下线"，这是正确的——降权要立刻生效。
		return tx.Exec(`
			UPDATE sys_user SET token_version = token_version + 1, updated_at = now(), updated_by = ?
			WHERE id = ? AND tenant_id = ? AND deleted_at IS NULL`, operatorID, userID, tenantID).Error
	})
}

func (r *gormAdminRepo) BumpTokenVersion(ctx context.Context, userID int64) error {
	return r.db.WithContext(ctx).Exec(
		`UPDATE sys_user SET token_version = token_version + 1 WHERE id = ?`, userID).Error
}

// ---------------------------------------------------------------- 角色

func (r *gormAdminRepo) ListRoles(ctx context.Context) ([]RoleView, error) {
	var rows []struct {
		ID        int64
		Code      string
		Name      string
		IsBuiltin bool
		SortNo    int
		UserCount int
	}
	// 用户数用子查询而不是 JOIN+GROUP BY：JOIN 会把角色复制成 N 行，
	// 再 DISTINCT 回来，一页角色列表看不出差别，但写法上容易连带把权限也乘开。
	err := r.db.WithContext(ctx).Raw(`
		SELECT r.id, r.code, r.name, r.is_builtin, r.sort_no,
		       (SELECT count(1) FROM sys_user_role ur
		        JOIN sys_user u ON u.id = ur.user_id AND u.deleted_at IS NULL
		        WHERE ur.role_id = r.id) AS user_count
		FROM sys_role r WHERE r.deleted_at IS NULL ORDER BY r.sort_no, r.id`).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []RoleView{}, nil
	}
	roleIDs := make([]int64, 0, len(rows))
	for _, x := range rows {
		roleIDs = append(roleIDs, x.ID)
	}
	var perms []struct {
		RoleID   int64
		PermCode string
	}
	if err := r.db.WithContext(ctx).Raw(`
		SELECT role_id, perm_code FROM sys_role_permission
		WHERE role_id IN ? ORDER BY perm_code`, roleIDs).Scan(&perms).Error; err != nil {
		return nil, err
	}
	byRole := make(map[int64][]string, len(rows))
	for _, p := range perms {
		byRole[p.RoleID] = append(byRole[p.RoleID], p.PermCode)
	}
	out := make([]RoleView, 0, len(rows))
	for _, x := range rows {
		codes := byRole[x.ID]
		if codes == nil {
			codes = []string{}
		}
		out = append(out, RoleView{
			ID: x.ID, Code: x.Code, Name: x.Name, IsBuiltin: x.IsBuiltin,
			SortNo: x.SortNo, UserCount: x.UserCount, Permissions: codes,
		})
	}
	return out, nil
}

func (r *gormAdminRepo) AllPermCodes(ctx context.Context) ([]string, error) {
	var codes []string
	err := r.db.WithContext(ctx).Raw(
		`SELECT DISTINCT perm_code FROM sys_role_permission ORDER BY perm_code`).Scan(&codes).Error
	if err != nil {
		return nil, err
	}
	if codes == nil {
		codes = []string{}
	}
	return codes, nil
}

// errGuardTripped 守卫码在变更后无人持有。
//
// 用哨兵而不是 errs.Error：这一层不该知道 HTTP 语义，由 service 翻成 10007。
var errGuardTripped = errors.New("guarded permission would be lost")

// SetRolePermissionsGuarded 覆盖式设置角色权限码。
//
// 整表删了重插而不是做 diff：一个角色的码不超过百条，"删除+插入"在一个事务里
// 既快又不会漏（diff 要处理三种情况，漏一种就是权限残留）。
//
// guardCodes 是"丢了系统就失管"的码。检查放在删除之后、提交之前：
// 只要有一条守卫码在全库没有任何角色持有，就返回 errGuardTripped 让整个事务回滚。
func (r *gormAdminRepo) SetRolePermissionsGuarded(ctx context.Context, roleID int64, codes, guardCodes []string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`DELETE FROM sys_role_permission WHERE role_id = ?`, roleID).Error; err != nil {
			return err
		}
		seen := make(map[string]struct{}, len(codes))
		for _, c := range codes {
			if c == "" {
				continue
			}
			if _, dup := seen[c]; dup {
				continue // 幂等：前端"全选"很容易把同一个码传两遍，撞唯一索引整单失败
			}
			seen[c] = struct{}{}
			if err := tx.Exec(
				`INSERT INTO sys_role_permission (role_id, perm_code) VALUES (?, ?)`, roleID, c).Error; err != nil {
				return err
			}
		}
		for _, code := range guardCodes {
			var n int64
			if err := tx.Raw(`
				SELECT count(1) FROM sys_role_permission rp
				JOIN sys_role r ON r.id = rp.role_id AND r.deleted_at IS NULL
				WHERE rp.perm_code = ?`, code).Scan(&n).Error; err != nil {
				return err
			}
			if n == 0 {
				return errGuardTripped
			}
		}
		return nil
	})
}

func (r *gormAdminRepo) RolesHoldingPerm(ctx context.Context, code string) ([]int64, error) {
	var ids []int64
	err := r.db.WithContext(ctx).Raw(`
		SELECT DISTINCT r.id FROM sys_role r
		JOIN sys_role_permission rp ON rp.role_id = r.id
		WHERE rp.perm_code = ? AND r.deleted_at IS NULL`, code).Scan(&ids).Error
	return ids, err
}

func (r *gormAdminRepo) RoleExists(ctx context.Context, roleID int64) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Raw(
		`SELECT count(1) FROM sys_role WHERE id = ? AND deleted_at IS NULL`, roleID).Scan(&n).Error
	return n > 0, err
}

func (r *gormAdminRepo) RoleCodesExist(ctx context.Context, roleIDs []int64) (int, error) {
	if len(roleIDs) == 0 {
		return 0, nil
	}
	var n int64
	err := r.db.WithContext(ctx).Raw(
		`SELECT count(DISTINCT id) FROM sys_role WHERE id IN ? AND deleted_at IS NULL`, roleIDs).Scan(&n).Error
	return int(n), err
}

// ---------------------------------------------------------------- 矿山

const mineSelect = `
	SELECT m.id, m.code, m.name, m.mineral_type, m.mining_mode,
	       m.origin_x, m.origin_y, m.origin_z,
	       m.current_crs_id, m.vdatum_id, m.unit_scheme_id,
	       COALESCE(c.name, '') AS crs_name,
	       COALESCE(v.name, '') AS vdatum_name,
	       COALESCE(s.name, '') AS unit_scheme_name,
	       m.is_active, m.version
	FROM sys_mine m
	LEFT JOIN prj_crs c ON c.id = m.current_crs_id
	LEFT JOIN prj_vdatum v ON v.id = m.vdatum_id
	LEFT JOIN prj_unit_scheme s ON s.id = m.unit_scheme_id`

func (r *gormAdminRepo) AllMinesOfTenant(ctx context.Context, tenantID int64) ([]MineView, error) {
	var out []MineView
	err := r.db.WithContext(ctx).Raw(mineSelect+
		` WHERE m.tenant_id = ? AND m.deleted_at IS NULL ORDER BY m.id`, tenantID).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []MineView{}
	}
	return out, nil
}

// MinesOfUser 用户可访问的矿山（切换器数据源）。
//
// 只认 scope_type='mine'：项目级授权（scope_type='project'）是矿内细分，
// 不代表能进这个矿——把项目授权当矿山授权，等于给"只做 3 号项目的实习生"
// 开了全矿所有数据的门。
func (r *gormAdminRepo) MinesOfUser(ctx context.Context, userID int64) ([]MineView, error) {
	var out []MineView
	err := r.db.WithContext(ctx).Raw(mineSelect+`
		WHERE m.deleted_at IS NULL AND m.id IN (
		    SELECT scope_id FROM sys_mine_member
		    WHERE user_id = ? AND scope_type = 'mine' AND is_active AND deleted_at IS NULL)
		ORDER BY m.id`, userID).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []MineView{}
	}
	return out, nil
}

func (r *gormAdminRepo) MineOfTenant(ctx context.Context, tenantID, mineID int64) (*MineView, error) {
	var out []MineView
	err := r.db.WithContext(ctx).Raw(mineSelect+
		` WHERE m.id = ? AND m.tenant_id = ? AND m.deleted_at IS NULL`, mineID, tenantID).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return &out[0], nil
}

// UpdateMine 改矿山配置。坐标原点偏移改了会影响前端所有渲染（BR-04），
// 所以必须记审计（由 service 层负责写）。
func (r *gormAdminRepo) UpdateMine(ctx context.Context, tenantID, operatorID int64, in MineUpdateInput) (int64, error) {
	sets := []string{"updated_at = now()", "updated_by = ?", "version = version + 1"}
	args := []any{operatorID}
	if in.CurrentCrsID != nil {
		sets = append(sets, "current_crs_id = ?")
		args = append(args, *in.CurrentCrsID)
	}
	if in.VdatumID != nil {
		sets = append(sets, "vdatum_id = ?")
		args = append(args, *in.VdatumID)
	}
	if in.UnitSchemeID != nil {
		sets = append(sets, "unit_scheme_id = ?")
		args = append(args, *in.UnitSchemeID)
	}
	if in.OriginX != nil {
		sets = append(sets, "origin_x = ?")
		args = append(args, *in.OriginX)
	}
	if in.OriginY != nil {
		sets = append(sets, "origin_y = ?")
		args = append(args, *in.OriginY)
	}
	if in.OriginZ != nil {
		sets = append(sets, "origin_z = ?")
		args = append(args, *in.OriginZ)
	}
	args = append(args, in.ID, tenantID, in.Version)
	res := r.db.WithContext(ctx).Exec("UPDATE sys_mine SET "+strings.Join(sets, ", ")+
		" WHERE id = ? AND tenant_id = ? AND deleted_at IS NULL AND version = ?", args...)
	return res.RowsAffected, res.Error
}

// RefBelongsToMine 校验坐标系/基准/单位方案是否属于该矿山。
//
// table 只接受三个白名单值（调用方传常量，不接受请求参数）：
// 拼接表名的地方一旦收外部输入就是注入口。
func (r *gormAdminRepo) RefBelongsToMine(ctx context.Context, table string, mineID, refID int64) (bool, error) {
	switch table {
	case "prj_crs", "prj_vdatum", "prj_unit_scheme":
	default:
		return false, fmt.Errorf("不支持的引用表：%s", table)
	}
	var n int64
	err := r.db.WithContext(ctx).Raw(
		`SELECT count(1) FROM `+table+` WHERE id = ? AND mine_id = ? AND deleted_at IS NULL`,
		refID, mineID).Scan(&n).Error
	return n > 0, err
}

// ---------------------------------------------------------------- 授权

func (r *gormAdminRepo) ListMembers(ctx context.Context, mineID int64) ([]MemberView, error) {
	var rows []struct {
		UserID      int64
		Username    string
		DisplayName string
		ScopeType   string
		ScopeID     int64
		ScopeName   string
		IsActive    bool
		CreatedAt   time.Time
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT mm.user_id, u.username, u.display_name, mm.scope_type, mm.scope_id,
		       COALESCE(p.name, '') AS scope_name, mm.is_active, mm.created_at
		FROM sys_mine_member mm
		JOIN sys_user u ON u.id = mm.user_id AND u.deleted_at IS NULL
		LEFT JOIN prj_project p ON p.id = mm.scope_id AND mm.scope_type = 'project' AND p.deleted_at IS NULL
		WHERE mm.mine_id = ? AND mm.deleted_at IS NULL
		ORDER BY mm.scope_type DESC, mm.user_id`, mineID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]MemberView, 0, len(rows))
	userIDs := make([]int64, 0, len(rows))
	for _, x := range rows {
		out = append(out, MemberView{
			UserID: x.UserID, Username: x.Username, DisplayName: x.DisplayName,
			ScopeType: x.ScopeType, ScopeID: x.ScopeID, ScopeName: x.ScopeName,
			IsActive: x.IsActive, CreatedAt: x.CreatedAt, Roles: []string{},
		})
		userIDs = append(userIDs, x.UserID)
	}
	if len(userIDs) == 0 {
		return out, nil
	}
	var roles []struct {
		UserID int64
		Name   string
	}
	if err := r.db.WithContext(ctx).Raw(`
		SELECT ur.user_id, r.name FROM sys_user_role ur
		JOIN sys_role r ON r.id = ur.role_id AND r.deleted_at IS NULL
		WHERE ur.user_id IN ? ORDER BY r.sort_no`, userIDs).Scan(&roles).Error; err != nil {
		return nil, err
	}
	roleOf := make(map[int64][]string, len(userIDs))
	for _, x := range roles {
		roleOf[x.UserID] = append(roleOf[x.UserID], x.Name)
	}
	for i := range out {
		if v := roleOf[out[i].UserID]; v != nil {
			out[i].Roles = v
		}
	}
	return out, nil
}

// AddMember 授权。返回 0 表示该授权已存在（幂等，不是错误）。
func (r *gormAdminRepo) AddMember(ctx context.Context, tenantID, mineID, operatorID int64, in MemberAddInput) (int64, error) {
	res := r.db.WithContext(ctx).Exec(`
		INSERT INTO sys_mine_member (tenant_id, mine_id, user_id, scope_type, scope_id, is_active, created_by)
		VALUES (?, ?, ?, ?, ?, true, ?)
		ON CONFLICT DO NOTHING`,
		tenantID, mineID, in.UserID, in.ScopeType, in.ScopeID, operatorID)
	return res.RowsAffected, res.Error
}

// RemoveMember 撤销该用户在该矿的全部授权（整矿 + 各项目）。
//
// 为什么一次全撤：接口路径是 /mines/{id}/members/{userId}，语义是"这个人不再属于这个矿"。
// 只撤整矿、留着项目级授权的话，列表上这个人还在，而且下次再授整矿会看到两条记录。
func (r *gormAdminRepo) RemoveMember(ctx context.Context, mineID, userID int64) (int64, error) {
	res := r.db.WithContext(ctx).Exec(
		`UPDATE sys_mine_member SET deleted_at = now() WHERE mine_id = ? AND user_id = ? AND deleted_at IS NULL`,
		mineID, userID)
	return res.RowsAffected, res.Error
}

func (r *gormAdminRepo) ProjectOfMine(ctx context.Context, mineID, projectID int64) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Raw(
		`SELECT count(1) FROM prj_project WHERE id = ? AND mine_id = ? AND deleted_at IS NULL`,
		projectID, mineID).Scan(&n).Error
	return n > 0, err
}

// ---------------------------------------------------------------- 审计

func (r *gormAdminRepo) Audit(ctx context.Context, operatorID, mineID int64, userName, action, objectType, objectID string,
	before, after map[string]any) error {
	if operatorID <= 0 {
		return nil
	}
	if userName == "" {
		userName = fmt.Sprintf("user#%d", operatorID)
	}
	var mine any
	if mineID > 0 {
		mine = mineID
	}
	return r.db.WithContext(ctx).Exec(`
		INSERT INTO sys_audit_log
		(mine_id, user_id, user_name, source, action, object_type, object_id, before_value, after_value, trace_id)
		VALUES (?, ?, ?, 'web', ?, ?, ?, ?::jsonb, ?::jsonb, ?)`,
		mine, operatorID, userName, action, objectType, objectID,
		jsonText(before), jsonText(after), traceOf(ctx)).Error
}

func (r *gormAdminRepo) UserNameByID(ctx context.Context, userID int64) string {
	if userID <= 0 {
		return ""
	}
	var name string
	if err := r.db.WithContext(ctx).Raw(
		`SELECT username FROM sys_user WHERE id = ?`, userID).Scan(&name).Error; err != nil {
		return ""
	}
	return name
}

// jsonText 把快照转成可写入 jsonb 的文本；空 map 给 NULL（jsonb 不接受空串）。
func jsonText(v map[string]any) any {
	if len(v) == 0 {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return string(b)
}

// traceOf 取 ctx 里的 trace_id：审计表有这一列，出事时要靠它把
// "谁点的按钮"与"那条 500 日志"串起来。
func traceOf(ctx context.Context) string { return scope.TraceID(ctx) }
