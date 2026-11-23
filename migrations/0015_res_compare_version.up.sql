-- 0015_res_compare_version
-- 问题：API-118（保存差异说明）按设计要带 version 做并发保护，但 res_compare
--       在 0004 里**根本没有 version 列**。此前 repo 层用 `1 AS version` 硬造了一个
--       恒为 1 的假值：接口看起来有锁，实际上两次并发提交都会成功，
--       后写的把先写的说明覆盖掉，而双方都收到 200。
--       这不是"暂时没做"，而是"看起来做了"——比缺功能更危险，因为它骗过了 review。
-- 处理：补一列 version（NOT NULL DEFAULT 1），由 CompareSetNote 走乐观锁
--       （UPDATE ... WHERE version = ? 且 version = version + 1）。
--       存量行不需要回填：DEFAULT 1 即是初值。
-- 顺带纠正一处与设计相反的列注释：
--       tonnage_diff_rate 原注释写「(断面法−块段法)/块段法」，
--       而 ALG-14 明确规定「分母固定断面法、保留符号」，即 (块段−断面)/断面。
--       本次只改注释，不改数据——存量差异率的符号口径若按旧注释理解会正好相反。
-- 影响面：只有 res_compare 一张表（仅断面法/块段法对比页使用）。

BEGIN;

ALTER TABLE res_compare
    ADD COLUMN IF NOT EXISTS version integer NOT NULL DEFAULT 1;

COMMENT ON COLUMN res_compare.version IS
    '乐观锁版本号：保存差异说明时作为并发条件（API-118），每次更新 +1';

COMMENT ON COLUMN res_compare.tonnage_diff_rate IS
    '吨位差异率 =(块段法−断面法)/断面法（分母固定断面法，保留符号；ALG-14）';

COMMENT ON COLUMN res_compare.metal_diff_rate IS
    '金属量差异率：取各元素中绝对值最大者（列宽 numeric(8,4) 装不下多元素，完整分布见 block_metal/section_metal）';

-- 与其它带乐观锁的表保持一致：CHECK 兜住"版本号被写成 0 或负数"的情况
ALTER TABLE res_compare DROP CONSTRAINT IF EXISTS ck_compare_version;

ALTER TABLE res_compare
    ADD CONSTRAINT ck_compare_version CHECK (version >= 1);

COMMIT;
