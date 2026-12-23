package project

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/platform"
)

// openTestDB 连测试库。与 platform/migrate_integration_test.go 同一套门控：
//
//	WEBMINE_TEST_DSN=postgres://postgres:pwd@localhost:5432/webmine_test?sslmode=disable
//
// 两个硬要求：DSN 必须给、库名必须含 test——后者是防呆，避免把
// 现场库当成测试库跑（下面会 TRUNCATE + 写数据）。
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("WEBMINE_TEST_DSN"))
	if dsn == "" {
		t.Skip("未设置 WEBMINE_TEST_DSN，跳过 M1 集成测试")
	}
	if !strings.Contains(dsn, "test") {
		t.Fatalf("TEST_DSN 指向的库名不含 test，拒绝在此库上跑写操作：%s", dsn)
	}
	ensureSchema(t, dsn)
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("连测试库失败：%v", err)
	}
	return db
}

// ensureSchema 保证测试库已迁到代码要求的版本。
//
// 为什么要自己迁一次：同一台机器上 internal/platform 的迁移测试会把
// public schema DROP 掉再 down 到底，两个包共用一个测试库时，
// 「谁先跑」不应该决定另一个包的红绿。迁移本身幂等，这里多跑一次没有副作用。
func ensureSchema(t *testing.T, dsn string) {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "migrations"))
	if err != nil {
		t.Fatalf("定位迁移目录失败：%v", err)
	}
	version, _, err := platform.MigrateUp(dir, dsn)
	if err != nil {
		t.Fatalf("测试库迁移失败（%s）：%v", dir, err)
	}
	if version < platform.RequiredSchemaVersion {
		t.Fatalf("测试库版本 %d 低于代码要求 %d", version, platform.RequiredSchemaVersion)
	}
}

// setupMine 造一个独立的租户 + 矿山（三件套留空），返回 mineID。
//
// 不用固定 ID：并行跑、重复跑都不能互相踩。租户与矿山各带时间戳后缀。
func setupMine(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	var tenantID int64
	if err := db.Raw(`INSERT INTO sys_tenant (code, name) VALUES (?, ?) RETURNING id`,
		"T-"+suffix, "测试租户"+suffix).Scan(&tenantID).Error; err != nil {
		t.Fatalf("造租户失败：%v", err)
	}
	var mineID int64
	if err := db.Raw(`
		INSERT INTO sys_mine (tenant_id, code, name, mineral_type, mining_mode, origin_x, origin_y, origin_z)
		VALUES (?, ?, ?, 'iron', 'underground', 452000, 3000000, 0) RETURNING id`,
		tenantID, "M-"+suffix, "测试矿"+suffix).Scan(&mineID).Error; err != nil {
		t.Fatalf("造矿山失败：%v", err)
	}
	t.Cleanup(func() {
		// 只清自己造的那一份；顺序按外键反向来。
		db.Exec(`DELETE FROM prj_project WHERE mine_id = ?`, mineID)
		db.Exec(`UPDATE sys_mine SET current_crs_id = NULL, vdatum_id = NULL, unit_scheme_id = NULL WHERE id = ?`, mineID)
		db.Exec(`DELETE FROM prj_unit_factor WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM prj_unit_scheme WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM prj_code_rule WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM prj_crs WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM prj_vdatum WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM sys_mine WHERE id = ?`, mineID)
		db.Exec(`DELETE FROM sys_tenant WHERE id = ?`, tenantID)
	})
	return mineID
}

// addStandardFactors 给矿山补 6 组标准系数（0010 的等价动作，测试库无矿时种子不会跑）。
func addStandardFactors(t *testing.T, db *gorm.DB, mineID int64) {
	t.Helper()
	for _, f := range seedFactors() {
		if err := db.Exec(`INSERT INTO prj_unit_factor
			(mine_id, grade_unit, ore_unit, metal_unit, factor, formula_text, table_version)
			VALUES (?,?,?,?,?,?,1)`,
			mineID, f.GradeUnit, f.OreUnit, f.MetalUnit, f.Factor, f.FormulaText).Error; err != nil {
			t.Fatalf("补系数失败：%v", err)
		}
	}
}

