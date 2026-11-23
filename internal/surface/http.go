// http.go 表面模型模块（M4）的接入层。
//
// 设计 7.2.6 给了 10 条接口（API-125~134），本文件实现：
//   - 第一批 6 条：DTM 列表/构网/详情/分块清单/预览/删除；
//   - 第二批（B-04）3 条：API-131 三角网法、API-132 格网法+分层、API-133 结果详情；
//   - 补 7 条设计没列的必需接口：点集 5 条、分块二进制 1 条、体积结果列表/删除 2 条。
//
// 为什么补点集与分块接口：设计把"点集"当成构网向导里的一个下拉框（PG-51 第一步
// "选点集"），但没有任何接口能创建点集；分块清单也只有元数据，没有取二进制的入口，
// 前端与三维端都拿不到三角形。不补的话 API-126 只能对既有数据构网。
//
// 为什么补体积列表/删除：srf_volume_result 没有列表接口，算完只靠 taskId 反查，
// 关掉页面就再也找不回来；删除是重算算错时的唯一纠错手段（结果表无软删列，
// 这里做硬删，分层随外键级联）。
//
// 路径冲突提醒：gin 同一 method 的路由树里，同一层级不能既有静态段又有 :param。
// 所以 tin/grid 只在 POST 树（纯静态），:id 只在 GET/DELETE 树（纯参数），
// 互不相干。往这里加接口前先想清楚落在哪棵树。
//
// 权限码沿用 0009 已有的 surface:point:* / surface:dtm:* / surface:volume:*，
// 不新增权限码——新增要改种子断言，成本远大于收益。
package surface

import (
	"errors"
	"fmt"
	"net/http"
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

		// 点集（PG-51 向导第一步；设计未列接口，见文件头说明）
		g.GET("/surface/point-sets", mw.RequirePerm("surface:point:read"), h.listPointSets)
		g.POST("/surface/point-sets/import", mw.RequirePerm("surface:point:create"), h.importPointSet)
		g.GET("/surface/point-sets/:id", mw.RequirePerm("surface:point:read"), h.getPointSet)
		g.GET("/surface/point-sets/:id/points", mw.RequirePerm("surface:point:read"), h.listPoints)
		g.DELETE("/surface/point-sets/:id", mw.RequirePerm("surface:point:delete"), h.deletePointSet)

		// DTM（API-125~128）
		g.GET("/surface/dtms", mw.RequirePerm("surface:dtm:read"), h.listDtms)
		g.POST("/surface/dtms", mw.RequirePerm("surface:dtm:run"), h.createDtm)
		g.GET("/surface/dtms/:id", mw.RequirePerm("surface:dtm:read"), h.getDtm)
		g.GET("/surface/dtms/:id/chunks", mw.RequirePerm("surface:dtm:read"), h.listChunks)
		// 三维整网：与 preview 同一 GET 树、同一 :id 段，只是末段静态名不同，不冲突。
		g.GET("/surface/dtms/:id/mesh", mw.RequirePerm("surface:dtm:read"), h.dtmMesh)

		// B-07 等高线与剖面。查询用 GET（可缓存的只读结果），导出用 POST
		// （剖面参数 6 个，塞 query string 既难读也容易被日志截断）。
		// 权限复用 surface:dtm:read：导出的就是这份 DTM 数据的另一种序列化，
		// 不是"对外发布成果"，不另开权限码（D 包只有 dtm/point/volume 三个基码）。
		g.GET("/surface/dtms/:id/contours", mw.RequirePerm("surface:dtm:read"), h.dtmContours)
		g.GET("/surface/dtms/:id/profile", mw.RequirePerm("surface:dtm:read"), h.dtmProfile)
		g.POST("/surface/dtms/:id/export/contour-dxf", mw.RequirePerm("surface:dtm:read"), h.exportContourDxf)
		g.POST("/surface/dtms/:id/export/section-dxf", mw.RequirePerm("surface:dtm:read"), h.exportSectionDxf)
		// 预览：把若干块合并成一份网格，供二维/三维快速核对（不是 API-128 的替代，
		// 分块元数据仍走 /chunks；大 DTM 请按块加载 payload）
		g.GET("/surface/dtms/:id/preview", mw.RequirePerm("surface:dtm:read"), h.previewDtm)
		g.DELETE("/surface/dtms/:id", mw.RequirePerm("surface:dtm:delete"), h.deleteDtm)

		// 分块二进制载荷（WMTIN1），前端与三维端按块加载
		g.GET("/surface/mesh-chunks/:id/payload", mw.RequirePerm("surface:dtm:read"), h.chunkPayload)

		// 体积算量（API-131 / API-132 / API-133 + 补充的列表与删除）
		g.POST("/surface/volumes/tin", mw.RequirePerm("surface:volume:run"), h.createVolumeTin)
		g.POST("/surface/volumes/grid", mw.RequirePerm("surface:volume:run"), h.createVolumeGrid)
		g.GET("/surface/volumes", mw.RequirePerm("surface:volume:read"), h.listVolumes)
		g.GET("/surface/volumes/:id", mw.RequirePerm("surface:volume:read"), h.getVolume)
		g.DELETE("/surface/volumes/:id", mw.RequirePerm("surface:volume:delete"), h.deleteVolume)

		// 土方平衡（B-05，设计未给 API）：权限码复用 surface:volume:*。
		// 为什么不新开 surface:balance:*：设计 3.4.1 的 D 包只有 dtm/point/volume
		// 三个基码，新增基码要改种子的 packBaseCount 台账（45 → 46），
		// 而"土方平衡"在业务上就是土方量计算的一个分支，用同一组权限语义更准。
		// 只给一个 POST 入口、目标模式放 body（targetMode）：求平衡与验算标高
		// 共用同一套参数与产物结构，拆成两个路径只会让前端多一个分支。
		g.POST("/surface/balances", mw.RequirePerm("surface:volume:run"), h.createBalance)
		g.GET("/surface/balances", mw.RequirePerm("surface:volume:read"), h.listBalances)
		g.GET("/surface/balances/:id", mw.RequirePerm("surface:volume:read"), h.getBalance)
		g.DELETE("/surface/balances/:id", mw.RequirePerm("surface:volume:delete"), h.deleteBalance)
	}
}

