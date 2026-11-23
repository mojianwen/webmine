-- ----------------------------------------------------------------------------
-- a15_migrate.sql  A-15：把 QA 造数从「演示矿山」拆到独立矿山
--
-- 背景（为什么不清理而是拆分）：
--   演示矿山（sys_mine.id=1, code=DEMO）下同时挂着两套空间上无关的数据：
--     project 1  P2026001  QA 金矿钻孔库   → 孔口 (500000, 3200000) 一带
--     project 2  P2026002  南坪钻孔库       → 孔口 (1968~2523, 4638~5248)
--   两者相距约 3234 km。三维页把整个矿山的数据装进一个包围盒，盒子里
--   498 km × 3196 km，相机被推到百万米外，所有几何小于 1 像素 —— 这就是
--   「canvas 全空但 HUD 数字全对」的根因（docs/18）。前端先前用的是
--   「不落在块段范围内就不画」补丁，治标不治本。
--
--   同时 project 2 并非空壳：南坪有 64 个块段、128 条块段计算、1 个 DTM、
--   1 个孔口地表点集，是能演示完整闭环的真实样办，必须留在演示矿山。
--
-- 切分依据：
--   project_id 是干净的隔离单元。project 1 = QA 造数（含 dataset 4/6），
--   project 2 = 南坪真实样办（dataset 5）。南坪在 project 3/4 下无业务数据。
--
-- 为什么是「搬」而不是「在新矿山重建」：
--   prj_crs / prj_vdatum / prj_unit_scheme 是矿山级实体，被业务数据按 id 引用。
--   重建意味着重填坐标系参数（EPSG、中央子午线、七参数），填错会静默算错坐标；
--   复制则与原配置逐字段一致。故：配置复制 + 业务数据搬迁 + id 重映射。
--
-- 重映射范围（勘察结论，实际只有 4 个实体）：
--   prj_crs          （10 行，仅 id=1 为 is_current）
--   prj_vdatum       （3 行）
--   prj_unit_scheme  （1 行）
--   prj_unit_factor  （6 行）
--   prj_layer / prj_level 无需映射：srf_point.layer_id 全为 NULL，
--   geo_hole/res_block/res_section_series 的 level_id 也全为 NULL。
--
-- 不搬的东西及理由：
--   sys_audit_log   审计是历史事实，搬走等于篡改「谁在哪个矿山做了什么」
--   sys_file        全是 m4-*.csv 测试上传物，biz_id 为空，不参与业务关联
--   sys_task        仅搬 project_id=1 的 143 条；165 条 system.sleep 是测试残留
--   prj_project 2/3/4  南坪及其他真实项目，留在演示矿山
--
-- 用法：
--   dry-run（默认，只打印将搬行数与目标状态）：
--     psql -h localhost -U postgres -d webmine -f scripts/qa/a15_migrate.sql
--   执行：
--     psql -h localhost -U postgres -d webmine -v apply=1 -f scripts/qa/a15_migrate.sql
--
-- 幂等：判定条件始终是 mine_id=1 AND project_id=1，搬完即为空集，重跑影响 0 行。
-- 可回退：执行前已 pg_dump 全库（.tmp-verify/bak/webmine_before_a15.dump）。
-- ----------------------------------------------------------------------------

\set ON_ERROR_STOP on

\if :{?apply}
\else
  \set apply 0
\endif

\echo ''
\echo '============================================================'
\if :apply
  \echo '  模式：APPLY（实际搬迁）'
\else
  \echo '  模式：DRY-RUN（只看不搬）'
\endif
\echo '============================================================'

-- ============================================================================
-- 第一部分：实际搬迁（仅 -v apply=1）
-- ============================================================================
\if :apply

BEGIN;

-- ------------------------------------------------------------
-- 1. 建 QA 矿山。逐字段照抄演示矿山的组织属性，只改 code/name；
--    配置指针先占位指向 mine 1，等配置复制完再回指（事务内不可见）。
-- ------------------------------------------------------------
INSERT INTO sys_mine (tenant_id, code, name, mineral_type, mining_right_no, mining_mode,
                      design_capacity, origin_x, origin_y, origin_z,
                      current_crs_id, vdatum_id, unit_scheme_id,
                      is_active, created_by, updated_by, remark)
