package survey

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// 本文件覆盖 E09（巷道派生 + 腰线生成）。造数全部按设计 ALG-25 的算例与反例，
// 不另编数字——自己编的数只能证明实现自洽，证明不了口径对。

// seedGradeTraverse 造一条沿 +E 的导线。测站 Z 刻意与顶板高不同：
// 腰线必须取顶板高（设计输入表），取了测点 Z 就是"整条线沉到巷道底下而坡度全对"。
func seedGradeTraverse(t *testing.T, svc *Service, mineID int64, code, name, traverseType string,
	sts ...StationInput) int64 {
	t.Helper()
	d, err := svc.CreateTraverse(context.Background(), mineID, 1, CreateTraverseRequest{
		Code: code, TunnelName: name, TraverseType: traverseType, Stations: sts,
	})
	if err != nil {
		t.Fatalf("建导线 %s 失败：%v", code, err)
	}
	return d.Traverse.ID
}

func roof(v float64) *float64 { return &v }

// designStations 设计算例的三个测站：里程 0/25/50，顶板高 100/100.125/100.25。
func designStations() []StationInput {
	return []StationInput{
		{StationNo: "G1", E: 0, N: 0, Z: 1000, RoofElev: roof(100)},
		{StationNo: "G2", E: 25, N: 0, Z: 1000, RoofElev: roof(100.125)},
		{StationNo: "G3", E: 50, N: 0, Z: 1000, RoofElev: roof(100.25)},
	}
}

// TestIntegrationDeriveTunnelsIdempotent 从导线派生巷道必须幂等，且字段映射正确。
func TestIntegrationDeriveTunnelsIdempotent(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	tvID := seedGradeTraverse(t, svc, mineID, "G-DRV", "6# 沿脉", "main", designStations()...)

	first, err := svc.DeriveTunnels(ctx, mineID, 1, DeriveTunnelsRequest{TraverseIDs: []int64{tvID}})
	if err != nil {
		t.Fatalf("派生巷道失败：%v", err)
	}
	if len(first.TunnelIDs) != 1 {
		t.Fatalf("应派生 1 条巷道，实得 %d", len(first.TunnelIDs))
	}
	second, err := svc.DeriveTunnels(ctx, mineID, 1, DeriveTunnelsRequest{TraverseIDs: []int64{tvID}})
	if err != nil {
		t.Fatalf("重复派生失败：%v", err)
	}
	if second.TunnelIDs[0] != first.TunnelIDs[0] {
		t.Errorf("重复派生必须命中同一条巷道（%d ≠ %d）：否则每次都会多出一条，出图清单里越堆越多",
			second.TunnelIDs[0], first.TunnelIDs[0])
	}
	list, err := svc.ListTunnels(ctx, mineID, "")
	if err != nil {
		t.Fatalf("巷道列表失败：%v", err)
	}
	if len(list) != 1 {
		t.Fatalf("巷道列表应只有 1 条，实得 %d", len(list))
	}
	tu := list[0]
	if tu.TunnelNo != "G-DRV" || tu.Name != "6# 沿脉" {
		t.Errorf("编号/名称应从导线沿用，实得 %q / %q", tu.TunnelNo, tu.Name)
	}
	// traverse_type=main → drift（沿脉）。映射错了出图时整批巷道会被归到错图层。
	if tu.TunnelType != "drift" || tu.TunnelTypeName != "沿脉" {
		t.Errorf("main 应映射为 drift/沿脉，实得 %q/%q", tu.TunnelType, tu.TunnelTypeName)
	}
	if tu.StationCount != 3 {
		t.Errorf("巷道应带 3 个测站，实得 %d", tu.StationCount)
	}
	if tu.Length == nil || math.Abs(*tu.Length-50) > 1e-6 {
		t.Errorf("巷道长度应为 50 m，实得 %v", tu.Length)
	}
}

