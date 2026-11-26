package survey

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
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
	"github.com/daoyuntech/webmine/internal/platform/file"
)

// ===== 测试基础设施（与 geo/reserve/surface 的集成测试同构）=====

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("WEBMINE_TEST_DSN"))
	if dsn == "" {
		t.Skip("未设置 WEBMINE_TEST_DSN，跳过 M5 集成测试")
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

// setupMine 造一个隔离矿山，并在清理时删掉本模块写入的所有行。
//
// 清理顺序：子表 → 父表 → 矿山。sur_station/sur_offset_record 对 sur_traverse 是
// ON DELETE CASCADE，但 sur_tunnel_section.tunnel_id 是 SET NULL、traverse_id 也是 SET NULL，
// 先删导线会把断面的两个外键都置空，之后按 traverse_id 再也找不到它们——
// 于是每跑一次测试就在库里留一批无主断面。所以断面必须先按 mine_id 删。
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
		VALUES (?, ?, ?, 'iron', 'underground', 0, 0, 0) RETURNING id`,
		tenantID, "M-"+suffix, "测试矿"+suffix).Scan(&mineID).Error; err != nil {
		t.Fatalf("造矿山失败：%v", err)
	}
	t.Cleanup(func() {
		// sur_solid 的 mine_id 没有外键到 sys_mine（DDL 只给了索引），
		// 不显式删就会每跑一次测试留一批孤儿实体行，而且没有任何报错。
		db.Exec(`DELETE FROM sur_solid WHERE mine_id = ?`, mineID)
		// 腰线（M5-6 起会插）：sur_grade_line.tunnel_id 是 CASCADE，删巷道会带走它们，
		// 但 sur_grade_line.mine_id 本身没有外键——先显式删一遍，避免以后有人改了
		// tunnel 的外键行为时静默留孤儿行（srf_balance 就是这么留的）。
		db.Exec(`DELETE FROM sur_grade_line WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM sur_tunnel WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM sur_tunnel_section WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM sur_offset_record WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM sur_station WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM sur_traverse WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM sys_file WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM sys_mine WHERE id = ?`, mineID)
		db.Exec(`DELETE FROM sys_tenant WHERE id = ?`, tenantID)
	})
	return mineID
}

// newSurveyService 造一个注入了文件服务的测量服务（批量导入要读文件）。
func newSurveyService(t *testing.T, db *gorm.DB) (*Service, *file.Service) {
	t.Helper()
	dir := t.TempDir()
	store, err := file.NewLocalStore(dir)
	if err != nil {
		t.Fatalf("初始化本地存储失败：%v", err)
	}
	fs, err := file.NewService(file.NewRepo(db), store, file.Config{
		PartSize: 8 << 20, PartTTL: time.Hour, SignTTL: time.Minute,
		MaxBody: 64 << 20, SignKey: []byte("test-secret-0123456789abcdef"), LocalRoot: dir,
	})
	if err != nil {
		t.Fatalf("初始化文件服务失败：%v", err)
	}
	return NewService(NewRepo(db)).WithFiles(fs), fs
}

// straightStations 一条沿 +E 的 100 m 水平导线（两个测站）。
func straightStations() []StationInput {
	return []StationInput{
		{StationNo: "K1", E: 0, N: 0, Z: 1000},
		{StationNo: "K2", E: 100, N: 0, Z: 1000},
	}
}

// ===== 用例 =====

// TestIntegrationTraverseAndOffset 主链路：建导线 → 录一组支距 → 断面落到桩号处。
//
// 这条链路上最容易错且不报错的是**断面位置**：面积永远是对的，
// 但断面可能整条偏到巷道外 1 m（右向算反）或沉到巷道下方（center_offset 加成 +down）。
// 所以这里不信 Go 里的中间值，直接查 PostGIS 的 3D 包围盒。
func TestIntegrationTraverseAndOffset(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	detail, err := svc.CreateTraverse(ctx, mineID, 1, CreateTraverseRequest{
		Code: "K1-TEST", TunnelName: "1# 沿脉", TraverseType: "main",
		Stations: straightStations(),
	})
	if err != nil {
		t.Fatalf("建导线失败：%v", err)
	}
	if detail.Traverse.ID == 0 {
		t.Fatal("导线 id 为空")
	}
	if detail.Traverse.TotalLength == nil || math.Abs(*detail.Traverse.TotalLength-100) > 1e-6 {
		t.Errorf("总长 = %v，期望 100", detail.Traverse.TotalLength)
	}
	if len(detail.Stations) != 2 {
		t.Fatalf("测站数 = %d，期望 2", len(detail.Stations))
	}
	// 测站顺序必须与录入一致（表里没有顺序列，靠 id 升序还原）。
	if detail.Stations[0].StationNo != "K1" || detail.Stations[1].StationNo != "K2" {
		t.Errorf("测站顺序 = %s,%s，期望 K1,K2", detail.Stations[0].StationNo, detail.Stations[1].StationNo)
	}
	if detail.Traverse.FromPoint != "K1" || detail.Traverse.ToPoint != "K2" {
		t.Errorf("起终点 = %s→%s，期望 K1→K2", detail.Traverse.FromPoint, detail.Traverse.ToPoint)
	}

	// 录一组支距：桩号 10、左右各 1.2、上 1.4、下 1.0 → 面积 2.4×2.4 = 5.76
	res, err := svc.AddOffset(ctx, mineID, 1, detail.Traverse.ID, OffsetRequest{
		StationSeq: 1, StepDist: 10,
		LeftDist: 1.2, RightDist: 1.2, UpHeight: 1.4, DownHeight: 1.0,
		SectionType: "rect",
	})
	if err != nil {
		t.Fatalf("录支距失败：%v", err)
	}
	if res.Section.Area == nil || math.Abs(*res.Section.Area-5.76) > 1e-6 {
		t.Errorf("断面积 = %v，期望 5.76", res.Section.Area)
	}
	if math.Abs(res.Section.CenterOffset+1.0) > 1e-9 {
		t.Errorf("中心偏移 = %v，期望 -1.0", res.Section.CenterOffset)
	}
	if !res.AreaMatched {
		t.Error("矩形包络无解析式，areaMatched 应为 true（不参与互校）")
	}

	// 直查 PostGIS：断面的三维包围盒
	var bounds struct {
		ZMin, ZMax, XMin, XMax, YMin, YMax float64
	}
	err = db.Raw(`SELECT ST_ZMin(Box3D(geom)) AS z_min, ST_ZMax(Box3D(geom)) AS z_max,
		ST_XMin(Box3D(geom)) AS x_min, ST_XMax(Box3D(geom)) AS x_max,
		ST_YMin(Box3D(geom)) AS y_min, ST_YMax(Box3D(geom)) AS y_max
		FROM sur_tunnel_section WHERE id = ?`, res.Section.ID).Scan(&bounds).Error
	if err != nil {
		t.Fatalf("查断面包围盒失败：%v", err)
	}
	// 桩号 10 → E 方向 10（断面垂直于 E，所以 X 的跨度≈0）
	if math.Abs(bounds.XMin-10) > 1e-6 || math.Abs(bounds.XMax-10) > 1e-6 {
		t.Errorf("断面 X 范围 = [%v,%v]，期望都等于桩号 10", bounds.XMin, bounds.XMax)
	}
	// 左右各 1.2 → N 跨度 2.4；前进 +E 时右向为 −N，所以 N ∈ [-1.2, 1.2]
	if math.Abs(bounds.YMin+1.2) > 1e-6 || math.Abs(bounds.YMax-1.2) > 1e-6 {
		t.Errorf("断面 N 范围 = [%v,%v]，期望 [-1.2,1.2]", bounds.YMin, bounds.YMax)
	}
	// 下高 1.0、上高 1.4 → Z ∈ [999, 1001.4]（BR-35：中线 Z=1000 在底板上方 1 m）
	if math.Abs(bounds.ZMin-999) > 1e-6 || math.Abs(bounds.ZMax-1001.4) > 1e-6 {
		t.Errorf("断面 Z 范围 = [%v,%v]，期望 [999,1001.4]", bounds.ZMin, bounds.ZMax)
	}

	// 支距明细能读回来
	offs, err := svc.ListOffsets(ctx, mineID, detail.Traverse.ID)
	if err != nil {
		t.Fatalf("读支距失败：%v", err)
	}
	if len(offs) != 1 || offs[0].StationSeq != 1 {
		t.Fatalf("支距清单 = %+v", offs)
	}
}

// TestIntegrationStepMonotonic 步距非单调 → 70002（EX-52）。
func TestIntegrationStepMonotonic(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	d, err := svc.CreateTraverse(ctx, mineID, 1, CreateTraverseRequest{
		Code: "K1-NM", TunnelName: "2# 沿脉", Stations: straightStations(),
	})
	if err != nil {
		t.Fatalf("建导线失败：%v", err)
	}

	mk := func(seq int, step float64) OffsetRequest {
		return OffsetRequest{
			StationSeq: seq, StepDist: step,
			LeftDist: 1.2, RightDist: 1.2, UpHeight: 1.4, DownHeight: 1.0, SectionType: "rect",
		}
	}
	if _, err := svc.AddOffset(ctx, mineID, 1, d.Traverse.ID, mk(1, 3.4)); err != nil {
		t.Fatalf("第 1 组应成功：%v", err)
	}
	_, err = svc.AddOffset(ctx, mineID, 1, d.Traverse.ID, mk(2, 2.1))
	if c := errCode(err); c != errs.CodeStepNonMono {
		t.Errorf("步距 2.1 < 3.4 应报 70002，实得 %d（%v）", c, err)
	}

	// 站序重复 → 10001，且不该产生第二行（事务里先插支距再插断面，任一失败整体回滚）
	_, err = svc.AddOffset(ctx, mineID, 1, d.Traverse.ID, mk(1, 9))
	if c := errCode(err); c != errs.CodeBadParam {
		t.Errorf("站序重复应报 10001，实得 %d", c)
	}
	var n int64
	db.Raw(`SELECT count(*) FROM sur_tunnel_section WHERE mine_id = ?`, mineID).Scan(&n)
	if n != 1 {
		t.Errorf("失败后断面数 = %d，期望 1（失败的提交不应留下半条数据）", n)
	}
}

// TestIntegrationBatchImport 批量导入：好行入库、坏行跳过并报行号。
func TestIntegrationBatchImport(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, fs := newSurveyService(t, db)
	ctx := context.Background()

	d, err := svc.CreateTraverse(ctx, mineID, 1, CreateTraverseRequest{
		Code: "K1-BATCH", TunnelName: "3# 沿脉", Stations: straightStations(),
	})
	if err != nil {
		t.Fatalf("建导线失败：%v", err)
	}

	csv := "站序,步距,左距,右距,上高,下高\n" +
		"1,5.0,1.2,1.2,1.4,1.0\n" +
		"2,10.0,abc,1.2,1.4,1.0\n" + // 左距非数字 → 跳过
		"3,15.0,1.2,1.2,1.4,1.0\n" +
		"4,12.0,1.2,1.2,1.4,1.0\n" // 步距 12 < 15 → 跳过（70002）
	fv, err := fs.Direct(ctx, mineID, 1, file.InitReq{
		FileName: "offsets.csv", Purpose: file.PurposeGeoImport, ContentType: "text/csv",
	}, bytes.NewReader([]byte(csv)))
	if err != nil {
		t.Fatalf("上传支距表失败：%v", err)
	}

	res, err := svc.ExecuteImport(ctx, mineID, 1, offsetTaskParams{
		TraverseID: d.Traverse.ID, FileID: fv.FileID, SectionType: "rect",
	}, nil)
	if err != nil {
		t.Fatalf("批量导入失败：%v", err)
	}
	if res.TotalRows != 4 {
		t.Errorf("总行数 = %d，期望 4", res.TotalRows)
	}
	if res.Success != 2 {
		t.Errorf("成功 = %d，期望 2（第 1、3 行）", res.Success)
	}
	if res.Failed != 2 {
		t.Errorf("失败 = %d，期望 2（非数字 + 步距倒挂）", res.Failed)
	}
	// 失败项必须带文件行号，否则用户得逐行去数
	for _, e := range res.Errors {
		if e.Line <= 0 {
			t.Errorf("失败项缺行号：%+v", e)
		}
	}

	var sections int64
	db.Raw(`SELECT count(*) FROM sur_tunnel_section WHERE mine_id = ?`, mineID).Scan(&sections)
	if sections != 2 {
		t.Errorf("落库断面数 = %d，期望 2", sections)
	}

	// 重复导入同一文件：站序已存在 → 全部跳过，不会产生第二套断面
	res2, err := svc.ExecuteImport(ctx, mineID, 1, offsetTaskParams{
		TraverseID: d.Traverse.ID, FileID: fv.FileID, SectionType: "rect",
	}, nil)
	if err != nil {
		t.Fatalf("重复导入失败：%v", err)
	}
	if res2.Success != 0 {
		t.Errorf("重复导入成功数 = %d，期望 0（站序唯一）", res2.Success)
	}
	db.Raw(`SELECT count(*) FROM sur_tunnel_section WHERE mine_id = ?`, mineID).Scan(&sections)
	if sections != 2 {
		t.Errorf("重复导入后断面数 = %d，期望仍是 2", sections)
	}
}

// TestIntegrationDeleteTraverse 作废导线：子表一并清理，不留孤儿断面。
func TestIntegrationDeleteTraverse(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc, _ := newSurveyService(t, db)
	ctx := context.Background()

	d, err := svc.CreateTraverse(ctx, mineID, 1, CreateTraverseRequest{
		Code: "K1-DEL", TunnelName: "4# 沿脉", Stations: straightStations(),
	})
	if err != nil {
		t.Fatalf("建导线失败：%v", err)
	}
	if _, err := svc.AddOffset(ctx, mineID, 1, d.Traverse.ID, OffsetRequest{
		StationSeq: 1, StepDist: 5, LeftDist: 1.2, RightDist: 1.2,
		UpHeight: 1.4, DownHeight: 1.0, SectionType: "rect",
	}); err != nil {
		t.Fatalf("录支距失败：%v", err)
	}

	if err := svc.DeleteTraverse(ctx, mineID, d.Traverse.ID); err != nil {
		t.Fatalf("删除导线失败：%v", err)
	}

	counts := map[string]int64{}
	for _, q := range []struct{ name, sql string }{
		{"测站", `SELECT count(*) FROM sur_station WHERE mine_id = ?`},
		{"支距", `SELECT count(*) FROM sur_offset_record WHERE mine_id = ?`},
		{"断面(未删)", `SELECT count(*) FROM sur_tunnel_section WHERE mine_id = ? AND deleted_at IS NULL`},
		{"导线(未删)", `SELECT count(*) FROM sur_traverse WHERE mine_id = ? AND deleted_at IS NULL`},
	} {
		var n int64
		db.Raw(q.sql, mineID).Scan(&n)
		counts[q.name] = n
	}
	for name, n := range counts {
		if n != 0 {
			t.Errorf("作废后%s仍有 %d 行（期望 0）：孤儿数据会占用唯一索引，重建同编号导线时被 23505 挡住", name, n)
		}
	}

	// 再查一次应报"不存在"
	if _, err := svc.GetTraverse(ctx, mineID, d.Traverse.ID); err == nil {
		t.Error("已作废的导线仍能查到")
	}
}

// errCode 取业务错误码（非业务错误返回 -1）。
func errCode(err error) int {
	if err == nil {
		return 0
	}
	var e *errs.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return -1
}
