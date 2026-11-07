// Package platform 数据库连接、迁移与种子初始化。
//
// 依据《webMine 系统概要设计说明书》第 5 章：
//   - PostgreSQL 16 + PostGIS，golang-migrate 管理迁移（骨架阶段：启动时按序执行 migrations/*.up.sql）。
//   - 种子数据（角色、权限码、演示账号）在迁移后幂等写入。
package platform

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// DBConfig 数据库连接配置。
type DBConfig struct {
	DSN string // 完整连接串，例如 postgres://postgres:123456@localhost:5432/webmine
}

// OpenDB 建立 GORM 连接并 Ping。
func OpenDB(cfg DBConfig) (*gorm.DB, error) {
	db, err := gorm.Open(postgres.Open(cfg.DSN), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Warn),
	})
	if err != nil {
		return nil, err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(20)
	sqlDB.SetMaxIdleConns(5)
	sqlDB.SetConnMaxLifetime(time.Hour)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	return db, nil
}

// Migrate 按序执行 migrations/*.up.sql（幂等：表用 IF NOT EXISTS，种子用 ON CONFLICT）。
func Migrate(db *gorm.DB, dir string) error {
	files, err := filepath.Glob(filepath.Join(dir, "*.up.sql"))
	if err != nil {
		return err
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return fmt.Errorf("read %s: %w", f, err)
		}
		log.Printf("[webmine][migrate] applying %s", filepath.Base(f))
		if err := db.Exec(string(raw)).Error; err != nil {
			return fmt.Errorf("apply %s: %w", f, err)
		}
	}
	return nil
}

// Seed 幂等写入种子数据：租户、矿山、角色、权限码、演示账号。
func Seed(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 1. 默认租户（按 code 幂等）
		var tenant SysTenant
		if err := tx.Where("code = ?", "daoyun").First(&tenant).Error; err == gorm.ErrRecordNotFound {
			tenant = SysTenant{Code: "daoyun", Name: "天河道云（北京）科技有限公司", Status: 1}
			if err := tx.Create(&tenant).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		}

		// 2. 默认矿山（按 code 幂等）
		var mine SysMine
		if err := tx.Where("tenant_id = ? AND code = ?", tenant.ID, "DEMO").First(&mine).Error; err == gorm.ErrRecordNotFound {
			mine = SysMine{TenantID: tenant.ID, Code: "DEMO", Name: "演示矿山"}
			if err := tx.Create(&mine).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		}

		// 3. 六个内置角色（按 code 幂等）
		roleSeeds := []SysRole{
			{Code: "R-ADMIN", Name: "系统管理员", Description: "平台级全量权限"},
			{Code: "R-GEO", Name: "地质工程师", Description: "地质数据建模与储量"},
			{Code: "R-SURVEY", Name: "测量工程师", Description: "测量与巷道"},
			{Code: "R-VIEWER", Name: "只读查看者", Description: "只读浏览"},
			{Code: "R-APPROVER", Name: "审批人", Description: "审批发布"},
			{Code: "R-MONITOR", Name: "安全监测员", Description: "安全监测查看"},
		}
		for _, rs := range roleSeeds {
			var role SysRole
			if err := tx.Where("code = ?", rs.Code).First(&role).Error; err == gorm.ErrRecordNotFound {
				if err := tx.Create(&rs).Error; err != nil {
					return err
				}
				role = rs
			} else if err != nil {
				return err
			}
		}

		// 4. 角色→权限码（一期权限码节选，覆盖登录/门户/监测/项目/地质/储量等）
		permMap := map[string][]string{
			"R-ADMIN": {
				"portal:view", "monitor:view",
				"project:read", "project:create", "project:update", "project:delete",
				"geo:read", "geo:write",
				"res:read", "res:run", "res:approve",
				"surface:read", "survey:read",
				"platform:mine:read", "platform:mine:write",
				"platform:user:read", "platform:user:write",
				"platform:role:read", "platform:role:write",
				"platform:task:read", "platform:audit:read",
			},
			"R-GEO":      {"portal:view", "monitor:view", "project:read", "geo:read", "geo:write", "res:read", "res:run"},
			"R-SURVEY":   {"portal:view", "monitor:view", "project:read", "survey:read", "surface:read"},
			"R-VIEWER":   {"portal:view", "monitor:view", "project:read", "geo:read", "res:read"},
			"R-APPROVER": {"portal:view", "monitor:view", "project:read", "res:read", "res:approve"},
			"R-MONITOR":  {"portal:view", "monitor:view"},
		}
		for roleCode, perms := range permMap {
			var role SysRole
			if err := tx.Where("code = ?", roleCode).First(&role).Error; err != nil {
				return err
			}
			for _, p := range perms {
				rp := SysRolePermission{RoleID: role.ID, PermCode: p}
				if err := tx.Where("role_id = ? AND perm_code = ?", role.ID, p).FirstOrCreate(&rp).Error; err != nil {
					return err
				}
			}
		}

		// 5. 演示账号 demo / 123456（argon2id，按 username 幂等）
		var demo SysUser
		err := tx.Where("tenant_id = ? AND username = ?", tenant.ID, "demo").First(&demo).Error
		if err == gorm.ErrRecordNotFound {
			hash, herr := HashPassword("123456")
			if herr != nil {
				return herr
			}
			demo = SysUser{
				TenantID: tenant.ID, Username: "demo", DisplayName: "老莫",
				PasswordHash: hash, TokenVersion: 1, Status: 1,
			}
			if err := tx.Create(&demo).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		}

		// 6. 绑定 demo 用户 → R-ADMIN 角色
		var adminRole SysRole
		if err := tx.Where("code = ?", "R-ADMIN").First(&adminRole).Error; err != nil {
			return err
		}
		if err := tx.Where("user_id = ? AND role_id = ?", demo.ID, adminRole.ID).
			FirstOrCreate(&SysUserRole{UserID: demo.ID, RoleID: adminRole.ID}).Error; err != nil {
			return err
		}

		// 7. 绑定 demo 用户 → 演示矿山（scope_type = mine）
		if err := tx.Where("user_id = ? AND scope_type = ? AND scope_id = ?", demo.ID, "mine", mine.ID).
			FirstOrCreate(&SysMineMember{UserID: demo.ID, TenantID: tenant.ID, ScopeType: "mine", ScopeID: mine.ID}).Error; err != nil {
			return err
		}

		return nil
	})
}
