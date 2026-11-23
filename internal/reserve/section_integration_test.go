// section_integration_test.go M3 主线3 断面法的集成回归（DSN 门控）。
//
// 覆盖一条完整链路：切制 → 轮廓 → 面积 → 计算（ALG-12）→ 整批拒绝 → 两法对比（ALG-14）。
//
// 与主线1/2 同一套约定：自造数据、读别的模块的表用原生 SQL
// （架构校验禁止跨模块 import，测试文件也在扫描范围内）。
//
// 本文件同时记录两条「当前产品流程碰不到」的分支，别误以为它们被这里覆盖了：
//
//	① γ > 5° 的分段梯形（subdivided）：一个系列内所有断面共用同一方位角
//	   （res_section.azimuth 由系列写入），所以 γ 恒为 0，积分时永远走不到这支。
//	   要走到它，得先有「逐断面改方位角」的入口（勘探线不平行是常态，属待补能力）。
//	② 尖灭于线的楔形（wedge）：它的入口条件是「一端面积 ≤ 0 且该端有实测轮廓」，
//	   而保存轮廓时面积为 0 会被 50007 拦下（面积 0 = 顶点共线事故，故意拦的）。
//	   锥形（cone）走的是「零轮廓断面」，可以走通，见 TestIntegrationSectionCalcAlg12。
//
// 这两支的算法正确性由 pkg/calc/section_test.go 逐条钉死（含设计算例
// 24000 / 16000 / 21750），这里不重复。
package reserve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// ===== 夹具 =====

// sectionFixture 一套断面法链路的前置数据（与块段夹具同一个矿山/项目，
// 因为两法对比要求两侧口径可比，跨矿山根本比不了）。
type sectionFixture struct {
	svc       *Service
	db        *gorm.DB
	mineID    int64
	projectID int64
	datasetID int64
	versionID int64
	holeID    int64
	schemeID  int64
	segID     int64
	unitID    int64
	factorID  int64
}

// newSectionFixture 备好矿山/项目/数据集/钻孔/方案/单位/矿段。
//
// 矿段是必需品而不是摆设：断面没有逐面品位，品位只能按矿段长度加权取
// （见 section_calc_service.go 文件头），没有矿段就算不出金属量。
func newSectionFixture(t *testing.T, db *gorm.DB) *sectionFixture {
	t.Helper()
	svc := NewService(NewRepo(db))
	ctx := context.Background()

	mineID := setupMine(t, db)
	projectID := seedProject(t, db, mineID)
	datasetID, versionID := seedDataset(t, db, mineID, projectID, "DB-SEC")
	holeID := seedHole(t, db, mineID, datasetID, "ZK-S01", -90, alg08Samples())

	scheme, err := svc.CreateCutoffScheme(ctx, mineID, 1, func() CutoffSchemeCreate {
		in := schemeCreate(projectID, "IND-SEC", 1.0)
		in.SetCurrent = true
		return in
	}())
	if err != nil {
		t.Fatalf("造方案失败：%v", err)
	}
	unitID, factorID := seedUnitScheme(t, db, mineID)
	segID := seedBlockSegment(t, db, mineID, projectID, versionID, scheme.ID, holeID,
		"SEG-S01", 0, 4, 3.5, "ORE")

	return &sectionFixture{
		svc: svc, db: db, mineID: mineID, projectID: projectID,
		datasetID: datasetID, versionID: versionID, holeID: holeID,
		schemeID: scheme.ID, segID: segID, unitID: unitID, factorID: factorID,
	}
}

// rectUV 断面局部坐标下的矩形（U=水平距基线，V=高程）。
func rectUV(u, v, w, h float64) [][2]float64 {
	return [][2]float64{{u, v}, {u + w, v}, {u + w, v + h}, {u, v + h}}
}

// makeSeries 建一个系列，并按 areas 逐条存矿体轮廓（=0 表示该断面无矿）。
//
// 面积用 rectUV(0, 0, area/20, 20) 造：宽 area/20、高 20，面积正好等于 area，
// 且宽度不会超出切制出的位置线长（位置线至少 20 m，见 halfLen 的下限）。
func (f *sectionFixture) makeSeries(t *testing.T, azimuth, spacing, start, end float64, areas []float64) *SectionSeriesResult {
	t.Helper()
	ctx := context.Background()
	res, err := f.svc.CreateSectionSeries(ctx, f.mineID, 1, SectionSeriesCreateInput{
		ProjectID: f.projectID, Name: fmt.Sprintf("方位%v间距%v", azimuth, spacing),
		DirectionMode: SectionDirectionAzimuth, Azimuth: azimuth, Spacing: spacing,
		StartStation: start, EndStation: end, CutThickness: 3,
		DatasetVersionID: f.versionID,
	})
	if err != nil {
		t.Fatalf("建断面系列失败：%v", err)
	}
	for i, area := range areas {
		if area <= 0 || i >= len(res.Sections) {
			continue
		}
		sec := res.Sections[i]
		_, serr := f.svc.SaveSectionPolygons(ctx, f.mineID, 1, sec.ID, SectionPolygonsInput{
			Version: sec.Version,
			Polygons: []SectionPolygonInput{{
				PolygonNo: "P1", Kind: PolygonKindOre,
				Coordinates: rectUV(0, 0, area/20, 20),
			}},
		})
		if serr != nil {
			t.Fatalf("断面 %s 保存轮廓失败：%v", sec.SectionNo, serr)
		}
	}
	return res
}

