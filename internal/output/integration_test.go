package output

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/kernel/scope"
	"github.com/daoyuntech/webmine/internal/platform"
	"github.com/daoyuntech/webmine/internal/platform/file"
	"github.com/daoyuntech/webmine/internal/platform/task"
)

// ===== 测试基础设施（与 surface/survey 的集成测试同构）=====

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("WEBMINE_TEST_DSN"))
	if dsn == "" {
		t.Skip("未设置 WEBMINE_TEST_DSN，跳过 M6 集成测试")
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

// setupMine 造一个干净的矿（含租户）。
//
// 清理清单必须与"本模块会写的表"一一对应：drw_drawing 有 frame_id 外键（RESTRICT），
// 顺序错了删不掉；geo_check_issue 没有外键到 sys_mine（靠 batch 级联），
// 漏了就给 test 库留孤儿行——srf_balance 就是这么长起来的。
func setupMine(t *testing.T, db *gorm.DB) (mineID, userID int64) {
	t.Helper()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	var tenantID int64
	if err := db.Raw(`INSERT INTO sys_tenant (code, name) VALUES (?, ?) RETURNING id`,
		"T-"+suffix, "测试租户"+suffix).Scan(&tenantID).Error; err != nil {
		t.Fatalf("造租户失败：%v", err)
	}
	if err := db.Raw(`
		INSERT INTO sys_mine (tenant_id, code, name, mineral_type, mining_mode, origin_x, origin_y, origin_z)
		VALUES (?, ?, ?, 'iron', 'underground', 0, 0, 0) RETURNING id`,
		tenantID, "M-"+suffix, "测试矿"+suffix).Scan(&mineID).Error; err != nil {
		t.Fatalf("造矿山失败：%v", err)
	}
	// 任务表的 user_id 是外键到 sys_user：不造用户，Submit 会撞 23503
	// （错误信息只说"违反外键约束 sys_task_user_id_fkey"，看不出是用户不存在）。
	if err := db.Raw(`
		INSERT INTO sys_user (tenant_id, username, display_name, password_hash, must_change_password)
		VALUES (?, ?, '测试员', 'x', false) RETURNING id`,
		tenantID, "u-"+suffix).Scan(&userID).Error; err != nil {
		t.Fatalf("造用户失败：%v", err)
	}
	t.Cleanup(func() {
		// rpt_export.template_id 是 RESTRICT 外键：先删记录再删模板。
		db.Exec(`DELETE FROM rpt_export WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM rpt_template WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM drw_drawing WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM drw_frame WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM sur_quantity WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM sys_file WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM geo_check_issue WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM geo_check_batch WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM geo_dataset WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM sur_grade_line WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM sur_tunnel_section WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM sur_station WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM sur_traverse WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM prj_crs WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM prj_level WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM prj_layer WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM prj_code_rule WHERE mine_id = ?`, mineID)
		// 顺序：任务 → 用户 → 矿 → 租户（都是 RESTRICT 外键，反过来删不掉）
		db.Exec(`DELETE FROM sys_task WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM sys_user WHERE id = ?`, userID)
		db.Exec(`DELETE FROM sys_mine WHERE id = ?`, mineID)
		db.Exec(`DELETE FROM sys_tenant WHERE id = ?`, tenantID)
	})
	return mineID, userID
}

func newFileService(t *testing.T, db *gorm.DB) *file.Service {
	t.Helper()
	dir := t.TempDir()
	store, err := file.NewLocalStore(dir)
	if err != nil {
		t.Fatalf("初始化本地存储失败：%v", err)
	}
	svc, err := file.NewService(file.NewRepo(db), store, file.Config{
		PartSize: 8 << 20, PartTTL: time.Hour, SignTTL: time.Minute,
		MaxBody: 64 << 20, SignKey: []byte("test-secret-0123456789abcdef"), LocalRoot: dir,
	})
	if err != nil {
		t.Fatalf("初始化文件服务失败：%v", err)
	}
	return svc
}

func newOutputService(t *testing.T, db *gorm.DB) (*Service, *file.Service) {
	t.Helper()
	fs := newFileService(t, db)
	ts := task.NewService(task.NewRepo(db))
	return NewService(NewRepo(db)).WithFiles(fs).WithTask(ts), fs
}

// seedMineBasics 造好"出图能通过"的最小前提：坐标系 + 一条导线 + 一个中段。
func seedMineBasics(t *testing.T, db *gorm.DB, mineID int64) (traverseID, levelID int64) {
	t.Helper()
	var crsID int64
	if err := db.Raw(`
		INSERT INTO prj_crs (mine_id, code, name, epsg, proj_string, is_current)
		VALUES (?, 'C1', 'CGCS2000 3度带 中央子午线102°E', 4543, '+proj=tmerc', true)
		RETURNING id`, mineID).Scan(&crsID).Error; err != nil {
		t.Fatalf("造坐标系失败：%v", err)
	}
	if err := db.Exec(`UPDATE sys_mine SET current_crs_id = ? WHERE id = ?`, crsID, mineID).Error; err != nil {
		t.Fatalf("设置当前坐标系失败：%v", err)
	}
	if err := db.Raw(`
		INSERT INTO prj_level (mine_id, code, name, elevation) VALUES (?, '00', '0 中段', 0)
		RETURNING id`, mineID).Scan(&levelID).Error; err != nil {
		t.Fatalf("造中段失败：%v", err)
	}
	// 一条沿 +E 的导线，50 m。geom 显式 ST_GeomFromText 转换（见 survey/model.go 的口径）。
	if err := db.Raw(`
		INSERT INTO sur_traverse (mine_id, code, tunnel_name, level_id, traverse_type, geom)
		VALUES (?, 'T1', '主运输巷', ?, 'main',
		        ST_GeomFromText('LINESTRING Z(500000 3200000 100, 500050 3200000 100)', 0))
		RETURNING id`, mineID, levelID).Scan(&traverseID).Error; err != nil {
		t.Fatalf("造导线失败：%v", err)
	}
	return traverseID, levelID
}

func prepareCtx(mineID, userID int64) context.Context {
	ctx := scope.WithMine(context.Background(), mineID)
	return scope.WithUser(ctx, userID)
}

func basePrepare(t *testing.T, svc *Service, db *gorm.DB, mineID, levelID int64) PrepareRequest {
	t.Helper()
	// 先让 ListFrames 把默认图框补种进库：直接查库会拿到 0，
	// 报"取默认图框失败"而实际原因是"还没人生成过"。
	if _, err := svc.ListFrames(prepareCtx(mineID, 1), mineID); err != nil {
		t.Fatalf("ListFrames: %v", err)
	}
	var frameID int64
	if err := db.Raw(`SELECT id FROM drw_frame WHERE mine_id = ? ORDER BY is_default DESC LIMIT 1`,
		mineID).Scan(&frameID).Error; err != nil || frameID == 0 {
		t.Fatalf("取默认图框失败：%v id=%d", err, frameID)
	}
	return PrepareRequest{
		FrameID: frameID, LevelID: &levelID, ScaleDenom: 2000,
		Name: "测试中段平面图", Drawer: "张三", Checker: "李四",
		Elements: []ElementInput{
			{Type: elGrid, Options: map[string]any{"spacing": float64(100)}},
			{Type: elTraverse}, {Type: elLegend}, {Type: elTitle},
		},
	}
}

// ===== 用例 =====

// TestIntegrationFramesSeeded 新矿第一次打开就有图框可选。
//
// 这条挡的是"空下拉框"：图框只在迁移里种的话，迁移之后新建的矿永远没有图框，
// 用户会以为功能没做完（与 M4 补点集接口同一类问题）。
func TestIntegrationFramesSeeded(t *testing.T) {
	db := openTestDB(t)
	mineID, uid := setupMine(t, db)
	svc, _ := newOutputService(t, db)
	ctx := prepareCtx(mineID, uid)

	frames, err := svc.ListFrames(ctx, mineID)
	if err != nil {
		t.Fatalf("ListFrames: %v", err)
	}
	if len(frames) < 3 {
		t.Fatalf("默认图框应有 3 个（A1/A0/A3），实得 %d", len(frames))
	}
	def := frames[0]
	if !def.IsDefault {
		t.Errorf("第一个应是默认图框，实得 %+v", def)
	}
	if def.PaperW != 841 || def.PaperH != 594 {
		t.Errorf("A1 应为 841×594 mm，实得 %.0f×%.0f", def.PaperW, def.PaperH)
	}
	if len(def.TitleBlockFields) != 9 || len(def.MissingFields) != 0 {
		t.Errorf("默认图框应有九项图签且不缺项：have=%v miss=%v",
			def.TitleBlockFields, def.MissingFields)
	}
	// 幂等：再调一次不得插出第二批
	again, err := svc.ListFrames(ctx, mineID)
	if err != nil || len(again) != len(frames) {
		t.Fatalf("重复调用应幂等：%v %d→%d", err, len(frames), len(again))
	}
}

// TestIntegrationPrepareDraft prepare 落 draft 并回九项图签。
func TestIntegrationPrepareDraft(t *testing.T) {
	db := openTestDB(t)
	mineID, uid := setupMine(t, db)
	_, levelID := seedMineBasics(t, db, mineID)
	svc, _ := newOutputService(t, db)
	ctx := prepareCtx(mineID, uid)

	in := basePrepare(t, svc, db, mineID, levelID)
	// 先建默认图框（ListFrames 才会补种）
	if _, err := svc.ListFrames(ctx, mineID); err != nil {
		t.Fatalf("ListFrames: %v", err)
	}
	res, err := svc.Prepare(ctx, mineID, uid, in)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if res.Status != "draft" {
		t.Errorf("状态应为 draft，实得 %s", res.Status)
	}
	if res.EntityStats[elTraverse] != 1 || res.EntityStats["total"] != 1 {
		t.Errorf("要素统计不对：%v", res.EntityStats)
	}
	// 图号：默认规则 "{level}-{seq}"，中段代号 00 → 00-001
	if res.Code != "00-001" {
		t.Errorf("图号应为 00-001（中段代号-流水号），实得 %q", res.Code)
	}
	if len(res.TitleBlock) != 9 {
		t.Fatalf("图签应九项，实得 %d", len(res.TitleBlock))
	}
	for _, f := range res.TitleBlock {
		if f.Missing {
			t.Errorf("图签项 %s 不该缺", f.Key)
		}
		if f.Key == "level" && f.Value != "0 中段" {
			t.Errorf("中段应取 prj_level.name，实得 %q", f.Value)
		}
		if f.Key == "crs" && !strings.Contains(f.Value, "CGCS2000") {
			t.Errorf("坐标系应取当前坐标系，实得 %q", f.Value)
		}
	}
	// 窗口：A1 @1:2000 = 1582×1088
	if got := res.Window.Width(); got < 1582-1 || got > 1582+1 {
		t.Errorf("窗口宽应约 1582 m，实得 %.2f", got)
	}
	// 落库复核：库里必须真的有一条 draft
	var status, code string
	var stats []byte
	if err := db.Raw(`SELECT status, code, entity_stats FROM drw_drawing WHERE id = ?`,
		res.DrawingID).Row().Scan(&status, &code, &stats); err != nil {
		t.Fatalf("查图纸记录失败：%v", err)
	}
	if status != "draft" || code != res.Code {
		t.Errorf("落库不一致：status=%s code=%s", status, code)
	}
	if !bytes.Contains(stats, []byte(`"total"`)) {
		t.Errorf("entity_stats 没落 total：%s", stats)
	}
}

// TestIntegrationPrepareBlockedByBR17 BR-17：有未处理的 error 级体检问题 → 80003。
func TestIntegrationPrepareBlockedByBR17(t *testing.T) {
	db := openTestDB(t)
	mineID, uid := setupMine(t, db)
	_, levelID := seedMineBasics(t, db, mineID)
	svc, _ := newOutputService(t, db)
	ctx := prepareCtx(mineID, uid)
	if _, err := svc.ListFrames(ctx, mineID); err != nil {
		t.Fatalf("ListFrames: %v", err)
	}
	// 体检问题挂在批次上，批次又必须挂数据集（dataset_id NOT NULL + 外键），
	// 所以造数据要三层：dataset → batch → issue。
	var dsID int64
	if err := db.Raw(`INSERT INTO geo_dataset (mine_id, code, name, dataset_type)
		VALUES (?, 'D1', '体检数据集', 'drillhole') RETURNING id`, mineID).Scan(&dsID).Error; err != nil {
		t.Fatalf("造数据集失败：%v", err)
	}
	var batchID int64
	if err := db.Raw(`
		INSERT INTO geo_check_batch (mine_id, dataset_id, status, error_count)
		VALUES (?, ?, 'succeeded', 1) RETURNING id`, mineID, dsID).Scan(&batchID).Error; err != nil {
		t.Fatalf("造体检批次失败：%v", err)
	}
	if err := db.Exec(`
		INSERT INTO geo_check_issue (mine_id, check_batch_id, issue_type, level, object_type, object_id, detail)
		VALUES (?, ?, 'overlap', 'error', 'geo_sample', '1', '区间重叠')`, mineID, batchID).Error; err != nil {
		t.Fatalf("造体检问题失败：%v", err)
	}

	_, err := svc.Prepare(ctx, mineID, uid, basePrepare(t, svc, db, mineID, levelID))
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeExportNotPass {
		t.Fatalf("期望 80003，实得 %v", err)
	}
	if !strings.Contains(e.Msg, "体检未通过") {
		t.Errorf("提示应说明体检未通过：%s", e.Msg)
	}
	// detail 里要带清单，前端才能直接列出待处理项
	if e.Details == nil {
		t.Error("80003 应带 detail（checks 清单）")
	}

	// 忽略后应放行——忽略是"我确认过这条不是问题"，业务上必须能继续出图。
	if err := db.Exec(`UPDATE geo_check_issue SET is_ignored = true, ignore_reason = '测试忽略',
		ignored_by = 1, ignored_at = now() WHERE mine_id = ?`, mineID).Error; err != nil {
		t.Fatalf("忽略体检问题失败：%v", err)
	}
	if _, err := svc.Prepare(ctx, mineID, uid, basePrepare(t, svc, db, mineID, levelID)); err != nil {
		t.Fatalf("忽略后应能出图：%v", err)
	}
}

// TestIntegrationTitleMissing 图签缺内容 → 80001（不等到落盘）。
func TestIntegrationTitleMissing(t *testing.T) {
	db := openTestDB(t)
	mineID, uid := setupMine(t, db)
	_, levelID := seedMineBasics(t, db, mineID)
	svc, _ := newOutputService(t, db)
	ctx := prepareCtx(mineID, uid)
	if _, err := svc.ListFrames(ctx, mineID); err != nil {
		t.Fatalf("ListFrames: %v", err)
	}
	in := basePrepare(t, svc, db, mineID, levelID)
	in.Checker = ""
	_, err := svc.Prepare(ctx, mineID, uid, in)
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeTplMissingCol {
		t.Fatalf("期望 80001，实得 %v", err)
	}
	if !strings.Contains(e.Msg, "审核") {
		t.Errorf("提示应点名缺「审核」：%s", e.Msg)
	}
}

// TestIntegrationTooTight 图幅装不下 → 80004。
func TestIntegrationTooTight(t *testing.T) {
	db := openTestDB(t)
	mineID, uid := setupMine(t, db)
	tvID, levelID := seedMineBasics(t, db, mineID)
	svc, _ := newOutputService(t, db)
	ctx := prepareCtx(mineID, uid)
	if _, err := svc.ListFrames(ctx, mineID); err != nil {
		t.Fatalf("ListFrames: %v", err)
	}
	// 把导线拉长到 3000 m
	if err := db.Exec(`UPDATE sur_traverse SET geom =
		ST_GeomFromText('LINESTRING Z(500000 3200000 100, 503000 3203000 100)', 0) WHERE id = ?`,
		tvID).Error; err != nil {
		t.Fatalf("改导线失败：%v", err)
	}
	_, err := svc.Prepare(ctx, mineID, uid, basePrepare(t, svc, db, mineID, levelID))
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeFrameUnsupported {
		t.Fatalf("期望 80004，实得 %v", err)
	}
	if !strings.Contains(e.Msg, "建议改用") {
		t.Errorf("应给出建议比例：%s", e.Msg)
	}
}

// TestIntegrationExport 导出全链路：任务执行 → DXF 落 sys_file → 状态 ready → 可重出。
func TestIntegrationExport(t *testing.T) {
	db := openTestDB(t)
	mineID, uid := setupMine(t, db)
	_, levelID := seedMineBasics(t, db, mineID)
	svc, fs := newOutputService(t, db)
	ctx := prepareCtx(mineID, uid)
	if _, err := svc.ListFrames(ctx, mineID); err != nil {
		t.Fatalf("ListFrames: %v", err)
	}
	res, err := svc.Prepare(ctx, mineID, uid, basePrepare(t, svc, db, mineID, levelID))
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}

	var stages []string
	if err := svc.ExecuteExport(ctx, mineID, uid, res.DrawingID, false,
		func(p int, s string) { stages = append(stages, s) }); err != nil {
		t.Fatalf("ExecuteExport: %v", err)
	}
	// 阶段文案对齐设计 7.3.33：体检 → 坐标网 → 主图 → 图例 → 图签 → 写 DXF
	for _, want := range []string{"体检", "坐标网", "主图", "图例", "图签", "写 DXF", "完成"} {
		found := false
		for _, s := range stages {
			if s == want {
				found = true
			}
		}
		if !found {
			t.Errorf("缺少阶段 %q（实得 %v）", want, stages)
		}
	}

	var status string
	var fileID *int64
	var dur *int
	if err := db.Raw(`SELECT status, file_id, duration_ms FROM drw_drawing WHERE id = ?`,
		res.DrawingID).Row().Scan(&status, &fileID, &dur); err != nil {
		t.Fatalf("查图纸失败：%v", err)
	}
	if status != "ready" {
		t.Fatalf("状态应为 ready，实得 %s", status)
	}
	if fileID == nil || *fileID == 0 {
		t.Fatal("file_id 没落库")
	}
	if dur == nil || *dur <= 0 {
		t.Error("耗时没记：30 s 指标没有监控数据")
	}

	// 读回产物：必须是 DXF，且图签中文是 GBK
	f, err := fs.Get(ctx, mineID, *fileID)
	if err != nil {
		t.Fatalf("取文件失败：%v", err)
	}
	rc, err := fs.Open(ctx, f)
	if err != nil {
		t.Fatalf("打开文件失败：%v", err)
	}
	defer rc.Close()
	buf := new(bytes.Buffer)
	if _, err := buf.ReadFrom(rc); err != nil {
		t.Fatalf("读文件失败：%v", err)
	}
	raw := buf.Bytes()
	if !bytes.Contains(raw, []byte("AC1009")) {
		t.Error("产物不是 R12 DXF")
	}
	if !bytes.Contains(raw, []byte("ANSI_936")) {
		t.Error("DXF 缺 ANSI_936 代码页")
	}
	// 图签里的矿名必须是 GBK 字节：只写 $DWGCODEPAGE 不转码，CAD 里显示乱码；
	// 声明 ANSI_936 却塞 UTF-8，连打开都报错。
	//
	// 这里不硬编码"红旗"之类的字节：矿名带纳秒后缀，写死就永远对不上
	//（而且错了还看不出错在哪，只看到一串十六进制）。直接从库里取名字再编码。
	var mineName string
	if err := db.Raw(`SELECT name FROM sys_mine WHERE id = ?`, mineID).Row().Scan(&mineName); err != nil {
		t.Fatalf("查矿名失败：%v", err)
	}
	gbkName, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(mineName))
	if err != nil {
		t.Fatalf("矿名转 GBK 失败：%v", err)
	}
	if !bytes.Contains(raw, gbkName) {
		t.Errorf("图签矿名没按 GBK 写入（期望字节 % X）", gbkName)
	}
	if !bytes.Contains(raw, []byte("SUR-TRAVERSE")) {
		t.Error("导线图层没写进 DXF")
	}

	// 已 ready 再导出：不勾覆盖 → 409
	if _, err := svc.Export(ctx, mineID, uid, res.DrawingID, false); err == nil {
		t.Fatal("已 ready 且未勾覆盖时应当拒绝")
	} else {
		var e *errs.Error
		if !errors.As(err, &e) || e.Code != errs.CodeStateConflict {
			t.Errorf("期望 10005/409，实得 %v", err)
		}
	}
	// 勾了覆盖 → 能再出一次，产物与上一份逐字节相同（可复现）。
	//
	// 注意 file_id 会被复用：SaveGenerated 按 sha256 去重并累加 ref_count，
	// 而两次出图内容本来就该一致，所以"同一行 + ref_count 2"才是正确结果。
	// 断言"必须换新 file_id"会把一个特性（去重）当成 bug。
	if err := svc.ExecuteExport(ctx, mineID, uid, res.DrawingID, true, nil); err != nil {
		t.Fatalf("覆盖导出失败：%v", err)
	}
	var newFile int64
	var refCount int
	if err := db.Raw(`SELECT d.file_id, f.ref_count FROM drw_drawing d
		JOIN sys_file f ON f.id = d.file_id WHERE d.id = ?`, res.DrawingID).Row().Scan(&newFile, &refCount); err != nil {
		t.Fatalf("查新文件失败：%v", err)
	}
	if newFile != *fileID {
		t.Logf("覆盖导出换了 file_id（%d → %d）：内容若一致说明 dedupe 没生效，仅提示", *fileID, newFile)
	}
	if refCount < 2 {
		t.Errorf("覆盖导出应累加引用计数（ref_count=%d）：去重后同一对象被两份图纸引用", refCount)
	}
	f2, err := fs.Get(ctx, mineID, newFile)
	if err != nil {
		t.Fatalf("取新文件失败：%v", err)
	}
	rc2, err := fs.Open(ctx, f2)
	if err != nil {
		t.Fatalf("打开新文件失败：%v", err)
	}
	defer rc2.Close()
	buf2 := new(bytes.Buffer)
	_, _ = buf2.ReadFrom(rc2)
	if !bytes.Equal(raw, buf2.Bytes()) {
		t.Error("两次出图的 DXF 不一致——可复现性被破坏")
	}
}

