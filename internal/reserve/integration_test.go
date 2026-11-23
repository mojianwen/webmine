// integration_test.go M3 主线1 的集成回归（DSN 门控，未设则 skip）。
//
// 为什么这个包的集成测试要自己造 geo 数据（原生 SQL）而不是调 geo 服务：
// 架构校验（internal/arch）禁止业务模块之间互相 import，测试文件同样被扫描。
// 所以这里按「消费者视角」直接写 geo_* 表，与 repo.go 只读它们的口径一致。
package reserve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/platform"
)

// openTestDB 连测试库（与 project/geo 同一套门控）：
//
//	WEBMINE_TEST_DSN=postgres://postgres:pwd@localhost:5432/webmine_test?sslmode=disable
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("WEBMINE_TEST_DSN"))
	if dsn == "" {
		t.Skip("未设置 WEBMINE_TEST_DSN，跳过 M3 集成测试")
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

// ensureSchema 保证测试库已迁到代码要求的版本（迁移幂等，重复跑无副作用）。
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

// setupMine 造独立租户 + 矿山，返回 mineID（带时间戳后缀，重复跑不互踩）。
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
		// 外键反向清理：res_* → geo_* → prj_* → sys_*
		db.Exec(`DELETE FROM res_segment_evidence WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM res_segment WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM res_cutoff_item WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM res_cutoff_scheme WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM geo_sample_grade WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM geo_sample WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM geo_hole WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM geo_dataset_version WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM geo_dataset WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM prj_project WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM prj_crs WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM prj_vdatum WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM sys_mine WHERE id = ?`, mineID)
		db.Exec(`DELETE FROM sys_tenant WHERE id = ?`, tenantID)
	})
	return mineID
}

// seedProject 造「基准 + 坐标系 + 储量项目」，返回 projectID。
//
// 不用 project 服务是因为跨模块 import 会被架构校验拦下（见文件头）。
func seedProject(t *testing.T, db *gorm.DB, mineID int64) int64 {
	t.Helper()
	var vdatumID, crsID int64
	if err := db.Raw(`
		INSERT INTO prj_vdatum (mine_id, code, name, vdatum_type, is_current)
		VALUES (?, '1985', '1985 国家高程', '1985_national', true) RETURNING id`,
		mineID).Scan(&vdatumID).Error; err != nil {
		t.Fatalf("造高程基准失败：%v", err)
	}
	if err := db.Raw(`
		INSERT INTO prj_crs (mine_id, code, name, epsg, proj_string, zone_no, zone_width, is_current)
		VALUES (?, 'CGCS2000-3-34', 'CGCS2000 3度带 34带', 4543,
		        '+proj=tmerc +lon_0=102 +x_0=500000 +ellps=GRS80 +units=m +no_defs', 34, 3, true)
		RETURNING id`, mineID).Scan(&crsID).Error; err != nil {
		t.Fatalf("造坐标系失败：%v", err)
	}
	var projectID int64
	if err := db.Raw(`
		INSERT INTO prj_project (mine_id, code, name, project_type, calc_year, crs_id, vdatum_id)
		VALUES (?, 'P-2026', '2026 年储量核实', 'reserve', 2026, ?, ?) RETURNING id`,
		mineID, crsID, vdatumID).Scan(&projectID).Error; err != nil {
		t.Fatalf("造项目失败：%v", err)
	}
	return projectID
}

// seedDataset 造「数据集 + 已提交版本」，返回 (datasetID, versionID)。
func seedDataset(t *testing.T, db *gorm.DB, mineID, projectID int64, code string) (int64, int64) {
	t.Helper()
	var datasetID int64
	if err := db.Raw(`
		INSERT INTO geo_dataset (mine_id, project_id, code, name, dataset_type, element_codes, primary_element)
		VALUES (?, ?, ?, ?, 'drillhole', '{Au}'::varchar(64)[], 'Au') RETURNING id`,
		mineID, projectID, code, code+" 钻孔库").Scan(&datasetID).Error; err != nil {
		t.Fatalf("造数据集失败：%v", err)
	}
	var versionID int64
	if err := db.Raw(`
		INSERT INTO geo_dataset_version (mine_id, dataset_id, version_no, note, status, committed_by)
		VALUES (?, ?, 1, '初始版本', 'committed', 1) RETURNING id`,
		mineID, datasetID).Scan(&versionID).Error; err != nil {
		t.Fatalf("造数据集版本失败：%v", err)
	}
	if err := db.Exec(`UPDATE geo_dataset SET current_version_id = ? WHERE id = ?`,
		versionID, datasetID).Error; err != nil {
		t.Fatalf("绑定当前版本失败：%v", err)
	}
	return datasetID, versionID
}

