-- 0019_geo_survey_source
--
-- 两件事：
--   ① geo_hole_survey 增加「来源」标记。南坪库 41/42 孔只有孔口一个实测点，
--      为了让轨迹、体检与三维可用，允许按实测孔形推算补齐孔中/孔底点；
--      但推算点**绝不能与实测点混为一谈**——储量报告、评审材料里
--      「实测测斜」和「推算轨迹」是两回事，混了就是数据造假。
--   ② 补一条「南坪矿区独立工程坐标」坐标系。数据本身是局部坐标
--      （E 1968~2523 / N 4638~5248），而项目声明为 CGCS2000 3°带（x₀=500000），
--      两者差 50 万米量级。口径是「保留局部坐标、把声明改对」，
--      不动任何存量坐标值，只在 prj_crs 里如实登记，供出图/转换时识别。

-- ------------------------------------------------------------
-- ① 测斜来源
-- ------------------------------------------------------------
ALTER TABLE geo_hole_survey ADD COLUMN source varchar(16) NOT NULL DEFAULT 'measured';

ALTER TABLE geo_hole_survey ADD CONSTRAINT ck_survey_source
    CHECK (source IN ('measured', 'estimated', 'design'));

ALTER TABLE geo_hole_survey ADD COLUMN note varchar(200);

COMMENT ON COLUMN geo_hole_survey.source IS '来源：measured=实测（仪器/原始表）/ estimated=按孔形推算 / design=设计轨迹';
COMMENT ON COLUMN geo_hole_survey.note IS '来源说明（推算依据、实测单位、测斜仪器等）';

-- 按孔汇总来源分布是高频查询（体检、质量报告、单孔详情都要）
CREATE INDEX idx_geo_survey_hole_source ON geo_hole_survey (hole_id, source);

-- 存量数据全部来自原始测斜表导入，默认值 measured 已正确；显式回填一次，
-- 避免将来有人改默认值时把历史行一起改错。
UPDATE geo_hole_survey SET source = 'measured' WHERE source IS NULL;

-- ------------------------------------------------------------
-- ② 南坪矿区独立工程坐标（局部坐标，保留不动）
-- ------------------------------------------------------------
-- 说明：EPSG 0 = 无对应标准坐标系；proj 串用 aeqd 只是为了让转换库能读到
--       「单位米、无投影带」这个事实，真正的四参数在 is_partition_crs 记录里登记，
--       没有四参数时任何跨坐标系叠加都必须拒绝，不能"就近猜"。
--
-- 必须带 EXISTS 守卫：迁移是给所有库跑的，测试库会 DROP SCHEMA 重来且不一定有
-- 矿山种子数据；裸 INSERT 会撞 prj_crs_mine_id_fkey，把整个迁移卡成 dirty。
-- 业务数据不该由结构迁移负责，这里只是"矿山存在时补一条口径记录"。
INSERT INTO prj_crs (mine_id, code, name, epsg, proj_string, ellipsoid,
                     central_meridian, zone_no, zone_width, y_contains_zone,
                     false_easting, false_northing, scale_factor,
                     is_partition_crs, is_current, created_by)
SELECT 1, 'nanping_local', '南坪矿区独立工程坐标（局部平移，非 CGCS2000）', 0,
       '+proj=aeqd +lat_0=0 +lon_0=0 +x_0=0 +y_0=0 +units=m +no_defs',
       'local', NULL, NULL, 3, false, 0, 0, 1, false, false, 0
WHERE EXISTS (SELECT 1 FROM sys_mine WHERE id = 1)
  AND NOT EXISTS (SELECT 1 FROM prj_crs WHERE mine_id = 1 AND code = 'nanping_local');

COMMENT ON TABLE prj_crs IS '坐标系：标准坐标系 + 矿区独立工程坐标；独立坐标必须登记转换参数后才能跨系叠加';
