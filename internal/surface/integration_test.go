package surface

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/kernel/scope"
	"github.com/daoyuntech/webmine/internal/platform"
	"github.com/daoyuntech/webmine/internal/platform/file"
	"github.com/daoyuntech/webmine/internal/platform/task"
	"github.com/daoyuntech/webmine/pkg/geom"
)

// ===== 测试基础设施（与 geo/reserve 的集成测试同构）=====

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("WEBMINE_TEST_DSN"))
	if dsn == "" {
		t.Skip("未设置 WEBMINE_TEST_DSN，跳过 M4 集成测试")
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
		db.Exec(`DELETE FROM srf_mesh_chunk WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM srf_dtm WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM srf_point WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM srf_point_set WHERE mine_id = ?`, mineID)
		// 体积结果/分层的 mine_id 是裸列（没有级联），必须自己清
		db.Exec(`DELETE FROM srf_volume_layer WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM srf_volume_result WHERE mine_id = ?`, mineID)
		// 平衡结果（B-05）：表上没有外键到 sys_mine，不显式删就是孤儿行，
		// 多次跑测试会让 test 库的 srf_balance 无限增长（B-08 补测时发现）。
		db.Exec(`DELETE FROM srf_balance WHERE mine_id = ?`, mineID)
		// sys_file 要放在 srf_mesh_chunk 之后：反过来会先触发 file_id 的 SET NULL，
		// 而 ck_chunk_payload 要求 data/file_id 至少一个非空。
		db.Exec(`DELETE FROM sys_file WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM geo_hole WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM geo_dataset WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM sys_mine WHERE id = ?`, mineID)
		db.Exec(`DELETE FROM sys_tenant WHERE id = ?`, tenantID)
	})
	return mineID
}

// newFileService 造一个落临时目录的文件服务（跑真实的"上传 → 读回"链路）。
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

func uploadCSV(t *testing.T, fs *file.Service, mineID int64, body string) int64 {
	t.Helper()
	fv, err := fs.Direct(context.Background(), mineID, 1, file.InitReq{
		FileName: "points.csv", Purpose: file.PurposeGeoImport, ContentType: "text/csv",
	}, bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("上传测试文件失败：%v", err)
	}
	return fv.FileID
}

const squareCSV = `点号,编码,东坐标,北坐标,高程
P1,,0,0,100
P2,,10,0,101
P3,,10,10,102
P4,,0,10,103
P5,,0.005,0.002,105
P6,,5,5,0
`

