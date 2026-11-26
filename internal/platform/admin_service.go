// M7-1 用户、角色与矿山授权的服务层。
//
// 这里集中三类"不能靠数据库约束表达"的规则：
//   - 自锁保护（不能停用自己 / 不能撤自己的矿）；
//   - 最后一个管理员保护（改完就没人能再改权限 = 系统失管）；
//   - 引用归属（坐标系/基准/单位方案必须属于同一个矿）。
//
// 前两条都是"当时看着没事，事后只能改库"的类型，必须在写之前拦。
package platform

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// 权限码里的两条生命线：丢了它俩，界面上就再也没有入口能把它们加回来。
//
// 只保护这两条而不是全部 platform:user:*：create 丢了还能用 update 重置别人密码、
// 调整角色；role:update 丢了就真的改不动任何权限了。
var guardedPerms = []string{"platform:role:update", "platform:user:update"}

// 能力包：与 0009_seed.up.sql 的 grants 一一对应（A~F 六包 + P 平台）。
//
// 顺序即矩阵列序，来自设计 3.4.1「角色—能力包权限矩阵」。
var pkgMetas = []PkgMeta{
	{"A", "项目与坐标系"},
	{"B", "地质数据"},
	{"C", "圈矿与储量"},
	{"D", "表面模型与算量"},
	{"E", "地下测量与成图"},
	{"F", "成图与出表"},
	{"P", "平台管理"},
}