// TestIntegrationPreviewMatchesStats 预览与落库统计一致。
func TestIntegrationPreviewMatchesStats(t *testing.T) {
	db := openTestDB(t)
	mineID, uid := setupMine(t, db)
	_, levelID := seedMineBasics(t, db, mineID)
	svc, _ := newOutputService(t, db)
	ctx := prepareCtx(mineID, uid)
	if _, err := svc.ListFrames(ctx, mineID); err != nil {
		t.Fatalf("ListFrames: %v", err)
	}
	res, err := svc.Prepare(ctx, mineID, uid, basePrepare(t, svc, db, mineID, levelID))
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	pv, err := svc.Preview(ctx, mineID, res.DrawingID)
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if len(pv.Layers) == 0 {
		t.Fatal("预览没有图层")
	}
	if pv.Stats["traverse"] != res.EntityStats["traverse"] {
		t.Errorf("预览统计 %d ≠ 准备统计 %d", pv.Stats["traverse"], res.EntityStats["traverse"])
	}
	// 图签来自落库快照：与 prepare 时一致
	if len(pv.TitleBlock) != len(res.TitleBlock) {
		t.Errorf("图签项数不一致：%d vs %d", len(pv.TitleBlock), len(res.TitleBlock))
	}
	// 所有图元必须落在纸内
	for _, l := range pv.Layers {
		for _, e := range l.Entities {
			for _, p := range e.Pts {
				if p[0] < pv.Margin-1e-6 || p[0] > pv.PaperW-pv.Margin+1e-6 ||
					p[1] < pv.Margin-1e-6 || p[1] > pv.PaperH-pv.Margin+1e-6 {
					t.Fatalf("图元跑出图框：%s (%.1f,%.1f)", l.Code, p[0], p[1])
				}
			}
		}
	}
	// 数据变化后预览要给出提示（而不是悄悄按新数据画）
	if err := db.Exec(`UPDATE sur_traverse SET geom =
		ST_GeomFromText('LINESTRING Z(500000 3200000 100, 500050 3200000 100)', 0) WHERE mine_id = ?`,
		mineID).Error; err != nil {
		t.Fatalf("改导线失败：%v", err)
	}
	// 新导线必须落在同一个中段上：出图按 level_id 过滤，
	// 不给 level_id 的导线在"这个中段的平面图"里本来就不该出现。
	if err := db.Exec(`
		INSERT INTO sur_traverse (mine_id, code, tunnel_name, level_id, traverse_type, geom)
		VALUES (?, 'T2', '二号', ?, 'main', ST_GeomFromText('LINESTRING Z(500000 3200100 100, 500050 3200100 100)', 0))`,
		mineID, levelID).Error; err != nil {
		t.Fatalf("加导线失败：%v", err)
	}
	pv2, err := svc.Preview(ctx, mineID, res.DrawingID)
	if err != nil {
		t.Fatalf("Preview(2): %v", err)
	}
	if pv2.Stats["traverse"] != 2 {
		t.Errorf("新增导线后预览统计应更新为 2，实得 %d", pv2.Stats["traverse"])
	}
	found := false
	for _, w := range pv2.Warnings {
		if strings.Contains(w, "要素数量已变化") {
			found = true
		}
	}
	if !found {
		t.Errorf("数量变化没有提示：%v", pv2.Warnings)
	}
}