// sampleSpec 样品规格（深度区间 + 品位 + 岩性）。
type sampleSpec struct {
	no    string
	from  float64
	to    float64
	grade float64
	lith  string
	// mode 非空表示该样品被特高品位处理过（cap/separate/exclude）
	mode string
}

// seedHole 造一个钻孔及其样品与品位，返回 holeID。
//
// collar 用 ST_MakePoint 直接构造：geo_hole.collar 是 geometry(PointZ,0)。
func seedHole(t *testing.T, db *gorm.DB, mineID, datasetID int64, holeNo string, dip float64, samples []sampleSpec) int64 {
	t.Helper()
	var depthMax float64
	for _, s := range samples {
		if s.to > depthMax {
			depthMax = s.to
		}
	}
	var holeID int64
	if err := db.Raw(`
		INSERT INTO geo_hole (mine_id, dataset_id, hole_no, hole_type, collar, depth_max, azimuth, dip)
		VALUES (?, ?, ?, 'vertical', ST_SetSRID(ST_MakePoint(452000, 3000000, 100), 0), ?, 0, ?)
		RETURNING id`,
		mineID, datasetID, holeNo, depthMax, dip).Scan(&holeID).Error; err != nil {
		t.Fatalf("造钻孔 %s 失败：%v", holeNo, err)
	}
	for _, s := range samples {
		var sampleID int64
		if err := db.Raw(`
			INSERT INTO geo_sample (mine_id, dataset_id, hole_id, sample_no, depth_from, depth_to, lith_code)
			VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id`,
			mineID, datasetID, holeID, s.no, s.from, s.to, s.lith).Scan(&sampleID).Error; err != nil {
			t.Fatalf("造样品 %s 失败：%v", s.no, err)
		}
		var mode any
		if s.mode != "" {
			mode = s.mode
		}
		// is_processed 是 topgrade_mode 的冗余布尔位，ck_grade_processed_sync 要求二者同步
		if err := db.Exec(`
			INSERT INTO geo_sample_grade
				(mine_id, dataset_id, sample_id, element_code, grade_raw, grade_value,
				 grade_unit, topgrade_mode, is_processed)
			VALUES (?, ?, ?, 'Au', ?, ?, 'g/t', ?, ?)`,
			mineID, datasetID, sampleID, s.grade, s.grade, mode, s.mode != "").Error; err != nil {
			t.Fatalf("造品位 %s 失败：%v", s.no, err)
		}
	}
	return holeID
}

// alg08Samples ALG-08 设计算例的 6 个样品（0~5.4 m，品位 4.0/0.2/2.6/0.1/3.2/0.3）。
//
// 真值见 pkg/calc/delineate_test.go：段 [0,4.4]、waste 1.2、Au 2.2955。
func alg08Samples() []sampleSpec {
	return []sampleSpec{
		{"S-01", 0.0, 0.8, 4.0, "MAG", ""},
		{"S-02", 0.8, 1.4, 0.2, "MAG", ""},
		{"S-03", 1.4, 3.0, 2.6, "MAG", ""},
		{"S-04", 3.0, 3.6, 0.1, "MAG", ""},
		{"S-05", 3.6, 4.4, 3.2, "MAG", ""},
		{"S-06", 4.4, 5.4, 0.3, "MAG", ""},
	}
}

// schemeCreate 一份与 ALG-08 一致（但倾角取合法值 30°）的方案入参。
//
// 为什么不是 0°：ck_cutoff_dip 要求 (0,90)，0° 会让水平厚度无穷大。
// 倾角只影响厚度折算（factor=sin60≈0.866），不影响段边界与加权品位，所以
// ALG-08 的真值仍可拿来断言。
func schemeCreate(projectID int64, code string, cutoff float64) CutoffSchemeCreate {
	return CutoffSchemeCreate{
		ProjectID:                 projectID,
		Code:                      code,
		Name:                      "2026 年 Au 工业指标 " + code,
		ElementCode:               "Au",
		CutoffGrade:               cutoff,
		IndustrialGrade:           f64(2.0),
		MinMinableThickness:       1.0,
		WastePartingThickness:     2.0,
		MaxInternalWasteThickness: 1.0,
		OreDip:                    30,
		ThicknessType:             "true",
		ProjectionType:            "horizontal",
		DensityMode:               "lith_avg",
	}
}