// TestIntegrationImportAndBuild 覆盖第一批全链路：
// 上传 CSV → 导入点集（去重 + 异常） → 构网 → 分块 → 载荷解码 → 预览 → 版本递增。
func TestIntegrationImportAndBuild(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	fs := newFileService(t, db)
	svc := NewService(NewRepo(db)).WithFiles(fs)
	ctx := context.Background()

	fileID := uploadCSV(t, fs, mineID, squareCSV)
	imp, err := svc.ImportPointSet(ctx, mineID, 1, ImportRequest{
		Code: "PS-01", Name: "地表散点", SourceType: "csv", FileID: fileID,
		DedupeRule: "highest", DedupeDist: 0.01,
	})
	if err != nil {
		t.Fatalf("导入点集失败：%v", err)
	}
	if imp.PointSet.PointCount != 6 || imp.PointSet.ValidCount != 4 {
		t.Fatalf("点数不对：raw=%d valid=%d（应 6/4）", imp.PointSet.PointCount, imp.PointSet.ValidCount)
	}
	if imp.Dedupe.Merged != 1 || imp.AnomalyCount != 1 {
		t.Fatalf("去重/异常统计不对：merged=%d anomaly=%d", imp.Dedupe.Merged, imp.AnomalyCount)
	}
	// highest 规则把 P1 的高程抬到 105，因此高程下限是 101（P2），不是 100。
	if imp.PointSet.ZMin == nil || *imp.PointSet.ZMin != 101 || imp.PointSet.ZMax == nil || *imp.PointSet.ZMax != 105 {
		t.Fatalf("高程范围不对：%v~%v（应 101~105）", imp.PointSet.ZMin, imp.PointSet.ZMax)
	}

	// 构网：4 个有效点（去重时 highest 把 P1 抬到 105）
	br, err := svc.BuildDtm(ctx, mineID, 1, BuildRequest{
		Code: "DTM-01", Name: "现状地表", PointSetID: imp.PointSet.ID,
	})
	if err != nil {
		t.Fatalf("受理构网失败：%v", err)
	}
	if br.Status != "building" || br.TaskID != 0 {
		t.Fatalf("无任务服务时应只建记录：%+v", br)
	}
	if err := svc.ExecuteBuild(ctx, mineID, br.DtmID, nil); err != nil {
		t.Fatalf("构网执行失败：%v", err)
	}

	d, err := svc.GetDtm(ctx, mineID, br.DtmID)
	if err != nil {
		t.Fatalf("取 DTM 失败：%v", err)
	}
	if d.Status != "ready" || d.FaceCount != 2 || d.ChunkCount != 1 {
		t.Fatalf("构网结果不对：status=%s faces=%d chunks=%d", d.Status, d.FaceCount, d.ChunkCount)
	}
	if math.Abs(d.Area-100) > 1e-6 {
		t.Fatalf("投影面积应为 100，实得 %v", d.Area)
	}
	if d.ZMin == nil || *d.ZMin != 101 || d.ZMax == nil || *d.ZMax != 105 {
		t.Fatalf("DTM 高程范围不对：%v~%v（应 101~105）", d.ZMin, d.ZMax)
	}
	if d.HasHole {
		t.Fatal("完整正方形不应有空洞")
	}

	// 点集详情：异常点数要从 srf_point 聚合出来（验证列表/详情口径一致）
	ps, err := svc.GetPointSet(ctx, mineID, imp.PointSet.ID)
	if err != nil {
		t.Fatalf("取点集失败：%v", err)
	}
	if ps.Anomaly != 1 {
		t.Fatalf("点集异常点数应为 1，实得 %d", ps.Anomaly)
	}

	// 分块载荷：WMTIN1 可解，且块内索引从 0 起
	chunks, err := svc.ListChunks(ctx, mineID, br.DtmID)
	if err != nil || len(chunks) != 1 {
		t.Fatalf("分块清单失败：%v（%d 块）", err, len(chunks))
	}
	if chunks[0].FaceCount != 2 || chunks[0].VertexCount != 4 || chunks[0].ByteSize <= 0 {
		t.Fatalf("分块元数据不对：%+v", chunks[0])
	}
	if len(chunks[0].BBox) != 4 {
		t.Fatalf("分块 bbox 应有 4 个值，实得 %v", chunks[0].BBox)
	}
	_, payload, err := svc.ChunkPayload(ctx, mineID, chunks[0].ID)
	if err != nil {
		t.Fatalf("取载荷失败：%v", err)
	}
	mesh, hdr, err := geom.DecodeTin(payload)
	if err != nil {
		t.Fatalf("WMTIN1 解码失败：%v", err)
	}
	if hdr.VertexCount != 4 || hdr.FaceCount != 2 || len(mesh.Faces) != 2 {
		t.Fatalf("载荷内容不对：v=%d f=%d", hdr.VertexCount, hdr.FaceCount)
	}

	pv, err := svc.PreviewDtm(ctx, mineID, br.DtmID)
	if err != nil {
		t.Fatalf("预览失败：%v", err)
	}
	if len(pv.Vertices) != 4 || len(pv.Faces) != 2 || pv.Truncated {
		t.Fatalf("预览结果不对：v=%d f=%d trunc=%v", len(pv.Vertices), len(pv.Faces), pv.Truncated)
	}

	// 同编码再构网 → 版本递增，且旧版本仍在
	br2, err := svc.BuildDtm(ctx, mineID, 1, BuildRequest{
		Code: "DTM-01", Name: "现状地表", PointSetID: imp.PointSet.ID,
	})
	if err != nil {
		t.Fatalf("第二次受理失败：%v", err)
	}
	if br2.DtmID == br.DtmID {
		t.Fatal("同编码重算应产生新版本记录")
	}
	d2, _ := svc.GetDtm(ctx, mineID, br2.DtmID)
	if d2.VersionNo != 2 {
		t.Fatalf("新版本号应为 2，实得 %d", d2.VersionNo)
	}
	if err := svc.ExecuteBuild(ctx, mineID, br2.DtmID, nil); err != nil {
		t.Fatalf("第二次构网失败：%v", err)
	}
	if cs, _ := svc.ListChunks(ctx, mineID, br2.DtmID); len(cs) != 1 {
		t.Fatalf("重算后分块应只有 1 块（幂等），实得 %d", len(cs))
	}
}

// TestIntegrationBuildInsideBoundary 覆盖"闭合线内构网"：先按边界筛点再三角化。
func TestIntegrationBuildInsideBoundary(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	fs := newFileService(t, db)
	svc := NewService(NewRepo(db)).WithFiles(fs)
	ctx := context.Background()

	body := `点号,东坐标,北坐标,高程
P1,0,0,100
P2,5,0,101
P3,10,0,102
P4,0,10,103
P5,5,10,104
P6,10,10,105
`
	imp, err := svc.ImportPointSet(ctx, mineID, 1, ImportRequest{
		Code: "PS-IN", SourceType: "csv", FileID: uploadCSV(t, fs, mineID, body),
	})
	if err != nil {
		t.Fatalf("导入失败：%v", err)
	}

	br, err := svc.BuildDtm(ctx, mineID, 1, BuildRequest{
		Code: "DTM-IN", Name: "线内地表", PointSetID: imp.PointSet.ID, Mode: "inside",
		BoundaryWKT: "POLYGON((0 0, 5.5 0, 5.5 10, 0 10, 0 0))",
	})
	if err != nil {
		t.Fatalf("受理失败：%v", err)
	}
	if err := svc.ExecuteBuild(ctx, mineID, br.DtmID, nil); err != nil {
		t.Fatalf("线内构网失败：%v", err)
	}
	d, _ := svc.GetDtm(ctx, mineID, br.DtmID)
	if d.PointCount != 4 || d.FaceCount != 2 {
		t.Fatalf("边界内应剩 4 点 2 面，实得 %d/%d", d.PointCount, d.FaceCount)
	}
	if math.Abs(d.Area-50) > 1e-6 {
		t.Fatalf("边界内面积应为 50，实得 %v", d.Area)
	}
}

