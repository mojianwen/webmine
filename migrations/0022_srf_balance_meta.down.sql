-- ============================================================
-- webMine 0022_srf_balance_meta.down.sql
-- 回退顺序：先删约束（它们不依赖列存在，但引用被删列时必须先走），再删索引，最后删列。
-- 三个 SET NOT NULL 的回退要去掉 DEFAULT 并把可空性还回去，否则回退后行为与 0005 不一致。
-- ============================================================

ALTER TABLE srf_balance
    DROP CONSTRAINT IF EXISTS ck_balance_target_pair,
    DROP CONSTRAINT IF EXISTS ck_balance_error_nonneg,
    DROP CONSTRAINT IF EXISTS ck_balance_volumes_nonneg;

DROP INDEX IF EXISTS ix_srf_balance_valid;
DROP INDEX IF EXISTS ix_srf_balance_dtm;

ALTER TABLE srf_balance
    DROP COLUMN IF EXISTS is_valid,
    DROP COLUMN IF EXISTS params;

ALTER TABLE srf_balance
    ALTER COLUMN balance_error DROP NOT NULL,
    ALTER COLUMN balance_error DROP DEFAULT,
    ALTER COLUMN fill_volume   DROP NOT NULL,
    ALTER COLUMN fill_volume   DROP DEFAULT,
    ALTER COLUMN clip_volume   DROP NOT NULL,
    ALTER COLUMN clip_volume   DROP DEFAULT;