// calcInput 断面法计算的入参（手工体重，避免依赖体重样表）。
func (f *sectionFixture) calcInput(seriesID int64, density float64) SectionCalcInput {
	return SectionCalcInput{
		SeriesID: seriesID, ProjectID: f.projectID,
		DatasetVersionID: f.versionID, CutoffSchemeID: f.schemeID,
		UnitFactorID: f.factorID, DensityMode: "manual", DensityValue: density,
		ElementCode: "Au", GradePolicy: GradePolicyBlockAvg,
	}
}

// ===== ① 切制 =====

// TestIntegrationSectionSeriesCut 切制：桩号序列、断面号、条数、相邻间距。
//
// 算例取设计原文的 0~1500 / 50 m：条数必须是 31（不是 30 也不是 32），
// 断面号 0线 … 1500线，相邻两条位置线的垂直距离恰好 50 m。
func TestIntegrationSectionSeriesCut(t *testing.T) {
	db := openTestDB(t)
	f := newSectionFixture(t, db)
	ctx := context.Background()

	res, err := f.svc.CreateSectionSeries(ctx, f.mineID, 1, SectionSeriesCreateInput{
		ProjectID: f.projectID, Name: "0~1500 主断面",
		DirectionMode: SectionDirectionAzimuth, Azimuth: 90,
		Spacing: 50, StartStation: 0, EndStation: 1500,
		DatasetVersionID: f.versionID,
	})
	if err != nil {
		t.Fatalf("切制失败：%v", err)
	}
	if len(res.Sections) != 31 {
		t.Fatalf("0~1500 按 50 m 间距应切 31 条断面，实得 %d", len(res.Sections))
	}
	if res.Series.SectionCount != 31 {
		t.Errorf("系列上的 section_count 应回写为 31，实得 %d", res.Series.SectionCount)
	}
	if res.Series.Code != "SS1" {
		t.Errorf("未给编码时应自动编号 SS1，实得 %q", res.Series.Code)
	}
	for i, sec := range res.Sections {
		want := float64(i) * 50
		if !almostEqual(sec.Station, want, 1e-9) {
			t.Fatalf("第 %d 条桩号 %.9f，期望 %.9f（浮点容差没起到作用？）", i+1, sec.Station, want)
		}
		if wantNo := sectionNoOf(want); sec.SectionNo != wantNo {
			t.Fatalf("第 %d 条断面号 %q，期望 %q", i+1, sec.SectionNo, wantNo)
		}
		if strings.TrimSpace(sec.TraceWKT) == "" {
			t.Fatalf("断面 %s 没有位置线", sec.SectionNo)
		}
	}
	if res.Sections[0].SectionNo != "0线" || res.Sections[30].SectionNo != "1500线" {
		t.Errorf("首末断面号应为 0线/1500线，实得 %q/%q",
			res.Sections[0].SectionNo, res.Sections[30].SectionNo)
	}

	// 相邻两条的垂直距离必须等于间距（位置线是平行的，ST_Distance 就是间距）
	d, err := f.svc.repo.SectionTraceDistance(ctx, res.Sections[0].ID, res.Sections[1].ID)
	if err != nil {
		t.Fatalf("取断面间距失败：%v", err)
	}
	if !almostEqual(d, 50, 1e-6) {
		t.Errorf("相邻断面垂直距离 %.6f，期望 50", d)
	}

	// 范围用钻孔孔口包络框兜底时，必须给出提示（块段还没划，断面线可能偏短）
	if len(res.Warnings) == 0 {
		t.Error("项目无块段时应提示范围来源")
	}

	// 编码撞车 → 40001；桩号区间只能切出 1 条 → 50011
	_, err = f.svc.CreateSectionSeries(ctx, f.mineID, 1, SectionSeriesCreateInput{
		ProjectID: f.projectID, Code: "SS1", Name: "重码",
		DirectionMode: SectionDirectionAzimuth, Azimuth: 90,
		Spacing: 50, StartStation: 0, EndStation: 100,
		DatasetVersionID: f.versionID,
	})
	wantCode(t, err, errs.CodeCodeDup, "断面系列编码重复")

	_, err = f.svc.CreateSectionSeries(ctx, f.mineID, 1, SectionSeriesCreateInput{
		ProjectID: f.projectID, Name: "太短",
		DirectionMode: SectionDirectionAzimuth, Azimuth: 90,
		Spacing: 50, StartStation: 0, EndStation: 40,
		DatasetVersionID: f.versionID,
	})
	wantCode(t, err, errs.CodeSectionTooFew, "桩号区间只能切 1 条断面")

	// 列表要带"已闭合几条 / 面积合计"（PG-46 顶部卡片）
	list, err := f.svc.ListSectionSeries(ctx, f.mineID, f.projectID)
	if err != nil {
		t.Fatalf("系列列表失败：%v", err)
	}
	if len(list) != 1 || list[0].SectionCount != 31 {
		t.Errorf("系列列表不符：%+v", list)
	}
}

