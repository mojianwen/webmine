// M7-1 用户、角色与矿山授权（PG-16）的视图与入参。
//
// 依据《webMine 系统概要设计说明书》7.2.1（API-007~016）：
//   - 用户/角色是**租户级**资源（sys_user 无 mine_id），所以这些接口挂在
//     authed 组而不是 mined 组——管理员新建的账号还没授权任何矿山，
//     却必须先选一个矿山才能建人，这不合理。
//   - 矿山授权（/mines/{id}/members）路径自带 mineId，同样不走 RequireMine：
//     R-ADM 是系统管理员，不该要求他先把自己加成每个矿的成员才管得动授权。
package platform

import "time"

// RoleBrief 角色摘要（用户列表行内带一份，省得前端再发 N 次请求）。
type RoleBrief struct {
	ID   int64  `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
}

// MineBrief 矿山摘要（用户能进哪几个矿）。
type MineBrief struct {
	ID   int64  `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
}

// UserView 用户视图。
//
// 为什么不带 password_hash / token_version / refresh_jti：这三样前端永远用不到，
// 放进视图早晚会有人"顺手"缓存到 localStorage。少一个字段，少一类事故。
type UserView struct {
	ID          int64   `json:"id"`
	Username    string  `json:"username"`
	DisplayName string  `json:"displayName"`
	Phone       *string `json:"phone"`
	Email       *string `json:"email"`
	IsActive    bool    `json:"isActive"`
	// MustChangePassword：新建或重置密码后为 true，首次登录必须改密。
	MustChangePassword bool        `json:"mustChangePassword"`
	Roles              []RoleBrief `json:"roles"`
	Mines              []MineBrief `json:"mines"`
	CreatedAt          time.Time   `json:"createdAt"`
	Version            int         `json:"version"`
}

// UserQuery 用户列表查询。
type UserQuery struct {
	// Keyword 匹配用户名或姓名（ILIKE，前缀+包含都走一条 SQL）。
	Keyword string
	// RoleCode 按角色过滤（"哪些人是测量主管"）。
	RoleCode string
	// MineID 按矿山过滤（"这个矿都有谁能进"）。
	MineID int64
	// ActiveOnly 只看启用的（默认 false：停用的人必须还看得见，否则没法重新启用）。
	ActiveOnly bool
	Page       int
	Size       int
}

// UserListResult 用户列表。
//
// 带 total：用户列表要显示"共 N 人"，且卡片式界面翻页靠它算页数。
// 业务数据的大列表才用键集分页（无 total），几十号人的账号表用不上。
type UserListResult struct {
	Items []UserView `json:"items"`
	Total int64      `json:"total"`
	Page  int        `json:"page"`
	Size  int        `json:"size"`
}

// UserCreateInput 新建用户（API-008）。
type UserCreateInput struct {
	Username    string  `json:"username"`
	DisplayName string  `json:"displayName"`
	Password    string  `json:"password"`
	Phone       *string `json:"phone"`
	Email       *string `json:"email"`
	RoleIDs     []int64 `json:"roleIds"`
	// MineIDs 建账号时同步授权矿山（一步建完就能用，不用再去授权页点一次）。
	MineIDs []int64 `json:"mineIds"`
}

// UserUpdateInput 改用户（API-009）。
//
// PATCH 的语义在这里定成「提交的就是最终值」：前端编辑弹窗永远发全量，
// nil 表示清空该字段。为什么不做「字段缺失=不改」——那需要 map[string]any
// 或 **string 才能区分 null 与缺失，换来的只是省几个字符，却让
// "清空手机号"变成必须发明一个特殊值才能表达。一期的唯一调用方是弹窗，全量语义够用。
type UserUpdateInput struct {
	ID          int64   `json:"id"`
	DisplayName *string `json:"displayName"`
	Phone       *string `json:"phone"`
	Email       *string `json:"email"`
	IsActive    *bool   `json:"isActive"`
	// NewPassword 非空即重置密码：换哈希 + must_change_password=true + token_version+1。
	NewPassword string `json:"newPassword"`
	Version     int    `json:"version"`
}

// RoleIDsInput 覆盖式设置用户角色（API-010）。
//
// 为什么是"覆盖"而不是"增删"：增删两个接口必然出现"删了又加回来"的中间态，
// 而角色变更会踢人下线（token_version+1）——中间态等于把人踢下线两次。
type RoleIDsInput struct {
	RoleIDs []int64 `json:"roleIds"`
}

