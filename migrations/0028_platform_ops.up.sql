-- 0028_platform_ops 平台运维四件套（M7-2：审计检索 / 通知 / 字典 / 系统参数）
--
-- ① sys_setting 补 version：设计 7.2.1 的 API-022 要求"改参数（乐观锁 + schemaVersion 校验）"，
--    表里只有 updated_at，拿它当版本号要序列化成字符串比时间戳，还会被同一微秒的两次写撞穿。
--    补一列 integer 与其它 79 张表统一。
-- ② 审计索引三件：设计 11.2「索引策略」明确 idx_audit_mine_time (mine_id, created_at DESC)
--    + 分区裁剪，按对象检索再加 (object_type, object_id)。0008 只建了分区函数，索引一直缺，
--    审计表现在是 21 行看不出差别，等客户攒到设计预估的 1000 万行就是全表扫。
--    在分区表上 CREATE INDEX 会自动应用到每个分区（PG 11+），不必逐个分区建。
-- ③ 补两个权限码：设计 3.4.1 的 API-018/019 用 platform:notice:read、API-020 用 platform:dict:read，
--    0009 的种子清单里这两条**根本不存在**（当时平台段只写了 dashboard/task/user/role/audit/setting/mine）。
--    不补就是"挂上路由即对所有人永久 403"——和 0026/0027 的 export 码同一类坑，
--    区别只是那两个是"四档展开盖不住"，这两个是"码本身没种"。
--
-- 授给谁：通知与字典是**每个人每天都要用的基础只读**，不属于任何业务包，
-- 因此六个角色全给。不给 R-IMP（实施）之外的任何角色留缺口：
-- 现场实施人员看不到通知，就等于任务跑完没人知道。

ALTER TABLE sys_setting ADD COLUMN version integer NOT NULL DEFAULT 1;

COMMENT ON COLUMN sys_setting.version IS '乐观锁版本号（API-022 改参数时校验，冲突回 10005）';

CREATE INDEX IF NOT EXISTS idx_audit_mine_time
    ON sys_audit_log (mine_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_audit_object
    ON sys_audit_log (object_type, object_id);

CREATE INDEX IF NOT EXISTS idx_audit_user_time
    ON sys_audit_log (user_id, created_at DESC);

INSERT INTO sys_role_permission (role_id, perm_code)
SELECT r.id, x.code
FROM sys_role r
CROSS JOIN (VALUES ('platform:notice:read'), ('platform:dict:read')) AS x(code)
ON CONFLICT DO NOTHING;

-- ④ 把 platform:audit:read 从"P 包基础只读"里摘出来，只留 R-ADM / R-CHIEF。
--
-- 0009 把 audit:read 写进了 perms(P) 清单，于是 P=R 档展开时把它授给了**所有角色**。
-- 之前没暴露是因为根本没有审计查询接口——码有了也没地方用。M7-2 一挂上路由，
-- 冒烟立刻发现 qa_geo（R-GEO）能读到全矿的变更记录。
--
-- 设计 3.4.1 的权限码清单写得很明确：platform:audit:read → R-ADM、R-CHIEF。
-- 审计的内容是"谁改了谁的账号、谁审批了什么"，它不是每个人都该看的运营数据。
--
-- 注意这只影响 platform:audit，不是把整个 P 包拆开：setting:read / task:read / user:read
-- 仍然全员可读（要查"这个人是谁"、要看自己的任务），写操作仍只在 R-ADM。
--
-- 先删干净"档位展开出来的动作码"：0009 在 P=C 档下给 R-ADM 展开出了
-- platform:audit:create/update/delete/run —— 审计只有"查"这一个动作，
-- 那四个码既没有接口也没有语义，留着会让权限矩阵显示"可编辑审计"。
DELETE FROM sys_role_permission
WHERE perm_code LIKE 'platform:audit:%'
  AND perm_code <> 'platform:audit:read';

DELETE FROM sys_role_permission
WHERE perm_code = 'platform:audit:read'
  AND role_id NOT IN (SELECT id FROM sys_role WHERE code IN ('R-ADM', 'R-CHIEF'));

