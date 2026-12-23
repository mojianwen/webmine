// block_integration_test.go M3 主线2 块段的集成回归（DSN 门控）。
//
// 覆盖一条完整链路：划分 → 重叠拦截 → 覆盖校验 → 计算（ALG-10/ALG-15）
// → 链快照 → 合并/分解 → 空集合序列化。
//
// 与 integration_test.go 同一套约定：测试库门控、自造数据、只用原生 SQL 写别的模块的表
// （架构校验禁止跨模块 import，测试文件也在扫描范围内）。
package reserve

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/kernel/scope"
	"github.com/daoyuntech/webmine/internal/platform/task"
)

func TestIntegrationBlockTaskCompleted(test *testing.T) {
	db := openTestDB(test)
	fixture := newBlockFixture(test, db)
	var userID int64
	if err := db.Raw(`INSERT INTO sys_user (tenant_id, username, display_name, password_hash)
		SELECT tenant_id, 'test-block-' || id, 'test', 'x' FROM sys_mine WHERE id=? RETURNING id`, fixture.mineID).Row().Scan(&userID); err != nil {
		test.Fatal(err)
	}
	test.Cleanup(func() {
		db.Exec(`DELETE FROM sys_task WHERE user_id=?`, userID)
		db.Exec(`DELETE FROM sys_user WHERE id=?`, userID)
	})
	ctx := scope.WithUser(scope.WithMine(context.Background(), fixture.mineID), userID)
	tasks := task.NewService(task.NewRepo(db))
	fixture.svc.WithTask(tasks)
	blocks, err := fixture.svc.Divide(ctx, fixture.mineID, userID, fixture.divideInput(false))
	if err != nil {
		test.Fatal(err)
	}
	result, err := fixture.svc.CalcBlocks(ctx, fixture.mineID, userID, fixture.calcInput(blocks.BlockIDs))
	if err != nil {
		test.Fatal(err)
	}
	view, err := tasks.Get(ctx, fixture.mineID, result.TaskID)
	if err != nil {
		test.Fatal(err)
	}
	var ref task.Result
	if view.Status != task.StatusSucceeded || view.Progress != 100 || view.FinishedAt == nil || json.Unmarshal(view.ResultRef, &ref) != nil || ref.ID == nil || *ref.ID != result.ChainID {
		test.Fatalf("status=%s progress=%d result=%s", view.Status, view.Progress, view.ResultRef)
	}
}

func TestIntegrationBlockNormalProjection(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	fixture := newBlockFixture(t, db)
	division := fixture.divideInput(false)
	division.OreDip = 20
	blocks, err := fixture.svc.Divide(ctx, fixture.mineID, 1, division)
	if err != nil {
		t.Fatal(err)
	}
	input := fixture.calcInput(blocks.BlockIDs)
	input.OreDip = 20
	if err := db.Exec(`UPDATE geo_hole SET hole_type='inclined', dip=-55, azimuth=90 WHERE mine_id=?`, fixture.mineID).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.svc.CalcBlocks(ctx, fixture.mineID, 1, input); err == nil || !strings.Contains(err.Error(), "矿体倾向") {
		t.Fatalf("missing direction: %v", err)
	}
	if err := json.Unmarshal([]byte(`{"oreDipDirection":90}`), &input); err != nil {
		t.Fatal(err)
	}
	for _, angle := range []float64{55, 79.9, 80, 90} {
		if err := db.Exec(`UPDATE geo_hole SET hole_type='inclined', dip=?, azimuth=90 WHERE mine_id=?`, -angle, fixture.mineID).Error; err != nil {
			t.Fatal(err)
		}
		result, err := fixture.svc.CalcBlocks(ctx, fixture.mineID, 1, input)
		if err != nil {
			t.Fatal(err)
		}
		actual := result.Items[0]
		expected := 400 * math.Sin((angle-20)*math.Pi/180) / math.Cos(20*math.Pi/180)
		t.Logf("dip=%.1f volume=%.6f reference=%.6f", angle, actual.Volume, expected)
		if math.Abs(actual.Volume-expected) > 0.001 || math.Abs(actual.Tonnage-expected*2.7) > 0.001 || math.Abs(actual.MetalMass["Au"]-expected*2.7*0.0035) > 0.001 {
			t.Errorf("dip=%.1f: volume=%g tonnage=%g metal=%v", angle, actual.Volume, actual.Tonnage, actual.MetalMass)
		}
	}
}

