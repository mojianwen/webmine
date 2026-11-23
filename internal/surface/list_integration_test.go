// list_integration_test.go B-08 收口：列表与空数据路径。
//
// 为什么单独起一个文件：M4 的列表接口是「空集合必须回 []」这条契约的集中出口。
// PG-42 事故就是这么来的——GORM 命中零行时切片保持 nil，encoding/json 把它
// 序列化成 null，前端 `items.filter(...)` 当场崩，而接口状态码是 200。
// 这些入口在 B-08 之前覆盖率是 0%：任何人删掉 nonNil(...) 调用，全量测试照样全绿。
//
// 断言口径：只看**序列化形状**，不比对具体数值。空集合的契约是"形状"，不是"内容"；
// 数值正确性由各业务用例（建网/算量/平衡）分别守。
package surface

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/kernel/scope"
)

// asItems 按 HTTP 契约包装列表并序列化（列表接口统一回 {"items": [...]}）。
//
// 走 json.Marshal 而不是直接比较切片长度：nil 切片和空切片的 len 都是 0，
// 只有序列化才能把"null"和"[]"区分开——而这两者对前端是天壤之别。
func asItems(t *testing.T, items any) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"items": items})
	if err != nil {
		t.Fatalf("列表序列化失败：%v", err)
	}
	return string(b)
}

// assertEmptyArray 空集合必须序列化成 []，不能是 null。
func assertEmptyArray(t *testing.T, label string, items any, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s 返回错误：%v", label, err)
	}
	if got := asItems(t, items); !strings.Contains(got, `"items":[]`) {
		t.Fatalf("%s 空集合必须是 []，实际序列化为 %s", label, got)
	}
}

// assertBadParam 业务侧"不存在"必须是可识别的业务错，不能是裸 500。
func assertBadParam(t *testing.T, label string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s 应报业务错误，实际返回 nil", label)
	}
	var e *errs.Error
	if !errors.As(err, &e) {
		t.Fatalf("%s 应回类型化业务错误，实际 %T：%v", label, err, err)
	}
	if e.Code != errs.CodeBadParam {
		t.Fatalf("%s 错误码应为 %d（参数/归属不合法），实际 %d：%s",
			label, errs.CodeBadParam, e.Code, e.Msg)
	}
}

// dtmStatus 读 DTM 当前状态。
func dtmStatus(t *testing.T, db *gorm.DB, id int64) string {
	t.Helper()
	var s string
	if err := db.Raw(`SELECT status FROM srf_dtm WHERE id = ?`, id).Scan(&s).Error; err != nil {
		t.Fatalf("读 DTM 状态失败：%v", err)
	}
	return s
}

// TestIntegrationEmptyListsAreEmptyArrays 空矿山下四个列表出口都必须是 []。
func TestIntegrationEmptyListsAreEmptyArrays(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc := NewService(NewRepo(db))
	ctx := context.Background()

	sets, err := svc.ListPointSets(ctx, mineID, 0)
	assertEmptyArray(t, "点集列表", sets, err)

	dtms, err := svc.ListDtms(ctx, mineID, 0)
	assertEmptyArray(t, "DTM 列表", dtms, err)

	vols, err := svc.ListVolumes(ctx, mineID, 0, 20)
	assertEmptyArray(t, "体积结果列表", vols, err)

	bals, err := svc.ListBalances(ctx, mineID, 0, 0, 20)
	assertEmptyArray(t, "平衡结果列表", bals, err)

	// 项目过滤分支：不存在的项目 id 也必须是空集合，而不是报错或 null。
	// 这条单独测的是"过滤后零行"路径——它和"整个矿山零行"走的是不同 SQL 分支。
	filtered, err := svc.ListPointSets(ctx, mineID, 999999)
	assertEmptyArray(t, "点集列表（项目过滤无命中）", filtered, err)

	filteredDtms, err := svc.ListDtms(ctx, mineID, 999999)
	assertEmptyArray(t, "DTM 列表（项目过滤无命中）", filteredDtms, err)
}

// TestIntegrationChunkListEmptyForDtmWithoutChunks 未构网/构网失败的 DTM 分块清单是 []。
func TestIntegrationChunkListEmptyForDtmWithoutChunks(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc := NewService(NewRepo(db))
	ctx := context.Background()

	var dtmID int64
	if err := db.Raw(
		`INSERT INTO srf_dtm (mine_id, code, name, status) VALUES (?, ?, ?, 'failed') RETURNING id`,
		mineID, "DTM-NOCHUNK", "无分块").Scan(&dtmID).Error; err != nil {
		t.Fatalf("造 DTM 失败：%v", err)
	}

	rows, err := svc.ListChunks(ctx, mineID, dtmID)
	assertEmptyArray(t, "分块清单（未构网）", rows, err)

	// 不存在的 DTM 必须报业务错而不是回空数组：空数组会被前端当成"这块地表有 0 个三角形"，
	// 三维一片空白却毫无提示（与 loadChunkPayload 的"载荷缺失"同一条道理）。
	_, err = svc.ListChunks(ctx, mineID, dtmID+999999)
	assertBadParam(t, "分块清单（DTM 不存在）", err)
}

