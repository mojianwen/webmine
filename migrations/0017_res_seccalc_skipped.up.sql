-- 0017_res_seccalc_skipped
-- 问题：断面法计算的「逐段明细」在**无矿段**（两端面积都为 0）时写库失败，
--       整批计算回滚，接口回 500 105？/10999：
--         ERROR: 新列违反了检查约束 "ck_seccalc_item_formula" (SQLSTATE 23514)
--
-- 原因链：
--   · pkg/calc.SelectFormula 对「两端面积都 ≤ 0」的段返回空串 formula，表示"跳过"；
--   · pkg/calc.CalcSection 仍然把这行 append 进 Items（Skipped=true，体积 0），
--     这样"逐段行数 = 断面数 − 1"对得上，报告附录不会缺行；
--   · 但落库时 section_calc_service 直接把 it.Formula 写进 formula 列，
--     而 0004/0014 的 CHECK 只放行 trapezoid/frustum/wedge/cone/subdivided。
--   → 只要断面系列末尾（或中间）有一条**没画轮廓的断面**，就会出现一段"跳过"，
--     计算必然 500。而"末端断面没矿"恰恰是最常见的真实情况。
--
-- 处理：白名单增加 'skipped'，服务端对跳过段写 'skipped' 而不是空串。
--   只放宽、不移除既有取值，存量数据无需回填；块段法与三角网法不会产生该值。
--
-- 影响面：res_section_calc_item 一个约束。

BEGIN;

ALTER TABLE res_section_calc_item DROP CONSTRAINT IF EXISTS ck_seccalc_item_formula;

ALTER TABLE res_section_calc_item
    ADD CONSTRAINT ck_seccalc_item_formula
    CHECK (formula IN (
        'trapezoid',  -- ① 梯形（平均断面）
        'frustum',    -- ② 截锥（棱台）
        'wedge',      -- ③a 楔形（尖灭于线）S·L/2
        'cone',       -- ③b 锥形（尖灭于点）S·L/3
        'subdivided', -- ④ 分段梯形（两断面不平行 γ > 5°）
        'skipped'     -- 无矿段：两端面积均为 0，体积 0，保留行以便逐段可查
    ));

COMMENT ON CONSTRAINT ck_seccalc_item_formula ON res_section_calc_item IS
    '本段实际使用的公式：trapezoid/frustum/wedge/cone/subdivided；无矿段记 skipped（体积 0）';

COMMIT;
