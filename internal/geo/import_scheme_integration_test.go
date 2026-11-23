package geo

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// TestIntegrationImportByMappingScheme 只传 mappingId、不传 mapping 时，
// 后端必须真的去读方案内容来对列。
//
// 旧实现把 mappingId 原样记进批次就结束，导入仍走内置别名表——
// 用一套「别名表完全不认识」的列名，就能把这两种行为区分开：
// 走了方案 → 成功；没走方案 → 报「缺必填字段 hole_no」。
func TestIntegrationImportByMappingScheme(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)
	userID := int64(1)

	ds, err := svc.CreateDataset(ctx, mineID, DatasetCreate{
		Code: "DB-MAP", Name: "方案导入库", DatasetType: "drillhole", ElementCodes: []string{"Au"},
	})
	if err != nil {
		t.Fatalf("建数据集失败：%v", err)
	}

	// 列名刻意选成别名表里没有的：孔位 / X / Y / Z / 设计孔深
	schemeMap := map[string]string{
		"孔位": "hole_no", "X": "collar_e", "Y": "collar_n", "Z": "collar_z", "设计孔深": "depth_max",
	}
	raw, err := json.Marshal(schemeMap)
	if err != nil {
		t.Fatalf("序列化方案失败：%v", err)
	}
	scheme, err := svc.CreateMapping(ctx, mineID, MappingCreate{
		Code: "MAP-01", Name: "自定义孔口表方案", TableType: "collar", Mapping: raw,
	})
	if err != nil {
		t.Fatalf("建映射方案失败：%v", err)
	}

	xlsx := buildXlsx(t, [][]any{
		{"孔位", "X", "Y", "Z", "设计孔深"},
		{"SCH-001", 452300.0, 3000300.0, 102.0, 150.0},
	})

	// 前置确认：不传映射也不传方案时，这批表头应该导不动（证明确实是靠方案救回来的）
	if _, err := svc.Import(ctx, mineID, userID, ImportRequest{
		DatasetID: ds.ID, TableType: "collar", Source: SourceExcel, AllowSkip: true,
		FileName: "custom.xlsx", Content: xlsx,
	}); err == nil {
		t.Fatal("别名表不认识的列名，不传方案时应报缺必填字段")
	} else if !strings.Contains(err.Error(), "hole_no") {
		t.Fatalf("应提示缺 hole_no，实得：%v", err)
	}

	res, err := svc.Import(ctx, mineID, userID, ImportRequest{
		DatasetID: ds.ID, TableType: "collar", Source: SourceExcel, AllowSkip: true,
		FileName: "custom.xlsx", Content: xlsx, MappingID: &scheme.ID,
	})
	if err != nil {
		t.Fatalf("只传 mappingId 应能用方案内容导成功，实得：%v", err)
	}
	if res.Status != "succeeded" || res.OkRows != 1 {
		t.Fatalf("期望 succeeded / 1 行，实得 %s / %d 行（错误 %d 条）", res.Status, res.OkRows, res.FailRows)
	}

	hole, err := svc.repo.HoleByNo(ctx, mineID, "SCH-001")
	if err != nil || hole == nil {
		t.Fatalf("孔 SCH-001 应已落库：err=%v", err)
	}
	if hole.DepthMax != 150 {
		t.Errorf("孔深应取自方案的「设计孔深」列 = 150，实得 %f", hole.DepthMax)
	}

	// 批次上的 mapping_id 必须指向真正用过的方案（审计证据）
	var batch ImportBatch
	if err := db.Where("id = ?", res.BatchID).First(&batch).Error; err != nil {
		t.Fatalf("查批次失败：%v", err)
	}
	if batch.MappingID == nil || *batch.MappingID != scheme.ID {
		t.Errorf("批次 mapping_id 应记为 %d，实得 %v", scheme.ID, batch.MappingID)
	}
}

// TestIntegrationImportRejectsMismatchedScheme 拿测斜表方案导孔口表：
// 必须报「方案与目标表不一致」并点名两张表，而不是让用户去猜为什么缺字段。
func TestIntegrationImportRejectsMismatchedScheme(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)

	ds, err := svc.CreateDataset(ctx, mineID, DatasetCreate{
		Code: "DB-MIS", Name: "方案错配库", DatasetType: "drillhole", ElementCodes: []string{"Au"},
	})
	if err != nil {
		t.Fatalf("建数据集失败：%v", err)
	}
	raw, _ := json.Marshal(map[string]string{"孔号": "hole_no", "深度": "depth", "方位角": "azimuth", "倾角": "dip"})
	scheme, err := svc.CreateMapping(ctx, mineID, MappingCreate{
		Code: "MAP-SUR", Name: "测斜方案", TableType: "survey", Mapping: raw,
	})
	if err != nil {
		t.Fatalf("建映射方案失败：%v", err)
	}

	xlsx := buildCollarXlsx(t)
	_, err = svc.Import(ctx, mineID, int64(1), ImportRequest{
		DatasetID: ds.ID, TableType: "collar", Source: SourceExcel, AllowSkip: true,
		FileName: "collar.xlsx", Content: xlsx, MappingID: &scheme.ID,
	})
	if err == nil {
		t.Fatal("方案类型与目标表不一致时应报错")
	}
	var e *errs.Error
	if !asErr(err, &e) || e.Code != errs.CodeMapNoCol {
		t.Fatalf("应报 40007（映射问题），实得：%v", err)
	}
	if !strings.Contains(e.Msg, "测斜表") || !strings.Contains(e.Msg, "孔口表") {
		t.Errorf("提示应点名两张表，实得：%s", e.Msg)
	}

	// 方案不存在：也要一口说清，而不是「数据库错误」
	ghost := int64(99999999)
	_, err = svc.Import(ctx, mineID, int64(1), ImportRequest{
		DatasetID: ds.ID, TableType: "collar", Source: SourceExcel, AllowSkip: true,
		FileName: "collar.xlsx", Content: xlsx, MappingID: &ghost,
	})
	if err == nil {
		t.Fatal("方案不存在时应报错")
	}
	if !asErr(err, &e) || e.Code != errs.CodeMapNoCol {
		t.Fatalf("方案不存在也应报 40007，实得：%v", err)
	}
}

