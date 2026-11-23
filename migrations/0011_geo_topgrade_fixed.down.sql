-- 0011_geo_topgrade_fixed（回退）
-- 注意：若库里已存在 method='fixed' 的方案，回退会失败——这是有意的：
-- 先人工处理这些方案，再回退结构，避免约束一加就把历史方案判成脏数据。
DELETE FROM geo_topgrade_scheme WHERE method = 'fixed';

ALTER TABLE geo_topgrade_scheme DROP CONSTRAINT IF EXISTS ck_top_method;

ALTER TABLE geo_topgrade_scheme
    ADD CONSTRAINT ck_top_method CHECK (method IN ('percentile', 'multiple'));

COMMENT ON COLUMN geo_topgrade_scheme.method IS '判据方法：percentile（分位数法）/ multiple（倍数法）';
