-- ============================================================
-- webMine 0008_indexes.up.sql
-- 补充索引、分区维护函数、清理函数、视图与物化视图
-- 由《系统概要设计说明书》5.9 节生成，勿手改结构；调整请改设计文档后重新生成。
-- ============================================================

-- ============================================================
-- webMine 0008_indexes.up.sql
-- 补充索引 + 分区维护 + 数据清理
-- 依赖：0001~0007 全部表
-- ============================================================
 
-- ---------- ① 补充查询索引（对应 2.6 的 12 类，表定义内未建的在此补）----------
-- 服务"样本不足/分区统计"：按维度分组扫小范围
CREATE INDEX idx_geo_stat_zone ON geo_stat_result (dataset_version_id, stat_type, zone_dim)
    WHERE zone_dim IS NOT NULL;

-- 服务"体检问题按级别取未忽略项"：算量/出图前的拦截查询
CREATE INDEX idx_geo_issue_blocking ON geo_check_issue (check_batch_id, object_type)
    WHERE level = 'error' AND NOT is_ignored;

-- 服务"任务中心按状态筛选（含失败与死信）"
CREATE INDEX idx_sys_task_status_time ON sys_task (mine_id, status, created_at DESC)
    WHERE status IN ('failed','dead','canceled');

-- 服务"通知未读数"（顶栏铃铛，每 60s 一次）
CREATE INDEX idx_sys_notify_unread ON sys_notification (user_id) WHERE NOT is_read;

-- 服务"块段按未计算筛选"（PG-44 块段计算页的默认视图）
CREATE INDEX idx_res_block_pending ON res_block (project_id) WHERE calc_status = 'pending' AND deleted_at IS NULL;

-- 服务"断面未闭合拦截"（F-C17 前置校验）
CREATE INDEX idx_res_section_open ON res_section (series_id) WHERE NOT is_closed;

-- 服务"实体未通过校验拦截导出"（BR-33）
CREATE INDEX idx_sur_solid_invalid ON sur_solid (mine_id) WHERE NOT is_closed OR is_self_intersect;

-- 说明：图形对象的 (mine_id, layer_id, obj_type) 与 (biz_type, biz_id) 索引已在 0001 表定义内建好，
--       此处不重复创建（避免同列重复索引拖慢导入）。
 
-- 服务"文本注记检索"（出图注记避让时按范围取文字）
CREATE INDEX idx_gfx_text ON gfx_object USING gin (attr jsonb_path_ops) WHERE obj_type = 'text';

-- ---------- ② 审计分区自动维护 ----------
CREATE OR REPLACE FUNCTION fn_ensure_audit_partition(p_base date DEFAULT current_date)
RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    v_start date := date_trunc('quarter', p_base)::date;
    v_name  text;
    i       int;
BEGIN
    FOR i IN 0..4 LOOP
        v_name := 'sys_audit_log_p'
            || to_char(v_start + (i * 3) * interval '1 month', 'YYYY"Q"Q');
        EXECUTE format(
            'CREATE TABLE IF NOT EXISTS %I PARTITION OF sys_audit_log FOR VALUES FROM (%L) TO (%L)',
            v_name,
            (v_start + (i * 3) * interval '1 month')::date,
            (v_start + ((i + 1) * 3) * interval '1 month')::date
        );
    END LOOP;
END $$;

COMMENT ON FUNCTION fn_ensure_audit_partition(date) IS '预建审计分区（当季 + 未来 4 季），cron 每日调用，幂等';

-- 审计归档：把超过保留期的分区 detach 出来（不 DELETE，避免膨胀）
CREATE OR REPLACE FUNCTION fn_archive_audit_partition(p_before date)
RETURNS TABLE(partition_name text) LANGUAGE plpgsql AS $$
DECLARE
    r       record;
    v_year  int;
    v_q     int;
    v_end   date;