// wantCode 断言错误码。
func wantCode(t *testing.T, err error, want int, scene string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s：期望错误码 %d，实际没报错", scene, want)
	}
	var e *errs.Error
	if !errors.As(err, &e) {
		t.Fatalf("%s：期望业务错误，实际是 %T：%v", scene, err, err)
	}
	if e.Code != want {
		t.Fatalf("%s：错误码 %d，期望 %d（%s）", scene, e.Code, want, e.Msg)
	}
}

// TestIntegrationCutoffSchemeFlow 指标方案：建 → 列表（含 is_current）→ 预演 → 回写预览 → 重码。
func TestIntegrationCutoffSchemeFlow(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)
	projectID := seedProject(t, db, mineID)
	datasetID, versionID := seedDataset(t, db, mineID, projectID, "DB-CUT")
	seedHole(t, db, mineID, datasetID, "ZK-001", -90, alg08Samples())

	// ① 建方案（设为当前）
	scheme, err := svc.CreateCutoffScheme(ctx, mineID, 1, func() CutoffSchemeCreate {
		in := schemeCreate(projectID, "IND-A", 1.0)
		in.SetCurrent = true
		in.Items = []CutoffItemInput{
			{ZoneDim: "lithology", ZoneCode: "MAG", CutoffGrade: f64(0.8)},
		}
		return in
	}())
	if err != nil {
		t.Fatalf("建方案失败：%v", err)
	}
	if scheme.ID == 0 || !scheme.IsCurrent {
		t.Fatalf("方案应落库且为当前方案：%+v", scheme)
	}

	// ② 列表：分区分项一次带齐，且 is_current 排在最前
	list, err := svc.ListCutoffSchemes(ctx, mineID, projectID)
	if err != nil {
		t.Fatalf("方案列表失败：%v", err)
	}
	if len(list) != 1 || len(list[0].Items) != 1 || list[0].Items[0].ZoneCode != "MAG" {
		t.Fatalf("方案列表/分区分项不符：%+v", list)
	}

	// ③ 重码：同项目内 code 唯一（23505 → 40001）
	_, err = svc.CreateCutoffScheme(ctx, mineID, 1, schemeCreate(projectID, "IND-A", 1.2))
	wantCode(t, err, errs.CodeCodeDup, "同项目内方案编号重复")

	// ④ 未保存预演：一套指标先看效果，不落库
	draft, err := svc.PreviewCutoffDraft(ctx, mineID, 1, schemeCreate(projectID, "IND-DRAFT", 1.0),
		PreviewRequest{DatasetVersionID: versionID})
	if err != nil {
		t.Fatalf("未保存预演失败：%v", err)
	}
	if draft.SegmentCount != 1 || draft.HoleCount != 1 || draft.Samples != 6 {
		t.Fatalf("预演计数不符：段 %d / 孔 %d / 样品 %d", draft.SegmentCount, draft.HoleCount, draft.Samples)
	}
	if list2, _ := svc.ListCutoffSchemes(ctx, mineID, projectID); len(list2) != 1 {
		t.Fatalf("未保存预演不应落库，方案数变成 %d", len(list2))
	}

	// ⑤ 已保存方案预演：结果回写 preview 字段
	pre, err := svc.PreviewCutoffByScheme(ctx, mineID, 1, scheme.ID, PreviewRequest{DatasetVersionID: versionID})
	if err != nil {
		t.Fatalf("方案预演失败：%v", err)
	}
	if pre.SegmentCount != 1 {
		t.Fatalf("预演应得 1 段，实得 %d", pre.SegmentCount)
	}
	if len(pre.PerHole) != 1 || pre.PerHole[0].HoleNo != "ZK-001" {
		t.Fatalf("逐孔摘要不符：%+v", pre.PerHole)
	}
	after, _ := svc.ListCutoffSchemes(ctx, mineID, projectID)
	if after[0].Preview == nil || after[0].Preview.SegmentCount != 1 {
		t.Fatalf("预演结果未回写到方案：%+v", after[0].Preview)
	}

	// ⑥ 草稿版本不能作为圈矿输入（40005）
	var draftVersionID int64
	if err := db.Raw(`
		INSERT INTO geo_dataset_version (mine_id, dataset_id, version_no, note, status, committed_by)
		VALUES (?, ?, 2, '草稿', 'draft', 1) RETURNING id`,
		mineID, datasetID).Scan(&draftVersionID).Error; err != nil {
		t.Fatalf("造草稿版本失败：%v", err)
	}
	_, err = svc.PreviewCutoffDraft(ctx, mineID, 1, schemeCreate(projectID, "IND-X", 1.0),
		PreviewRequest{DatasetVersionID: draftVersionID})
	wantCode(t, err, errs.CodeVersionLocked, "草稿版本预演")

	// ⑦ 指标不合理时预演直接 50020（边界品位高于工业品位）
	bad := schemeCreate(projectID, "IND-BAD", 1.0)
	bad.CutoffGrade = 3.0
	_, err = svc.PreviewCutoffDraft(ctx, mineID, 1, bad, PreviewRequest{DatasetVersionID: versionID})
	wantCode(t, err, errs.CodeCutoffBad, "边界品位高于工业品位")

	// ⑧ 边界品位高到圈不出矿：0 段 + 提示（EX-27，不是错误）
	nothing := schemeCreate(projectID, "IND-HIGH", 1.0)
	nothing.CutoffGrade = 50
	nothing.IndustrialGrade = f64(60)
	res0, err := svc.PreviewCutoffDraft(ctx, mineID, 1, nothing, PreviewRequest{DatasetVersionID: versionID})
	if err != nil {
		t.Fatalf("0 段预演不应报错：%v", err)
	}
	if res0.SegmentCount != 0 || len(res0.Warnings) == 0 {
		t.Fatalf("应 0 段并给提示，实得 %+v", res0)
	}
}

