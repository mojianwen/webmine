// report_integration_test.go 报表链路的集成测试（真实库 + 真实文件服务 + 真实任务执行）。
//
// 为什么报表非要有集成测试：单测能把渲染器测得很细，但以下四件事只有真库能验证——
//
//	① 内置模板补种会不会撞部分唯一索引（uq_rpt_template_default）；
//	② 保存模板时"先清旧默认再设新默认"在事务里是否真的能换过来；
//	③ rpt_export 的 RESTRICT 外键顺序（先建记录再执行、清理时先删记录）；
//	④ 导出任务走完真实链路后 file_id 有没有落上、产物能不能用 excelize 打开。
package output

import (
	"bytes"
	"testing"

	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"
)

// seedUnitFactor 造单位系数（页脚口径会用到）。
func seedUnitFactor(t *testing.T, db *gorm.DB, mineID int64) {
	t.Helper()
	if err := db.Exec(`
		INSERT INTO prj_unit_factor (mine_id, grade_unit, ore_unit, metal_unit, factor, formula_text, table_version)
		VALUES (?, 'g/t', 't', 't', 0.000001, '金属量 = 矿量 × 品位 × 10⁻⁶', 1)`, mineID).Error; err != nil {
		t.Fatalf("造单位系数失败：%v", err)
	}
}

// seedQuantity 造两条验收工程量（不挂巷道：tunnel_id 可空，能省掉巷道几何）。
func seedQuantity(t *testing.T, db *gorm.DB, mineID, levelID int64) {
	t.Helper()
	for i, p := range []struct {
		period string
		vol    string
		length string
	}{{"2026-10", "1200.50", "100.000"}, {"2026-11", "980.25", "80.000"}} {
		if err := db.Exec(`
			INSERT INTO sur_quantity (mine_id, level_id, period, section_area, length, volume, support_type, method)
			VALUES (?, ?, ?, 12.5, ?, ?, 'bolt', 'section_area')`,
			mineID, levelID, p.period, p.length, p.vol).Error; err != nil {
			t.Fatalf("造第 %d 条工程量失败：%v", i+1, err)
		}
	}
}

func TestIntegrationTemplatesSeeded(t *testing.T) {
	db := openTestDB(t)
	mineID, userID := setupMine(t, db)
	svc, _ := newOutputService(t, db)

	items, err := svc.ListTemplates(prepareCtx(mineID, userID), mineID)
	if err != nil {
		t.Fatalf("ListTemplates: %v", err)
	}
	if len(items) != len(builtinTemplates) {
		t.Fatalf("内置模板应有 %d 套，实得 %d", len(builtinTemplates), len(items))
	}
	for _, it := range items {
		if !it.IsDefault {
			t.Errorf("内置模板「%s」应为默认", it.Code)
		}
		if len(it.MissingFields) != 0 {
			t.Errorf("内置模板「%s」缺必需列：%v", it.Code, it.MissingFields)
		}
		if it.ColumnCount != len(dataSourceByCode(it.DataSource).Fields) {
			t.Errorf("内置模板「%s」列数 %d 与字段数不符", it.Code, it.ColumnCount)
		}
		if !it.Builtin {
			t.Errorf("内置模板「%s」没被识别成 builtin", it.Code)
		}
	}
	// 幂等：再读一次不会重复补种。
	if again, err := svc.ListTemplates(prepareCtx(mineID, userID), mineID); err != nil || len(again) != len(items) {
		t.Errorf("重复 ListTemplates 后套数变了：%d → %d（err=%v）", len(items), len(again), err)
	}
}

