-- 0013_res_chain_formula_block（回退）
-- 注意：库里若已存在块段法计算链（volume_formula 为 A_h*Tv / A_v*Th / A_t*Tm），
-- 回退会失败——这是有意的：先去把那些链的公式置 NULL（或删链）再回退结构，
-- 否则约束一收紧就把存量数据判成脏数据。
-- 排查口径：
--   SELECT id, code, volume_formula FROM res_calc_chain
--    WHERE volume_formula IN ('A_h*Tv','A_v*Th','A_t*Tm');
ALTER TABLE res_calc_chain DROP CONSTRAINT IF EXISTS ck_chain_formula;

ALTER TABLE res_calc_chain
    ADD CONSTRAINT ck_chain_formula
    CHECK (volume_formula IS NULL
        OR volume_formula IN ('trapezoid', 'frustum', 'wedge', 'cone', 'tin', 'grid'));

COMMENT ON CONSTRAINT ck_chain_formula ON res_calc_chain IS
    '体积公式（棱柱五分支：trapezoid/frustum/wedge/cone/tin/grid）';