// permPrefixPkg 权限码前缀 → 能力包。
//
// 硬编码七个前缀而不是从库里反推：sys_role_permission 只存码，没有包字段，
// 想反推还是得有这么一张映射表。放在服务层一处，比前端再抄一遍强。
var permPrefixPkg = map[string]string{
	"project": "A", "geo": "B", "res": "C",
	"surface": "D", "survey": "E", "output": "F", "platform": "P",
}

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{2,63}$`)

// AdminService 平台管理服务（用户/角色/矿山授权）。跨模块可见。
type AdminService interface {
	ListUsers(ctx context.Context, q UserQuery) (*UserListResult, error)
	GetUser(ctx context.Context, userID int64) (*UserView, error)
	CreateUser(ctx context.Context, operatorID int64, in UserCreateInput) (*UserView, error)
	UpdateUser(ctx context.Context, operatorID int64, in UserUpdateInput) (*UserView, error)
	SetUserRoles(ctx context.Context, operatorID, userID int64, roleIDs []int64) (*UserView, error)

	ListRoles(ctx context.Context) (*RoleListResult, error)
	SetRolePermissions(ctx context.Context, operatorID, roleID int64, codes []string) (*RoleView, error)

	AllMines(ctx context.Context) ([]MineView, error)
	MyMines(ctx context.Context, userID int64) ([]MineView, error)
	UpdateMine(ctx context.Context, operatorID int64, in MineUpdateInput) (*MineView, error)

	ListMembers(ctx context.Context, mineID int64) ([]MemberView, error)
	AddMember(ctx context.Context, operatorID, mineID int64, in MemberAddInput) (*MemberView, error)
	RemoveMember(ctx context.Context, operatorID, mineID, userID int64) error
}

type adminService struct {
	repo     adminRepo
	tenantID int64
}

// NewAdminService 构造平台管理服务。
//
// tenantID 取配置里的默认租户（与登录同源）：一期单租户部署，
// 管理员能看到的用户就是本租户的用户。多租户要改成从 token 的 tid 取。
func NewAdminService(repo adminRepo, tenantID int64) AdminService {
	if tenantID <= 0 {
		tenantID = defaultTenant // 与登录同一条兜底，否则管理员看到 0 条用户
	}
	return &adminService{repo: repo, tenantID: tenantID}
}

// ---------------------------------------------------------------- 用户

func (s *adminService) ListUsers(ctx context.Context, q UserQuery) (*UserListResult, error) {
	if q.Page <= 0 {
		q.Page = 1
	}
	// size 非法直接报错，不静默回落：geo 模块曾经 `size>200` 悄悄改成 20，
	// 前端以为拿到了 500 条，实际只有 20 条，用户翻不到第 21 条还以为数据丢了。
	if q.Size <= 0 {
		q.Size = 20
	}
	if q.Size > 200 {
		return nil, errs.New(errs.CodeBadParam, "每页条数不能超过 200")
	}
	items, total, err := s.repo.ListUsers(ctx, s.tenantID, q)
	if err != nil {
		return nil, asInternal(err)
	}
	return &UserListResult{Items: items, Total: total, Page: q.Page, Size: q.Size}, nil
}

func (s *adminService) GetUser(ctx context.Context, userID int64) (*UserView, error) {
	v, err := s.repo.GetUser(ctx, s.tenantID, userID)
	if err != nil {
		return nil, errUserNotFound()
	}
	return v, nil
}

func (s *adminService) CreateUser(ctx context.Context, operatorID int64, in UserCreateInput) (*UserView, error) {
	in.Username = strings.TrimSpace(in.Username)
	in.DisplayName = strings.TrimSpace(in.DisplayName)
	if !usernamePattern.MatchString(in.Username) {
		return nil, errs.New(errs.CodeBadParam,
			"用户名需为 3~64 位字母、数字或 . _ -，且以字母或数字开头（用于登录，不能用中文或空格）")
	}
	if in.DisplayName == "" {
		return nil, errs.New(errs.CodeBadParam, "姓名不能为空（列表和审计里显示的就是它）")
	}
	if err := checkPassword(in.Password, in.Username); err != nil {
		return nil, err
	}
	if taken, err := s.repo.UsernameTaken(ctx, s.tenantID, in.Username, 0); err != nil {
		return nil, asInternal(err)
	} else if taken {
		return nil, errs.New(errs.CodeUserDup, fmt.Sprintf("用户名「%s」已被占用，请换一个", in.Username))
	}
	if len(in.RoleIDs) > 0 {
		if err := s.checkRoles(ctx, in.RoleIDs); err != nil {
			return nil, err
		}
	}
	hash, err := HashPassword(in.Password)
	if err != nil {
		return nil, asInternal(err)
	}
	id, err := s.repo.CreateUser(ctx, s.tenantID, operatorID, in, hash)
	if err != nil {
		if isUniqueViolation(err) {
			// 并发下两个人同时建同名账号：预检都通过，插入必有一条撞索引。
			// 这里不能把 pq 的错误直接抛给前端（前端只会显示一串英文）。
			return nil, errs.New(errs.CodeUserDup, "用户名已被占用（可能刚刚有人建了同名账号）")
		}
		return nil, asInternal(err)
	}
	_ = s.repo.Audit(ctx, operatorID, 0, s.repo.UserNameByID(ctx, operatorID),
		"user.create", "sys_user", fmt.Sprint(id), nil,
		map[string]any{"username": in.Username, "displayName": in.DisplayName,
			"roleIds": in.RoleIDs, "mineIds": in.MineIDs})
	return s.GetUser(ctx, id)
}

func (s *adminService) UpdateUser(ctx context.Context, operatorID int64, in UserUpdateInput) (*UserView, error) {
	if in.DisplayName != nil && strings.TrimSpace(*in.DisplayName) == "" {
		return nil, errs.New(errs.CodeBadParam, "姓名不能为空")
	}
	// 自锁保护：停用自己之后，如果全库只有你一个管理员，就再没人能把你启用回来。
	// 改自己姓名/电话不拦——那没有任何风险。
	if in.IsActive != nil && !*in.IsActive && in.ID == operatorID {
		return nil, errs.New(errs.CodeLastAdmin, "不能停用当前登录的账号（否则没人能再把它启用回来）")
	}
	var hash string
	if in.NewPassword != "" {
		if err := checkPassword(in.NewPassword, ""); err != nil {
			return nil, err
		}
		h, err := HashPassword(in.NewPassword)
		if err != nil {
			return nil, asInternal(err)
		}
		hash = h
	}
	before, _ := s.repo.GetUser(ctx, s.tenantID, in.ID)
	n, err := s.repo.UpdateUser(ctx, s.tenantID, operatorID, in, hash)
	if err != nil {
		return nil, asInternal(err)
	}
	if n == 0 {
		// 版本不一致与"用户不存在"给同一句话：前者要用户刷新重试，后者要用户换个 id，
		// 但两者对界面的动作完全一样（关弹窗、刷新列表），分码只会让前端多写一个分支。
		return nil, errs.New(errs.CodeStateConflict, "该用户已被他人修改或不存在，请刷新列表后重试")
	}
	after := map[string]any{"userId": in.ID}
	if in.IsActive != nil {
		after["isActive"] = *in.IsActive
	}
	if in.NewPassword != "" {
		after["passwordReset"] = true
	}
	_ = s.repo.Audit(ctx, operatorID, 0, s.repo.UserNameByID(ctx, operatorID),
		"user.update", "sys_user", fmt.Sprint(in.ID), beforeSnapshot(before), after)
	return s.GetUser(ctx, in.ID)
}

func (s *adminService) SetUserRoles(ctx context.Context, operatorID, userID int64, roleIDs []int64) (*UserView, error) {
	if err := s.checkRoles(ctx, roleIDs); err != nil {
		return nil, err
	}
	if _, err := s.repo.GetUser(ctx, s.tenantID, userID); err != nil {
		return nil, errUserNotFound()
	}
	if err := s.repo.SetUserRoles(ctx, s.tenantID, operatorID, userID, roleIDs); err != nil {
		return nil, asInternal(err)
	}
	_ = s.repo.Audit(ctx, operatorID, 0, s.repo.UserNameByID(ctx, operatorID),
		"user.roles", "sys_user", fmt.Sprint(userID), nil, map[string]any{"roleIds": roleIDs})
	return s.GetUser(ctx, userID)
}

// checkRoles 校验角色 ID 全部存在（打错一个 id 不该静默丢掉）。
func (s *adminService) checkRoles(ctx context.Context, roleIDs []int64) error {
	n, err := s.repo.RoleCodesExist(ctx, roleIDs)
	if err != nil {
		return asInternal(err)
	}
	// roleIDs 可能有重复，先归一
	uniq := make(map[int64]struct{}, len(roleIDs))
	for _, id := range roleIDs {
		uniq[id] = struct{}{}
	}
	if n != len(uniq) {
		return errs.New(errs.CodeBadParam, "存在无效的角色（可能已被删除），请刷新后重新选择")
	}
	return nil
}

// ---------------------------------------------------------------- 角色

func (s *adminService) ListRoles(ctx context.Context) (*RoleListResult, error) {
	roles, err := s.repo.ListRoles(ctx)
	if err != nil {
		return nil, asInternal(err)
	}
	all, err := s.repo.AllPermCodes(ctx)
	if err != nil {
		return nil, asInternal(err)
	}
	byPkg := groupByPkg(all)
	for i := range roles {
		roles[i].Packages = packagesOf(roles[i].Permissions, byPkg)
	}
	return &RoleListResult{Items: roles, Packages: pkgMetas}, nil
}

func (s *adminService) SetRolePermissions(ctx context.Context, operatorID, roleID int64, codes []string) (*RoleView, error) {
	ok, err := s.repo.RoleExists(ctx, roleID)
	if err != nil {
		return nil, asInternal(err)
	}
	if !ok {
		return nil, errs.New(errs.CodeBadParam, "角色不存在")
	}
	all, err := s.repo.AllPermCodes(ctx)
	if err != nil {
		return nil, asInternal(err)
	}
	known := make(map[string]struct{}, len(all))
	for _, c := range all {
		known[c] = struct{}{}
	}
	seen := make(map[string]struct{}, len(codes))
	clean := make([]string, 0, len(codes))
	for _, c := range codes {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if _, dup := seen[c]; dup {
			continue
		}
		if _, valid := known[c]; !valid {
			// 打错一个码就整单拒绝，而不是"跳过无效的"：
			// 跳过等于告诉用户"保存成功"，但他想给的那个权限并没有生效，
			// 下次发现时已经想不起来是哪一步错了。
			return nil, errs.New(errs.CodeBadParam, fmt.Sprintf("未知的权限码「%s」", c))
		}
		seen[c] = struct{}{}
		clean = append(clean, c)
	}
	if err := s.repo.SetRolePermissionsGuarded(ctx, roleID, clean, guardedPerms); err != nil {
		if errors.Is(err, errGuardTripped) {
			return nil, errs.New(errs.CodeLastAdmin,
				"这样改会让系统里没有任何角色能修改权限（platform:role:update 与 platform:user:update 会全部消失），已拒绝")
		}
		return nil, asInternal(err)
	}
	_ = s.repo.Audit(ctx, operatorID, 0, s.repo.UserNameByID(ctx, operatorID),
		"role.perms", "sys_role", fmt.Sprint(roleID), nil, map[string]any{"count": len(clean)})
	roles, err := s.ListRoles(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range roles.Items {
		if r.ID == roleID {
			return &r, nil
		}
	}
	return nil, errs.New(errs.CodeBadParam, "角色不存在")
}

// ---------------------------------------------------------------- 矿山

func (s *adminService) AllMines(ctx context.Context) ([]MineView, error) {
	out, err := s.repo.AllMinesOfTenant(ctx, s.tenantID)
	if err != nil {
		return nil, asInternal(err)
	}
	return out, nil
}

func (s *adminService) MyMines(ctx context.Context, userID int64) ([]MineView, error) {
	out, err := s.repo.MinesOfUser(ctx, userID)
	if err != nil {
		return nil, asInternal(err)
	}
	return out, nil
}

func (s *adminService) UpdateMine(ctx context.Context, operatorID int64, in MineUpdateInput) (*MineView, error) {
	before, err := s.repo.MineOfTenant(ctx, s.tenantID, in.ID)
	if err != nil {
		return nil, errs.New(errs.CodeBadParam, "矿山不存在或不属于当前租户")
	}
	// 三个引用必须属于本矿：sys_mine 的外键只保证"这个 id 存在"，
	// 不保证"这个 id 是别的矿的坐标系"——那样配出来的矿山会用错投影。
	refs := []struct {
		table string
		id    *int64
		label string
	}{
		{"prj_crs", in.CurrentCrsID, "坐标系"},
		{"prj_vdatum", in.VdatumID, "高程基准"},
		{"prj_unit_scheme", in.UnitSchemeID, "单位方案"},
	}
	for _, r := range refs {
		if r.id == nil || *r.id == 0 {
			continue
		}
		ok, err := s.repo.RefBelongsToMine(ctx, r.table, in.ID, *r.id)
		if err != nil {
			return nil, asInternal(err)
		}
		if !ok {
			return nil, errs.New(errs.CodeBadParam, fmt.Sprintf("所选%s不属于该矿山", r.label))
		}
	}
	n, err := s.repo.UpdateMine(ctx, s.tenantID, operatorID, in)
	if err != nil {
		return nil, asInternal(err)
	}
	if n == 0 {
		return nil, errs.New(errs.CodeStateConflict, "矿山配置已被他人修改，请刷新后重试")
	}
	after, _ := s.repo.MineOfTenant(ctx, s.tenantID, in.ID)
	_ = s.repo.Audit(ctx, operatorID, in.ID, s.repo.UserNameByID(ctx, operatorID),
		"mine.update", "sys_mine", fmt.Sprint(in.ID), mineSnapshot(before), mineSnapshot(after))
	return after, nil
}

// ---------------------------------------------------------------- 授权

func (s *adminService) ListMembers(ctx context.Context, mineID int64) ([]MemberView, error) {
	if _, err := s.repo.MineOfTenant(ctx, s.tenantID, mineID); err != nil {
		return nil, errs.New(errs.CodeBadParam, "矿山不存在或不属于当前租户")
	}
	out, err := s.repo.ListMembers(ctx, mineID)
	if err != nil {
		return nil, asInternal(err)
	}
	return out, nil
}

func (s *adminService) AddMember(ctx context.Context, operatorID, mineID int64, in MemberAddInput) (*MemberView, error) {
	if _, err := s.repo.MineOfTenant(ctx, s.tenantID, mineID); err != nil {
		return nil, errs.New(errs.CodeBadParam, "矿山不存在或不属于当前租户")
	}
	if in.UserID <= 0 {
		return nil, errs.New(errs.CodeBadParam, "请选择要授权的用户")
	}
	u, err := s.repo.GetUser(ctx, s.tenantID, in.UserID)
	if err != nil {
		return nil, errs.New(errs.CodeBadParam, "用户不存在或不属于当前租户")
	}
	if in.ScopeType == "" {
		in.ScopeType = "mine"
	}
	switch in.ScopeType {
	case "mine":
		// 整矿授权时 scope_id 恒等于 mine_id：前端传什么都以路径里的 mineId 为准。
		in.ScopeID = mineID
	case "project":
		if in.ScopeID <= 0 {
			return nil, errs.New(errs.CodeBadParam, "项目级授权必须指定 scopeId")
		}
		ok, err := s.repo.ProjectOfMine(ctx, mineID, in.ScopeID)
		if err != nil {
			return nil, asInternal(err)
		}
		if !ok {
			return nil, errs.New(errs.CodeBadParam, "所选项目不属于该矿山")
		}
	default:
		return nil, errs.New(errs.CodeBadParam, "scopeType 只能是 mine 或 project")
	}
	n, err := s.repo.AddMember(ctx, s.tenantID, mineID, operatorID, in)
	if err != nil {
		return nil, asInternal(err)
	}
	if n == 0 {
		return nil, errs.New(errs.CodeStateConflict,
			fmt.Sprintf("「%s」已有该授权，无需重复添加", u.DisplayName))
	}
	_ = s.repo.Audit(ctx, operatorID, mineID, s.repo.UserNameByID(ctx, operatorID),
		"mine.member.add", "sys_mine_member", fmt.Sprintf("%d:%d", mineID, in.UserID), nil,
		map[string]any{"userId": in.UserID, "scopeType": in.ScopeType, "scopeId": in.ScopeID})
	return &MemberView{
		UserID: u.ID, Username: u.Username, DisplayName: u.DisplayName,
		ScopeType: in.ScopeType, ScopeID: in.ScopeID, IsActive: true,
		Roles: roleNames(u.Roles),
	}, nil
}

func (s *adminService) RemoveMember(ctx context.Context, operatorID, mineID, userID int64) error {
	if userID == operatorID {
		return errs.New(errs.CodeLastAdmin, "不能撤销自己的矿山授权（否则会立刻失去该矿的全部数据权限）")
	}
	n, err := s.repo.RemoveMember(ctx, mineID, userID)
	if err != nil {
		return asInternal(err)
	}
	if n == 0 {
		return errs.New(errs.CodeBadParam, "该用户没有此矿山的授权（可能已被他人撤销）")
	}
	_ = s.repo.Audit(ctx, operatorID, mineID, s.repo.UserNameByID(ctx, operatorID),
		"mine.member.remove", "sys_mine_member", fmt.Sprintf("%d:%d", mineID, userID), nil,
		map[string]any{"userId": userID, "removed": n})
	return nil
}

// ---------------------------------------------------------------- 内部工具

func checkPassword(password, username string) error {
	// 10 位是设计 10.4.2 的密码策略，与 auth 包里的 passwordMinLen 一致。
	// 这里不能自定一个更宽松的值：改动密码策略必须是一处改、处处生效。
	if len(password) < passwordMinLen {
		return errs.New(errs.CodeBadParam, fmt.Sprintf("密码至少 %d 位", passwordMinLen))
	}
	if len(password) > 72 {
		// argon2 本身不截断，但 72 位以上的密码在界面上已经没人能记住，
		// 通常是粘贴错了（把整段密钥粘进来了），拦下比默默接受更安全。
		return errs.New(errs.CodeBadParam, "密码不能超过 72 位")
	}
	if strings.EqualFold(password, username) {
		return errs.New(errs.CodeBadParam, "密码不能与用户名相同")
	}
	return nil
}

// groupByPkg 把权限码按能力包分组（一次成型，供所有角色复用）。
func groupByPkg(codes []string) map[string][]string {
	out := make(map[string][]string, len(pkgMetas))
	for _, c := range codes {
		i := strings.Index(c, ":")
		if i <= 0 {
			continue
		}
		pkg, ok := permPrefixPkg[c[:i]]
		if !ok {
			continue // 未知前缀的码不进矩阵，但它在库里仍然生效（不丢，只是不显示）
		}
		out[pkg] = append(out[pkg], c)
	}
	return out
}

// packagesOf 反解某角色在每个能力包下的档位。
//
// 判据按 seed 的生成规则来（0009_seed 里 C 档展开为 read/create/update/delete/run）：
//   - 持有任何 create/update/delete/run → C（可编辑）
//   - 否则持有 approve → A（可审批）
//   - 否则持有 read → R（只读）
//   - 都没有 → none
//
// Extra 是"持有但不在该档位标准集合里"的码。R-SUR 的 output:drawing:export
// 就属于这一类（0026 单独授的特权），必须露出来而不是藏进"可编辑"里——
// 出图权限跟出表权限本来就该分开看。
func packagesOf(held []string, byPkg map[string][]string) []PkgView {
	has := make(map[string]struct{}, len(held))
	for _, c := range held {
		has[c] = struct{}{}
	}
	out := make([]PkgView, 0, len(pkgMetas))
	for _, m := range pkgMetas {
		all := byPkg[m.Pkg]
		if all == nil {
			all = []string{}
		}
		readSet := map[string]struct{}{}
		approveSet := map[string]struct{}{}
		editSet := map[string]struct{}{}
		for _, c := range all {
			switch actionOf(c) {
			case "read":
				readSet[c] = struct{}{}
			case "approve":
				approveSet[c] = struct{}{}
			case "export":
				// export 不进任何标准档位：它是跨档位的独立特权
			default:
				editSet[c] = struct{}{}
			}
		}
		// 标准集合：C 档 = read 全集 + 编辑动作全集 + approve（seed 的 C 档不含 approve，
		// 但也不排斥——R-CHIEF 的 C 包同时有 approve 与 edit，档位仍应显示"可编辑"）
		stdC := union(readSet, editSet, approveSet)
		stdA := union(readSet, approveSet)
		level := "none"
		var std map[string]struct{}
		switch {
		case intersects(has, editSet):
			level, std = "C", stdC
		case intersects(has, approveSet):
			level, std = "A", stdA
		case intersects(has, readSet):
			level, std = "R", readSet
		default:
			std = map[string]struct{}{}
		}
		heldInPkg := make([]string, 0, len(all))
		for _, c := range all {
			if _, ok := has[c]; ok {
				heldInPkg = append(heldInPkg, c)
			}
		}
		extra := make([]string, 0, 2)
		for _, c := range heldInPkg {
			if _, ok := std[c]; !ok {
				extra = append(extra, c)
			}
		}
		out = append(out, PkgView{
			Pkg: m.Pkg, Label: m.Label, Level: level,
			Extra: extra, Codes: all, Held: heldInPkg,
		})
	}
	return out
}

func actionOf(code string) string {
	i := strings.LastIndex(code, ":")
	if i < 0 {
		return ""
	}
	return code[i+1:]
}

func union(sets ...map[string]struct{}) map[string]struct{} {
	out := map[string]struct{}{}
	for _, s := range sets {
		for k := range s {
			out[k] = struct{}{}
		}
	}
	return out
}

func intersects(has map[string]struct{}, set map[string]struct{}) bool {
	for k := range set {
		if _, ok := has[k]; ok {
			return true
		}
	}
	return false
}

func roleNames(roles []RoleBrief) []string {
	out := make([]string, 0, len(roles))
	for _, r := range roles {
		out = append(out, r.Name)
	}
	return out
}

func beforeSnapshot(u *UserView) map[string]any {
	if u == nil {
		return nil
	}
	return map[string]any{
		"username": u.Username, "displayName": u.DisplayName,
		"isActive": u.IsActive, "roles": roleNames(u.Roles),
	}
}

func mineSnapshot(m *MineView) map[string]any {
	if m == nil {
		return nil
	}
	return map[string]any{
		"crsId": m.CurrentCrsID, "vdatumId": m.VdatumID, "unitSchemeId": m.UnitSchemeID,
		"originX": m.OriginX, "originY": m.OriginY, "originZ": m.OriginZ,
	}
}

// asInternal 把未知错误收成 10999：repo 的 pq 错误直接透给前端只是噪音。
func asInternal(err error) error {
	if err == nil {
		return nil
	}
	var e *errs.Error
	if errors.As(err, &e) {
		return e
	}
	return errs.New(errs.CodeInternal, "服务器内部错误").Wrap(err)
}

// errUserNotFound 用户不存在给 10001/400 而不是 404：这是"你选的那个人已经不在了"，
// 前端要做的是刷新列表，不是跳错误页。
func errUserNotFound() error {
	return errs.New(errs.CodeBadParam, "用户不存在或已被删除")
}

func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	// 不 import lib/pq 判定 *pq.Error：唯一索引冲突的文案里带 23505，
	// 而这里只要"是不是重复"这一个布尔，字符串匹配足够且不引入驱动依赖。
	s := err.Error()
	return strings.Contains(s, "23505") || strings.Contains(s, "duplicate key")
}