// TestIntegrationCodeRule 图号走 prj_code_rule（模板 {level}-{seq}），连续出图取递增号。
func TestIntegrationCodeRule(t *testing.T) {
	db := openTestDB(t)
	mineID, uid := setupMine(t, db)
	_, levelID := seedMineBasics(t, db, mineID)
	svc, _ := newOutputService(t, db)
	ctx := prepareCtx(mineID, uid)
	if _, err := svc.ListFrames(ctx, mineID); err != nil {
		t.Fatalf("ListFrames: %v", err)
	}
	if err := db.Exec(`INSERT INTO prj_code_rule (mine_id, rule_type, template, seq_width, reset_scope)
		VALUES (?, 'drawing_no', '{level}-{seq}', 3, 'level')`, mineID).Error; err != nil {
		t.Fatalf("造编号规则失败：%v", err)
	}
	r1, err := svc.Prepare(ctx, mineID, uid, basePrepare(t, svc, db, mineID, levelID))
	if err != nil {
		t.Fatalf("Prepare(1): %v", err)
	}
	r2, err := svc.Prepare(ctx, mineID, uid, basePrepare(t, svc, db, mineID, levelID))
	if err != nil {
		t.Fatalf("Prepare(2): %v", err)
	}
	if r1.Code != "00-001" || r2.Code != "00-002" {
		t.Errorf("图号应递增为 00-001/00-002，实得 %s/%s", r1.Code, r2.Code)
	}
	// 手工指定图号：撞了要报冲突，不能静默改名
	in := basePrepare(t, svc, db, mineID, levelID)
	in.Code = "00-001"
	if _, err := svc.Prepare(ctx, mineID, uid, in); err == nil {
		t.Error("手工图号重复时应当报错")
	}
}