func TestBlockMeasuredOrientation(t *testing.T) {
	block := &BlockView{}
	block.BlockNo = "B-01"
	dip, azimuth, direction := -70.0, 180.0, 0.0
	segment := &SegmentThick{SegLength: 4, HoleDip: &dip, HoleAzimuth: &azimuth}
	input := &BlockCalcInput{OreDip: 20, OreDipDirection: &direction}
	for _, source := range []string{ThicknessSourceMeasuredAvg, ThicknessSourceDipConvert, ThicknessSourceExtrapolated} {
		input.ThicknessSource = source
		thickness, _, vertical, err := pickBlockThickness(block, segment, input)
		if err != nil || vertical || math.Abs(thickness-4) > 1e-9 {
			t.Fatalf("%s: thickness=%v vertical=%v err=%v", source, thickness, vertical, err)
		}
	}
	dip, azimuth = -20, 0
	if _, _, _, err := pickBlockThickness(block, segment, input); err == nil {
		t.Fatal("parallel hole must be rejected")
	}
	dip, segment.VariableOrientation = -90, true
	if _, _, _, err := pickBlockThickness(block, segment, input); err == nil {
		t.Fatal("nonuniform survey must not use collar orientation")
	}
	input.ThicknessSource, input.ManualThickness = ThicknessSourceManual, 2.5
	if thickness, _, _, err := pickBlockThickness(block, segment, input); err != nil || thickness != 2.5 {
		t.Fatalf("manual thickness: %v, %v", thickness, err)
	}
}

// seedUnitScheme 造「方案 + 系数行」并设为当前，返回 (schemeID, factorID)。
//
// 块段计算缺这两样就出不了金属量，会按 50031 拦死（不是参数错）。
// 取 g/t × t → kg：factor = 0.001，正好是现场"品位乘吨位除一千"的口算方式。
func seedUnitScheme(t *testing.T, db *gorm.DB, mineID int64) (int64, int64) {
	t.Helper()
	var schemeID int64
	if err := db.Raw(`
		INSERT INTO prj_unit_scheme (mine_id, code, name, grade_unit, ore_unit, metal_unit, density_unit, is_current, footer_text)
		VALUES (?, 'U-AU', '金矿常用单位', 'g/t', 't', 'kg', 't/m3', true, 'Au 品位 g/t，金属量 kg')
		RETURNING id`, mineID).Scan(&schemeID).Error; err != nil {
		t.Fatalf("造单位方案失败：%v", err)
	}
	var factorID int64
	if err := db.Raw(`
		INSERT INTO prj_unit_factor (mine_id, grade_unit, ore_unit, metal_unit, factor, formula_text)
		VALUES (?, 'g/t', 't', 'kg', 0.001, 'w = Q × C / 1000')
		RETURNING id`, mineID).Scan(&factorID).Error; err != nil {
		t.Fatalf("造换算系数失败：%v", err)
	}
	return schemeID, factorID
}

