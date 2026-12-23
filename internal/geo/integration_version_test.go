package geo

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// TestIntegrationVersionRollback 覆盖主线4（F-B17/F-B18）：留痕 → 提交 → 对比 → 回滚 → 锁定 → 导出。
//
// DSN 门控：未设 WEBMINE_TEST_DSN 时 skip（与主线1/2/3 的集成测试同一约定）。
//
// 断言重点不是"接口能通"，而是三条不变量：
//   - 每个提交版本的 change_seq 一定覆盖到它自己产生的最后一条变更（否则 diff 会漏 delta）；
//   - 回滚是"生成新版本 + 反向应用 delta"，被取代的版本置 obsolete、历史不删；
//   - 回滚后的净差异必须为零（改过去又改回来，diff 里不能还剩一条）。
func TestIntegrationVersionRollback(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)
	userID := int64(1)

	ds, err := svc.CreateDataset(ctx, mineID, DatasetCreate{
		Code:         "DB-VER",
		Name:         "版本测试库",
		DatasetType:  "drillhole",
		ElementCodes: []string{"Au"},
	})
	if err != nil {
		t.Fatalf("建数据集失败：%v", err)
	}

	// ① 建孔 + 2 个样品（这一批写操作会自动建 v1 并把留痕挂上去）
	g1, g2 := 1.2, 1.8
	hole, err := svc.UpsertHole(ctx, mineID, userID, HoleUpsert{
		DatasetID: ds.ID,
		HoleNo:    "ZK-001",
		HoleType:  "vertical",
		CollarE:   452000,
		CollarN:   3000000,
		CollarZ:   100,
		DepthMax:  6.4,
		Azimuth:   0,
		Dip:       -90,
		Surveys: []SurveyUpsert{
			{Depth: 0, Azimuth: 0, Dip: -90},
			{Depth: 6.4, Azimuth: 0, Dip: -90},
		},
		Samples: []SampleUpsert{
			{SampleNo: "S-001", DepthFrom: 0, DepthTo: 2, LithCode: "L1",
				Grades: []GradeUpsert{{ElementCode: "Au", Value: &g1, Unit: "g/t"}}},
			{SampleNo: "S-002", DepthFrom: 2, DepthTo: 4, LithCode: "L1",
				Grades: []GradeUpsert{{ElementCode: "Au", Value: &g2, Unit: "g/t"}}},
		},
	})
	if err != nil {
		t.Fatalf("建孔失败：%v", err)
	}

	// 留痕必须已经产生（1 孔 + 2 样品 + 2 品位 = 5 条）
	if seq, err := svc.repo.ChangeMaxSeq(ctx, ds.ID); err != nil || seq < 5 {
		t.Fatalf("应有至少 5 条变更留痕，实得 %d（err=%v）", seq, err)
	}

	// ② 提交 v2
	v2, err := svc.CreateVersion(ctx, mineID, userID, VersionCreate{DatasetID: ds.ID, Note: "初始建库"})
	if err != nil {
		t.Fatalf("提交 v2 失败：%v", err)
	}
	if v2.CommittedAt.Before(time.Now().Add(-time.Minute)) || v2.CommittedAt.After(time.Now().Add(time.Minute)) {
		t.Errorf("invalid commit time: %v", v2.CommittedAt)
	}
	if v2.ChangeSeq == 0 {
		t.Fatal("版本的 change_seq 必须冻结当前水位，不能是 0")
	}

	// ③ 修改孔深 6.4 → 8.0（只改孔，不带样品，避免样品号重复）
	if _, err := svc.UpsertHole(ctx, mineID, userID, HoleUpsert{
		ID:        hole.HoleID,
		DatasetID: ds.ID,
		HoleNo:    "ZK-001",
		HoleType:  "vertical",
		CollarE:   452000,
		CollarN:   3000000,
		CollarZ:   100,
		DepthMax:  8.0,
		Azimuth:   0,
		Dip:       -90,
		Surveys: []SurveyUpsert{
			{Depth: 0, Azimuth: 0, Dip: -90},
			{Depth: 6.4, Azimuth: 0, Dip: -90},
		},
	}); err != nil {
		t.Fatalf("改孔深失败：%v", err)
	}

	v3, err := svc.CreateVersion(ctx, mineID, userID, VersionCreate{DatasetID: ds.ID, Note: "孔深复测改为 8.0"})
	if err != nil {
		t.Fatalf("提交 v3 失败：%v", err)
	}
	if _, err := svc.ExportDataset(ctx, mineID, userID, ExportRequest{DatasetID: ds.ID, VersionID: &v2.ID}); err == nil {
		t.Error("current data must not be exported under a historical version")
	}
	current, exportErr := svc.ExportDataset(ctx, mineID, userID, ExportRequest{DatasetID: ds.ID})
	if exportErr != nil || !strings.Contains(current.FileName, "_v3_") {
		testName := ""
		if current != nil {
			testName = current.FileName
		}
		t.Errorf("current export: %s %v", testName, exportErr)
	}
	if v3.ChangeSeq <= v2.ChangeSeq {
		t.Fatalf("v3 水位应大于 v2（%d > %d）", v3.ChangeSeq, v2.ChangeSeq)
	}

	// ④ 对比 v2 → v3：一条孔口 update，depth_max 6.4 → 8.0
	diff, err := svc.DiffVersions(ctx, mineID, ds.ID, v2.ID, v3.ID)
	if err != nil {
		t.Fatalf("版本对比失败：%v", err)
	}
	if len(diff.Items) != 1 {
		t.Fatalf("v2→v3 应只有 1 条差异，实得 %d：%+v", len(diff.Items), diff.Items)
	}
	it := diff.Items[0]
	if it.TableName != TblHole || it.Op != ChangeOpUpdate || it.RowKey != "ZK-001" {
		t.Fatalf("差异应为孔口 ZK-001 的修改，实得 %+v", it)
	}
	hasDepth := false
	for _, ch := range it.Changes {
		if ch.Field == "depth_max" {
			hasDepth = true
			if ch.Before != "6.400000" || ch.After != "8.000000" {
				t.Fatalf("孔深差异应为 6.4 → 8.0，实得 %v → %v", ch.Before, ch.After)
			}
		}
	}
	if !hasDepth {
		t.Fatalf("差异里应包含 depth_max：%+v", it.Changes)
	}
	if diff.Summary[TblHole].Modified != 1 {
		t.Fatalf("孔口汇总应为修改 1 条，实得 %+v", diff.Summary[TblHole])
	}

	// ⑤ manifest：算量凭据要能锁住"哪一版、改到第几条"
	m, err := svc.DatasetManifest(ctx, mineID, ds.ID, v3.ID)
	if err != nil {
		t.Fatalf("取 manifest 失败：%v", err)
	}
	if m.VersionNo != v3.VersionNo || m.ChangeSeq != v3.ChangeSeq {
		t.Fatalf("manifest 版本信息不对：%+v", m)
	}
	if len(m.ManifestHash) != 64 {
		t.Fatalf("manifestHash 应是 64 位十六进制，实得 %q", m.ManifestHash)
	}

	// ⑥ 回滚到 v2：生成 v4，孔深恢复 6.4，v3 置 obsolete
	if _, err := svc.RollbackVersion(ctx, mineID, userID, v2.ID, "短"); err == nil {
		t.Fatal("回滚说明少于 5 字应被拒绝")
	}
	res, err := svc.RollbackVersion(ctx, mineID, userID, v2.ID, "回滚：孔深录错，恢复为 6.4")
	if err != nil {
		t.Fatalf("回滚失败：%v", err)
	}
	if res.VersionNo != v3.VersionNo+1 {
		t.Fatalf("回滚应生成 v%d，实得 v%d", v3.VersionNo+1, res.VersionNo)
	}
	if res.RevertedChanges == 0 {
		t.Fatal("回滚应至少反向应用 1 条变更")
	}

	h, err := svc.repo.HoleByNo(ctx, mineID, "ZK-001")
	if err != nil {
		t.Fatalf("回查孔失败：%v", err)
	}
	if h.DepthMax != 6.4 {
		t.Fatalf("回滚后孔深应恢复 6.4，实得 %f", h.DepthMax)
	}

	versions, err := svc.ListVersions(ctx, mineID, ds.ID)
	if err != nil {
		t.Fatalf("取版本列表失败：%v", err)
	}
	var v3After, v2After *DatasetVersion
	for i := range versions {
		switch versions[i].ID {
		case v3.ID:
			v3After = &versions[i]
		case v2.ID:
			v2After = &versions[i]
		}
	}
	if v3After == nil || v3After.Status != "obsolete" {
		t.Fatalf("被取代的 v3 应置 obsolete，实得 %+v", v3After)
	}
	if v2After == nil || v2After.Status != "committed" {
		t.Fatalf("回滚目标 v2 应保持 committed（历史不删），实得 %+v", v2After)
	}

	// ⑦ 回滚后的净差异必须为零（改过去又改回来）
	diff2, err := svc.DiffVersions(ctx, mineID, ds.ID, v2.ID, res.VersionID)
	if err != nil {
		t.Fatalf("回滚后对比失败：%v", err)
	}
	if len(diff2.Items) != 0 {
		t.Fatalf("回滚后 v2→v4 应净无变化，实得 %d 条：%+v", len(diff2.Items), diff2.Items)
	}

	// ⑧ 当前版本锁定后禁止回滚（EX-21 → 40005）
	if _, err := svc.LockVersion(ctx, mineID, res.VersionID); err != nil {
		t.Fatalf("锁定版本失败：%v", err)
	}
	if _, err := svc.RollbackVersion(ctx, mineID, userID, v2.ID, "再次回滚应被锁定拦住"); err == nil {
		t.Fatal("当前版本已锁定，回滚应报错")
	} else {
		var e *errs.Error
		if !asErr(err, &e) || e.Code != errs.CodeVersionLocked {
			t.Fatalf("应报 40005（版本已锁定），实得 %v", err)
		}
	}

	// ⑨ 导出：孔口 1 行、样品 2 行、品位 2 行；反向导出也能出文件
	exp, err := svc.ExportDataset(ctx, mineID, userID, ExportRequest{
		DatasetID: ds.ID,
		VersionID: &res.VersionID,
	})
	if err != nil {
		t.Fatalf("导出失败：%v", err)
	}
	if len(exp.Content) == 0 {
		t.Fatal("导出内容不应为空")
	}
	if exp.Rows[ExportTableCollar] != 1 || exp.Rows[ExportTableSample] != 2 || exp.Rows[ExportTableGrade] != 2 {
		t.Fatalf("导出行数不对：%+v", exp.Rows)
	}

	rev, err := svc.ExportDataset(ctx, mineID, userID, ExportRequest{
		DatasetID:     ds.ID,
		Tables:        []string{ExportTableCollar},
		ReverseExport: true,
	})
	if err != nil {
		t.Fatalf("反向导出失败：%v", err)
	}
	if len(rev.Content) == 0 || rev.Rows[ExportTableCollar] != 1 {
		t.Fatalf("反向导出结果不对：rows=%+v len=%d", rev.Rows, len(rev.Content))
	}

	// ⑩ 非法表清单要明确报错，而不是导出一个空文件
	if _, err := svc.ExportDataset(ctx, mineID, userID, ExportRequest{
		DatasetID: ds.ID,
		Tables:    []string{"unknown_table"},
	}); err == nil {
		t.Fatal("未知导出表应报错")
	}
}
