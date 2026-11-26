-- ----------------------------------------------------------------------------
-- 00_init_qa_mine.sql  确保「QA 测试矿山」存在（幂等，可反复执行）
--
-- 为什么需要这个脚本：
--   自动验收（seed.mjs / a11_accept.mjs / m4_accept.mjs）默认往 QA 矿山（code=QA）
--   造数，不再污染演示矿山。全新环境跑完迁移后只有 demo 矿山，直接跑验收会全 403。
--   本脚本负责把 QA 矿山的「矿山 + 配置 + 授权」三件套建齐。
--
-- 与 a15_migrate.sql 的关系：
--   a15 是「存量数据迁移」（把 demo 矿山里已有的 QA 造数搬过来），一次性的；
--   本脚本是「环境初始化」，新机器部署时先跑它，a15 里的建矿山段因此可跳过
--   （两边都用 NOT EXISTS 保护，谁先跑都不会冲突或重复）。
--
-- 配置来源：逐字段照抄演示矿山的 prj_crs / prj_vdatum / prj_unit_scheme /
--   prj_unit_factor / prj_layer / prj_code_rule。不手填坐标系参数 —— 中央子午线
--   或七参数填错会让坐标静默偏移，比报错难查得多。
--
-- 用法：
--   psql -h localhost -U postgres -d webmine -f scripts/qa/00_init_qa_mine.sql
-- ----------------------------------------------------------------------------

\set ON_ERROR_STOP on

BEGIN;

-- 1) 矿山本体
INSERT INTO sys_mine (tenant_id, code, name, mineral_type, mining_right_no, mining_mode,
                      design_capacity, origin_x, origin_y, origin_z,
                      current_crs_id, vdatum_id, unit_scheme_id,
                      is_active, created_by, updated_by, remark)
SELECT tenant_id, 'QA', 'QA 测试矿山（自动验收造数专用）',
       mineral_type, mining_right_no, mining_mode, design_capacity,
       0, 0, 0,
       current_crs_id, vdatum_id, unit_scheme_id,
       true, 0, 0,
       'A-15：自动验收造数专用矿山。与演示矿山（南坪真实样办）分离，避免两套无空间关系的数据混在同一个包围盒里。不要往里放生产数据。'
FROM sys_mine
WHERE code = 'DEMO'
  AND NOT EXISTS (SELECT 1 FROM sys_mine x WHERE x.code = 'QA');

-- 2) 配置副本（四类实体逐字段照抄）
-- 2.1 坐标系
INSERT INTO prj_crs (mine_id, code, name, epsg, proj_string, ellipsoid, central_meridian,
                     zone_no, zone_width, y_contains_zone, false_easting, false_northing,
                     scale_factor, is_partition_crs, is_current, created_by, version)
SELECT q.id, o.code, o.name, o.epsg, o.proj_string, o.ellipsoid, o.central_meridian,
       o.zone_no, o.zone_width, o.y_contains_zone, o.false_easting, o.false_northing,
       o.scale_factor, o.is_partition_crs, o.is_current, o.created_by, o.version
FROM prj_crs o
CROSS JOIN (SELECT id FROM sys_mine WHERE code = 'QA') q
WHERE o.mine_id = (SELECT id FROM sys_mine WHERE code = 'DEMO')
  AND o.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM prj_crs x WHERE x.mine_id = q.id AND x.code = o.code AND x.deleted_at IS NULL);

-- 2.2 高程基准
INSERT INTO prj_vdatum (mine_id, code, name, vdatum_type, offset_to_national, is_current, created_by, version)
SELECT q.id, o.code, o.name, o.vdatum_type, o.offset_to_national, o.is_current, o.created_by, o.version
FROM prj_vdatum o
CROSS JOIN (SELECT id FROM sys_mine WHERE code = 'QA') q
WHERE o.mine_id = (SELECT id FROM sys_mine WHERE code = 'DEMO')
  AND o.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM prj_vdatum x WHERE x.mine_id = q.id AND x.code = o.code AND x.deleted_at IS NULL);

-- 2.3 单位方案
INSERT INTO prj_unit_scheme (mine_id, code, name, grade_unit, ore_unit, metal_unit, density_unit,
                             is_current, footer_text, created_by, version)
SELECT q.id, o.code, o.name, o.grade_unit, o.ore_unit, o.metal_unit, o.density_unit,
       o.is_current, o.footer_text, o.created_by, o.version
FROM prj_unit_scheme o
CROSS JOIN (SELECT id FROM sys_mine WHERE code = 'QA') q
WHERE o.mine_id = (SELECT id FROM sys_mine WHERE code = 'DEMO')
  AND o.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM prj_unit_scheme x WHERE x.mine_id = q.id AND x.code = o.code AND x.deleted_at IS NULL);

-- 2.4 单位换算系数（唯一键 (mine_id, grade_unit, ore_unit, metal_unit)，无软删列）
INSERT INTO prj_unit_factor (mine_id, grade_unit, ore_unit, metal_unit, factor, formula_text,
                             is_override, override_note, table_version, created_by, updated_by)
SELECT q.id, o.grade_unit, o.ore_unit, o.metal_unit, o.factor, o.formula_text,
       o.is_override, o.override_note, o.table_version, o.created_by, o.updated_by
FROM prj_unit_factor o
CROSS JOIN (SELECT id FROM sys_mine WHERE code = 'QA') q
WHERE o.mine_id = (SELECT id FROM sys_mine WHERE code = 'DEMO')
  AND NOT EXISTS (
    SELECT 1 FROM prj_unit_factor x
    WHERE x.mine_id = q.id AND x.grade_unit = o.grade_unit
      AND x.ore_unit = o.ore_unit AND x.metal_unit = o.metal_unit);