type handler struct {
	svc *Service
}

// ===== 响应小工具（与 geo/http.go 同构）=====

func (h *handler) ok(c *gin.Context, data any) {
	status, body := response.OK(c.GetString("requestID"), data)
	c.JSON(status, body)
}

func (h *handler) created(c *gin.Context, data any) {
	status, body := response.Created(c.GetString("requestID"), data)
	c.JSON(status, body)
}

// accepted 202：异步受理。extra 里的键会被并进 data，前端不必先查任务再找业务 id。
func (h *handler) accepted(c *gin.Context, taskID int64, extra map[string]any) {
	code, body := response.Accepted(c.GetString("requestID"), taskID, 1000)
	if m, ok := body.(map[string]any); ok {
		if d, ok := m["data"].(map[string]any); ok {
			for k, v := range extra {
				d[k] = v
			}
		}
	}
	c.JSON(code, body)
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

// ===== 点集 =====

// listPointSets GET /surface/point-sets?projectId=
func (h *handler) listPointSets(c *gin.Context) {
	projectID, _ := strconv.ParseInt(c.DefaultQuery("projectId", "0"), 10, 64)
	rows, err := h.svc.ListPointSets(c.Request.Context(), httpx.MineIDOf(c), projectID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, map[string]any{"items": rows})
}

// importPointSet POST /surface/point-sets/import
func (h *handler) importPointSet(c *gin.Context) {
	var in ImportRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, "请求体不是合法 JSON").Wrap(err))
		return
	}
	res, err := h.svc.ImportPointSet(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, res)
}

// getPointSet GET /surface/point-sets/:id
func (h *handler) getPointSet(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	v, err := h.svc.GetPointSet(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, v)
}

