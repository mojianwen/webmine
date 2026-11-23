package geo

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/platform"
)

// openTestDB 连测试库（与 project 集成测试同一套门控）：
//
//	WEBMINE_TEST_DSN=postgres://postgres:pwd@localhost:5432/webmine_test?sslmode=disable
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("WEBMINE_TEST_DSN"))
	if dsn == "" {
		t.Skip("未设置 WEBMINE_TEST_DSN，跳过 M2 集成测试")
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

// setupMine 造独立租户 + 矿山，返回 mineID（与 project 集成测试同构，避免踩库）。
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
		db.Exec(`DELETE FROM geo_import_batch WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM geo_check_batch WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM geo_sample_check WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM geo_sample_density WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM geo_sample_grade WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM geo_sample WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM geo_hole_survey WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM geo_hole WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM geo_field_mapping WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM geo_dataset_version WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM geo_dataset WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM sys_mine WHERE id = ?`, mineID)
		db.Exec(`DELETE FROM sys_tenant WHERE id = ?`, tenantID)
	})
	return mineID
}

// TestIntegrationDatasetHoleFlow 覆盖主线1 全链路：建库 → 建孔（含测斜/样品/品位）→ 详情 → 轨迹。
func TestIntegrationDatasetHoleFlow(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)
	userID := int64(1)

	// ① 建数据集
	ds, err := svc.CreateDataset(ctx, mineID, DatasetCreate{
		Code:         "DB-01",
		Name:         "主矿钻孔库",
		DatasetType:  "drillhole",
		ElementCodes: []string{"Au", "Ag"},
	})
	if err != nil {
		t.Fatalf("建数据集失败：%v", err)
	}
	if ds.ID == 0 {
		t.Fatal("数据集 ID 应为正数")
	}

	// ② 建孔（直孔 dip=-90，含测斜 + 样品 + 品位）
	grade := 3.5
	res, err := svc.UpsertHole(ctx, mineID, userID, HoleUpsert{
		DatasetID: ds.ID,
		HoleNo:    "ZK-001",
		HoleType:  "vertical",
		CollarE:   452000,
		CollarN:   3000000,
		CollarZ:   100,
		DepthMax:  100,
		Azimuth:   0,
		Dip:       -90,
		Surveys: []SurveyUpsert{
			{Depth: 0, Azimuth: 0, Dip: -90},
			{Depth: 100, Azimuth: 0, Dip: -90},
		},
		Samples: []SampleUpsert{
			{
				SampleNo:  "S-001",
				DepthFrom: 0,
				DepthTo:   10,
				LithCode:  "L1",
				Grades:    []GradeUpsert{{ElementCode: "Au", Value: &grade, Unit: "g/t"}},
			},
			{
				SampleNo:  "S-002",
				DepthFrom: 10,
				DepthTo:   20,
				Grades:    []GradeUpsert{{ElementCode: "Au", Value: &grade, Unit: "g/t"}},
			},
		},
	})
	if err != nil {
		t.Fatalf("建孔失败：%v", err)
	}
	if res.SampleCount != 2 {
		t.Fatalf("应有 2 个样品，实得 %d", res.SampleCount)
	}

	// ③ 孔号重复 → 40001
	if _, err := svc.UpsertHole(ctx, mineID, userID, HoleUpsert{
		DatasetID: ds.ID,
		HoleNo:    "ZK-001",
		HoleType:  "vertical",
		DepthMax:  50,
		Azimuth:   0,
		Dip:       -90,
	}); err == nil {
		t.Fatal("孔号重复应报错")
	} else {
		var e *errs.Error
		if !asErr(err, &e) || e.Code != errs.CodeHoleDup {
			t.Fatalf("孔号重复应报 40001，实得 %v", err)
		}
	}

	// ④ 详情五表聚合
	detail, err := svc.GetHoleDetail(ctx, mineID, res.HoleID)
	if err != nil {
		t.Fatalf("取详情失败：%v", err)
	}
	if len(detail.Surveys) != 2 {
		t.Fatalf("应有 2 个测斜点，实得 %d", len(detail.Surveys))
	}
	if len(detail.Samples) != 2 {
		t.Fatalf("应有 2 个样品，实得 %d", len(detail.Samples))
	}
	if len(detail.Samples[0].Grades) != 1 {
		t.Fatalf("第 1 个样品应有 1 个品位，实得 %d", len(detail.Samples[0].Grades))
	}

	// ⑤ 轨迹：直孔 → 垂直下潜 100，无水平位移
	traj, err := svc.Trajectory(ctx, mineID, res.HoleID)
	if err != nil {
		t.Fatalf("算轨迹失败：%v", err)
	}
	if len(traj.Points) != 2 {
		t.Fatalf("应有 2 个轨迹点，实得 %d", len(traj.Points))
	}
	bottom := traj.Points[1]
	if bottom.E != 452000 || bottom.N != 3000000 {
		t.Fatalf("直孔不应有水平位移，实得 E=%f N=%f", bottom.E, bottom.N)
	}
	if bottom.Z != 0 {
		t.Fatalf("直孔孔底 Z 应为 0（100-100），实得 %f", bottom.Z)
	}

	// ⑥ 样品超孔深 → 40003
	if _, err := svc.UpsertHole(ctx, mineID, userID, HoleUpsert{
		DatasetID: ds.ID,
		HoleNo:    "ZK-002",
		HoleType:  "vertical",
		DepthMax:  50,
		Azimuth:   0,
		Dip:       -90,
		Samples: []SampleUpsert{
			{SampleNo: "S-X", DepthFrom: 40, DepthTo: 60},
		},
	}); err == nil {
		t.Fatal("样品超孔深应报错")
	} else {
		var e *errs.Error
		if !asErr(err, &e) || e.Code != errs.CodeSampleOverHole {
			t.Fatalf("样品超孔深应报 40003，实得 %v", err)
		}
	}
}