// PkgMeta 能力包（权限矩阵的一行表头）。
type PkgMeta struct {
	Pkg   string `json:"pkg"`
	Label string `json:"label"`
}

// PkgView 某角色在某能力包下的档位。
//
// 档位反解而不是让前端自己算：前端算一份、后端 seed 一份、设计文档再一份，
// 三份必然漂移。这里一次算清，前端只负责画。
type PkgView struct {
	Pkg   string `json:"pkg"`
	Label string `json:"label"`
	// Level ∈ C(可编辑) / R(只读) / A(可审批) / none(无权限)
	Level string `json:"level"`
	// Extra 超出档位标准集合的码（例：R-SUR 的 output:drawing:export 是
	// 0026 单独授的特权，不在 F 包"可编辑"的标准集合里）。
	// 显式露出来而不是藏起来——这些恰恰是最需要被看见的授权。
	Extra []string `json:"extra"`
	// Codes 该包下的权限码全集（前端展开明细时勾选用）。
	Codes []string `json:"codes"`
	// Held 该角色在该包实际持有的码。
	Held []string `json:"held"`
}

// RoleView 角色视图（含权限矩阵）。
type RoleView struct {
	ID          int64     `json:"id"`
	Code        string    `json:"code"`
	Name        string    `json:"name"`
	IsBuiltin   bool      `json:"isBuiltin"`
	SortNo      int       `json:"sortNo"`
	UserCount   int       `json:"userCount"`
	Permissions []string  `json:"permissions"`
	Packages    []PkgView `json:"packages"`
}

// RoleListResult 角色列表 + 能力包顺序。
//
// Packages 由服务端给（而不是前端硬编码 7 个包名）：包的中文名只该有一处，
// 前端再抄一遍，改名时必然漏。
type RoleListResult struct {
	Items    []RoleView `json:"items"`
	Packages []PkgMeta  `json:"packages"`
}

// PermCodesInput 设置角色权限码集合（API-012）。
type PermCodesInput struct {
	Permissions []string `json:"permissions"`
}

// MineView 矿山视图（切换器 + PG-16 矿山配置）。
type MineView struct {
	ID           int64   `json:"id"`
	Code         string  `json:"code"`
	Name         string  `json:"name"`
	MineralType  string  `json:"mineralType"`
	MiningMode   string  `json:"miningMode"`
	OriginX      float64 `json:"originX"`
	OriginY      float64 `json:"originY"`
	OriginZ      float64 `json:"originZ"`
	CurrentCrsID *int64  `json:"currentCrsId"`
	VdatumID     *int64  `json:"vdatumId"`
	UnitSchemeID *int64  `json:"unitSchemeId"`
	// 三个摘要名：切换器下拉里要显示"CGCS2000 3度带"而不是 "id=3"。
	CrsName        string `json:"crsName"`
	VdatumName     string `json:"vdatumName"`
	UnitSchemeName string `json:"unitSchemeName"`
	IsActive       bool   `json:"isActive"`
	Version        int    `json:"version"`
}

// MineUpdateInput 改矿山（API-013）。指针字段表示"本次提交的最终值"。
type MineUpdateInput struct {
	ID           int64    `json:"id"`
	CurrentCrsID *int64   `json:"currentCrsId"`
	VdatumID     *int64   `json:"vdatumId"`
	UnitSchemeID *int64   `json:"unitSchemeId"`
	OriginX      *float64 `json:"originX"`
	OriginY      *float64 `json:"originY"`
	OriginZ      *float64 `json:"originZ"`
	Version      int      `json:"version"`
}

// MemberView 矿山授权条目。
type MemberView struct {
	UserID      int64  `json:"userId"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	// ScopeType ∈ mine / project。mine 表示整矿可进；project 是矿内再细分。
	ScopeType string `json:"scopeType"`
	ScopeID   int64  `json:"scopeId"`
	// ScopeName 项目名（scope_type=project 时有值，前端不用再查一次）。
	ScopeName string    `json:"scopeName"`
	IsActive  bool      `json:"isActive"`
	Roles     []string  `json:"roles"`
	CreatedAt time.Time `json:"createdAt"`
}

// MemberAddInput 授权（API-015）。
type MemberAddInput struct {
	UserID int64 `json:"userId"`
	// ScopeType 缺省 mine。
	ScopeType string `json:"scopeType"`
	// ScopeID 缺省时按 scopeType 推导（mine → mineId，project → 必填）。
	ScopeID int64 `json:"scopeId"`
}
