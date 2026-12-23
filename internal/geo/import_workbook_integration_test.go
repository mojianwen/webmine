// import_workbook_integration_test.go 端到端导入验证（需要 WEBMINE_TEST_DSN）。
//
// 用一份等价于现场「定位/测斜/化验/岩性」四页签的最小工作簿，验证：
//   - 四个页签各自识别到正确的目标表，且按依赖顺序落库；
//   - 测斜按孔聚合写入（旧实现逐行覆盖，每孔只剩最后一条）；
//   - 化验表的多元素列展开成多行 geo_sample_grade；
//   - 岩性分层落到新表 geo_lithology_interval；
//   - 脏数据在写库前被拦下，错误提示带 Excel 真实行号。
package geo

import (
	"context"
	"strings"
	"testing"
)

// buildDrillholeWorkbook 造一份四页签的钻孔库工作簿（列名与现场 3DMine 导出一致）。
func buildDrillholeWorkbook(t *testing.T) []byte {
	t.Helper()
	return buildTestWorkbook(t, []testSheet{
		{name: "定位表", rows: [][]any{
			{"某铁矿钻孔定位表"},
			{"工程号", "开孔坐标E", "开孔坐标N", "开孔坐标R", "最大孔深", "轨迹类型"},
			{"ZK1", 2490.16, 5037.93, 304.0, 262.261, "曲"},
			{"ZK2", 2214.395, 4748.183, 319.485, 321.811, "直"},
		}},
		{name: "测斜表", rows: [][]any{
			{"工程号", "深度", "方位角", "倾角"},
			{"ZK1", 0.0, 131.29, -86.4},
			{"ZK1", 91.3, 125.33, -80.7},
			{"ZK1", 180.5, 120.1, -75.2},
			{"ZK2", 0.0, 90.0, -60.0},
		}},
		{name: "化验表", rows: [][]any{
			{"工程号", "从", "至", "样长", "TFe(%)", "Au(g/t)"},
			{"ZK1", 0.0, 2.0, 2.0, 30.5, 0.8},
			{"ZK1", 2.0, 4.0, 2.0, 32.1, 1.2},
		}},
		{name: "岩性表", rows: [][]any{
			{"工程号", "从", "至", "岩性描述"},
			{"ZK1", 0.0, 100.0, "岩石"},
			{"ZK1", 100.0, 262.261, "矿体"},
		}},
	})
}

func TestIntegrationSampleGradeUnits(test *testing.T) {
	database := openTestDB(test)
	service := NewService(NewRepo(database))
	ctx := context.Background()
	mineID := setupMine(test, database)
	dataset, err := service.CreateDataset(ctx, mineID, DatasetCreate{
		Code: "DB-UNITS", Name: "单位核验", DatasetType: "drillhole", ElementCodes: []string{"Au"},
	})
	if err != nil {
		test.Fatal(err)
	}
	sheet := &ExcelSheet{Headers: []string{"工程号", "从", "至", "Au"}}
	mapping := AutoMapping("sample", sheet.Headers)
	if _, err := service.buildExcelPlan(ctx, mineID, dataset.ID, "sample", sheet, mapping); err == nil {
		test.Fatal("无项目配置时不能将缺单位的 Au 当作百分比")
	}
	mapping["Au"] = "grade:Au@g/t"
	if _, err := service.buildExcelPlan(ctx, mineID, dataset.ID, "sample", sheet, mapping); err != nil {
		test.Fatal(err)
	}
	sheet.Headers[3] = "Au(%)"
	delete(mapping, "Au")
	mapping["Au(%)"] = "grade:Au@g/t"
	if _, err := service.buildExcelPlan(ctx, mineID, dataset.ID, "sample", sheet, mapping); err == nil {
		test.Fatal("单位冲突不能静默覆盖")
	}
}