// ===== ② 轮廓与面积（ALG-11）=====

// TestIntegrationSectionPolygonArea 轮廓三条几何关 + 净面积回写。
//
// 算例取 ALG-11 的设计算例：矿体 66 m²、夹石 6 m² → 净面积 60 m²。
// 净面积是断面法真正用的面积，夹石不扣会让储量虚高。
func TestIntegrationSectionPolygonArea(t *testing.T) {
	db := openTestDB(t)
	f := newSectionFixture(t, db)
	ctx := context.Background()

	series := f.makeSeries(t, 90, 50, 0, 50, nil)
	secs, err := f.svc.ListSections(ctx, f.mineID, series.Series.ID)
	if err != nil || len(secs) != 2 {
		t.Fatalf("系列应有 2 条断面：err=%v n=%d", err, len(secs))
	}
	target := secs[0]

	res, err := f.svc.SaveSectionPolygons(ctx, f.mineID, 1, target.ID, SectionPolygonsInput{
		Version: target.Version,
		Polygons: []SectionPolygonInput{
			{PolygonNo: "P1", Kind: PolygonKindOre, Coordinates: rectUV(0, 0, 11, 6)},  // 66
			{PolygonNo: "P2", Kind: PolygonKindWaste, Coordinates: rectUV(2, 1, 3, 2)}, // 6
		},
	})
	if err != nil {
		t.Fatalf("保存轮廓失败：%v", err)
	}
	if !almostEqual(res.TotalArea, 60, 1e-6) {
		t.Fatalf("净面积应为 66-6=60 m²，实得 %.6f", res.TotalArea)
	}
	if res.PolygonCount != 2 || !res.IsClosed {
		t.Errorf("回执不符：%d 条 / closed=%v", res.PolygonCount, res.IsClosed)
	}
	if res.Version != target.Version+1 {
		t.Errorf("版本应 +1（%d → %d），实得 %d", target.Version, target.Version+1, res.Version)
	}

	detail, err := f.svc.GetSection(ctx, f.mineID, target.ID)
	if err != nil {
		t.Fatalf("取断面详情失败：%v", err)
	}
	if detail.Section.AreaTotal == nil || !almostEqual(*detail.Section.AreaTotal, 60, 1e-6) {
		t.Errorf("断面 area_total 未回写为 60：%v", detail.Section.AreaTotal)
	}
	if len(detail.Polygons) != 2 {
		t.Errorf("详情应带 2 条轮廓，实得 %d", len(detail.Polygons))
	}

	// 汇总查询（计算时用的那条 LATERAL）必须给出一致的净面积
	sums, err := f.svc.repo.SectionSummariesBySeries(ctx, f.mineID, series.Series.ID)
	if err != nil {
		t.Fatalf("取断面摘要失败：%v", err)
	}
	if !almostEqual(deref(sums[0].AreaTotal), 60, 1e-6) || !sums[0].IsClosed {
		t.Errorf("摘要面积/闭合不符：area=%v closed=%v", deref(sums[0].AreaTotal), sums[0].IsClosed)
	}
	// 第二条还没画轮廓：面积 0、不是"未闭合"（这点直接决定尖灭能不能算）
	if sums[1].PolygonCount != 0 || deref(sums[1].AreaTotal) != 0 {
		t.Errorf("空断面应为 0 面积 0 轮廓，实得 %d / %v", sums[1].PolygonCount, deref(sums[1].AreaTotal))
	}

	// 三条几何关：自交 → 50007；顶点不足 → 50004；夹石 ≥ 矿体 → 50007
	_, err = f.svc.SaveSectionPolygons(ctx, f.mineID, 1, target.ID, SectionPolygonsInput{
		Version: res.Version,
		Polygons: []SectionPolygonInput{{
			PolygonNo: "P1", Kind: PolygonKindOre,
			// 非对称蝴蝶结：鞋带面积不为 0（=3，能过面积关），但 ST_IsValid=false
			Coordinates: [][2]float64{{0, 0}, {10, 0}, {1, 3}, {9, 3}},
		}},
	})
	wantCode(t, err, errs.CodeSectionSelfInt, "轮廓自交")

	_, err = f.svc.SaveSectionPolygons(ctx, f.mineID, 1, target.ID, SectionPolygonsInput{
		Version: res.Version,
		Polygons: []SectionPolygonInput{{
			PolygonNo: "P1", Kind: PolygonKindOre, Coordinates: [][2]float64{{0, 0}, {10, 0}},
		}},
	})
	wantCode(t, err, errs.CodeSectionOpen, "只有 2 个顶点的轮廓")

	_, err = f.svc.SaveSectionPolygons(ctx, f.mineID, 1, target.ID, SectionPolygonsInput{
		Version: res.Version,
		Polygons: []SectionPolygonInput{
			{PolygonNo: "P1", Kind: PolygonKindOre, Coordinates: rectUV(0, 0, 4, 5)},   // 20
			{PolygonNo: "P2", Kind: PolygonKindWaste, Coordinates: rectUV(0, 0, 6, 5)}, // 30 ≥ 20
		},
	})
	wantCode(t, err, errs.CodeSectionSelfInt, "夹石不小于矿体")

	// 乐观锁：拿过期版本再存一次 → 40005
	_, err = f.svc.SaveSectionPolygons(ctx, f.mineID, 1, target.ID, SectionPolygonsInput{
		Version: target.Version,
		Polygons: []SectionPolygonInput{{
			PolygonNo: "P1", Kind: PolygonKindOre, Coordinates: rectUV(0, 0, 10, 10),
		}},
	})
	wantCode(t, err, errs.CodeVersionLocked, "用过期版本号保存轮廓")
}

