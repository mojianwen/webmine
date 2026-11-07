-- ============================================================
-- webMine 基础表结构（0001_platform.up.sql）
-- 依据《webMine 系统概要设计说明书》第 5 章 5.2 —— 平台与全局
-- 数据库：PostgreSQL 16 + PostGIS（几何字段后续按需启用）
--
-- 本期范围：登录鉴权所需的最小实体集
--   sys_tenant       租户（顶层隔离）
--   sys_mine         矿山主数据
--   sys_user         用户（密码哈希 / token_version / 登录锁定）
--   sys_role         角色（六个内置角色）
--   sys_user_role    用户-角色 多对多
--   sys_role_permission  角色-权限码
--   sys_mine_member  矿山/项目授权
-- 命名规范：{模块前缀}_{业务名}，全小写 snake_case，业务名单数。
-- 公共字段：id / mine_id / created_at / updated_at / deleted_at / version（按 5.0.1 豁免清单）。
-- ============================================================

BEGIN;

-- 扩展（幂等）
CREATE EXTENSION IF NOT EXISTS pgcrypto;

-- ------------------------------------------------------------
-- 1. sys_tenant 租户表
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS sys_tenant (
    id           BIGSERIAL PRIMARY KEY,
    code         VARCHAR(64)  NOT NULL,
    name         VARCHAR(128) NOT NULL,
    status       SMALLINT     NOT NULL DEFAULT 1,          -- 1=启用 0=停用
    created_at   TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ  NOT NULL DEFAULT now(),
    deleted_at   TIMESTAMPTZ,
    version      INTEGER      NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_sys_tenant_code
    ON sys_tenant (code) WHERE deleted_at IS NULL;

-- ------------------------------------------------------------
-- 2. sys_mine 矿山表
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS sys_mine (
    id           BIGSERIAL PRIMARY KEY,
    tenant_id    BIGINT       NOT NULL REFERENCES sys_tenant(id),
    code         VARCHAR(64)  NOT NULL,
    name         VARCHAR(128) NOT NULL,
    -- 坐标原点（量值字符串传输，落库保留双精度）
    origin_x     DOUBLE PRECISION NOT NULL DEFAULT 0,
    origin_y     DOUBLE PRECISION NOT NULL DEFAULT 0,
    origin_e     DOUBLE PRECISION NOT NULL DEFAULT 0,
    origin_n     DOUBLE PRECISION NOT NULL DEFAULT 0,
    created_at   TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ  NOT NULL DEFAULT now(),
    deleted_at   TIMESTAMPTZ,
    version      INTEGER      NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_sys_mine_code
    ON sys_mine (tenant_id, code) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_sys_mine_tenant ON sys_mine (tenant_id);

-- ------------------------------------------------------------
-- 3. sys_user 用户表
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS sys_user (
    id                   BIGSERIAL PRIMARY KEY,
    tenant_id            BIGINT       NOT NULL REFERENCES sys_tenant(id),
    username             VARCHAR(64)  NOT NULL,
    display_name         VARCHAR(128) NOT NULL DEFAULT '',
    password_hash        VARCHAR(255) NOT NULL,            -- argon2id 哈希
    token_version        BIGINT       NOT NULL DEFAULT 1,  -- 角色变更自增，JWT 比对 tv
    login_fail_count     INTEGER      NOT NULL DEFAULT 0,  -- 连续失败次数
    locked_until         TIMESTAMPTZ,                       -- 锁定截止时间
    must_change_password BOOLEAN      NOT NULL DEFAULT FALSE,
    status               SMALLINT     NOT NULL DEFAULT 1,  -- 1=启用 0=停用
    created_at           TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ  NOT NULL DEFAULT now(),
    deleted_at           TIMESTAMPTZ,
    version              INTEGER      NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_sys_user_username
    ON sys_user (tenant_id, username) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_sys_user_tenant ON sys_user (tenant_id);

-- ------------------------------------------------------------
-- 4. sys_role 角色表（六个内置角色）
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS sys_role (
    id           BIGSERIAL PRIMARY KEY,
    code         VARCHAR(64)  NOT NULL,
    name         VARCHAR(128) NOT NULL,
    description  VARCHAR(255) NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ  NOT NULL DEFAULT now(),
    deleted_at   TIMESTAMPTZ,
    version      INTEGER      NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_sys_role_code
    ON sys_role (code) WHERE deleted_at IS NULL;

-- ------------------------------------------------------------
-- 5. sys_user_role 用户-角色 多对多（物理删除，无 deleted_at/mine_id）
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS sys_user_role (
    id           BIGSERIAL PRIMARY KEY,
    user_id      BIGINT      NOT NULL REFERENCES sys_user(id) ON DELETE CASCADE,
    role_id      BIGINT      NOT NULL REFERENCES sys_role(id) ON DELETE CASCADE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_sys_user_role ON sys_user_role (user_id, role_id);
CREATE INDEX IF NOT EXISTS idx_sys_user_role_role ON sys_user_role (role_id);

-- ------------------------------------------------------------
-- 6. sys_role_permission 角色-权限码（三段式 module:resource:action）
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS sys_role_permission (
    id           BIGSERIAL PRIMARY KEY,
    role_id      BIGINT      NOT NULL REFERENCES sys_role(id) ON DELETE CASCADE,
    perm_code    VARCHAR(128) NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_sys_role_permission ON sys_role_permission (role_id, perm_code);
CREATE INDEX IF NOT EXISTS idx_sys_role_permission_perm ON sys_role_permission (perm_code);

-- ------------------------------------------------------------
-- 7. sys_mine_member 矿山/项目授权表
--    scope_type = 'mine' | 'project'
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS sys_mine_member (
    id           BIGSERIAL PRIMARY KEY,
    tenant_id    BIGINT      NOT NULL,
    user_id      BIGINT      NOT NULL REFERENCES sys_user(id) ON DELETE CASCADE,
    scope_type   VARCHAR(16) NOT NULL DEFAULT 'mine',
    scope_id     BIGINT      NOT NULL,                      -- mine_id 或 project_id
    role_id      BIGINT      REFERENCES sys_role(id),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_sys_mine_member
    ON sys_mine_member (user_id, scope_type, scope_id);
CREATE INDEX IF NOT EXISTS idx_sys_mine_member_user ON sys_mine_member (user_id);

COMMIT;
