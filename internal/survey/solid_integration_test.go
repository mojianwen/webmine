package survey

import (
	"context"
	"math"
	"strconv"
	"testing"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// addRectSections 在导线上按 10 m 步距造 n 个矩形断面（2.4 m × 2.4 m，面积 5.76）。
// 用矩形而不是拱形：蒙皮测的是"点怎么连、体积怎么算"，形状越简单，
// 出错时越容易看出是哪一步的问题。
func addRectSections(t *testing.T, svc *Service, mineID, traverseID int64, n int) {
	t.Helper()
	ctx := context.Background()
	for i := 1; i <= n; i++ {
		if _, err := svc.AddOffset(ctx, mineID, 1, traverseID, OffsetRequest{
			StationSeq: i, StepDist: float64(i) * 10,
			LeftDist: 1.2, RightDist: 1.2, UpHeight: 1.4, DownHeight: 1.0,
			SectionType: "rect",
		}); err != nil {
			t.Fatalf("造第 %d 个断面失败：%v", i, err)
		}
	}
}

// prepareOneSolid 预建一条实体行，返回 id。
func prepareOneSolid(t *testing.T, svc *Service, mineID, traverseID int64) int64 {
	t.Helper()
	id, err := svc.repo.PrepareSolid(context.Background(), nil, &TunnelSolid{
		MineID: mineID, Code: "T-" + itoa64(traverseID), Status: "building", CreatedBy: 1,
	})
	if err != nil {
		t.Fatalf("预建实体失败：%v", err)
	}
	return id
}

func itoa64(v int64) string { return strconv.FormatInt(v, 10) }

// TestIntegrationBuildSolid 主链路：3 段矩形断面 → 蒙皮 → SFCGAL 体积 → 落库。
//
// 这条链路上最容易"看起来成功"的失败是**体积**：面片连错了照样能算出一个正数，
// 图形却完全不是那个东西。所以这里不信 Go 里的中间值，直接查库里落的 volume，
// 并与"面积 × 长度"这个手算值对照。
func TestIntegrationBuildSolid(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	traverseID := seedTraverse(t, svc, mineID, "K1-SOLID", "3# 沿脉")
	addRectSections(t, svc, mineID, traverseID, 3) // 桩号 10 / 20 / 30

	solidID := prepareOneSolid(t, svc, mineID, traverseID)
	res, err := svc.ExecuteSolidBuild(ctx, mineID, 1, solidTaskParams{
		MergeCrossing: true,
		Items:         []solidBuildItem{{TraverseID: traverseID, SolidID: solidID}},
	}, nil)
	if err != nil {
		t.Fatalf("构体失败：%v", err)
	}
	if len(res.SolidIDs) != 1 || res.SolidIDs[0] != solidID {
		t.Fatalf("返回 solidIds = %v，期望 [%d]", res.SolidIDs, solidID)
	}

	var row struct {
		Status      string
		Volume      *float64
		FaceCount   int64
		VertexCount int64
		IsClosed    bool
		ExitPassed  bool
		MergedIDs   string
	}
	db.Raw(`SELECT status, volume, face_count, vertex_count, is_closed, exit_check_passed,
			merged_tunnel_ids::text AS merged_ids
		FROM sur_solid WHERE id = ?`, solidID).Scan(&row)

	if row.Status != "ready" {
		t.Errorf("status = %q，期望 ready", row.Status)
	}
	if !row.IsClosed {
		t.Error("3 段断面构成的实体应闭合")
	}
	if row.ExitPassed {
		t.Error("M5-4 未实现出口检查，exit_check_passed 必须为 false")
	}

	// 等截面直巷道：体积 = 断面面积 × 首末桩号差 = 5.76 × 20 = 115.2
	// 容差 1%：弧长重采样切角会让面积略缩，矩形断面只有 4 个顶点，切角不能忽略。
	if row.Volume == nil {
		t.Fatal("volume 为空")
	}
	want := 5.76 * 20
	if d := math.Abs(*row.Volume-want) / want; d > 0.01 {
		t.Errorf("体积 = %.3f m³，期望 ≈ %.2f m³（差 %.2f%%）", *row.Volume, want, d*100)
	}
	if row.FaceCount <= 0 || row.VertexCount <= 0 {
		t.Errorf("面数/点数 = %d/%d，都应大于 0", row.FaceCount, row.VertexCount)
	}
	if row.MergedIDs != "{"+itoa64(traverseID)+"}" {
		t.Errorf("merged_tunnel_ids = %q，期望 {%d}", row.MergedIDs, traverseID)
	}

	if _, err := svc.GetSolid(ctx, mineID, solidID); err != nil {
		t.Errorf("读实体详情失败：%v", err)
	}
}

// TestIntegrationBuildSolidFewSections 断面不足 3 个必须报 70005，而不是生成一个破实体。
func TestIntegrationBuildSolidFewSections(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	traverseID := seedTraverse(t, svc, mineID, "K1-FEW", "4# 沿脉")
	addRectSections(t, svc, mineID, traverseID, 2)

	// 同步闸门：提交阶段就该拦下来
	_, err := svc.BuildSolid(ctx, mineID, 1, BuildSolidRequest{TraverseIDs: []int64{traverseID}})
	if err == nil {
		t.Fatal("断面只有 2 个时应报错")
	}
	if c := errCode(err); c != errs.CodeSectionFew {
		t.Errorf("错误码 = %d，期望 70005", c)
	}

	// 任务路径：同样要拦（否则会落一条 invalid 的实体，用户以为成功了）
	solidID := prepareOneSolid(t, svc, mineID, traverseID)
	res, err := svc.ExecuteSolidBuild(ctx, mineID, 1, solidTaskParams{
		Items: []solidBuildItem{{TraverseID: traverseID, SolidID: solidID}},
	}, nil)
	if err != nil {
		t.Fatalf("批量任务不应整批失败：%v", err)
	}
	if len(res.SolidIDs) != 0 {
		t.Errorf("剖面不足的巷道不应产出实体，实得 %v", res.SolidIDs)
	}
	if len(res.Warnings) == 0 {
		t.Error("跳过必须留下告警，否则用户不知道少了一条")
	}
	var status string
	db.Raw(`SELECT status FROM sur_solid WHERE id = ?`, solidID).Scan(&status)
	if status != "invalid" {
		t.Errorf("失败实体 status = %q，期望 invalid（不能永远挂在 building）", status)
	}
}

// TestIntegrationMergeCrossing 两条相交巷道 → 布尔并集 → 虚增量留痕。
//
// 构造：主干沿 +E（x: 0→100），支巷沿 +N（y: 0→100）在原点附近相交。
// 两者断面相同，理论交叠体积 = 断面面积 × 断面厚度（一条巷道的"宽度"）。
func TestIntegrationMergeCrossing(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	// 主干沿 +E、支巷沿 +N。两条导线都从 -20 起量，桩号 10/20/30 就落在
	// x 或 y 的 -10/0/10 上，实体正好在原点交叉。
	// 若都从 0 起量，主干占 x∈[10,30]、支巷占 y∈[10,30]，两者**永远不会相交**，
	// 这条用例就会永远走无交叠分支而失去意义。
	mainID := createTraverseAt(t, svc, mineID, "K1-MAIN", "主运输巷",
		StationInput{StationNo: "M1", E: -20, N: 0, Z: 1000},
		StationInput{StationNo: "M2", E: 80, N: 0, Z: 1000})
	addRectSections(t, svc, mineID, mainID, 3)

	branchID := createTraverseAt(t, svc, mineID, "K1-BRANCH", "支巷",
		StationInput{StationNo: "B1", E: 0, N: -20, Z: 1000},
		StationInput{StationNo: "B2", E: 0, N: 80, Z: 1000})
	addRectSections(t, svc, mineID, branchID, 3)

	mainSolid := prepareOneSolid(t, svc, mineID, mainID)
	branchSolid := prepareOneSolid(t, svc, mineID, branchID)

	res, err := svc.ExecuteSolidBuild(ctx, mineID, 1, solidTaskParams{
		MergeCrossing: true,
		Items: []solidBuildItem{
			{TraverseID: mainID, SolidID: mainSolid},
			{TraverseID: branchID, SolidID: branchSolid},
		},
	}, nil)
	if err != nil {
		t.Fatalf("构体失败：%v", err)
	}

	// 是否真的合并取决于两条实体在空间上有没有交叠。交叠与否都要能给出
	// 明确的留痕：合并 → 一行新实体；不交叠 → 两条独立实体 + 告警。
	if res.Merged {
		if len(res.SolidIDs) != 1 {
			t.Fatalf("合并后应只有一条实体，实得 %v", res.SolidIDs)
		}
		// 必须写 gorm tag：匿名结构体的 Scan 按列名映射，
		// Before 这种字段名与 volume_before_merge 对不上，不标就静默拿到 nil。
		var row struct {
			Volume    *float64 `gorm:"column:volume"`
			Before    *float64 `gorm:"column:volume_before_merge"`
			MergedIDs string   `gorm:"column:merged_ids"`
			MergeRec  *string  `gorm:"column:merge_rec"`
		}
		db.Raw(`SELECT volume, volume_before_merge, merged_tunnel_ids::text AS merged_ids,
				merge_record::text AS merge_rec
			FROM sur_solid WHERE id = ?`, res.SolidIDs[0]).Scan(&row)
		if row.Volume == nil || row.Before == nil {
			t.Fatal("合并后 volume / volume_before_merge 不能为空")
		}
		if *row.Volume >= *row.Before {
			t.Errorf("合并体积 %.3f 应小于合并前之和 %.3f（否则说明没扣掉交叠）",
				*row.Volume, *row.Before)
		}
		if row.MergedIDs != "{"+itoa64(mainID)+","+itoa64(branchID)+"}" {
			t.Errorf("merged_tunnel_ids = %q，期望两条巷道都在里面", row.MergedIDs)
		}
		if row.MergeRec == nil || *row.MergeRec == "" {
			t.Error("merge_record 必须留痕（布尔类型、交叠体积、操作人）")
		}
		// 原实体软删：列表里只能看到合并后的一条
		var alive int
		db.Raw(`SELECT count(*) FROM sur_solid
			WHERE mine_id = ? AND deleted_at IS NULL AND merged_tunnel_ids = ARRAY[?]::bigint[]`,
			mineID, mainID).Scan(&alive)
		if alive != 0 {
			t.Errorf("原实体应软删，实际还剩 %d 条", alive)
		}
	} else {
		if len(res.SolidIDs) != 2 {
			t.Errorf("未合并时应有两条实体，实得 %v", res.SolidIDs)
		}
		hasNote := false
		for _, w := range res.Warnings {
			if len(w) > 0 {
				hasNote = true
			}
		}
		if !hasNote {
			t.Error("未合并必须给出说明（无交叠 / 超容差），不能静默")
		}
	}
}

// TestIntegrationListSolids 列表与筛选。
func TestIntegrationListSolids(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	traverseID := seedTraverse(t, svc, mineID, "K1-LIST", "5# 沿脉")
	addRectSections(t, svc, mineID, traverseID, 3)
	solidID := prepareOneSolid(t, svc, mineID, traverseID)
	if _, err := svc.ExecuteSolidBuild(ctx, mineID, 1, solidTaskParams{
		Items: []solidBuildItem{{TraverseID: traverseID, SolidID: solidID}},
	}, nil); err != nil {
		t.Fatalf("构体失败：%v", err)
	}

	items, total, err := svc.ListSolids(ctx, mineID, "", 20, 0)
	if err != nil {
		t.Fatalf("列表失败：%v", err)
	}
	if total != 1 || len(items) != 1 {
		t.Fatalf("total=%d len=%d，期望都是 1", total, len(items))
	}
	if items[0].TraverseCode != "K1-LIST" || items[0].TunnelName != "5# 沿脉" {
		t.Errorf("列表缺巷道信息：code=%q name=%q", items[0].TraverseCode, items[0].TunnelName)
	}
	if items[0].Volume == nil || *items[0].Volume <= 0 {
		t.Error("列表必须带体积")
	}

	// 状态筛选
	ready, n, err := svc.ListSolids(ctx, mineID, "ready", 20, 0)
	if err != nil || n != 1 || len(ready) != 1 {
		t.Errorf("按 ready 筛：total=%d len=%d err=%v", n, len(ready), err)
	}
	building, n, _ := svc.ListSolids(ctx, mineID, "building", 20, 0)
	if n != 0 || len(building) != 0 {
		t.Errorf("building 应为空，实得 %d", n)
	}

	// 非法状态直接报错，不静默回落
	if _, _, err := svc.ListSolids(ctx, mineID, "whatever", 20, 0); err == nil {
		t.Error("非法 status 应报错")
	}
	// limit 越界报错（不学 geo 那边静默改 20）
	if _, _, err := svc.ListSolids(ctx, mineID, "", maxSectionPageSize+1, 0); err == nil {
		t.Error("limit 越界应报错")
	}
}

// createTraverseAt 用给定测站造一条导线。
func createTraverseAt(t *testing.T, svc *Service, mineID int64, code, name string, sts ...StationInput) int64 {
	t.Helper()
	d, err := svc.CreateTraverse(context.Background(), mineID, 1, CreateTraverseRequest{
		Code: code, TunnelName: name, TraverseType: "main", Stations: sts,
	})
	if err != nil {
		t.Fatalf("建导线 %s 失败：%v", code, err)
	}
	return d.Traverse.ID
}

// TestIntegrationRebuildSupersedesPrevious 同一条导线重新生成时，旧的"当前实体"
// 必须全部让位——包括它参与过的合并实体。
//
// 这条用例锁的是 2026-11-25 冒烟里发现的一个真 bug：PrepareSolid 只按 code 软删，
// 而同一条导线先后以"单条""多条""合并"三种方式生成会得到三个不同的 code，
// 一个都清不掉。表现是列表里同一条巷道挂着三份当前实体、每份体积都正常，
// 算量加起来就是三倍——账面看不出任何异常，这正是 BR-30 要防的那类错。
func TestIntegrationRebuildSupersedesPrevious(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	traverseID := seedTraverse(t, svc, mineID, "K1-SUP", "6# 沿脉")

	// ① 建行时就必须记下归属：靠 UpdateSolidResult 才写的话，任务失败或
	//    进程被回收时会留下一行"谁也不知道属于哪条巷道"的孤儿，去重找不到它。
	id1, err := svc.repo.PrepareSolid(ctx, nil, &TunnelSolid{
		MineID: mineID, Code: "S-" + itoa64(traverseID), Status: "building",
		CreatedBy: 1, MergedTunnelIDs: []int64{traverseID},
	})
	if err != nil {
		t.Fatalf("预建失败：%v", err)
	}

	// ② 换一个 code（模拟"多批次"命名），SupersedeByTraverse 仍应把旧的清掉。
	if err := svc.repo.SupersedeByTraverse(ctx, nil, mineID, []int64{traverseID}); err != nil {
		t.Fatalf("让位失败：%v", err)
	}
	id2, err := svc.repo.PrepareSolid(ctx, nil, &TunnelSolid{
		MineID: mineID, Code: "B-" + itoa64(traverseID), Status: "building",
		CreatedBy: 1, MergedTunnelIDs: []int64{traverseID},
	})
	if err != nil {
		t.Fatalf("预建失败：%v", err)
	}

	var live int64
	db.Raw(`SELECT count(*) FROM sur_solid
		WHERE mine_id = ? AND deleted_at IS NULL AND ? = ANY(merged_tunnel_ids)`,
		mineID, traverseID).Scan(&live)
	if live != 1 {
		t.Errorf("当前实体应只剩 1 条，实得 %d 条（旧行没让位就会重复计量）", live)
	}

	var kept int64
	db.Raw(`SELECT id FROM sur_solid WHERE mine_id = ? AND deleted_at IS NULL`, mineID).Scan(&kept)
	if kept != id2 {
		t.Errorf("留下的应是新行 %d，实得 %d（旧行 %d 应已软删）", id2, kept, id1)
	}

	// ③ 合并实体也要让位：它是"当前实体"的一种，重建其成员之一后它就不再成立。
	mergedID, err := svc.repo.PrepareSolid(ctx, nil, &TunnelSolid{
		MineID: mineID, Code: "S-1+2", Status: "building", CreatedBy: 1,
		MergedTunnelIDs: []int64{traverseID, traverseID + 1},
	})
	if err != nil {
		t.Fatalf("预建合并实体失败：%v", err)
	}
	if err := svc.repo.SupersedeByTraverse(ctx, nil, mineID, []int64{traverseID}); err != nil {
		t.Fatalf("让位失败：%v", err)
	}
	var alive int64
	db.Raw(`SELECT count(*) FROM sur_solid WHERE mine_id = ? AND id = ? AND deleted_at IS NULL`,
		mineID, mergedID).Scan(&alive)
	if alive != 0 {
		t.Error("含该导线的合并实体应被软删：它已经不能代表当前巷道形状了")
	}
}

// TestIntegrationSupersedePurgesQuantities 实体让位必须连带作废旧台账行。
//
// 只软删实体解决不了重复计量：sur_quantity 的唯一索引是
// (mine_id, tunnel_id, period, support_type)，而 tunnel_id 在 M5 恒为 NULL
// （sur_tunnel 表还不存在）——PG 的唯一索引不约束 NULL，同一巷道同一期次能
// 插出无数行。旧行指向已软删实体，任何 sum(volume) 的地方都会把同一段巷道按
// "旧实体 + 新实体"算两遍，而每一行的字段都合法，账面看不出异常。
func TestIntegrationSupersedePurgesQuantities(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	traverseID := seedTraverse(t, svc, mineID, "K1-QTY", "7# 沿脉")
	otherTrav := seedTraverse(t, svc, mineID, "K1-QTY2", "8# 沿脉")

	mk := func(code string, trav int64) int64 {
		id, err := svc.repo.PrepareSolid(ctx, nil, &TunnelSolid{
			MineID: mineID, Code: code, Status: "building", CreatedBy: 1,
			MergedTunnelIDs: []int64{trav},
		})
		if err != nil {
			t.Fatalf("预建 %s 失败：%v", code, err)
		}
		return id
	}
	oldID := mk("Q-OLD", traverseID)
	keepID := mk("Q-KEEP", otherTrav)

	addQty := func(solidID int64, period string, vol float64) {
		t.Helper()
		if err := db.Exec(`INSERT INTO sur_quantity
			(mine_id, period, volume, solid_id, method, created_by)
			VALUES (?, ?, ?, ?, 'solid_volume', 1)`,
			mineID, period, vol, solidID).Error; err != nil {
			t.Fatalf("造台账行失败：%v", err)
		}
	}
	// 同一实体两个期次：几何被新结果替代后，它在任何期次的量都不再成立，
	// 留着只会在报表里被重新加一遍。
	addQty(oldID, "2026-11", 499.452)
	addQty(oldID, "2026-09", 300)
	addQty(keepID, "2026-11", 120)

	if err := svc.repo.SupersedeByTraverse(ctx, nil, mineID, []int64{traverseID}); err != nil {
		t.Fatalf("让位失败：%v", err)
	}

	var gone, kept int64
	db.Raw(`SELECT count(*) FROM sur_quantity WHERE mine_id = ? AND solid_id = ?`,
		mineID, oldID).Scan(&gone)
	db.Raw(`SELECT count(*) FROM sur_quantity WHERE mine_id = ? AND solid_id = ?`,
		mineID, keepID).Scan(&kept)
	if gone != 0 {
		t.Errorf("被替代实体 %d 的台账行应全部作废，实得 %d 行", oldID, gone)
	}
	if kept != 1 {
		t.Errorf("未涉及的实体 %d 的台账行必须保留 1 行，实得 %d 行", keepID, kept)
	}

	// 读取侧兜底：指向已软删实体的孤儿行（手工 SQL、旧版本遗留）不许进报表。
	if err := db.Exec(`UPDATE sur_solid SET deleted_at = now() WHERE id = ?`, keepID).Error; err != nil {
		t.Fatalf("手工软删失败：%v", err)
	}
	list, total, err := svc.ListQuantities(ctx, mineID, "2026-11", 20, 0)
	if err != nil {
		t.Fatalf("台账列表查询失败：%v", err)
	}
	if total != 0 || len(list) != 0 {
		t.Errorf("指向已软删实体的台账行不应出现在列表里，实得 total=%d len=%d", total, len(list))
	}
}