SELECT tenant_id, 'QA', 'QA 测试矿山（自动验收造数专用）',
       mineral_type, mining_right_no, mining_mode, design_capacity,
       0, 0, 0,
       current_crs_id, vdatum_id, unit_scheme_id,
       true, 0, 0,
       'A-15：承接原 mine 1 project 1 的全部 QA 造数。与演示矿山（南坪真实样办）分离，避免两套无空间关系的数据混在同一个包围盒里。自动验收脚本用它，不要往里放生产数据。'
FROM sys_mine
WHERE id = 1
  AND NOT EXISTS (SELECT 1 FROM sys_mine x WHERE x.code = 'QA');

SELECT id AS qa_mine FROM sys_mine WHERE code = 'QA' \gset
\echo '  ▶ QA 矿山 id =' :qa_mine

-- ------------------------------------------------------------
-- 2. 配置映射表（保留在库里，便于事后复查与回滚定位）
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS _a15_map (
    kind    text   NOT NULL,
    old_id  bigint NOT NULL,
    new_id  bigint NOT NULL,
    PRIMARY KEY (kind, old_id)
);
COMMENT ON TABLE _a15_map IS 'A-15 迁移：mine 1 → QA 矿山的配置 id 映射（crs/vdatum/unit_scheme/unit_factor）';

-- 2.1 坐标系：只复制未删除的，is_current 原样带过去（每矿最多一个，不会撞 uq_prj_crs_current）
INSERT INTO prj_crs (mine_id, code, name, epsg, proj_string, ellipsoid, central_meridian,
                     zone_no, zone_width, y_contains_zone, false_easting, false_northing,
                     scale_factor, is_partition_crs, is_current, created_by, version)
SELECT :qa_mine, o.code, o.name, o.epsg, o.proj_string, o.ellipsoid, o.central_meridian,
       o.zone_no, o.zone_width, o.y_contains_zone, o.false_easting, o.false_northing,
       o.scale_factor, o.is_partition_crs, o.is_current, o.created_by, o.version
FROM prj_crs o
WHERE o.mine_id = 1 AND o.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM prj_crs x WHERE x.mine_id = :qa_mine AND x.code = o.code AND x.deleted_at IS NULL);

INSERT INTO _a15_map (kind, old_id, new_id)
SELECT 'crs', o.id, n.id
FROM prj_crs o
JOIN prj_crs n ON n.mine_id = :qa_mine AND n.code = o.code AND n.deleted_at IS NULL
WHERE o.mine_id = 1 AND o.deleted_at IS NULL
ON CONFLICT (kind, old_id) DO UPDATE SET new_id = EXCLUDED.new_id;

-- 2.2 高程基准
INSERT INTO prj_vdatum (mine_id, code, name, vdatum_type, offset_to_national, is_current, created_by, version)
SELECT :qa_mine, o.code, o.name, o.vdatum_type, o.offset_to_national, o.is_current, o.created_by, o.version
FROM prj_vdatum o
WHERE o.mine_id = 1 AND o.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM prj_vdatum x WHERE x.mine_id = :qa_mine AND x.code = o.code AND x.deleted_at IS NULL);

INSERT INTO _a15_map (kind, old_id, new_id)
SELECT 'vdatum', o.id, n.id
FROM prj_vdatum o
JOIN prj_vdatum n ON n.mine_id = :qa_mine AND n.code = o.code AND n.deleted_at IS NULL
WHERE o.mine_id = 1 AND o.deleted_at IS NULL
ON CONFLICT (kind, old_id) DO UPDATE SET new_id = EXCLUDED.new_id;

-- 2.3 单位方案
INSERT INTO prj_unit_scheme (mine_id, code, name, grade_unit, ore_unit, metal_unit, density_unit,
                             is_current, footer_text, created_by, version)
SELECT :qa_mine, o.code, o.name, o.grade_unit, o.ore_unit, o.metal_unit, o.density_unit,
       o.is_current, o.footer_text, o.created_by, o.version
FROM prj_unit_scheme o
WHERE o.mine_id = 1 AND o.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM prj_unit_scheme x WHERE x.mine_id = :qa_mine AND x.code = o.code AND x.deleted_at IS NULL);

