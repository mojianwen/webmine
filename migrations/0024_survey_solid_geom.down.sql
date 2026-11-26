-- ============================================================
-- webMine 0024_survey_solid_geom.down.sql
--
-- 回滚会**丢几何**：sur_solid.geom 一删，已建实体的三维形状就没了，只能重跑
-- 构体任务恢复（M5-5 之后构体会落 geom，M5-4 时期建的实体本来就空着）。
-- 这一步不 CASCADE：想清楚再执行。
--
-- 关于约束回滚：0006 的 ck_exit_control 要求"凡是假出口都必须已有控制线"，
-- 而 0024 之后库里的 pending 假出口可能还没挂线。直接加回旧约束会失败——
-- 这是**有意的**：让迁移报错，逼执行者先处理这些行（确认或删掉），
-- 而不是在 down 里静默删掉用户还没确认的出口记录。
-- ============================================================

ALTER TABLE sur_solid DROP COLUMN IF EXISTS geom;
ALTER TABLE sur_solid DROP COLUMN IF EXISTS shell_count;

ALTER TABLE sur_exit_check DROP CONSTRAINT IF EXISTS ck_exit_control;
ALTER TABLE sur_exit_check
    ADD CONSTRAINT ck_exit_control CHECK (NOT is_false_exit OR control_object_id IS NOT NULL);

DELETE FROM sys_setting
 WHERE mine_id IS NULL
   AND key IN ('survey.exitCenterTol','survey.exitNormalAngleTol',
               'survey.exitNeighborRadius','survey.overlapMinVolume');