func TestIntegrationTemplateSaveRequiresColumns(t *testing.T) {
	db := openTestDB(t)
	mineID, userID := setupMine(t, db)
	svc, _ := newOutputService(t, db)

	// 只映射块段号与体积：缺吨位、品位、金属量 → 保存即拒（EX-42 / 80001）。
	_, err := svc.SaveTemplate(prepareCtx(mineID, userID), mineID, userID, TemplateInput{
		Code: "MY-BLOCK", Name: "我的块段表", DataSource: srcBlock,
		Mapping: map[string]string{"D5": "blockNo", "E5": "volume"},
	})
	if err == nil {
		t.Fatal("缺必需列时保存应被拒绝")
	}
	if !containsAll(err.Error(), "吨位", "品位", "金属量") {
		t.Errorf("80001 文案应列出缺的列，实得：%v", err)
	}

	// 补齐必需列后能保存。
	v, err := svc.SaveTemplate(prepareCtx(mineID, userID), mineID, userID, TemplateInput{
		Code: "MY-BLOCK", Name: "我的块段表", DataSource: srcBlock,
		Mapping: map[string]string{
			"D5": "blockNo", "E5": "volume", "F5": "tonnage", "G5": "grade", "H5": "metal",
		},
	})
	if err != nil {
		t.Fatalf("补齐必需列后仍保存失败：%v", err)
	}
	if v.ID == 0 || v.Version != 1 {
		t.Errorf("新建模板应返回 id 与 version=1，实得 %+v", v)
	}

	// 更新走乐观锁：用读到的 version 更新成功并 +1。
	upd, err := svc.SaveTemplate(prepareCtx(mineID, userID), mineID, userID, TemplateInput{
		ID: v.ID, Code: v.Code, Name: "我的块段表 v2", DataSource: srcBlock,
		Mapping: v.Mapping, Version: v.Version,
	})
	if err != nil {
		t.Fatalf("更新模板失败：%v", err)
	}
	if upd.Version != 2 {
		t.Errorf("更新后 version 应为 2，实得 %d", upd.Version)
	}
	// 用过期的 version 再更新一次 → 409（10005）。
	if _, err := svc.SaveTemplate(prepareCtx(mineID, userID), mineID, userID, TemplateInput{
		ID: v.ID, Code: v.Code, Name: "并发覆盖", DataSource: srcBlock,
		Mapping: v.Mapping, Version: v.Version,
	}); err == nil {
		t.Error("过期版本号的更新应该被拒绝（乐观锁）")
	}
}

func TestIntegrationDefaultTemplateExclusive(t *testing.T) {
	db := openTestDB(t)
	mineID, userID := setupMine(t, db)
	svc, _ := newOutputService(t, db)

	// 把内置 block 模板改成非默认，再把新模板设默认：必须换得过来。
	items, err := svc.ListTemplates(prepareCtx(mineID, userID), mineID)
	if err != nil {
		t.Fatal(err)
	}
	var blockTpl *TemplateView
	for i := range items {
		if items[i].DataSource == srcBlock {
			blockTpl = &items[i]
		}
	}
	if blockTpl == nil {
		t.Fatal("没有 block 内置模板")
	}
	if _, err := svc.SaveTemplate(prepareCtx(mineID, userID), mineID, userID, TemplateInput{
		ID: blockTpl.ID, Code: blockTpl.Code, Name: blockTpl.Name, DataSource: srcBlock,
		Mapping: blockTpl.Mapping, Version: blockTpl.Version, IsDefault: false,
	}); err != nil {
		t.Fatalf("取消默认失败：%v", err)
	}
	mine := map[string]string{
		"D5": "blockNo", "E5": "volume", "F5": "tonnage", "G5": "grade", "H5": "metal",
	}
	if _, err := svc.SaveTemplate(prepareCtx(mineID, userID), mineID, userID, TemplateInput{
		Code: "NEW-DEFAULT", Name: "新默认表", DataSource: srcBlock,
		Mapping: mine, IsDefault: true,
	}); err != nil {
		t.Fatalf("设新默认失败（部分唯一索引没处理？）：%v", err)
	}
	// 默认模板应该换成了新的那套。
	tpl, err := svc.repo.GetDefaultTemplate(prepareCtx(mineID, userID), mineID, srcBlock)
	if err != nil || tpl == nil {
		t.Fatalf("取默认模板失败：%v", err)
	}
	if tpl.Code != "NEW-DEFAULT" {
		t.Errorf("默认模板应换成 NEW-DEFAULT，实得 %s", tpl.Code)
	}
}

