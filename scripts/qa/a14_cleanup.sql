-- a14_cleanup.sql  A-14 数据清理：体检链路只保留"当前批次"
--
-- 背景：开发库 mine_id=1 下积累了三类历史残留
--   1) geo_check_batch 13 个批次（QA 造数回归一晚连跑 6 次，每次都建批次）
--   2) geo_check_issue 5071 条明细（其中 no_density 4000 条，是被 maxIssuePerType=500 截断的造数产物）
--   3) geo_quality_report 14 份（同一批次重复生成 3 次，分数完全一样）
--
-- 为什么明细不能单独删：体检页先列批次（显示 error/warn/info 计数），点进去再查明细。
-- 只删明细留批次 = 页面显示"500 条警告"、点进去空白，比不清理更糟。所以按批次整体处置。
--
-- 保留规则（每个数据集各留一份）：
--   geo_check_batch     → 最新一个 succeeded 批次（running 的不动）
--   geo_check_issue     → 跟随批次级联
--   geo_quality_report  → 最新一份
--
-- 用法：
--   dry-run（默认，只打印清单）：
--     psql -h localhost -U postgres -d webmine -f scripts/qa/a14_cleanup.sql
--   真删：
--     psql -h localhost -U postgres -d webmine -v apply=1 -f scripts/qa/a14_cleanup.sql
--
-- 幂等：重复执行时待删集合为空，DELETE 影响 0 行；备份表只建一次、只补不重复。
-- 可回退：删除前把将被删的行整行复制到 _bak_a14_*（含主键），需要还原时直接 INSERT ... SELECT 回去。

\set ON_ERROR_STOP on

-- ------------------------------------------------------------
-- 1. 备份表（只建一次，含主键；不复制外键与索引，避免与源表冲突）
-- ------------------------------------------------------------
DO $$
BEGIN
    IF to_regclass('public._bak_a14_check_batch') IS NULL THEN
        CREATE TABLE _bak_a14_check_batch (LIKE geo_check_batch INCLUDING DEFAULTS);
        ALTER TABLE _bak_a14_check_batch ADD PRIMARY KEY (id);
        CREATE TABLE _bak_a14_check_issue (LIKE geo_check_issue INCLUDING DEFAULTS);
        ALTER TABLE _bak_a14_check_issue ADD PRIMARY KEY (id);
        CREATE TABLE _bak_a14_quality_report (LIKE geo_quality_report INCLUDING DEFAULTS);
        ALTER TABLE _bak_a14_quality_report ADD PRIMARY KEY (id);
        RAISE NOTICE '备份表已创建：_bak_a14_check_batch / _bak_a14_check_issue / _bak_a14_quality_report';
    END IF;
END $$;

-- ------------------------------------------------------------
-- 2. 待删集合（视图，便于 dry-run 核对）
-- ------------------------------------------------------------
CREATE OR REPLACE VIEW _a14_drop_batch AS
SELECT b.id
FROM geo_check_batch b
WHERE b.status <> 'running'
  AND b.id <> (
        SELECT b2.id FROM geo_check_batch b2
        WHERE b2.dataset_id = b.dataset_id AND b2.status = 'succeeded'
        ORDER BY b2.id DESC LIMIT 1
  );

CREATE OR REPLACE VIEW _a14_drop_report AS
SELECT r.id
FROM geo_quality_report r
WHERE r.id <> (
        SELECT r2.id FROM geo_quality_report r2
        WHERE r2.dataset_id = r.dataset_id
        ORDER BY r2.id DESC LIMIT 1
  );

-- ------------------------------------------------------------
-- 3. 清单（dry-run 与 apply 都会打印，便于事后对账）
-- ------------------------------------------------------------
\echo ''
\echo '===== 待删批次 ====='
SELECT b.id AS batch_id, b.dataset_id, b.status,
       b.error_count AS err, b.warn_count AS warn, b.info_count AS info,
       (SELECT count(*) FROM geo_check_issue i WHERE i.check_batch_id = b.id) AS issues,
       to_char(b.created_at, 'MM-DD HH24:MI') AS created
FROM geo_check_batch b
WHERE b.id IN (SELECT id FROM _a14_drop_batch)
ORDER BY b.id;