// TestIntegrationExportSubmit 提交流程：幂等（连点两次同一任务）+ ready 后的覆盖闸门。
//
// 状态抢占在任务里做（ExecuteExport），提交阶段只做只读预检——所以这里
// 不能指望"提交完状态就是 generating"，那是把抢占提前了一步的设计错误。
func TestIntegrationExportSubmit(t *testing.T) {
	db := openTestDB(t)
	mineID, uid := setupMine(t, db)
	_, levelID := seedMineBasics(t, db, mineID)
	svc, _ := newOutputService(t, db)
	ctx := prepareCtx(mineID, uid)
	if _, err := svc.ListFrames(ctx, mineID); err != nil {
		t.Fatalf("ListFrames: %v", err)
	}
	res, err := svc.Prepare(ctx, mineID, uid, basePrepare(t, svc, db, mineID, levelID))
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	t1, err := svc.Export(ctx, mineID, uid, res.DrawingID, false)
	if err != nil {
		t.Fatalf("draft 状态应可导出：%v", err)
	}
	// 连点第二次：幂等键含 version，同一张没变的图应复用同一个任务
	t2, err := svc.Export(ctx, mineID, uid, res.DrawingID, false)
	if err != nil || t1 != t2 {
		t.Errorf("连点导出应复用任务：t1=%d t2=%d err=%v", t1, t2, err)
	}
	// 真出一份，然后 ready + overwrite=false 必须拒
	if err := svc.ExecuteExport(ctx, mineID, uid, res.DrawingID, false, nil); err != nil {
		t.Fatalf("ExecuteExport: %v", err)
	}
	if _, err := svc.Export(ctx, mineID, uid, res.DrawingID, false); err == nil {
		t.Fatal("ready 且未勾覆盖时应当拒绝")
	} else {
		var e *errs.Error
		if !errors.As(err, &e) || e.Code != errs.CodeStateConflict {
			t.Errorf("期望 10005/409，实得 %v", err)
		}
	}
	if _, err := svc.Export(ctx, mineID, uid, res.DrawingID, true); err != nil {
		t.Errorf("勾了覆盖应能再导出：%v", err)
	}
}

