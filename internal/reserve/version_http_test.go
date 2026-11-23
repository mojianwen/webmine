// version_http_test.go 储量成果版本的路由契约与状态机白名单。
//
// 这里只钉两件最容易在后续维护里被"顺手改坏"的事：
//   - 提交与发布用的是专用权限码（不是 update/approve 顶替）；
//   - 状态机白名单与设计 6.8.2 的状态图逐条一致（多一条就是给"已发布改回草稿"开了口子）。
package reserve

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/platform"
)

// versionRoutes API-119~124 的契约表（perm 一列写设计 7.2.5 的值）。
//
// 审批那条设计给的是 res:reserve:approve，实际路由挂的是 read，
// 由处理器内判 approve —— 目的是回 50010 而不是 20010（见 version_http.go 文件头）。
var versionRoutes = []routeSpec{
	{"GET", "/api/v1/reserve/versions", "res:reserve:read", "成果版本列表（补齐，PG-45 需要入口）"},
	{"POST", "/api/v1/reserve/versions", "res:reserve:create", "汇总成果版本 API-119 PG-45"},
	{"GET", "/api/v1/reserve/versions/:id", "res:reserve:read", "成果版本详情 API-120 PG-45"},
	{"POST", "/api/v1/reserve/versions/:id/actions/submit", "res:reserve:submit", "提交审批 API-121 PG-45"},
	{"POST", "/api/v1/reserve/versions/:id/actions/approve", "res:reserve:approve", "审批 API-122 PG-45"},
	{"POST", "/api/v1/reserve/versions/:id/actions/publish", "res:reserve:publish", "发布 API-123 PG-45"},
	{"GET", "/api/v1/reserve/versions/:id/exportable", "res:reserve:read", "可导出判定 API-124 PG-45"},
}

// TestVersionStatusWhitelist 状态机只能走设计 6.8.2 的六条边。
func TestVersionStatusWhitelist(t *testing.T) {
	allowed := [][2]string{
		{VersionStatusDraft, VersionStatusSubmitted},
		{VersionStatusSubmitted, VersionStatusApproved},
		{VersionStatusSubmitted, VersionStatusDraft},
		{VersionStatusApproved, VersionStatusPublished},
		{VersionStatusApproved, VersionStatusObsolete},
		{VersionStatusPublished, VersionStatusObsolete},
	}
	for _, p := range allowed {
		if !versionCanTransition(p[0], p[1]) {
			t.Errorf("设计允许 %s → %s，实现却禁止了", p[0], p[1])
		}
	}

	// 逐对穷举，凡是没在上面列出来的都必须禁止。
	// 写死这组"必须禁止"的重点是三条：
	//   published → draft（已发布成果被改回可编辑，等于审批白做）
	//   draft → published（跳过审批直接发布）
	//   published → approved（回退到中间态）
	all := []string{VersionStatusDraft, VersionStatusSubmitted, VersionStatusApproved,
		VersionStatusPublished, VersionStatusObsolete}
	for _, from := range all {
		for _, to := range all {
			ok := false
			for _, p := range allowed {
				if p[0] == from && p[1] == to {
					ok = true
					break
				}
			}
			if got := versionCanTransition(from, to); got != ok {
				t.Errorf("%s → %s：期望 %v，实际 %v", from, to, ok, got)
			}
		}
	}
}

// TestApproveWithoutChiefPerm 非 R-CHIEF 审批必须回 50010（EX-41），不是 20010。
//
// 这条测试守住的是"权限判在处理器内"这个有意选择：
// 如果哪天有人把它挪回路由层，文案就退化成「无操作权限：res:reserve:approve」，
// 用户会去申请权限，而正确处置是转交总工——两个引导完全不同。
func TestApproveWithoutChiefPerm(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/reserve/versions/7/actions/approve", nil)
	c.Set("authUser", &platform.AuthUser{UserID: 9, Permissions: []string{"res:reserve:read"}})

	// svc 为 nil：无权限分支必须在触库之前返回，否则这里会 panic。
	h := &handler{}
	h.approveVersion(c)

	if w.Code != http.StatusForbidden {
		t.Fatalf("无审批权限应回 403，实际 %d", w.Code)
	}
	var body struct {
		Error struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是标准包络：%v（原文 %s）", err, w.Body.String())
	}
	if body.Error.Code != errs.CodeNoApprovePerm {
		t.Errorf("错误码应为 %d，实际 %d", errs.CodeNoApprovePerm, body.Error.Code)
	}
}

// TestVersionExportDecision 未审批只加水印、已作废不可导出（BR-14 / EX-38）。
func TestVersionExportDecision(t *testing.T) {
	published := ExportDecisionOf(&ReserveVersion{Status: VersionStatusPublished})
	if !published.Exportable || published.WithWatermark {
		t.Errorf("已发布应可导出且无水印，实际 %+v", published)
	}

	for _, s := range []string{VersionStatusDraft, VersionStatusSubmitted, VersionStatusApproved} {
		d := ExportDecisionOf(&ReserveVersion{Status: s})
		if !d.Exportable {
			t.Errorf("%s 应允许导出（降级为水印），实际不可导出", s)
		}
		if !d.WithWatermark || d.WatermarkText == "" {
			t.Errorf("%s 未审批却未要求水印：%+v", s, d)
		}
	}

	obsolete := ExportDecisionOf(&ReserveVersion{Status: VersionStatusObsolete})
	if obsolete.Exportable {
		t.Errorf("已作废的成果不应允许导出，实际 %+v", obsolete)
	}
}