// TestIntegrationBuildGradeLineDesignCase 设计算例：三点等坡 5‰。
func TestIntegrationBuildGradeLineDesignCase(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	tvID := seedGradeTraverse(t, svc, mineID, "G-CASE", "主运输巷", "main", designStations()...)
	tun := mustDerive(t, svc, mineID, tvID)

	res, err := svc.BuildGradeLine(ctx, mineID, 1, GradeBuildRequest{
		TunnelID: &tun.TunnelIDs[0], DensifyDist: 5,
	})
	if err != nil {
		t.Fatalf("生成腰线失败：%v", err)
	}
	if math.Abs(res.AvgSlope-0.005) > 1e-6 {
		t.Errorf("i_avg 应为 0.005，实得 %.6f", res.AvgSlope)
	}
	if math.Abs(res.MaxSlope-0.005) > 1e-6 {
		t.Errorf("max_slope 应为 0.005，实得 %.6f", res.MaxSlope)
	}
	if res.SlopeDirection != "up" || !res.IsMonotonic {
		t.Errorf("应 up + 单调，实得 %q / %v", res.SlopeDirection, res.IsMonotonic)
	}
	if res.Code != "GL-G-CASE" {
		t.Errorf("腰线编号应默认取 GL-<巷道编号>，实得 %q", res.Code)
	}
	// 高程必须来自顶板高，不是测点 Z（造数里测点 Z=1000）。
	for _, p := range res.Points {
		if p.Z > 200 {
			t.Fatalf("第 %d 点高程 %.3f 像是取了测点 Z（1000）而不是顶板高：%s",
				p.Seq, p.Z, p.ZSource)
		}
	}
	// 50 m 按 5 m 加密 → 11 个点（10 段）。
	if len(res.Profile) != 11 {
		t.Errorf("50 m 按 5 m 加密应有 11 点，实得 %d", len(res.Profile))
	}
	if res.Length != 50 {
		t.Errorf("腰线里程总长应为 50，实得 %v", res.Length)
	}
	if len(res.Issues) != 0 {
		t.Errorf("算例不应有任何判定，实得 %+v", res.Issues)
	}

	// 落库：几何点数与坡度都要真的写进去。
	var stored struct {
		Avg    float64
		N      int
		Len    float64
		Mono   bool
		Dir    string
		Densif float64
	}
	err = db.Raw(`SELECT avg_slope AS avg, ST_NPoints(geom) AS n, ST_Length(geom) AS len,
		is_monotonic AS mono, slope_direction AS dir, densify_dist AS densif
		FROM sur_grade_line WHERE id = ?`, res.ID).Scan(&stored).Error
	if err != nil {
		t.Fatalf("读回腰线失败：%v", err)
	}
	if math.Abs(stored.Avg-0.005) > 1e-6 {
		t.Errorf("库里的 avg_slope 应为 0.005，实得 %v（存了百分数？）", stored.Avg)
	}
	if stored.N != 11 {
		t.Errorf("库里几何应有 11 点，实得 %d", stored.N)
	}
	if math.Abs(stored.Len-50) > 1e-3 {
		t.Errorf("库里腰线长度应为 50，实得 %v", stored.Len)
	}
	if !stored.Mono || stored.Dir != "up" {
		t.Errorf("库里应为单调+up，实得 %v/%q", stored.Mono, stored.Dir)
	}
	if stored.Densif != 5 {
		t.Errorf("库里的 densify_dist 应为 5，实得 %v", stored.Densif)
	}
}

// TestIntegrationBuildGradeLineExtend 首末延伸：高程按坡度延续、里程为负/超出、剖面标记。
func TestIntegrationBuildGradeLineExtend(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	tvID := seedGradeTraverse(t, svc, mineID, "G-EXT", "运输大巷", "main", designStations()...)
	tun := mustDerive(t, svc, mineID, tvID)

	res, err := svc.BuildGradeLine(ctx, mineID, 1, GradeBuildRequest{
		TunnelID: &tun.TunnelIDs[0], ExtendStart: 10, ExtendEnd: 10, DensifyDist: 5,
	})
	if err != nil {
		t.Fatalf("生成腰线失败：%v", err)
	}
	if res.ExtendStart != 10 || res.ExtendEnd != 10 {
		t.Errorf("延伸距离应回传 10/10，实得 %v/%v", res.ExtendStart, res.ExtendEnd)
	}
	head, tail := res.Profile[0], res.Profile[len(res.Profile)-1]
	if math.Abs(head.L+10) > 1e-6 {
		t.Errorf("首端里程应为 −10，实得 %.3f", head.L)
	}
	if math.Abs(head.Z-99.95) > 1e-6 {
		t.Errorf("首端高程应按 5‰ 往回延续为 99.950，实得 %.3f", head.Z)
	}
	if !head.Extended {
		t.Error("首端应标记为延伸段（界面画虚线）")
	}
	if math.Abs(tail.L-60) > 1e-6 {
		t.Errorf("末端里程应为 60，实得 %.3f", tail.L)
	}
	if math.Abs(tail.Z-100.3) > 1e-6 {
		t.Errorf("末端高程应按 5‰ 延续为 100.300，实得 %.3f", tail.Z)
	}
	// 11 个原始点 + 首尾各 2 段加密点 = 15。
	if len(res.Profile) != 15 {
		t.Errorf("延伸后应有 15 个剖面点，实得 %d", len(res.Profile))
	}
}

