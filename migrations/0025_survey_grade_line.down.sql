-- 0025 回滚：撤掉腰线批次的列宽、派生列与注释修正。
--
-- 注意两处**会失败**的回滚，这是故意的：
--
--   ① tunnel_no 缩回 varchar(32)：只要库里有一条编号超过 32 字符的巷道就报
--      22001。此时正确做法是先把那些巷道改名，而不是让回滚静默截断——
--      截断后编号冲突会让两条巷道撞唯一索引。
--   ② code 缩回 varchar(32)：同上。
--
-- 列注释回滚到 0006 的原文（写"%"的那一版）。注释错了是这次要修的东西，
-- 但回滚要回到迁移前的状态，不能留一半新一半旧。

DROP INDEX IF EXISTS idx_sur_tunnel_source_traverse;
ALTER TABLE sur_tunnel DROP COLUMN IF EXISTS source_traverse_id;
ALTER TABLE sur_tunnel ALTER COLUMN tunnel_no TYPE varchar(32);

ALTER TABLE sur_grade_line DROP CONSTRAINT IF EXISTS ck_grade_direction;
ALTER TABLE sur_grade_line ALTER COLUMN code TYPE varchar(32);
ALTER TABLE sur_grade_line ALTER COLUMN densify_dist SET DEFAULT 1;

COMMENT ON COLUMN sur_grade_line.avg_slope IS '平均坡度（%）';
COMMENT ON COLUMN sur_grade_line.max_slope IS '最大坡度（%，超 15% 需警告）';
COMMENT ON COLUMN sur_grade_line.slope_direction IS '坡向：up 上坡 / down 下坡';
COMMENT ON COLUMN sur_grade_line.densify_dist IS '点加密距离（m，加密后点距不得大于该值）';
COMMENT ON COLUMN sur_grade_line.code IS '腰线编号';
