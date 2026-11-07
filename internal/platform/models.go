// Package platform 平台模块（M7）：认证、用户角色、矿山授权、审计、任务、文件、通知、字典。
package platform

import "time"

// SysTenant 租户（顶层隔离）。
type SysTenant struct {
	ID        int64      `gorm:"column:id;primaryKey" json:"id"`
	Code      string     `gorm:"column:code" json:"code"`
	Name      string     `gorm:"column:name" json:"name"`
	Status    int16      `gorm:"column:status" json:"status"`
	CreatedAt time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	DeletedAt *time.Time `gorm:"column:deleted_at" json:"-"`
	Version   int        `gorm:"column:version" json:"version"`
}

func (SysTenant) TableName() string { return "sys_tenant" }

// SysMine 矿山主数据。
type SysMine struct {
	ID        int64      `gorm:"column:id;primaryKey" json:"id"`
	TenantID  int64      `gorm:"column:tenant_id" json:"tenantId"`
	Code      string     `gorm:"column:code" json:"code"`
	Name      string     `gorm:"column:name" json:"name"`
	OriginX   float64    `gorm:"column:origin_x" json:"originX"`
	OriginY   float64    `gorm:"column:origin_y" json:"originY"`
	OriginE   float64    `gorm:"column:origin_e" json:"originE"`
	OriginN   float64    `gorm:"column:origin_n" json:"originN"`
	CreatedAt time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	DeletedAt *time.Time `gorm:"column:deleted_at" json:"-"`
	Version   int        `gorm:"column:version" json:"version"`
}

func (SysMine) TableName() string { return "sys_mine" }

// SysUser 用户表。
type SysUser struct {
	ID                 int64      `gorm:"column:id;primaryKey" json:"id"`
	TenantID           int64      `gorm:"column:tenant_id" json:"tenantId"`
	Username           string     `gorm:"column:username" json:"username"`
	DisplayName        string     `gorm:"column:display_name" json:"displayName"`
	PasswordHash       string     `gorm:"column:password_hash" json:"-"`
	TokenVersion       int64      `gorm:"column:token_version" json:"tokenVersion"`
	LoginFailCount     int        `gorm:"column:login_fail_count" json:"-"`
	LockedUntil        *time.Time `gorm:"column:locked_until" json:"-"`
	MustChangePassword bool       `gorm:"column:must_change_password" json:"mustChangePassword"`
	Status             int16      `gorm:"column:status" json:"status"`
	CreatedAt          time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt          time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	DeletedAt          *time.Time `gorm:"column:deleted_at" json:"-"`
	Version            int        `gorm:"column:version" json:"version"`
}

func (SysUser) TableName() string { return "sys_user" }

// SysRole 角色表。
type SysRole struct {
	ID          int64      `gorm:"column:id;primaryKey" json:"id"`
	Code        string     `gorm:"column:code" json:"code"`
	Name        string     `gorm:"column:name" json:"name"`
	Description string     `gorm:"column:description" json:"description"`
	CreatedAt   time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt   time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	DeletedAt   *time.Time `gorm:"column:deleted_at" json:"-"`
	Version     int        `gorm:"column:version" json:"version"`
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

// SysRolePermission 角色-权限码。
type SysRolePermission struct {
	ID        int64     `gorm:"column:id;primaryKey" json:"id"`
	RoleID    int64     `gorm:"column:role_id" json:"roleId"`
	PermCode  string    `gorm:"column:perm_code" json:"permCode"`
	CreatedAt time.Time `gorm:"column:created_at" json:"createdAt"`
}

func (SysRolePermission) TableName() string { return "sys_role_permission" }

// SysMineMember 矿山/项目授权。
type SysMineMember struct {
	ID        int64     `gorm:"column:id;primaryKey" json:"id"`
	TenantID  int64     `gorm:"column:tenant_id" json:"tenantId"`
	UserID    int64     `gorm:"column:user_id" json:"userId"`
	ScopeType string    `gorm:"column:scope_type" json:"scopeType"`
	ScopeID   int64     `gorm:"column:scope_id" json:"scopeId"`
	RoleID    *int64    `gorm:"column:role_id" json:"roleId"`
	CreatedAt time.Time `gorm:"column:created_at" json:"createdAt"`
}

func (SysMineMember) TableName() string { return "sys_mine_member" }
