-- 0014_res_section_subdivided
-- 问题：ALG-12「断面法四公式」实际是**五个分支**——第 ④ 支「分段梯形」
--       （两断面不平行时按对应点拆段累加）的公式标识是 'subdivided'。
--       但 0004 的三处 CHECK 都没给它留位置：
--         · ck_seccalc_item_formula 只允许 trapezoid/frustum/wedge/cone（四个）
--         · ck_seccalc_policy 只允许 auto/trapezoid/frustum/wedge/cone
--         · ck_chain_formula 只允许 trapezoid/frustum/wedge/cone/tin/grid
--       结果是：只要断面序列里出现一对夹角 γ > 5° 的相邻断面，自动选择器
--       就会给出 subdivided，写 res_section_calc_item 时被 CHECK 拒（23514），
--       整批计算回滚——而且报错发生在**写入阶段**，用户看到的是"计算失败"，
--       SQLSTATE 里才藏着"公式名不合法"，排查方向很容易跑偏到数据上。
-- 处理：三处白名单各加一个 'subdivided'。只放宽、不移除任何既有取值，
--       存量数据无需回填，M1/M2 与其余表完全不碰。
-- 注意：'subdivided' 只对断面法有意义（块段法/三角网法不会产生它），
--       但三处约束都放宽是刻意的——chain 的 volume_formula 记录的是
--       "这批结果用了哪个公式"，断面法链同样可能落这个值。
-- 影响面：res_section_calc_item / res_section_calc / res_calc_chain 三个约束。

BEGIN;

-- ① 逐段明细：formula ∈ {trapezoid, frustum, wedge, cone, subdivided}
ALTER TABLE res_section_calc_item DROP CONSTRAINT IF EXISTS ck_seccalc_item_formula;

ALTER TABLE res_section_calc_item
    ADD CONSTRAINT ck_seccalc_item_formula
    CHECK (formula IN (
        'trapezoid',  -- ① 梯形（平均断面）
        'frustum',    -- ② 截锥（棱台）
        'wedge',      -- ③a 楔形（尖灭于线）S·L/2
        'cone',       -- ③b 锥形（尖灭于点）S·L/3，= frustum(S,0,L)
        'subdivided'  -- ④ 分段梯形（两断面不平行 γ > 5°）
    ));

COMMENT ON CONSTRAINT ck_seccalc_item_formula ON res_section_calc_item IS
    '本段实际使用的公式（ALG-12 五分支）：trapezoid/frustum/wedge/cone/subdivided';

-- ② 汇总：formula_policy 允许人工锁定任意一个分支
ALTER TABLE res_section_calc DROP CONSTRAINT IF EXISTS ck_seccalc_policy;

ALTER TABLE res_section_calc
    ADD CONSTRAINT ck_seccalc_policy
    CHECK (formula_policy IN (
        'auto',       -- 按 BR-26 自动判（面积比 1.4 / 夹角 5°）
        'trapezoid',
        'frustum',
        'wedge',
        'cone',
        'subdivided'
    ));

COMMENT ON CONSTRAINT ck_seccalc_policy ON res_section_calc IS
    '公式策略：auto 自动判 / 或人工锁定某一分支（非 auto 必须填 override 理由，错误码 50026）';

-- ③ 计算链：链条记录的公式同样要能落 subdivided
--    注意这里是重建 0013 之后的完整白名单（含块段法三条），不要漏掉。
ALTER TABLE res_calc_chain DROP CONSTRAINT IF EXISTS ck_chain_formula;

ALTER TABLE res_calc_chain
    ADD CONSTRAINT ck_chain_formula
    CHECK (volume_formula IS NULL
        OR volume_formula IN (
            -- ALG-12 / ALG-13 断面法与三角网法（含分段梯形）
            'trapezoid', 'frustum', 'wedge', 'cone', 'subdivided', 'tin', 'grid',
            -- ALG-10 面积×配套厚度（块段法，0013 引入）
            'A_h*Tv', 'A_v*Th', 'A_t*Tm'
        ));

COMMENT ON CONSTRAINT ck_chain_formula ON res_calc_chain IS
    '体积公式：断面/三角网法为棱柱五分支（含 subdivided）；块段法为面积×配套厚度（A_h*Tv / A_v*Th / A_t*Tm）';

COMMIT;
