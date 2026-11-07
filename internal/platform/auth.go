package platform

import (
	"context"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// authService 认证服务实现（不导出）。
//
// 依据《webMine 系统概要设计说明书》认证方案：
//   - 密码 argon2id 哈希校验。
//   - 登录成功后签发 Access（30 分钟）+ Refresh（7 天，骨架未做有状态轮换）。
//   - JWT 载荷含 token_version（tv），角色变更自增后旧 token 立即失效。
//   - 连续登录失败 N 次锁定 10 分钟。
type authService struct {
	jwtSecret string
	repo      authRepo
	tenantID  int64
}

// 登录失败锁定阈值（骨架取 5 次 / 10 分钟，与 sys_user.locked_until 语义一致）。
const (
	maxLoginFail  = 5
	lockDuration  = 10 * time.Minute
	defaultTenant = int64(1)
)

// NewAuthService 构造认证服务。
func NewAuthService(deps Deps) AuthService {
	tid := deps.TenantID
	if tid == 0 {
		tid = defaultTenant
	}
	return &authService{jwtSecret: deps.JWTSecret, repo: deps.Repo, tenantID: tid}
}

type claims struct {
	UserID   int64  `json:"sub"`
	Username string `json:"uname"`
	TokenVer int64  `json:"tv"`
	jwt.RegisteredClaims
}

func (s *authService) Login(ctx context.Context, username, password string) (*LoginResult, error) {
	// 1. 查用户
	user, err := s.repo.FindUserByUsername(ctx, s.tenantID, username)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, &errs.Error{Code: errs.CodeTokenExpired, Msg: "账号或密码错误"}
		}
		return nil, (&errs.Error{Code: errs.CodeInternal, Msg: "查询用户失败"}).Wrap(err)
	}

	// 2. 账号状态校验（停用 / 锁定）
	if user.Status != 1 {
		return nil, &errs.Error{Code: errs.CodeAccountLocked, Msg: "账号已停用"}
	}
	if user.LockedUntil != nil && time.Now().Before(*user.LockedUntil) {
		return nil, &errs.Error{Code: errs.CodeAccountLocked, Msg: "账号已锁定，请稍后再试"}
	}

	// 3. 密码校验
	ok, verr := VerifyPassword(password, user.PasswordHash)
	if verr != nil {
		return nil, (&errs.Error{Code: errs.CodeInternal, Msg: "密码校验失败"}).Wrap(verr)
	}
	if !ok {
		// 失败计数 +1，达到阈值锁定
		fail := user.LoginFailCount + 1
		if fail >= maxLoginFail {
			until := time.Now().Add(lockDuration)
			_ = s.repo.IncrLoginFail(ctx, user.ID, fail, &until)
			return nil, &errs.Error{Code: errs.CodeAccountLocked, Msg: "连续失败次数过多，账号已锁定 10 分钟"}
		}
		_ = s.repo.IncrLoginFail(ctx, user.ID, fail, nil)
		return nil, &errs.Error{Code: errs.CodeTokenExpired, Msg: "账号或密码错误"}
	}

	// 4. 登录成功：清零失败计数
	_ = s.repo.ResetLoginFail(ctx, user.ID)

	// 5. 展开权限码
	perms, perr := s.repo.PermissionsOf(ctx, user.ID)
	if perr != nil {
		return nil, (&errs.Error{Code: errs.CodeInternal, Msg: "读取权限失败"}).Wrap(perr)
	}

	// 6. 签发 token
	pair, err := s.issue(user.ID, user.Username, user.TokenVersion)
	if err != nil {
		return nil, (&errs.Error{Code: errs.CodeInternal, Msg: "签发令牌失败"}).Wrap(err)
	}

	return &LoginResult{
		Tokens: *pair,
		User: LoginUser{
			ID:          user.ID,
			Name:        displayName(user),
			Permissions: perms,
		},
	}, nil
}

func displayName(u *SysUser) string {
	if u.DisplayName != "" {
		return u.DisplayName
	}
	return u.Username
}

func (s *authService) Refresh(_ context.Context, _ string) (*TokenPair, error) {
	return nil, &errs.Error{Code: errs.CodeTokenExpired, Msg: "刷新令牌已失效（骨架阶段未实现轮换）"}
}

func (s *authService) Verify(ctx context.Context, accessToken string) (*AuthUser, error) {
	token, err := jwt.ParseWithClaims(accessToken, &claims{}, func(t *jwt.Token) (any, error) {
		return []byte(s.jwtSecret), nil
	})
	if err != nil {
		return nil, &errs.Error{Code: errs.CodeTokenExpired, Msg: "登录已过期，请重新登录"}
	}
	c, ok := token.Claims.(*claims)
	if !ok || !token.Valid {
		return nil, &errs.Error{Code: errs.CodeTokenExpired, Msg: "登录已过期，请重新登录"}
	}
	// 校验 token_version：角色变更后旧 token 立即失效
	user, derr := s.repo.FindUserByUsername(ctx, s.tenantID, c.Username)
	if derr != nil {
		return nil, &errs.Error{Code: errs.CodeTokenExpired, Msg: "登录已过期，请重新登录"}
	}
	if user.TokenVersion != c.TokenVer {
		return nil, &errs.Error{Code: errs.CodeTokenRevoked, Msg: "权限已变更，请重新登录"}
	}
	return &AuthUser{UserID: c.UserID, Username: c.Username, TokenVer: c.TokenVer}, nil
}

func (s *authService) HasPermission(ctx context.Context, userID int64, perm string) (bool, error) {
	perms, err := s.repo.PermissionsOf(ctx, userID)
	if err != nil {
		return false, err
	}
	for _, p := range perms {
		if p == perm {
			return true, nil
		}
	}
	return false, nil
}

func (s *authService) issue(uid int64, uname string, tokenVer int64) (*TokenPair, error) {
	now := time.Now()
	access := jwt.NewWithClaims(jwt.SigningMethodHS256, claims{
		UserID: uid, Username: uname, TokenVer: tokenVer,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(now.Add(30 * time.Minute)), // Access 30 分钟
			IssuedAt:  jwt.NewNumericDate(now),
		},
	})
	at, err := access.SignedString([]byte(s.jwtSecret))
	if err != nil {
		return nil, err
	}
	// Refresh 7 天（骨架：仅占位，未做有状态 jti 表）
	refresh := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{
		ExpiresAt: jwt.NewNumericDate(now.Add(7 * 24 * time.Hour)),
		IssuedAt:  jwt.NewNumericDate(now),
	})
	rt, err := refresh.SignedString([]byte(s.jwtSecret))
	if err != nil {
		return nil, err
	}
	return &TokenPair{AccessToken: at, RefreshToken: rt, ExpiresIn: 1800}, nil
}