// bindThree 把三件套建出来并绑到矿山上。
func bindThree(t *testing.T, svc *Service, mineID, userID int64) {
	t.Helper()
	ctx := context.Background()
	if _, err := svc.CreateVdatum(ctx, mineID, userID, VdatumInput{
		Code: "1985", Name: "1985 国家高程", VdatumType: "1985_national", SetCurrent: true,
	}); err != nil {
		t.Fatalf("建基准失败：%v", err)
	}
	if _, err := svc.CreateCRS(ctx, mineID, userID, CRSInputWithPoints{
		CRSInput: CRSInput{
			Code: "CGCS2000-3-34", Name: "CGCS2000 3度带 第34带", EPSG: 4543,
			ProjString: "+proj=tmerc +lon_0=102 +x_0=500000 +ellps=GRS80 +units=m +no_defs",
			ZoneNo:     intp(34), ZoneWidth: intp(3), FalseEasting: 500000, ScaleFactor: 1,
		},
		Activate: true,
	}); err != nil {
		t.Fatalf("建坐标系失败：%v", err)
	}
	if _, err := svc.CreateUnitScheme(ctx, mineID, userID, UnitSchemeInput{
		GradeUnit: "g/t", OreUnit: "t", MetalUnit: "t", SetCurrent: true,
	}); err != nil {
		t.Fatalf("建单位方案失败：%v", err)
	}
}

// TestIntegrationProjectFlow 覆盖判据①②与"同类型同年度唯一在办 + 自动取号"。
func TestIntegrationProjectFlow(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)

	// ① 三件套未绑 → 30001
	_, err := svc.CreateProject(ctx, mineID, 1, ProjectCreateInput{
		Name: "2026 年报", ProjectType: "reserve", CalcYear: 2026,
	})
	if got := errCode(t, err); got != errs.CodeNoCRS {
		t.Fatalf("错误码 %d，期望 30001（判据①）", got)
	}

	// 备齐三件套
	addStandardFactors(t, db, mineID)
	bindThree(t, svc, mineID, 1)

	// 没有编号规则时，缺省取号应报 30607 而不是写个空编号进去
	_, err = svc.CreateProject(ctx, mineID, 1, ProjectCreateInput{
		Name: "2026 年报", ProjectType: "reserve", CalcYear: 2026,
	})
	if got := errCode(t, err); got != errs.CodeCodeRuleBad {
		t.Fatalf("错误码 %d，期望 30607（缺编号规则）", got)
	}

	// 建规则后应能自动取号
	if err := db.Exec(`INSERT INTO prj_code_rule (mine_id, rule_type, template, seq_width, reset_scope)
	                   VALUES (?, 'project_no', 'P{year}{seq}', 3, 'year')`, mineID).Error; err != nil {
		t.Fatalf("建规则失败：%v", err)
	}
	first, err := svc.CreateProject(ctx, mineID, 1, ProjectCreateInput{
		Name: "2026 年报", ProjectType: "reserve", CalcYear: 2026,
	})
	if err != nil {
		t.Fatalf("建项目失败：%v", err)
	}
	if first.Project.Code != "P2026001" {
		t.Fatalf("自动编号 = %q，期望 P2026001", first.Project.Code)
	}
	if first.DemotedProjectID != nil {
		t.Fatalf("首建不应有被降级的项目，得到 %v", *first.DemotedProjectID)
	}

	// 同类型同年度再建一个 → 旧的转 historical，并在结果里回传 ID
	second, err := svc.CreateProject(ctx, mineID, 1, ProjectCreateInput{
		Name: "2026 年报（修编）", ProjectType: "reserve", CalcYear: 2026,
	})
	if err != nil {
		t.Fatalf("二次建项目失败：%v", err)
	}
	if second.DemotedProjectID == nil || *second.DemotedProjectID != first.Project.ID {
		t.Fatalf("demotedProjectId = %v，期望 %d", second.DemotedProjectID, first.Project.ID)
	}
	old, err := svc.GetProject(ctx, mineID, first.Project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if old.Project.Status != "historical" {
		t.Fatalf("旧项目状态 = %q，期望 historical", old.Project.Status)
	}
	// 状态是历史，但仍可查询（不是软删）
	if second.Project.Status != "active" {
		t.Fatalf("新项目状态 = %q", second.Project.Status)
	}

	// 归档后只读
	archived, err := svc.ArchiveProject(ctx, mineID, 1, second.Project.ID)
	if err != nil {
		t.Fatalf("归档失败：%v", err)
	}
	if archived.Status != "archived" || archived.ArchiveAt == nil {
		t.Fatalf("归档后 status=%q archiveAt=%v", archived.Status, archived.ArchiveAt)
	}
	_, err = svc.UpdateProject(ctx, mineID, 1, second.Project.ID, ProjectUpdateInput{
		Name: strp("改名"), Version: 1,
	})
	if got := errCode(t, err); got != errs.CodeBadParam {
		t.Fatalf("归档后修改的错误码 %d，期望 10001", got)
	}
}