// TestIntegrationBuildRejectsDegenerate 覆盖异常输入：点太少、全部共线、边界非法。
func TestIntegrationBuildRejectsDegenerate(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	fs := newFileService(t, db)
	svc := NewService(NewRepo(db)).WithFiles(fs)
	ctx := context.Background()

	// 2 个点：受理阶段就该拒绝
	two := `点号,东坐标,北坐标,高程
P1,0,0,100
P2,10,0,101
`
	imp2, err := svc.ImportPointSet(ctx, mineID, 1, ImportRequest{
		Code: "PS-2", SourceType: "csv", FileID: uploadCSV(t, fs, mineID, two),
	})
	if err != nil {
		t.Fatalf("导入 2 点失败：%v", err)
	}
	if _, err := svc.BuildDtm(ctx, mineID, 1, BuildRequest{Code: "DTM-2", PointSetID: imp2.PointSet.ID}); err == nil {
		t.Fatal("2 个点应拒绝构网")
	}

	// 3 点共线：受理通过，执行阶段失败（三角化没有面）
	line := `点号,东坐标,北坐标,高程
P1,0,0,100
P2,5,0,101
P3,10,0,102
`
	imp3, err := svc.ImportPointSet(ctx, mineID, 1, ImportRequest{
		Code: "PS-3", SourceType: "csv", FileID: uploadCSV(t, fs, mineID, line),
	})
	if err != nil {
		t.Fatalf("导入共线点失败：%v", err)
	}
	br, err := svc.BuildDtm(ctx, mineID, 1, BuildRequest{Code: "DTM-3", PointSetID: imp3.PointSet.ID})
	if err != nil {
		t.Fatalf("共线点在受理阶段不该失败（要到三角化才知道）：%v", err)
	}
	if err := svc.ExecuteBuild(ctx, mineID, br.DtmID, nil); err == nil {
		t.Fatal("共线点构网应失败")
	}

	// 非法边界：受理阶段拒绝
	four := `点号,东坐标,北坐标,高程
P1,0,0,100
P2,10,0,101
P3,10,10,102
P4,0,10,103
`
	imp4, _ := svc.ImportPointSet(ctx, mineID, 1, ImportRequest{
		Code: "PS-4", SourceType: "csv", FileID: uploadCSV(t, fs, mineID, four),
	})
	_, err = svc.BuildDtm(ctx, mineID, 1, BuildRequest{
		Code: "DTM-4", PointSetID: imp4.PointSet.ID, Mode: "inside",
		BoundaryWKT: "POLYGON((0 0, 1 1))", // 不是合法多边形
	})
	if err == nil {
		t.Fatal("非法边界应被拒绝")
	}
}

// TestIntegrationImportHoleCollar 覆盖"从钻孔孔口建点集"（跨模块只读 SQL）。
func TestIntegrationImportHoleCollar(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc := NewService(NewRepo(db))
	ctx := context.Background()

	var datasetID int64
	if err := db.Raw(`INSERT INTO geo_dataset (mine_id, code, name) VALUES (?, ?, ?) RETURNING id`,
		mineID, "DS-HOLE", "孔口测试库").Scan(&datasetID).Error; err != nil {
		t.Fatalf("造数据集失败：%v", err)
	}
	for i, no := range []string{"ZK1", "ZK2", "ZK3"} {
		if err := db.Exec(`
			INSERT INTO geo_hole (mine_id, dataset_id, hole_no, hole_type, collar, depth_max, azimuth, dip, trajectory_method)
			VALUES (?, ?, ?, 'vertical', ST_GeomFromText(?, 0), 100, 0, -90, 'linear')`,
			mineID, datasetID, no, fmt.Sprintf("POINTZ(%d %d 1000)", i*10, 0)).Error; err != nil {
			t.Fatalf("造钻孔失败：%v", err)
		}
	}

	imp, err := svc.ImportPointSet(ctx, mineID, 1, ImportRequest{
		Code: "PS-HOLE", SourceType: "hole_collar",
	})
	if err != nil {
		t.Fatalf("孔口导入失败：%v", err)
	}
	if imp.PointSet.PointCount != 3 || imp.PointSet.ValidCount != 3 {
		t.Fatalf("孔口点数不对：%d/%d", imp.PointSet.PointCount, imp.PointSet.ValidCount)
	}
	if imp.PointSet.ZMin == nil || *imp.PointSet.ZMin != 1000 {
		t.Fatalf("孔口高程不对：%v", imp.PointSet.ZMin)
	}
}

