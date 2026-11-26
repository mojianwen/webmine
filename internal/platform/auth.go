package platform

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/kernel/scope"
)

// authService 认证服务实现（不导出）。
//
// 依据《webMine 系统概要设计说明书》3.4.1 / 10.4.1：
//   - Access 无状态（默认 30min），Refresh 有状态（默认 7d，落 sys_user.refresh_jti）。
//   - 刷新即轮换：旧 refresh 用过一次立即作废；同一账号只保留一个有效 refresh（单端登录）。
//   - 三条失效规则：exp 过期(20002) / tv 不一致(20003) / iat < password_changed_at(20003)。
//   - 权限码以 DB 展开结果为唯一真相，进程内缓存 60 秒（F-A06「不缓存超过 1 分钟」）。
type authService struct {
	secret     string
	accessTTL  time.Duration
	refreshTTL time.Duration
	failLimit  int
	lockDur    time.Duration
	repo       authRepo
	tenantID   int64
	perms      *permCache
}

const (
	// permCacheTTL 权限码缓存 TTL：对齐 F-A06「角色变更立即生效，不缓存超过 1 分钟」。
	permCacheTTL = 60 * time.Second

	// defaultTenant 单矿一期默认租户。
	defaultTenant = int64(1)

	// token 类型：access 与 refresh 不可互换（缺这一位就能拿 access 当 refresh 用）。
	tokenTypeAccess  = "access"
	tokenTypeRefresh = "refresh"

	// 密码策略（10.4.2）
	passwordMinLen = 10
)

// NewAuthService 构造认证服务。
func NewAuthService(deps Deps) AuthService {
	tid := deps.TenantID
	if tid == 0 {
		tid = defaultTenant
	}
	accessTTL := deps.AccessTTL
	if accessTTL <= 0 {
		accessTTL = 30 * time.Minute
	}
	refreshTTL := deps.RefreshTTL
	if refreshTTL <= 0 {
		refreshTTL = 7 * 24 * time.Hour
	}
	failLimit := deps.LoginFailLimit
	if failLimit <= 0 {
		failLimit = 5
	}
	lockMinutes := deps.LockMinutes
	if lockMinutes <= 0 {
		lockMinutes = 10
	}
	return &authService{
		secret:     deps.Secret,
		accessTTL:  accessTTL,
		refreshTTL: refreshTTL,
		failLimit:  failLimit,
		lockDur:    time.Duration(lockMinutes) * time.Minute,
		repo:       deps.Repo,
		tenantID:   tid,
		perms:      newPermCache(permCacheTTL),
	}
}

// claims token 载荷（与 3.4.1 / 10.4.1 契约对齐）。
// jti 只在 refresh 上有意义；roles 仅供前端隐藏按钮，服务端不信任。
type claims struct {
	UserID   int64  `json:"sub"`
	Username string `json:"uname"`
	TenantID int64  `json:"tid"`
	TokenVer int64  `json:"tv"`
	Type     string `json:"typ"`
	jwt.RegisteredClaims
}

