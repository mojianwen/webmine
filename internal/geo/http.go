// http.go 地质数据模块（M2）的接入层。
//
// 主线1 覆盖 PG-20（钻孔库总览）、PG-21（建库与字段映射）、PG-22（单孔详情）。
// 路由挂到 MinedGroup（已鉴权 + 已绑矿），权限码与设计 3.1.1 路由表对齐。
package geo

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/kernel/response"
	"github.com/daoyuntech/webmine/internal/platform/httpx"
)

// Mount 返回路由注册钩子。
func Mount(svc *Service) httpx.MountFunc {
	h := &handler{svc: svc}
	return func(r *gin.Engine, mw *httpx.Middleware) {
		g := mw.MinedGroup(r)

		// 钻孔库总览（PG-20）
		g.GET("/geo/holes", mw.RequirePerm("geo:hole:read"), h.listHoles)
		g.GET("/geo/holes/:id", mw.RequirePerm("geo:hole:read"), h.getHole)
		g.GET("/geo/holes/:id/trajectory", mw.RequirePerm("geo:hole:read"), h.getHoleTrajectory)
		g.POST("/geo/holes", mw.RequirePerm("geo:hole:create"), h.upsertHole)

		// 数据集（PG-21 建库）
		g.GET("/geo/datasets", mw.RequirePerm("geo:hole:read"), h.listDatasets)
		g.POST("/geo/datasets", mw.RequirePerm("geo:mapping:update"), h.createDataset)
		// 补全岩性代号（数据清理）：岩性段按描述归一 + 样品按重叠最长回填。
		// 权限复用 geo:sample:update——改的是样品/分层的字段，不新增权限码
		// （geo 资源清单固定 11 个，新增要动 0009 的种子断言，成本远大于收益）。
		g.POST("/geo/datasets/:id/lith-backfill", mw.RequirePerm("geo:sample:update"), h.backfillLith)
		// 补推算测斜（数据完善）：按实测孔形为缺测斜的孔补孔中/孔底点，标记 estimated。
		// 权限复用 geo:hole:update——改的是测斜（孔的子表），不新增权限码。
		g.POST("/geo/datasets/:id/survey-infer", mw.RequirePerm("geo:hole:update"), h.inferSurveys)

		// 字段映射（PG-21）
		g.GET("/geo/field-mappings", mw.RequirePerm("geo:mapping:read"), h.listMappings)
		g.POST("/geo/field-mappings", mw.RequirePerm("geo:mapping:update"), h.createMapping)
		g.PUT("/geo/field-mappings/:id", mw.RequirePerm("geo:mapping:update"), h.updateMapping)

		// 批量导入（PG-23/30/31：Excel/CAD/CASS，F-B07/F-B15/F-B16）
		// 权限码与前端路由 routes.ts 对齐：写用 geo:import:run，读用 geo:import:read。
		g.POST("/geo/imports", mw.RequirePerm("geo:import:run"), h.createImport)
		g.GET("/geo/imports", mw.RequirePerm("geo:import:read"), h.listImports)
		g.GET("/geo/imports/:id", mw.RequirePerm("geo:import:read"), h.getImport)
		g.POST("/geo/imports/:id/transform-confirm", mw.RequirePerm("geo:import:run"), h.confirmTransform)

		// Excel 结构探测与工作簿一键导入。
		// 刻意不挂在 /geo/imports/ 下：那里第二段已被 :id 占用，再挂字面量段 gin 注册即 panic。
		g.POST("/geo/excel/inspect", mw.RequirePerm("geo:import:read"), h.inspectExcel)
		g.POST("/geo/excel/workbook", mw.RequirePerm("geo:import:run"), h.importWorkbook)

		// ===== 主线3：治理与统计（PG-24~29）=====

		// 数据体检（PG-24，F-B09）
		g.POST("/geo/checks", mw.RequirePerm("geo:check:run"), h.runCheck)
		g.GET("/geo/checks", mw.RequirePerm("geo:check:read"), h.listChecks)
		g.GET("/geo/checks/:id", mw.RequirePerm("geo:check:read"), h.getCheck)
		g.POST("/geo/check-issues/:id/ignore", mw.RequirePerm("geo:check:update"), h.ignoreIssue)

		// 特高品位（PG-25，F-B10）
		g.GET("/geo/topgrade-schemes", mw.RequirePerm("geo:topgrade:read"), h.listTopgradeSchemes)
		g.POST("/geo/topgrade-schemes", mw.RequirePerm("geo:topgrade:run"), h.createTopgradeScheme)
		g.POST("/geo/topgrade-schemes/:id/preview", mw.RequirePerm("geo:topgrade:run"), h.previewTopgrade)
		g.POST("/geo/topgrade-schemes/:id/apply", mw.RequirePerm("geo:topgrade:run"), h.applyTopgrade)

		// 组合样（PG-28，F-B13）
		g.GET("/geo/composite-schemes", mw.RequirePerm("geo:composite:read"), h.listCompositeSchemes)
		g.POST("/geo/composite-schemes", mw.RequirePerm("geo:composite:run"), h.createCompositeScheme)
		g.POST("/geo/composite-schemes/:id/run", mw.RequirePerm("geo:composite:run"), h.runComposite)
		g.GET("/geo/composite-samples", mw.RequirePerm("geo:composite:read"), h.listCompositeSamples)

		// 统计（PG-26/27，F-B11/F-B12）
		g.POST("/geo/stats", mw.RequirePerm("geo:stat:run"), h.runStats)
		g.GET("/geo/stats", mw.RequirePerm("geo:stat:read"), h.listStats)

		// 质量报告（PG-29，F-B14）
		g.POST("/geo/quality-reports", mw.RequirePerm("geo:quality:run"), h.runQuality)
		g.GET("/geo/quality-reports", mw.RequirePerm("geo:quality:read"), h.listQuality)
		g.GET("/geo/quality-reports/:id", mw.RequirePerm("geo:quality:read"), h.getQuality)

		// ===== 主线4：版本对比/回滚/锁定 + 导出（PG-32，F-B17/F-B18）=====

		// 数据集版本（PG-32）
		g.GET("/geo/versions", mw.RequirePerm("geo:version:read"), h.listVersions)
		g.POST("/geo/versions", mw.RequirePerm("geo:version:create"), h.createVersion)
		// 版本对比：按 change_seq 重放 delta（API-067 前置；from 省略 = 从空基线看全量）
		g.GET("/geo/versions/diff", mw.RequirePerm("geo:version:read"), h.diffVersions)
		// 回滚：生成新版本、不删历史（API-067）
		g.POST("/geo/versions/:id/rollback", mw.RequirePerm("geo:version:create"), h.rollbackVersion)
		// 锁定：锁定后禁止写入，也不能再作为回滚目标（EX-21）
		g.POST("/geo/versions/:id/lock", mw.RequirePerm("geo:version:update"), h.lockVersion)
		// 计算输入凭据（API-064）：算量/统计提交前先拿它，溯源链才说得清"哪一版算的"
		g.GET("/geo/datasets/:id/manifest", mw.RequirePerm("geo:version:read"), h.datasetManifest)
		// 数据导出/反向导出（API-096，F-B18）：一期同步返回 xlsx
		g.POST("/geo/exports", mw.RequirePerm("geo:export:run"), h.createExport)
	}
}