// asErr 提取 *errs.Error（errors.As 的简写，避免每次写 errors.As）。
func asErr(err error, target **errs.Error) bool {
	for err != nil {
		if e, ok := err.(*errs.Error); ok {
			*target = e
			return true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// TestIntegrationExcelImport 覆盖主线2：Excel 导入四步（上传→映射→校验→入库）的落库验证。
//
// 用 excelize 在测试内动态生成一个 xlsx（孔口表），走 Service.Import 导入，
// 校验：批次状态 succeeded、孔已落库、数据集冗余计数刷新。
func TestIntegrationExcelImport(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)
	userID := int64(1)

	// 建数据集
	ds, err := svc.CreateDataset(ctx, mineID, DatasetCreate{
		Code:         "DB-IMP",
		Name:         "导入测试库",
		DatasetType:  "drillhole",
		ElementCodes: []string{"Au"},
	})
	if err != nil {
		t.Fatalf("建数据集失败：%v", err)
	}

	// 动态生成 xlsx（表头 + 2 行数据）
	xlsxBytes := buildCollarXlsx(t)

	// 字段映射：源列名 → 标准字段
	mapping := map[string]string{
		"钻孔号": "hole_no",
		"东坐标": "collar_e",
		"北坐标": "collar_n",
		"高程":  "collar_z",
		"孔深":  "depth_max",
	}

	res, err := svc.Import(ctx, mineID, userID, ImportRequest{
		DatasetID: ds.ID,
		TableType: "collar",
		Source:    SourceExcel,
		AllowSkip: true,
		FileName:  "collar.xlsx",
		Content:   xlsxBytes,
		Mapping:   mapping,
	})
	if err != nil {
		t.Fatalf("Excel 导入失败：%v", err)
	}
	if res.Status != "succeeded" {
		t.Fatalf("期望 succeeded，实得 %s（失败 %d 行）", res.Status, res.FailRows)
	}
	if res.OkRows != 2 {
		t.Fatalf("期望 2 行成功，实得 %d", res.OkRows)
	}

	// 校验孔已落库
	h1, err := svc.repo.HoleByNo(ctx, mineID, "IMP-001")
	if err != nil {
		t.Fatalf("查孔失败：%v", err)
	}
	if h1 == nil {
		t.Fatal("孔 IMP-001 应已落库")
	}
	if h1.DepthMax != 120.5 {
		t.Fatalf("孔深应为 120.5，实得 %f", h1.DepthMax)
	}
	if h1.Collar.E != 452100 || h1.Collar.N != 3000100 {
		t.Fatalf("孔口坐标应为 (452100, 3000100)，实得 (%f, %f)", h1.Collar.E, h1.Collar.N)
	}

	// 校验数据集冗余计数已刷新
	dsAfter, _ := svc.repo.DatasetGet(ctx, mineID, ds.ID)
	if dsAfter.CollarCount != 2 {
		t.Fatalf("数据集 collar_count 应为 2，实得 %d", dsAfter.CollarCount)
	}

	// 重复导入（孔号全部重复 + allow_skip=true → 全部失败）
	res2, err := svc.Import(ctx, mineID, userID, ImportRequest{
		DatasetID: ds.ID,
		TableType: "collar",
		Source:    SourceExcel,
		AllowSkip: true,
		FileName:  "collar.xlsx",
		Content:   xlsxBytes,
		Mapping:   mapping,
	})
	if err != nil {
		t.Fatalf("重复导入应不报错（跳过错误行），实得：%v", err)
	}
	// 一行都没成功时不叫「部分成功」：status 必须是 failed，
	// 否则前端会把「全军覆没」渲染成一个中性的 partial 徽章。
	if res2.Status != "failed" {
		t.Fatalf("重复导入全部失败时期望 failed，实得 %s", res2.Status)
	}
	if res2.FailRows != 2 {
		t.Fatalf("重复导入应 2 行失败（孔号重复），实得 %d", res2.FailRows)
	}

	// 重复导入 + allow_skip=false → 整批回滚（报 40006）
	if _, err := svc.Import(ctx, mineID, userID, ImportRequest{
		DatasetID: ds.ID,
		TableType: "collar",
		Source:    SourceExcel,
		AllowSkip: false,
		FileName:  "collar.xlsx",
		Content:   xlsxBytes,
		Mapping:   mapping,
	}); err == nil {
		t.Fatal("allow_skip=false 遇重复应整批回滚报错")
	} else {
		var e *errs.Error
		if !asErr(err, &e) || e.Code != errs.CodeImportUnsup {
			t.Fatalf("整批回滚应报 40006，实得 %v", err)
		}
	}
}

// buildCollarXlsx 用 excelize 生成一个孔口表 xlsx（表头 + 2 行）。
func buildCollarXlsx(t *testing.T) []byte {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()
	sheet := "Sheet1"
	rows := [][]any{
		{"钻孔号", "东坐标", "北坐标", "高程", "孔深"},
		{"IMP-001", 452100.0, 3000100.0, 100.0, 120.5},
		{"IMP-002", 452200.0, 3000200.0, 101.0, 88.0},
	}
	for i, row := range rows {
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		if err := f.SetSheetRow(sheet, cell, &row); err != nil {
			t.Fatalf("写 xlsx 行 %d 失败：%v", i+1, err)
		}
	}
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatalf("序列化 xlsx 失败：%v", err)
	}
	return buf.Bytes()
}