// TestIntegrationExplicitMappingBeatsScheme 同时传 mapping 与 mappingId 时：
// 以显式映射为准，且批次上的 mapping_id 必须为 NULL——否则审计会把一次手改
// 说成一次套用。
func TestIntegrationExplicitMappingBeatsScheme(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)

	ds, err := svc.CreateDataset(ctx, mineID, DatasetCreate{
		Code: "DB-BOTH", Name: "显式优先库", DatasetType: "drillhole", ElementCodes: []string{"Au"},
	})
	if err != nil {
		t.Fatalf("建数据集失败：%v", err)
	}
	raw, _ := json.Marshal(map[string]string{"孔位": "hole_no"})
	scheme, err := svc.CreateMapping(ctx, mineID, MappingCreate{
		Code: "MAP-BOTH", Name: "残缺方案", TableType: "collar", Mapping: raw,
	})
	if err != nil {
		t.Fatalf("建映射方案失败：%v", err)
	}

	xlsx := buildCollarXlsx(t)
	res, err := svc.Import(ctx, mineID, int64(1), ImportRequest{
		DatasetID: ds.ID, TableType: "collar", Source: SourceExcel, AllowSkip: true,
		FileName: "collar.xlsx", Content: xlsx,
		Mapping: map[string]string{
			"钻孔号": "hole_no", "东坐标": "collar_e", "北坐标": "collar_n",
			"高程": "collar_z", "孔深": "depth_max",
		},
		MappingID: &scheme.ID,
	})
	if err != nil {
		t.Fatalf("显式映射应优先生效，实得：%v", err)
	}
	if res.OkRows != 2 {
		t.Fatalf("期望 2 行成功，实得 %d", res.OkRows)
	}
	var batch ImportBatch
	if err := db.Where("id = ?", res.BatchID).First(&batch).Error; err != nil {
		t.Fatalf("查批次失败：%v", err)
	}
	if batch.MappingID != nil {
		t.Errorf("手改过的映射不应再声称套用了方案，mapping_id 应为 NULL，实得 %v", *batch.MappingID)
	}
}

// buildXlsx 用给定行（首行为表头）生成单页签 xlsx。
func buildXlsx(t *testing.T, rows [][]any) []byte {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()
	sheet := "Sheet1"
	for i, row := range rows {
		cell, err := excelize.CoordinatesToCellName(1, i+1)
		if err != nil {
			t.Fatalf("定位单元格失败：%v", err)
		}
		if err := f.SetSheetRow(sheet, cell, &row); err != nil {
			t.Fatalf("写 xlsx 第 %d 行失败：%v", i+1, err)
		}
	}
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatalf("序列化 xlsx 失败：%v", err)
	}
	return buf.Bytes()
}

// TestIntegrationImportBatchErrorSummaryPersisted 批次结算必须把逐行错误写进 error_summary，
// 且空明细写 "[]" 而不是 null——界面显示"部分成功"时用户要能下钻看是哪几行。
func TestIntegrationImportBatchErrorSummaryPersisted(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)

	ds, err := svc.CreateDataset(ctx, mineID, DatasetCreate{
		Code: "DB-ERRSUM", Name: "批次明细测试库", DatasetType: "drillhole", ElementCodes: []string{"Au"},
	})
	if err != nil {
		t.Fatalf("建数据集失败：%v", err)
	}
	newBatch := func() *ImportBatch {
		b := &ImportBatch{MineID: mineID, DatasetID: ds.ID, TableType: "collar", Status: "running", CreatedBy: 1}
		if e := svc.repo.ImportBatchInsert(ctx, b); e != nil {
			t.Fatalf("建批次失败：%v", e)
		}
		return b
	}

	// ① 有错误行：原样落库并可反序列化
	b1 := newBatch()
	svc.finishBatch(ctx, b1, "partial", 10, 9, 1, 0,
		[]ImportRowError{{RowNo: 7, Field: "hole_no", Reason: "孔号 ZK9 不存在"}})
	got1, err := svc.repo.ImportBatchGet(ctx, mineID, b1.ID)
	if err != nil {
		t.Fatalf("回读批次失败：%v", err)
	}
	var parsed []ImportRowError
	if err := json.Unmarshal(got1.ErrorSummary, &parsed); err != nil {
		t.Fatalf("error_summary 不是合法 JSON：%s（%v）", got1.ErrorSummary, err)
	}
	if len(parsed) != 1 || parsed[0].RowNo != 7 || parsed[0].Field != "hole_no" {
		t.Fatalf("错误明细与入参不符：%+v", parsed)
	}

	// ② 无错误行：必须写 "[]"，不能回 null
	b2 := newBatch()
	svc.finishBatch(ctx, b2, "succeeded", 1, 1, 0, 0, nil)
	got2, err := svc.repo.ImportBatchGet(ctx, mineID, b2.ID)
	if err != nil {
		t.Fatalf("回读批次失败：%v", err)
	}
	if string(got2.ErrorSummary) != "[]" {
		t.Fatalf("空明细应为 []，实得 %s", got2.ErrorSummary)
	}
}