BEGIN
    FOR r IN
        SELECT c.relname AS name
        FROM pg_class c
        JOIN pg_inherits i ON i.inhrelid = c.oid
        JOIN pg_class p ON p.oid = i.inhparent
        WHERE p.relname = 'sys_audit_log'
          AND c.relname ~ '^sys_audit_log_p[0-9]{4}Q[1-4]$'
    LOOP
        -- 分区名形如 sys_audit_log_p2026Q1，逐段解析出季度末日期（不用 to_date，避免格式串歧义）
        v_year := substring(r.name from 'p([0-9]{4})')::int;
        v_q    := substring(r.name from 'Q([1-4])$')::int;
        v_end  := (make_date(v_year, v_q * 3, 1) + interval '1 month - 1 day')::date;
        IF v_end <= p_before THEN
            EXECUTE format('ALTER TABLE sys_audit_log DETACH PARTITION %I', r.name);
            partition_name := r.name;
            RETURN NEXT;
        END IF;
    END LOOP;
END $$;

COMMENT ON FUNCTION fn_archive_audit_partition(date) IS '把早于给定日期的审计分区 detach（保留 ≥3 年后再调用）';

-- ---------- ③ 任务与事件清理 ----------
CREATE OR REPLACE FUNCTION fn_purge_expired_tasks(p_retain_days int DEFAULT 90)
RETURNS integer LANGUAGE plpgsql AS $$
DECLARE v_deleted integer;
BEGIN
    -- 事件先删（外键 CASCADE 亦可，但显式删除便于统计）
    DELETE FROM sys_task_event e
    USING sys_task t
    WHERE e.task_id = t.id
      AND t.status IN ('succeeded','failed','canceled','dead')
      AND t.finished_at < now() - make_interval(days => p_retain_days);
    GET DIAGNOSTICS v_deleted = ROW_COUNT;
 
    DELETE FROM sys_task t
    WHERE t.status IN ('succeeded','failed','canceled','dead')
      AND t.finished_at < now() - make_interval(days => p_retain_days);
    RETURN v_deleted;
END $$;

COMMENT ON FUNCTION fn_purge_expired_tasks(int) IS '清理 90 天前的已结束任务与事件（F-A08 保留期）';

CREATE OR REPLACE FUNCTION fn_purge_expired_files(p_retain_days int DEFAULT 7)
RETURNS integer LANGUAGE plpgsql AS $$
DECLARE v_deleted integer;
BEGIN
    DELETE FROM sys_file
    WHERE ref_count <= 0
      AND expire_at IS NOT NULL
      AND expire_at < now() - make_interval(days => p_retain_days);
    GET DIAGNOSTICS v_deleted = ROW_COUNT;
    RETURN v_deleted;
END $$;

COMMENT ON FUNCTION fn_purge_expired_files(int) IS '清理过期且无引用的文件元数据（物理文件由应用侧删除）';

-- ---------- ④ 物化视图并发刷新所需的唯一索引（见 5.10） ----------
-- 建在 5.10 的物化视图上，此处只作位置说明：唯一索引必须在 REFRESH ... CONCURRENTLY 之前存在。
-- ============================================================
-- 视图 1/5  v_res_segment_grade  矿段加权品位汇总
-- 用途：PG-42 矿段列表、F-C06 矿段表导出；一次查询给出矿段 + 加权品位 + 理由链条数
-- ============================================================
CREATE OR REPLACE VIEW v_res_segment_grade AS
SELECT
    s.id                     AS segment_id,
    s.mine_id,
    s.project_id,
    s.segment_no,
    h.hole_no,
    s.depth_from,
    s.depth_to,
    s.seg_length,
    s.waste_length,
    s.grades,
    s.reserve_category,
    s.delineate_mode,
    s.is_manual,
    s.is_below_cutoff,
    cs.code                  AS cutoff_code,
    cs.element_code,
    cs.cutoff_grade,
    (SELECT count(*) FROM res_segment_evidence e WHERE e.segment_id = s.id) AS evidence_count,
    s.created_at