// TestIntegrationDelineateAndSegmentFlow 圈矿 → 矿段列表/详情/理由链 → 覆盖策略 → 拆分/合并/改边界。
func TestIntegrationDelineateAndSegmentFlow(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)
	projectID := seedProject(t, db, mineID)
	datasetID, versionID := seedDataset(t, db, mineID, projectID, "DB-DEL")
	seedHole(t, db, mineID, datasetID, "ZK-001", -90, alg08Samples())

	scheme, err := svc.CreateCutoffScheme(ctx, mineID, 1, schemeCreate(projectID, "IND-1", 1.0))
	if err != nil {
		t.Fatalf("建方案失败：%v", err)
	}

	// ① 圈矿（grade 方式）
	req := DelineateRequest{
		ProjectID:        projectID,
		DatasetVersionID: versionID,
		CutoffSchemeID:   scheme.ID,
		Mode:             ModeGrade,
		ReserveCategory:  CategoryMeasured,
	}
	res, err := svc.CreateDelineation(ctx, mineID, 1, req)
	if err != nil {
		t.Fatalf("圈矿失败：%v", err)
	}
	if res.SegmentCount != 1 {
		t.Fatalf("应圈出 1 段，实得 %d（warnings=%v）", res.SegmentCount, res.Warnings)
	}
	if !almostEqual(res.TotalLength, 4.4, 1e-3) {
		t.Fatalf("总长应为 4.400 m，实得 %.4f", res.TotalLength)
	}
	if !almostEqual(res.AvgGrade, 2.2955, 1e-3) {
		t.Fatalf("加权品位应为 2.2955，实得 %.6f", res.AvgGrade)
	}

	// ② 列表 + 详情 + 理由链
	page, err := svc.ListSegments(ctx, mineID, SegmentQuery{ProjectID: projectID, Page: 1, Size: 20})
	if err != nil {
		t.Fatalf("矿段列表失败：%v", err)
	}
	if page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("矿段列表应有 1 条，实得 %d", page.Total)
	}
	first := page.Items[0]
	if first.HoleNo != "ZK-001" {
		t.Fatalf("列表应带孔号，实得 %q", first.HoleNo)
	}
	if !almostEqual(first.SegLength, 4.4, 1e-3) {
		t.Fatalf("seg_length（生成列）应为 4.400，实得 %.4f", first.SegLength)
	}
	if !almostEqual(first.WasteLength, 1.2, 1e-3) {
		t.Fatalf("夹石长度应为 1.200，实得 %.4f", first.WasteLength)
	}
	if first.ReserveCategory != CategoryMeasured {
		t.Fatalf("储量类别应为 measured，实得 %q", first.ReserveCategory)
	}

	detail, err := svc.GetSegment(ctx, mineID, first.ID)
	if err != nil {
		t.Fatalf("矿段详情失败：%v", err)
	}
	if detail.HoleNo != "ZK-001" {
		t.Fatalf("详情应带孔号，实得 %q", detail.HoleNo)
	}
	if len(detail.Evidence) == 0 {
		t.Fatal("详情必须带理由链（BR-01 可追溯）")
	}
	var kinds []string
	for _, e := range detail.Evidence {
		kinds = append(kinds, e.Kind)
		if e.Reason == "" {
			t.Errorf("理由链第 %d 条缺中文说明", e.Seq)
		}
	}
	if !contains(kinds, "start") || !contains(kinds, "end") {
		t.Fatalf("理由链应含 start/end，实得 %v", kinds)
	}

	// ③ 覆盖策略 reject：已有有效矿段时必须拒（50023）
	reqReject := req
	reqReject.OverwritePolicy = OverwriteReject
	_, err = svc.CreateDelineation(ctx, mineID, 1, reqReject)
	wantCode(t, err, errs.CodeSegmentOverlap, "reject 策略下有存量矿段")

	// ④ 覆盖策略 supersede：旧段置 superseded，有效段仍只有 1 条
	reqSuper := req
	reqSuper.OverwritePolicy = OverwriteSupersede
	res2, err := svc.CreateDelineation(ctx, mineID, 1, reqSuper)
	if err != nil {
		t.Fatalf("supersede 圈矿失败：%v", err)
	}
	if res2.Superseded != 1 {
		t.Fatalf("应取代 1 条旧段，实得 %d", res2.Superseded)
	}
	if p2, _ := svc.ListSegments(ctx, mineID, SegmentQuery{ProjectID: projectID}); p2.Total != 1 {
		t.Fatalf("supersede 后有效矿段应仍为 1 条，实得 %d", p2.Total)
	}
	superseded, err := svc.ListSegments(ctx, mineID, SegmentQuery{ProjectID: projectID, Status: SegmentSuperseded})
	if err != nil {
		t.Fatalf("历史矿段列表失败：%v", err)
	}
	if superseded.Total != 1 {
		t.Fatalf("历史段应保留 1 条（BR-01 历史不删），实得 %d", superseded.Total)
	}

	// ⑤ 拆分：在 2.2 m 处拆成两条
	page, _ = svc.ListSegments(ctx, mineID, SegmentQuery{ProjectID: projectID})
	seedSeg := page.Items[0]
	parts, err := svc.SplitSegment(ctx, mineID, 1, seedSeg.ID, SplitRequest{SplitDepth: 2.2, Reason: "按岩性界线拆开"})
	if err != nil {
		t.Fatalf("拆分失败：%v", err)
	}
	if len(parts) != 2 {
		t.Fatalf("拆分应得 2 段，实得 %d", len(parts))
	}
	if !almostEqual(parts[0].DepthFrom, 0, 1e-3) || !almostEqual(parts[0].DepthTo, 2.2, 1e-3) {
		t.Fatalf("左段区间应为 [0,2.2]，实得 [%.3f,%.3f]", parts[0].DepthFrom, parts[0].DepthTo)
	}
	if !almostEqual(parts[1].DepthFrom, 2.2, 1e-3) || !almostEqual(parts[1].DepthTo, 4.4, 1e-3) {
		t.Fatalf("右段区间应为 [2.2,4.4]，实得 [%.3f,%.3f]", parts[1].DepthFrom, parts[1].DepthTo)
	}
	for _, p := range parts {
		if !p.IsManual || p.ManualReason == nil {
			t.Fatalf("拆分产物必须标手工并带理由：%+v", p.Segment)
		}
	}
	if p3, _ := svc.ListSegments(ctx, mineID, SegmentQuery{ProjectID: projectID}); p3.Total != 2 {
		t.Fatalf("拆分后有效段应为 2 条，实得 %d", p3.Total)
	}

	// ⑥ 拆分深度必须落在段内（等于端点也不行）
	_, err = svc.SplitSegment(ctx, mineID, 1, parts[0].ID, SplitRequest{SplitDepth: 0, Reason: "越界测试"})
	wantCode(t, err, errs.CodeBadParam, "拆分深度等于段起点")

	// ⑦ 手工改边界造成重叠 → 50023（DB EXCLUDE 兜底）
	_, err = svc.PatchSegment(ctx, mineID, 1, parts[1].ID, SegmentPatch{
		DepthFrom:    f64(2.0),
		ManualReason: "往左挪 0.2 m",
	})
	wantCode(t, err, errs.CodeSegmentOverlap, "改边界造成区间重叠")

	// ⑧ 合并：把两段并回一段，必须给理由
	if _, err = svc.MergeSegments(ctx, mineID, 1, MergeRequest{
		SegmentIDs: []int64{parts[0].ID, parts[1].ID},
	}); err == nil {
		t.Fatal("合并缺理由时应报错")
	}
	merged, err := svc.MergeSegments(ctx, mineID, 1, MergeRequest{
		SegmentIDs: []int64{parts[0].ID, parts[1].ID},
		Reason:     "岩性界线经复核不成立，并回",
	})
	if err != nil {
		t.Fatalf("合并失败：%v", err)
	}
	if !almostEqual(merged.DepthFrom, 0, 1e-3) || !almostEqual(merged.DepthTo, 4.4, 1e-3) {
		t.Fatalf("合并后区间应为 [0,4.4]，实得 [%.3f,%.3f]", merged.DepthFrom, merged.DepthTo)
	}
	if !merged.IsManual || merged.ManualReason == nil {
		t.Fatal("合并产物必须标手工并带理由")
	}
	// 合并段品位是长度加权：两段品位相同（拆自同一段），应为 2.2955
	var grades map[string]float64
	if err := json.Unmarshal(merged.Grades, &grades); err != nil {
		t.Fatalf("合并段品位解析失败：%v", err)
	}
	if !almostEqual(grades["Au"], 2.2955, 1e-3) {
		t.Fatalf("合并后加权品位应为 2.2955，实得 %.6f", grades["Au"])
	}
	if p4, _ := svc.ListSegments(ctx, mineID, SegmentQuery{ProjectID: projectID}); p4.Total != 1 {
		t.Fatalf("合并后有效段应为 1 条，实得 %d", p4.Total)
	}

	// ⑨ 手工改边界（合法）：把终点从 4.4 收到 4.0
	patched, err := svc.PatchSegment(ctx, mineID, 1, merged.ID, SegmentPatch{
		DepthTo:      f64(4.0),
		ManualReason: "尾端高品位样按边界品位重新核对后收紧",
		Version:      merged.Version,
	})
	if err != nil {
		t.Fatalf("改边界失败：%v", err)
	}
	if !almostEqual(patched.DepthTo, 4.0, 1e-3) {
		t.Fatalf("改后终点应为 4.000，实得 %.3f", patched.DepthTo)
	}
	if patched.DelineateMode != ModeManual || !patched.IsManual {
		t.Fatalf("手工调整后应标 manual：%q / %v", patched.DelineateMode, patched.IsManual)
	}

	// ⑩ 乐观锁：拿旧 version 再改一次必须被拒（40005）
	_, err = svc.PatchSegment(ctx, mineID, 1, merged.ID, SegmentPatch{
		DepthTo:      f64(3.8),
		ManualReason: "用旧版本号再改一次",
		Version:      merged.Version,
	})
	wantCode(t, err, errs.CodeVersionLocked, "旧版本号改边界")

	// ⑪ 圈矿方式非法（手工必须走 PATCH）→ 10001
	badMode := req
	badMode.Mode = ModeManual
	_, err = svc.CreateDelineation(ctx, mineID, 1, badMode)
	wantCode(t, err, errs.CodeBadParam, "圈矿方式为 manual")

	// ⑫ 方案与项目不匹配 → 10001
	otherProject := seedProject2(t, db, mineID, "P-2027")
	wrong := req
	wrong.ProjectID = otherProject
	_, err = svc.CreateDelineation(ctx, mineID, 1, wrong)
	wantCode(t, err, errs.CodeBadParam, "方案不属于该项目")
}