// TestIntegrationImportRejectsBadCoordinate 坐标列"有列但不是数字"必须整批拒绝。
//
// 为什么不是"跳过这一行继续"：列错位（比如把 X/Y 搞反后某列是文字）会让**每一行**
// 都少一个有效数字，静默跳过等于把整份文件吞掉还回 201，用户看到"导入成功 0 点"
// 只会以为文件坏了。所以逐值校验走 fail-fast，只有"列数不足"（导出文件的残缺尾行）
// 才计入 skippedLines。
//
// 同时钉住错误码：裸 error 会被接入层归成 10999「服务器内部错误」，前端没法提示
// "改文件第 N 行"——那是最容易被后人"顺手简化"掉的细节。
func TestIntegrationImportRejectsBadCoordinate(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	fs := newFileService(t, db)
	svc := NewService(NewRepo(db)).WithFiles(fs)

	fileID := uploadCSV(t, fs, mineID, "点号,编码,东坐标,北坐标,高程\nP1,,0,,100\n")

	_, err := svc.ImportPointSet(context.Background(), mineID, 1, ImportRequest{
		Code: "PS-BADCOORD", SourceType: "csv", FileID: fileID,
	})
	var e *errs.Error
	if !errors.As(err, &e) {
		t.Fatalf("应返回 *errs.Error，实际 %T：%v", err, err)
	}
	if e.Code != errs.CodeImportParse {
		t.Fatalf("错误码应为 %d（导入解析失败），实际 %d：%s", errs.CodeImportParse, e.Code, e.Msg)
	}
	if detail := fmt.Sprint(e.Details); !strings.Contains(detail, "第 2 行") {
		t.Fatalf("Details 应带行号，实际 %q", detail)
	}

	// 失败不能留半截点集（事务之前就该退出）
	var n int64
	if err := db.Raw(`SELECT COUNT(*) FROM srf_point_set WHERE mine_id = ?`, mineID).Scan(&n).Error; err != nil {
		t.Fatalf("查点集数量失败：%v", err)
	}
	if n != 0 {
		t.Fatalf("解析失败后不应落库，实际留下 %d 个点集", n)
	}
}

// TestIntegrationChunkToObjectStore 分块载荷超过内联阈值时必须落对象存储，
// 且「载荷读取 / 预览 / 删除释放」三条路径都穿过存储。
//
// 用 ChunkInlineLimit=1 制造大块，而不是造一个真 8 万面网格：阈值是唯一的
// 分叉条件，压到 1 字节后同一个 2 面小网格也会走对象存储分支——这样测试
// 跑得快，覆盖的却是与生产完全相同的那段代码。
func TestIntegrationChunkToObjectStore(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	fs := newFileService(t, db)
	svc := NewService(NewRepo(db)).WithFiles(fs).WithConfig(Config{ChunkInlineLimit: 1})
	ctx := context.Background()

	fileID := uploadCSV(t, fs, mineID, squareCSV)
	imp, err := svc.ImportPointSet(ctx, mineID, 1, ImportRequest{
		Code: "PS-OS", Name: "对象存储点集", SourceType: "csv", FileID: fileID, DedupeRule: "highest",
	})
	if err != nil {
		t.Fatalf("导入点集失败：%v", err)
	}
	br, err := svc.BuildDtm(ctx, mineID, 1, BuildRequest{
		Code: "DTM-OS", Name: "对象存储分块", PointSetID: imp.PointSet.ID,
	})
	if err != nil {
		t.Fatalf("受理构网失败：%v", err)
	}
	if err := svc.ExecuteBuild(ctx, mineID, br.DtmID, nil); err != nil {
		t.Fatalf("构网执行失败：%v", err)
	}

	var chunkID int64
	var fileRef *int64
	var byteSize, dataLen int
	if err := db.Raw(`SELECT id, file_id, byte_size, COALESCE(length(data), 0)
	                   FROM srf_mesh_chunk WHERE mine_id = ? AND dtm_id = ?`,
		mineID, br.DtmID).Row().Scan(&chunkID, &fileRef, &byteSize, &dataLen); err != nil {
		t.Fatalf("查分块失败：%v", err)
	}
	if fileRef == nil || *fileRef <= 0 {
		t.Fatalf("超过阈值的分块必须落对象存储，实际 file_id=%v", fileRef)
	}
	if dataLen != 0 {
		t.Fatalf("落对象存储后 data 必须为空，实际 %d 字节", dataLen)
	}

	var refCount int
	if err := db.Raw(`SELECT ref_count FROM sys_file WHERE id = ? AND deleted_at IS NULL`,
		*fileRef).Row().Scan(&refCount); err != nil {
		t.Fatalf("查文件引用计数失败：%v", err)
	}
	if refCount != 1 {
		t.Fatalf("文件引用计数应为 1，实际 %d", refCount)
	}

	// 载荷读取必须穿过对象存储，且内容与元数据一致
	_, payload, err := svc.ChunkPayload(ctx, mineID, chunkID)
	if err != nil {
		t.Fatalf("读分块载荷失败：%v", err)
	}
	if len(payload) != byteSize {
		t.Fatalf("载荷长度 %d 与 byte_size %d 不符", len(payload), byteSize)
	}
	if _, _, err := geom.DecodeTin(payload); err != nil {
		t.Fatalf("载荷解码失败：%v", err)
	}

	// 预览走的是 ChunksForPreview + loadChunkPayload，同样要能取到对象存储里的块
	pv, err := svc.PreviewDtm(ctx, mineID, br.DtmID)
	if err != nil {
		t.Fatalf("预览失败：%v", err)
	}
	if len(pv.Faces) != 2 {
		t.Fatalf("预览面数应为 2，实际 %d", len(pv.Faces))
	}

	// 删除 DTM：分块行被硬删，文件引用必须归零并软删，不留孤儿
	if err := svc.DeleteDtm(ctx, mineID, br.DtmID); err != nil {
		t.Fatalf("删除 DTM 失败：%v", err)
	}
	var alive int
	if err := db.Raw(`SELECT COUNT(*) FROM sys_file WHERE id = ? AND deleted_at IS NULL`,
		*fileRef).Row().Scan(&alive); err != nil {
		t.Fatalf("查文件存活状态失败：%v", err)
	}
	if alive != 0 {
		t.Fatalf("删除 DTM 后文件应被软删，实际仍存活 %d 行", alive)
	}
}

