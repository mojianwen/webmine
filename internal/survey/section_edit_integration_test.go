package survey

import (
	"context"
	"math"
	"testing"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// ===== M5-3（API-138/139/140）集成测试 =====

// seedTraverse 建一条沿 +E 的 100 m 水平导线，返回导线 id。
func seedTraverse(t *testing.T, svc *Service, mineID int64, code, name string) int64 {
	t.Helper()
	d, err := svc.CreateTraverse(context.Background(), mineID, 1, CreateTraverseRequest{
		Code: code, TunnelName: name, TraverseType: "main", Stations: straightStations(),
	})
	if err != nil {
		t.Fatalf("建导线失败：%v", err)
	}
	return d.Traverse.ID
}

// TestIntegrationInterpolateArch 拱部实测点内插：dryRun 不落库，真跑落一条并定位正确。
func TestIntegrationInterpolateArch(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()
	traverseID := seedTraverse(t, svc, mineID, "K1-ARCH", "1# 沿脉")

	req := InterpolateArchRequest{
		TraverseID: traverseID,
		Station:    50,
		Width:      4,
		WallHeight: 1.5,
		// 现场量的两个点：拱顶（U=0）与右拱腰（U=B/4=1），左侧镜像补全。
		KeyPoints: [][2]float64{{0, 2.8333}, {1, 2.4}},
		Samples:   12,
		DryRun:    true,
	}

	// ① dryRun：形状与面积都算出来，但库里的断面数不变。
	dry, err := svc.InterpolateArch(ctx, mineID, 1, req)
	if err != nil {
		t.Fatalf("预览失败：%v", err)
	}
	if !dry.Mirrored {
		t.Error("只给单侧点应镜像补全（Mirrored=true）")
	}
	if dry.Section.Area == nil || *dry.Section.Area <= 0 {
		t.Fatalf("预览面积 = %v，期望 > 0", dry.Section.Area)
	}
	if math.Abs(dry.CrownRise-1.3333) > 1e-3 {
		t.Errorf("拱顶升高 = %v，期望 1.3333", dry.CrownRise)
	}
	if math.Abs(dry.HaunchRise-0.9) > 1e-6 {
		t.Errorf("拱腰升高 = %v，期望 0.9（实测点就在 U=B/4）", dry.HaunchRise)
	}
	var n int64
	db.Raw(`SELECT count(*) FROM sur_tunnel_section WHERE mine_id = ?`, mineID).Scan(&n)
	if n != 0 {
		t.Fatalf("dryRun 之后库里出现了 %d 条断面（预览绝不能落库）", n)
	}

	// ② 真跑
	req.DryRun = false
	saved, err := svc.InterpolateArch(ctx, mineID, 1, req)
	if err != nil {
		t.Fatalf("保存失败：%v", err)
	}
	if saved.Section.ID == 0 {
		t.Fatal("保存后断面 id 为空")
	}
	if !saved.Section.IsInterpolated {
		t.Error("内插断面必须打 isInterpolated 标记（F-E05 要求与实测区分）")
	}
	if saved.Section.SourceMode != "arch_interp" {
		t.Errorf("sourceMode = %q，期望 arch_interp", saved.Section.SourceMode)
	}
	if !saved.Section.PointsAvailable || len(saved.Section.Points) < 10 {
		t.Errorf("点列应随断面一起返回（界面画图要用），实得 %d 点", len(saved.Section.Points))
	}

	// ③ 直查 PostGIS 的三维包围盒
	var b struct {
		XMin, XMax, YMin, YMax, ZMin, ZMax float64
	}
	err = db.Raw(`SELECT ST_XMin(Box3D(geom)) AS x_min, ST_XMax(Box3D(geom)) AS x_max,
		ST_YMin(Box3D(geom)) AS y_min, ST_YMax(Box3D(geom)) AS y_max,
		ST_ZMin(Box3D(geom)) AS z_min, ST_ZMax(Box3D(geom)) AS z_max
		FROM sur_tunnel_section WHERE id = ?`, saved.Section.ID).Scan(&b).Error
	if err != nil {
		t.Fatalf("查包围盒失败：%v", err)
	}
	if math.Abs(b.XMin-50) > 1e-6 || math.Abs(b.XMax-50) > 1e-6 {
		t.Errorf("断面 X 范围 = [%v,%v]，期望都等于桩号 50", b.XMin, b.XMax)
	}
	// 净宽 4 → N ∈ [-2, 2]（前进 +E 时右向为 −N）
	if math.Abs(b.YMin+2) > 1e-6 || math.Abs(b.YMax-2) > 1e-6 {
		t.Errorf("断面 N 范围 = [%v,%v]，期望 [-2,2]", b.YMin, b.YMax)
	}
	// centerOffset=0 → 底板在世界 Z=1000；拱顶 2.8333 m
	if math.Abs(b.ZMin-1000) > 1e-6 {
		t.Errorf("底板 Z = %v，期望 1000", b.ZMin)
	}
	if math.Abs(b.ZMax-1002.8333) > 1e-3 {
		t.Errorf("拱顶 Z = %v，期望 1002.8333", b.ZMax)
	}
}

// TestIntegrationSearchAndUpdateSections 列表检索 + 改中心偏移（API-138/139）。
func TestIntegrationSearchAndUpdateSections(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()
	traverseID := seedTraverse(t, svc, mineID, "K1-EDIT", "2# 沿脉")

	// 两条断面：一条矩形（支距法）、一条内插拱，用类型与内插标记各筛一次。
	if _, err := svc.AddOffset(ctx, mineID, 1, traverseID, OffsetRequest{
		StationSeq: 1, StepDist: 10, LeftDist: 1.2, RightDist: 1.2,
		UpHeight: 1.4, DownHeight: 1.0, SectionType: "rect",
	}); err != nil {
		t.Fatalf("录支距失败：%v", err)
	}
	arch, err := svc.InterpolateArch(ctx, mineID, 1, InterpolateArchRequest{
		TraverseID: traverseID, Station: 60, Width: 4, WallHeight: 1.5,
		KeyPoints: [][2]float64{{0, 2.8333}, {1, 2.4}}, Samples: 12,
	})
	if err != nil {
		t.Fatalf("内插失败：%v", err)
	}

	// ① 全量
	all, total, err := svc.SearchSections(ctx, mineID, SectionFilter{Limit: 50})
	if err != nil {
		t.Fatalf("检索失败：%v", err)
	}
	if total != 2 || len(all) != 2 {
		t.Fatalf("total=%d len=%d，期望都是 2", total, len(all))
	}
	// 列表要带导线侧信息（页面显示"哪条巷道第几段"）
	for _, s := range all {
		if s.TunnelName != "2# 沿脉" || s.TraverseCode != "K1-EDIT" {
			t.Errorf("列表行缺导线信息：tunnel=%q code=%q", s.TunnelName, s.TraverseCode)
		}
	}

	// ② 按类型筛
	rects, n, err := svc.SearchSections(ctx, mineID, SectionFilter{SectionType: "rect", Limit: 50})
	if err != nil {
		t.Fatalf("按类型检索失败：%v", err)
	}
	if n != 1 || len(rects) != 1 || rects[0].SectionType != "rect" {
		t.Errorf("按类型筛 rect：total=%d len=%d", n, len(rects))
	}

	// ③ 按内插标记筛
	yes := true
	interp, n, err := svc.SearchSections(ctx, mineID, SectionFilter{IsInterpolated: &yes, Limit: 50})
	if err != nil {
		t.Fatalf("按内插标记检索失败：%v", err)
	}
	if n != 1 || len(interp) != 1 || interp[0].ID != arch.Section.ID {
		t.Errorf("按内插筛：total=%d len=%d", n, len(interp))
	}

	// ④ 关键字命中巷道名
	byName, n, err := svc.SearchSections(ctx, mineID, SectionFilter{Keyword: "2# 沿脉", Limit: 50})
	if err != nil || n != 2 {
		t.Errorf("按巷道名检索 total=%d err=%v，期望 2", n, err)
	}
	_ = byName

	// ⑤ limit 越界必须报 400，不能静默回落（历史上 geo 那边静默改 20，查过很久）
	_, _, err = svc.SearchSections(ctx, mineID, SectionFilter{Limit: maxSectionPageSize + 1})
	if c := errCode(err); c != errs.CodeBadParam {
		t.Errorf("limit 越界应报 10001，实得 %d", c)
	}

	// ⑥ 改中心偏移：面积不变、Z 整体下移 1 m、version +1
	before := *arch.Section.Area
	updated, err := svc.UpdateSection(ctx, mineID, 1, arch.Section.ID, UpdateSectionRequest{
		Version:      arch.Section.Version,
		CenterOffset: ptrFloat(-1),
	})
	if err != nil {
		t.Fatalf("改断面失败：%v", err)
	}
	if updated.Area == nil || math.Abs(*updated.Area-before) > 1e-4 {
		t.Errorf("中心偏移改变了面积：%v → %v（BR-35 是移动坐标原点，面积必须不变）", before, updated.Area)
	}
	if math.Abs(updated.CenterOffset+1) > 1e-9 {
		t.Errorf("centerOffset = %v，期望 -1", updated.CenterOffset)
	}
	if updated.Version != arch.Section.Version+1 {
		t.Errorf("version = %d，期望 %d", updated.Version, arch.Section.Version+1)
	}

	var b struct{ ZMin, ZMax float64 }
	db.Raw(`SELECT ST_ZMin(Box3D(geom)) AS z_min, ST_ZMax(Box3D(geom)) AS z_max
		FROM sur_tunnel_section WHERE id = ?`, arch.Section.ID).Scan(&b)
	if math.Abs(b.ZMin-999) > 1e-6 {
		t.Errorf("底板 Z = %v，期望 999（centerOffset=−1 表示中线在底板以上 1 m）", b.ZMin)
	}
	if math.Abs(b.ZMax-1001.8333) > 1e-3 {
		t.Errorf("拱顶 Z = %v，期望 1001.8333", b.ZMax)
	}

	// ⑦ 用过期的 version 再改一次 → 10005（并发冲突），不能静默覆盖
	_, err = svc.UpdateSection(ctx, mineID, 1, arch.Section.ID, UpdateSectionRequest{
		Version:      arch.Section.Version, // 旧版本号
		CenterOffset: ptrFloat(-2),
	})
	if c := errCode(err); c != errs.CodeStateConflict {
		t.Errorf("过期 version 应报 10005，实得 %d（%v）", c, err)
	}
}

// TestIntegrationInterpolateArchRejects 参数不合法时报 70009，而不是落一条错断面。
func TestIntegrationInterpolateArchRejects(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()
	traverseID := seedTraverse(t, svc, mineID, "K1-BAD", "3# 沿脉")

	_, err := svc.InterpolateArch(ctx, mineID, 1, InterpolateArchRequest{
		TraverseID: traverseID, Station: 20, Width: 4, WallHeight: 1.5,
		// 第 2 个点 U=2.5 超出半净宽 2
		KeyPoints: [][2]float64{{0, 2.8}, {2.5, 2.4}},
	})
	if c := errCode(err); c != errs.CodeSectionParam {
		t.Errorf("实测点越界应报 70009，实得 %d（%v）", c, err)
	}

	// 桩号超导线长度：给告警但照样落库（现场量距比导线长是常事）
	res, err := svc.InterpolateArch(ctx, mineID, 1, InterpolateArchRequest{
		TraverseID: traverseID, Station: 500, Width: 4, WallHeight: 1.5,
		KeyPoints: [][2]float64{{0, 2.8}},
	})
	if err != nil {
		t.Fatalf("桩号超长不该报错：%v", err)
	}
	found := false
	for _, w := range res.Warnings {
		if w != "" {
			found = true
		}
	}
	if !found {
		t.Error("桩号 500 超出导线 100 m，应给非阻断告警")
	}
}