// TestIntegrationLithologyAndExclude 岩性硬边界与 exclude（特高品位剔除）不并入夹石。
//
// 两孔对比，锁住 ALG-08 的两条「合并不允许」规则（C4）：
//
//	ZK-LITH  0~1 m 品位 4.0 的 MAG + 1~2 m 品位 9.0 的 SED + 2~3 m 品位 4.0 的 MAG
//	         → combined + 白名单{MAG} 时中间那段是硬边界，品位再高也切 2 段
//	ZK-EXCL  0~1 m 4.0 + 1~2 m topgrade_mode=exclude 的 8.0 + 2~3.5 m 3.0
//	         → 剔除段是废石且不可并入夹石（长度 1 m < 上限 1.5 m 也不并）
//
// 夹石上限刻意放宽到 1.5 m：若实现漏了 noJoin，两孔都会被并回 1 段，用例必红。
func TestIntegrationLithologyAndExclude(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)
	projectID := seedProject(t, db, mineID)
	datasetID, versionID := seedDataset(t, db, mineID, projectID, "DB-MIX")

	seedHole(t, db, mineID, datasetID, "ZK-LITH", -90, []sampleSpec{
		{"L-01", 0.0, 1.0, 4.0, "MAG", ""},
		{"L-02", 1.0, 2.0, 9.0, "SED", ""},
		{"L-03", 2.0, 3.0, 4.0, "MAG", ""},
	})
	seedHole(t, db, mineID, datasetID, "ZK-EXCL", -90, []sampleSpec{
		{"E-01", 0.0, 1.0, 4.0, "MAG", ""},
		{"E-02", 1.0, 2.0, 8.0, "MAG", "exclude"},
		{"E-03", 2.0, 3.5, 3.0, "MAG", ""},
	})

	scheme, err := svc.CreateCutoffScheme(ctx, mineID, 1, func() CutoffSchemeCreate {
		in := schemeCreate(projectID, "IND-MIX", 1.0)
		in.MaxInternalWasteThickness = 1.5
		in.WastePartingThickness = 2.0
		return in
	}())
	if err != nil {
		t.Fatalf("建方案失败：%v", err)
	}

	res, err := svc.CreateDelineation(ctx, mineID, 1, DelineateRequest{
		ProjectID:        projectID,
		DatasetVersionID: versionID,
		CutoffSchemeID:   scheme.ID,
		Mode:             ModeCombined,
		LithCodes:        []string{"MAG"},
	})
	if err != nil {
		t.Fatalf("圈矿失败：%v", err)
	}

	page, err := svc.ListSegments(ctx, mineID, SegmentQuery{ProjectID: projectID, Page: 1, Size: 50})
	if err != nil {
		t.Fatalf("矿段列表失败：%v", err)
	}
	byHole := map[string]int{}
	for _, it := range page.Items {
		byHole[it.HoleNo]++
	}
	// 岩性白名单外的 SED 段是硬边界：MAG[0,1] + MAG[2,3]
	if byHole["ZK-LITH"] != 2 {
		t.Errorf("岩性硬边界应切 2 段，实得 %d（段数统计 %+v）", byHole["ZK-LITH"], byHole)
	}
	// exclude 段是废石且不可并入夹石：4.0 段 + 3.0 段，中间 1 m 被剔掉
	if byHole["ZK-EXCL"] != 2 {
		t.Errorf("exclude 段应把矿体切成 2 段，实得 %d", byHole["ZK-EXCL"])
	}
	if res.SegmentCount != 4 {
		t.Errorf("两孔合计应 4 段，实得 %d", res.SegmentCount)
	}
	// 段上必须记岩性：报告要按岩性出表
	for _, it := range page.Items {
		if it.HoleNo == "ZK-LITH" && (it.LithCode == nil || *it.LithCode != "MAG") {
			t.Errorf("ZK-LITH 的段岩性应为 MAG，实得 %v", it.LithCode)
		}
	}
	// exclude 段不能计入段平均品位：两段品位都是 4.0 / 3.0，不该被 8.0 拉高
	for _, it := range page.Items {
		if it.HoleNo != "ZK-EXCL" {
			continue
		}
		var g map[string]float64
		if err := json.Unmarshal(it.Grades, &g); err != nil {
			t.Fatalf("品位解析失败：%v", err)
		}
		if g["Au"] > 4.01 {
			t.Errorf("exclude 样品不应计入段平均品位，段 %s 品位 %.4f", it.SegmentNo, g["Au"])
		}
	}
}

