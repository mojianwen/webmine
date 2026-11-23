-- 0011_geo_topgrade_fixed
-- 问题：0003 的 ck_top_method 只允许 percentile / multiple，
--       但设计 5.4（ALG-07 判据）明确是三种：multiple（倍数法）/ percentile（分位数法）/ fixed（固定阈值）。
--       结果：前端选「固定阈值」建方案必定 23514（违反检查约束），功能不可用。
-- 处理：放开 ck_top_method，补上 fixed。算法层与页面早已支持三法，这里只是把库约束对齐设计。
ALTER TABLE geo_topgrade_scheme DROP CONSTRAINT IF EXISTS ck_top_method;

ALTER TABLE geo_topgrade_scheme
    ADD CONSTRAINT ck_top_method CHECK (method IN ('percentile', 'multiple', 'fixed'));

COMMENT ON COLUMN geo_topgrade_scheme.method IS '判据方法：percentile（分位数法）/ multiple（倍数法）/ fixed（固定阈值）';
