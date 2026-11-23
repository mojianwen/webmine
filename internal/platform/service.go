// Package platform 平台模块（M7）：认证、用户角色、矿山授权、审计、任务、文件、通知、字典。
//
// 依据《webMine 系统概要设计说明书》3.3.1：
//   - 接口定义在模块根包（internal/platform/service.go），实现结构体不导出。
//   - 模块间只注入接口，Deps 结构体显式列出依赖。
//   - ctx 必为第一参数且携带 mine_id/user_id/trace_id；返回错误统一 *errs.Error。
package platform

import (
	"context"
	"time"
)

// AuthService 认证与授权服务接口（跨模块可见）。
type AuthService interface {
	// Login 校验用户名密码，返回 Access/Refresh token 与用户信息。
	Login(ctx context.Context, username, password string) (*LoginResult, error)
	// Refresh 轮换刷新 token（旧 refresh 立即失效，单次使用）。
	Refresh(ctx context.Context, refreshToken string) (*TokenPair, error)
	// Logout 登出：作废 refresh（access 按 exp 自然过期）。
	Logout(ctx context.Context, userID int64) error
	// ChangePassword 修改密码：换哈希、递增 token_version、作废 refresh。
	ChangePassword(ctx context.Context, userID int64, oldPassword, newPassword string) error
	// Verify 校验 Access token，返回其中的用户、token 版本与权限码集合。
	Verify(ctx context.Context, accessToken string) (*AuthUser, error)
	// HasPermission 判定用户是否持有某权限码（三段式 module:resource:action）。
	HasPermission(ctx context.Context, userID int64, perm string) (bool, error)
	// CanAccessMine 判定用户是否被授权某矿山（sys_mine_member，10.4.3 第二道校验）。
	CanAccessMine(ctx context.Context, userID, mineID int64) (bool, error)
	// MyMines 返回用户被授权的矿山 ID 列表（前端矿山切换器用）。
	MyMines(ctx context.Context, userID int64) ([]int64, error)
}

// AuthUser JWT 解析后的用户身份。
type AuthUser struct {
	UserID      int64    `json:"sub"`
	Username    string   `json:"uname"`
	TokenVer    int64    `json:"tv"`    // token_version，角色变更即时生效
	Permissions []string `json:"perms"` // 权限码集合（服务端为唯一真相，60s 内缓存）
}

// HasPerm 判定是否持有某权限码。服务端以 DB 展开结果为准，不信任 token 内的角色。
func (u *AuthUser) HasPerm(code string) bool {
	for _, p := range u.Permissions {
		if p == code {
			return true
		}
	}
	return false
}

// TokenPair Access + Refresh。
type TokenPair struct {
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
	ExpiresIn    int    `json:"expiresIn"` // Access 有效期（秒）
}

// LoginResult 登录结果。
type LoginResult struct {
	Tokens TokenPair `json:"tokens"`
	User   LoginUser `json:"user"`
}

// LoginUser 登录返回的用户信息。
type LoginUser struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"`
}

// Deps 平台模块依赖（显式列出，便于看清耦合）。
type Deps struct {
	Secret         string        // JWT 签名密钥（启动已校验 ≥32 字符）
	AccessTTL      time.Duration // Access token 有效期
	RefreshTTL     time.Duration // Refresh token 有效期
	LoginFailLimit int           // 连续失败锁定阈值
	LockMinutes    int           // 锁定时长（分钟）
	Repo           authRepo      // 认证仓储（用户/角色/权限查询）
	TenantID       int64         // 默认租户（登录时按租户隔离查询）
}
