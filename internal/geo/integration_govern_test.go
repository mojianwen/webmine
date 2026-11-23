package geo

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
)

// TestIntegrationGovernanceFlow 覆盖主线3 的治理统计全链路（DSN 门控，未设则 skip）：
//
//	建库建孔 → 体检(干净) → 基本统计(加权均值) → 组合样(金属量守恒)
//	→ 质量报告(六维) → 特高品位(预演+应用) → 版本递增 → 体检(注入问题) → 忽略问题
//
// 数据刻意复用 ALG-06 的设计算例（5 段、长度 1.2/1.0/1.5/1.8/0.9、品位 1.0/1.4/0.8/1.2/1.6），
// 这样单元测试里的真值可以直接当集成断言用：加权均值 1.15625、金属量 7.4、组合 3 段。
func TestIntegrationGovernanceFlow(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)
	userID := int64(1)

	ds, err := svc.CreateDataset(ctx, mineID, DatasetCreate{
		Code:         "DB-GOV",
		Name:         "治理测试库",
		DatasetType:  "drillhole",
		ElementCodes: []string{"Au"},
	})
	if err != nil {
		t.Fatalf("建数据集失败：%v", err)
	}

	// ① 五个样品，长度与品位对齐 ALG-06 算例
	segs := []struct {
		from, to, grade float64
	}{
		{0, 1.2, 1.0},
		{1.2, 2.2, 1.4},
		{2.2, 3.7, 0.8},
		{3.7, 5.5, 1.2},
		{5.5, 6.4, 1.6},
	}
	samples := make([]SampleUpsert, 0, len(segs))
	for i, s := range segs {
		g := s.grade
		samples = append(samples, SampleUpsert{
			SampleNo:  fmt.Sprintf("S-%03d", i+1),
			DepthFrom: s.from,
			DepthTo:   s.to,
			LithCode:  "L1",
			AssayNo:   fmt.Sprintf("A-%03d", i+1),
			Grades:    []GradeUpsert{{ElementCode: "Au", Value: &g, Unit: "g/t"}},
		})
	}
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
		Samples: samples,
	})
	if err != nil {
		t.Fatalf("建孔失败：%v", err)
	}

	// ② 体检（数据干净）：不该有 error 级问题
	chk, err := svc.RunCheck(ctx, mineID, userID, CheckRun{DatasetID: ds.ID, TriggerAction: "manual"})
	if err != nil {
		t.Fatalf("体检失败：%v", err)
	}
	if chk.Status != "succeeded" {
		t.Fatalf("体检批次状态应 succeeded，实得 %s", chk.Status)
	}
	if chk.ErrorCount != 0 {
		t.Fatalf("干净数据不应有 error 级问题，实得 %d 条（%+v）", chk.ErrorCount, chk.Issues)
	}
	// 没录体重 → 至少一条 warn（体重缺失），这是正常的
	if chk.WarnCount == 0 {
		t.Fatal("未录体重应至少产出 1 条 warn（体重缺失）")
	}

	// ③ 基本统计：加权均值 = Σ(L·g)/ΣL = 7.4/6.4 = 1.15625
	stat, err := svc.RunStats(ctx, mineID, userID, StatRun{
		DatasetID:    ds.ID,
		ElementCodes: []string{"Au"},
		Weighted:     true,
	})
	if err != nil {
		t.Fatalf("统计失败：%v", err)
	}
	if stat.StatType != "basic" {
		t.Fatalf("无 zoneDim 时应为 basic，实得 %s", stat.StatType)
	}
	if len(stat.Items) != 1 {
		t.Fatalf("应得 1 个元素统计项，实得 %d", len(stat.Items))
	}
	it := stat.Items[0]
	if it.SampleCount != 5 || it.NullCount != 0 {
		t.Fatalf("应 5 个样品、0 空值，实得 %d/%d", it.SampleCount, it.NullCount)
	}
	if math.Abs(it.Stats.Mean-1.15625) > 1e-9 {
		t.Fatalf("加权均值应为 1.15625，实得 %.6f", it.Stats.Mean)
	}
	if it.Stats.Max != 1.6 || it.Stats.Min != 0.8 {
		t.Fatalf("最大/最小应为 1.6/0.8，实得 %f/%f", it.Stats.Max, it.Stats.Min)
	}

	// ③b 分区统计（按岩性）：全部 L1，只有一组
	zoneStat, err := svc.RunStats(ctx, mineID, userID, StatRun{
		DatasetID:    ds.ID,
		ElementCodes: []string{"Au"},
		ZoneDim:      "lithology",
	})
	if err != nil {
		t.Fatalf("分区统计失败：%v", err)
	}
	if zoneStat.StatType != "zone" || len(zoneStat.Items) != 1 || zoneStat.Items[0].ZoneCode != "L1" {
		t.Fatalf("按岩性分区应得 1 组 L1，实得 type=%s items=%+v", zoneStat.StatType, zoneStat.Items)
	}

	// ④ 组合样：2 m 组合、最小有效 1 m、残段并入上一段 → 3 段
	scheme, err := svc.CreateCompositeScheme(ctx, mineID, userID, CompositeSchemeCreate{
		DatasetID:       ds.ID,
		Code:            "CMP-2M",
		Name:            "2 米组合样",
		Mode:            "fixed_length",
		CompositeLength: 2,
		MinValidLength:  1,
		TailMode:        "merge_prev",
		ElementCodes:    []string{"Au"},
	})
	if err != nil {
		t.Fatalf("建组合方案失败：%v", err)
	}
	cr, err := svc.RunComposite(ctx, mineID, userID, scheme.ID)
	if err != nil {
		t.Fatalf("组合失败：%v", err)
	}
	if cr.TotalCount != 3 || cr.HoleCount != 1 {
		t.Fatalf("应为 3 段 / 1 孔，实得 %d 段 / %d 孔", cr.TotalCount, cr.HoleCount)
	}
	assertNear(t, "组合前金属量", cr.MetalBefore["Au"], 7.4)
	assertNear(t, "组合后金属量", cr.MetalAfter["Au"], 7.4)
	if d := math.Abs(cr.MetalAfter["Au"]-cr.MetalBefore["Au"]) / cr.MetalBefore["Au"]; d > 1e-9 {
		t.Fatalf("金属量未守恒，相对误差 %.3e", d)
	}

	// 组合样明细：第一段 2.000 m、品位 1.16
	cs, err := svc.ListCompositeSamples(ctx, mineID, scheme.ID, 0, 10)
	if err != nil {
		t.Fatalf("取组合样失败：%v", err)
	}
	if len(cs) != 3 {
		t.Fatalf("组合样应 3 条，实得 %d", len(cs))
	}
	var g0 map[string]float64
	if err := json.Unmarshal(cs[0].Grades, &g0); err != nil {
		t.Fatalf("组合样品位 JSON 解析失败：%v（%s）", err, cs[0].Grades)
	}
	if math.Abs(cs[0].CompLength-2.0) > 1e-6 || math.Abs(g0["Au"]-1.16) > 1e-6 {
		t.Fatalf("首段应 (2.000, 1.16)，实得 (%.3f, %.4f)", cs[0].CompLength, g0["Au"])
	}
	if !cs[2].IsTail {
		t.Fatal("末段应为残段（is_tail=true）")
	}

	// ⑤ 质量报告：本测试未造矿体段编录，"样品覆盖"缺分母应退出评分 → 8 维 + 0<score≤100
	// （复验后新增轨迹可用性/编录覆盖/内外检三维，9 维去掉无分母的样品覆盖 = 8）
	q, err := svc.RunQualityReport(ctx, mineID, userID, ds.ID)
	if err != nil {
		t.Fatalf("生成质量报告失败：%v", err)
	}
	if len(q.Dims) != 8 {
		t.Fatalf("无矿体段编录时应为 8 个维度，实得 %d（%v）", len(q.Dims), q.Dims)
	}
	if _, ok := q.Dims["样品覆盖"]; ok {
		t.Fatalf("无评分分母时不应出现样品覆盖维度：%v", q.Dims)
	}
	if q.Score <= 0 || q.Score > 100 {
		t.Fatalf("评分应在 (0,100]，实得 %.2f", q.Score)
	}

	// ⑥ 特高品位（ALG-07）。分两段验，因为这里有个容易被测试掩盖的产品契约：
	//
	//   C2 保护是「命中比例 > 10% 整单拒绝」。5 个样品的粒度下，命中 2 个就是 40%，
	//   命中 1 个也是 20% —— 也就是说小数据集上只要命中就必然被拒。这不是 bug，
	//   而是"宁可报 40032 让用户换方法，也不许悄悄截掉大半样品"的刻意设计，
	//   所以先把它当成一条**正向断言**验掉。

	// ⑥a 保护生效：阈值 1.3 → 1.4 / 1.6 命中，2/5 = 40% > 10% → 必须整体拒绝
	thLow := 1.3
	tgBad, err := svc.CreateTopgradeScheme(ctx, mineID, userID, TopgradeSchemeCreate{
		DatasetID:      ds.ID,
		Code:           "TG-RATIO",
		Name:           "固定阈值 1.3（应被比例拦截）",
		ElementCode:    "Au",
		Method:         "fixed",
		ThresholdValue: &thLow,
		ProcessMode:    "truncate",
	})
	if err != nil {
		t.Fatalf("建特高品位方案（比例拦截用）失败：%v", err)
	}
	if _, err := svc.TopgradePreview(ctx, mineID, tgBad.ID); err == nil {
		t.Fatal("2/5 = 40% 命中应被 10% 上限拦截，实得无错误")
	} else if !strings.Contains(err.Error(), "超过 10%") {
		t.Fatalf("拦截原因应指向 10%% 比例上限，实得：%v", err)
	}

	// ⑥b 正常处理：补 3 个低品位孔（15 个样品）把样本量做到 20，
	//     再用阈值 1.5 → 只有 S-005 的 1.6 命中，1/20 = 5% ≤ 10%，放行。
	for k := 2; k <= 4; k++ {
		segs2 := make([]SampleUpsert, 0, 5)
		for i := 0; i < 5; i++ {
			idx := 100 + (k-2)*5 + i + 1
			g := 0.60 + float64(k-2)*0.05 + float64(i)*0.02 // 0.60~0.78，全部低于阈值
			segs2 = append(segs2, SampleUpsert{
				SampleNo:  fmt.Sprintf("S-%03d", idx),
				DepthFrom: float64(i) * 1.2,
				DepthTo:   float64(i+1) * 1.2,
				LithCode:  "L1",
				AssayNo:   fmt.Sprintf("A-%03d", idx),
				Grades:    []GradeUpsert{{ElementCode: "Au", Value: &g, Unit: "g/t"}},
			})
		}
		if _, err := svc.UpsertHole(ctx, mineID, userID, HoleUpsert{
			DatasetID: ds.ID,
			HoleNo:    fmt.Sprintf("ZK-%03d", k),
			HoleType:  "vertical",
			CollarE:   452000 + float64(k)*100,
			CollarN:   3000000,
			CollarZ:   100,
			DepthMax:  6,
			Azimuth:   0,
			Dip:       -90,
			Surveys: []SurveyUpsert{
				{Depth: 0, Azimuth: 0, Dip: -90},
				{Depth: 6, Azimuth: 0, Dip: -90},
			},
			Samples: segs2,
		}); err != nil {
			t.Fatalf("补第 %d 个低品位孔失败：%v", k, err)
		}
	}

	th := 1.5
	tg, err := svc.CreateTopgradeScheme(ctx, mineID, userID, TopgradeSchemeCreate{
		DatasetID:      ds.ID,
		Code:           "TG-FIX",
		Name:           "固定阈值 1.5",
		ElementCode:    "Au",
		Method:         "fixed",
		ThresholdValue: &th,
		ProcessMode:    "truncate",
	})
	if err != nil {
		t.Fatalf("建特高品位方案失败：%v", err)
	}
	prev, err := svc.TopgradePreview(ctx, mineID, tg.ID)
	if err != nil {
		t.Fatalf("特高品位预演失败：%v", err)
	}
	if prev.AffectedCount != 1 || prev.TotalCount != 20 {
		t.Fatalf("应 1/20 个样品受影响，实得 %d/%d", prev.AffectedCount, prev.TotalCount)
	}
	// fixed 法的基准值就是阈值本身（calcBase 里 fixed 直接返回 ThresholdValue）
	assertNear(t, "固定阈值法的基准值", prev.GBase, 1.5)
	assertNear(t, "固定阈值法的上限", prev.GCap, 1.5)

	app, err := svc.ApplyTopgrade(ctx, mineID, userID, tg.ID)
	if err != nil {
		t.Fatalf("应用特高品位失败：%v", err)
	}
	if app.VersionID == 0 || app.AffectedCount != 1 {
		t.Fatalf("应用结果异常：version=%d affected=%d", app.VersionID, app.AffectedCount)
	}
	// grade_raw 必须原值保留（可追溯），grade_value 被截断到 1.5
	var grades []struct {
		No   string  `gorm:"column:sample_no"`
		Raw  float64 `gorm:"column:grade_raw"`
		Val  float64 `gorm:"column:grade_value"`
		Mode *string `gorm:"column:topgrade_mode"`
	}
	if err := db.Raw(`
		SELECT s.sample_no, g.grade_raw, g.grade_value, g.topgrade_mode
		FROM geo_sample_grade g
		JOIN geo_sample s ON s.id = g.sample_id
		WHERE s.dataset_id = ? AND g.element_code = 'Au'
		  AND s.sample_no IN ('S-002', 'S-005')
		ORDER BY s.sample_no`, ds.ID).Scan(&grades).Error; err != nil {
		t.Fatalf("回查品位失败：%v", err)
	}
	if len(grades) != 2 {
		t.Fatalf("应回查到 2 条品位（S-002/S-005），实得 %d", len(grades))
	}
	// S-002：1.4 < 1.5 未触发，原样保留且 topgrade_mode 为空
	assertNear(t, "S-002 grade_value", grades[0].Val, 1.4)
	if grades[0].Mode != nil {
		t.Fatalf("未受影响样品的 topgrade_mode 应为 NULL，实得 %v", *grades[0].Mode)
	}
	// S-005：1.6 触发 truncate → grade_value 压到 1.5，grade_raw 仍是 1.6
	assertNear(t, "S-005 grade_raw", grades[1].Raw, 1.6)
	assertNear(t, "S-005 grade_value", grades[1].Val, 1.5)
	if grades[1].Mode == nil || *grades[1].Mode != "cap" {
		t.Fatalf("截断样品的 topgrade_mode 应为 cap，实得 %v", grades[1].Mode)
	}

	// ⑦ 版本：手工提交 → 版本号递增，旧质量报告置过期
	before := app.VersionID
	v, err := svc.CreateVersion(ctx, mineID, userID, VersionCreate{DatasetID: ds.ID, Note: "集成测试版本"})
	if err != nil {
		t.Fatalf("建版本失败：%v", err)
	}
	if v.ID == before || v.VersionNo < 2 {
		t.Fatalf("新版本应不同于 %d 且 version_no≥2，实得 id=%d no=%d", before, v.ID, v.VersionNo)
	}
	reports, err := svc.ListQualityReports(ctx, mineID, ds.ID)
	if err != nil {
		t.Fatalf("取质量报告列表失败：%v", err)
	}
	if len(reports) == 0 || !reports[0].IsStale {
		t.Fatalf("版本变更后旧质量报告应标记过期，实得 %+v", reports)
	}

	// ⑧ 注入一条 error 级问题后再体检 → 必须报出来并能被忽略
	//
	// 这里不能直接写负值：DB 上有 ck_grade_nonneg 检查约束兜底（这是比体检更靠前的
	// 一道防线，不该为了让测试好写而绕开它）。改用同一条 GRADE_RANGE 规则的另一个分支：
	// 百分比单位下超 100%。
	if err := db.Exec(`
		UPDATE geo_sample_grade SET grade_unit = '%', grade_raw = 150, grade_value = 150
		WHERE sample_id = (SELECT id FROM geo_sample WHERE dataset_id = ? AND sample_no = 'S-003')`,
		ds.ID).Error; err != nil {
		t.Fatalf("注入超 100%% 品位失败：%v", err)
	}
	dirty, err := svc.RunCheck(ctx, mineID, userID, CheckRun{DatasetID: ds.ID, TriggerAction: "calc"})
	if err != nil {
		t.Fatalf("二次体检失败：%v", err)
	}
	if dirty.ErrorCount == 0 {
		t.Fatal("超 100% 品位应产出 error 级问题")
	}
	var gradeIssue *CheckIssue
	for i := range dirty.Issues {
		if dirty.Issues[i].IssueType == IssueGradeRange {
			gradeIssue = &dirty.Issues[i]
			break
		}
	}
	if gradeIssue == nil {
		t.Fatalf("应产出 grade_range 问题，实得 %+v", dirty.Issues)
	}

	// 未忽略时算量应被阻断
	blocked, cnt, err := svc.HasBlockingIssue(ctx, ds.ID)
	if err != nil {
		t.Fatalf("查阻断状态失败：%v", err)
	}
	if !blocked || cnt == 0 {
		t.Fatalf("存在未忽略 error 时应阻断，实得 blocked=%v cnt=%d", blocked, cnt)
	}

	// 忽略后放行
	if err := svc.IgnoreIssue(ctx, mineID, userID, gradeIssue.ID, "集成测试：已知负值，已在化验单更正"); err != nil {
		t.Fatalf("忽略问题失败：%v", err)
	}
	blocked, cnt, err = svc.HasBlockingIssue(ctx, ds.ID)
	if err != nil {
		t.Fatalf("复查阻断状态失败：%v", err)
	}
	if blocked || cnt != 0 {
		t.Fatalf("忽略后应放行，实得 blocked=%v cnt=%d", blocked, cnt)
	}

	// 孔数据仍在（体检不写业务表）
	if h, _ := svc.repo.HoleByNo(ctx, mineID, "ZK-001"); h == nil || h.ID != hole.HoleID {
		t.Fatal("体检不应影响钻孔数据")
	}
}

// assertNear 浮点近似断言（相对误差 1e-6，够覆盖 numeric 与 float64 的转换差）。
func assertNear(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6*math.Max(1, math.Abs(want)) {
		t.Fatalf("%s 期望 %.6f，实得 %.6f", what, want, got)
	}
}