// TestIntegrationBuildGradeLineHump 设计反例 1：驼峰 → 70006，且不落库。
func TestIntegrationBuildGradeLineHump(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	sts := designStations()
	sts[2].RoofElev = roof(100.1) // 第三点比第二点低 → 反坡
	tvID := seedGradeTraverse(t, svc, mineID, "G-HUMP", "甩车道", "main", sts...)
	tun := mustDerive(t, svc, mineID, tvID)

	_, err := svc.BuildGradeLine(ctx, mineID, 1, GradeBuildRequest{TunnelID: &tun.TunnelIDs[0]})
	if err == nil {
		t.Fatal("驼峰必须被拒绝")
	}
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeGradeNonMono {
		t.Fatalf("应报 70006，实得 %v", err)
	}
	if !strings.Contains(e.Msg, "驼峰") {
		t.Errorf("文案应点明驼峰，实得 %s", e.Msg)
	}
	var n int64
	db.Raw(`SELECT count(*) FROM sur_grade_line WHERE mine_id = ?`, mineID).Scan(&n)
	if n != 0 {
		t.Errorf("被拒绝的腰线不能落库，实得 %d 行", n)
	}
}

// TestIntegrationBuildGradeLineAckHump 明确确认后驼峰可以落库，is_monotonic 记 false。
func TestIntegrationBuildGradeLineAckHump(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	sts := designStations()
	sts[2].RoofElev = roof(100.1)
	tvID := seedGradeTraverse(t, svc, mineID, "G-ACK", "甩车道", "main", sts...)
	tun := mustDerive(t, svc, mineID, tvID)

	res, err := svc.BuildGradeLine(ctx, mineID, 1, GradeBuildRequest{
		TunnelID: &tun.TunnelIDs[0], AckNonMonotonic: true,
	})
	if err != nil {
		t.Fatalf("确认后应允许保存：%v", err)
	}
	if res.IsMonotonic {
		t.Error("确认落库后 is_monotonic 必须仍为 false：那个字段记录的是事实，不是「已处理」")
	}
	if len(res.Warnings) == 0 {
		t.Error("确认放行时应留一条告警，否则事后没人知道这条腰线有反坡")
	}
}

// TestIntegrationBuildGradeLineResidual 设计反例 2：第三点抄错 → 70012。
func TestIntegrationBuildGradeLineResidual(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	sts := designStations()
	sts[2].RoofElev = roof(100.31) // 比等坡线高 60 mm
	tvID := seedGradeTraverse(t, svc, mineID, "G-RES", "运输巷", "main", sts...)
	tun := mustDerive(t, svc, mineID, tvID)

	_, err := svc.BuildGradeLine(ctx, mineID, 1, GradeBuildRequest{TunnelID: &tun.TunnelIDs[0]})
	if err == nil {
		t.Fatal("残差超限必须被拒绝")
	}
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeGradeResidual {
		t.Fatalf("应报 70012，实得 %v", err)
	}
	if !strings.Contains(e.Msg, "60") {
		t.Errorf("文案应给出偏了多少毫米（60），实得 %s", e.Msg)
	}
}

