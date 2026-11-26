-- 0025_survey_grade_line 腰线生成（E09 / ALG-25）的前置结构
--
-- 三处改动，每处都有具体原因，不是"顺手加宽/加列"：
--
--   ① sur_grade_line.tunnel_id 是 NOT NULL 外键指向 sur_tunnel，而 M5 至今没有
--      sur_tunnel 的写入路径。本批改走"从导线派生巷道"，派生要把 sur_traverse.code
--      写进 sur_tunnel.tunnel_no，两者宽度必须一致（64 vs 32）——否则编号稍长
--      就直接 22001（值过长），而错误信息里看不到"宽度"两个字。
--
--   ② 派生关系要显式落一列 source_traverse_id。只用 tunnel_no = code 匹配，
--      导线编号一旦被改，巷道就悄悄与测站断了联系，而腰线生成报的是
--      "0 个测站"——用户会去 PG-60 反复确认测站明明都在。
--
--   ③ sur_grade_line.avg_slope / max_slope 的列注释写"（%）"，而 ALG-25 C4 要求
--      **存小数**（0.005 = 5‰）。注释不改，下一个开发者照注释写 5，界面上就变成
--      500%。同时给 slope_direction 加白名单：设计单测要点①明确要求 flat
--      （水平腰线），三值缺一不可。

-- ① 巷道编号与导线编号同宽
ALTER TABLE sur_tunnel ALTER COLUMN tunnel_no TYPE varchar(64);

-- ② 派生来源
ALTER TABLE sur_tunnel
    ADD COLUMN IF NOT EXISTS source_traverse_id bigint
        REFERENCES sur_traverse (id) ON DELETE SET NULL;

COMMENT ON COLUMN sur_tunnel.source_traverse_id IS
    '派生来源导线（一条导线 = 一段巷道）。为空表示不是本批派生出来的（历史或手工建）';

CREATE INDEX IF NOT EXISTS idx_sur_tunnel_source_traverse
    ON sur_tunnel (source_traverse_id) WHERE deleted_at IS NULL;

-- ③ 腰线列的语义修正
ALTER TABLE sur_grade_line ALTER COLUMN code TYPE varchar(64);
ALTER TABLE sur_grade_line ALTER COLUMN densify_dist SET DEFAULT 5;

ALTER TABLE sur_grade_line DROP CONSTRAINT IF EXISTS ck_grade_direction;
ALTER TABLE sur_grade_line
    ADD CONSTRAINT ck_grade_direction CHECK (
        slope_direction IS NULL OR slope_direction IN ('up', 'down', 'flat')
    );

COMMENT ON COLUMN sur_grade_line.avg_slope IS
    '平均坡度（**小数**，0.005 = 5‰ = 0.5%；有符号，下坡为负）。ALG-25 C4：不允许存 5，5 无法区分 5% 与 5‰';
COMMENT ON COLUMN sur_grade_line.max_slope IS
    '实测最大段坡度（**小数**，取绝对值，覆盖参数默认上限）。超 survey.slopeMaxPercent 时告警 70007，不阻断';
COMMENT ON COLUMN sur_grade_line.slope_direction IS
    '坡向：up 上坡 / down 下坡 / flat 水平（flat 不能省：水平腰线是合法结果，不是异常）';
COMMENT ON COLUMN sur_grade_line.densify_dist IS
    '点加密距离（m，加密后点距不得大于该值）。默认取设计 ALG-25 的 5.0；落库的 geom 已按它加密';
COMMENT ON COLUMN sur_grade_line.code IS
    '腰线编号（巷道内唯一）。留空取 GL-<巷道编号>；同巷道同编号重新生成会覆盖';