// ===== ③ 断面法计算（ALG-12）=====

// TestIntegrationSectionCalcAlg12 五分支里能走通的三支：梯形 / 截锥 / 锥形。
//
// 设计算例对账：
//
//	梯形  S=1000/1200、L=50 → 50×(1000+1200)/2 = 55000.00
//	截锥  S=1000/1600、L=50 → (50/3)(2600+1264.9111) = 64415.18（与梯形差 0.908%）
//	锥形  S=1200/0、   L=40 → 1200×40/3 = 16000.00（= frustum(1200,0,40)）
//
// 同时钉死两条对账规则：Σ 逐段 = 总集成；formula_usage 计数之和 = 非跳过段数。
func TestIntegrationSectionCalcAlg12(t *testing.T) {
	db := openTestDB(t)
	f := newSectionFixture(t, db)
	ctx := context.Background()

	cases := []struct {
		name     string
		spacing  float64
		areas    []float64
		formula  string
		wantVol  float64
		wantRate float64 // 面积比（尖灭段为 0 = 不适用）
	}{
		{"梯形", 50, []float64{1000, 1200}, calc.FormulaTrapezoid, 55000, 1.2},
		{"截锥", 50, []float64{1000, 1600}, calc.FormulaFrustum, 64415.184401, 1.6},
		{"锥形", 40, []float64{1200, 0}, calc.FormulaCone, 16000, 0},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			series := f.makeSeries(t, 90, c.spacing, 0, c.spacing, c.areas)
			res, err := f.svc.CalcSection(ctx, f.mineID, 1, f.calcInput(series.Series.ID, 2.7))
			if err != nil {
				t.Fatalf("计算失败：%v", err)
			}
			if len(res.Items) != 1 {
				t.Fatalf("2 条断面应得 1 段，实得 %d", len(res.Items))
			}
			it := res.Items[0]
			if it.Formula != c.formula {
				t.Fatalf("公式应为 %s，实得 %s（面积比 %v）", c.formula, it.Formula, it.AreaRatio)
			}
			if !almostEqual(it.ItemVolume, c.wantVol, 1e-3) {
				t.Errorf("段体积 %.6f，期望 %.6f", it.ItemVolume, c.wantVol)
			}
			if !almostEqual(it.Distance, c.spacing, 1e-6) {
				t.Errorf("间距 %.6f，期望 %v", it.Distance, c.spacing)
			}
			ratio := 0.0
			if it.AreaRatio != nil {
				ratio = *it.AreaRatio
			}
			if !almostEqual(ratio, c.wantRate, 1e-9) {
				t.Errorf("面积比 %.9f，期望 %v", ratio, c.wantRate)
			}

			// 对账规则 ⑧：Σ 逐段 = 总集成
			if !almostEqual(sumItemVolume(res.Items), res.Summary.TotalVolume, 1e-6) {
				t.Errorf("逐段合计 %.6f ≠ 总集成 %.6f", sumItemVolume(res.Items), res.Summary.TotalVolume)
			}
			// 对账规则 ⑩：formula_usage 计数之和 = 非跳过段数
			if n := sumUsage(res.Summary.FormulaUsage); n != len(res.Items)-res.Summary.Skipped {
				t.Errorf("公式统计合计 %d ≠ 非跳过段数 %d", n, len(res.Items)-res.Summary.Skipped)
			}
			if res.Summary.FormulaUsage[c.formula] != 1 {
				t.Errorf("公式统计应含 %s×1，实得 %v", c.formula, res.Summary.FormulaUsage)
			}
			if strings.TrimSpace(res.Summary.FormulaUsageText) == "" {
				t.Error("报告页脚用的公式统计文字不能为空")
			}

			// 吨位 / 金属量：V×2.7、(g/t)×(t)×0.001
			wantTon := c.wantVol * 2.7
			if !almostEqual(res.Summary.TotalTonnage, wantTon, 1e-2) {
				t.Errorf("吨位 %.6f，期望 %.6f", res.Summary.TotalTonnage, wantTon)
			}
			if !almostEqual(res.Summary.MetalMass, wantTon*3.5*0.001, 1e-3) {
				t.Errorf("金属量 %.6f，期望 %.6f", res.Summary.MetalMass, wantTon*3.5*0.001)
			}
			// 品位口径如实标注：断面没有逐面品位，必须标 gradeFallback
			if !res.Summary.GradeFallback {
				t.Error("品位回落未标注（gradeFallback 必须为 true）")
			}
			if len(res.Warnings) == 0 {
				t.Error("品位回落必须给 warning，不能默默回落")
			}
			// 计算链：单一公式才落 volume_formula，多公式写 NULL
			if res.Chain == nil || res.Chain.VolumeFormula == nil || *res.Chain.VolumeFormula != c.formula {
				t.Errorf("计算链未记录唯一的体积公式：%+v", res.Chain)
			}
			if res.Chain.CalcType != ChainTypeSection {
				t.Errorf("计算链类型应为 %s，实得 %s", ChainTypeSection, res.Chain.CalcType)
			}

			// API-116：按结果 ID 取回，逐段明细与计算返回一致
			back, err := f.svc.GetSectionCalc(ctx, f.mineID, res.Summary.CalcID)
			if err != nil {
				t.Fatalf("取计算结果失败：%v", err)
			}
			if len(back.Items) != 1 || !almostEqual(back.Summary.TotalVolume, res.Summary.TotalVolume, 1e-6) {
				t.Errorf("回取结果不符：%d 段 / 体积 %.6f", len(back.Items), back.Summary.TotalVolume)
			}
			if back.Summary.FormulaUsage[c.formula] != 1 {
				t.Errorf("回取时公式统计丢失：%v", back.Summary.FormulaUsage)
			}

			// 历史结果列表（PG-48）
			hist, err := f.svc.ListSectionCalcs(ctx, f.mineID, series.Series.ID, 10)
			if err != nil {
				t.Fatalf("取历史结果失败：%v", err)
			}
			if len(hist) != 1 || hist[0].ID != res.Summary.CalcID {
				t.Errorf("历史结果列表不符：%+v", hist)
			}
		})
	}
}