// TestIntegrationCRSVersioning 覆盖判据②与坐标系升版。
func TestIntegrationCRSVersioning(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)
	addStandardFactors(t, db, mineID)
	bindThree(t, svc, mineID, 1)

	crsList, err := svc.ListCRS(ctx, mineID)
	if err != nil || len(crsList) == 0 {
		t.Fatalf("坐标系列表为空：%v", err)
	}
	crsID := crsList[0].ID

	// 先建一个项目引用它
	if err := db.Exec(`INSERT INTO prj_code_rule (mine_id, rule_type, template, seq_width, reset_scope)
	                   VALUES (?, 'project_no', 'P{year}{seq}', 3, 'year')`, mineID).Error; err != nil {
		t.Fatalf("建规则失败：%v", err)
	}
	if _, err := svc.CreateProject(ctx, mineID, 1, ProjectCreateInput{
		Name: "引用项目", ProjectType: "model", CalcYear: 2026,
	}); err != nil {
		t.Fatalf("建项目失败：%v", err)
	}

	// ① 被引用后原地改 → 30002
	_, err = svc.NewCRSVersion(ctx, mineID, 1, crsID, CRSInputWithPoints{
		CRSInput: CRSInput{InPlace: true},
	})
	if got := errCode(t, err); got != errs.CodeCRSInUse {
		t.Fatalf("错误码 %d，期望 30002（判据②）", got)
	}

	// ② 新建版本永远允许，编码带 -vN 后缀
	v2, err := svc.NewCRSVersion(ctx, mineID, 1, crsID, CRSInputWithPoints{})
	if err != nil {
		t.Fatalf("新建版本失败：%v", err)
	}
	if v2.Version != 2 {
		t.Fatalf("新版本 version = %d，期望 2", v2.Version)
	}
	if !strings.HasSuffix(v2.Code, "-v2") {
		t.Fatalf("新版本编码 = %q，期望以 -v2 结尾", v2.Code)
	}
	// 再升一版，验证后缀不会叠加成 -v2-v3
	v3, err := svc.NewCRSVersion(ctx, mineID, 1, v2.ID, CRSInputWithPoints{})
	if err != nil {
		t.Fatalf("二次升版失败：%v", err)
	}
	if !strings.HasSuffix(v3.Code, "-v3") || strings.Contains(v3.Code, "-v2-v3") {
		t.Fatalf("二次升版编码 = %q", v3.Code)
	}
}

// TestIntegrationUnitScheme 覆盖判据④与 30606。
func TestIntegrationUnitScheme(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)
	addStandardFactors(t, db, mineID)

	// 标准组合可建
	u, err := svc.CreateUnitScheme(ctx, mineID, 1, UnitSchemeInput{
		GradeUnit: "g/t", OreUnit: "t", MetalUnit: "t", SetCurrent: true,
	})
	if err != nil {
		t.Fatalf("标准组合应能保存：%v", err)
	}
	if !strings.Contains(u.FooterText, "10⁻⁶") {
		t.Fatalf("页脚口径文本应含换算系数：%s", u.FooterText)
	}

	// 非标准组合 → 30004（判据④）
	_, err = svc.CreateUnitScheme(ctx, mineID, 1, UnitSchemeInput{
		GradeUnit: "g/t", OreUnit: "t", MetalUnit: "oz",
	})
	if got := errCode(t, err); got != errs.CodeNoUnit {
		t.Fatalf("错误码 %d，期望 30004（判据④）", got)
	}

	// 语义错配 → 30606（先于 30004 拦）
	_, err = svc.CreateUnitScheme(ctx, mineID, 1, UnitSchemeInput{
		GradeUnit: "%", OreUnit: "t", MetalUnit: "g",
	})
	if got := errCode(t, err); got != errs.CodeUnitElemBad {
		t.Fatalf("错误码 %d，期望 30606", got)
	}
}

