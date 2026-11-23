// Package platform 平台模块（M7）数据访问层。
//
// 依据《webMine 系统概要设计说明书》3.3.1：
//   - repo 只被 service 调用，不向上暴露；接口在 service.go 定义。
//   - 所有查询自动带 tenant_id / deleted_at 过滤（软删除 + 租户隔离）。
//   - 业务表查询必须经 scope.Scope 注入 mine_id；本文件的 sys_* 平台表
//     属 10.4.4 明确的豁免项（无 mine_id），隔离依赖认证与权限中间件。
package platform

import (
	"context"
	"time"

	"gorm.io/gorm"
)

// authRepo 认证所需的仓储接口（不导出，仅 service 内部依赖）。
type authRepo interface {
	// FindUserByUsername 按用户名查用户（未删除、含租户过滤）。
	FindUserByUsername(ctx context.Context, tenantID int64, username string) (*SysUser, error)
	// FindUserByID 按主键查用户（JWT 每请求校验 tv 用，走 PK）。
	FindUserByID(ctx context.Context, userID int64) (*SysUser, error)
	// PermissionsOf 返回用户的三段式权限码集合（经 user_role → role_permission 展开）。
	PermissionsOf(ctx context.Context, userID int64) ([]string, error)
	// RolesOf 返回用户绑定的角色列表。
	RolesOf(ctx context.Context, userID int64) ([]SysRole, error)
	// MinesOf 返回用户可访问的矿山 ID 列表（scope_type = 'mine'）。
	MinesOf(ctx context.Context, userID int64) ([]int64, error)
	// MineMemberExists 判定用户是否被授权某矿山（10.4.3 第二道校验）。
	MineMemberExists(ctx context.Context, userID, mineID int64) (bool, error)
	// IncrLoginFail 登录失败计数 +1（超过阈值锁定）。
	IncrLoginFail(ctx context.Context, userID int64, failCount int, lockedUntil any) error
	// ResetLoginFail 登录成功后清零失败计数。
	ResetLoginFail(ctx context.Context, userID int64) error
	// SetRefresh 记录当前有效 refresh 的 jti 与到期时间（登录 / 轮换）。
	SetRefresh(ctx context.Context, userID int64, jti string, expiresAt time.Time) error
	// RotateRefresh 单次使用轮换：仅当库中 jti 仍等于 oldJTI 时才替换，返回是否命中。
	// 并发场景下第二个请求会得到 false，从而拒绝重放。
	RotateRefresh(ctx context.Context, userID int64, oldJTI, newJTI string, expiresAt time.Time) (bool, error)
	// ClearRefresh 清空 refresh（登出 / 改密），返回新的 token_version。
	ClearRefresh(ctx context.Context, userID int64) error
	// UpdatePassword 更新密码哈希、递增 token_version、记录改密时间并作废 refresh。
	UpdatePassword(ctx context.Context, userID int64, passwordHash string, changedAt time.Time) error
}

// gormAuthRepo authRepo 的 GORM 实现。
type gormAuthRepo struct {
	db *gorm.DB
}

// NewAuthRepo 构造认证仓储（导出给装配层使用）。
func NewAuthRepo(db *gorm.DB) authRepo {
	return &gormAuthRepo{db: db}
}