// listPoints GET /surface/point-sets/:id/points?limit=
func (h *handler) listPoints(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "2000"))
	rows, err := h.svc.ListPoints(c.Request.Context(), httpx.MineIDOf(c), id, limit)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, map[string]any{"items": rows})
}

// deletePointSet DELETE /surface/point-sets/:id
func (h *handler) deletePointSet(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	if err := h.svc.DeletePointSet(c.Request.Context(), httpx.MineIDOf(c), id); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"deleted": true})
}

// ===== DTM =====

// listDtms GET /surface/dtms?projectId=
func (h *handler) listDtms(c *gin.Context) {
	projectID, _ := strconv.ParseInt(c.DefaultQuery("projectId", "0"), 10, 64)
	rows, err := h.svc.ListDtms(c.Request.Context(), httpx.MineIDOf(c), projectID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, map[string]any{"items": rows})
}

// createDtm POST /surface/dtms（202）
func (h *handler) createDtm(c *gin.Context) {
	var in BuildRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, "请求体不是合法 JSON").Wrap(err))
		return
	}
	res, err := h.svc.BuildDtm(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.accepted(c, res.TaskID, map[string]any{"dtmId": res.DtmID, "status": res.Status})
}

// getDtm GET /surface/dtms/:id
func (h *handler) getDtm(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	v, err := h.svc.GetDtm(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, v)
}

// listChunks GET /surface/dtms/:id/chunks
func (h *handler) listChunks(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	rows, err := h.svc.ListChunks(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, map[string]any{"items": rows})
}

// previewDtm GET /surface/dtms/:id/preview
func (h *handler) previewDtm(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	v, err := h.svc.PreviewDtm(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, v)
}

// dtmMesh GET /surface/dtms/:id/mesh?maxFaces=
//
// 三维渲染用的整网（不截断）。maxFaces 只允许往小调：想"多要一点"没有意义，
// 硬上限就是服务端能安全序列化的量，前端传 1e9 也只是被夹回 maxRenderFaces。
func (h *handler) dtmMesh(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	maxFaces := 0
	if raw := strings.TrimSpace(c.Query("maxFaces")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			h.fail(c, errs.New(errs.CodeBadParam, "maxFaces 必须是正整数"))
			return
		}
		maxFaces = n
	}
	v, err := h.svc.dtmMesh(c.Request.Context(), httpx.MineIDOf(c), id, maxFaces)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, v)
}

// ===== B-07 等高线 / 剖面 =====

// dtmContours GET /surface/dtms/:id/contours?interval=5&indexEvery=5&simplifyTol=0.05
func (h *handler) dtmContours(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	q, e := bindContourQuery(c)
	if e != nil {
		h.fail(c, e)
		return
	}
	res, err := h.svc.Contours(c.Request.Context(), httpx.MineIDOf(c), id, q)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// dtmProfile GET /surface/dtms/:id/profile?x1=&y1=&x2=&y2=
func (h *handler) dtmProfile(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	q, e := bindSectionQuery(c.Query, nil)
	if e != nil {
		h.fail(c, e)
		return
	}
	prof, err := h.svc.SectionProfile(c.Request.Context(), httpx.MineIDOf(c), id, q)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, prof)
}

// exportContourDxf POST /surface/dtms/:id/export/contour-dxf
func (h *handler) exportContourDxf(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	q, e := bindContourQuery(c)
	if e != nil {
		h.fail(c, e)
		return
	}
	f, err := h.svc.ExportContoursDxf(c.Request.Context(), httpx.MineIDOf(c), id, q)
	if err != nil {
		h.fail(c, err)
		return
	}
	writeDXF(c, f)
}

// exportSectionDxf POST /surface/dtms/:id/export/section-dxf
func (h *handler) exportSectionDxf(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in SectionQuery
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, fmt.Sprintf("请求体不是合法 JSON：%v", err)))
		return
	}
	f, err := h.svc.ExportSectionDxf(c.Request.Context(), httpx.MineIDOf(c), id, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	writeDXF(c, f)
}

