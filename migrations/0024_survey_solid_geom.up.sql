-- ============================================================
-- webMine 0024_survey_solid_geom.up.sql
-- M5-5（E07 出口检查 + E08 岔口裁剪）：实体几何落库、出口约束修正、判定阈值
--
-- ① 为什么必须加 geom 列：
--    M5-4 只落了面数/体积/包围盒，几何本身留在内存里就丢了（file_id 也空着）。
--    E07 要做"边-面邻接 → 找出口环"，E08 要把实体送进 CG_3DDifference 做布尔差集，
--    两者都必须先把 PolyhedralSurface 拿到手。没有这一列，出口检查只能在构体那一次
--    任务里顺带跑，事后既查不了也复核不了；而"确认假出口后重跑检查"（API-144）
--    本来就发生在另一次请求里。
--
--    为什么不落文件（sur_solid.file_id 指向 sys_file）：
--    实体几何是算量的直接输入，布尔运算需要它在库里。落成文件后每次裁剪都要
--    "读文件 → 拼 WKT → 送 SFCGAL"，中间任何一步的坐标精度损失都不会被发现，
--    而体积对不上时根本分不清是算法错还是传输错。文件留给 glTF 渲染产物，
--    几何真值留在库里。
--
--    PolyhedralSurfaceZ 而不是 GEOMETRYCOLLECTION/MultiPolygon：
--    CG_MakeSolid 接受 PolyhedralSurface 并声明成 solid，MultiPolygon 不行。
--
-- ② 为什么要放宽 ck_exit_control：
--    0006 的约束是 `NOT is_false_exit OR control_object_id IS NOT NULL`，
--    含义是"凡是假出口就必须已经挂上控制线"。但 ALG-23 的流程偏偏是
--    先检出假出口（status='pending'，此时还没有控制线）、用户再去画线确认。
--    照原约束，检测这一步就插不进去——等于"必须先有答案才能提出问题"。
--    改成：挂控制线的义务落在**确认**这一刻，即 confirmed 的假出口必须有控制线；
--    pending 允许暂时没有，rejected 是"误判"本来就不需要线。
--
-- ③ 为什么阈值进 sys_setting：
--    ALG-23 C2 明确"d 与 ang 两个阈值都从 sys_setting 取，不硬编码"。
--    现场巷道尺寸差异大（2 m 小断面 vs 6 m 大断面），0.5 m 邻域对大断面偏小。
--    mine_id 为 NULL 表示全局默认，矿山级设置可覆盖。
-- ============================================================

ALTER TABLE sur_solid
    ADD COLUMN IF NOT EXISTS geom geometry(PolyhedralSurfaceZ, 0);

COMMENT ON COLUMN sur_solid.geom IS
    '实体几何（PolyhedralSurfaceZ，世界坐标）。ALG-23 出口检查与 ALG-24 布尔裁剪的输入；M5-4 之前只落体积不落几何，M5-5 补上';

-- 壳数：这个几何是几块互不相连的实心体。
--
-- 为什么需要一列来记：SFCGAL 的布尔运算（CG_3DIntersection / CG_3DDifference /
-- CG_3DUnion）与求体积（CG_Volume）内部都会先 CG_MakeSolid，而一个 SOLID
-- **必须是单壳**。支巷完全贯穿主干时，差集把主干切成左右两段，结果是一张
-- 两壳的闭合曲面——此后这条实体送进任何布尔运算都会抛
-- "Solid is invalid: shell 0 is not connected"，而不是给个数字。
--
-- 记在库上而不是每次靠 SFCGAL 抛异常去发现：异常会以"任务失败 + 一句 CGAL
-- 英文"的形式冒到前端，用户看不出是自己上一步把它裁断了。有了这一列，
-- 服务层能在提交阶段就说清"这条实体已成碎块，先归并再算"。
--
-- 默认 1 对存量行成立：M5-4 的构体要么单断面序列（1 壳），要么是两条巷道的
-- CG_3DUnion（相交即连通，仍是 1 壳）。
ALTER TABLE sur_solid
    ADD COLUMN IF NOT EXISTS shell_count int NOT NULL DEFAULT 1;

COMMENT ON COLUMN sur_solid.shell_count IS
    '几何的连通壳数。>1 表示已被裁剪成互不相连的碎块，不能再参与 SFCGAL 布尔运算（ALG-24）';

-- 约束重建：先删旧名再加新名（PostgreSQL 不支持 ALTER CONSTRAINT 改表达式）
ALTER TABLE sur_exit_check DROP CONSTRAINT IF EXISTS ck_exit_control;
ALTER TABLE sur_exit_check
    ADD CONSTRAINT ck_exit_control CHECK (
        NOT (status = 'confirmed' AND is_false_exit) OR control_object_id IS NOT NULL
    );

COMMENT ON CONSTRAINT ck_exit_control ON sur_exit_check IS
    '确认的假出口必须挂控制线；pending 允许暂缺（检出时还没画线），rejected 表示误判不需要线';

-- 判定依据留痕：d / 夹角 / 环边数 / 找到的邻居。
--
-- 设计给的输出字段只有 exit_point / is_false_exit / control_object_id / status，
-- 这四项能回答"判了什么"，回答不了"凭什么"。现场质疑"这个口明明是出口"时，
-- 有这三个数就能直接对上：距离 0.21 m、夹角 3.2°、24 条边——而不是重跑一遍
-- 检查（几何可能已经被裁剪改过，重跑出来的数不一定还原当时的情形）。
ALTER TABLE sur_exit_check ADD COLUMN IF NOT EXISTS check_meta jsonb;

COMMENT ON COLUMN sur_exit_check.check_meta IS
    '出口判定的依据快照：distance/angleDeg/edgeCount/neighborRef（ALG-23 步骤 3~6）';

-- 出口判定阈值（全局默认；矿山级可覆盖）
-- 用 INSERT ... SELECT ... WHERE NOT EXISTS 而不是 ON CONFLICT：
-- sys_setting 在 0001 里没有 (mine_id,key) 唯一索引，ON CONFLICT 根本不触发，
-- 重复执行会插出四行同名设置，取值时"取到哪个"就变成随机的——而阈值随机
-- 会让同一批巷道今天判真出口、明天判假出口。
INSERT INTO sys_setting (mine_id, key, value, value_type, note)
SELECT v.mine_id, v.key, v.value::jsonb, v.value_type, v.note
FROM (VALUES
    (NULL::bigint, 'survey.exitCenterTol',      '0.5',   'number', '出口环心到中线端点距离阈值（m），ALG-23 C2'),
    (NULL::bigint, 'survey.exitNormalAngleTol', '15',    'number', '出口环法向与中线切向夹角阈值（度），ALG-23 C2'),
    (NULL::bigint, 'survey.exitNeighborRadius', '0.5',   'number', '邻域搜索半径（m）：找相邻巷道断面/井筒，ALG-23'),
    (NULL::bigint, 'survey.overlapMinVolume',   '0.001', 'number', '交叠体积阈值（m³），小于它不算交叠，ALG-22/24')
) AS v(mine_id, key, value, value_type, note)
WHERE NOT EXISTS (
    SELECT 1 FROM sys_setting s
     WHERE s.mine_id IS NOT DISTINCT FROM v.mine_id AND s.key = v.key
);