// gridPlaneCSV 生成 n×n 方格点集（范围 0~10 m），高程由 z(x,y) 决定。
func gridPlaneCSV(n int, z func(x, y float64) float64) string {
	var b strings.Builder
	b.WriteString("点号,编码,东坐标,北坐标,高程\n")
	k := 0
	for j := 0; j <= n; j++ {
		for i := 0; i <= n; i++ {
			k++
			x := float64(i) * 10 / float64(n)
			y := float64(j) * 10 / float64(n)
			fmt.Fprintf(&b, "P%d,,%.4f,%.4f,%.6f\n", k, x, y, z(x, y))
		}
	}
	return b.String()
}

// buildPlaneDtm 造一个 DTM（导入点集 + 同步构网），返回 DTM id。
func buildPlaneDtm(t *testing.T, svc *Service, fs *file.Service, mineID int64, code string, n int, z func(x, y float64) float64) int64 {
	t.Helper()
	ctx := context.Background()
	fileID := uploadCSV(t, fs, mineID, gridPlaneCSV(n, z))
	imp, err := svc.ImportPointSet(ctx, mineID, 1, ImportRequest{
		Code: "PS-" + code, Name: "点集 " + code, SourceType: "csv", FileID: fileID, DedupeRule: "average",
	})
	if err != nil {
		t.Fatalf("导入点集 %s 失败：%v", code, err)
	}
	br, err := svc.BuildDtm(ctx, mineID, 1, BuildRequest{Code: code, Name: "DTM " + code, PointSetID: imp.PointSet.ID})
	if err != nil {
		t.Fatalf("受理构网 %s 失败：%v", code, err)
	}
	if err := svc.ExecuteBuild(ctx, mineID, br.DtmID, nil); err != nil {
		t.Fatalf("构网 %s 失败：%v", code, err)
	}
	return br.DtmID
}

// TestIntegrationVolumeTinAndGrid B-04 主链路：
// 下期是 100 m 的水平面，上期是 100.5 + 0.1x 的斜面（10 m×10 m）。
//
//	解析体积 = ∫∫(0.5 + 0.1x) dA = 0.5×100 + 0.1×500 = 100 m³（全为填方）
//
// 两法在同一平面上都应精确命中 100，互校差应为 0；分层摊量之和必须等于总量。
func TestIntegrationVolumeTinAndGrid(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	fs := newFileService(t, db)
	svc := NewService(NewRepo(db)).WithFiles(fs)
	ctx := context.Background()

	lowerID := buildPlaneDtm(t, svc, fs, mineID, "DTM-LOW", 10, func(x, y float64) float64 { return 100 })
	upperID := buildPlaneDtm(t, svc, fs, mineID, "DTM-UP", 10, func(x, y float64) float64 { return 100.5 + 0.1*x })

	want := 100.0

	// 三角网法（API-131）
	tinRes, err := svc.StartVolume(ctx, mineID, 1, VolumeRequest{
		UpperDtmID: upperID, LowerDtmID: lowerID, MinThickness: 0.01,
	}, VolumeMethodTin)
	if err != nil {
		t.Fatalf("三角网法失败：%v", err)
	}
	if tinRes.Status != "ready" || tinRes.VolumeID <= 0 {
		t.Fatalf("同步装配应直接算出结果：%+v", tinRes)
	}
	tinView, err := svc.GetVolume(ctx, mineID, tinRes.VolumeID)
	if err != nil {
		t.Fatalf("取三角网法结果失败：%v", err)
	}
	if got := parseMoney(t, tinView.FillVolume); math.Abs(got-want) > 0.5 {
		t.Fatalf("三角网法填方 %.6f，解析 %.1f（差超 0.5%%）", got, want)
	}
	if tinView.ClipVolume != "0.000000" {
		t.Fatalf("应全为填方，实际挖方 %s", tinView.ClipVolume)
	}
	if tinView.UpperDtmVersion != 1 || tinView.LowerDtmVersion != 1 {
		t.Fatalf("结果必须记录两期版本号，实际 %d/%d", tinView.UpperDtmVersion, tinView.LowerDtmVersion)
	}

	// 格网法（API-132）+ 分层
	gridRes, err := svc.StartVolume(ctx, mineID, 1, VolumeRequest{
		UpperDtmID: upperID, LowerDtmID: lowerID,
		GridSpacing: 1, MinThickness: 0.01, LayerDSL: "100 0.5 102",
	}, VolumeMethodGrid)
	if err != nil {
		t.Fatalf("格网法失败：%v", err)
	}
	gridView, err := svc.GetVolume(ctx, mineID, gridRes.VolumeID)
	if err != nil {
		t.Fatalf("取格网法结果失败：%v", err)
	}
	if got := parseMoney(t, gridView.FillVolume); math.Abs(got-want) > 0.01 {
		t.Fatalf("格网法填方 %.6f，解析 %.1f", got, want)
	}
	if len(gridView.Layers) != 4 {
		t.Fatalf("100~102 每 0.5 m 应分 4 层，实际 %d 层", len(gridView.Layers))
	}
	if !gridView.LayerSumMatches {
		t.Fatal("分层之和应等于总方量（layerSumMatches=true）")
	}
	if gridView.Layers[3].IsLastClosed != true {
		t.Fatal("最后一层必须标记闭区间")
	}

	// 两法互校：同 pair 的另一种方法结果应出现在 crossCheck 里，且差 ≤ 0.5%
	if gridView.CrossCheck == nil {
		t.Fatal("应带两法互校结果（同一对 DTM 已有 tin 法结果）")
	}
	if !gridView.CrossCheck.WithinTol {
		t.Fatalf("两法差 %.4f%% 超出 0.5%%（%s vs %s）",
			gridView.CrossCheck.DiffPct, gridView.FillVolume, gridView.CrossCheck.NetVolume)
	}

	// 列表能查回来，且不带分层（列表不查分层是刻意的 N+1 规避）
	list, err := svc.ListVolumes(ctx, mineID, 0, 10)
	if err != nil {
		t.Fatalf("列表失败：%v", err)
	}
	if len(list) != 2 {
		t.Fatalf("应列出 2 条结果，实际 %d 条", len(list))
	}

	// 删除：结果与分层一起走
	if err := svc.DeleteVolume(ctx, mineID, gridRes.VolumeID); err != nil {
		t.Fatalf("删除失败：%v", err)
	}
	if _, err := svc.GetVolume(ctx, mineID, gridRes.VolumeID); err == nil {
		t.Fatal("删除后不应再查到")
	}
	var layerLeft int64
	if err := db.Raw(`SELECT COUNT(*) FROM srf_volume_layer WHERE volume_result_id = ?`,
		gridRes.VolumeID).Scan(&layerLeft).Error; err != nil {
		t.Fatalf("查分层残留失败：%v", err)
	}
	if layerLeft != 0 {
		t.Fatalf("删除结果后分层应级联删除，实际残留 %d 行", layerLeft)
	}
}

