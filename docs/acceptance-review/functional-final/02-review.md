# 第二阶段阶段性报告：真实入口与第八批专项

本轮不签收。PostgreSQL 16 独立新实例、空库迁移至29（dirty=false，含 0029_grade_snapshot），PostGIS、SFCGAL、btree_gist；本地 Go API 通过临时 go build -overlay 仅将监听收窄至回环地址，未改工作区源码。CLI migrate up、seed 后初始化 QA 矿山2，SQL夹具含两个年度项目、单孔及空DTM，非真实业务导入成果。首次同年同类型夹具被唯一约束拒绝，改用2025/2026。

npm.cmd --prefix web run verify 退出0，70文件768项单测、6项浏览器测试。web/e2e/project-settings.e2e.ts:3 实际登录后切换已有基准、刷新验证唯一当前，编辑映射和中段名称并刷新回读，桌面及窄屏均成立。SQL终态VD唯一当前，两项F7记录版本3，名称为窄屏写入值。F-A03、F-A04仅部分验证：未证新旧项目绑定、并发、取消和下游。

入口证据：02-宽度.json 为管理员；02-biz-宽度.json 为独立地质+测量+总工组合账号，补跑管理员403及PG32。分别登录后按路由直达、重载并取main内可见控件。!为禁用，_为无文本，dialog为见到弹窗，click仅确认点击，blocked为未完成。未核对所有菜单点击、行操作、三维拾取、表单、正常业务数据、单角色边界或完整流程。路由命中不等于功能通过。

## 1440×900
管理员50条中33条落到403；两账号合并落点匹配且主区非空 50/50（登录另计）。未命中：无。记录点击 39 次，其中见弹窗 12 次。

异常线索（含夹具条件，非确认缺陷；按对应JSON的path重载复验）:
- PG32 /geo/versions：400/api/v1/geo/datasets/2/manifest
- PG32 /geo/versions：400/api/v1/geo/datasets/2/manifest
- PG52 /surface/dtm/2：409/api/v1/surface/dtms/2/mesh

## 390×900
管理员50条中33条落到403；两账号合并落点匹配且主区非空 50/50（登录另计）。未命中：无。记录点击 39 次，其中见弹窗 12 次。

异常线索（含夹具条件，非确认缺陷；按对应JSON的path重载复验）:
- PG32 /geo/versions：400/api/v1/geo/datasets/2/manifest
- PG32 /geo/versions：400/api/v1/geo/datasets/2/manifest
- PG52 /surface/dtm/2：409/api/v1/surface/dtms/2/mesh

FF-02-01（暂P2，待复核）：在仅有直接建表夹具、未走正式版本流程的条件下，管理员打开 /geo/versions，预期显示可用版本或明确无版本，实际 manifest 请求400。定位 web/src/pages/GeoVersionPage.vue:152。须在正常导入建版后复验，不据此断言版本功能故障。

下一步逐角色按菜单进入，补齐条件控件及保存回读。未跑后端全包构建、vet、race及迁移回滚专项，留工程回归。