// ===== 小工具 =====

func almostEqual(a, b, eps float64) bool {
	d := a - b
	if d < 0 {
		d = -d
	}
	return d <= eps
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

func seedProject2(t *testing.T, db *gorm.DB, mineID int64, code string) int64 {
	t.Helper()
	var crsID, vdatumID int64
	if err := db.Raw(`SELECT crs_id, vdatum_id FROM prj_project WHERE mine_id = ? LIMIT 1`, mineID).
		Row().Scan(&crsID, &vdatumID); err != nil {
		t.Fatalf("取三件套失败：%v", err)
	}
	var id int64
	if err := db.Raw(`
		INSERT INTO prj_project (mine_id, code, name, project_type, calc_year, crs_id, vdatum_id)
		VALUES (?, ?, ?, 'reserve', 2027, ?, ?) RETURNING id`,
		mineID, code, code, crsID, vdatumID).Scan(&id).Error; err != nil {
		t.Fatalf("造第二个项目失败：%v", err)
	}
	return id
}

// TestIntegrationEmptyListIsJSONArray 零条记录时列表必须回 []，不能是 null。
//
// 对应 PG-42 线上事故：项目刚建、还没圈矿时 items 是 null，前端页脚汇总在渲染期
// 调 items.filter() 抛 TypeError，整页白屏。这条必须走真 SQL：GORM 把零行 Scan 到
// nil 切片的行为单测模拟不出来（正是它把 null 漏到了线上）。
func TestIntegrationEmptyListIsJSONArray(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	projectID := seedProject(t, db, mineID)
	repo := NewRepo(db)
	ctx := context.Background()

	assertHas := func(name string, v any, want string) {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("%s 序列化失败：%v", name, err)
		}
		if !strings.Contains(string(b), want) {
			t.Fatalf("%s 期望含 %s，实得 %s", name, want, string(b))
		}
	}

	// ① 矿段列表（事故现场）
	rows, total, err := repo.SegmentList(ctx, mineID, SegmentQuery{ProjectID: projectID, Page: 1, Size: 50})
	if err != nil {
		t.Fatalf("SegmentList 失败：%v", err)
	}
	if total != 0 || len(rows) != 0 {
		t.Fatalf("新项目不该有矿段，实得 total=%d len=%d", total, len(rows))
	}
	if rows == nil {
		t.Fatal("SegmentList 零行时返回 nil 切片，JSON 会变成 null")
	}
	assertHas("矿段列表", &Page[SegmentView]{Items: nonNil(rows), Total: total, Page: 1, Size: 50}, `"items":[]`)

	// ② 圈矿方案列表
	schemes, err := repo.CutoffSchemeList(ctx, mineID, projectID)
	if err != nil {
		t.Fatalf("CutoffSchemeList 失败：%v", err)
	}
	if schemes == nil {
		t.Fatal("CutoffSchemeList 零行时返回 nil 切片")
	}
	assertHas("方案列表", map[string]any{"items": schemes}, `"items":[]`)

	// ③ 分区分项（方案还没建，按不存在的方案号取）
	items, err := repo.CutoffItemList(ctx, 9_000_000_000)
	if err != nil {
		t.Fatalf("CutoffItemList 失败：%v", err)
	}
	if items == nil {
		t.Fatal("CutoffItemList 零行时返回 nil 切片")
	}
	assertHas("分区分项", map[string]any{"items": items}, `"items":[]`)

	// ④ 矿段理由链（详情弹窗里直接渲染 evidence.length）
	ev, err := repo.EvidenceList(ctx, 9_000_000_000)
	if err != nil {
		t.Fatalf("EvidenceList 失败：%v", err)
	}
	if ev == nil {
		t.Fatal("EvidenceList 零行时返回 nil 切片")
	}
	assertHas("理由链", &SegmentDetail{Evidence: nonNil(ev)}, `"evidence":[]`)
}
