-- 0014_res_section_subdivided（回退）
--
-- 注意：库里若已存在 'subdivided' 的取值，回退会失败——这是**有意**的。
-- 分段梯形不是"可以悄悄丢掉的公式"：它对应的是两断面夹角 > 5° 的那批段，
-- 把标识收窄后那些行要么删掉要么改标成别的公式，两种都等于篡改计算书。
-- 正确做法是先在计算书里确认这批段的数量，再决定是否连同结果一起废弃。
--
-- 排查口径：
--   SELECT id, section_calc_id, from_section_no, to_section_no, formula
--     FROM res_section_calc_item WHERE formula = 'subdivided';
--   SELECT id, series_id, formula_policy FROM res_section_calc WHERE formula_policy = 'subdivided';
--   SELECT id, code, volume_formula FROM res_calc_chain WHERE volume_formula = 'subdivided';

BEGIN;

ALTER TABLE res_section_calc_item DROP CONSTRAINT IF EXISTS ck_seccalc_item_formula;

ALTER TABLE res_section_calc_item
    ADD CONSTRAINT ck_seccalc_item_formula
    CHECK (formula IN ('trapezoid', 'frustum', 'wedge', 'cone'));

COMMENT ON CONSTRAINT ck_seccalc_item_formula ON res_section_calc_item IS
    '本段实际使用的公式：trapezoid/frustum/wedge/cone';

ALTER TABLE res_section_calc DROP CONSTRAINT IF EXISTS ck_seccalc_policy;

ALTER TABLE res_section_calc
    ADD CONSTRAINT ck_seccalc_policy
    CHECK (formula_policy IN ('auto', 'trapezoid', 'frustum', 'wedge', 'cone'));

COMMENT ON CONSTRAINT ck_seccalc_policy ON res_section_calc IS
    '公式策略：auto 自动判 / 或人工锁定某一公式';

-- 回退到 0013 的白名单（含块段法三条，漏掉会让块段计算链全部插不进去）
ALTER TABLE res_calc_chain DROP CONSTRAINT IF EXISTS ck_chain_formula;

ALTER TABLE res_calc_chain
    ADD CONSTRAINT ck_chain_formula
    CHECK (volume_formula IS NULL
        OR volume_formula IN (
            'trapezoid', 'frustum', 'wedge', 'cone', 'tin', 'grid',
            'A_h*Tv', 'A_v*Th', 'A_t*Tm'
        ));

COMMENT ON CONSTRAINT ck_chain_formula ON res_calc_chain IS
    '体积公式：断面/三角网法为棱柱五分支；块段法为面积×配套厚度（A_h*Tv / A_v*Th / A_t*Tm，见 ALG-10）';

COMMIT;
