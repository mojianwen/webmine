import 'vue-router'

declare module 'vue-router' {
  interface RouteMeta {
    /** 页面标题（写入 document.title 的「页名」部分） */
    title?: string
    /** 占位页说明文案 */
    description?: string
    /** 访问所需权限码；路由守卫与侧边栏共用 */
    permission?: string
    /** 公开页面（无需登录），目前只有登录页 */
    public?: boolean
    /** 设计 3.1.1 的页面编号（PG-xx） */
    pg?: string
    /** 所属里程碑（M0~M7） */
    module?: string
    /** 页面骨架：A 列表 / B 详情 / C 画布工作台 / D 向导表单 / E 报表 */
    skeleton?: string
    /** 不在 49 条清单内的辅助路由（403/404），不进菜单、不参与对账 */
    auxiliary?: boolean
  }
}