// TestIntegrationSectionCalcRejectsUnclosed 整批拒绝（EX-33）。
//
// 造"画了一半"的断面只能走原生 SQL：服务层写轮廓时恒写 is_closed=true，
// 所以这条防线针对的是别的写入路径（CAD 导入器、历史数据迁移）。
// 这条必须真的守住——跳过坏断面的后果是总量少一块，而计算书上每行都"正确"。
func TestIntegrationSectionCalcRejectsUnclosed(t *testing.T) {
	db := openTestDB(t)
	f := newSectionFixture(t, db)
	ctx := context.Background()

	series := f.makeSeries(t, 90, 50, 0, 50, []float64{1000, 1200})
	var brokenID int64
	if err := db.Raw(`SELECT id FROM res_section WHERE series_id = ? ORDER BY station LIMIT 1`,
		series.Series.ID).Scan(&brokenID).Error; err != nil {
		t.Fatalf("取断面失败：%v", err)
	}
	if err := db.Exec(`UPDATE res_section_polygon SET is_closed = false WHERE section_id = ?`,
		brokenID).Error; err != nil {
		t.Fatalf("造未闭合轮廓失败：%v", err)
	}

	_, err := f.svc.CalcSection(ctx, f.mineID, 1, f.calcInput(series.Series.ID, 2.7))
	wantCode(t, err, errs.CodeSectionOpen, "断面轮廓未闭合")

	// detail 里必须列出是哪几条断面，否则 500 个断面里没人找得到问题在哪
	bad := detailStrings(t, err, "unclosedSections")
	if len(bad) != 1 || bad[0] != "0线" {
		t.Errorf("坏断面清单应为 [0线]，实得 %v", bad)
	}

	// 整批拒绝 = 一行结果都不许落
	var n int64
	if err := db.Raw(`SELECT count(*) FROM res_section_calc WHERE series_id = ?`,
		series.Series.ID).Scan(&n).Error; err != nil {
		t.Fatalf("统计计算结果失败：%v", err)
	}
	if n != 0 {
		t.Errorf("整批拒绝后不应有计算结果行，实得 %d 行", n)
	}
	var items int64
	if err := db.Raw(`SELECT count(*) FROM res_section_calc_item i
		JOIN res_section_calc c ON c.id = i.section_calc_id WHERE c.series_id = ?`,
		series.Series.ID).Scan(&items).Error; err != nil {
		t.Fatalf("统计明细失败：%v", err)
	}
	if items != 0 {
		t.Errorf("整批拒绝后不应有明细行，实得 %d 行", items)
	}
}

