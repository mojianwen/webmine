-- 0012_res_segment_overlap_valid
-- 问题：0004 的 ex_res_segment_overlap 是「无条件」排他约束：
--         EXCLUDE USING gist (hole_id WITH =, cutoff_scheme_id WITH =, depth_range WITH &&)
--       它把 superseded / obsolete 的历史矿段也算进去。
--       而 M3 的覆盖语义是「旧段置 superseded，历史不删」（BR-01 可追溯，F-C06），
--       于是「同方案同孔重新圈矿」必然 23P01 失败——旧段还占着同一段区间。
--       手工改边界（PATCH）同样被历史段挡住，功能实际不可用。
-- 处理：把约束改成「部分排他约束」，只约束 status='valid' 且未软删的行。
--       PostgreSQL 的 EXCLUDE 支持 WHERE 谓词（9.0 起），语义正是「只对满足条件的行做互斥判定」。
-- 影响面：只动 M3 的 res_segment，M1/M2 的表与约束完全不碰。
ALTER TABLE res_segment DROP CONSTRAINT IF EXISTS ex_res_segment_overlap;

ALTER TABLE res_segment
    ADD CONSTRAINT ex_res_segment_overlap
    EXCLUDE USING gist (hole_id WITH =, cutoff_scheme_id WITH =, depth_range WITH &&)
    WHERE (status = 'valid' AND deleted_at IS NULL);

COMMENT ON CONSTRAINT ex_res_segment_overlap ON res_segment IS
    '同一方案同一孔的有效矿段不得重叠；历史段（superseded/obsolete）与已软删行不参与判定，以便重新圈矿与手工调整';
