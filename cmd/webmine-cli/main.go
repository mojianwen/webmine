// Package main webMine 运维 CLI：迁移、种子、自检。
//
// 依据《webMine 系统概要设计说明书》2.7.1（cmd/webmine-cli：migrate / seed / 健康自检）：
//
//	webmine-cli migrate up            执行全部未应用迁移
//	webmine-cli migrate down [N]      回滚 N 步（缺省回滚全部）
//	webmine-cli migrate version       查看当前版本与 dirty 状态
//	webmine-cli migrate force <N>     强制置版本（仅人工确认结构后使用）
//	webmine-cli seed                  幂等写入种子数据（角色/权限码/演示账号）
//	webmine-cli doctor                启动前自检：配置、连通性、版本、种子
package main

import (
	"fmt"
	"os"
	"strconv"

	"github.com/daoyuntech/webmine/internal/config"
	"github.com/daoyuntech/webmine/internal/platform"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "migrate":
		err = runMigrate(os.Args[2:])
	case "seed":
		err = runSeed()
	case "doctor":
		err = runDoctor()
	case "-h", "--help", "help":
		usage()
		return
	default:
		err = fmt.Errorf("未知命令 %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "[webmine-cli] %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `webMine 运维 CLI

用法：
  webmine-cli migrate up            执行全部未应用迁移
  webmine-cli migrate down [N]      回滚 N 步（缺省全部）
  webmine-cli migrate version       查看当前版本
  webmine-cli migrate force <N>     强制置版本（危险，仅人工修复 dirty 时用）
  webmine-cli seed                  幂等写入种子数据
  webmine-cli doctor                启动前自检

环境变量：
  WEBMINE_CONFIG_DIR        配置文件目录（默认 .）
  WEBMINE_MIGRATIONS_DIR    迁移目录（默认 ./migrations）
  WEBMINE_DB_DSN            数据库连接串（覆盖配置文件）
`)
}

func loadConfig() (*config.Config, string, error) {
	cfgDir := envOr("WEBMINE_CONFIG_DIR", ".")
	cfg, err := config.Load(cfgDir)
	if err != nil {
		return nil, "", err
	}
	return cfg, envOr("WEBMINE_MIGRATIONS_DIR", "./migrations"), nil
}

func runMigrate(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("缺少子命令：up | down | version | force")
	}
	cfg, migDir, err := loadConfig()
	if err != nil {
		return err
	}
	switch args[0] {
	case "up":
		version, applied, err := platform.MigrateUp(migDir, cfg.DB.DSN)
		if err != nil {
			return err
		}
		if applied {
			fmt.Printf("[webmine-cli] 迁移完成，当前版本 %d（代码要求 %d）\n", version, platform.RequiredSchemaVersion)
		} else {
			fmt.Printf("[webmine-cli] 无待执行迁移，当前版本 %d\n", version)
		}
		return nil

	case "down":
		steps := 0
		if len(args) > 1 {
			n, perr := strconv.Atoi(args[1])
			if perr != nil || n < 1 {
				return fmt.Errorf("回滚步数必须是正整数：%q", args[1])
			}
			steps = n
		}
		version, err := platform.MigrateDown(migDir, cfg.DB.DSN, steps)
		if err != nil {
			return err
		}
		fmt.Printf("[webmine-cli] 回滚完成，当前版本 %d\n", version)
		return nil

	case "version":
		version, dirty, err := platform.MigrateVersion(migDir, cfg.DB.DSN)
		if err != nil {
			return err
		}
		state := "clean"
		if dirty {
			state = "DIRTY（需人工修复）"
		}
		fmt.Printf("[webmine-cli] 当前版本 %d（代码要求 %d），状态 %s\n", version, platform.RequiredSchemaVersion, state)
		return nil

	case "force":
		if len(args) < 2 {
			return fmt.Errorf("force 需要版本号：webmine-cli migrate force 1")
		}
		v, perr := strconv.Atoi(args[1])
		if perr != nil || v < 0 {
			return fmt.Errorf("版本号非法：%q", args[1])
		}
		if err := platform.MigrateForce(migDir, cfg.DB.DSN, v); err != nil {
			return err
		}
		fmt.Printf("[webmine-cli] 版本已强制置为 %d（dirty 已清除）\n", v)
		return nil

	default:
		return fmt.Errorf("未知迁移子命令 %q", args[0])
	}
}

func runSeed() error {
	cfg, _, err := loadConfig()
	if err != nil {
		return err
	}
	db, err := platform.OpenDB(platform.DBConfig{
		DSN: cfg.DB.DSN, MaxOpen: cfg.DB.MaxOpen, MaxIdle: cfg.DB.MaxIdle,
		SlowThresholdMS: cfg.DB.SlowThresholdMS,
	})
	if err != nil {
		return err
	}
	if err := platform.Seed(db, platform.DefaultSeedCredentials()); err != nil {
		return fmt.Errorf("写入种子数据失败: %w", err)
	}
	fmt.Println("[webmine-cli] 环境种子写入完成：租户 / 示范矿山 / 管理员账号 / 授权（幂等，可重复执行）")
	return nil
}

// runDoctor 启动前自检（对应 2.7.3 启动流程前 4 步）。
func runDoctor() error {
	cfg, migDir, err := loadConfig()
	if err != nil {
		return err
	}
	fmt.Printf("[1/4] 配置校验通过：env=%s port=%d db.maxOpen=%d secret 长度=%d\n",
		cfg.App.Env, cfg.Server.Port, cfg.DB.MaxOpen, len(cfg.Auth.Secret))

	db, err := platform.OpenDB(platform.DBConfig{
		DSN: cfg.DB.DSN, MaxOpen: cfg.DB.MaxOpen, MaxIdle: cfg.DB.MaxIdle,
		SlowThresholdMS: cfg.DB.SlowThresholdMS,
	})
	if err != nil {
		return fmt.Errorf("数据库连接失败: %w", err)
	}
	fmt.Println("[2/4] 数据库连接通过")

	version, dirty, err := platform.MigrateVersion(migDir, cfg.DB.DSN)
	if err != nil {
		return fmt.Errorf("读取 schema 版本失败: %w", err)
	}
	if err := platform.EnsureSchemaVersion(migDir, cfg.DB.DSN, platform.RequiredSchemaVersion); err != nil {
		return fmt.Errorf("schema 版本自检未通过: %w", err)
	}
	fmt.Printf("[3/4] schema 版本通过：%d（dirty=%v）\n", version, dirty)

	var users, roles, perms, mines int64
	db.Raw("SELECT count(1) FROM sys_user").Scan(&users)
	db.Raw("SELECT count(1) FROM sys_role").Scan(&roles)
	db.Raw("SELECT count(1) FROM sys_role_permission").Scan(&perms)
	db.Raw("SELECT count(1) FROM sys_mine_member").Scan(&mines)
	if users == 0 {
		return fmt.Errorf("种子数据缺失（sys_user 为空），请执行 webmine-cli seed")
	}
	fmt.Printf("[4/4] 种子数据就绪：用户 %d / 角色 %d / 权限码 %d / 矿山授权 %d\n", users, roles, perms, mines)
	fmt.Println("[webmine-cli] doctor 全部通过")
	return nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