FROM res_segment s
JOIN geo_hole h          ON h.id = s.hole_id
JOIN res_cutoff_scheme cs ON cs.id = s.cutoff_scheme_id
WHERE s.deleted_at IS NULL
  AND s.status = 'valid';

COMMENT ON VIEW v_res_segment_grade IS '矿段加权品位汇总视图：矿段 + 孔号 + 理由链条数，供 PG-42 与矿段表导出';

-- ============================================================
-- 视图 2/5  v_res_block_chain  块段计算链视图
-- 用途：PG-45 块段报告、AC-06"三次点击查到样品明细"的第二跳
-- ============================================================
CREATE OR REPLACE VIEW v_res_block_chain AS
SELECT
    b.id                     AS block_id,
    b.mine_id,
    b.project_id,
    b.block_no,
    b.reserve_category,
    b.source_mode,
    b.is_extrapolated,
    bc.id                    AS block_calc_id,
    bc.area_value,
    bc.area_type,
    bc.thickness_true,
    bc.thickness_vertical,
    bc.thickness_horizontal,
    bc.thickness_used,
    bc.thickness_source,
    bc.volume,
    bc.density,
    bc.tonnage,
    bc.grades,
    bc.metal_mass,
    c.id                     AS chain_id,
    c.code                   AS chain_code,
    c.thickness_type,
    c.projection_type,
    c.ore_dip,
    c.density_mode,
    c.volume_formula,
    c.dataset_version_id,
    c.cutoff_scheme_id,
    c.unit_factor_id,
    c.software_version,
    c.created_at             AS calculated_at
FROM res_block b
JOIN res_block_calc bc ON bc.block_id = b.id
JOIN res_calc_chain c  ON c.id = bc.chain_id
WHERE b.deleted_at IS NULL
  AND bc.is_valid;

COMMENT ON VIEW v_res_block_chain IS '块段计算链视图：结果与口径一次取出，报告"计算依据页"直接读它（BR-01）';

-- ============================================================
-- 视图 3/5  v_sur_tunnel_length  巷道长度与工程量统计
-- 用途：PG-62/63 巷道统计、矿长看板、月度报表
-- ============================================================
CREATE OR REPLACE VIEW v_sur_tunnel_length AS
SELECT
    t.mine_id,
    t.project_id,
    t.level_id,
    lv.code                  AS level_code,
    lv.elevation             AS level_elevation,
    t.tunnel_type,
    count(*)                 AS tunnel_count,
    sum(t.length)            AS total_length,
    avg(t.length)            AS avg_length,
    count(*) FILTER (WHERE sol.is_closed AND NOT sol.is_self_intersect) AS valid_solid_count,
    sum(sol.volume)          AS total_solid_volume
FROM sur_tunnel t
LEFT JOIN prj_level lv ON lv.id = t.level_id
LEFT JOIN sur_solid sol ON sol.tunnel_id = t.id AND sol.deleted_at IS NULL
WHERE t.deleted_at IS NULL
GROUP BY t.mine_id, t.project_id, t.level_id, lv.code, lv.elevation, t.tunnel_type;

COMMENT ON VIEW v_sur_tunnel_length IS '巷道长度与实体体积统计视图：按中段/类型汇总，供看板与月报';

-- ============================================================
-- 物化视图 4/5  mv_res_reserve_by_category  储量按类别汇总
-- 刷新：储量成果发布后触发（事件驱动），或每日 03:30 兜底
-- ============================================================
CREATE MATERIALIZED VIEW mv_res_reserve_by_category AS
SELECT
    rv.mine_id,
    rv.project_id,
    rv.id                    AS reserve_version_id,
    rv.code                  AS reserve_code,
    rv.calc_method,
    bc.reserve_category,
    count(*)                 AS block_count,
    sum(bc.volume)           AS volume,
    sum(bc.tonnage)          AS tonnage,
    max(rv.approved_at)      AS approved_at,
    rv.status
FROM res_reserve_version rv
JOIN res_block_calc bc ON bc.project_id = rv.project_id
WHERE rv.deleted_at IS NULL
GROUP BY rv.mine_id, rv.project_id, rv.id, rv.code, rv.calc_method, bc.reserve_category, rv.status;