// writeDXF 输出 DXF 附件。
//
// 文件名按 RFC 5987 给 filename*（URL 编码）：只写裸中文会让部分浏览器整段丢弃
// Content-Disposition，用户拿到一个叫 download 的文件（同 geo 导出 xlsx 的处理）。
func writeDXF(c *gin.Context, f *ExportFile) {
	ascii := "export.dxf"
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q; filename*=UTF-8''%s",
		ascii, url.PathEscape(f.FileName)))
	c.Data(200, "image/vnd.dxf", f.Content)
}

// bindContourQuery 同时支持 query string 与 JSON body：GET 用前者，POST 导出用后者。
// 合并成一处是为了让"预览看到的"与"导出得到的"用同一套参数解析，不会一边有默认值另一边没有。
func bindContourQuery(c *gin.Context) (ContourQuery, error) {
	var q ContourQuery
	applied := false
	if c.Request.ContentLength != 0 && c.Request.Method != http.MethodGet {
		if err := c.ShouldBindJSON(&q); err == nil {
			applied = true
		}
	}
	if !applied {
		interval, e := parseF(c, "interval", "等高距", true)
		if e != nil {
			return q, e
		}
		every, e := parseInt(c, "indexEvery", "计曲线间隔", 5)
		if e != nil {
			return q, e
		}
		tol, e := parseF(c, "simplifyTol", "抽稀容差", false)
		if e != nil {
			return q, e
		}
		q = ContourQuery{Interval: interval, IndexEvery: every, SimplifyTol: tol}
	}
	return q, nil
}

func parseF(c *gin.Context, name, label string, required bool) (float64, error) {
	raw := strings.TrimSpace(c.Query(name))
	if raw == "" {
		if required {
			return 0, errs.New(errs.CodeBadParam, "缺少参数 "+name+"（"+label+"）")
		}
		return 0, nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, errs.New(errs.CodeBadParam, name+" 必须是数字")
	}
	return v, nil
}

func parseInt(c *gin.Context, name, label string, def int) (int, error) {
	raw := strings.TrimSpace(c.Query(name))
	if raw == "" {
		return def, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, errs.New(errs.CodeBadParam, name+" 必须是整数")
	}
	return v, nil
}

// bindSectionQuery 从 query 或 JSON body 取剖面参数。
func bindSectionQuery(query func(string) string, body *SectionQuery) (SectionQuery, error) {
	if body != nil {
		return *body, nil
	}
	var q SectionQuery
	for _, k := range []string{"x1", "y1", "x2", "y2"} {
		raw := strings.TrimSpace(query(k))
		if raw == "" {
			return q, errs.New(errs.CodeBadParam, "缺少参数 "+k+"（剖切线端点坐标）")
		}
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return q, errs.New(errs.CodeBadParam, k+" 必须是数字")
		}
		switch k {
		case "x1":
			q.X1 = v
		case "y1":
			q.Y1 = v
		case "x2":
			q.X2 = v
		case "y2":
			q.Y2 = v
		}
	}
	for k, dst := range map[string]*float64{"simplifyTol": &q.SimplifyTol, "gridDist": &q.GridDist, "gridElev": &q.GridElev} {
		if raw := strings.TrimSpace(query(k)); raw != "" {
			v, err := strconv.ParseFloat(raw, 64)
			if err != nil {
				return q, errs.New(errs.CodeBadParam, k+" 必须是数字")
			}
			*dst = v
		}
	}
	return q, nil
}

// deleteDtm DELETE /surface/dtms/:id
func (h *handler) deleteDtm(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	if err := h.svc.DeleteDtm(c.Request.Context(), httpx.MineIDOf(c), id); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"deleted": true})
}