// seedBlockSegment 造一个矿段（挂在给定孔上），返回 segmentID。
//
// 块段厚度的唯一实测来源就是矿段（seg_length = depth_to - depth_from），
// 所以计算用例必须有它，否则只能走"手工厚度"那条退化路径。
func seedBlockSegment(t *testing.T, db *gorm.DB, mineID, projectID, versionID, schemeID, holeID int64,
	segNo string, from, to float64, grade float64, lith string) int64 {
	t.Helper()
	var segID int64
	if err := db.Raw(`
		INSERT INTO res_segment (mine_id, project_id, dataset_version_id, cutoff_scheme_id, hole_id,
		                        segment_no, depth_from, depth_to, grades, lith_code, reserve_category, delineate_mode)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?::jsonb, ?, 'measured', 'grade')
		RETURNING id`,
		mineID, projectID, versionID, schemeID, holeID, segNo, from, to,
		`{"Au":`+ftoa(grade)+`}`, lith).Scan(&segID).Error; err != nil {
		t.Fatalf("造矿段失败：%v", err)
	}
	return segID
}

// ftoa 极简 float→字符串（只用于拼 jsonb 字面量，避免为一处引入 strconv 别名）。
func ftoa(v float64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// blockFixture 一次性备好块段链路需要的全部前置数据。
type blockFixture struct {
	svc       *Service
	mineID    int64
	projectID int64
	versionID int64
	schemeID  int64
	segID     int64
	unitID    int64
	factorID  int64
}

func newBlockFixture(t *testing.T, db *gorm.DB) *blockFixture {
	t.Helper()
	svc := NewService(NewRepo(db))
	ctx := context.Background()

	mineID := setupMine(t, db)
	projectID := seedProject(t, db, mineID)
	datasetID, versionID := seedDataset(t, db, mineID, projectID, "DB-BLK")
	holeID := seedHole(t, db, mineID, datasetID, "ZK-B01", -90, alg08Samples())

	scheme, err := svc.CreateCutoffScheme(ctx, mineID, 1, func() CutoffSchemeCreate {
		in := schemeCreate(projectID, "IND-BLK", 1.0)
		in.SetCurrent = true
		return in
	}())
	if err != nil {
		t.Fatalf("造方案失败：%v", err)
	}
	unitID, factorID := seedUnitScheme(t, db, mineID)
	segID := seedBlockSegment(t, db, mineID, projectID, versionID, scheme.ID, holeID,
		"SEG-B01", 0, 4, 3.5, "ORE")

	return &blockFixture{
		svc: svc, mineID: mineID, projectID: projectID, versionID: versionID,
		schemeID: scheme.ID, segID: segID, unitID: unitID, factorID: factorID,
	}
}

// divideInput 两个相邻 10×10 方块（A 在左、B 在右，共边 x=10）。
func (f *blockFixture) divideInput(withTarget bool) BlockDivideInput {
	in := BlockDivideInput{
		ProjectID:       f.projectID,
		SourceMode:      BlockSourceManual,
		ReserveCategory: CategoryMeasured,
		OreDip:          30,
		Blocks: []BlockShapeInput{
			{BlockNo: "B-A", Coordinates: square(0, 0, 10), SegmentID: f.segID, HoleCount: 1},
			{BlockNo: "B-B", Coordinates: square(10, 0, 10), SegmentID: f.segID, HoleCount: 1},
		},
	}
	if withTarget {
		in.TargetArea = 200
	}
	return in
}

// calcInput 面积×配套厚度的标准口径：水平投影面积 + 垂直厚度（ALG-10 第一对）。
func (f *blockFixture) calcInput(blockIDs []int64) BlockCalcInput {
	return BlockCalcInput{
		ProjectID:        f.projectID,
		BlockIDs:         blockIDs,
		DatasetVersionID: f.versionID,
		CutoffSchemeID:   f.schemeID,
		ThicknessType:    "vertical",
		ProjectionType:   "horizontal",
		UnitSchemeID:     f.unitID,
		UnitFactorID:     f.factorID,
		DensityMode:      "manual",
		DensityValue:     2.7,
		OreDip:           30,
		ElementCode:      "Au",
	}
}

// TestIntegrationBlockDivideCovers 划分：面积由 PostGIS 现算、覆盖校验通过、批内撞号被拦。
func TestIntegrationBlockDivideCovers(t *testing.T) {
	db := openTestDB(t)
	f := newBlockFixture(t, db)
	ctx := context.Background()

	res, err := f.svc.Divide(ctx, f.mineID, 1, f.divideInput(true))
	if err != nil {
		t.Fatalf("划分失败：%v", err)
	}
	if res.Created != 2 {
		t.Fatalf("应建 2 个块段，实际 %d", res.Created)
	}
	// 面积必须是 ST_Area 现算的 100，不是前端传来的
	for _, a := range res.Areas {
		if !almostEqual(a.Area, 100, 1e-6) {
			t.Errorf("块段 %s 面积 %.6f，期望 100", a.BlockNo, a.Area)
		}
	}
	if !almostEqual(res.TotalArea, 200, 1e-6) {
		t.Errorf("总面积 %.6f，期望 200", res.TotalArea)
	}
	// 覆盖校验：正好 200 = 目标 200，必须通过
	if res.Coverage == nil || !res.Coverage.Passed {
		t.Fatalf("覆盖校验应通过：%+v", res.Coverage)
	}
	if !almostEqual(res.Coverage.DiffRate, 0, 1e-9) {
		t.Errorf("面积差应为 0，实际 %v", res.Coverage.DiffRate)
	}

	// 新块段状态必须是 pending（否则会带着上次的面积出现在旧结果里）
	list, err := f.svc.ListBlocks(ctx, f.mineID, BlockQuery{ProjectID: f.projectID, Page: 1, Size: 50})
	if err != nil {
		t.Fatalf("块段列表失败：%v", err)
	}
	if list.Total != 2 {
		t.Fatalf("列表应有 2 行，实际 %d", list.Total)
	}
	for _, b := range list.Items {
		if b.CalcStatus != BlockCalcPending {
			t.Errorf("块段 %s 状态 %s，期望 pending", b.BlockNo, b.CalcStatus)
		}
	}

	// 批内撞号：整批回滚，不能留下半批块段
	dup := f.divideInput(false)
	dup.Blocks = []BlockShapeInput{
		{BlockNo: "B-C", Coordinates: square(100, 100, 10), ReserveCategory: CategoryMeasured},
		{BlockNo: "B-C", Coordinates: square(200, 200, 10), ReserveCategory: CategoryMeasured},
	}
	_, err = f.svc.Divide(ctx, f.mineID, 1, dup)
	wantCode(t, err, errs.CodeCodeDup, "批内块段号重复")

	// 数量没变化（说明确实整批回滚了）
	list, _ = f.svc.ListBlocks(ctx, f.mineID, BlockQuery{ProjectID: f.projectID, Page: 1, Size: 50})
	if list.Total != 2 {
		t.Errorf("撞号失败后块段数应为 2，实际 %d（事务没回滚？）", list.Total)
	}
}

// TestIntegrationBlockDivideRejectsOverlap 重叠必须硬拦——重叠等于同一块矿算两遍。
//
// 用「切一半压上去」这种最常见的手误：新块覆盖旧块左半边。
func TestIntegrationBlockDivideRejectsOverlap(t *testing.T) {
	db := openTestDB(t)
	f := newBlockFixture(t, db)
	ctx := context.Background()

	if _, err := f.svc.Divide(ctx, f.mineID, 1, f.divideInput(false)); err != nil {
		t.Fatalf("首次划分失败：%v", err)
	}

	// 与 B-A 重叠一半
	overlap := BlockDivideInput{
		ProjectID:       f.projectID,
		SourceMode:      BlockSourceManual,
		ReserveCategory: CategoryIndicated,
		OreDip:          30,
		Blocks: []BlockShapeInput{
			{BlockNo: "B-X", Coordinates: square(5, 0, 10), ReserveCategory: CategoryIndicated},
		},
	}
	_, err := f.svc.Divide(ctx, f.mineID, 1, overlap)
	wantCode(t, err, errs.CodeBlockGap, "与已有块段重叠")

	// 批内自重叠：两块自己压在一起
	self := BlockDivideInput{
		ProjectID:       f.projectID,
		SourceMode:      BlockSourceManual,
		ReserveCategory: CategoryMeasured,
		OreDip:          30,
		Blocks: []BlockShapeInput{
			{BlockNo: "B-Y1", Coordinates: square(500, 500, 10), ReserveCategory: CategoryMeasured},
			{BlockNo: "B-Y2", Coordinates: square(505, 505, 10), ReserveCategory: CategoryMeasured},
		},
	}
	_, err = f.svc.Divide(ctx, f.mineID, 1, self)
	wantCode(t, err, errs.CodeBlockGap, "同一批次内块段重叠")

	// 相邻（共边但不重叠）必须放过——不然手工划块根本没法用
	touch := BlockDivideInput{
		ProjectID:       f.projectID,
		SourceMode:      BlockSourceManual,
		ReserveCategory: CategoryMeasured,
		OreDip:          30,
		Blocks: []BlockShapeInput{
			{BlockNo: "B-Z", Coordinates: square(20, 0, 10), ReserveCategory: CategoryMeasured},
		},
	}
	if _, err := f.svc.Divide(ctx, f.mineID, 1, touch); err != nil {
		t.Fatalf("共边相邻的块段被误判成重叠：%v", err)
	}
}

// TestIntegrationBlockCalcAlg10 计算：三厚度 → 体积 → 吨位 → 金属量，逐项对账。
//
// 算例：A_h=100 m²、Tm=4 m、α=30°、体重 2.7、品位 3.5 g/t、系数 0.001
//
//	Tv = 4/cos30 = 4.618802153517006
//	V  = 100 × Tv = 461.8802153517006
//	Q  = V × 2.7 = 1247.0765814495917
//	M  = Q × 3.5 × 0.001 = 4.364768035073571 kg
func TestIntegrationBlockCalcAlg10(t *testing.T) {
	db := openTestDB(t)
	f := newBlockFixture(t, db)
	ctx := context.Background()

	div, err := f.svc.Divide(ctx, f.mineID, 1, f.divideInput(false))
	if err != nil {
		t.Fatalf("划分失败：%v", err)
	}

	res, err := f.svc.CalcBlocks(ctx, f.mineID, 1, f.calcInput(div.BlockIDs))
	if err != nil {
		t.Fatalf("计算失败：%v", err)
	}
	if res.ChainID == 0 {
		t.Fatal("计算必须落一条计算链（BR-01）")
	}
	if len(res.Items) != 2 {
		t.Fatalf("应有 2 条块段结果，实际 %d", len(res.Items))
	}

	const (
		// 孔 dip=-90（垂直孔）穿 α=30° 的倾斜矿体：沿孔长 4 m 天生就是垂直厚度 Tv，
		// 不再按旧口径把它当"真厚度"除 cosα（那会得到 Tv=4.6188 的物理不可能值）。
		// 见 docs/16：近垂直孔（|dip|≥80°）的沿孔长 ≈ 垂直厚度。
		wantTv = 4.0
		wantTm = 3.4641016151377544 // = 4·cos30°（真厚度反推）
		wantV  = 400.0              // A_h × Tv = 100 × 4
		wantQ  = 1080.0             // V × 2.7
		wantM  = 3.78               // Q × 3.5 g/t × 0.001
	)
	for _, it := range res.Items {
		if !almostEqual(it.AreaValue, 100, 1e-6) {
			t.Errorf("块段 %s 面积 %.6f，期望 100", it.BlockNo, it.AreaValue)
		}
		if it.AreaType != AreaTypeHorizontal {
			t.Errorf("块段 %s 面积口径 %s，期望 horizontal", it.BlockNo, it.AreaType)
		}
		// 近垂直孔口径：真厚度 = Tv·cosα = 4·cos30°（反推，落库 round3）
		if !almostEqual(it.ThicknessTrue, round3(wantTm), 1e-9) {
			t.Errorf("块段 %s 真厚度 %.9f，期望 %.9f（Tv·cosα 反推）", it.BlockNo, it.ThicknessTrue, round3(wantTm))
		}
		// thickness_* 是 numeric(12,3)，落库前统一 round3（体积仍用未舍入值算，见 ALG-10 C5）
		if !almostEqual(it.ThicknessVertical, round3(wantTv), 1e-9) {
			t.Errorf("块段 %s 垂直厚度 %.9f，期望 %.9f", it.BlockNo, it.ThicknessVertical, round3(wantTv))
		}
		if !almostEqual(it.ThicknessUsed, it.ThicknessVertical, 1e-9) {
			t.Errorf("块段 %s 采用的厚度 %.9f 应等于垂直厚度 %.9f", it.BlockNo, it.ThicknessUsed, it.ThicknessVertical)
		}
		if !almostEqual(it.Volume, wantV, 1e-4) {
			t.Errorf("块段 %s 体积 %.6f，期望 %.6f", it.BlockNo, it.Volume, wantV)
		}
		if !almostEqual(it.Tonnage, wantQ, 1e-4) {
			t.Errorf("块段 %s 吨位 %.6f，期望 %.6f", it.BlockNo, it.Tonnage, wantQ)
		}
		if !almostEqual(it.MetalMass["Au"], wantM, 1e-6) {
			t.Errorf("块段 %s 金属量 %.9f，期望 %.9f", it.BlockNo, it.MetalMass["Au"], wantM)
		}
		if it.ThicknessSource != ThicknessSourceMeasuredAvg {
			t.Errorf("厚度来源应为实测，实际 %s", it.ThicknessSource)
		}
	}

	// 汇总（ALG-15）：两块的合计必须是单块的 2 倍
	if res.Summary.BlockCount != 2 {
		t.Errorf("汇总块段数 %d，期望 2", res.Summary.BlockCount)
	}
	if !almostEqual(res.Summary.TotalTonnage, wantQ*2, 1e-3) {
		t.Errorf("总吨位 %.6f，期望 %.6f", res.Summary.TotalTonnage, wantQ*2)
	}
	// 平均品位必须是金属量加权，不是算术平均；两块品位相同所以也等于 3.5
	if !almostEqual(res.Summary.AvgGrade, 3.5, 1e-9) {
		t.Errorf("平均品位 %.9f，期望 3.5", res.Summary.AvgGrade)
	}
	if len(res.Summary.ByCategory) != 1 || res.Summary.ByCategory[0].ReserveCategory != CategoryMeasured {
		t.Errorf("分类别汇总不符：%+v", res.Summary.ByCategory)
	}

	// 计算链快照：口径、公式、版本、系数一个都不能少
	chain, err := f.svc.ChainGet(ctx, f.mineID, res.ChainID)
	if err != nil {
		t.Fatalf("取计算链失败：%v", err)
	}
	if chain.ThicknessType != "vertical" || chain.ProjectionType != "horizontal" {
		t.Errorf("计算链口径不符：%s / %s", chain.ThicknessType, chain.ProjectionType)
	}
	if chain.VolumeFormula == nil || *chain.VolumeFormula != "A_h*Tv" {
		t.Errorf("体积公式应落库为 A_h*Tv，实际 %v", chain.VolumeFormula)
	}
	if chain.UnitFactorID != f.factorID || chain.UnitSchemeID != f.unitID {
		t.Errorf("计算链未记录单位方案/系数：%d / %d", chain.UnitSchemeID, chain.UnitFactorID)
	}
	if chain.DensityValue == nil || !almostEqual(*chain.DensityValue, 2.7, 1e-9) {
		t.Errorf("计算链体重 %v，期望 2.7", chain.DensityValue)
	}
	if chain.InputManifest == nil {
		t.Error("计算链必须带输入凭据（BR-01）")
	}

	// 块段状态被推到 calculated
	list, _ := f.svc.ListBlocks(ctx, f.mineID, BlockQuery{ProjectID: f.projectID, Page: 1, Size: 50})
	for _, b := range list.Items {
		if b.CalcStatus != BlockCalcCalculated {
			t.Errorf("块段 %s 状态 %s，期望 calculated", b.BlockNo, b.CalcStatus)
		}
	}

	// API-108：按链取整批结果，与计算返回同形
	batch, err := f.svc.CalcBatchGet(ctx, f.mineID, res.ChainID)
	if err != nil {
		t.Fatalf("取整批结果失败：%v", err)
	}
	if len(batch.Items) != 2 || !almostEqual(batch.Summary.TotalTonnage, res.Summary.TotalTonnage, 1e-6) {
		t.Errorf("整批结果与计算返回不一致：%d 行 / 吨位 %.6f", len(batch.Items), batch.Summary.TotalTonnage)
	}

	// 历史链列表（PG-45 选历史结果）
	chains, err := f.svc.ChainList(ctx, f.mineID, f.projectID, ChainTypeBlock, 10)
	if err != nil {
		t.Fatalf("取计算链列表失败：%v", err)
	}
	if len(chains) != 1 || chains[0].ID != res.ChainID {
		t.Errorf("计算链列表不符：%+v", chains)
	}
}

// TestIntegrationBlockCalcPairingRejected 口径配错必须在读库前就拦（EX-31）。
func TestIntegrationBlockCalcPairingRejected(t *testing.T) {
	db := openTestDB(t)
	f := newBlockFixture(t, db)
	ctx := context.Background()

	div, err := f.svc.Divide(ctx, f.mineID, 1, f.divideInput(false))
	if err != nil {
		t.Fatalf("划分失败：%v", err)
	}

	bad := f.calcInput(div.BlockIDs)
	bad.ThicknessType = "horizontal" // 水平面积 × 水平厚度 = 体积错 30%~200%
	_, err = f.svc.CalcBlocks(ctx, f.mineID, 1, bad)
	wantCode(t, err, errs.CodeAreaThickBad, "水平面积配水平厚度")
}

// TestIntegrationBlockMergeSplit 合并与分解：相邻才许合、正好两块才算拆。
func TestIntegrationBlockMergeSplit(t *testing.T) {
	db := openTestDB(t)
	f := newBlockFixture(t, db)
	ctx := context.Background()

	div, err := f.svc.Divide(ctx, f.mineID, 1, f.divideInput(false))
	if err != nil {
		t.Fatalf("划分失败：%v", err)
	}

	// 不相邻：先造一块远处的小块，与 A 合并必然分片
	far, err := f.svc.Divide(ctx, f.mineID, 1, BlockDivideInput{
		ProjectID:       f.projectID,
		SourceMode:      BlockSourceManual,
		ReserveCategory: CategoryIndicated,
		OreDip:          30,
		Blocks: []BlockShapeInput{
			{BlockNo: "B-FAR", Coordinates: square(1000, 1000, 10), ReserveCategory: CategoryIndicated},
		},
	})
	if err != nil {
		t.Fatalf("造远块失败：%v", err)
	}
	_, err = f.svc.MergeBlocks(ctx, f.mineID, 1, MergeBlocksInput{
		BlockIDs: []int64{div.BlockIDs[0], far.BlockIDs[0]}, Reason: "试合并",
	})
	wantCode(t, err, errs.CodeGeomBad, "不相邻块段合并")

	// 相邻：A + B → 20×10 = 200 m²，类别取最低（indicated < measured）
	merged, err := f.svc.MergeBlocks(ctx, f.mineID, 1, MergeBlocksInput{
		BlockIDs: div.BlockIDs, Reason: "相邻同类段合并", KeepNo: "B-MERGED",
	})
	if err != nil {
		t.Fatalf("合并失败：%v", err)
	}
	if merged.BlockNo != "B-MERGED" {
		t.Errorf("合并后块段号 %s，期望 B-MERGED", merged.BlockNo)
	}
	if merged.ReserveCategory != CategoryMeasured {
		t.Errorf("两块都是 measured，合并后仍应是 measured，实际 %s", merged.ReserveCategory)
	}
	if merged.AreaHorizontal == nil || !almostEqual(*merged.AreaHorizontal, 200, 1e-6) {
		t.Errorf("合并后面积应为 200，实际 %v", merged.AreaHorizontal)
	}
	if merged.CalcStatus != BlockCalcPending {
		t.Errorf("合并后必须回到 pending（否则新面积会带进旧结果），实际 %s", merged.CalcStatus)
	}
	// 旧块段软删：列表里只剩合并块 + 远块
	list, _ := f.svc.ListBlocks(ctx, f.mineID, BlockQuery{ProjectID: f.projectID, Page: 1, Size: 50})
	if list.Total != 2 {
		t.Errorf("合并后应剩 2 块（合并块 + 远块），实际 %d", list.Total)
	}

	// 分解：用竖线 x=10 把它切成两块 10×10
	parts, err := f.svc.SplitBlock(ctx, f.mineID, 1, merged.ID, SplitBlockInput{
		Blade:  [][2]float64{{10, -5}, {10, 15}},
		Reason: "按勘探线再分",
	})
	if err != nil {
		t.Fatalf("分解失败：%v", err)
	}
	if len(parts) != 2 {
		t.Fatalf("应拆成 2 块，实际 %d", len(parts))
	}
	var sum float64
	for _, p := range parts {
		if p.AreaHorizontal != nil {
			sum += *p.AreaHorizontal
		}
		if p.CalcStatus != BlockCalcPending {
			t.Errorf("分解出的块段状态应 pending，实际 %s", p.CalcStatus)
		}
	}
	// 面积守恒：拆完面积之和必须等于原块段面积（不然就是丢了或重了）
	if !almostEqual(sum, 200, 1e-6) {
		t.Errorf("拆分后面积之和 %.6f，期望 200（面积不守恒）", sum)
	}

	// 切不动：切割线完全在块段外面 → 必须报错，不能"假装成功只生成一块"
	_, err = f.svc.SplitBlock(ctx, f.mineID, 1, parts[0].ID, SplitBlockInput{
		Blade:  [][2]float64{{1000, 1000}, {1001, 1001}},
		Reason: "切不动",
	})
	if err == nil {
		t.Fatal("切不动的切割线必须报错")
	}
}

// TestIntegrationBlocksEmptyIsJSONArray 空集合必须序列化成 []，不是 null。
//
// 这一条是矿段列表那次线上事故的同类防护：Go 的 nil slice → JSON null →
// 前端 .filter() 直接崩（Cannot read properties of null）。
func TestIntegrationBlocksEmptyIsJSONArray(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()

	mineID := setupMine(t, db)
	// 每次都是新租户新矿山，项目号用默认的即可（uq 是按 mine_id 分的）
	projectID := seedProject(t, db, mineID)

	pg, err := svc.ListBlocks(ctx, mineID, BlockQuery{ProjectID: projectID, Page: 1, Size: 10})
	if err != nil {
		t.Fatalf("空列表查询失败：%v", err)
	}
	b, err := json.Marshal(pg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"items":[]`) {
		t.Errorf("空列表应序列化为 items:[]，实际 %s", b)
	}

	chains, err := svc.ChainList(ctx, mineID, projectID, ChainTypeBlock, 10)
	if err != nil {
		t.Fatalf("空链列表查询失败：%v", err)
	}
	b2, _ := json.Marshal(chains)
	if string(b2) != "[]" {
		t.Errorf("空计算链列表应为 []，实际 %s", b2)
	}
}