// TestIntegrationNextSeqConcurrent 验证编号原子取号：20 个并发不能出现重号。
func TestIntegrationConfigEdits(test *testing.T) {
	database := openTestDB(test)
	service := NewService(NewRepo(database))
	ctx := context.Background()
	mine := setupMine(test, database)
	other := setupMine(test, database)
	check := func(err error) {
		test.Helper()
		if err != nil {
			test.Fatal(err)
		}
	}
	var first int64
	for _, code := range []string{"VD1", "VD2", "VD3"} {
		datum, err := service.CreateVdatum(ctx, mine, 1, VdatumInput{Code: code, Name: code, VdatumType: "local", SetCurrent: true})
		check(err)
		if first == 0 {
			first = datum.ID
		}
	}
	_, err := service.SetCurrentVdatum(ctx, mine, 1, first)
	check(err)
	if _, err := service.SetCurrentVdatum(ctx, other, 1, first); err == nil {
		test.Fatal("cross-mine datum")
	}
	var current int64
	check(database.Raw(`SELECT count(*) FROM prj_vdatum vd JOIN sys_mine mine ON mine.id=vd.mine_id WHERE vd.mine_id=? AND vd.is_current AND vd.id=? AND mine.vdatum_id=vd.id`, mine, first).Row().Scan(&current))
	if current != 1 {
		test.Fatal("current datum not persisted")
	}
	input := LevelInput{Code: "L1", Name: "initial", Elevation: 120, LevelType: "level"}
	level, err := service.CreateLevel(ctx, mine, 1, input)
	check(err)
	input.Elevation = 0
	input.Name = "updated"
	if _, err := service.UpdateLevel(ctx, other, level.ID, level.Version, input); err == nil {
		test.Fatal("cross-mine level")
	}
	updated, err := service.UpdateLevel(ctx, mine, level.ID, level.Version, input)
	check(err)
	if updated.Elevation != 0 || updated.Version != level.Version+1 {
		test.Fatalf("level: %+v", updated)
	}
	if _, err := service.UpdateLevel(ctx, mine, level.ID, level.Version, input); err == nil {
		test.Fatal("stale level update")
	}
	layer, err := service.CreateLayer(ctx, mine, 1, LayerInput{LayerCode: "TEST", LayerName: "test", Discipline: "survey"})
	check(err)
	mapping := LayerMapInput{Code: "TEST", Name: "test", Direction: "in", SrcLayer: "old", LayerID: layer.ID, UnitScale: 1}
	created, err := service.SaveLayerMap(ctx, mine, 1, mapping)
	check(err)
	mapping.SrcLayer = "new"
	mapping.UnitScale = 0.001
	changed, err := service.UpdateLayerMap(ctx, mine, created.ID, created.Version, mapping)
	check(err)
	if changed.SrcLayer != "new" || changed.UnitScale != 0.001 || changed.Version != created.Version+1 {
		test.Fatalf("mapping: %+v", changed)
	}
	if _, err := service.UpdateLayerMap(ctx, mine, created.ID, created.Version, mapping); err == nil {
		test.Fatal("stale map update")
	}
}

func TestIntegrationNextSeqConcurrent(t *testing.T) {
	db := openTestDB(t)
	repo := NewRepo(db)
	ctx := context.Background()
	mineID := setupMine(t, db)

	if err := db.Exec(`INSERT INTO prj_code_rule (mine_id, rule_type, template, seq_width, reset_scope)
	                   VALUES (?, 'block_no', '{level}-B{seq}', 3, 'level')`, mineID).Error; err != nil {
		t.Fatalf("建规则失败：%v", err)
	}

	const n = 20
	var wg sync.WaitGroup
	results := make([]int64, n)
	errsCh := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			seq, _, err := repo.NextSeq(ctx, nil, mineID, "block_no")
			results[idx] = seq
			errsCh[idx] = err
		}(i)
	}
	wg.Wait()

	seen := map[int64]bool{}
	for i, seq := range results {
		if errsCh[i] != nil {
			t.Fatalf("第 %d 个取号失败：%v", i, errsCh[i])
		}
		if seen[seq] {
			t.Fatalf("取到重复流水号 %d", seq)
		}
		seen[seq] = true
	}
	if len(seen) != n {
		t.Fatalf("取到 %d 个不同流水号，期望 %d", len(seen), n)
	}
	// 水位应恰好推进 n
	rule, err := repo.CodeRuleByType(ctx, mineID, "block_no")
	if err != nil {
		t.Fatal(err)
	}
	if rule.CurrentSeq != n {
		t.Fatalf("水位 = %d，期望 %d", rule.CurrentSeq, n)
	}
}

// TestIntegrationRepoFiltersByMine 验证跨矿隔离：A 矿查不到 B 矿的项目。
func TestIntegrationRepoFiltersByMine(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineA := setupMine(t, db)
	mineB := setupMine(t, db)

	for _, m := range []int64{mineA, mineB} {
		addStandardFactors(t, db, m)
		bindThree(t, svc, m, 1)
		db.Exec(`INSERT INTO prj_code_rule (mine_id, rule_type, template, seq_width, reset_scope)
		         VALUES (?, 'project_no', 'P{year}{seq}', 3, 'year')`, m)
	}
	pa, err := svc.CreateProject(ctx, mineA, 1, ProjectCreateInput{
		Name: "A 矿项目", ProjectType: "reserve", CalcYear: 2026,
	})
	if err != nil {
		t.Fatal(err)
	}
	// B 矿按 ID 直接查 A 矿的项目 → 必须查不到
	_, err = svc.GetProject(ctx, mineB, pa.Project.ID)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("跨矿查询应返回 ErrNotFound，实际 %v", err)
	}
	pb, err := svc.ListProjects(ctx, mineB, ProjectQuery{Page: 1, Size: 20})
	if err != nil {
		t.Fatal(err)
	}
	if pb.Total != 0 {
		t.Fatalf("B 矿应看不到任何项目，实际 %d 条", pb.Total)
	}
}
