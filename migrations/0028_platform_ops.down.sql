-- 0028 回滚：摘权限码、删索引、删 version 列。
--
-- 顺序有讲究：先删列再删索引会失败（索引不依赖 version，但 DROP COLUMN 要先确认没有表达式索引），
-- 这里索引建在 audit 表上、version 在 setting 表上，互不相干，顺序其实随意；
-- 写成"先索引后列"只是让回滚日志读起来和 up 相反。
DROP INDEX IF EXISTS idx_audit_user_time;
DROP INDEX IF EXISTS idx_audit_object;
DROP INDEX IF EXISTS idx_audit_mine_time;

ALTER TABLE sys_setting DROP COLUMN IF EXISTS version;

DELETE FROM sys_role_permission
WHERE perm_code IN ('platform:notice:read', 'platform:dict:read');

-- ④ 的逆向：把 audit 的四档动作码还给 R-ADM，read 还给所有角色
-- （回到 0009 的"P 包基础只读 + C 档展开"状态）。
-- 回滚后行为与 0009 一致：谁都能进审计页，R-ADM 还多了四个没人用的动作码。
-- 这不是"更好"，只是回到上一版。
INSERT INTO sys_role_permission (role_id, perm_code)
SELECT r.id, 'platform:audit:read'
FROM sys_role r
ON CONFLICT DO NOTHING;

INSERT INTO sys_role_permission (role_id, perm_code)
SELECT r.id, 'platform:audit:' || a.action
FROM sys_role r
CROSS JOIN (VALUES ('create'), ('update'), ('delete'), ('run')) AS a(action)
WHERE r.code = 'R-ADM'
ON CONFLICT DO NOTHING;