func TestIntegrationWorkbookImportFullDrillholeDB(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)
	userID := int64(1)

	ds, err := svc.CreateDataset(ctx, mineID, DatasetCreate{
		Code: "DB-WB", Name: "整簿导入库", DatasetType: "drillhole",
		ElementCodes: []string{"TFe", "Au"},
	})
	if err != nil {
		t.Fatalf("建数据集失败：%v", err)
	}

	res, err := svc.ImportWorkbook(ctx, mineID, userID, WorkbookImportRequest{
		DatasetID: ds.ID, AllowSkip: false, FileName: "原始表格.xlsx", Content: buildDrillholeWorkbook(t),
	})
	if err != nil {
		t.Fatalf("整簿导入失败：%v", err)
	}
	if len(res.Sheets) != 4 {
		t.Fatalf("应有 4 个页签结果，实得 %d：%+v", len(res.Sheets), res.Sheets)
	}
	for _, s := range res.Sheets {
		if s.Skipped {
			t.Fatalf("页签 %s 被跳过：%s", s.SheetName, s.SkipReason)
		}
		if s.Status != "succeeded" {
			t.Fatalf("页签 %s 状态为 %s，错误：%+v", s.SheetName, s.Status, s.RowErrors)
		}
	}

	// ===== 孔口表 =====
	zk1, err := svc.repo.HoleByNo(ctx, mineID, "ZK1")
	if err != nil || zk1 == nil {
		t.Fatalf("ZK1 应已落库：%v", err)
	}
	if zk1.DepthMax != 262.261 {
		t.Errorf("ZK1 孔深应为 262.261，实得 %v", zk1.DepthMax)
	}
	// 「曲」必须翻译成 min_curvature，否则撞 ck_hole_traj（旧实现会把「曲」原样写库）
	if zk1.TrajectoryMethod != "min_curvature" {
		t.Errorf("轨迹类型「曲」应翻译为 min_curvature，实得 %q", zk1.TrajectoryMethod)
	}
	// 定位表没有开孔方位/倾角，必须由测斜表的 depth=0 点回填，
	// 否则孔别会一直是直孔（vertical），孔迹与样品定位全偏
	if zk1.HoleType != "inclined" {
		t.Errorf("倾角 -86.4 应推断为斜孔，实得 %q", zk1.HoleType)
	}
	if zk1.Azimuth != 131.29 || zk1.Dip != -86.4 {
		t.Errorf("开孔方位/倾角应由首个测斜点回填为 131.29 / -86.4，实得 %v / %v", zk1.Azimuth, zk1.Dip)
	}
	if zk1.DataVer != 1 {
		t.Errorf("导入的行 data_ver 应为 1，实得 %d", zk1.DataVer)
	}

	zk2, err := svc.repo.HoleByNo(ctx, mineID, "ZK2")
	if err != nil || zk2 == nil {
		t.Fatalf("ZK2 应已落库：%v", err)
	}
	if zk2.TrajectoryMethod != "linear" {
		t.Errorf("轨迹类型「直」应翻译为 linear，实得 %q", zk2.TrajectoryMethod)
	}

	// ===== 测斜表：按孔聚合，3 条一条都不能少 =====
	surveys, err := svc.repo.SurveysByHole(ctx, zk1.ID)
	if err != nil {
		t.Fatalf("查 ZK1 测斜失败：%v", err)
	}
	if len(surveys) != 3 {
		t.Fatalf("ZK1 应有 3 条测斜，实得 %d（逐行覆盖的实现会只剩 1 条）", len(surveys))
	}
	if surveys[0].Depth != 0 || surveys[2].Depth != 180.5 {
		t.Errorf("测斜应按深度升序，实得 %v ~ %v", surveys[0].Depth, surveys[2].Depth)
	}

	// ===== 样品表 + 品位（多元素展开成多行）=====
	samples, err := svc.repo.SamplesByHole(ctx, zk1.ID)
	if err != nil {
		t.Fatalf("查 ZK1 样品失败：%v", err)
	}
	if len(samples) != 2 {
		t.Fatalf("ZK1 应有 2 个样品，实得 %d", len(samples))
	}
	// 化验表没有样品号列，必须自动生成
	if samples[0].SampleNo != "ZK1_0.000_2.000" {
		t.Errorf("样品号应自动生成为 ZK1_0.000_2.000，实得 %q", samples[0].SampleNo)
	}

	totalGrades := 0
	for _, sm := range samples {
		gs, gerr := svc.repo.GradeBySample(ctx, sm.ID)
		if gerr != nil {
			t.Fatalf("查样品 %s 品位失败：%v", sm.SampleNo, gerr)
		}
		totalGrades += len(gs)
	}
	if totalGrades != 4 {
		t.Fatalf("2 个样品 × 2 个元素应有 4 行品位，实得 %d", totalGrades)
	}
	firstGrades, _ := svc.repo.GradeBySample(ctx, samples[0].ID)
	units := map[string]string{}
	for _, g := range firstGrades {
		units[g.ElementCode] = g.GradeUnit
	}
	if units["TFe"] != "%" || units["Au"] != "g/t" {
		t.Errorf("未保留源表声明的单位：%v", units)
	}

	// ===== 岩性分层（新表）=====
	lith, err := svc.repo.LithologyByHole(ctx, zk1.ID)
	if err != nil {
		t.Fatalf("查 ZK1 岩性失败：%v", err)
	}
	if len(lith) != 2 {
		t.Fatalf("ZK1 应有 2 段岩性，实得 %d", len(lith))
	}
	if lith[1].LithDesc == nil || *lith[1].LithDesc != "矿体" {
		t.Errorf("岩性描述应保留原文「矿体」，实得 %v", lith[1].LithDesc)
	}

	// ===== 导入即补全岩性代号（不再依赖单独的修补按钮）=====
	//
	// 岩性页签只有「描述」没有代号，化验页签更没有岩性列；整簿导入的收尾步骤
	// 必须把段与样品的 lith_code 一起补上，否则体检会一直报「岩性也无均值」。
	if res.LithBackfill == nil {
		t.Fatal("整簿导入应在末尾自动补全岩性代号（lithBackfill 为空）")
	}
	if res.LithBackfillError != "" {
		t.Fatalf("补全岩性代号报错：%s", res.LithBackfillError)
	}
	if res.LithBackfill.IntervalFilled != 2 {
		t.Errorf("应补 2 段岩性代号（岩石/矿体），实得 %d", res.LithBackfill.IntervalFilled)
	}
	if res.LithBackfill.SampleFilled != 2 {
		t.Errorf("应回填 2 个样品的岩性代号，实得 %d", res.LithBackfill.SampleFilled)
	}
	// 段的代号：岩石→WASTE、矿体→ORE（描述原文仍保留）
	if lith[0].LithCode == nil || *lith[0].LithCode != "WASTE" {
		t.Errorf("0~100 段代号应为 WASTE，实得 %v", lith[0].LithCode)
	}
	if lith[1].LithCode == nil || *lith[1].LithCode != "ORE" {
		t.Errorf("100~262.261 段代号应为 ORE，实得 %v", lith[1].LithCode)
	}
	// 样品：两个样品都在 0~100 的「岩石」段内 → 都应是 WASTE
	for _, sm := range samples {
		if sm.LithCode == nil || *sm.LithCode != "WASTE" {
			t.Errorf("样品 %s 的岩性代号应为 WASTE，实得 %v", sm.SampleNo, sm.LithCode)
		}
	}

	// ===== 数据集冗余计数 =====
	dsAfter, err := svc.repo.DatasetGet(ctx, mineID, ds.ID)
	if err != nil {
		t.Fatalf("查数据集失败：%v", err)
	}
	if dsAfter.CollarCount != 2 {
		t.Errorf("collar_count 应为 2，实得 %d", dsAfter.CollarCount)
	}
	if dsAfter.SampleCount != 2 {
		t.Errorf("sample_count 应为 2，实得 %d", dsAfter.SampleCount)
	}
}