type handler struct {
	svc *Service
}

// ===== 响应小工具（与 project/http.go 同构）=====

func (h *handler) ok(c *gin.Context, data any) {
	status, body := response.OK(c.GetString("requestID"), data)
	c.JSON(status, body)
}

func (h *handler) created(c *gin.Context, data any) {
	status, body := response.Created(c.GetString("requestID"), data)
	c.JSON(status, body)
}

func (h *handler) fail(c *gin.Context, err error) {
	var e *errs.Error
	switch {
	case errors.As(err, &e):
	case errors.Is(err, ErrNotFound):
		e = errs.New(errs.CodeBadParam, "记录不存在或不属于该矿山")
	default:
		e = errs.New(errs.CodeInternal, "服务器内部错误")
		e.Details = err.Error()
	}
	status, body := response.Fail(c.GetString("requestID"), e)
	c.JSON(status, body)
}

func (h *handler) bindID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		h.fail(c, errs.New(errs.CodeBadParam, "路径参数 id 必须是正整数"))
		return 0, false
	}
	return id, true
}

// decodeContent 解码 base64 文件内容（空串返回空切片）。
func decodeContent(b64 string) ([]byte, error) {
	if b64 == "" {
		return nil, nil
	}
	return base64.StdEncoding.DecodeString(b64)
}