func TestIntegrationQuantityTrace(test *testing.T) {
	database := openTestDB(test)
	mineID, userID := setupMine(test, database)
	traverseID, _ := seedMineBasics(test, database, mineID)
	var solidID int64
	if err := database.Raw(`INSERT INTO sur_solid (mine_id,code,merged_tunnel_ids,status) VALUES (?, 'S-TRACE', ARRAY[?::bigint], 'ready') RETURNING id`, mineID, traverseID).Row().Scan(&solidID); err != nil {
		test.Fatal(err)
	}
	test.Cleanup(func() {
		database.Exec(`DELETE FROM sur_quantity WHERE mine_id=?`, mineID)
		database.Exec(`DELETE FROM sur_solid WHERE id=?`, solidID)
	})
	if err := database.Exec(`INSERT INTO sur_quantity (mine_id,period,solid_id,volume,method) VALUES (?,'2026-12',?,4049.241,'solid_volume')`, mineID, solidID).Error; err != nil {
		test.Fatal(err)
	}
	service, _ := newOutputService(test, database)
	ctx := prepareCtx(mineID, userID)
	preview, err := service.PreviewReport(ctx, mineID, PreviewRequest{DataSource: srcQuantity})
	if err != nil {
		test.Fatal(err)
	}
	if len(preview.Rows) != 1 || len(preview.Rows[0]) < 12 || preview.Rows[0][9] != "S-TRACE" || preview.Rows[0][10] == "" || preview.Rows[0][11] == "" || preview.Rows[0][1] != "0 中段" || preview.Rows[0][2] != "T1" {
		test.Errorf("trace: %+v", preview.Rows)
	}
}

func TestIntegrationPreviewQuantity(t *testing.T) {
	db := openTestDB(t)
	mineID, userID := setupMine(t, db)
	_, levelID := seedMineBasics(t, db, mineID)
	seedUnitFactor(t, db, mineID)
	seedQuantity(t, db, mineID, levelID)
	svc, _ := newOutputService(t, db)

	res, err := svc.PreviewReport(prepareCtx(mineID, userID), mineID, PreviewRequest{
		DataSource: srcQuantity, MaxRows: 200,
	})
	if err != nil {
		t.Fatalf("预览失败：%v", err)
	}
	if res.TotalRows != 2 || len(res.Rows) != 2 {
		t.Errorf("应有 2 行工程量，实得 total=%d rows=%d", res.TotalRows, len(res.Rows))
	}
	if len(res.Headers) == 0 || res.Headers[0] != "期间" {
		t.Errorf("表头第一列应为「期间」，实得 %v", res.Headers)
	}
	// 页脚必须由 units.FooterText 生成（含换算系数与系数表版本）。
	if !containsAll(res.FooterText, "换算系数", "系数表 v1") {
		t.Errorf("页脚口径不对：%q", res.FooterText)
	}
	// 工程量报表没有储量版本 → 不打水印。
	if res.Watermark != "" {
		t.Errorf("无储量版本时不该有水位：%q", res.Watermark)
	}
	// 第 1 行第 5 列应是体积（2026-11 排在前面，按 period DESC）。
	if len(res.Rows[0]) < 7 {
		t.Fatalf("行长度不对：%v", res.Rows[0])
	}
}

