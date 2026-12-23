// Package platform 数据库迁移（golang-migrate v4）。
//
// 依据《webMine 系统概要设计说明书》5.1：
//   - 迁移文件 migrations/NNNN_xxx.up.sql，一个文件一个事务，失败整体回滚。
//   - 版本记录在 schema_migrations（golang-migrate 自带），可 up/down/force。
//   - 服务启动**不自动迁移**，只校验 schema_version ≥ 代码要求（2.7.3 启动第 3 步）。
//
// 与旧实现的差别：旧版每次启动用 Glob 重放全部 *.up.sql，靠 IF NOT EXISTS 兜底，
// 没有版本表、没有 checksum、没有原子回滚，也无法回答「现场这套库到底是哪个版本」。
package platform

import (
	"errors"
	"fmt"
	"log"
	"os"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres" // 注册 postgres 驱动
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

// RequiredSchemaVersion 代码要求的最低库版本。
//
// 铁律：每新增一个 up 迁移文件，这里必须同步 +1，否则老库会被新代码带着跑。
//
//	0001_platform  平台与全局，15 张表
//	0002_project   项目与坐标系，9 张表 + 回补 sys_mine 外键
//	0003_geo       地质数据，18 张表
//	0004_reserve   圈矿与储量，16 张表
//	0005_surface   表面模型与算量，7 张表
//	0006_survey    地下测量，11 张表
//	0007_output    报表与出图，4 张表
//	0008_indexes   补充索引、分区/清理函数、视图与物化视图
//	0009_seed      六角色 / 70 权限码 / 字典 / 系统参数
//	0010_m1_seed   M1 种子（坐标系/基准/图层/单位）
//	0011_geo_topgrade_fixed  放开 ck_top_method，补 fixed（固定阈值法）
//	0012_res_segment_overlap_valid  矿段排他约束改为只约束 status='valid'（历史段不挡重新圈矿）
//	0013_res_chain_formula_block    计算链体积公式放行块段法的三条配对公式（A_h*Tv / A_v*Th / A_t*Tm）
//	0014_res_section_subdivided     断面法三处公式白名单放行 subdivided（分段梯形，ALG-12 分支④）
//	0015_res_compare_version       res_compare 补 version 列（API-118 的并发保护原来是个假值）
//	0016_res_reserve_perm          补 res:reserve:submit / publish 两个权限码（API-121/123 否则永久 403）
//	0017_res_seccalc_skipped      断面逐段明细放行 'skipped'（无矿段原来写空串，撞 CHECK 23514 导致整批 500）
//	0018_geo_import_lithology    补岩性分层表 + geo_sample_check.abs_error，映射目标表放开 lithology
//	0019_geo_survey_source       测斜点标注来源（实测/推算/设计）+ 南坪矿区独立工程坐标
//	0020_srf_pointset_csv        点集来源放开 csv（M4 第一批：Excel 另存的最常见形式）
//	0021_res_block_floor         块段底板高程与来源（B-06：无中段时三维棱柱无处落位）
//	0022_srf_balance_meta        srf_balance 补 params/is_valid（B-05：无失效标记则旧结果无法作废）
//	0023_survey_sfcgal           启用 postgis_sfcgal（M5-4：CG_Volume/CG_3DUnion 否则不存在）
//	0024_survey_solid_geom       实体几何落库 + 放宽 ck_exit_control + 出口判定阈值（M5-5）
//	0025_survey_grade_line       巷道派生来源列 + 腰线列宽/注释/坡向白名单（M5-6）
//	0026_output_drawing_export   出图导出权限 output:drawing:export 授 R-SUR（M6）
//	0027_output_report_export    报表导出权限 output:report:export 授 R-GEO（M6-2）
//	0028_platform_ops            sys_setting.version + 审计三索引 + notice/dict 权限码（M7-2）
const RequiredSchemaVersion uint = 29

// newMigrator 构造迁移器（iofs 源，避免 Windows 下 file:// 路径拼接问题）。
func newMigrator(dir, dsn string) (*migrate.Migrate, error) {
	if _, err := os.Stat(dir); err != nil {
		return nil, fmt.Errorf("迁移目录不可用 %s: %w", dir, err)
	}
	src, err := iofs.New(os.DirFS(dir), ".")
	if err != nil {
		return nil, fmt.Errorf("加载迁移目录 %s: %w", dir, err)
	}
	m, err := migrate.NewWithSourceInstance("iofs", src, dsn)
	if err != nil {
		return nil, fmt.Errorf("初始化迁移器: %w", err)
	}
	return m, nil
}

func closeMigrator(m *migrate.Migrate) {
	if srcErr, dbErr := m.Close(); srcErr != nil || dbErr != nil {
		log.Printf("[webmine][migrate] 关闭资源: src=%v db=%v", srcErr, dbErr)
	}
}

// MigrateUp 执行全部未应用的迁移，返回执行后的版本与「是否真的执行了」。
func MigrateUp(dir, dsn string) (uint, bool, error) {
	m, err := newMigrator(dir, dsn)
	if err != nil {
		return 0, false, err
	}
	defer closeMigrator(m)

	upErr := m.Up()
	if upErr != nil && !errors.Is(upErr, migrate.ErrNoChange) {
		return 0, false, fmt.Errorf("执行迁移失败: %w", upErr)
	}
	version, dirty, verr := m.Version()
	if verr != nil && !errors.Is(verr, migrate.ErrNilVersion) {
		return 0, false, fmt.Errorf("读取迁移版本失败: %w", verr)
	}
	if dirty {
		return version, !errors.Is(upErr, migrate.ErrNoChange),
			fmt.Errorf("迁移后数据库处于 dirty 状态（version=%d），请人工修复后 migrate force", version)
	}
	return version, !errors.Is(upErr, migrate.ErrNoChange), nil
}

// MigrateDown 回滚。steps<=0 表示回滚全部。
func MigrateDown(dir, dsn string, steps int) (uint, error) {
	m, err := newMigrator(dir, dsn)
	if err != nil {
		return 0, err
	}
	defer closeMigrator(m)

	var downErr error
	if steps <= 0 {
		downErr = m.Down()
	} else {
		downErr = m.Steps(-steps)
	}
	if downErr != nil && !errors.Is(downErr, migrate.ErrNoChange) {
		return 0, fmt.Errorf("回滚失败: %w", downErr)
	}
	version, dirty, verr := m.Version()
	if verr != nil && !errors.Is(verr, migrate.ErrNilVersion) {
		return 0, fmt.Errorf("读取迁移版本失败: %w", verr)
	}
	if dirty {
		return version, fmt.Errorf("回滚后数据库处于 dirty 状态（version=%d）", version)
	}
	return version, nil
}

// MigrateVersion 读取当前版本；未迁移过返回 (0, false, nil)。
func MigrateVersion(dir, dsn string) (uint, bool, error) {
	m, err := newMigrator(dir, dsn)
	if err != nil {
		return 0, false, err
	}
	defer closeMigrator(m)
	version, dirty, verr := m.Version()
	if errors.Is(verr, migrate.ErrNilVersion) {
		return 0, false, nil
	}
	if verr != nil {
		return 0, false, verr
	}
	return version, dirty, nil
}

// MigrateForce 把版本强制置为 v 并清除 dirty（仅在人工确认库结构后使用）。
func MigrateForce(dir, dsn string, v int) error {
	m, err := newMigrator(dir, dsn)
	if err != nil {
		return err
	}
	defer closeMigrator(m)
	if err := m.Force(v); err != nil {
		return fmt.Errorf("force %d 失败: %w", v, err)
	}
	return nil
}

// EnsureSchemaVersion 启动自检：库版本必须 ≥ 代码要求，且不处于 dirty。
func EnsureSchemaVersion(dir, dsn string, required uint) error {
	version, dirty, err := MigrateVersion(dir, dsn)
	if err != nil {
		if errors.Is(err, migrate.ErrNilVersion) {
			return fmt.Errorf("数据库尚未执行任何迁移，请先运行 `webmine-cli migrate up`")
		}
		return fmt.Errorf("读取 schema_version 失败（表结构未初始化？先运行 `webmine-cli migrate up`）: %w", err)
	}
	if version == 0 {
		return fmt.Errorf("数据库尚未执行任何迁移，请先运行 `webmine-cli migrate up`")
	}
	if dirty {
		return fmt.Errorf("数据库处于 dirty 状态（version=%d），请人工核对结构后执行 `webmine-cli migrate force %d`", version, version)
	}
	if version < required {
		return fmt.Errorf("数据库版本 %d 低于代码要求 %d，请执行 `webmine-cli migrate up`", version, required)
	}
	return nil
}