// TestIntegrationSectionCalcPolicy 公式策略：人工覆盖必须给理由，且不许乱套尖灭公式。
func TestIntegrationSectionCalcPolicy(t *testing.T) {
	db := openTestDB(t)
	f := newSectionFixture(t, db)
	ctx := context.Background()

	series := f.makeSeries(t, 90, 50, 0, 50, []float64{1000, 1600})

	// 人工指定梯形：给了理由就该生效。S=1000/1600、L=50 →
	// 梯形 50×(1000+1600)/2 = 65000（而不是自动选截锥的 64415.18）
	in := f.calcInput(series.Series.ID, 2.7)
	in.FormulaPolicy = calc.FormulaTrapezoid
	in.OverrideReason = "两断面间有沿脉坑道控制，矿体形态按线性变化取梯形"
	res, err := f.svc.CalcSection(ctx, f.mineID, 1, in)
	if err != nil {
		t.Fatalf("人工指定梯形失败：%v", err)
	}
	if res.Items[0].Formula != calc.FormulaTrapezoid || !almostEqual(res.Items[0].ItemVolume, 65000, 1e-3) {
		t.Errorf("人工覆盖未生效：%s / %.3f（期望 trapezoid / 65000）", res.Items[0].Formula, res.Items[0].ItemVolume)
	}

	// 没写理由 → 50026
	in = f.calcInput(series.Series.ID, 2.7)
	in.FormulaPolicy = calc.FormulaTrapezoid
	in.OverrideReason = "改一下"
	_, err = f.svc.CalcSection(ctx, f.mineID, 1, in)
	wantCode(t, err, errs.CodeFormulaNoReason, "人工覆盖公式但理由不足")

	// 两端都有面积却指定楔形 → 不是参数错，是几何上讲不通（50024）
	in = f.calcInput(series.Series.ID, 2.7)
	in.FormulaPolicy = calc.FormulaWedge
	in.OverrideReason = "想按楔形算一版看看差多少再做决定"
	_, err = f.svc.CalcSection(ctx, f.mineID, 1, in)
	wantCode(t, err, errs.CodeGeomBad, "两端有面积却指定楔形")

	// 策略不在白名单 → 10001
	in = f.calcInput(series.Series.ID, 2.7)
	in.FormulaPolicy = "average_end_area"
	_, err = f.svc.CalcSection(ctx, f.mineID, 1, in)
	wantCode(t, err, errs.CodeBadParam, "公式策略非法")
}

// ===== ④ 两法对比（ALG-14）=====