// TestIntegrationPointSetSoftDeleteHidesFromList 软删后列表不可见、详情报业务错、重复删也报业务错。
func TestIntegrationPointSetSoftDeleteHidesFromList(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	fs := newFileService(t, db)
	svc := NewService(NewRepo(db)).WithFiles(fs)
	ctx := context.Background()

	body := `点号,东坐标,北坐标,高程
P1,0,0,100
P2,10,0,100
P3,10,10,100
`
	imp, err := svc.ImportPointSet(ctx, mineID, 1, ImportRequest{
		Code: "PS-DEL", Name: "待删点集", SourceType: "csv",
		FileID: uploadCSV(t, fs, mineID, body), DedupeRule: "highest", DedupeDist: 0.01,
	})
	if err != nil {
		t.Fatalf("导入点集失败：%v", err)
	}
	psID := imp.PointSet.ID

	before, err := svc.ListPointSets(ctx, mineID, 0)
	if err != nil {
		t.Fatalf("删前列表失败：%v", err)
	}
	if len(before) != 1 {
		t.Fatalf("删前列表应有 1 条，实际 %d 条", len(before))
	}

	if err := svc.DeletePointSet(ctx, mineID, psID); err != nil {
		t.Fatalf("删点集失败：%v", err)
	}

	after, err := svc.ListPointSets(ctx, mineID, 0)
	assertEmptyArray(t, "软删后点集列表", after, err)

	_, err = svc.GetPointSet(ctx, mineID, psID)
	assertBadParam(t, "软删后点集详情", err)

	// 重复删除：repo 层 RowsAffected=0 必须翻成业务错，不能静默成功
	//（静默成功会让前端以为删掉了，实际删的是别的矿山的 id）。
	if err := svc.DeletePointSet(ctx, mineID, psID); err == nil {
		t.Fatal("重复删除应报业务错误，实际成功")
	}
}

// TestIntegrationDtmStatusTransitions 构网中/失败两种状态的写入与失败原因截断。
//
// 失败原因来自任务重试耗尽的最后一条错误，可能是带堆栈的长文本；
// hole_note 是 varchar(500)，不截断就是 22001 让整次状态回写失败——
// 结果是 DTM 永远停在 building，前端一直转圈。
func TestIntegrationDtmStatusTransitions(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	repo := NewRepo(db)
	ctx := context.Background()

	var dtmID int64
	if err := db.Raw(
		`INSERT INTO srf_dtm (mine_id, code, name) VALUES (?, ?, ?) RETURNING id`,
		mineID, "DTM-ST", "状态迁移").Scan(&dtmID).Error; err != nil {
		t.Fatalf("造 DTM 失败：%v", err)
	}

	if err := repo.DtmMarkBuilding(ctx, mineID, dtmID); err != nil {
		t.Fatalf("置 building 失败：%v", err)
	}
	if got := dtmStatus(t, db, dtmID); got != "building" {
		t.Fatalf("status 应为 building，实际 %s", got)
	}

	// 600 个汉字（远超 500）→ 必须截到 500 字符，且能正常写库
	note := strings.Repeat("构网失败原因", 100)
	if err := repo.DtmMarkFailed(ctx, mineID, dtmID, note); err != nil {
		t.Fatalf("置 failed 失败（多半是 hole_note 超长没截断）：%v", err)
	}
	if got := dtmStatus(t, db, dtmID); got != "failed" {
		t.Fatalf("status 应为 failed，实际 %s", got)
	}
	var noteLen int
	if err := db.Raw(`SELECT char_length(hole_note) FROM srf_dtm WHERE id = ?`, dtmID).Scan(&noteLen).Error; err != nil {
		t.Fatalf("读 hole_note 长度失败：%v", err)
	}
	if noteLen != 500 {
		t.Fatalf("hole_note 应截断到 500 字符，实际 %d", noteLen)
	}

	// 对不存在的 DTM 置 building 是幂等空写：不报错，也不能误改别矿的行
	if err := repo.DtmMarkBuilding(ctx, mineID, dtmID+999999); err != nil {
		t.Fatalf("对不存在的 DTM 置 building 不应报错（幂等写）：%v", err)
	}
}