INSERT INTO _a15_map (kind, old_id, new_id)
SELECT 'unit_scheme', o.id, n.id
FROM prj_unit_scheme o
JOIN prj_unit_scheme n ON n.mine_id = :qa_mine AND n.code = o.code AND n.deleted_at IS NULL
WHERE o.mine_id = 1 AND o.deleted_at IS NULL
ON CONFLICT (kind, old_id) DO UPDATE SET new_id = EXCLUDED.new_id;

-- 2.4 单位换算系数：唯一键是 (mine_id, grade_unit, ore_unit, metal_unit)，无 deleted_at
INSERT INTO prj_unit_factor (mine_id, grade_unit, ore_unit, metal_unit, factor, formula_text,
                             is_override, override_note, table_version, created_by, updated_by)
SELECT :qa_mine, o.grade_unit, o.ore_unit, o.metal_unit, o.factor, o.formula_text,
       o.is_override, o.override_note, o.table_version, o.created_by, o.updated_by
FROM prj_unit_factor o
WHERE o.mine_id = 1
  AND NOT EXISTS (
    SELECT 1 FROM prj_unit_factor x
    WHERE x.mine_id = :qa_mine AND x.grade_unit = o.grade_unit
      AND x.ore_unit = o.ore_unit AND x.metal_unit = o.metal_unit);

INSERT INTO _a15_map (kind, old_id, new_id)
SELECT 'unit_factor', o.id, n.id
FROM prj_unit_factor o
JOIN prj_unit_factor n ON n.mine_id = :qa_mine
  AND n.grade_unit = o.grade_unit AND n.ore_unit = o.ore_unit AND n.metal_unit = o.metal_unit
WHERE o.mine_id = 1
ON CONFLICT (kind, old_id) DO UPDATE SET new_id = EXCLUDED.new_id;

-- 2.5 图层与编码规则：图层虽然当前无人引用（layer_id 全 NULL），但它是矿山
--     默认配置的一部分，缺了会导致新导入的 srf_point 建不出图层。
INSERT INTO prj_layer (mine_id, layer_code, layer_name, discipline, color_rgb, line_type,
                       line_weight, sort_no, in_legend, is_active, created_by, version)
SELECT :qa_mine, o.layer_code, o.layer_name, o.discipline, o.color_rgb, o.line_type,
       o.line_weight, o.sort_no, o.in_legend, o.is_active, o.created_by, o.version
FROM prj_layer o
WHERE o.mine_id = 1 AND o.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM prj_layer x WHERE x.mine_id = :qa_mine AND x.layer_code = o.layer_code AND x.deleted_at IS NULL);

INSERT INTO prj_code_rule (mine_id, rule_type, template, seq_width, current_seq, reset_scope, sample, created_by, version)
SELECT :qa_mine, o.rule_type, o.template, o.seq_width, o.current_seq, o.reset_scope, o.sample, o.created_by, o.version
FROM prj_code_rule o
WHERE o.mine_id = 1 AND o.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM prj_code_rule x WHERE x.mine_id = :qa_mine AND x.rule_type = o.rule_type AND x.deleted_at IS NULL);

-- 2.6 回指矿山默认配置
-- 必须按「本矿山 is_current」查，不能按 _a15_map 的 old_id 查：
--   首次执行时指针还是从 mine 1 抄来的 1/2/1，能命中映射；
--   重复执行时指针已经是副本 id（13/5/2），映射里没有这个 old_id，
--   子查询落空就会把指针写成 NULL —— 矿山失去当前坐标系，后续所有计算
--   都会因为没有基准面而失败，而且不报错，只是结果空。用 is_current 天然幂等。
UPDATE sys_mine m
SET current_crs_id = COALESCE((SELECT id FROM prj_crs         WHERE mine_id = m.id AND is_current AND deleted_at IS NULL), m.current_crs_id),
    vdatum_id      = COALESCE((SELECT id FROM prj_vdatum      WHERE mine_id = m.id AND is_current AND deleted_at IS NULL), m.vdatum_id),
    unit_scheme_id = COALESCE((SELECT id FROM prj_unit_scheme WHERE mine_id = m.id AND is_current AND deleted_at IS NULL), m.unit_scheme_id),
    updated_at     = now()
WHERE m.code = 'QA';