// TestIntegrationCompare 四同校验 → 超差拦截 → 差异率口径 → 幂等 → 补说明。
//
// 口径统一：块段法与断面法用同一个数据集版本、同一个指标方案、同一个换算系数、
// 同一体重（2.7 手工），只有这种前提下的差异率才有意义。
//
// 算例：块段 2×(100×100 m²、真厚 4 m、α=30°) → V=2×46188.02=92376.04 m³
//
//	吨位 249415.31 t（×2.7）；断面 S=1000/1200、L=50 → V=55000 m³、吨位 148500 t
//	差异率 = (249415.31−148500)/148500 = +0.6796（分母固定断面法，保留符号）
func TestIntegrationCompare(t *testing.T) {
	db := openTestDB(t)
	f := newSectionFixture(t, db)
	ctx := context.Background()

	// ① 先划块段并算块段法（块段同时给断面系列提供范围）
	div, err := f.svc.Divide(ctx, f.mineID, 1, BlockDivideInput{
		ProjectID:  f.projectID,
		SourceMode: BlockSourceManual, ReserveCategory: CategoryMeasured, OreDip: 30,
		Blocks: []BlockShapeInput{
			{BlockNo: "B-S1", Coordinates: square(0, 0, 100), SegmentID: f.segID, HoleCount: 1},
			{BlockNo: "B-S2", Coordinates: square(100, 0, 100), SegmentID: f.segID, HoleCount: 1},
		},
	})
	if err != nil {
		t.Fatalf("划块段失败：%v", err)
	}
	blockCalc, err := f.svc.CalcBlocks(ctx, f.mineID, 1, BlockCalcInput{
		ProjectID: f.projectID, BlockIDs: div.BlockIDs,
		DatasetVersionID: f.versionID, CutoffSchemeID: f.schemeID,
		ThicknessType: "vertical", ProjectionType: "horizontal",
		UnitSchemeID: f.unitID, UnitFactorID: f.factorID,
		DensityMode: "manual", DensityValue: 2.7, OreDip: 30, ElementCode: "Au",
	})
	if err != nil {
		t.Fatalf("块段计算失败：%v", err)
	}

	// ② 断面法两次：先 2.8（用来撞四同），再 2.7（口径对齐）
	series := f.makeSeries(t, 90, 50, 0, 50, []float64{1000, 1200})
	calc28, err := f.svc.CalcSection(ctx, f.mineID, 1, f.calcInput(series.Series.ID, 2.8))
	if err != nil {
		t.Fatalf("断面法计算（2.8）失败：%v", err)
	}
	calc27, err := f.svc.CalcSection(ctx, f.mineID, 1, f.calcInput(series.Series.ID, 2.7))
	if err != nil {
		t.Fatalf("断面法计算（2.7）失败：%v", err)
	}

	// ③ 体重口径不同 → 50030，detail 里逐项列出差异字段
	_, err = f.svc.CreateCompare(ctx, f.mineID, 1, CompareCreateInput{
		ProjectID: f.projectID, BlockChainID: blockCalc.ChainID,
		SectionCalcID: calc28.Summary.CalcID,
	})
	wantCode(t, err, errs.CodeCompareScopeBad, "体重数值不同")
	if fields := detailStrings(t, err, "mismatchedFields"); len(fields) == 0 {
		t.Error("50030 必须列出不一致字段，否则前端只能报一句「口径不一致」")
	}

	// ④ 超差（+68%）但没写说明 → 50012，并回传算好的差异率供前端填表
	base := CompareCreateInput{
		ProjectID: f.projectID, BlockChainID: blockCalc.ChainID,
		SectionCalcID: calc27.Summary.CalcID,
	}
	_, err = f.svc.CreateCompare(ctx, f.mineID, 1, base)
	wantCode(t, err, errs.CodeDiffNoNote, "差异超 5% 但未写说明")

	// ⑤ 带上说明就能存，且差异率的分母固定为断面法、符号保留
	withNote := base
	withNote.DiffNote = "块段边界按 100 m 见方外扩到无矿边界，断面法两端只到 0线/50线，差异主要来自块段外扩，已按勘查线核实"
	res, err := f.svc.CreateCompare(ctx, f.mineID, 1, withNote)
	if err != nil {
		t.Fatalf("带说明的两法对比失败：%v", err)
	}
	if !res.RequiresNote || !res.IsExplained {
		t.Errorf("超差必须标 requiresNote 且已解释：%+v", res)
	}
	wantRate := round4((res.BlockTonnage - res.SectionTonnage) / res.SectionTonnage)
	if !almostEqual(res.TonnageDiffRate, wantRate, 1e-3) {
		t.Errorf("吨位差异率 %.6f，期望 %.6f（(块段−断面)/断面）", res.TonnageDiffRate, wantRate)
	}
	if res.TonnageDiffRate <= 0 {
		t.Errorf("块段吨位 %.2f 明显大于断面 %.2f，差异率应为正、实得 %.4f",
			res.BlockTonnage, res.SectionTonnage, res.TonnageDiffRate)
	}
	if math.Abs(res.TonnageDiffRate) <= res.TonnageTolerance {
		t.Errorf("这次算例的差异率应远超阈值 %.2f", res.TonnageTolerance)
	}
	if len(res.OverMetal) == 0 {
		t.Errorf("金属量差异同样超阈值，应列出元素：%+v", res.MetalDiffRate)
	}
	if strings.TrimSpace(res.SummaryText) == "" {
		t.Error("对比结论文字不能为空（报告要直接用）")
	}

	// ⑥ 幂等：同一对链重复提交，落在同一行（uq_res_compare 一个版本只许一行）
	again, err := f.svc.CreateCompare(ctx, f.mineID, 1, withNote)
	if err != nil {
		t.Fatalf("重复提交失败：%v", err)
	}
	if again.CompareID != res.CompareID || again.ReserveVersionID != res.ReserveVersionID {
		t.Errorf("重复提交应返回同一 compareId，%d ≠ %d", again.CompareID, res.CompareID)
	}

	// ⑦ 回显 + 补说明
	got, err := f.svc.GetCompare(ctx, f.mineID, res.CompareID)
	if err != nil {
		t.Fatalf("取对比结果失败：%v", err)
	}
	if !almostEqual(got.TonnageDiffRate, res.TonnageDiffRate, 1e-6) {
		t.Errorf("回显差异率 %.6f ≠ %.6f", got.TonnageDiffRate, res.TonnageDiffRate)
	}
	if got.DiffNote == nil || *got.DiffNote == "" {
		t.Error("回显应带差异说明")
	}
	patched, err := f.svc.SaveCompareNote(ctx, f.mineID, res.CompareID, CompareNoteInput{
		Version:  got.Version,
		DiffNote: "复核后确认差异来自块段外扩与断面两端未封闭，量级在允许范围内，按现状存档并注明在报告第 4 章",
	})
	if err != nil {
		t.Fatalf("补说明失败：%v", err)
	}
	if patched.DiffNote == nil || !strings.Contains(*patched.DiffNote, "复核后确认") {
		t.Errorf("说明未更新：%v", patched.DiffNote)
	}
	if patched.Version != got.Version+1 {
		t.Errorf("改完说明版本应 +1（%d → %d），实得 %d", got.Version, got.Version+1, patched.Version)
	}

	// ⑧ 拿改之前的版本号再改一次 → 40005
	//
	// 差异说明是审计材料（"为什么差 68%"）。没有这道锁，两个人同时改，
	// 后写的会把对方刚写完的那段话悄悄覆盖掉，而且双方都收到 200。
	_, err = f.svc.SaveCompareNote(ctx, f.mineID, res.CompareID, CompareNoteInput{
		Version:  got.Version,
		DiffNote: "我这边又改一版说明，用的是一个已经过期的版本号，应当被拒",
	})
	wantCode(t, err, errs.CodeVersionLocked, "用旧版本号改差异说明")

	// ⑨ 补说明时字数不足（仍超差）→ 50012
	_, err = f.svc.SaveCompareNote(ctx, f.mineID, res.CompareID, CompareNoteInput{
		Version: patched.Version, DiffNote: "差一点",
	})
	wantCode(t, err, errs.CodeDiffNoNote, "补说明字数不足")
}