\echo '===== 待删质量报告 ====='
SELECT r.id, r.dataset_id, r.check_batch_id, r.score,
       to_char(r.created_at, 'MM-DD HH24:MI') AS created
FROM geo_quality_report r
WHERE r.id IN (SELECT id FROM _a14_drop_report)
ORDER BY r.id;

\echo '===== 保留（当前批次） ====='
SELECT b.id AS batch_id, b.dataset_id, b.error_count AS err, b.warn_count AS warn,
       b.info_count AS info,
       (SELECT count(*) FROM geo_check_issue i WHERE i.check_batch_id = b.id) AS issues
FROM geo_check_batch b
WHERE b.status = 'succeeded'
  AND b.id = (SELECT b2.id FROM geo_check_batch b2
              WHERE b2.dataset_id = b.dataset_id AND b2.status = 'succeeded'
              ORDER BY b2.id DESC LIMIT 1)
ORDER BY b.dataset_id;

\echo '===== 清理前总量 ====='
SELECT (SELECT count(*) FROM geo_check_batch)       AS batches,
       (SELECT count(*) FROM geo_check_issue)       AS issues,
       (SELECT count(*) FROM geo_quality_report)    AS reports;

-- ------------------------------------------------------------
-- 4. 执行（仅在 -v apply=1 时）
-- ------------------------------------------------------------
\if :{?apply}
\echo '===== APPLY：开始备份并删除 ====='
BEGIN;

-- 4.1 备份将被删的行（先明细、后批次，保证外键顺序；ON CONFLICT 保证幂等）
INSERT INTO _bak_a14_check_issue
SELECT * FROM geo_check_issue
WHERE check_batch_id IN (SELECT id FROM _a14_drop_batch)
ON CONFLICT (id) DO NOTHING;

INSERT INTO _bak_a14_check_batch
SELECT * FROM geo_check_batch
WHERE id IN (SELECT id FROM _a14_drop_batch)
ON CONFLICT (id) DO NOTHING;

INSERT INTO _bak_a14_quality_report
SELECT * FROM geo_quality_report
WHERE id IN (SELECT id FROM _a14_drop_report)
ON CONFLICT (id) DO NOTHING;

-- 4.2 先删报告（其 check_batch_id 是 ON DELETE SET NULL，若先删批次会丢关联线索）
DELETE FROM geo_quality_report WHERE id IN (SELECT id FROM _a14_drop_report);

-- 4.3 再删批次（明细随 ON DELETE CASCADE 一起走）
DELETE FROM geo_check_batch WHERE id IN (SELECT id FROM _a14_drop_batch);

COMMIT;

\echo '===== 清理后总量 ====='
SELECT (SELECT count(*) FROM geo_check_batch)       AS batches,
       (SELECT count(*) FROM geo_check_issue)       AS issues,
       (SELECT count(*) FROM geo_quality_report)    AS reports;
\else
\echo ''
\echo '>>> DRY-RUN：未做任何修改。确认清单无误后加 -v apply=1 重跑。'
\endif

-- ------------------------------------------------------------
-- 5. 离群孔复核（只查不删）
--    参照点取南坪（dataset 5）钻孔质心；DQ-17 记的是 dataset 1 的孔
--    (452000, 3000000) 距矿区 48 km —— 该数据集已在 11-21 整改中删除。
--    这里顺带把"是否仍有超出 5 km 的孔"变成可重复核对的一句话。
-- ------------------------------------------------------------
\echo '===== 离群孔复核（阈值 5 km） ====='
WITH c AS (
    SELECT ST_Centroid(ST_Collect(collar)) AS p
    FROM geo_hole
    WHERE deleted_at IS NULL AND dataset_id = 5
)
SELECT h.dataset_id, h.hole_no,
       round(ST_X(h.collar)::numeric, 1) AS e,
       round(ST_Y(h.collar)::numeric, 1) AS n,
       round((ST_Distance(h.collar::geometry, c.p::geometry))::numeric, 1) AS dist_m
FROM geo_hole h, c
WHERE h.deleted_at IS NULL
  AND ST_Distance(h.collar::geometry, c.p::geometry) > 5000
ORDER BY dist_m DESC;