-- ------------------------------------------------------------
-- 3. 搬项目 P2026001（不是复制：演示矿山不该再留这个 QA 项目）
-- ------------------------------------------------------------
UPDATE prj_project p
SET mine_id        = :qa_mine,
    crs_id         = (SELECT new_id FROM _a15_map WHERE kind = 'crs'         AND old_id = p.crs_id),
    vdatum_id      = (SELECT new_id FROM _a15_map WHERE kind = 'vdatum'      AND old_id = p.vdatum_id),
    unit_scheme_id = (SELECT new_id FROM _a15_map WHERE kind = 'unit_scheme' AND old_id = p.unit_scheme_id),
    updated_at     = now()
WHERE p.mine_id = 1 AND p.id = 1;

-- ------------------------------------------------------------
-- 4. 冻结待搬主键快照
--    必须「先全部收集、再统一 UPDATE」：若边更边查，父表 mine_id 已变，
--    子表的 EXISTS 条件会失效，漏搬或错搬都无声无息。
-- ------------------------------------------------------------
DROP TABLE IF EXISTS _a15_ids;
CREATE TABLE _a15_ids (tbl text NOT NULL, id bigint NOT NULL, PRIMARY KEY (tbl, id));

INSERT INTO _a15_ids (tbl, id) SELECT 'geo_dataset',          id FROM geo_dataset          WHERE mine_id = 1 AND project_id = 1;
INSERT INTO _a15_ids (tbl, id) SELECT 'geo_dataset_version',  id FROM geo_dataset_version  WHERE mine_id = 1 AND dataset_id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_dataset');
INSERT INTO _a15_ids (tbl, id) SELECT 'geo_dataset_change',   id FROM geo_dataset_change   WHERE mine_id = 1 AND dataset_id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_dataset');
INSERT INTO _a15_ids (tbl, id) SELECT 'geo_field_mapping',    id FROM geo_field_mapping    WHERE mine_id = 1 AND dataset_id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_dataset');
INSERT INTO _a15_ids (tbl, id) SELECT 'geo_import_batch',     id FROM geo_import_batch     WHERE mine_id = 1 AND dataset_id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_dataset');
INSERT INTO _a15_ids (tbl, id) SELECT 'geo_hole',             id FROM geo_hole             WHERE mine_id = 1 AND dataset_id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_dataset');
INSERT INTO _a15_ids (tbl, id) SELECT 'geo_hole_survey',      id FROM geo_hole_survey      WHERE mine_id = 1 AND hole_id    IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_hole');
INSERT INTO _a15_ids (tbl, id) SELECT 'geo_lithology_interval', id FROM geo_lithology_interval WHERE mine_id = 1 AND dataset_id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_dataset');
INSERT INTO _a15_ids (tbl, id) SELECT 'geo_sample',           id FROM geo_sample           WHERE mine_id = 1 AND dataset_id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_dataset');
INSERT INTO _a15_ids (tbl, id) SELECT 'geo_sample_grade',     id FROM geo_sample_grade     WHERE mine_id = 1 AND sample_id  IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_sample');
INSERT INTO _a15_ids (tbl, id) SELECT 'geo_sample_density',   id FROM geo_sample_density   WHERE mine_id = 1 AND sample_id  IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_sample');
INSERT INTO _a15_ids (tbl, id) SELECT 'geo_stat_result',      id FROM geo_stat_result      WHERE mine_id = 1 AND dataset_id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_dataset');
INSERT INTO _a15_ids (tbl, id) SELECT 'geo_check_batch',      id FROM geo_check_batch      WHERE mine_id = 1 AND dataset_id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_dataset');
INSERT INTO _a15_ids (tbl, id) SELECT 'geo_check_issue',      id FROM geo_check_issue      WHERE mine_id = 1 AND check_batch_id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_check_batch');
INSERT INTO _a15_ids (tbl, id) SELECT 'geo_quality_report',   id FROM geo_quality_report   WHERE mine_id = 1 AND dataset_id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_dataset');