func (s *authService) Login(ctx context.Context, username, password string) (*LoginResult, error) {
	// 1. 查用户
	user, err := s.repo.FindUserByUsername(ctx, s.tenantID, username)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			// 与密码错误同一文案，避免探测账号是否存在
			return nil, &errs.Error{Code: errs.CodeUnauthenticated, Msg: "账号或密码错误"}
		}
		return nil, (&errs.Error{Code: errs.CodeInternal, Msg: "查询用户失败"}).Wrap(err)
	}

	// 2. 账号状态校验（停用 / 锁定）
	if !user.IsActive {
		return nil, &errs.Error{Code: errs.CodeAccountLocked, Msg: "账号已停用"}
	}
	if user.LockedUntil != nil && time.Now().Before(*user.LockedUntil) {
		return nil, &errs.Error{Code: errs.CodeAccountLocked, Msg: lockMessage(s.lockDur)}
	}

	// 3. 密码校验
	ok, verr := VerifyPassword(password, user.PasswordHash)
	if verr != nil {
		return nil, (&errs.Error{Code: errs.CodeInternal, Msg: "密码校验失败"}).Wrap(verr)
	}
	if !ok {
		fail := user.LoginFailCount + 1
		if fail >= s.failLimit {
			until := time.Now().Add(s.lockDur)
			_ = s.repo.IncrLoginFail(ctx, user.ID, fail, &until)
			return nil, &errs.Error{Code: errs.CodeAccountLocked, Msg: lockMessage(s.lockDur)}
		}
		_ = s.repo.IncrLoginFail(ctx, user.ID, fail, nil)
		return nil, &errs.Error{Code: errs.CodeUnauthenticated, Msg: "账号或密码错误"}
	}

	// 4. 登录成功：清零失败计数
	_ = s.repo.ResetLoginFail(ctx, user.ID)

	// 5. 展开权限码（同时预热缓存）
	perms, perr := s.repo.PermissionsOf(ctx, user.ID)
	if perr != nil {
		return nil, (&errs.Error{Code: errs.CodeInternal, Msg: "读取权限失败"}).Wrap(perr)
	}
	s.perms.put(user.ID, perms)

	// 6. 签发 token 并落 refresh jti（覆盖旧值 = 踢掉其他端，单端登录）
	pair, jti, exp := s.issue(user.ID, user.Username, user.TokenVersion)
	if err := s.repo.SetRefresh(ctx, user.ID, jti, exp); err != nil {
		return nil, (&errs.Error{Code: errs.CodeInternal, Msg: "记录刷新令牌失败"}).Wrap(err)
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

// Refresh 轮换刷新：校验 refresh → 换发新 access + 新 refresh → 旧 jti 立即作废。
//
// 并发安全：用条件 UPDATE（WHERE refresh_jti = 旧值）保证「单次使用」，
// 两个请求同时刷新时只有一个能成功，另一个拿到 20003。
func (s *authService) Refresh(ctx context.Context, refreshToken string) (*TokenPair, error) {
	c, err := s.parse(refreshToken, tokenTypeRefresh)
	if err != nil {
		return nil, err
	}

	user, derr := s.repo.FindUserByID(ctx, c.UserID)
	if derr != nil {
		return nil, &errs.Error{Code: errs.CodeTokenRevoked, Msg: "刷新令牌已失效，请重新登录"}
	}
	if !user.IsActive {
		return nil, &errs.Error{Code: errs.CodeUnauthenticated, Msg: "账号已停用，请联系管理员"}
	}
	if user.TokenVersion != c.TokenVer {
		return nil, &errs.Error{Code: errs.CodeTokenRevoked, Msg: "权限已变更，请重新登录"}
	}
	// iat 是 JWT 的**整秒**时间戳，而 password_changed_at 是 now() 的微秒值。
	// 直接 Before 比较会把"同一秒内签发"的 token 判成"早于改密"：
	// 新建账号（password_changed_at 默认 now()）当场登录、改密后立刻重登，
	// 都会在同一秒内发生 → 拿到的 token 第一个请求就 20003。
	// 判据改成"按月秒对齐后再比"，既保留"改密后旧 token 立即失效"的语义，
	// 也不会误杀同一秒签发的新 token。
	if user.PasswordChangedAt != nil && c.IssuedAt != nil &&
		c.IssuedAt.Time.Before(user.PasswordChangedAt.Truncate(time.Second)) {
		return nil, &errs.Error{Code: errs.CodeTokenRevoked, Msg: "密码已修改，请重新登录"}
	}
	// 单端登录 + 单次使用：库里的 jti 必须与本次提交的一致
	if user.RefreshJTI == nil || *user.RefreshJTI != c.ID {
		return nil, &errs.Error{Code: errs.CodeTokenRevoked, Msg: "刷新令牌已失效（可能已在其他端登录），请重新登录"}
	}
	if user.RefreshExpiresAt != nil && time.Now().After(*user.RefreshExpiresAt) {
		return nil, &errs.Error{Code: errs.CodeTokenExpired, Msg: "登录已过期，请重新登录"}
	}

	// 先签发，再用条件更新抢占旧 jti；抢占失败说明已被并发刷新用掉
	pair, newJTI, exp := s.issue(user.ID, user.Username, user.TokenVersion)
	rotated, rerr := s.repo.RotateRefresh(ctx, user.ID, c.ID, newJTI, exp)
	if rerr != nil {
		return nil, (&errs.Error{Code: errs.CodeInternal, Msg: "刷新令牌失败"}).Wrap(rerr)
	}
	if !rotated {
		return nil, &errs.Error{Code: errs.CodeTokenRevoked, Msg: "刷新令牌已被使用，请重新登录"}
	}
	return pair, nil
}

// Logout 登出：作废 refresh（access 按 exp 自然过期，不做黑名单）。
func (s *authService) Logout(ctx context.Context, userID int64) error {
	if err := s.repo.ClearRefresh(ctx, userID); err != nil {
		return (&errs.Error{Code: errs.CodeInternal, Msg: "退出登录失败"}).Wrap(err)
	}
	return nil
}

// ChangePassword 改密：校验原密码 + 密码策略 → 换哈希 → tv 自增 → 作废 refresh。
// tv 自增让所有旧 access 立即 20003；password_changed_at 让漏网的旧 token 也失效。
func (s *authService) ChangePassword(ctx context.Context, userID int64, oldPassword, newPassword string) error {
	user, err := s.repo.FindUserByID(ctx, userID)
	if err != nil {
		return &errs.Error{Code: errs.CodeUnauthenticated, Msg: "登录已过期，请重新登录"}
	}
	ok, verr := VerifyPassword(oldPassword, user.PasswordHash)
	if verr != nil {
		return (&errs.Error{Code: errs.CodeInternal, Msg: "密码校验失败"}).Wrap(verr)
	}
	if !ok {
		return &errs.Error{Code: errs.CodeBadParam, Msg: "原密码不正确"}
	}
	if oldPassword == newPassword {
		return &errs.Error{Code: errs.CodeBadParam, Msg: "新密码不能与原密码相同"}
	}
	if msg := validatePassword(newPassword, user.Username); msg != "" {
		return &errs.Error{Code: errs.CodeBadParam, Msg: msg}
	}

	hash, herr := HashPassword(newPassword)
	if herr != nil {
		return (&errs.Error{Code: errs.CodeInternal, Msg: "密码哈希失败"}).Wrap(herr)
	}
	// 改密时间截到秒：JWT 的 iat 只有秒精度，带亚秒会把「改密后立刻登录」的新 token 判成旧 token
	if err := s.repo.UpdatePassword(ctx, userID, hash, time.Now().Truncate(time.Second)); err != nil {
		return (&errs.Error{Code: errs.CodeInternal, Msg: "更新密码失败"}).Wrap(err)
	}
	return nil
}

// validatePassword 密码策略（10.4.2）：≥10 位、含字母与数字、不得等于账号名。
// 返回空串表示通过，否则返回面向用户的中文说明。
func validatePassword(pwd, username string) string {
	if len([]rune(pwd)) < passwordMinLen {
		return "密码长度至少 " + itoa(passwordMinLen) + " 位"
	}
	var hasLetter, hasDigit bool
	for _, r := range pwd {
		switch {
		case unicode.IsLetter(r):
			hasLetter = true
		case unicode.IsDigit(r):
			hasDigit = true
		}
	}
	if !hasLetter || !hasDigit {
		return "密码必须同时包含字母与数字"
	}
	if strings.EqualFold(pwd, username) {
		return "密码不得与账号名相同"
	}
	return ""
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [8]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// lockMessage 锁定文案按配置渲染（禁止硬编码分钟数，10.4.2）。
func lockMessage(d time.Duration) string {
	return "连续失败次数过多，账号已锁定 " + d.String()
}

func displayName(u *SysUser) string {
	if u.DisplayName != "" {
		return u.DisplayName
	}
	return u.Username
}

// Verify 校验 Access token：签名/算法 → 类型 → exp → 停用 → tv → 改密时间 → 载入权限码。
func (s *authService) Verify(ctx context.Context, accessToken string) (*AuthUser, error) {
	c, err := s.parse(accessToken, tokenTypeAccess)
	if err != nil {
		return nil, err
	}

	// token_version 校验：走主键查询（<1ms），换取「改权限 5 秒内生效」
	user, derr := s.repo.FindUserByID(ctx, c.UserID)
	if derr != nil {
		return nil, &errs.Error{Code: errs.CodeTokenExpired, Msg: "登录已过期，请重新登录"}
	}
	if !user.IsActive {
		return nil, &errs.Error{Code: errs.CodeUnauthenticated, Msg: "账号已停用，请联系管理员"}
	}
	if user.TokenVersion != c.TokenVer {
		return nil, &errs.Error{Code: errs.CodeTokenRevoked, Msg: "权限已变更，请重新登录"}
	}
	// iat 是 JWT 的**整秒**时间戳，而 password_changed_at 是 now() 的微秒值。
	// 直接 Before 比较会把"同一秒内签发"的 token 判成"早于改密"：
	// 新建账号（password_changed_at 默认 now()）当场登录、改密后立刻重登，
	// 都会在同一秒内发生 → 拿到的 token 第一个请求就 20003。
	// 判据改成"按月秒对齐后再比"，既保留"改密后旧 token 立即失效"的语义，
	// 也不会误杀同一秒签发的新 token。
	if user.PasswordChangedAt != nil && c.IssuedAt != nil &&
		c.IssuedAt.Time.Before(user.PasswordChangedAt.Truncate(time.Second)) {
		return nil, &errs.Error{Code: errs.CodeTokenRevoked, Msg: "密码已修改，请重新登录"}
	}

	perms, err := s.permsOf(ctx, user.ID)
	if err != nil {
		return nil, (&errs.Error{Code: errs.CodeInternal, Msg: "读取权限失败"}).Wrap(err)
	}
	return &AuthUser{
		UserID:      c.UserID,
		Username:    user.Username,
		TokenVer:    c.TokenVer,
		Permissions: perms,
	}, nil
}

func (s *authService) HasPermission(ctx context.Context, userID int64, perm string) (bool, error) {
	perms, err := s.permsOf(ctx, userID)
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

// CanAccessMine 授权判定（10.4.3）：sys_mine_member 命中才放行。
// 越权一律返回 false，由中间件统一转 20011/403，并记录 cross_mine_denied。
func (s *authService) CanAccessMine(ctx context.Context, userID, mineID int64) (bool, error) {
	ok, err := s.repo.MineMemberExists(ctx, userID, mineID)
	if err != nil {
		return false, (&errs.Error{Code: errs.CodeInternal, Msg: "矿山授权校验失败"}).Wrap(err)
	}
	if !ok {
		log.Printf("[webmine][audit] cross_mine_denied user_id=%d mine_id=%d trace_id=%s",
			userID, mineID, scope.TraceID(ctx))
	}
	return ok, nil
}

// MyMines 返回用户被授权的矿山 ID 列表。
func (s *authService) MyMines(ctx context.Context, userID int64) ([]int64, error) {
	ids, err := s.repo.MinesOf(ctx, userID)
	if err != nil {
		return nil, (&errs.Error{Code: errs.CodeInternal, Msg: "读取矿山授权失败"}).Wrap(err)
	}
	return ids, nil
}

// parse 解析并校验 token：签名算法、类型、有效期、必备载荷。
func (s *authService) parse(raw, wantType string) (*claims, error) {
	token, err := jwt.ParseWithClaims(raw, &claims{}, func(t *jwt.Token) (any, error) {
		// 显式限定签名算法，防算法混淆攻击（none / RS256 混淆）
		if t.Method != jwt.SigningMethodHS256 {
			return nil, jwt.ErrSignatureInvalid
		}
		return []byte(s.secret), nil
	}, jwt.WithIssuedAt())
	if err != nil {
		return nil, &errs.Error{Code: errs.CodeTokenExpired, Msg: "登录已过期，请重新登录"}
	}
	c, ok := token.Claims.(*claims)
	if !ok || !token.Valid || c.UserID <= 0 {
		return nil, &errs.Error{Code: errs.CodeTokenExpired, Msg: "登录已过期，请重新登录"}
	}
	if c.Type != wantType {
		// access 当 refresh 用（或反之）一律拒绝
		return nil, &errs.Error{Code: errs.CodeTokenRevoked, Msg: "令牌类型不匹配，请重新登录"}
	}
	return c, nil
}

// permsOf 带 60 秒缓存的权限码读取。
func (s *authService) permsOf(ctx context.Context, userID int64) ([]string, error) {
	if v, ok := s.perms.get(userID); ok {
		return v, nil
	}
	perms, err := s.repo.PermissionsOf(ctx, userID)
	if err != nil {
		return nil, err
	}
	s.perms.put(userID, perms)
	return perms, nil
}

// issue 签发 Access + Refresh，返回 token 对、refresh 的 jti 与到期时间（供落库）。
func (s *authService) issue(uid int64, uname string, tokenVer int64) (*TokenPair, string, time.Time) {
	now := time.Now()
	jti := newJTI()
	base := func(typ string, ttl time.Duration, withJTI bool) claims {
		id := ""
		if withJTI {
			id = jti
		}
		return claims{
			UserID: uid, Username: uname, TenantID: s.tenantID, TokenVer: tokenVer, Type: typ,
			RegisteredClaims: jwt.RegisteredClaims{
				ID:        id,
				Issuer:    "webmine",
				Audience:  jwt.ClaimStrings{"webmine-web"},
				ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
				IssuedAt:  jwt.NewNumericDate(now),
			},
		}
	}
	refreshExp := now.Add(s.refreshTTL)

	at, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, base(tokenTypeAccess, s.accessTTL, false)).
		SignedString([]byte(s.secret))
	rt, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, base(tokenTypeRefresh, s.refreshTTL, true)).
		SignedString([]byte(s.secret))

	return &TokenPair{
		AccessToken:  at,
		RefreshToken: rt,
		ExpiresIn:    int(s.accessTTL.Seconds()),
	}, jti, refreshExp
}

// newJTI 生成 refresh 的唯一标识（16 字节随机 → 32 位 hex）。
func newJTI() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		// 极端情况（系统熵源异常）仍要保证唯一性，退化为时间戳 hex
		return hex.EncodeToString([]byte(time.Now().Format(time.RFC3339Nano)))
	}
	return hex.EncodeToString(b)
}

// ===== 权限缓存（进程内，60s TTL）=====

type permEntry struct {
	perms   []string
	expires time.Time
}

type permCache struct {
	mu    sync.RWMutex
	ttl   time.Duration
	items map[int64]permEntry
}

func newPermCache(ttl time.Duration) *permCache {
	return &permCache{ttl: ttl, items: make(map[int64]permEntry)}
}

func (c *permCache) get(userID int64) ([]string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	e, ok := c.items[userID]
	if !ok || time.Now().After(e.expires) {
		return nil, false
	}
	return e.perms, true
}

func (c *permCache) put(userID int64, perms []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items[userID] = permEntry{perms: perms, expires: time.Now().Add(c.ttl)}
}

// invalidate 角色变更后主动失效（当前由 TTL 兜底，保留给后续用户管理模块调用）。
func (c *permCache) invalidate(userID int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.items, userID)
}