// ===== 钻孔 =====

// listHoles GET /geo/holes（PG-20）。
func (h *handler) listHoles(c *gin.Context) {
	datasetID, _ := strconv.ParseInt(c.DefaultQuery("datasetId", "0"), 10, 64)
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	q := HoleQuery{
		DatasetID: datasetID,
		Keyword:   c.Query("keyword"),
		Page:      page,
		Size:      size,
	}
	pg, err := h.svc.ListHoles(c.Request.Context(), httpx.MineIDOf(c), q)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, pg)
}

// getHole GET /geo/holes/:id（PG-22 单孔详情，五表聚合）。
func (h *handler) getHole(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	d, err := h.svc.GetHoleDetail(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, d)
}

// inferSurveys POST /geo/datasets/:id/survey-infer（补推算测斜，干跑默认）。
//
// 请求体可省略：空体等价于 {"dryRun": true}。
func (h *handler) inferSurveys(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in SurveyInferRequest
	if err := c.ShouldBindJSON(&in); err != nil && !errors.Is(err, io.EOF) {
		h.fail(c, errs.New(errs.CodeBadParam, fmt.Sprintf("请求体不是合法 JSON：%v", err)))
		return
	}
	res, err := h.svc.InferSurveys(c.Request.Context(), httpx.MineIDOf(c), id, httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// getHoleTrajectory GET /geo/holes/:id/trajectory（ALG-05 最小曲率轨迹）。
func (h *handler) getHoleTrajectory(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	res, err := h.svc.Trajectory(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// upsertHole POST /geo/holes（F-B08 单孔录入/编辑）。
func (h *handler) upsertHole(c *gin.Context) {
	var in HoleUpsert
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, fmt.Sprintf("请求体不是合法 JSON：%v", err)))
		return
	}
	res, err := h.svc.UpsertHole(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, res)
}

// ===== 数据集 =====

// listDatasets GET /geo/datasets。
func (h *handler) listDatasets(c *gin.Context) {
	items, err := h.svc.ListDatasets(c.Request.Context(), httpx.MineIDOf(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": items})
}

// createDataset POST /geo/datasets（F-B01 建库）。
func (h *handler) createDataset(c *gin.Context) {
	var in DatasetCreate
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, fmt.Sprintf("请求体不是合法 JSON：%v", err)))
		return
	}
	d, err := h.svc.CreateDataset(c.Request.Context(), httpx.MineIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, d)
}