// 工作簿里没有岩性页签时，导入照常成功、补全降级为"跳过"而不是报错。
//
// 这是整簿导入的常态分支（很多单位的化验表是单独给的），
// 把"没有岩性分层"当失败会让整次导入看起来炸了，实际数据一条没少。
func TestIntegrationWorkbookWithoutLithSheetSkipsBackfill(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)
	userID := int64(1)

	ds, err := svc.CreateDataset(ctx, mineID, DatasetCreate{
		Code: "DB-NOLITH-WB", Name: "无岩性整簿库", DatasetType: "drillhole", ElementCodes: []string{"TFe"},
	})
	if err != nil {
		t.Fatalf("建数据集失败：%v", err)
	}
	xlsx := buildTestWorkbook(t, []testSheet{
		{name: "定位表", rows: [][]any{
			{"工程号", "开孔坐标E", "开孔坐标N", "开孔坐标R", "最大孔深"},
			{"NL-1", 100.0, 200.0, 300.0, 80.0},
		}},
		{name: "化验表", rows: [][]any{
			{"工程号", "从", "至", "TFe(%)"},
			{"NL-1", 0.0, 2.0, 30.0},
		}},
	})
	res, err := svc.ImportWorkbook(ctx, mineID, userID, WorkbookImportRequest{
		DatasetID: ds.ID, AllowSkip: false, FileName: "no-lith.xlsx", Content: xlsx,
	})
	if err != nil {
		t.Fatalf("没有岩性页签不应导致导入失败：%v", err)
	}
	if res.TotalOk != 2 {
		t.Errorf("应有 2 行成功（1 孔 + 1 样品），实得 %d", res.TotalOk)
	}
	if res.LithBackfill != nil {
		t.Errorf("没有岩性分层时不应产出补全结果，实得 %+v", res.LithBackfill)
	}
	if res.LithBackfillError != "" {
		t.Errorf("没有岩性分层是正常情况，不该记错误：%s", res.LithBackfillError)
	}
}

