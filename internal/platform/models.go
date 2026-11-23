// Package platform 平台模块（M7）：认证、用户角色、矿山授权、审计、任务、文件、通知、字典。
//
// 结构体与 migrations/0001_platform.up.sql 一一对应，字段名不得随意增删：
// 迁移是唯一事实来源，代码只做映射。
package platform

import "time"

// SysTenant 租户（顶层隔离）。
type SysTenant struct {
	ID           int64      `gorm:"column:id;primaryKey" json:"id"`
	Code         string     `gorm:"column:code" json:"code"`
	Name         string     `gorm:"column:name" json:"name"`
	ContactName  *string    `gorm:"column:contact_name" json:"contactName"`
	ContactPhone *string    `gorm:"column:contact_phone" json:"contactPhone"`
	IsActive     bool       `gorm:"column:is_active" json:"isActive"`
	CreatedAt    time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt    time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy    int64      `gorm:"column:created_by" json:"-"`
	UpdatedBy    int64      `gorm:"column:updated_by" json:"-"`
	DeletedAt    *time.Time `gorm:"column:deleted_at" json:"-"`
	Version      int        `gorm:"column:version" json:"version"`
	Remark       *string    `gorm:"column:remark" json:"remark"`
}

func (SysTenant) TableName() string { return "sys_tenant" }

// SysMine 矿山主数据。坐标原点偏移用于把绝对坐标压到局部坐标系（避免 float64 精度损失）。
type SysMine struct {
	ID             int64      `gorm:"column:id;primaryKey" json:"id"`
	TenantID       int64      `gorm:"column:tenant_id" json:"tenantId"`
	Code           string     `gorm:"column:code" json:"code"`
	Name           string     `gorm:"column:name" json:"name"`
	MineralType    string     `gorm:"column:mineral_type" json:"mineralType"`
	MiningRightNo  *string    `gorm:"column:mining_right_no" json:"miningRightNo"`
	MiningMode     string     `gorm:"column:mining_mode" json:"miningMode"`
	DesignCapacity *float64   `gorm:"column:design_capacity" json:"designCapacity"`
	OriginX        float64    `gorm:"column:origin_x" json:"originX"`
	OriginY        float64    `gorm:"column:origin_y" json:"originY"`
	OriginZ        float64    `gorm:"column:origin_z" json:"originZ"`
	CurrentCrsID   *int64     `gorm:"column:current_crs_id" json:"currentCrsId"`
	VdatumID       *int64     `gorm:"column:vdatum_id" json:"vdatumId"`
	UnitSchemeID   *int64     `gorm:"column:unit_scheme_id" json:"unitSchemeId"`
	IsActive       bool       `gorm:"column:is_active" json:"isActive"`
	CreatedAt      time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt      time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy      int64      `gorm:"column:created_by" json:"-"`
	UpdatedBy      int64      `gorm:"column:updated_by" json:"-"`
	DeletedAt      *time.Time `gorm:"column:deleted_at" json:"-"`
	Version        int        `gorm:"column:version" json:"version"`
	Remark         *string    `gorm:"column:remark" json:"remark"`
}

func (SysMine) TableName() string { return "sys_mine" }

// SysUser 用户表。
type SysUser struct {
	ID                 int64      `gorm:"column:id;primaryKey" json:"id"`
	TenantID           int64      `gorm:"column:tenant_id" json:"tenantId"`
	Username           string     `gorm:"column:username" json:"username"`
	DisplayName        string     `gorm:"column:display_name" json:"displayName"`
	PasswordHash       string     `gorm:"column:password_hash" json:"-"`
	Phone              *string    `gorm:"column:phone" json:"phone"`
	Email              *string    `gorm:"column:email" json:"email"`
	TokenVersion       int64      `gorm:"column:token_version" json:"-"`
	LoginFailCount     int        `gorm:"column:login_fail_count" json:"-"`
	LockedUntil        *time.Time `gorm:"column:locked_until" json:"-"`
	MustChangePassword bool       `gorm:"column:must_change_password" json:"mustChangePassword"`
	// RefreshJTI 当前有效 refresh 的 jti（单端登录：后登录覆盖前者，登出/改密清空）
	RefreshJTI *string `gorm:"column:refresh_jti" json:"-"`
	// RefreshExpiresAt refresh 到期时间（与 JWT exp 双保险）
	RefreshExpiresAt *time.Time `gorm:"column:refresh_expires_at" json:"-"`
	// PasswordChangedAt 改密时间：iat 早于此值的 token 一律失效（10.4.1）
	PasswordChangedAt *time.Time `gorm:"column:password_changed_at" json:"-"`
	IsActive          bool       `gorm:"column:is_active" json:"isActive"`
	CreatedAt         time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt         time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy         int64      `gorm:"column:created_by" json:"-"`
	UpdatedBy         int64      `gorm:"column:updated_by" json:"-"`
	DeletedAt         *time.Time `gorm:"column:deleted_at" json:"-"`
	Version           int        `gorm:"column:version" json:"version"`
}

