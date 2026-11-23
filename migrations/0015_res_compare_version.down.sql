-- 0015_res_compare_version（回退）
-- 回退会丢掉差异说明的并发版本号，接口层随即失去并发保护——
-- 只允许在"确定没人同时在改对比说明"的窗口内执行。
-- 存量数据（diff_note / is_explained）不受影响。

BEGIN;

ALTER TABLE res_compare DROP CONSTRAINT IF EXISTS ck_compare_version;

-- 恢复 0004 的原始注释（即使它与 ALG-14 口径相反，回退就该回到原样）
COMMENT ON COLUMN res_compare.tonnage_diff_rate IS
    '吨位差异率（断面法−块段法）/块段法';

ALTER TABLE res_compare DROP COLUMN IF EXISTS version;

COMMIT;
