-- 0020_srf_pointset_csv (down)
BEGIN;

ALTER TABLE srf_point_set DROP CONSTRAINT IF EXISTS ck_pointset_source;
ALTER TABLE srf_point_set
    ADD CONSTRAINT ck_pointset_source
    CHECK (source_type IN ('cass', 'dxf', 'hole_collar', 'contour', 'manual', 'dtm'));

COMMIT;
