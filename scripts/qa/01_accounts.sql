-- ============================================================================
-- 业务测试账号（QA）——幂等
--
-- 为什么用 SQL 而不走接口：设计里「用户管理」页（PG-48/49）还没有实现，
-- 后端也没有 /users 接口，账号只能直接落库。
--
-- 登录密码统一继承 admin 的哈希（admin 的登录密码默认 Admin@123456），改过 admin 密码时随之改变。
-- 跑法（注意 PGPASSWORD 是**数据库** postgres 用户的密码，不是登录密码，本机为 123456；
--   旧文档里写的 123456 是登录密码的一部分，拿它连库会认证失败）：
--   $env:PGPASSWORD='123456'; $env:PGCLIENTENCODING='UTF8'
--   psql -h localhost -U postgres -d webmine -f scripts/qa/01_accounts.sql
-- ============================================================================

\set ON_ERROR_STOP on

BEGIN;

-- 1) 五个测试账号：地质（写）/ 总工（审批+发布）/ 测量（无储量权限）/ 矿长（只读）/ 实施
WITH admin AS (
    SELECT tenant_id, password_hash FROM sys_user
    WHERE username = 'admin' AND deleted_at IS NULL
), seed(u, n, r) AS (
    VALUES
        ('qa_geo',   'QA 地质技术员', 'R-GEO'),
        ('qa_chief', 'QA 总工程师',   'R-CHIEF'),
        ('qa_sur',   'QA 测量技术员', 'R-SUR'),
        ('qa_mgr',   'QA 矿长',       'R-MGR'),
        ('qa_imp',   'QA 实施工程师', 'R-IMP')
)
INSERT INTO sys_user (tenant_id, username, display_name, password_hash,
                      token_version, password_changed_at, must_change_password,
                      is_active, version, created_at, updated_at)
SELECT a.tenant_id, s.u, s.n, a.password_hash,
       1, now() - interval '1 day', false, true, 1, now(), now()
FROM seed s CROSS JOIN admin a
WHERE NOT EXISTS (
    SELECT 1 FROM sys_user x
    WHERE x.tenant_id = a.tenant_id AND x.username = s.u AND x.deleted_at IS NULL
);

-- 2) 角色绑定
INSERT INTO sys_user_role (user_id, role_id, created_at)
SELECT u.id, r.id, now()
FROM (VALUES
        ('qa_geo',   'R-GEO'),
        ('qa_chief', 'R-CHIEF'),
        ('qa_sur',   'R-SUR'),
        ('qa_mgr',   'R-MGR'),
        ('qa_imp',   'R-IMP')
     ) AS m(u, r)
JOIN sys_user u ON u.username = m.u AND u.deleted_at IS NULL
JOIN sys_role r ON r.code = m.r
WHERE NOT EXISTS (
    SELECT 1 FROM sys_user_role x WHERE x.user_id = u.id AND x.role_id = r.id
);

-- 3) 矿山授权（演示矿山 + QA 测试矿山）
--    scope_id 必须与 mine_id 同时指向该矿山。
--    为什么要授权两个：A-15 之后造数与验收都跑在 QA 矿山，账号若只授权 DEMO，
--    验收脚本一请求就 20011/403。全新环境请先跑 00_init_qa_mine.sql 建出 QA 矿山。
INSERT INTO sys_mine_member (tenant_id, mine_id, user_id, scope_type, scope_id,
                             is_active, created_at)
SELECT u.tenant_id, m.id, u.id, 'mine', m.id, true, now()
FROM sys_user u
CROSS JOIN sys_mine m
WHERE u.username IN ('qa_geo', 'qa_chief', 'qa_sur', 'qa_mgr', 'qa_imp')
  AND u.deleted_at IS NULL
  AND m.code IN ('DEMO', 'QA')
  AND NOT EXISTS (
      SELECT 1 FROM sys_mine_member x
      WHERE x.user_id = u.id AND x.scope_type = 'mine' AND x.scope_id = m.id
  );

COMMIT;

-- 4) 回执：账号 + 角色 + 矿山
SELECT u.username, u.display_name, r.code AS role, m.code AS mine
FROM sys_user u
LEFT JOIN sys_user_role ur ON ur.user_id = u.id
LEFT JOIN sys_role r ON r.id = ur.role_id
LEFT JOIN sys_mine_member mm ON mm.user_id = u.id
LEFT JOIN sys_mine m ON m.id = mm.mine_id
WHERE u.username LIKE 'qa\_%' AND u.deleted_at IS NULL
ORDER BY u.username;