// TestIntegrationVolumeNoOverlap 两期范围完全不相交必须报 60004，
// 而不是算出 0 方量（0 方量与"没有重叠"在业务上是两件事）。
func TestIntegrationVolumeReplayKeepsReference(test *testing.T) {
	db := openTestDB(test)
	mineID := setupMine(test, db)
	files := newFileService(test, db)
	service := NewService(NewRepo(db)).WithFiles(files)
	upper := buildPlaneDtm(test, service, files, mineID, "REPLAY-A", 10, func(float64, float64) float64 { return 105 })
	lower := buildPlaneDtm(test, service, files, mineID, "REPLAY-B", 10, func(float64, float64) float64 { return 100 })
	params := volumeTaskParams{UpperDtmID: upper, LowerDtmID: lower, Code: "REPLAY", Method: VolumeMethodTin, CreatedBy: 1}
	ctx := context.Background()
	original, err := service.ExecuteVolume(ctx, mineID, params, nil)
	if err != nil {
		test.Fatal(err)
	}
	replayed, err := service.ExecuteVolume(ctx, mineID, params, nil)
	if err != nil || replayed != original {
		test.Fatalf("original=%d replay=%d err=%v", original, replayed, err)
	}
	if _, err := service.GetVolume(ctx, mineID, original); err != nil {
		test.Fatal(err)
	}
}

func TestIntegrationVolumeNoOverlap(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	fs := newFileService(t, db)
	svc := NewService(NewRepo(db)).WithFiles(fs)
	ctx := context.Background()

	// 两个点集范围相同（重叠），再用一个远在天边的计算范围制造"三重交集为空"
	aID := buildPlaneDtm(t, svc, fs, mineID, "DTM-A", 4, func(x, y float64) float64 { return 100 })
	bID := buildPlaneDtm(t, svc, fs, mineID, "DTM-B", 4, func(x, y float64) float64 { return 100 })

	_, err := svc.StartVolume(ctx, mineID, 1, VolumeRequest{
		UpperDtmID: aID, LowerDtmID: bID,
		BoundaryWKT: "POLYGON((5000 5000, 5100 5000, 5100 5100, 5000 5100, 5000 5000))",
	}, VolumeMethodGrid)
	if err == nil {
		t.Fatal("计算范围与两期边界无交集时应报错")
	}
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeDtmNoOverlap {
		t.Fatalf("应报 %d（无重叠区），实际 %v", errs.CodeDtmNoOverlap, err)
	}
}

// parseMoney 把视图里的定点数字符串转回 float64。
func parseMoney(t *testing.T, s string) float64 {
	t.Helper()
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		t.Fatalf("解析数值 %q 失败：%v", s, err)
	}
	return v
}