INSERT INTO _a15_ids (tbl, id) SELECT 'res_cutoff_scheme',    id FROM res_cutoff_scheme    WHERE mine_id = 1 AND project_id = 1;
INSERT INTO _a15_ids (tbl, id) SELECT 'res_cutoff_item',      id FROM res_cutoff_item      WHERE mine_id = 1 AND cutoff_scheme_id IN (SELECT id FROM _a15_ids WHERE tbl = 'res_cutoff_scheme');
INSERT INTO _a15_ids (tbl, id) SELECT 'res_segment',          id FROM res_segment          WHERE mine_id = 1 AND project_id = 1;
INSERT INTO _a15_ids (tbl, id) SELECT 'res_segment_evidence', id FROM res_segment_evidence WHERE mine_id = 1 AND segment_id IN (SELECT id FROM _a15_ids WHERE tbl = 'res_segment');
INSERT INTO _a15_ids (tbl, id) SELECT 'res_block',            id FROM res_block            WHERE mine_id = 1 AND project_id = 1;
INSERT INTO _a15_ids (tbl, id) SELECT 'res_block_calc',       id FROM res_block_calc       WHERE mine_id = 1 AND project_id = 1;
INSERT INTO _a15_ids (tbl, id) SELECT 'res_calc_chain',       id FROM res_calc_chain       WHERE mine_id = 1 AND project_id = 1;
INSERT INTO _a15_ids (tbl, id) SELECT 'res_compare',          id FROM res_compare          WHERE mine_id = 1 AND project_id = 1;
INSERT INTO _a15_ids (tbl, id) SELECT 'res_section_series',   id FROM res_section_series   WHERE mine_id = 1 AND project_id = 1;
INSERT INTO _a15_ids (tbl, id) SELECT 'res_section',          id FROM res_section          WHERE mine_id = 1 AND series_id IN (SELECT id FROM _a15_ids WHERE tbl = 'res_section_series');
INSERT INTO _a15_ids (tbl, id) SELECT 'res_section_polygon',  id FROM res_section_polygon  WHERE mine_id = 1 AND section_id IN (SELECT id FROM _a15_ids WHERE tbl = 'res_section');
INSERT INTO _a15_ids (tbl, id) SELECT 'res_section_calc',     id FROM res_section_calc     WHERE mine_id = 1 AND project_id = 1;
INSERT INTO _a15_ids (tbl, id) SELECT 'res_section_calc_item', id FROM res_section_calc_item WHERE mine_id = 1 AND section_calc_id IN (SELECT id FROM _a15_ids WHERE tbl = 'res_section_calc');
INSERT INTO _a15_ids (tbl, id) SELECT 'res_reserve_version',  id FROM res_reserve_version  WHERE mine_id = 1 AND project_id = 1;

INSERT INTO _a15_ids (tbl, id) SELECT 'srf_point_set',        id FROM srf_point_set        WHERE mine_id = 1 AND project_id = 1;
INSERT INTO _a15_ids (tbl, id) SELECT 'srf_point',            id FROM srf_point            WHERE mine_id = 1 AND point_set_id IN (SELECT id FROM _a15_ids WHERE tbl = 'srf_point_set');
INSERT INTO _a15_ids (tbl, id) SELECT 'srf_dtm',              id FROM srf_dtm              WHERE mine_id = 1 AND project_id = 1;
INSERT INTO _a15_ids (tbl, id) SELECT 'srf_mesh_chunk',       id FROM srf_mesh_chunk       WHERE mine_id = 1 AND dtm_id IN (SELECT id FROM _a15_ids WHERE tbl = 'srf_dtm');
INSERT INTO _a15_ids (tbl, id) SELECT 'srf_volume_result',    id FROM srf_volume_result    WHERE mine_id = 1 AND project_id = 1;
INSERT INTO _a15_ids (tbl, id) SELECT 'srf_volume_layer',     id FROM srf_volume_layer     WHERE mine_id = 1 AND volume_result_id IN (SELECT id FROM _a15_ids WHERE tbl = 'srf_volume_result');
INSERT INTO _a15_ids (tbl, id) SELECT 'srf_balance',          id FROM srf_balance          WHERE mine_id = 1 AND project_id = 1;

INSERT INTO _a15_ids (tbl, id) SELECT 'sys_task',             id FROM sys_task             WHERE mine_id = 1 AND project_id = 1;

\echo '  ▶ 待搬主键快照已冻结（见 _a15_ids）'

