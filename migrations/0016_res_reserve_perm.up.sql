-- 0016_res_reserve_perm
-- 问题：API-121（提交审批）与 API-123（发布）在设计 7.2.5 里各有一个独立权限码
--       res:reserve:submit 与 res:reserve:publish，但 0009 的种子是**按档位机械展开**的：
--       actions 只有 read/create/update/delete/run/approve 六个动作，
--       升不出 submit 与 publish。结果就是这两条路由一旦挂上 RequirePerm 就永久 403，
--       无论给谁、给哪个角色都点不动——而且报错是"无权限"，会被当成"角色配错了"排查半天。
-- 处理：补两条权限码到角色。
--       提交 = 写动作，给 R-GEO（地质技术员，C 包写档）；
--       发布 = 终审动作，给 R-CHIEF（总工程师，C 包审批档，与 res:reserve:approve 同持）。
-- 注意：sys_role_permission.perm_code 没有外键指向权限清单（只有格式 CHECK），
--       所以这里只插授权行即可生效；不要误以为漏了 sys_permission 的插入。
-- 幂等：两处都 ON CONFLICT DO NOTHING，可重复执行。

BEGIN;

INSERT INTO sys_role_permission (role_id, perm_code)
SELECT r.id, 'res:reserve:submit'
FROM sys_role r
WHERE r.code IN ('R-GEO')
ON CONFLICT DO NOTHING;

INSERT INTO sys_role_permission (role_id, perm_code)
SELECT r.id, 'res:reserve:publish'
FROM sys_role r
WHERE r.code IN ('R-CHIEF')
ON CONFLICT DO NOTHING;

COMMIT;