// TestIntegrationRebuildInvalidatesVolumes 同编号重算 DTM 之后，引用它的体积结果必须失格。
//
// 这是"算错了没人看得出来"的典型场景：图形换了、结果还标着有效，报表照样被引用。
// 断言三件事：is_valid=false、invalidReason 有话说、数值本身不被改动（历史留痕）。
func TestIntegrationRebuildInvalidatesVolumes(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	fs := newFileService(t, db)
	svc := NewService(NewRepo(db)).WithFiles(fs)
	ctx := context.Background()

	lowerID := buildPlaneDtm(t, svc, fs, mineID, "DTM-LOW", 6, func(x, y float64) float64 { return 100 })
	upperID := buildPlaneDtm(t, svc, fs, mineID, "DTM-UP", 6, func(x, y float64) float64 { return 101 })

	res, err := svc.StartVolume(ctx, mineID, 1, VolumeRequest{
		UpperDtmID: upperID, LowerDtmID: lowerID, MinThickness: 0.01,
	}, VolumeMethodTin)
	if err != nil {
		t.Fatalf("算量失败：%v", err)
	}
	before, err := svc.GetVolume(ctx, mineID, res.VolumeID)
	if err != nil {
		t.Fatalf("取结果失败：%v", err)
	}
	if !before.IsValid || before.InvalidReason != "" {
		t.Fatalf("刚算完的结果应有效，实际 isValid=%v reason=%q", before.IsValid, before.InvalidReason)
	}

	// 同编号重算：BuildDtm 生成新版本行（version 2），再同步构网替换图形。
	d, err := svc.repo.DtmGet(ctx, mineID, upperID)
	if err != nil || d.PointSetID == nil {
		t.Fatalf("取上期 DTM 失败：%v", err)
	}
	br, err := svc.BuildDtm(ctx, mineID, 1, BuildRequest{
		Code: "DTM-UP", Name: "DTM DTM-UP（重算）", PointSetID: *d.PointSetID,
	})
	if err != nil {
		t.Fatalf("受理重算失败：%v", err)
	}
	if err := svc.ExecuteBuild(ctx, mineID, br.DtmID, nil); err != nil {
		t.Fatalf("重算构网失败：%v", err)
	}

	after, err := svc.GetVolume(ctx, mineID, res.VolumeID)
	if err != nil {
		t.Fatalf("重算后取结果失败：%v", err)
	}
	if after.IsValid {
		t.Fatal("DTM 重算后体积结果必须失格（is_valid=false）")
	}
	if after.InvalidReason == "" {
		t.Fatal("失格必须带 invalidReason，否则界面只能说「无效」而说不出为什么")
	}
	if after.ClipVolume != before.ClipVolume || after.FillVolume != before.FillVolume {
		t.Fatalf("失格不应改动数值（历史留痕）：之前 %s/%s，现在 %s/%s",
			before.ClipVolume, before.FillVolume, after.ClipVolume, after.FillVolume)
	}

	// 重算后同 pair 的互校不应再拿失效结果当基准
	if after.CrossCheck != nil {
		t.Fatalf("失效结果不应参与互校，实际 crossCheck=%+v", after.CrossCheck)
	}
}

// TestIntegrationDeleteDtmCancelsBuildTask 删除 DTM 时，它名下的在飞任务必须被取消。
//
// 不取消的后果：worker 醒来对着已删的 DTM 构网 → 10001 → 重试到上限 → 死信，
// 任务中心里留下一条"DTM不存在"的失败记录，看着像故障。
func TestIntegrationDeleteDtmCancelsBuildTask(t *testing.T) {
	db := openTestDB(t)
	userID := setupUser(t, db) // 必须在 setupMine 之前：LIFO 清理下用户要最后删
	mineID := setupMine(t, db)
	fs := newFileService(t, db)
	ts := task.NewService(task.NewRepo(db))
	svc := NewService(NewRepo(db)).WithFiles(fs).WithTask(ts)
	// 任务提交要从 ctx 取矿山/用户（HTTP 层由中间件注入，这里手工还原）
	ctx := scope.WithUser(scope.WithMine(context.Background(), mineID), userID)

	fileID := uploadCSV(t, fs, mineID, gridPlaneCSV(4, func(x, y float64) float64 { return 100 }))
	imp, err := svc.ImportPointSet(ctx, mineID, userID, ImportRequest{
		Code: "PS-CANCEL", Name: "点集", SourceType: "csv", FileID: fileID, DedupeRule: "average",
	})
	if err != nil {
		t.Fatalf("导入点集失败：%v", err)
	}
	br, err := svc.BuildDtm(ctx, mineID, userID, BuildRequest{Code: "DTM-CANCEL", Name: "DTM", PointSetID: imp.PointSet.ID})
	if err != nil {
		t.Fatalf("受理构网失败：%v", err)
	}
	if br.TaskID <= 0 {
		t.Fatalf("注入任务服务后应返回 taskId，实际 %+v", br)
	}
	// 没有 worker 在跑，任务停在 queued：正是"删了还没轮到你"的场景
	tv, err := ts.Get(ctx, mineID, br.TaskID)
	if err != nil {
		t.Fatalf("取任务失败：%v", err)
	}
	if tv.Status != task.StatusQueued {
		t.Fatalf("任务初始状态应为 queued，实际 %s", tv.Status)
	}

	if err := svc.DeleteDtm(ctx, mineID, br.DtmID); err != nil {
		t.Fatalf("删除 DTM 失败：%v", err)
	}
	tv, err = ts.Get(ctx, mineID, br.TaskID)
	if err != nil {
		t.Fatalf("删除后取任务失败：%v", err)
	}
	if tv.Status != task.StatusCanceled {
		t.Fatalf("删除 DTM 应把在飞构网任务置 canceled，实际 %s", tv.Status)
	}
	if _, err := svc.GetDtm(ctx, mineID, br.DtmID); err == nil {
		t.Fatal("DTM 应已删除")
	}
}