-- ------------------------------------------------------------
-- 5. 逐表改归属。id 不变，故所有按 id 的关联自动跟着走；
--    只有单位方案/系数需要按映射表重指向。
-- ------------------------------------------------------------
UPDATE geo_dataset            SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_dataset');
UPDATE geo_dataset_version    SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_dataset_version');
UPDATE geo_dataset_change     SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_dataset_change');
UPDATE geo_field_mapping      SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_field_mapping');
UPDATE geo_import_batch       SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_import_batch');
UPDATE geo_hole               SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_hole');
UPDATE geo_hole_survey        SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_hole_survey');
UPDATE geo_lithology_interval SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_lithology_interval');
UPDATE geo_sample             SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_sample');
UPDATE geo_sample_grade       SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_sample_grade');
UPDATE geo_sample_density     SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_sample_density');
UPDATE geo_stat_result        SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_stat_result');
UPDATE geo_check_batch        SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_check_batch');
UPDATE geo_check_issue        SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_check_issue');
UPDATE geo_quality_report     SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'geo_quality_report');

UPDATE res_cutoff_scheme    SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'res_cutoff_scheme');
UPDATE res_cutoff_item      SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'res_cutoff_item');
UPDATE res_segment          SET mine_id = :qa_mine, project_id = (SELECT id FROM prj_project WHERE mine_id = :qa_mine AND code = 'P2026001')
                            WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'res_segment');
UPDATE res_segment_evidence SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'res_segment_evidence');
UPDATE res_block            SET mine_id = :qa_mine, project_id = (SELECT id FROM prj_project WHERE mine_id = :qa_mine AND code = 'P2026001')
                            WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'res_block');
UPDATE res_block_calc       SET mine_id = :qa_mine, project_id = (SELECT id FROM prj_project WHERE mine_id = :qa_mine AND code = 'P2026001')
                            WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'res_block_calc');
UPDATE res_compare          SET mine_id = :qa_mine, project_id = (SELECT id FROM prj_project WHERE mine_id = :qa_mine AND code = 'P2026001')
                            WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'res_compare');
UPDATE res_section_series   SET mine_id = :qa_mine, project_id = (SELECT id FROM prj_project WHERE mine_id = :qa_mine AND code = 'P2026001')
                            WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'res_section_series');
UPDATE res_section          SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'res_section');
UPDATE res_section_polygon  SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'res_section_polygon');
UPDATE res_section_calc     SET mine_id = :qa_mine, project_id = (SELECT id FROM prj_project WHERE mine_id = :qa_mine AND code = 'P2026001')
                            WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'res_section_calc');
UPDATE res_section_calc_item SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'res_section_calc_item');
UPDATE res_reserve_version  SET mine_id = :qa_mine, project_id = (SELECT id FROM prj_project WHERE mine_id = :qa_mine AND code = 'P2026001')
                            WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'res_reserve_version');

-- 计算链的单位方案/系数必须重指向 QA 矿山自己的那两份配置，
-- 否则会指回演示矿山的 prj_unit_*（外键能存，语义是跨矿）
UPDATE res_calc_chain c
SET mine_id        = :qa_mine,
    project_id     = (SELECT id FROM prj_project WHERE mine_id = :qa_mine AND code = 'P2026001'),
    unit_scheme_id = COALESCE((SELECT new_id FROM _a15_map WHERE kind = 'unit_scheme' AND old_id = c.unit_scheme_id), c.unit_scheme_id),
    unit_factor_id = COALESCE((SELECT new_id FROM _a15_map WHERE kind = 'unit_factor' AND old_id = c.unit_factor_id), c.unit_factor_id)
WHERE c.id IN (SELECT id FROM _a15_ids WHERE tbl = 'res_calc_chain');

UPDATE srf_point_set      SET mine_id = :qa_mine, project_id = (SELECT id FROM prj_project WHERE mine_id = :qa_mine AND code = 'P2026001')
                          WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'srf_point_set');
UPDATE srf_point          SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'srf_point');
UPDATE srf_dtm            SET mine_id = :qa_mine, project_id = (SELECT id FROM prj_project WHERE mine_id = :qa_mine AND code = 'P2026001')
                          WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'srf_dtm');
UPDATE srf_mesh_chunk     SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'srf_mesh_chunk');
UPDATE srf_volume_result  SET mine_id = :qa_mine, project_id = (SELECT id FROM prj_project WHERE mine_id = :qa_mine AND code = 'P2026001')
                          WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'srf_volume_result');
UPDATE srf_volume_layer   SET mine_id = :qa_mine WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'srf_volume_layer');
UPDATE srf_balance        SET mine_id = :qa_mine, project_id = (SELECT id FROM prj_project WHERE mine_id = :qa_mine AND code = 'P2026001')
                          WHERE id IN (SELECT id FROM _a15_ids WHERE tbl = 'srf_balance');