// TestIntegrationLoadDrillholeAndBlock 钻孔与矿段真的能从库里捞出来。
//
// 这条用例的价值在"真的跑到那条 SELECT"：loadGeometry 里两类新要素各有一段
// 原生 SQL（geo_hole 走 LEFT JOIN 数据集、res_block 走 ST_Force3D），列名写错
// 或函数用错时，单测（不碰库）全绿、出图直接少一层要素——DXF 依然合法。
// seedHoleAndBlock 造一个钻孔和一个块段（含所属项目/数据集），返回项目 id。
//
// 抽成函数而不是两处内联：LoadDrillholeAndBlock 验"取数"，ExportDrillholeBlockLayers
// 验"落图层"，两边用的必须是同一份数据形态，否则一处改了坐标、另一处还按旧值断言。
func seedHoleAndBlock(t *testing.T, db *gorm.DB, mineID, levelID int64) int64 {
	t.Helper()
	var crsID int64
	if err := db.Raw(`SELECT id FROM prj_crs WHERE mine_id = ? LIMIT 1`, mineID).Scan(&crsID).Error; err != nil {
		t.Fatalf("取坐标系失败：%v", err)
	}
	var vdID, projID int64
	if err := db.Raw(`INSERT INTO prj_vdatum (mine_id, code, name, vdatum_type, is_current)
		VALUES (?, 'VD1', '1985 国家高程', '1985_national', true) RETURNING id`,
		mineID).Scan(&vdID).Error; err != nil {
		t.Fatalf("造高程基准失败：%v", err)
	}
	if err := db.Raw(`INSERT INTO prj_project (mine_id, code, name, project_type, calc_year, crs_id, vdatum_id)
		VALUES (?, 'P1', '投产勘探', 'reserve', 2026, ?, ?) RETURNING id`,
		mineID, crsID, vdID).Scan(&projID).Error; err != nil {
		t.Fatalf("造项目失败：%v", err)
	}
	var dsID int64
	if err := db.Raw(`INSERT INTO geo_dataset (mine_id, project_id, code, name, dataset_type)
		VALUES (?, ?, 'D1', '勘探钻孔', 'drillhole') RETURNING id`,
		mineID, projID).Scan(&dsID).Error; err != nil {
		t.Fatalf("造数据集失败：%v", err)
	}
	// 注意用 Exec 而不是 Raw：Raw 是惰性的（不 Scan 就不发 SQL），
	// 写成 db.Raw(...).Error 会"成功"但一行都没插进去，测试随后看到 0 条。
	if err := db.Exec(`INSERT INTO geo_hole
		(mine_id, dataset_id, hole_no, hole_type, collar, depth_max, azimuth, dip, level_id)
		VALUES (?, ?, 'ZK001', 'vertical', ST_GeomFromText('POINT Z(500010 3200010 100)', 0),
		        300, 0, -90, ?)`, mineID, dsID, levelID).Error; err != nil {
		t.Fatalf("造钻孔失败：%v", err)
	}
	if err := db.Exec(`INSERT INTO res_block (mine_id, project_id, block_no, boundary, level_id)
		VALUES (?, ?, 'B-01',
		        ST_GeomFromText('POLYGON((500000 3200000, 500010 3200000,
		                                  500010 3200010, 500000 3200010,
		                                  500000 3200000))', 0), ?)`,
		mineID, projID, levelID).Error; err != nil {
		t.Fatalf("造块段失败：%v", err)
	}
	// 本模块新写的表要自己清：setupMine 的清单里没有 geo_hole / res_block /
	// prj_project（它们不是 M6 的表），漏掉就是给 test 库留孤儿行。
	t.Cleanup(func() {
		db.Exec(`DELETE FROM geo_hole WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM res_block WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM prj_project WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM prj_vdatum WHERE mine_id = ?`, mineID)
	})
	return projID
}