// chunkPayload GET /surface/mesh-chunks/:id/payload
//
// 直接回二进制而不是 base64 JSON：一块 5 万面约 1.2 MB，base64 再涨 33%，
// 而前端拿到后是喂给 ArrayBuffer 的，中间多一层字符串解析没有意义。
// 元信息放在响应头里（X-Chunk-*），浏览器端与 curl 都能直接看到。
func (h *handler) chunkPayload(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	c1, data, err := h.svc.ChunkPayload(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="chunk-%d.wmtin"`, c1.ChunkNo))
	c.Header("X-Chunk-No", strconv.Itoa(c1.ChunkNo))
	c.Header("X-Chunk-Vertices", strconv.Itoa(c1.VertexCount))
	c.Header("X-Chunk-Faces", strconv.Itoa(c1.FaceCount))
	c.Data(200, "application/octet-stream", data)
}

// ===== 体积算量 =====

// createVolumeTin POST /surface/volumes/tin（API-131，202）
func (h *handler) createVolumeTin(c *gin.Context) {
	h.createVolume(c, VolumeMethodTin)
}

// createVolumeGrid POST /surface/volumes/grid（API-132，202；可带分层表达式）
func (h *handler) createVolumeGrid(c *gin.Context) {
	h.createVolume(c, VolumeMethodGrid)
}

func (h *handler) createVolume(c *gin.Context, method string) {
	var in VolumeRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, "请求体不是合法 JSON").Wrap(err))
		return
	}
	res, err := h.svc.StartVolume(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in, method)
	if err != nil {
		h.fail(c, err)
		return
	}
	if res.Status == "ready" {
		// 无任务服务的装配（集成测试/降级）：同步算完了，直接回 201 + 编号。
		h.created(c, res)
		return
	}
	h.accepted(c, res.TaskID, map[string]any{
		"code": res.Code, "method": res.Method, "status": res.Status,
	})
}

// listVolumes GET /surface/volumes?projectId=&limit=
func (h *handler) listVolumes(c *gin.Context) {
	projectID, _ := strconv.ParseInt(c.DefaultQuery("projectId", "0"), 10, 64)
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	rows, err := h.svc.ListVolumes(c.Request.Context(), httpx.MineIDOf(c), projectID, limit)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, map[string]any{"items": rows})
}

// getVolume GET /surface/volumes/:id（API-133）
func (h *handler) getVolume(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	v, err := h.svc.GetVolume(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, v)
}

// deleteVolume DELETE /surface/volumes/:id
func (h *handler) deleteVolume(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	if err := h.svc.DeleteVolume(c.Request.Context(), httpx.MineIDOf(c), id); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"deleted": true})
}

// ===== 土方平衡（B-05）=====

// createBalance POST /surface/balances（202）
func (h *handler) createBalance(c *gin.Context) {
	var in BalanceRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, "请求体不是合法 JSON").Wrap(err))
		return
	}
	res, err := h.svc.StartBalance(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	if res.Status == "ready" {
		// 无任务服务的装配（集成测试/降级）：同步算完了，直接回 201 + 编号。
		h.created(c, res)
		return
	}
	h.accepted(c, res.TaskID, map[string]any{
		"code": res.Code, "targetMode": res.TargetMode, "status": res.Status,
	})
}

// listBalances GET /surface/balances?projectId=&dtmId=&limit=
func (h *handler) listBalances(c *gin.Context) {
	projectID, _ := strconv.ParseInt(c.DefaultQuery("projectId", "0"), 10, 64)
	dtmID, _ := strconv.ParseInt(c.DefaultQuery("dtmId", "0"), 10, 64)
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	rows, err := h.svc.ListBalances(c.Request.Context(), httpx.MineIDOf(c), projectID, dtmID, limit)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, map[string]any{"items": rows})
}

// getBalance GET /surface/balances/:id
func (h *handler) getBalance(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	v, err := h.svc.GetBalance(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, v)
}

// deleteBalance DELETE /surface/balances/:id
func (h *handler) deleteBalance(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	if err := h.svc.DeleteBalance(c.Request.Context(), httpx.MineIDOf(c), id); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"deleted": true})
}