func (SysUser) TableName() string { return "sys_user" }

// SysRole 角色表。六个内置角色见 0009_seed。
type SysRole struct {
	ID        int64      `gorm:"column:id;primaryKey" json:"id"`
	Code      string     `gorm:"column:code" json:"code"`
	Name      string     `gorm:"column:name" json:"name"`
	IsBuiltin bool       `gorm:"column:is_builtin" json:"isBuiltin"`
	SortNo    int        `gorm:"column:sort_no" json:"sortNo"`
	CreatedAt time.Time  `gorm:"column:created_at" json:"createdAt"`
	CreatedBy int64      `gorm:"column:created_by" json:"-"`
	DeletedAt *time.Time `gorm:"column:deleted_at" json:"-"`
}

func (SysRole) TableName() string { return "sys_role" }

// SysUserRole 用户-角色关联。
type SysUserRole struct {
	ID        int64     `gorm:"column:id;primaryKey" json:"id"`
	UserID    int64     `gorm:"column:user_id" json:"userId"`
	RoleID    int64     `gorm:"column:role_id" json:"roleId"`
	CreatedAt time.Time `gorm:"column:created_at" json:"createdAt"`
}

func (SysUserRole) TableName() string { return "sys_user_role" }

// SysRolePermission 角色-权限码。perm_code 形如 module:resource:action。
type SysRolePermission struct {
	ID        int64     `gorm:"column:id;primaryKey" json:"id"`
	RoleID    int64     `gorm:"column:role_id" json:"roleId"`
	PermCode  string    `gorm:"column:perm_code" json:"permCode"`
	CreatedAt time.Time `gorm:"column:created_at" json:"createdAt"`
}

func (SysRolePermission) TableName() string { return "sys_role_permission" }

// SysMineMember 矿山/项目授权。mine_id 恒等于请求上下文里的矿山，scope_type=project 时再细分。
type SysMineMember struct {
	ID        int64      `gorm:"column:id;primaryKey" json:"id"`
	TenantID  int64      `gorm:"column:tenant_id" json:"tenantId"`
	MineID    int64      `gorm:"column:mine_id" json:"mineId"`
	UserID    int64      `gorm:"column:user_id" json:"userId"`
	ScopeType string     `gorm:"column:scope_type" json:"scopeType"`
	ScopeID   int64      `gorm:"column:scope_id" json:"scopeId"`
	IsActive  bool       `gorm:"column:is_active" json:"isActive"`
	CreatedAt time.Time  `gorm:"column:created_at" json:"createdAt"`
	CreatedBy int64      `gorm:"column:created_by" json:"-"`
	DeletedAt *time.Time `gorm:"column:deleted_at" json:"-"`
}

func (SysMineMember) TableName() string { return "sys_mine_member" }

// SysSetting 系统参数（业务口径运行时可变项；与配置文件分工见 2.7.3）。
type SysSetting struct {
	ID        int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID    *int64    `gorm:"column:mine_id" json:"mineId"`
	Key       string    `gorm:"column:key" json:"key"`
	Value     string    `gorm:"column:value;type:jsonb" json:"value"`
	ValueType string    `gorm:"column:value_type" json:"valueType"`
	Note      *string   `gorm:"column:note" json:"note"`
	UpdatedAt time.Time `gorm:"column:updated_at" json:"updatedAt"`
	UpdatedBy int64     `gorm:"column:updated_by" json:"-"`
}

func (SysSetting) TableName() string { return "sys_setting" }