// backfillLith POST /geo/datasets/:id/lith-backfill（补全岩性代号，干跑默认）。
//
// 请求体可省略：空体等价于 {"dryRun": true}，方便先用 curl 看一眼会改多少。
func (h *handler) backfillLith(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in LithBackfillRequest
	if err := c.ShouldBindJSON(&in); err != nil && !errors.Is(err, io.EOF) {
		h.fail(c, errs.New(errs.CodeBadParam, fmt.Sprintf("请求体不是合法 JSON：%v", err)))
		return
	}
	res, err := h.svc.BackfillLith(c.Request.Context(), httpx.MineIDOf(c), id, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// ===== 字段映射 =====

// listMappings GET /geo/field-mappings。
func (h *handler) listMappings(c *gin.Context) {
	items, err := h.svc.ListMappings(c.Request.Context(), httpx.MineIDOf(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": items})
}

// createMapping POST /geo/field-mappings（F-B01）。
func (h *handler) createMapping(c *gin.Context) {
	var in MappingCreate
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, fmt.Sprintf("请求体不是合法 JSON：%v", err)))
		return
	}
	m, err := h.svc.CreateMapping(c.Request.Context(), httpx.MineIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, m)
}

// updateMapping PUT /geo/field-mappings/:id（F-B01：改映射方案）。
func (h *handler) updateMapping(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in MappingUpdate
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, fmt.Sprintf("请求体不是合法 JSON：%v", err)))
		return
	}
	m, err := h.svc.UpdateMapping(c.Request.Context(), httpx.MineIDOf(c), id, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, m)
}

// ===== 批量导入（PG-23：F-B07/F-B15/F-B16）=====

// importCreateReq 导入请求（Content 用 base64 文本承载，避免 multipart 复杂度）。
type importCreateReq struct {
	DatasetID int64        `json:"datasetId"`
	MappingID *int64       `json:"mappingId"`
	TableType string       `json:"tableType"`
	Source    ImportSource `json:"source"`
	AllowSkip bool         `json:"allowSkip"`
	FileName  string       `json:"fileName"`
	// SheetName 多页签时指定导哪个页签；漏了这个字段，前端选页签就是摆设
	// （服务层 SheetByName 早已支持，只在 HTTP 边界被静默丢弃，永远只导第一页）。
	SheetName   string            `json:"sheetName"`
	ContentB64  string            `json:"contentB64"`  // 文件内容 base64
	ContentText string            `json:"contentText"` // 纯文本源（CAD/CASS）
	Mapping     map[string]string `json:"mapping"`
}

// createImport POST /geo/imports（统一导入入口）。
func (h *handler) createImport(c *gin.Context) {
	var in importCreateReq
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, fmt.Sprintf("请求体不是合法 JSON：%v", err)))
		return
	}

	content, err := decodeContent(in.ContentB64)
	if err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, "文件内容 base64 解码失败"))
		return
	}

	res, err := h.svc.Import(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), ImportRequest{
		DatasetID:   in.DatasetID,
		MappingID:   in.MappingID,
		TableType:   in.TableType,
		Source:      in.Source,
		AllowSkip:   in.AllowSkip,
		FileName:    in.FileName,
		SheetName:   in.SheetName,
		Content:     content,
		ContentText: in.ContentText,
		Mapping:     in.Mapping,
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, res)
}

// excelFileReq Excel 类请求的公共载荷（base64 承载，避免 multipart）。
type excelFileReq struct {
	FileName    string `json:"fileName"`
	ContentB64  string `json:"contentB64"`
	ContentText string `json:"contentText"`
}

// inspectExcel POST /geo/excel/inspect（导入向导第一步：列出页签与推荐目标表）。
func (h *handler) inspectExcel(c *gin.Context) {
	var in excelFileReq
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, fmt.Sprintf("请求体不是合法 JSON：%v", err)))
		return
	}
	content, err := decodeContent(in.ContentB64)
	if err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, "文件内容 base64 解码失败"))
		return
	}
	if len(content) == 0 && in.ContentText != "" {
		content = []byte(in.ContentText)
	}
	res, err := h.svc.InspectImportFile(content)
	if err != nil {
		h.fail(c, errs.New(errs.CodeImportUnsup, err.Error()))
		return
	}
	h.ok(c, res)
}