func TestIntegrationLoadDrillholeAndBlock(t *testing.T) {
	db := openTestDB(t)
	mineID, uid := setupMine(t, db)
	_, levelID := seedMineBasics(t, db, mineID)
	svc, _ := newOutputService(t, db)
	ctx := prepareCtx(mineID, uid)

	projID := seedHoleAndBlock(t, db, mineID, levelID)

	geo, err := svc.loadGeometry(ctx, mineID, PrepareRequest{
		ProjectID: &projID, LevelID: &levelID,
		Elements: []ElementInput{{Type: elDrillhole}, {Type: elBlock}},
	})
	if err != nil {
		t.Fatalf("loadGeometry: %v", err)
	}
	if len(geo[elDrillhole]) != 1 {
		t.Fatalf("应取到 1 个钻孔，实得 %d", len(geo[elDrillhole]))
	}
	d := geo[elDrillhole][0]
	if d.Name != "ZK001" || math.Abs(d.Pts[0][0]-500010) > 1e-6 || math.Abs(d.Pts[0][1]-3200010) > 1e-6 {
		t.Errorf("钻孔孔口应取 collar 的 E/N 与 hole_no，实得 %+v", d)
	}
	if len(geo[elBlock]) != 1 {
		t.Fatalf("应取到 1 个矿段，实得 %d", len(geo[elBlock]))
	}
	b := geo[elBlock][0]
	if b.Name != "B-01" {
		t.Errorf("矿段名应取 block_no，实得 %q", b.Name)
	}
	// 二维 Polygon 经 ST_Force3D 补 z=0：解析器要求三维环，不补会整批跳过。
	if len(b.Pts) < 4 || len(b.Pts[0]) < 3 {
		t.Errorf("矿段边界应是可用的三维环，实得 %d 点 / 首点 %v", len(b.Pts), b.Pts[0])
	}

	// 项目过滤必须真的生效：换一个不存在的项目，两类要素都应为空。
	other := projID + 999
	geo2, err := svc.loadGeometry(ctx, mineID, PrepareRequest{
		ProjectID: &other, LevelID: &levelID,
		Elements: []ElementInput{{Type: elDrillhole}, {Type: elBlock}},
	})
	if err != nil {
		t.Fatalf("loadGeometry(错误项目): %v", err)
	}
	if len(geo2[elDrillhole]) != 0 || len(geo2[elBlock]) != 0 {
		t.Errorf("项目过滤失效：不该取到别的项目的要素，实得 drill=%d block=%d",
			len(geo2[elDrillhole]), len(geo2[elBlock]))
	}
}

