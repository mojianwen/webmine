-- 0021_res_block_floor
-- 问题：块段三维棱柱的竖向定位原本只有一条路——prj_level.elevation（中段标高）。
--       实测 prj_level 全表 0 行、5 个块段的 level_id 全为 NULL，于是所有块段都落进
--       "未定位层"，三维里根本画不出来。B-06 的验收要求是"块段棱柱不再靠矿段中点推算"，
--       也就是要给一个**说得清来源**的底板高程，而不是随便找个近似值塞进去。
--
-- 处理：res_block 增 3 列。
--   floor_elevation 底板高程（显示口径：棱柱从底板向上挤出 thickness_vertical）
--   floor_source    来源：level（中段标高）/ segment（矿段推算）/ manual（人工）
--   floor_filled_at 回填时间（一眼看出是不是陈旧值）
--
-- 为什么存"底板"而不是"顶板"：
--   docs/08-S3 已经把显示口径钉死为"底板 = 中段标高，向上挤出"，三维与页面必须同口径，
--   否则同一块段会有两个高度。而矿段推算天然给出的是顶板（孔口 Z − 段起点深度），
--   换算（顶板 − 垂直厚度 = 底板）只在回填那一处做一次，前端不出现第二套算法。
--
-- 为什么允许 NULL：
--   没有中段、没有关联矿段、没有计算厚度的块段，给不出可靠高程。这时宁可空着、
--   让三维进"未定位层"并报 issue，也不要塞全场平均值——塞了以后画面里是一片整齐的
--   方块，看不出哪一块是猜的，这正是"错得不报错"。
--
-- 为什么成对约束：
--   只写高程不写来源，等于"有数但说不出来历"，比没有更糟；只写来源不写高程则是半行脏数据。

BEGIN;

ALTER TABLE res_block
    ADD COLUMN floor_elevation numeric(12,3),
    ADD COLUMN floor_source    varchar(16),
    ADD COLUMN floor_filled_at timestamptz;

ALTER TABLE res_block
    ADD CONSTRAINT ck_block_floor_source
    CHECK (floor_source IS NULL OR floor_source IN ('level', 'segment', 'manual'));

ALTER TABLE res_block
    ADD CONSTRAINT ck_block_floor_pair
    CHECK ((floor_elevation IS NULL AND floor_source IS NULL)
        OR (floor_elevation IS NOT NULL AND floor_source IS NOT NULL));

COMMENT ON COLUMN res_block.floor_elevation IS '底板高程（m）：三维棱柱的起算面；来源见 floor_source，NULL 表示给不出可靠值';
COMMENT ON COLUMN res_block.floor_source IS '底板高程来源：level 中段标高 / segment 矿段推算（孔口 Z − 段起点深度 − 垂直厚度）/ manual 人工';
COMMENT ON COLUMN res_block.floor_filled_at IS '底板高程回填时间；中段或矿段改动后应重新回填';

COMMIT;
