-- 0018_geo_import_lithology 回滚
--
-- 注意：若库中已有 table_type='lithology' 的映射方案，恢复旧约束会失败。
-- 回滚前请先删除或改掉这些方案（它们在新代码下才有意义）。

ALTER TABLE geo_field_mapping DROP CONSTRAINT ck_field_map_table;

ALTER TABLE geo_field_mapping
    ADD CONSTRAINT ck_field_map_table
    CHECK (table_type IN ('collar','survey','sample','density','check','composite'));

COMMENT ON COLUMN geo_field_mapping.table_type IS '目标表类型：collar/survey/sample/density/check/composite';

ALTER TABLE geo_sample_check DROP COLUMN abs_error;

DROP TABLE geo_lithology_interval;
