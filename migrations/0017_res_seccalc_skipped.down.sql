-- 0017_res_seccalc_skipped 回退：把 formula 白名单收回到 0014 的五个取值。
-- 若库里已有 'skipped' 行，本回退会失败——这是有意的：
-- 先人工决定这些无矿段行是删除还是改判，再回退，不要静默丢数据。

BEGIN;

ALTER TABLE res_section_calc_item DROP CONSTRAINT IF EXISTS ck_seccalc_item_formula;

ALTER TABLE res_section_calc_item
    ADD CONSTRAINT ck_seccalc_item_formula
    CHECK (formula IN ('trapezoid','frustum','wedge','cone','subdivided'));

COMMENT ON CONSTRAINT ck_seccalc_item_formula ON res_section_calc_item IS
    '本段实际使用的公式（ALG-12 五分支）：trapezoid/frustum/wedge/cone/subdivided';

COMMIT;