UPDATE sys_task t
SET mine_id = :qa_mine,
    project_id = (SELECT id FROM prj_project WHERE mine_id = :qa_mine AND code = 'P2026001')
WHERE t.id IN (SELECT id FROM _a15_ids WHERE tbl = 'sys_task');

-- ------------------------------------------------------------
-- 6. 授权：把所有原本能进演示矿山的账号，同样授权到 QA 矿山。
--    不这样做的话，验收脚本一改 X-Mine-Id 就全变 20011/403。
-- ------------------------------------------------------------
INSERT INTO sys_mine_member (tenant_id, mine_id, user_id, scope_type, scope_id, is_active, created_by)
SELECT m.tenant_id, :qa_mine, m.user_id, m.scope_type, :qa_mine, true, 0
FROM sys_mine_member m
WHERE m.mine_id = 1 AND m.is_active AND m.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM sys_mine_member x
    WHERE x.mine_id = :qa_mine AND x.user_id = m.user_id AND x.deleted_at IS NULL);

COMMIT;

\echo '  ▶ 迁移事务已提交'

\endif

-- ============================================================================
-- 第二部分：状态报告（dry-run 与 apply 都执行，口径一致，便于对照）
-- ============================================================================
\echo ''
\echo '---- A. 演示矿山（mine 1）仍属 project 1 的行数（dry-run=待搬清单，apply 后应全为 0）----'
-- 刻意不查 _a15_ids：那是 apply 分支才建的快照表，dry-run 时不存在。
-- 这里用与搬迁完全相同的判定条件，两种模式口径一致。
SELECT 'geo_dataset' AS tbl, count(*) AS rows_left FROM geo_dataset WHERE mine_id = 1 AND project_id = 1
UNION ALL SELECT 'geo_hole',        count(*) FROM geo_hole        WHERE mine_id = 1 AND dataset_id IN (SELECT id FROM geo_dataset WHERE mine_id = 1 AND project_id = 1)
UNION ALL SELECT 'geo_sample',      count(*) FROM geo_sample      WHERE mine_id = 1 AND dataset_id IN (SELECT id FROM geo_dataset WHERE mine_id = 1 AND project_id = 1)
UNION ALL SELECT 'geo_check_issue', count(*) FROM geo_check_issue WHERE mine_id = 1 AND check_batch_id IN (SELECT id FROM geo_check_batch WHERE mine_id = 1 AND dataset_id IN (SELECT id FROM geo_dataset WHERE mine_id = 1 AND project_id = 1))
UNION ALL SELECT 'res_segment',     count(*) FROM res_segment     WHERE mine_id = 1 AND project_id = 1
UNION ALL SELECT 'res_block',       count(*) FROM res_block       WHERE mine_id = 1 AND project_id = 1
UNION ALL SELECT 'res_calc_chain',  count(*) FROM res_calc_chain  WHERE mine_id = 1 AND project_id = 1
UNION ALL SELECT 'res_section',     count(*) FROM res_section     WHERE mine_id = 1 AND series_id IN (SELECT id FROM res_section_series WHERE mine_id = 1 AND project_id = 1)
UNION ALL SELECT 'srf_point_set',   count(*) FROM srf_point_set   WHERE mine_id = 1 AND project_id = 1
UNION ALL SELECT 'srf_point',       count(*) FROM srf_point       WHERE mine_id = 1 AND point_set_id IN (SELECT id FROM srf_point_set WHERE mine_id = 1 AND project_id = 1)
UNION ALL SELECT 'srf_dtm',         count(*) FROM srf_dtm         WHERE mine_id = 1 AND project_id = 1
UNION ALL SELECT 'srf_balance',     count(*) FROM srf_balance     WHERE mine_id = 1 AND project_id = 1
ORDER BY 1;