// 测斜导入是「按孔覆盖」，重复导入同一份文件不能把测点翻倍。
func TestIntegrationSurveyImportReplacesNotAppends(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)
	userID := int64(1)

	ds, err := svc.CreateDataset(ctx, mineID, DatasetCreate{
		Code: "DB-SV", Name: "测斜覆盖库", DatasetType: "drillhole", ElementCodes: []string{"TFe"},
	})
	if err != nil {
		t.Fatalf("建数据集失败：%v", err)
	}
	xlsx := buildDrillholeWorkbook(t)
	if _, err := svc.ImportWorkbook(ctx, mineID, userID, WorkbookImportRequest{
		DatasetID: ds.ID, AllowSkip: false, FileName: "wb.xlsx", Content: xlsx,
	}); err != nil {
		t.Fatalf("首次整簿导入失败：%v", err)
	}

	// 再单独导一次测斜页签
	if _, err := svc.Import(ctx, mineID, userID, ImportRequest{
		DatasetID: ds.ID, TableType: "survey", Source: SourceExcel,
		AllowSkip: false, FileName: "wb.xlsx", Content: xlsx, SheetName: "测斜表",
	}); err != nil {
		t.Fatalf("第二次导入测斜失败：%v", err)
	}

	zk1, _ := svc.repo.HoleByNo(ctx, mineID, "ZK1")
	surveys, _ := svc.repo.SurveysByHole(ctx, zk1.ID)
	if len(surveys) != 3 {
		t.Fatalf("覆盖写后应仍是 3 条，实得 %d", len(surveys))
	}
}