// importWorkbookReq 工作簿一键导入请求。
type importWorkbookReq struct {
	DatasetID   int64                        `json:"datasetId"`
	AllowSkip   bool                         `json:"allowSkip"`
	FileName    string                       `json:"fileName"`
	ContentB64  string                       `json:"contentB64"`
	ContentText string                       `json:"contentText"`
	SheetTypes  map[string]string            `json:"sheetTypes"`
	Mappings    map[string]map[string]string `json:"mappings"`
}

// importWorkbook POST /geo/excel/workbook（按页签自动识别并逐表导入）。
func (h *handler) importWorkbook(c *gin.Context) {
	var in importWorkbookReq
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, fmt.Sprintf("请求体不是合法 JSON：%v", err)))
		return
	}
	content, err := decodeContent(in.ContentB64)
	if err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, "文件内容 base64 解码失败"))
		return
	}
	res, err := h.svc.ImportWorkbook(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), WorkbookImportRequest{
		DatasetID:   in.DatasetID,
		AllowSkip:   in.AllowSkip,
		FileName:    in.FileName,
		Content:     content,
		ContentText: in.ContentText,
		SheetTypes:  in.SheetTypes,
		Mappings:    in.Mappings,
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, res)
}

// listImports GET /geo/imports（导入批次列表）。
func (h *handler) listImports(c *gin.Context) {
	datasetID, _ := strconv.ParseInt(c.DefaultQuery("datasetId", "0"), 10, 64)
	items, err := h.svc.ListImportBatches(c.Request.Context(), httpx.MineIDOf(c), datasetID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": items})
}

// getImport GET /geo/imports/:id（批次详情）。
func (h *handler) getImport(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	batch, err := h.svc.repo.ImportBatchGet(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, batch)
}

// confirmTransform POST /geo/imports/:id/transform-confirm（BR-06 坐标转换确认）。
func (h *handler) confirmTransform(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in TransformConfirm
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, fmt.Sprintf("请求体不是合法 JSON：%v", err)))
		return
	}
	in.BatchID = id
	if err := h.svc.ConfirmTransform(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"confirmed": in.Confirmed})
}

// ===== 主线3：数据体检（PG-24，F-B09）=====

// runCheck POST /geo/checks（执行体检）。
func (h *handler) runCheck(c *gin.Context) {
	var in CheckRun
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, fmt.Sprintf("请求体不是合法 JSON：%v", err)))
		return
	}
	res, err := h.svc.RunCheck(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, res)
}

// listChecks GET /geo/checks（体检批次列表）。
func (h *handler) listChecks(c *gin.Context) {
	datasetID, _ := strconv.ParseInt(c.DefaultQuery("datasetId", "0"), 10, 64)
	items, err := h.svc.ListCheckBatches(c.Request.Context(), httpx.MineIDOf(c), datasetID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": items})
}

// getCheck GET /geo/checks/:id（问题清单，可按级别过滤）。
func (h *handler) getCheck(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	d, err := h.svc.GetCheckBatch(c.Request.Context(), httpx.MineIDOf(c), id, c.Query("level"))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, d)
}

// ignoreIssue POST /geo/check-issues/:id/ignore（忽略问题，理由必填）。
func (h *handler) ignoreIssue(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, fmt.Sprintf("请求体不是合法 JSON：%v", err)))
		return
	}
	if err := h.svc.IgnoreIssue(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), id, in.Reason); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"ignored": true})
}

// ===== 主线3：特高品位（PG-25，F-B10）=====

// listTopgradeSchemes GET /geo/topgrade-schemes。
func (h *handler) listTopgradeSchemes(c *gin.Context) {
	datasetID, _ := strconv.ParseInt(c.DefaultQuery("datasetId", "0"), 10, 64)
	items, err := h.svc.ListTopgradeSchemes(c.Request.Context(), httpx.MineIDOf(c), datasetID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": items})
}

// createTopgradeScheme POST /geo/topgrade-schemes。
func (h *handler) createTopgradeScheme(c *gin.Context) {
	var in TopgradeSchemeCreate
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, fmt.Sprintf("请求体不是合法 JSON：%v", err)))
		return
	}
	s, err := h.svc.CreateTopgradeScheme(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, s)
}