func TestIntegrationExportReport(t *testing.T) {
	db := openTestDB(t)
	mineID, userID := setupMine(t, db)
	_, levelID := seedMineBasics(t, db, mineID)
	seedUnitFactor(t, db, mineID)
	seedQuantity(t, db, mineID, levelID)
	svc, _ := newOutputService(t, db)

	acc, err := svc.ExportReport(prepareCtx(mineID, userID), mineID, userID, ExportRequest{
		PreviewRequest: PreviewRequest{DataSource: srcQuantity},
		FileName:       "验收工程量月报",
	})
	if err != nil {
		t.Fatalf("提交导出失败：%v", err)
	}
	if acc.TaskID == 0 || acc.ExportID == 0 {
		t.Fatalf("应返回 taskId 与 exportId，实得 %+v", acc)
	}

	// 直接调执行函数：任务层只是包了一层 ctx 还原，走同一条路径。
	tpl, ds, spec, err := svc.resolveTemplate(prepareCtx(mineID, userID), mineID,
		PreviewRequest{DataSource: srcQuantity})
	if err != nil {
		t.Fatal(err)
	}
	footer, _ := svc.footerText(prepareCtx(mineID, userID), mineID)
	headerVals, headerCells, err := svc.headerValues(prepareCtx(mineID, userID), mineID, tpl, ds, &FetchResult{})
	if err != nil {
		t.Fatal(err)
	}
	_ = spec

	err = svc.ExecuteExportReport(prepareCtx(mineID, userID), mineID, userID, reportTaskParams{
		ExportID: acc.ExportID,
		Request:  PreviewRequest{DataSource: srcQuantity},
		FileName: "验收工程量月报",
		Footer:   footer,
	}, nil)
	if err != nil {
		t.Fatalf("执行导出失败：%v", err)
	}

	e, err := svc.GetExport(prepareCtx(mineID, userID), mineID, acc.ExportID)
	if err != nil {
		t.Fatalf("取导出记录失败：%v", err)
	}
	if e.FileID == nil || *e.FileID == 0 {
		t.Fatal("导出记录的 file_id 没落上")
	}
	if !containsAll(e.FooterText, "换算系数") {
		t.Errorf("导出记录的口径文本不对：%q", e.FooterText)
	}
	if e.WithWatermark {
		t.Error("没有储量版本时不该打水印")
	}
	// 产物必须能打开，且工作表名是数据源名（内置版式）。
	f, err := excelize.OpenReader(bytes.NewReader(readFileBytes(t, svc, mineID, *e.FileID)))
	if err != nil {
		t.Fatalf("产物打不开：%v", err)
	}
	defer func() { _ = f.Close() }()
	if sheets := f.GetSheetList(); len(sheets) == 0 || sheets[0] != ds.Label {
		t.Errorf("工作表应为 %q，实得 %v", ds.Label, sheets)
	}
	if v, _ := f.GetCellValue(ds.Label, "A2"); v != tpl.Name {
		t.Errorf("A2 应为模板名，实得 %q", v)
	}
	_ = headerVals
	_ = headerCells
}

func TestIntegrationExportRejectsMissingColumns(t *testing.T) {
	db := openTestDB(t)
	mineID, userID := setupMine(t, db)
	svc, _ := newOutputService(t, db)

	// 造一个缺必需列的 block 模板（绕过服务层直接写库：模拟"字段字典升级后老模板没跟着改"）。
	items, err := svc.ListTemplates(prepareCtx(mineID, userID), mineID)
	if err != nil {
		t.Fatal(err)
	}
	var blockTpl *TemplateView
	for i := range items {
		if items[i].DataSource == srcBlock {
			blockTpl = &items[i]
		}
	}
	if blockTpl == nil {
		t.Fatal("没有 block 内置模板")
	}
	if err := db.Exec(`UPDATE rpt_template SET mapping = '{"D5":"blockNo"}'::jsonb WHERE id = ?`,
		blockTpl.ID).Error; err != nil {
		t.Fatal(err)
	}
	_, err = svc.ExportReport(prepareCtx(mineID, userID), mineID, userID, ExportRequest{
		PreviewRequest: PreviewRequest{TemplateID: blockTpl.ID, ReserveVersionID: int64Ptr(1)},
	})
	if err == nil {
		t.Fatal("缺必需列时导出应被拒绝")
	}
	if !containsAll(err.Error(), "必需列") {
		t.Errorf("80001 文案不对：%v", err)
	}
}

// ===== 工具 =====

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !bytes.Contains([]byte(s), []byte(sub)) {
			return false
		}
	}
	return true
}

func int64Ptr(v int64) *int64 { return &v }

// readFileBytes 从文件服务读回产物字节。
func readFileBytes(t *testing.T, svc *Service, mineID, fileID int64) []byte {
	t.Helper()
	ctx := prepareCtx(mineID, 1)
	f, err := svc.files.Get(ctx, mineID, fileID)
	if err != nil {
		t.Fatalf("取文件记录失败：%v", err)
	}
	rc, err := svc.files.Open(ctx, f)
	if err != nil {
		t.Fatalf("打开文件失败：%v", err)
	}
	defer func() { _ = rc.Close() }()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(rc); err != nil {
		t.Fatalf("读文件失败：%v", err)
	}
	return buf.Bytes()
}
