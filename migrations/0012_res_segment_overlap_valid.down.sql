-- 0012_res_segment_overlap_valid（回退）
-- 注意：若库里已有「同方案同孔、有效段与历史段区间重叠」的数据，回退会失败——这是有意的：
-- 先人工清理这些历史段，再回退结构，避免约束一加就把库里的存量数据判成脏数据。
-- 清理口径（按需执行）：
--   SELECT hole_id, cutoff_scheme_id, count(*) FROM res_segment
--    WHERE deleted_at IS NULL GROUP BY 1,2 HAVING count(*) > 1;
ALTER TABLE res_segment DROP CONSTRAINT IF EXISTS ex_res_segment_overlap;

ALTER TABLE res_segment
    ADD CONSTRAINT ex_res_segment_overlap
    EXCLUDE USING gist (hole_id WITH =, cutoff_scheme_id WITH =, depth_range WITH &&);

COMMENT ON CONSTRAINT ex_res_segment_overlap ON res_segment IS
    '同一方案同一孔矿段不得重叠（含历史段）';
