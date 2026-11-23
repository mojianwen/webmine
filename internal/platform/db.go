// Package platform 数据库连接与种子初始化。
//
// 依据《webMine 系统概要设计说明书》第 5 章 / 2.7.3：
//   - 连接池参数、慢查询阈值来自配置（db.maxOpen / db.maxIdle / db.slowThresholdMS）。
//   - 表结构由 golang-migrate 管理（见 migrate.go），启动只校验版本，不自动迁移。
//   - 静态种子（六个角色、70 权限码、字典、系统参数）由迁移 0009_seed 写入；
//     Seed 只写「环境相关」的数据：租户、示范矿山、管理员账号与授权。
package platform

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// DBConfig 数据库连接参数。
type DBConfig struct {
	DSN             string // 完整连接串，例如 postgres://user:pwd@host:5432/webmine?sslmode=disable
	MaxOpen         int    // 连接池上限
	MaxIdle         int    // 空闲连接数
	SlowThresholdMS int    // 慢查询阈值（毫秒）
}

// OpenDB 建立 GORM 连接并 Ping。
func OpenDB(cfg DBConfig) (*gorm.DB, error) {
	if cfg.SlowThresholdMS <= 0 {
		cfg.SlowThresholdMS = 500
	}
	gormLog := logger.New(log.New(os.Stdout, "", log.LstdFlags), logger.Config{
		SlowThreshold:             time.Duration(cfg.SlowThresholdMS) * time.Millisecond,
		LogLevel:                  logger.Warn,
		IgnoreRecordNotFoundError: true,
		Colorful:                  false,
	})

	db, err := gorm.Open(postgres.Open(cfg.DSN), &gorm.Config{Logger: gormLog})
	if err != nil {
		return nil, err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	if cfg.MaxOpen > 0 {
		sqlDB.SetMaxOpenConns(cfg.MaxOpen)
	}
	if cfg.MaxIdle > 0 {
		sqlDB.SetMaxIdleConns(cfg.MaxIdle)
	}
	sqlDB.SetConnMaxLifetime(time.Hour)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	return db, nil
}

// SeedCredentials 首次初始化写入的管理员账号。
type SeedCredentials struct {
	TenantCode string
	MineCode   string
	Username   string
	Password   string
}

// DefaultSeedCredentials 本地开发默认凭据。生产由部署脚本通过环境变量覆盖。
func DefaultSeedCredentials() SeedCredentials {
	u := os.Getenv("WEBMINE_SEED_USER")
	if u == "" {
		u = "admin"
	}
	p := os.Getenv("WEBMINE_SEED_PASSWORD")
	if p == "" {
		p = "Admin@123456"
	}
	return SeedCredentials{TenantCode: "daoyun", MineCode: "DEMO", Username: u, Password: p}
}

// Seed 幂等写入环境相关数据：租户、示范矿山、管理员账号、角色绑定、矿山授权。
//
// 由 webmine-cli seed 调用；不在服务启动时执行——启动期写数据会让「重启」变成一次隐式写入。
// 前置条件：migrations 已跑到 0009（六个内置角色与权限码在那里）。
func Seed(db *gorm.DB, cred SeedCredentials) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 1. 默认租户（按 code 幂等）
		var tenant SysTenant
		err := tx.Where("code = ?", cred.TenantCode).First(&tenant).Error
		if err == gorm.ErrRecordNotFound {
			tenant = SysTenant{Code: cred.TenantCode, Name: "天河道云（北京）科技有限公司", IsActive: true, Version: 1}
			if err := tx.Create(&tenant).Error; err != nil {
				return fmt.Errorf("创建租户失败: %w", err)
			}
		} else if err != nil {
			return err
		}

		// 2. 示范矿山（mineral_type / mining_mode 为 NOT NULL）
		var mine SysMine
		err = tx.Where("tenant_id = ? AND code = ?", tenant.ID, cred.MineCode).First(&mine).Error
		if err == gorm.ErrRecordNotFound {
			mine = SysMine{
				TenantID:    tenant.ID,
				Code:        cred.MineCode,
				Name:        "演示矿山",
				MineralType: "coal",
				MiningMode:  "underground",
				IsActive:    true,
				Version:     1,
			}
			if err := tx.Create(&mine).Error; err != nil {
				return fmt.Errorf("创建矿山失败: %w", err)
			}
		} else if err != nil {
			return err
		}

		// 3. 管理员账号（密码策略：≥10 位、字母与数字）
		var user SysUser
		err = tx.Where("tenant_id = ? AND username = ?", tenant.ID, cred.Username).First(&user).Error
		if err == gorm.ErrRecordNotFound {
			hash, herr := HashPassword(cred.Password)
			if herr != nil {
				return herr
			}
			now := time.Now().Truncate(time.Second)
			user = SysUser{
				TenantID:          tenant.ID,
				Username:          cred.Username,
				DisplayName:       "系统管理员",
				PasswordHash:      hash,
				TokenVersion:      1,
				PasswordChangedAt: &now,
				// 首次登录强制改密由「用户管理」页在 M1 实现；此刻置 false 避免卡住本地演示
				MustChangePassword: false,
				IsActive:           true,
				Version:            1,
			}
			if err := tx.Create(&user).Error; err != nil {
				return fmt.Errorf("创建管理员失败: %w", err)
			}
		} else if err != nil {
			return err
		}

		// 4. 绑定内置管理员角色（角色由 0009_seed 写入）
		var adminRole SysRole
		if err := tx.Where("code = ?", "R-ADM").First(&adminRole).Error; err != nil {
			return fmt.Errorf("未找到内置角色 R-ADM，请先执行 migrate up: %w", err)
		}
		if err := tx.Where("user_id = ? AND role_id = ?", user.ID, adminRole.ID).
			FirstOrCreate(&SysUserRole{UserID: user.ID, RoleID: adminRole.ID}).Error; err != nil {
			return err
		}

		// 5. 矿山授权（mine_id 与 scope_id 必须同时指向该矿山）
		if err := tx.Where("user_id = ? AND scope_type = ? AND scope_id = ?", user.ID, "mine", mine.ID).
			FirstOrCreate(&SysMineMember{
				TenantID:  tenant.ID,
				MineID:    mine.ID,
				UserID:    user.ID,
				ScopeType: "mine",
				ScopeID:   mine.ID,
				IsActive:  true,
			}).Error; err != nil {
			return err
		}

		return nil
	})
}