// TestIntegrationBuildGradeLineSlopeWarn 坡度超限只告警、仍落库（70007 不阻断）。
func TestIntegrationBuildGradeLineSlopeWarn(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	// 50 m 抬高 8 m = 16% > 15%，且三点等坡（不触发驼峰/残差）。
	sts := []StationInput{
		{StationNo: "S1", E: 0, N: 0, Z: 1000, RoofElev: roof(100)},
		{StationNo: "S2", E: 25, N: 0, Z: 1000, RoofElev: roof(104)},
		{StationNo: "S3", E: 50, N: 0, Z: 1000, RoofElev: roof(108)},
	}
	tvID := seedGradeTraverse(t, svc, mineID, "G-SLP", "斜坡道", "main", sts...)
	tun := mustDerive(t, svc, mineID, tvID)

	res, err := svc.BuildGradeLine(ctx, mineID, 1, GradeBuildRequest{TunnelID: &tun.TunnelIDs[0]})
	if err != nil {
		t.Fatalf("坡度超限只是告警，不该失败：%v", err)
	}
	if math.Abs(res.MaxSlope-0.16) > 1e-6 {
		t.Errorf("max_slope 应为 0.16，实得 %.6f", res.MaxSlope)
	}
	hit := false
	for _, it := range res.Issues {
		if it.Kind == "slope_exceeded" {
			hit = true
			if it.Blocking {
				t.Error("70007 不能阻断")
			}
		}
	}
	if !hit {
		t.Errorf("应有 slope_exceeded 判定，实得 %+v", res.Issues)
	}
	if len(res.Warnings) == 0 {
		t.Error("告警文案要进 Warnings")
	}
}

// TestIntegrationBuildGradeLineUpsert 同巷道重新生成：覆盖而不是新增一条。
func TestIntegrationBuildGradeLineUpsert(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	tvID := seedGradeTraverse(t, svc, mineID, "G-UP", "主运输巷", "main", designStations()...)
	tun := mustDerive(t, svc, mineID, tvID)

	r1, err := svc.BuildGradeLine(ctx, mineID, 1, GradeBuildRequest{TunnelID: &tun.TunnelIDs[0]})
	if err != nil {
		t.Fatalf("第一次生成失败：%v", err)
	}
	r2, err := svc.BuildGradeLine(ctx, mineID, 1, GradeBuildRequest{
		TunnelID: &tun.TunnelIDs[0], ExtendStart: 5,
	})
	if err != nil {
		t.Fatalf("第二次生成失败：%v", err)
	}
	if r2.ID != r1.ID {
		t.Errorf("同巷道同编号应覆盖同一条记录（%d ≠ %d）", r2.ID, r1.ID)
	}
	if r2.Version <= r1.Version {
		t.Errorf("覆盖后版本号应递增，实得 %d → %d", r1.Version, r2.Version)
	}
	rows, err := svc.ListGradeLines(ctx, mineID, tun.TunnelIDs[0])
	if err != nil {
		t.Fatalf("腰线列表失败：%v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("应只有 1 条腰线，实得 %d：覆盖写成新增后出图会画出两条几乎重合的线",
			len(rows))
	}
	if rows[0].ExtendStart != 5 {
		t.Errorf("覆盖后延伸距离应为 5，实得 %v", rows[0].ExtendStart)
	}
}

// TestIntegrationBuildGradeLineByTraverseID 从导线页跳过来（只传 traverseId）也能用：
// 内部会自动派生巷道，不需要用户先回列表点一次"生成"。
func TestIntegrationGradeHorizontalChainage(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()
	stations := make([]StationInput, 21)
	for index := range stations {
		zValue := 950 + float64(index)*0.1
		stations[index] = StationInput{StationNo: fmt.Sprintf("S%d", index), E: 500000 + float64(index)*20, N: 3200000, Z: zValue, RoofElev: roof(zValue + 1.8)}
	}
	traverse := seedGradeTraverse(t, svc, mineID, "G-400", "主运输巷", "main", stations...)
	line, err := svc.BuildGradeLine(ctx, mineID, 1, GradeBuildRequest{TraverseID: &traverse, DensifyDist: 5, Datum: "roof"})
	if err != nil {
		t.Fatal(err)
	}
	if line.Length != 400 || len(line.Profile) != 81 || math.Abs(line.AvgSlope-0.005) > 1e-9 {
		t.Errorf("length=%v profile=%d slope=%v", line.Length, len(line.Profile), line.AvgSlope)
	}
	rows, err := svc.ListGradeLines(ctx, mineID, line.TunnelID)
	if err != nil || len(rows) != 1 {
		t.Fatalf("reload: %v, count=%d", err, len(rows))
	}
	loaded := rows[0]
	if len(loaded.Profile) != 81 || len(loaded.Segments) != 20 || len(loaded.Points) != 21 || loaded.Profile[80].Z != 953.8 {
		t.Fatalf("reload profile=%d segments=%d points=%d", len(loaded.Profile), len(loaded.Segments), len(loaded.Points))
	}
	if err := db.Exec(`UPDATE sur_grade_line SET detail_snapshot=NULL WHERE mine_id=? AND id=?`, mineID, line.ID).Error; err != nil {
		t.Fatal(err)
	}
	legacy, err := svc.ListGradeLines(ctx, mineID, line.TunnelID)
	if err != nil || len(legacy) != 1 || len(legacy[0].Profile) != 81 || legacy[0].Profile[80].L != 400 || len(legacy[0].Warnings) == 0 || len(legacy[0].Points) != 0 {
		t.Fatalf("legacy profile missing or fabricated station data: %v", err)
	}
}

