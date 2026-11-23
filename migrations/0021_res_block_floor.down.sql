-- 0021_res_block_floor (down)
-- 回退会丢掉所有已回填的底板高程。三维随后会退回"未定位层"——
-- 这是结构回退的预期结果，不是缺陷。

BEGIN;

ALTER TABLE res_block DROP CONSTRAINT IF EXISTS ck_block_floor_pair;
ALTER TABLE res_block DROP CONSTRAINT IF EXISTS ck_block_floor_source;

ALTER TABLE res_block
    DROP COLUMN IF EXISTS floor_filled_at,
    DROP COLUMN IF EXISTS floor_source,
    DROP COLUMN IF EXISTS floor_elevation;

COMMIT;