// TestIntegrationPointsPreviewLimit 点预览的 limit 语义（<=0 或超上限回落 2000）。
func TestIntegrationPointsPreviewLimit(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	fs := newFileService(t, db)
	svc := NewService(NewRepo(db)).WithFiles(fs)
	ctx := context.Background()

	// 5×2 规则网共 10 个点（坐标各不相同，避免被去重规则合掉）
	var b strings.Builder
	b.WriteString("点号,东坐标,北坐标,高程\n")
	n := 0
	for y := 0; y < 2; y++ {
		for x := 0; x < 5; x++ {
			n++
			fmt.Fprintf(&b, "P%d,%d,%d,100\n", n, x*10, y*10)
		}
	}

	imp, err := svc.ImportPointSet(ctx, mineID, 1, ImportRequest{
		Code: "PS-LIMIT", Name: "预览条数", SourceType: "csv",
		FileID: uploadCSV(t, fs, mineID, b.String()), DedupeRule: "highest", DedupeDist: 0.01,
	})
	if err != nil {
		t.Fatalf("导入点集失败：%v", err)
	}
	psID := imp.PointSet.ID
	if imp.PointSet.ValidCount != 10 {
		t.Fatalf("有效点应为 10，实际 %d", imp.PointSet.ValidCount)
	}

	got, err := svc.ListPoints(ctx, mineID, psID, 3)
	if err != nil {
		t.Fatalf("点预览失败：%v", err)
	}
	if len(got) != 3 {
		t.Fatalf("limit=3 应回 3 条，实际 %d", len(got))
	}

	all, err := svc.ListPoints(ctx, mineID, psID, 0)
	if err != nil {
		t.Fatalf("点预览（默认上限）失败：%v", err)
	}
	if len(all) != 10 {
		t.Fatalf("limit=0 应回全部 10 条，实际 %d", len(all))
	}

	// 超上限回落 2000：本用例只有 10 点，验证的是"不报错且不丢点"
	huge, err := svc.ListPoints(ctx, mineID, psID, 99999)
	if err != nil {
		t.Fatalf("点预览（超上限）失败：%v", err)
	}
	if len(huge) != 10 {
		t.Fatalf("limit 超上限应回落 2000 并回全部 10 条，实际 %d", len(huge))
	}

	// 不存在的点集：业务错，不是空数组
	_, err = svc.ListPoints(ctx, mineID, psID+999999, 10)
	assertBadParam(t, "点预览（点集不存在）", err)
}

// TestIntegrationListHandlersReturnEmptyArray 走真实 gin handler，验证响应体是 {"items":[]}。
//
// service 层返回空切片还不够：handler 里若写成 `map[string]any{"items": nil}`，
// 或者漏掉 items 键，前端拿到的仍然不是数组。这条用 httptest 端到端钉住。
func TestIntegrationListHandlersReturnEmptyArray(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	svc := NewService(NewRepo(db))

	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := &handler{svc: svc}
	// 不走完整中间件链（需要真实 token）：只把 mine 放进 context，
	// 这正是 RequireMine 通过后下游 handler 看到的形态。
	withMine := func(c *gin.Context) {
		c.Request = c.Request.WithContext(scope.WithMine(c.Request.Context(), mineID))
	}
	r.GET("/dtms", withMine, h.listDtms)
	r.GET("/point-sets", withMine, h.listPointSets)
	r.GET("/volumes", withMine, h.listVolumes)
	r.GET("/balances", withMine, h.listBalances)
	r.GET("/point-sets/:id/points", withMine, h.listPoints)
	r.GET("/dtms/:id/chunks", withMine, h.listChunks)

	for _, path := range []string{"/dtms", "/point-sets", "/volumes", "/balances"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s 应回 200，实际 %d：%s", path, w.Code, w.Body.String())
		}
		if body := w.Body.String(); !strings.Contains(body, `"items":[]`) {
			t.Fatalf("%s 响应体应含 \"items\":[]，实际 %s", path, body)
		}
	}

	// 子资源列表（点预览/分块清单）对不存在的父对象必须回业务错，不能回 200 + 空数组：
	// 前端把"点集不存在"当成"这个点集里没有点"，会画出一张空散点图且毫无提示。
	for _, path := range []string{"/point-sets/999999/points", "/dtms/999999/chunks"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code < 400 {
			t.Fatalf("%s 应回错误状态，实际 %d：%s", path, w.Code, w.Body.String())
		}
		if w.Body.Len() == 0 {
			t.Fatalf("%s 错误响应体不能为空", path)
		}
	}
}