func (r *gormAuthRepo) FindUserByUsername(ctx context.Context, tenantID int64, username string) (*SysUser, error) {
	var u SysUser
	err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND username = ? AND deleted_at IS NULL", tenantID, username).
		First(&u).Error
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (r *gormAuthRepo) FindUserByID(ctx context.Context, userID int64) (*SysUser, error) {
	var u SysUser
	err := r.db.WithContext(ctx).
		Where("id = ? AND deleted_at IS NULL", userID).
		First(&u).Error
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (r *gormAuthRepo) PermissionsOf(ctx context.Context, userID int64) ([]string, error) {
	var perms []string
	err := r.db.WithContext(ctx).Raw(`
		SELECT DISTINCT rp.perm_code
		FROM sys_user_role ur
		JOIN sys_role r ON r.id = ur.role_id AND r.deleted_at IS NULL
		JOIN sys_role_permission rp ON rp.role_id = ur.role_id
		WHERE ur.user_id = ?
		ORDER BY rp.perm_code`, userID).Scan(&perms).Error
	if err != nil {
		return nil, err
	}
	return perms, nil
}

func (r *gormAuthRepo) RolesOf(ctx context.Context, userID int64) ([]SysRole, error) {
	var roles []SysRole
	err := r.db.WithContext(ctx).Raw(`
		SELECT r.*
		FROM sys_role r
		JOIN sys_user_role ur ON ur.role_id = r.id
		WHERE ur.user_id = ? AND r.deleted_at IS NULL
		ORDER BY r.id`, userID).Scan(&roles).Error
	if err != nil {
		return nil, err
	}
	return roles, nil
}

func (r *gormAuthRepo) MinesOf(ctx context.Context, userID int64) ([]int64, error) {
	var ids []int64
	err := r.db.WithContext(ctx).Raw(`
		SELECT DISTINCT scope_id
		FROM sys_mine_member
		WHERE user_id = ? AND scope_type = 'mine'
		ORDER BY scope_id`, userID).Scan(&ids).Error
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// MineMemberExists 对应 10.4.3 的授权校验：
// SELECT 1 FROM sys_mine_member WHERE user_id = ? AND mine_id = ?。
func (r *gormAuthRepo) MineMemberExists(ctx context.Context, userID, mineID int64) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).Raw(`
		SELECT count(1)
		FROM sys_mine_member
		WHERE user_id = ? AND scope_type = 'mine' AND scope_id = ?`, userID, mineID).
		Scan(&count).Error
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

func (r *gormAuthRepo) IncrLoginFail(ctx context.Context, userID int64, failCount int, lockedUntil any) error {
	return r.db.WithContext(ctx).Model(&SysUser{}).Where("id = ?", userID).Updates(map[string]any{
		"login_fail_count": failCount,
		"locked_until":     lockedUntil,
	}).Error
}

func (r *gormAuthRepo) ResetLoginFail(ctx context.Context, userID int64) error {
	return r.db.WithContext(ctx).Model(&SysUser{}).Where("id = ?", userID).Updates(map[string]any{
		"login_fail_count": 0,
		"locked_until":     nil,
	}).Error
}

// SetRefresh 登录成功后记录当前 refresh 的 jti（覆盖旧值即完成单端登录）。
func (r *gormAuthRepo) SetRefresh(ctx context.Context, userID int64, jti string, expiresAt time.Time) error {
	return r.db.WithContext(ctx).Model(&SysUser{}).Where("id = ?", userID).Updates(map[string]any{
		"refresh_jti":        jti,
		"refresh_expires_at": expiresAt,
	}).Error
}

// RotateRefresh 条件更新实现「单次使用」：旧 jti 已被用过则 RowsAffected=0。
func (r *gormAuthRepo) RotateRefresh(ctx context.Context, userID int64, oldJTI, newJTI string, expiresAt time.Time) (bool, error) {
	res := r.db.WithContext(ctx).Model(&SysUser{}).
		Where("id = ? AND refresh_jti = ?", userID, oldJTI).
		Updates(map[string]any{
			"refresh_jti":        newJTI,
			"refresh_expires_at": expiresAt,
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// ClearRefresh 登出：作废 refresh，但不动 token_version（access 按 exp 自然过期）。
func (r *gormAuthRepo) ClearRefresh(ctx context.Context, userID int64) error {
	return r.db.WithContext(ctx).Model(&SysUser{}).Where("id = ?", userID).Updates(map[string]any{
		"refresh_jti":        nil,
		"refresh_expires_at": nil,
	}).Error
}

// UpdatePassword 改密：换哈希 + tv 自增（旧 access 立即 20003）+ 记录改密时间 + 作废 refresh。
func (r *gormAuthRepo) UpdatePassword(ctx context.Context, userID int64, passwordHash string, changedAt time.Time) error {
	return r.db.WithContext(ctx).Model(&SysUser{}).Where("id = ?", userID).Updates(map[string]any{
		"password_hash":       passwordHash,
		"password_changed_at": changedAt,
		"refresh_jti":         nil,
		"refresh_expires_at":  nil,
		"token_version":       gorm.Expr("token_version + 1"),
	}).Error
}
