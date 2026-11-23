// block_prism_integration_test.go S3 块段棱柱取数的集成回归（DSN 门控）。
//
// 钉的不是"能取到数据"，而是三件错了不会报错的事：
//
//	· 厚度取的是**最近一次**计算的 thickness_vertical（不是平均、不是 thickness_used）；
//	· 标高只认中段，没中段就是 nil（不猜），配套的 UnlocatedCount 要准；
//	· 重叠判定用"真相交且交面积 > 1e-6"，相邻块段共用边界不算重叠。
//
// 造数沿用 block_integration_test.go 的 fixture（同一个包，直接复用）。
package reserve

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"gorm.io/gorm"
)

// seedLevel 造一个中段（prj_level.elevation 是三维唯一的标高来源）。
//
// 本包的测试不能 import project 模块（架构校验），所以直接原生 SQL 写表——
// 与 seedUnitScheme / seedBlockSegment 同一套做法。
func seedLevel(t *testing.T, db *gorm.DB, mineID int64, code, name string, elevation float64, sortNo int) int64 {
	t.Helper()
	var id int64
	if err := db.Raw(`
		INSERT INTO prj_level (mine_id, code, name, elevation, level_type, sort_no)
		VALUES (?, ?, ?, ?, 'level', ?)
		RETURNING id`, mineID, code, name, elevation, sortNo).Scan(&id).Error; err != nil {
		t.Fatalf("造中段失败：%v", err)
	}
	return id
}

// divideWithLevel 用给定中段划分两个相邻 10×10 方块，返回 (块段 id 列表)。
func divideWithLevel(t *testing.T, f *blockFixture, levelID int64) []int64 {
	t.Helper()
	in := f.divideInput(false)
	for i := range in.Blocks {
		in.Blocks[i].LevelID = levelID
	}
	if _, err := f.svc.Divide(context.Background(), f.mineID, 1, in); err != nil {
		t.Fatalf("划分失败：%v", err)
	}
	list, err := f.svc.ListBlocks(context.Background(), f.mineID, BlockQuery{ProjectID: f.projectID, Page: 1, Size: 50})
	if err != nil {
		t.Fatalf("块段列表失败：%v", err)
	}
	ids := make([]int64, 0, len(list.Items))
	for _, b := range list.Items {
		ids = append(ids, b.ID)
	}
	return ids
}

func TestIntegrationBlockPrisms(t *testing.T) {
	db := openTestDB(t)
	f := newBlockFixture(t, db)
	ctx := context.Background()
	levelID := seedLevel(t, db, f.mineID, "1050", "1050 中段", 1050, 10)

	ids := divideWithLevel(t, f, levelID)
	if len(ids) != 2 {
		t.Fatalf("应建 2 个块段，实际 %d", len(ids))
	}
	// 算一次，让 res_block_calc 里有厚度可用（不计算时厚度应为 nil，见下一个用例）
	if _, err := f.svc.CalcBlocks(ctx, f.mineID, 1, f.calcInput(ids)); err != nil {
		t.Fatalf("块段计算失败：%v", err)
	}

	res, err := f.svc.BlockPrisms(ctx, f.mineID, f.projectID)
	if err != nil {
		t.Fatalf("取块段棱柱失败：%v", err)
	}
	if len(res.Blocks) != 2 {
		t.Fatalf("应有 2 块，实际 %d", len(res.Blocks))
	}
	if len(res.Levels) != 1 {
		t.Fatalf("应派生 1 个中段层，实际 %d", len(res.Levels))
	}
	lv := res.Levels[0]
	if lv.Elevation != 1050 || lv.Code != "1050" || lv.BlockCount != 2 {
		t.Errorf("中段层不对：%+v", lv)
	}

	for _, b := range res.Blocks {
		if !strings.HasPrefix(b.Boundary, "POLYGON") {
			t.Errorf("块段 %s 的边界不是 POLYGON：%.20s", b.BlockNo, b.Boundary)
		}
		if b.LevelElevation == nil || *b.LevelElevation != 1050 {
			t.Errorf("块段 %s 标高应为 1050，实际 %v", b.BlockNo, b.LevelElevation)
		}
		// 挤出只认竖直厚度：必须取到值，且是正数
		if b.ThicknessVertical == nil || *b.ThicknessVertical <= 0 {
			t.Errorf("块段 %s 竖直厚度应 > 0，实际 %v", b.BlockNo, b.ThicknessVertical)
		}
		if b.CalcAt == nil {
			t.Errorf("块段 %s 应带计算时间", b.BlockNo)
		}
		// 相邻块段共用边 x=10：交集面积为 0，不算重叠（用 && 判就会误报）
		if len(b.Overlaps) != 0 {
			t.Errorf("块段 %s 不应有重叠，实际 %v", b.BlockNo, b.Overlaps)
		}
	}
	if res.UnlocatedCount != 0 || res.NoThicknessCount != 0 || res.OverlapPairCount != 0 {
		t.Errorf("统计不对：未定位 %d / 无厚度 %d / 重叠对 %d",
			res.UnlocatedCount, res.NoThicknessCount, res.OverlapPairCount)
	}

	// 三维用不到的字段不许泄漏（泄漏了早晚会有人拿它去做第二套计算）
	raw, _ := json.Marshal(res)
	for _, leak := range []string{`"createdBy"`, `"version"`, `"deletedAt"`, `"mineId"`} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("响应里泄漏了内部字段 %s", leak)
		}
	}
}