func TestIntegrationBuildGradeLineByTraverseID(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	tvID := seedGradeTraverse(t, svc, mineID, "G-BY-TV", "回风巷", "branch", designStations()...)
	res, err := svc.BuildGradeLine(ctx, mineID, 1, GradeBuildRequest{TraverseID: &tvID})
	if err != nil {
		t.Fatalf("按导线生成腰线失败：%v", err)
	}
	if res.TunnelNo != "G-BY-TV" {
		t.Errorf("巷道编号应取自导线，实得 %q", res.TunnelNo)
	}
	// branch → crosscut（穿脉）
	list, _ := svc.ListTunnels(ctx, mineID, "")
	if len(list) != 1 || list[0].TunnelType != "crosscut" {
		t.Errorf("branch 应自动派生成 crosscut，实得 %+v", list)
	}
}

// TestIntegrationBuildGradeLineRejectsBadTunnel 不存在的巷道给出可操作的提示。
func TestIntegrationBuildGradeLineRejectsBadTunnel(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	bad := int64(99999999)
	_, err := svc.BuildGradeLine(ctx, mineID, 1, GradeBuildRequest{TunnelID: &bad})
	if err == nil {
		t.Fatal("不存在的巷道必须报错")
	}
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeBadParam {
		t.Fatalf("应报参数错，实得 %v", err)
	}
	if !strings.Contains(e.Msg, "从导线生成") {
		t.Errorf("提示应指出下一步动作，实得 %s", e.Msg)
	}
}

// TestIntegrationBuildGradeLineRejectsBadParams 参数区间：延伸/加密/坡度/容差各自的上限。
func TestIntegrationBuildGradeLineRejectsBadParams(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	tvID := seedGradeTraverse(t, svc, mineID, "G-BAD", "主运输巷", "main", designStations()...)
	tun := mustDerive(t, svc, mineID, tvID)
	id := tun.TunnelIDs[0]

	cases := []struct {
		name string
		in   GradeBuildRequest
		want string
	}{
		{"延伸过长", GradeBuildRequest{TunnelID: &id, ExtendStart: 9999}, "上限"},
		{"加密过密", GradeBuildRequest{TunnelID: &id, DensifyDist: 500}, "上限"},
		{"坡度填成百分数", GradeBuildRequest{TunnelID: &id, MaxSlope: 15}, "小数"},
		{"容差过大", GradeBuildRequest{TunnelID: &id, TolResidual: 10}, "容差"},
		{"基准写错", GradeBuildRequest{TunnelID: &id, Datum: "top"}, "roof"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.BuildGradeLine(ctx, mineID, 1, tc.in)
			if err == nil {
				t.Fatalf("%s 应被拒绝", tc.name)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("提示应包含 %q，实得 %v", tc.want, err)
			}
		})
	}
}

// mustDerive 派生一条巷道并返回删除 id；失败直接终止用例。
func mustDerive(t *testing.T, svc *Service, mineID, traverseID int64) *DeriveTunnelsResult {
	t.Helper()
	res, err := svc.DeriveTunnels(context.Background(), mineID, 1,
		DeriveTunnelsRequest{TraverseIDs: []int64{traverseID}})
	if err != nil {
		t.Fatalf("派生巷道失败：%v", err)
	}
	if len(res.TunnelIDs) != 1 {
		t.Fatalf("应派生 1 条巷道，实得 %d", len(res.TunnelIDs))
	}
	return res
}
