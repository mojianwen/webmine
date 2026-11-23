-- 0013_res_chain_formula_block
-- 问题：0004 的 ck_chain_formula 只允许 ALG-13「棱柱五分支」的六种取值
--        ('trapezoid','frustum','wedge','cone','tin','grid')，
--       它是断面法/三角网法的体积公式枚举。
--       M3 主线2 的块段法（ALG-10）体积公式是「面积 × 配套厚度」，即
--        'A_h*Tv' / 'A_v*Th' / 'A_t*Tm' 三条，不在上面这个枚举里，
--       于是块段计算写 res_calc_chain 时会被 CHECK 直接拒（23514），
--       整条计算链插不进去——块段计算功能实际不可用。
-- 处理：把三条配对公式加进枚举的白名单。只放宽、不移除任何既有取值，
--       所以存量数据（若已有断面法链）不受影响，也不需要回填。
-- 影响面：只动 M3 的 res_calc_chain 一个 CHECK 约束，M1/M2 与其余表完全不碰。
ALTER TABLE res_calc_chain DROP CONSTRAINT IF EXISTS ck_chain_formula;

ALTER TABLE res_calc_chain
    ADD CONSTRAINT ck_chain_formula
    CHECK (volume_formula IS NULL
        OR volume_formula IN (
            -- ALG-13 棱柱五分支（断面法 / 三角网法）
            'trapezoid', 'frustum', 'wedge', 'cone', 'tin', 'grid',
            -- ALG-10 面积×配套厚度（块段法，三条配对各自一个公式）
            'A_h*Tv', 'A_v*Th', 'A_t*Tm'
        ));

COMMENT ON CONSTRAINT ck_chain_formula ON res_calc_chain IS
    '体积公式：断面/三角网法为棱柱五分支；块段法为面积×配套厚度（A_h*Tv / A_v*Th / A_t*Tm，见 ALG-10）';