// TestIntegrationBlockPrismsOverlap 直接插一条压住 B-A 一半的块段，验证重叠对能被查出来。
//
// 为什么绕过 Divide：划分入口会在事务里硬拦重叠（那是写入侧的正确行为），
// 所以"重叠数据"只能从后门造。这也正是三维的价值——存量数据里已经存在的重叠，
// 靠流水拦不住，只能靠看。
func TestIntegrationBlockPrismsOverlap(t *testing.T) {
	db := openTestDB(t)
	f := newBlockFixture(t, db)
	ctx := context.Background()
	levelID := seedLevel(t, db, f.mineID, "1050", "1050 中段", 1050, 10)

	ids := divideWithLevel(t, f, levelID)
	if len(ids) != 2 {
		t.Fatalf("应建 2 个块段，实际 %d", len(ids))
	}

	// 与 B-A（0,0)-(10,10) 交出一块 4×10 的区域；刻意停在 x=9，不碰 B-B（从 x=10 起）
	var overlapID int64
	if err := db.Raw(`
		INSERT INTO res_block (mine_id, project_id, block_no, reserve_category, source_mode,
		                       level_id, boundary)
		VALUES (?, ?, 'B-X', 'measured', 'manual', ?,
		        ST_GeomFromText('POLYGON((5 0,9 0,9 10,5 10,5 0))', 0))
		RETURNING id`, f.mineID, f.projectID, levelID).Scan(&overlapID).Error; err != nil {
		t.Fatalf("造重叠块段失败：%v", err)
	}

	res, err := f.svc.BlockPrisms(ctx, f.mineID, f.projectID)
	if err != nil {
		t.Fatalf("取块段棱柱失败：%v", err)
	}
	if res.OverlapPairCount != 1 {
		t.Fatalf("应检出 1 对重叠，实际 %d", res.OverlapPairCount)
	}
	byID := make(map[int64]BlockPrism, len(res.Blocks))
	for _, b := range res.Blocks {
		byID[b.ID] = b
	}
	x := byID[overlapID]
	if len(x.Overlaps) != 1 {
		t.Fatalf("重叠块段应指向 1 个邻居，实际 %v", x.Overlaps)
	}
	// 重叠必须是双向的：只标一侧，用户从另一侧看就以为没问题
	other := byID[x.Overlaps[0]]
	found := false
	for _, o := range other.Overlaps {
		if o == overlapID {
			found = true
		}
	}
	if !found {
		t.Errorf("重叠关系应双向：%s 没指回制造出来的那块", other.BlockNo)
	}
}

// TestIntegrationBlockPrismsUnlocated 没有中段 + 没有计算的块段：标高与厚度都是 nil，统计要如实。
//
// 这两种情况三维都不能猜：标高猜错 = 整块矿凭空上下平移；厚度猜错 = 体积直接错一个量级。
func TestIntegrationBlockPrismsUnlocated(t *testing.T) {
	db := openTestDB(t)
	f := newBlockFixture(t, db)
	ctx := context.Background()

	// LevelID 留 0：划分允许"不挂中段"（三角网块段可以跨中段）
	ids := divideWithLevel(t, f, 0)
	if len(ids) != 2 {
		t.Fatalf("应建 2 个块段，实际 %d", len(ids))
	}

	res, err := f.svc.BlockPrisms(ctx, f.mineID, f.projectID)
	if err != nil {
		t.Fatalf("取块段棱柱失败：%v", err)
	}
	if res.UnlocatedCount != 2 {
		t.Errorf("应为 2 块未定位，实际 %d", res.UnlocatedCount)
	}
	if res.NoThicknessCount != 2 {
		t.Errorf("应为 2 块无厚度，实际 %d", res.NoThicknessCount)
	}
	if len(res.Levels) != 0 {
		t.Errorf("没有中段就不该有层，实际 %d 层", len(res.Levels))
	}
	for _, b := range res.Blocks {
		if b.LevelElevation != nil {
			t.Errorf("块段 %s 不该有标高（不许猜），实际 %v", b.BlockNo, *b.LevelElevation)
		}
		if b.ThicknessVertical != nil {
			t.Errorf("块段 %s 不该有厚度（没算过就不许编），实际 %v", b.BlockNo, *b.ThicknessVertical)
		}
	}
}

// TestIntegrationBlockPrismsEmpty 项目里没块段：回 []，不是 null。
func TestIntegrationBlockPrismsEmpty(t *testing.T) {
	db := openTestDB(t)
	f := newBlockFixture(t, db)

	res, err := f.svc.BlockPrisms(context.Background(), f.mineID, f.projectID)
	if err != nil {
		t.Fatalf("空项目也应成功返回：%v", err)
	}
	if res.Blocks == nil || len(res.Blocks) != 0 {
		t.Errorf("blocks 应为空切片而不是 nil：%#v", res.Blocks)
	}
	if res.Levels == nil || len(res.Levels) != 0 {
		t.Errorf("levels 应为空切片而不是 nil：%#v", res.Levels)
	}
	raw, _ := json.Marshal(res)
	if !strings.Contains(string(raw), `"blocks":[]`) || !strings.Contains(string(raw), `"levels":[]`) {
		t.Errorf("空集合必须序列化成 []：%s", string(raw))
	}
}

// TestIntegrationBlockPrismsBadProject seriesId/projectId 缺失、跨矿、不存在都要报错。
func TestIntegrationBlockPrismsBadProject(t *testing.T) {
	db := openTestDB(t)
	f := newBlockFixture(t, db)
	otherMine := setupMine(t, db)

	if _, err := f.svc.BlockPrisms(context.Background(), f.mineID, 0); err == nil {
		t.Error("projectId=0 应报参数错")
	}
	if _, err := f.svc.BlockPrisms(context.Background(), f.mineID, 999999); err == nil {
		t.Error("不存在的项目应报错")
	}
	// 跨矿：项目存在，但不属于这个矿山
	if _, err := f.svc.BlockPrisms(context.Background(), otherMine, f.projectID); err == nil {
		t.Error("跨矿山取项目应报错")
	}
}