// setupUser 造一个独立租户下的用户：sys_task.user_id 是指向 sys_user 的外键，
// 没有真实用户行时"提交任务"会以 10999 失败（错误信息还是包装过的，很难看出是外键）。
//
// 必须在 setupMine 之前调用：t.Cleanup 是 LIFO，先注册的先清不了——
// 用户要等矿（连带 sys_task 的级联）删完之后才能删。
func setupUser(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	var tenantID int64
	if err := db.Raw(`INSERT INTO sys_tenant (code, name) VALUES (?, ?) RETURNING id`,
		"TU-"+suffix, "任务测试租户"+suffix).Scan(&tenantID).Error; err != nil {
		t.Fatalf("造任务测试租户失败：%v", err)
	}
	var userID int64
	if err := db.Raw(`
		INSERT INTO sys_user (tenant_id, username, display_name, password_hash)
		VALUES (?, ?, ?, 'x') RETURNING id`,
		tenantID, "u-"+suffix, "任务测试用户"+suffix).Scan(&userID).Error; err != nil {
		t.Fatalf("造任务测试用户失败：%v", err)
	}
	t.Cleanup(func() {
		db.Exec(`DELETE FROM sys_task WHERE user_id = ?`, userID)
		db.Exec(`DELETE FROM sys_user WHERE id = ?`, userID)
		db.Exec(`DELETE FROM sys_tenant WHERE id = ?`, tenantID)
	})
	return userID
}

// TestIntegrationDtmMesh 三维整网接口：顶点/索引自洽、面数与元数据一致、超限显式报错。
//
// 为什么单独钉这三条：
//
//	· 索引必须落在顶点范围内——越界时 three 会静默丢面，画面只是"少了一块"，不报错；
//	· 面数必须等于 srf_dtm.face_count——不等说明有块没解出来，地形缺角；
//	· 超限必须报 60001 而不是截断——截断在三维里等于"地形本来就到这里"。
func TestIntegrationDtmMesh(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	fs := newFileService(t, db)
	svc := NewService(NewRepo(db)).WithFiles(fs)
	ctx := context.Background()

	id := buildPlaneDtm(t, svc, fs, mineID, "DTM-MESH", 6, func(x, y float64) float64 { return 100 + x*0.1 })
	d, err := svc.repo.DtmGet(ctx, mineID, id)
	if err != nil {
		t.Fatalf("取 DTM 失败：%v", err)
	}

	mesh, err := svc.dtmMesh(ctx, mineID, id, 0)
	if err != nil {
		t.Fatalf("取整网失败：%v", err)
	}
	if len(mesh.Vertices) == 0 || len(mesh.Faces) == 0 {
		t.Fatalf("整网为空：vertices=%d faces=%d", len(mesh.Vertices), len(mesh.Faces))
	}
	if int64(len(mesh.Faces)) != d.FaceCount {
		t.Fatalf("面数应与元数据一致：网格 %d / 元数据 %d", len(mesh.Faces), d.FaceCount)
	}
	for _, f := range mesh.Faces {
		for _, idx := range f {
			if int(idx) >= len(mesh.Vertices) {
				t.Fatalf("索引 %d 越界（顶点数 %d）：three 会静默丢面", idx, len(mesh.Vertices))
			}
		}
	}
	if mesh.ZMin == nil || mesh.ZMax == nil || *mesh.ZMax <= *mesh.ZMin {
		t.Fatalf("高程范围异常：%v ~ %v", mesh.ZMin, mesh.ZMax)
	}
	// z = 100 + 0.1x，x∈[0,50] → 100 ~ 105
	if *mesh.ZMin < 99.9 || *mesh.ZMax > 105.1 {
		t.Fatalf("高程范围应落在 100~105 附近，实际 %.2f~%.2f", *mesh.ZMin, *mesh.ZMax)
	}
	if mesh.VersionNo != d.VersionNo || mesh.ChunkCount != d.ChunkCount {
		t.Fatalf("版本/分块数应与元数据一致：%d/%d vs %d/%d",
			mesh.VersionNo, mesh.ChunkCount, d.VersionNo, d.ChunkCount)
	}

	// 上限比实际面数小：必须报 60001，而不是给一张残缺的地形
	if _, err := svc.dtmMesh(ctx, mineID, id, 2); err == nil {
		t.Fatal("面数超限应报错")
	} else if e, ok := err.(*errs.Error); !ok || e.Code != errs.CodeDtmTooMany {
		t.Fatalf("超限错误码应为 %d，实际 %v", errs.CodeDtmTooMany, err)
	}
}
