-- 0020_srf_pointset_csv
-- 问题：srf_point_set.source_type 的 CHECK 只允许 cass/dxf/hole_collar/contour/manual/dtm，
--       而 M4 第一批的点集导入同时支持"带表头的 CSV"（Excel 另存的最常见形式）。
--       不放开取值，导入会在落库时撞 23514，而错误信息是数据库约束名，
--       前端只能提示"导入失败"，说不清是"格式不支持"。
-- 处理：把 csv 加进白名单。只改约束，不动数据。
-- 注意：down 迁移会把 csv 排除，若库里已有 csv 点集，down 会失败（这是预期的：
--       回退结构前应先处理这些数据，而不是让约束悄悄失效）。

BEGIN;

ALTER TABLE srf_point_set DROP CONSTRAINT IF EXISTS ck_pointset_source;
ALTER TABLE srf_point_set
    ADD CONSTRAINT ck_pointset_source
    CHECK (source_type IN ('cass', 'csv', 'dxf', 'hole_collar', 'contour', 'manual', 'dtm'));

COMMIT;
