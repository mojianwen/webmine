// section_wall_http.go 断面切片墙的只读接口（PG-47 三维增强 / S2）。
//
// 权限复用 res:section:read：三维是"读"的延伸，不需要新权限码。
// 这一点很关键——新增权限码必须写进迁移显式授权，否则路由挂上去就是
// 对所有人永久 403，而报错长得像"角色配错了"（permission 只有 5 个动作能被档位展开）。
package reserve

import (
	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/platform/httpx"
)

// mountSectionWall 挂载切片墙路由（由 mountSections 调用）。
//
// 路径形状 /reserve/section-series/:id/wall 与已有的 :id/sections 同层静态段并列，
// 不会和 :id 冲突（gin 的路由树要求同一位置不能既有静态段又有通配段，
// 这里两段都是静态，安全）。
func (h *handler) mountSectionWall(g *gin.RouterGroup, mw *httpx.Middleware) {
	g.GET("/reserve/section-series/:id/wall", mw.RequirePerm("res:section:read"), h.getSectionWall) // 补 4（S2）
}

// getSectionWall GET /reserve/section-series/:id/wall
func (h *handler) getSectionWall(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	res, err := h.svc.SectionWall(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}