// TestIntegrationExportDrillholeBlockLayers 钻孔/矿段必须真的落到 DXF 图层里。
//
// 只测装配器证明不了这件事：assemble_test 喂的是手搓 geoItem，最多说明"给了数据
// 就会画"。真正会坏的是取数那一层——res_block.boundary 是二维 geometry(Polygon,0)，
// 少写 ST_Force3D 就会被 ParsePolygonZWKT 以"坐标点缺少 Z 值"整批跳过，不报错、
// 不告警，图和统计一起安静地少两类要素。所以这条从 Prepare → ExecuteExport →
// 读回 sys_file 的字节，一路断言到 DXF 文本里的图层名与孔号/块号。
func TestIntegrationExportDrillholeBlockLayers(t *testing.T) {
	db := openTestDB(t)
	mineID, uid := setupMine(t, db)
	_, levelID := seedMineBasics(t, db, mineID)
	svc, fs := newOutputService(t, db)
	ctx := prepareCtx(mineID, uid)
	projID := seedHoleAndBlock(t, db, mineID, levelID)

	req := basePrepare(t, svc, db, mineID, levelID)
	req.ProjectID = &projID
	req.Elements = append(req.Elements,
		ElementInput{Type: elDrillhole}, ElementInput{Type: elBlock})
	res, err := svc.Prepare(ctx, mineID, uid, req)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if err := svc.ExecuteExport(ctx, mineID, uid, res.DrawingID, false, nil); err != nil {
		t.Fatalf("ExecuteExport: %v", err)
	}

	var fileID *int64
	var statsRaw string
	if err := db.Raw(`SELECT file_id, entity_stats::text FROM drw_drawing WHERE id = ?`,
		res.DrawingID).Row().Scan(&fileID, &statsRaw); err != nil {
		t.Fatalf("查图纸失败：%v", err)
	}
	if fileID == nil || *fileID == 0 {
		t.Fatalf("file_id 没落库（stats=%s）", statsRaw)
	}
	// stats 是 jsonb：扫成 string 再解，别指望它直接进结构化类型
	//（jsonb 列 Scan 到 json.RawMessage 会报 storing driver.Value type string）。
	var stats map[string]int
	if err := json.Unmarshal([]byte(statsRaw), &stats); err != nil {
		t.Fatalf("解析 stats 失败：%v（原值 %s）", err, statsRaw)
	}
	if stats[elDrillhole] != 1 || stats[elBlock] != 1 {
		t.Fatalf("统计应记 1 孔 1 矿段，实得 drill=%d block=%d（全量 %v）",
			stats[elDrillhole], stats[elBlock], stats)
	}

	f, err := fs.Get(ctx, mineID, *fileID)
	if err != nil {
		t.Fatalf("取文件失败：%v", err)
	}
	rc, err := fs.Open(ctx, f)
	if err != nil {
		t.Fatalf("打开文件失败：%v", err)
	}
	defer rc.Close()
	buf := new(bytes.Buffer)
	if _, err := buf.ReadFrom(rc); err != nil {
		t.Fatalf("读文件失败：%v", err)
	}
	raw := buf.Bytes()

	// 图层名是 ASCII，不受 GBK 代码页影响，可以直接按字节找；实体上的 8 组码也
	// 引用同一串，所以"有实体"和"进了图层表"一起被这条断言覆盖。
	if !bytes.Contains(raw, []byte("GEO-DRILL")) {
		t.Errorf("DXF 里没有 GEO-DRILL 图层：钻孔没落层")
	}
	if !bytes.Contains(raw, []byte("RES-BLOCK")) {
		t.Errorf("DXF 里没有 RES-BLOCK 图层：矿段没落层")
	}
	// 孔号/块号是 TEXT 的内容：图上没有名字，现场对不上是哪一孔、哪一块。
	if !bytes.Contains(raw, []byte("ZK001")) {
		t.Errorf("DXF 里没有孔号 ZK001")
	}
	if !bytes.Contains(raw, []byte("B-01")) {
		t.Errorf("DXF 里没有块号 B-01")
	}
}
