-- ============================================================
-- webMine 0022_srf_balance_meta.up.sql
-- srf_balance 补齐"可追溯 + 可失格"两件事（B-05 土方平衡）
--
-- 为什么需要这一版：
--   0005 建的 srf_balance 只有计算数值，没有 params 也没有 is_valid，
--   于是两件事在业务上做不到：
--     ① 说不清这个标高是"什么容差、算了几轮、范围多大、按哪一版 DTM"求出来的；
--     ② DTM 重算/删除后，旧平衡结果只能两种处理——留着（假装还有效）或删掉
--        （历史留痕丢失）。srf_volume_result 用 is_valid 解决了，这里对齐。
--
-- 顺带把三个数值列补成 NOT NULL DEFAULT 0：
--   同结构的 srf_volume_result 早就是 NOT NULL DEFAULT 0，srf_balance 是可空。
--   可空会让 GORM 扫描时报 "converting NULL to float64 is unsupported"，
--   而且"挖方为空"和"挖方为 0"在报告上是两种意思，不该混。
--   该表此前未写入过任何行（M4 之前 srf_* 全空），加 NOT NULL 无回填风险。
-- ============================================================

ALTER TABLE srf_balance
    ALTER COLUMN clip_volume   SET DEFAULT 0,
    ALTER COLUMN clip_volume   SET NOT NULL,
    ALTER COLUMN fill_volume   SET DEFAULT 0,
    ALTER COLUMN fill_volume   SET NOT NULL,
    ALTER COLUMN balance_error SET DEFAULT 0,
    ALTER COLUMN balance_error SET NOT NULL,
    ADD COLUMN params   jsonb   NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN is_valid boolean NOT NULL DEFAULT true;

-- 挖填量按定义非负；误差是绝对量，也非负。
-- 加约束是为了让"符号写反"这种错在 INSERT 就炸，而不是等报告出来才发现净方量方向不对。
ALTER TABLE srf_balance
    ADD CONSTRAINT ck_balance_volumes_nonneg CHECK (clip_volume >= 0 AND fill_volume >= 0),
    ADD CONSTRAINT ck_balance_error_nonneg  CHECK (balance_error >= 0),
    -- elevation 模式必须带标高；balance 模式不该带（带了说明调用方自己也没想清要哪种）
    ADD CONSTRAINT ck_balance_target_pair
        CHECK ((target_mode = 'elevation' AND target_elevation IS NOT NULL)
            OR (target_mode = 'balance'   AND target_elevation IS NULL));

-- 列表页按 DTM 过滤 + 详情页按时间倒序，两个查询都吃这个索引。
CREATE INDEX ix_srf_balance_dtm ON srf_balance (mine_id, dtm_id, id DESC);
-- 失格扫描（DTM 重算/删除时批量置 false）只关心有效行。
CREATE INDEX ix_srf_balance_valid ON srf_balance (mine_id) WHERE is_valid;

COMMENT ON COLUMN srf_balance.params IS '计算参数与诊断（容差/范围面积/面数/DTM 版本/失效原因）；失效原因写 invalidReason';
COMMENT ON COLUMN srf_balance.is_valid IS '输入 DTM 变更（重算/删除）后置 false：数值保留作历史，不再代表当前图形';