-- 2.5 图层
INSERT INTO prj_layer (mine_id, layer_code, layer_name, discipline, color_rgb, line_type,
                       line_weight, sort_no, in_legend, is_active, created_by, version)
SELECT q.id, o.layer_code, o.layer_name, o.discipline, o.color_rgb, o.line_type,
       o.line_weight, o.sort_no, o.in_legend, o.is_active, o.created_by, o.version
FROM prj_layer o
CROSS JOIN (SELECT id FROM sys_mine WHERE code = 'QA') q
WHERE o.mine_id = (SELECT id FROM sys_mine WHERE code = 'DEMO')
  AND o.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM prj_layer x WHERE x.mine_id = q.id AND x.layer_code = o.layer_code AND x.deleted_at IS NULL);

-- 2.6 编码规则
INSERT INTO prj_code_rule (mine_id, rule_type, template, seq_width, current_seq, reset_scope, sample, created_by, version)
SELECT q.id, o.rule_type, o.template, o.seq_width, o.current_seq, o.reset_scope, o.sample, o.created_by, o.version
FROM prj_code_rule o
CROSS JOIN (SELECT id FROM sys_mine WHERE code = 'QA') q
WHERE o.mine_id = (SELECT id FROM sys_mine WHERE code = 'DEMO')
  AND o.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM prj_code_rule x WHERE x.mine_id = q.id AND x.rule_type = o.rule_type AND x.deleted_at IS NULL);

-- 2.6.5 中段
-- 出图（PG-65 的中段下拉、按中段过滤几何）、腰线、按中段报量全靠它。
-- 为什么单独补一条兜底：演示矿山自己也可能一个中段都没有，那样 QA 矿山就没有中段可选，
-- 出图配置页的下拉框是空的、「出图准备」永远是灰的——用户只会以为功能没做完
-- （与 M4「补点集接口」、M6「补种图框」是同一类"空下拉框"问题）。
INSERT INTO prj_level (mine_id, code, name, elevation, level_type, sort_no, is_active, created_by, version)
SELECT q.id, o.code, o.name, o.elevation, o.level_type, o.sort_no, true, 0, 1
FROM prj_level o
CROSS JOIN (SELECT id FROM sys_mine WHERE code = 'QA') q
WHERE o.mine_id = (SELECT id FROM sys_mine WHERE code = 'DEMO')
  AND o.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM prj_level x WHERE x.mine_id = q.id AND x.code = o.code AND x.deleted_at IS NULL);

-- 兜底：DEMO 也没有中段时，至少给 QA 一个 500 中段
INSERT INTO prj_level (mine_id, code, name, elevation, level_type, sort_no, is_active, created_by, version)
SELECT q.id, '500', '500 中段', 500, 'level', 500, true, 0, 1
FROM (SELECT id FROM sys_mine WHERE code = 'QA') q
WHERE NOT EXISTS (
  SELECT 1 FROM prj_level x WHERE x.mine_id = q.id AND x.deleted_at IS NULL);

-- 2.7 回指矿山默认配置
-- 按「本矿山 is_current」查，不建 old_id→new_id 映射表。
-- 理由：映射表只在第一次执行时能命中；第二次执行时指针已经是副本 id，
-- 映射里查不到，子查询落空会把指针写成 NULL（矿山失去基准面，后续计算全空且不报错）。
-- 用 is_current 天然幂等：跑 N 次结果一致。
UPDATE sys_mine m
SET current_crs_id = COALESCE((SELECT id FROM prj_crs         WHERE mine_id = m.id AND is_current AND deleted_at IS NULL), m.current_crs_id),
    vdatum_id      = COALESCE((SELECT id FROM prj_vdatum      WHERE mine_id = m.id AND is_current AND deleted_at IS NULL), m.vdatum_id),
    unit_scheme_id = COALESCE((SELECT id FROM prj_unit_scheme WHERE mine_id = m.id AND is_current AND deleted_at IS NULL), m.unit_scheme_id),
    updated_at     = now()
WHERE m.code = 'QA';

-- 3) 授权：照抄演示矿山现有成员，谁能在演示矿山干活，就能在 QA 矿山干活
INSERT INTO sys_mine_member (tenant_id, mine_id, user_id, scope_type, scope_id, is_active, created_by)
SELECT mm.tenant_id, q.id, mm.user_id, mm.scope_type, q.id, true, 0
FROM sys_mine_member mm
CROSS JOIN (SELECT id FROM sys_mine WHERE code = 'QA') q
WHERE mm.mine_id = (SELECT id FROM sys_mine WHERE code = 'DEMO')
  AND mm.is_active AND mm.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM sys_mine_member x
    WHERE x.mine_id = q.id AND x.user_id = mm.user_id AND x.deleted_at IS NULL);

COMMIT;

-- 回执：两座矿山的关键配置必须都在
SELECT m.code AS mine, m.name, m.current_crs_id, c.code AS crs,
       (SELECT count(*) FROM prj_layer       l WHERE l.mine_id = m.id AND l.deleted_at IS NULL) AS layers,
       (SELECT count(*) FROM prj_level       v WHERE v.mine_id = m.id AND v.deleted_at IS NULL) AS levels,
       (SELECT count(*) FROM prj_unit_factor f WHERE f.mine_id = m.id)                        AS unit_factors,
       (SELECT count(*) FROM sys_mine_member mm WHERE mm.mine_id = m.id AND mm.deleted_at IS NULL) AS members
FROM sys_mine m
LEFT JOIN prj_crs c ON c.id = m.current_crs_id
WHERE m.code IN ('DEMO', 'QA')
ORDER BY m.id;