-- 说明：金属量按矿种元素不同，不在视图里写死元素名；需要金属量汇总时按元素展开（见 v_res_metal_by_element 的
--       jsonb_each_text 写法），本视图只保证「体积 + 吨位 + 类别」的稳定汇总口径。
 
CREATE UNIQUE INDEX uq_mv_reserve_category
    ON mv_res_reserve_by_category (reserve_version_id, reserve_category);

COMMENT ON MATERIALIZED VIEW mv_res_reserve_by_category IS '储量按类别汇总物化视图：报告首页与矿长看板的取数源（按类别分列，不允许只给总量）';

-- 刷新方式（任务成功后调用；并发刷新不阻塞读）
-- REFRESH MATERIALIZED VIEW CONCURRENTLY mv_res_reserve_by_category;
 
-- ============================================================
-- 物化视图 5/5  mv_geo_dataset_health  数据集健康度概览
-- 刷新：每次数据集版本提交后 + 每日 03:40 兜底
-- ============================================================
CREATE MATERIALIZED VIEW mv_geo_dataset_health AS
SELECT
    d.mine_id,
    d.id                     AS dataset_id,
    d.code                   AS dataset_code,
    d.current_version_id,
    v.version_no,
    -- 用标量子查询避免"样品 × 问题"的笛卡尔放大（200 万样品 × N 条问题会直接打爆）
    (SELECT count(*) FROM geo_hole h
      WHERE h.dataset_id = d.id AND h.deleted_at IS NULL)            AS hole_count,
    (SELECT count(*) FROM geo_sample s
      WHERE s.dataset_id = d.id AND s.deleted_at IS NULL)            AS sample_count,
    (SELECT coalesce(sum(s.sample_length), 0) FROM geo_sample s
      WHERE s.dataset_id = d.id AND s.deleted_at IS NULL)            AS total_length,
    (SELECT count(*) FROM geo_sample_grade g
      WHERE g.dataset_id = d.id AND g.grade_value IS NULL)           AS null_grade_count,
    (SELECT count(*) FROM geo_check_issue i
      WHERE i.mine_id = d.mine_id AND i.level = 'error' AND NOT i.is_ignored) AS blocking_issue_count,
    (SELECT q.score FROM geo_quality_report q
      WHERE q.dataset_version_id = d.current_version_id
      ORDER BY q.created_at DESC LIMIT 1)                            AS quality_score
FROM geo_dataset d
LEFT JOIN geo_dataset_version v ON v.id = d.current_version_id
WHERE d.deleted_at IS NULL;

CREATE UNIQUE INDEX uq_mv_dataset_health ON mv_geo_dataset_health (dataset_id);

COMMENT ON MATERIALIZED VIEW mv_geo_dataset_health IS '数据集健康度物化视图：孔数/样品数/进尺/空品位/阻断问题/质量评分，供工作台 KPI 卡';

-- ============================================================
-- 视图 6/6  v_res_metal_by_element  金属量按元素展开
-- 用途：储量表与看板按元素取金属量；元素清单随矿种变化，故用 jsonb 展开而非固定列
-- ============================================================
CREATE OR REPLACE VIEW v_res_metal_by_element AS
SELECT
    bc.mine_id,
    bc.project_id,
    bc.chain_id,
    b.block_no,
    b.reserve_category,
    e.key                    AS element_code,
    (e.value)::numeric       AS metal_mass,
    bc.tonnage,
    (bc.grades ->> e.key)::numeric AS grade_value
FROM res_block_calc bc
JOIN res_block b ON b.id = bc.block_id
CROSS JOIN LATERAL jsonb_each_text(bc.metal_mass) AS e(key, value)
WHERE bc.is_valid AND b.deleted_at IS NULL;

COMMENT ON VIEW v_res_metal_by_element IS '金属量按元素展开视图：jsonb 展开为行，供按元素汇总与报表取数';