// previewTopgrade POST /geo/topgrade-schemes/:id/preview（预演，不写库）。
func (h *handler) previewTopgrade(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	res, err := h.svc.TopgradePreview(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// applyTopgrade POST /geo/topgrade-schemes/:id/apply（应用，落新版本）。
func (h *handler) applyTopgrade(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	res, err := h.svc.ApplyTopgrade(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, res)
}

// ===== 主线3：组合样（PG-28，F-B13）=====

// listCompositeSchemes GET /geo/composite-schemes。
func (h *handler) listCompositeSchemes(c *gin.Context) {
	datasetID, _ := strconv.ParseInt(c.DefaultQuery("datasetId", "0"), 10, 64)
	items, err := h.svc.ListCompositeSchemes(c.Request.Context(), httpx.MineIDOf(c), datasetID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": items})
}

// createCompositeScheme POST /geo/composite-schemes。
func (h *handler) createCompositeScheme(c *gin.Context) {
	var in CompositeSchemeCreate
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, fmt.Sprintf("请求体不是合法 JSON：%v", err)))
		return
	}
	s, err := h.svc.CreateCompositeScheme(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, s)
}

// runComposite POST /geo/composite-schemes/:id/run。
func (h *handler) runComposite(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	res, err := h.svc.RunComposite(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, res)
}

// listCompositeSamples GET /geo/composite-samples?schemeId=&holeId=。
func (h *handler) listCompositeSamples(c *gin.Context) {
	schemeID, _ := strconv.ParseInt(c.DefaultQuery("schemeId", "0"), 10, 64)
	holeID, _ := strconv.ParseInt(c.DefaultQuery("holeId", "0"), 10, 64)
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "500"))
	if schemeID <= 0 {
		h.fail(c, errs.New(errs.CodeBadParam, "schemeId 必填"))
		return
	}
	items, err := h.svc.ListCompositeSamples(c.Request.Context(), httpx.MineIDOf(c), schemeID, holeID, limit)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": items})
}

// ===== 主线3：统计（PG-26/27，F-B11/F-B12）=====