\echo ''
\echo '---- B. 两座矿山的数据对比（关键表）----'
WITH m AS (SELECT id, code, name FROM sys_mine WHERE code IN ('DEMO', 'QA'))
SELECT m.code AS mine,
       (SELECT count(*) FROM geo_dataset  x WHERE x.mine_id = m.id) AS datasets,
       (SELECT count(*) FROM geo_hole     x WHERE x.mine_id = m.id) AS holes,
       (SELECT count(*) FROM res_segment  x WHERE x.mine_id = m.id) AS segments,
       (SELECT count(*) FROM res_block    x WHERE x.mine_id = m.id) AS blocks,
       (SELECT count(*) FROM srf_dtm      x WHERE x.mine_id = m.id) AS dtms,
       (SELECT count(*) FROM srf_point    x WHERE x.mine_id = m.id) AS points
FROM m ORDER BY m.id;

\echo ''
\echo '---- C. 跨矿引用检查（应全部为 0；非 0 说明搬漏或重映射漏）----'
SELECT 'hole→dataset' AS ref, count(*) AS bad FROM geo_hole h JOIN geo_dataset d ON d.id = h.dataset_id WHERE h.mine_id <> d.mine_id
UNION ALL SELECT 'sample→dataset',    count(*) FROM geo_sample s JOIN geo_dataset d ON d.id = s.dataset_id WHERE s.mine_id <> d.mine_id
UNION ALL SELECT 'grade→sample',      count(*) FROM geo_sample_grade g JOIN geo_sample s ON s.id = g.sample_id WHERE g.mine_id <> s.mine_id
UNION ALL SELECT 'survey→hole',       count(*) FROM geo_hole_survey v JOIN geo_hole h ON h.id = v.hole_id WHERE v.mine_id <> h.mine_id
UNION ALL SELECT 'segment→version',   count(*) FROM res_segment s JOIN geo_dataset_version v ON v.id = s.dataset_version_id WHERE s.mine_id <> v.mine_id
UNION ALL SELECT 'block→segment',     count(*) FROM res_block b JOIN res_segment s ON s.id = b.segment_id WHERE b.mine_id <> s.mine_id
UNION ALL SELECT 'dtm→point_set',     count(*) FROM srf_dtm t JOIN srf_point_set p ON p.id = t.point_set_id WHERE t.mine_id <> p.mine_id
UNION ALL SELECT 'chunk→dtm',         count(*) FROM srf_mesh_chunk c JOIN srf_dtm t ON t.id = c.dtm_id WHERE c.mine_id <> t.mine_id
UNION ALL SELECT 'layer→dtm',         count(*) FROM srf_volume_layer l JOIN srf_volume_result r ON r.id = l.volume_result_id WHERE l.mine_id <> r.mine_id
UNION ALL SELECT 'business→project',  count(*) FROM res_block b JOIN prj_project p ON p.id = b.project_id WHERE b.mine_id <> p.mine_id
UNION ALL SELECT 'chain→unit_scheme', count(*) FROM res_calc_chain c JOIN prj_unit_scheme u ON u.id = c.unit_scheme_id WHERE c.mine_id <> u.mine_id
UNION ALL SELECT 'project→crs',       count(*) FROM prj_project p JOIN prj_crs c ON c.id = p.crs_id WHERE p.mine_id <> c.mine_id
UNION ALL SELECT 'mine→crs',          count(*) FROM sys_mine s JOIN prj_crs c ON c.id = s.current_crs_id WHERE s.id <> c.mine_id
ORDER BY 1;

\echo ''
\echo '---- D. 演示矿山（mine 1）残留的 QA 项目（应为空）----'
SELECT id, code, name FROM prj_project WHERE mine_id = 1 AND code = 'P2026001';

\echo ''
\echo '---- E. 空间跨度（这才是要解决的问题：单矿山的 bounding box 不该跨千公里）----'
SELECT m.code AS mine,
       round(min(ST_X(h.collar))::numeric, 0) AS min_x, round(max(ST_X(h.collar))::numeric, 0) AS max_x,
       round(min(ST_Y(h.collar))::numeric, 0) AS min_y, round(max(ST_Y(h.collar))::numeric, 0) AS max_y,
       count(*) AS holes
FROM geo_hole h JOIN sys_mine m ON m.id = h.mine_id
WHERE h.deleted_at IS NULL
GROUP BY m.code ORDER BY m.code;

\echo ''
\if :apply
  \echo '>>> 完成。请重跑验收脚本确认（X-Mine-Id 已改为 QA 矿山）。'
\else
  \echo '>>> DRY-RUN：未做任何修改。确认 A 段清单无误后加 -v apply=1 重跑。'
\endif
