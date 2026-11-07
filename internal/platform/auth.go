package platform

import (
	"context"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// authService 认证服务实现（不导出）。
//
// 骨架阶段：用户凭据与权限码用内存态内置演示数据（demo 账号），
// M2 接入 sys_user / sys_role_permission 表后替换为 repo 查询。
type authService struct {
	jwtSecret string
}

// NewAuthService 构造认证服务。
func NewAuthService(deps Deps) AuthService {
	return &authService{jwtSecret: deps.JWTSecret}
}

// 骨架内置演示账号（对应设计说明书种子数据 demo 账号）。
const (
	demoUsername = "demo"
	demoPassword = "123456" // TODO: 生产用环境变量 + bcrypt 哈希；此处为骨架演示
)

// 骨架内置权限码（一期约 70 条，此处节选演示）。
var demoPermissions = []string{
	"portal:view", "monitor:view",
	"project:read", "project:create", "project:update", "project:delete",
	"geo:read", "res:read", "res:run",
	"platform:mine:read", "platform:task:read",
}

type claims struct {
	UserID   int64  `json:"sub"`
	Username string `json:"uname"`
	TokenVer int64  `json:"tv"`
	jwt.RegisteredClaims
}

func (s *authService) Login(ctx context.Context, username, password string) (*LoginResult, error) {
	if username != demoUsername || password != demoPassword {
		return nil, &errs.Error{Code: errs.CodeTokenExpired, Msg: "账号或密码错误"}
	}
	pair, err := s.issue(1, demoUsername, 1)
	if err != nil {
		return nil, (&errs.Error{Code: errs.CodeInternal, Msg: "签发令牌失败"}).Wrap(err)
	}
	return &LoginResult{
		Tokens: *pair,
		User: LoginUser{
			ID:          1,
			Name:        "老莫",
			Permissions: demoPermissions,
		},
	}, nil
}

func (s *authService) Refresh(_ context.Context, _ string) (*TokenPair, error) {
	return nil, &errs.Error{Code: errs.CodeTokenExpired, Msg: "刷新令牌已失效（骨架阶段未实现轮换）"}
}

func (s *authService) Verify(_ context.Context, accessToken string) (*AuthUser, error) {
	token, err := jwt.ParseWithClaims(accessToken, &claims{}, func(t *jwt.Token) (any, error) {
		return []byte(s.jwtSecret), nil
	})
	if err != nil {
		return nil, &errs.Error{Code: errs.CodeTokenExpired, Msg: "登录已过期，请重新登录"}
	}
	if c, ok := token.Claims.(*claims); ok && token.Valid {
		return &AuthUser{UserID: c.UserID, Username: c.Username, TokenVer: c.TokenVer}, nil
	}
	return nil, &errs.Error{Code: errs.CodeTokenExpired, Msg: "登录已过期，请重新登录"}
}

func (s *authService) HasPermission(_ context.Context, _ int64, perm string) (bool, error) {
	for _, p := range demoPermissions {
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
