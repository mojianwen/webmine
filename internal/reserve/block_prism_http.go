// block_prism_http.go 块段棱柱的三维取数入口（PG-43 三维增强 / S3）。
//
// 一条只读路由：GET /reserve/blocks/prisms?projectId=N
//
// 路径形状要小心：/reserve/blocks 下面已经挂了 divide / calc / merge / split 四个
// 静态段，再在同一位置挂通配段 :id 会让 gin 注册时直接 panic（矿段那边踩过，
// 见 http.go 文件头）。这里用的是又一个静态段 prisms，安全；反过来说，
// **永远不要**在 /reserve/blocks 下挂 :id —— 需要 id 就放 body 或换路径形状。
package reserve

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/platform/httpx"
)

// mountBlockPrisms 挂块段棱柱路由（由 mountBlocks 调用）。
func (h *handler) mountBlockPrisms(g *gin.RouterGroup, mw *httpx.Middleware) {
	g.GET("/reserve/blocks/prisms", mw.RequirePerm("res:block:read"), h.getBlockPrisms)
}

// getBlockPrisms GET /reserve/blocks/prisms?projectId=N（S3：一次取整项目块段体）。
func (h *handler) getBlockPrisms(c *gin.Context) {
	projectID, _ := strconv.ParseInt(c.DefaultQuery("projectId", "0"), 10, 64)
	res, err := h.svc.BlockPrisms(c.Request.Context(), httpx.MineIDOf(c), projectID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}