// runStats POST /geo/stats。
func (h *handler) runStats(c *gin.Context) {
	var in StatRun
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, fmt.Sprintf("请求体不是合法 JSON：%v", err)))
		return
	}
	res, err := h.svc.RunStats(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// listStats GET /geo/stats?datasetId=&statType=。
func (h *handler) listStats(c *gin.Context) {
	datasetID, _ := strconv.ParseInt(c.DefaultQuery("datasetId", "0"), 10, 64)
	if datasetID <= 0 {
		h.fail(c, errs.New(errs.CodeBadParam, "datasetId 必填"))
		return
	}
	items, err := h.svc.ListStats(c.Request.Context(), httpx.MineIDOf(c), datasetID, c.DefaultQuery("statType", "basic"))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": items})
}

// ===== 主线3：质量报告（PG-29，F-B14）=====

// runQuality POST /geo/quality-reports。
func (h *handler) runQuality(c *gin.Context) {
	var in struct {
		DatasetID int64 `json:"datasetId"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, fmt.Sprintf("请求体不是合法 JSON：%v", err)))
		return
	}
	res, err := h.svc.RunQualityReport(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in.DatasetID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, res)
}

// listQuality GET /geo/quality-reports?datasetId=。
func (h *handler) listQuality(c *gin.Context) {
	datasetID, _ := strconv.ParseInt(c.DefaultQuery("datasetId", "0"), 10, 64)
	if datasetID <= 0 {
		h.fail(c, errs.New(errs.CodeBadParam, "datasetId 必填"))
		return
	}
	items, err := h.svc.ListQualityReports(c.Request.Context(), httpx.MineIDOf(c), datasetID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": items})
}

// getQuality GET /geo/quality-reports/:id。
func (h *handler) getQuality(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	d, err := h.svc.GetQualityReport(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, d)
}

// ===== 主线3/4：数据集版本（PG-32，F-B17 子集）=====

// listVersions GET /geo/versions?datasetId=。
func (h *handler) listVersions(c *gin.Context) {
	datasetID, _ := strconv.ParseInt(c.DefaultQuery("datasetId", "0"), 10, 64)
	if datasetID <= 0 {
		h.fail(c, errs.New(errs.CodeBadParam, "datasetId 必填"))
		return
	}
	items, err := h.svc.ListVersions(c.Request.Context(), httpx.MineIDOf(c), datasetID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": items})
}

// createVersion POST /geo/versions（提交新版本）。
func (h *handler) createVersion(c *gin.Context) {
	var in VersionCreate
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, fmt.Sprintf("请求体不是合法 JSON：%v", err)))
		return
	}
	v, err := h.svc.CreateVersion(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, v)
}

// ===== 主线4 handler =====

// diffVersions GET /geo/versions/diff?datasetId=&from=&to=
func (h *handler) diffVersions(c *gin.Context) {
	datasetID, _ := strconv.ParseInt(c.DefaultQuery("datasetId", "0"), 10, 64)
	if datasetID <= 0 {
		h.fail(c, errs.New(errs.CodeBadParam, "datasetId 必填"))
		return
	}
	from, _ := strconv.ParseInt(c.DefaultQuery("from", "0"), 10, 64)
	to, _ := strconv.ParseInt(c.DefaultQuery("to", "0"), 10, 64)
	diff, err := h.svc.DiffVersions(c.Request.Context(), httpx.MineIDOf(c), datasetID, from, to)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, diff)
}

// rollbackVersion POST /geo/versions/:id/rollback
func (h *handler) rollbackVersion(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		h.fail(c, errs.New(errs.CodeBadParam, "版本 ID 不合法"))
		return
	}
	var in struct {
		Note string `json:"note"`
	}
	if bErr := c.ShouldBindJSON(&in); bErr != nil {
		h.fail(c, errs.New(errs.CodeBadParam, fmt.Sprintf("请求体不是合法 JSON：%v", bErr)))
		return
	}
	res, err := h.svc.RollbackVersion(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), id, in.Note)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, res)
}

// lockVersion POST /geo/versions/:id/lock
func (h *handler) lockVersion(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		h.fail(c, errs.New(errs.CodeBadParam, "版本 ID 不合法"))
		return
	}
	v, err := h.svc.LockVersion(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, v)
}

// datasetManifest GET /geo/datasets/:id/manifest?versionId=
func (h *handler) datasetManifest(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		h.fail(c, errs.New(errs.CodeBadParam, "数据集 ID 不合法"))
		return
	}
	versionID, _ := strconv.ParseInt(c.DefaultQuery("versionId", "0"), 10, 64)
	m, err := h.svc.DatasetManifest(c.Request.Context(), httpx.MineIDOf(c), id, versionID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, m)
}

// createExport POST /geo/exports（同步返回 xlsx）
func (h *handler) createExport(c *gin.Context) {
	var in ExportRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, fmt.Sprintf("请求体不是合法 JSON：%v", err)))
		return
	}
	res, err := h.svc.ExportDataset(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	// 文件名可能含中文：按 RFC 5987 给 filename*（URL 编码），同时留 ASCII 兜底，
	// 只写裸中文会让部分浏览器直接丢掉整个头，变成下载一个叫 download 的文件。
	ascii := "export.xlsx"
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q; filename*=UTF-8''%s",
		ascii, url.PathEscape(res.FileName)))
	c.Header("X-Export-Tables", strings.Join(res.Tables, ","))
	c.Data(200, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", res.Content)
}
