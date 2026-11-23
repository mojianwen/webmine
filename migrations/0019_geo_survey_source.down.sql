-- 0019_geo_survey_source down
DELETE FROM prj_crs WHERE mine_id = 1 AND code = 'nanping_local';

DROP INDEX IF EXISTS idx_geo_survey_hole_source;

ALTER TABLE geo_hole_survey DROP CONSTRAINT IF EXISTS ck_survey_source;

ALTER TABLE geo_hole_survey DROP COLUMN IF EXISTS note;

ALTER TABLE geo_hole_survey DROP COLUMN IF EXISTS source;