// 孔口表里混入脏数据：不允许跳过时应整批失败，且错误必须指到 Excel 的真实行号。
func TestIntegrationImportDirtyRowFailsBatchWithRowNo(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)
	userID := int64(1)

	ds, err := svc.CreateDataset(ctx, mineID, DatasetCreate{
		Code: "DB-DIRTY", Name: "脏数据库", DatasetType: "drillhole", ElementCodes: []string{"TFe"},
	})
	if err != nil {
		t.Fatalf("建数据集失败：%v", err)
	}

	xlsx := buildTestWorkbook(t, []testSheet{
		{name: "定位表", rows: [][]any{
			{"工程号", "开孔坐标E", "开孔坐标N", "开孔坐标R", "最大孔深"},
			{"ZK9", 1.0, 2.0, 3.0, 100.0},
			{"ZK10", 1.0, 2.0, 3.0, "abc"}, // 第 3 行：孔深不是数字
		}},
	})

	_, err = svc.Import(ctx, mineID, userID, ImportRequest{
		DatasetID: ds.ID, TableType: "collar", Source: SourceExcel,
		AllowSkip: false, FileName: "dirty.xlsx", Content: xlsx,
	})
	if err == nil {
		t.Fatal("含脏数据且不允许跳过时应整批失败")
	}
	msg := err.Error()
	if !strings.Contains(msg, "第 3 行") {
		t.Errorf("错误提示应指到第 3 行，实得：%s", msg)
	}
	if !strings.Contains(msg, "不是有效数字") {
		t.Errorf("错误提示应说明数值非法，实得：%s", msg)
	}
	// 整批回滚：连合法的 ZK9 也不应落库
	if h, _ := svc.repo.HoleByNo(ctx, mineID, "ZK9"); h != nil {
		t.Error("整批回滚后 ZK9 不应存在")
	}
}

// 允许跳过错误行时：好行入库、坏行计数，状态为 partial。
func TestIntegrationImportSkipsDirtyRowWhenAllowed(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)
	userID := int64(1)

	ds, err := svc.CreateDataset(ctx, mineID, DatasetCreate{
		Code: "DB-SKIP", Name: "跳过脏行库", DatasetType: "drillhole", ElementCodes: []string{"TFe"},
	})
	if err != nil {
		t.Fatalf("建数据集失败：%v", err)
	}

	xlsx := buildTestWorkbook(t, []testSheet{
		{name: "定位表", rows: [][]any{
			{"工程号", "开孔坐标E", "开孔坐标N", "开孔坐标R", "最大孔深"},
			{"ZK11", 1.0, 2.0, 3.0, 100.0},
			{"ZK12", 1.0, 2.0, 3.0, "abc"},
		}},
	})

	res, err := svc.Import(ctx, mineID, userID, ImportRequest{
		DatasetID: ds.ID, TableType: "collar", Source: SourceExcel,
		AllowSkip: true, FileName: "skip.xlsx", Content: xlsx,
	})
	if err != nil {
		t.Fatalf("勾选跳过后不应整批失败：%v", err)
	}
	if res.OkRows != 1 || res.FailRows != 1 {
		t.Fatalf("应 1 成功 1 失败，实得 ok=%d fail=%d", res.OkRows, res.FailRows)
	}
	if res.Status != "partial" {
		t.Errorf("有成有败时状态应为 partial，实得 %s", res.Status)
	}
	if len(res.RowErrors) != 1 || res.RowErrors[0].RowNo != 3 {
		t.Errorf("应记录第 3 行的错误，实得 %+v", res.RowErrors)
	}
	if h, _ := svc.repo.HoleByNo(ctx, mineID, "ZK11"); h == nil {
		t.Error("合法行 ZK11 应已落库")
	}
}

// 缺孔时导入测斜：报错要说明「先导孔口表」，而不是一句笼统的失败。
func TestIntegrationSurveyImportNeedsCollarFirst(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)
	userID := int64(1)

	ds, err := svc.CreateDataset(ctx, mineID, DatasetCreate{
		Code: "DB-NOHOLE", Name: "无孔库", DatasetType: "drillhole", ElementCodes: []string{"TFe"},
	})
	if err != nil {
		t.Fatalf("建数据集失败：%v", err)
	}

	xlsx := buildTestWorkbook(t, []testSheet{
		{name: "测斜表", rows: [][]any{
			{"工程号", "深度", "方位角", "倾角"},
			{"ZK404", 0.0, 90.0, -60.0},
		}},
	})

	_, err = svc.Import(ctx, mineID, userID, ImportRequest{
		DatasetID: ds.ID, TableType: "survey", Source: SourceExcel,
		AllowSkip: false, FileName: "survey.xlsx", Content: xlsx,
	})
	if err == nil {
		t.Fatal("孔不存在时应报错")
	}
	if !strings.Contains(err.Error(), "请先导入孔口表") {
		t.Errorf("错误提示应引导先导孔口表，实得：%s", err.Error())
	}
}