// TestIntegrationSectionEmptyIsJSONArray 空集合必须序列化成 []，不是 null。
//
// 与矿段/块段那两次线上事故同源：Go 的 nil slice → JSON null →
// 前端 .length/.filter() 直接崩。断面详情页最容易踩（新切的断面还没有轮廓）。
func TestIntegrationSectionEmptyIsJSONArray(t *testing.T) {
	db := openTestDB(t)
	f := newSectionFixture(t, db)
	ctx := context.Background()

	series := f.makeSeries(t, 90, 50, 0, 50, nil)
	detail, err := f.svc.GetSection(ctx, f.mineID, series.Sections[0].ID)
	if err != nil {
		t.Fatalf("取断面详情失败：%v", err)
	}
	b, err := json.Marshal(detail)
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	for _, want := range []string{`"polygons":[]`, `"tapers":[]`, `"extreps":[]`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("空断面详情应含 %s，实际 %s", want, b)
		}
	}

	empty, err := f.svc.ListSectionCalcs(ctx, f.mineID, series.Series.ID, 10)
	if err != nil {
		t.Fatalf("取历史结果失败：%v", err)
	}
	if empty == nil {
		t.Fatal("零条历史结果必须是空切片，不能是 nil")
	}
	if b2, _ := json.Marshal(empty); string(b2) != "[]" {
		t.Errorf("空历史结果应为 []，实际 %s", b2)
	}
}

// ===== 小工具 =====

// sumItemVolume 逐段体积之和。
func sumItemVolume(items []SectionCalcItem) float64 {
	var s float64
	for _, it := range items {
		s += it.ItemVolume
	}
	return s
}

// sumUsage 公式统计计数之和。
func sumUsage(usage map[string]int) int {
	n := 0
	for _, v := range usage {
		n += v
	}
	return n
}

// detailStrings 取业务错误 detail 里的字符串数组（detail 是 any，需要一层断言）。
//
// 这两个键（unclosedSections / mismatchedFields）是前端渲染清单的数据源，
// 掉了前端就只能显示一句"出错了"——所以测试要盯住它们，而不只是盯错误码。
func detailStrings(t *testing.T, err error, key string) []string {
	t.Helper()
	var e *errs.Error
	if !errors.As(err, &e) {
		t.Fatalf("期望业务错误，实际是 %T：%v", err, err)
	}
	m, ok := e.Details.(map[string]any)
	if !ok {
		t.Fatalf("错误 detail 类型 %T，期望 map[string]any", e.Details)
	}
	raw, ok := m[key]
	if !ok {
		t.Fatalf("错误 detail 缺 %s：%+v", key, m)
	}
	switch v := raw.(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		t.Fatalf("detail.%s 类型 %T，期望字符串数组", key, raw)
		return nil
	}
}
