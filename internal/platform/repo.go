// Package platform 平台模块（M7）数据访问层。
//
// 依据《webMine 系统概要设计说明书》3.3.1：
//   - repo 只被 service 调用，不向上暴露；接口在 service.go / api.go 定义。
//   - 所有查询自动带 tenant_id / deleted_at 过滤（软删除 + 租户隔离）。
package platform

import (
	"context"

	"gorm.io/gorm"
)

// authRepo 认证所需的仓储接口（不导出，仅 service 内部依赖）。
type authRepo interface {
	// FindUserByUsername 按用户名查用户（未删除、含租户过滤）。
	FindUserByUsername(ctx context.Context, tenantID int64, username string) (*SysUser, error)
	// PermissionsOf 返回用户在三段式权限码集合（经 user_role → role_permission 展开）。
	PermissionsOf(ctx context.Context, userID int64) ([]string, error)
	// RolesOf 返回用户绑定的角色列表。
	RolesOf(ctx context.Context, userID int64) ([]SysRole, error)
	// MinesOf 返回用户可访问的矿山 ID 列表（scope_type = 'mine'）。
	MinesOf(ctx context.Context, userID int64) ([]int64, error)
	// IncrLoginFail 登录失败计数 +1（超过阈值锁定）。
	IncrLoginFail(ctx context.Context, userID int64, failCount int, lockedUntil any) error
	// ResetLoginFail 登录成功后清零失败计数。
	ResetLoginFail(ctx context.Context, userID int64) error
}

// gormAuthRepo authRepo 的 GORM 实现。
type gormAuthRepo struct {
	db *gorm.DB
}

// NewAuthRepo 构造认证仓储（导出给装配层使用）。
func NewAuthRepo(db *gorm.DB) authRepo {
	return &gormAuthRepo{db: db}
}

func (r *gormAuthRepo) FindUserByUsername(_ context.Context, tenantID int64, username string) (*SysUser, error) {
	var u SysUser
	err := r.db.Where("tenant_id = ? AND username = ? AND deleted_at IS NULL", tenantID, username).First(&u).Error
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (r *gormAuthRepo) PermissionsOf(_ context.Context, userID int64) ([]string, error) {
	var perms []string
	err := r.db.Raw(`
		SELECT DISTINCT rp.perm_code
		FROM sys_user_role ur
		JOIN sys_role_permission rp ON rp.role_id = ur.role_id
		WHERE ur.user_id = ?
		ORDER BY rp.perm_code`, userID).Scan(&perms).Error
	if err != nil {
		return nil, err
	}
	return perms, nil
}

func (r *gormAuthRepo) RolesOf(_ context.Context, userID int64) ([]SysRole, error) {
	var roles []SysRole
	err := r.db.Raw(`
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

func (r *gormAuthRepo) MinesOf(_ context.Context, userID int64) ([]int64, error) {
	var ids []int64
	err := r.db.Raw(`
		SELECT DISTINCT scope_id
		FROM sys_mine_member
		WHERE user_id = ? AND scope_type = 'mine'
		ORDER BY scope_id`, userID).Scan(&ids).Error
	if err != nil {
		return nil, err
	}
	return ids, nil
}

func (r *gormAuthRepo) IncrLoginFail(_ context.Context, userID int64, failCount int, lockedUntil any) error {
	return r.db.Model(&SysUser{}).Where("id = ?", userID).Updates(map[string]any{
		"login_fail_count": failCount,
		"locked_until":     lockedUntil,
	}).Error
}

func (r *gormAuthRepo) ResetLoginFail(_ context.Context, userID int64) error {
	return r.db.Model(&SysUser{}).Where("id = ?", userID).Updates(map[string]any{
		"login_fail_count": 0,
		"locked_until":     nil,
	}).Error
}
