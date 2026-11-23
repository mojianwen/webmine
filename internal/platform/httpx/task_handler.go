// Package httpx 任务中心接入层。
package httpx

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/kernel/response"
	"github.com/daoyuntech/webmine/internal/platform/task"
)

// TaskHandler 任务中心接口。
type TaskHandler struct {
	svc *task.Service
}

// NewTaskHandler 构造。
func NewTaskHandler(svc *task.Service) *TaskHandler { return &TaskHandler{svc: svc} }

func errTaskNotFound() *errs.Error {
	return errs.New(errs.CodeTaskNotFound, "任务不存在")
}

// paramID 取路径参数 :id。
func paramID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// Get GET /api/v1/tasks/:id —— 前端 2s 轮询。
func (h *TaskHandler) Get(c *gin.Context) {
	id, ok := paramID(c)
	if !ok {
		status, body := response.Fail(c.GetString("requestID"), errBadParam())
		c.JSON(status, body)
		return
	}
	v, err := h.svc.Get(c.Request.Context(), MineIDOf(c), id)
	if errors.Is(err, task.ErrNotFound) {
		status, body := response.Fail(c.GetString("requestID"), errTaskNotFound())
		c.JSON(status, body)
		return
	}
	if err != nil {
		status, body := response.Fail(c.GetString("requestID"), asErr(err))
		c.JSON(status, body)
		return
	}
	status, body := response.OK(c.GetString("requestID"), v)
	c.JSON(status, body)
}

// ListOrBatch GET /api/v1/tasks —— 带 ids 参数走批量，否则走分页列表。
func (h *TaskHandler) ListOrBatch(c *gin.Context) {
	if ids := strings.TrimSpace(c.Query("ids")); ids != "" {
		h.batch(c, ids)
		return
	}
	h.list(c)
}

// batch 批量取（?ids=1,2,3），避免前端为 N 个任务发 N 次请求。
func (h *TaskHandler) batch(c *gin.Context, raw string) {
	parts := strings.Split(raw, ",")
	if len(parts) > 50 {
		status, body := response.Fail(c.GetString("requestID"), errBadParam())
		c.JSON(status, body)
		return
	}
	ids := make([]int64, 0, len(parts))
	for _, p := range parts {
		id, err := strconv.ParseInt(strings.TrimSpace(p), 10, 64)
		if err != nil || id <= 0 {
			status, body := response.Fail(c.GetString("requestID"), errBadParam())
			c.JSON(status, body)
			return
		}
		ids = append(ids, id)
	}
	items, err := h.svc.ListByIDs(c.Request.Context(), MineIDOf(c), ids)
	if err != nil {
		status, body := response.Fail(c.GetString("requestID"), asErr(err))
		c.JSON(status, body)
		return
	}
	status, body := response.OK(c.GetString("requestID"), map[string]any{"items": items})
	c.JSON(status, body)
}

// list 分页列表（任务中心页面）。
func (h *TaskHandler) list(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	q := task.ListQuery{
		Status: c.Query("status"),
		Type:   c.Query("type"),
		Page:   page,
		Size:   size,
	}
	if c.Query("mine") == "1" {
		q.OnlyMe = true
		q.UserID = UserIDOf(c)
	}
	items, total, err := h.svc.List(c.Request.Context(), MineIDOf(c), q)
	if err != nil {
		status, body := response.Fail(c.GetString("requestID"), asErr(err))
		c.JSON(status, body)
		return
	}
	status, body := response.OK(c.GetString("requestID"), map[string]any{
		"items": items, "total": total, "page": page, "size": size,
	})
	c.JSON(status, body)
}

// Cancel POST /api/v1/tasks/:id/cancel —— 协作式取消。
func (h *TaskHandler) Cancel(c *gin.Context) {
	id, ok := paramID(c)
	if !ok {
		status, body := response.Fail(c.GetString("requestID"), errBadParam())
		c.JSON(status, body)
		return
	}
	state, err := h.svc.Cancel(c.Request.Context(), MineIDOf(c), id)
	if errors.Is(err, task.ErrNotFound) {
		status, body := response.Fail(c.GetString("requestID"), errTaskNotFound())
		c.JSON(status, body)
		return
	}
	if err != nil {
		status, body := response.Fail(c.GetString("requestID"), asErr(err))
		c.JSON(status, body)
		return
	}
	status, body := response.OK(c.GetString("requestID"), map[string]any{"state": state})
	c.JSON(status, body)
}

// Retry POST /api/v1/tasks/:id/retry —— failed/dead 一键重试，生成新任务。
func (h *TaskHandler) Retry(c *gin.Context) {
	id, ok := paramID(c)
	if !ok {
		status, body := response.Fail(c.GetString("requestID"), errBadParam())
		c.JSON(status, body)
		return
	}
	newID, err := h.svc.Retry(c.Request.Context(), MineIDOf(c), id)
	if errors.Is(err, task.ErrNotFound) {
		status, body := response.Fail(c.GetString("requestID"), errTaskNotFound())
		c.JSON(status, body)
		return
	}
	if err != nil {
		status, body := response.Fail(c.GetString("requestID"), errs.New(errs.CodeTaskNoCancel, err.Error()))
		c.JSON(status, body)
		return
	}
	status, body := response.OK(c.GetString("requestID"), map[string]any{"taskId": newID})
	c.JSON(status, body)
}

// Events GET /api/v1/tasks/:id/events?after=0 —— 增量拉取分步进度。
func (h *TaskHandler) Events(c *gin.Context) {
	id, ok := paramID(c)
	if !ok {
		status, body := response.Fail(c.GetString("requestID"), errBadParam())
		c.JSON(status, body)
		return
	}
	after, _ := strconv.Atoi(c.DefaultQuery("after", "0"))
	items, err := h.svc.Events(c.Request.Context(), id, after)
	if err != nil {
		status, body := response.Fail(c.GetString("requestID"), asErr(err))
		c.JSON(status, body)
		return
	}
	status, body := response.OK(c.GetString("requestID"), map[string]any{"items": items})
	c.JSON(status, body)
}

// SubmitDemo POST /api/v1/demo/tasks —— 仅 dev 注册。
//
// 提交一条 system.sleep 演示任务，用于验证 worker 抢占、进度上报、协作式取消
// 与「进程被 kill 后重启续跑」。生产环境该路由不注册。
func (h *TaskHandler) SubmitDemo(c *gin.Context) {
	var req struct {
		Seconds int    `json:"seconds"`
		Idem    string `json:"idem"`
		FailAt  int    `json:"failAt"`
	}
	_ = c.ShouldBindJSON(&req)
	if req.Seconds <= 0 {
		req.Seconds = 30
	}
	if req.Seconds > 600 {
		req.Seconds = 600
	}
	extra := req.Idem
	if extra == "" {
		// 演示接口默认每次提交都产生新任务，不参与业务幂等
		extra = strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	id, reused, err := h.svc.Submit(c.Request.Context(), task.Submit{
		Type:        task.TypeSleep,
		Title:       "演示任务",
		Params:      map[string]any{"seconds": req.Seconds, "failAt": req.FailAt},
		MaxAttempts: 3,
		IdemExtra:   extra,
	})
	if err != nil {
		status, body := response.Fail(c.GetString("requestID"), asErr(err))
		c.JSON(status, body)
		return
	}
	_, body := response.OK(c.GetString("requestID"), map[string]any{"taskId": id, "reused": reused})
	c.JSON(http.StatusAccepted, body)
}
