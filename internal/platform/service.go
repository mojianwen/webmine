// Package platform 平台模块（M7）：认证、用户角色、矿山授权、审计、任务、文件、通知、字典。
//
// 依据《webMine 系统概要设计说明书》3.3.1：
//   - 接口定义在模块根包（internal/platform/service.go），实现结构体不导出。
//   - 模块间只注入接口，Deps 结构体显式列出依赖。
//   - ctx 必为第一参数且携带 mine_id/user_id/trace_id；返回错误统一 *errs.Error。
package platform

import (
	"context"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// AuthService 认证与授权服务接口（跨模块可见）。
type AuthService interface {
	// Login 校验用户名密码，返回 Access/Refresh token 与用户信息。
	Login(ctx context.Context, username, password string) (*LoginResult, error)
	// Refresh 轮换刷新 token（旧 refresh 立即失效）。
	Refresh(ctx context.Context, refreshToken string) (*TokenPair, error)
	// Verify 校验 Access token，返回其中的用户与 token 版本。
	Verify(ctx context.Context, accessToken string) (*AuthUser, error)
	// HasPermission 判定用户是否持有某权限码（三段式 module:resource:action）。
	HasPermission(ctx context.Context, userID int64, perm string) (bool, error)
}

// AuthUser JWT 解析后的用户身份。
type AuthUser struct {
	UserID   int64  `json:"sub"`
	Username string `json:"uname"`
	TokenVer int64  `json:"tv"` // token_version，角色变更即时生效
}

// TokenPair Access + Refresh。
type TokenPair struct {
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
	ExpiresIn    int    `json:"expiresIn"` // Access 有效期（秒）
}

// LoginResult 登录结果。
type LoginResult struct {
	Tokens TokenPair    `json:"tokens"`
	User   LoginUser    `json:"user"`
}

// LoginUser 登录返回的用户信息。
type LoginUser struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"`
}

// Deps 平台模块依赖（显式列出，便于看清耦合）。
type Deps struct {
	JWTSecret string
	Repo      authRepo // 认证仓储（用户/角色/权限查询）
	TenantID  int64    // 默认租户（登录时按租户隔离查询）
}

// 确保 errs 被引用（跨模块错误统一类型）。
var _ = errs.New
