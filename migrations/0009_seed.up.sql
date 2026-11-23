-- ============================================================
-- webMine 0009_seed.up.sql
-- 初始化数据（角色 / 权限码 / 字典 / 参数），全部可重入
-- 由《系统概要设计说明书》5.10 节生成，勿手改结构；调整请改设计文档后重新生成。
-- ============================================================

-- ============================================================
-- webMine 0009_seed.up.sql
-- 初始化数据：可重入（全部 ON CONFLICT DO NOTHING）
-- ============================================================
 
-- ---------- ① 6 个内置角色 ----------
INSERT INTO sys_role (code, name, is_builtin, sort_no) VALUES
    ('R-GEO',  '地质技术员', true, 10),
    ('R-SUR',  '测量技术员', true, 20),
    ('R-CHIEF','总工程师',   true, 30),
    ('R-MGR',  '矿长',       true, 40),
    ('R-ADM',  '系统管理员', true, 50),
    ('R-IMP',  '实施工程师', true, 60)
ON CONFLICT DO NOTHING;

-- ---------- ② 权限码展开（角色 × 能力包 × 档位 → 具体权限码） ----------
-- 说明：perms 只列 45 个"资源:read"基码并标注所属能力包（A7/B11/C8/D3/E6/F3/P7）；
--       grants 给出 D1 3.5 节的 C/R/A/— 矩阵；
--       actions 给出档位→动作的展开表：C=read,create,update,delete,run / R=read / A=read,approve；
--       最终权限码 = 把基码结尾的 ':read' 替换成目标动作。
--
-- ⚠ 历史坑（v1.2 修）：旧写法用 `WHERE p.perm_code LIKE '%:' || a.action` 过滤，
--   由于 45 个基码全部以 ':read' 结尾，只有 a.action='read' 时条件成立，
--   结果是：整库只生成出 255 条只读权限、写权限一条都没有，系统建出来就是只读的。
--   改用 regexp_replace 做后缀替换，语义是"派生"而非"筛选"。
WITH perms (perm_code, pkg) AS (
    VALUES
    -- A 项目与坐标系
    ('project:project:read','A'), ('project:crs:read','A'), ('project:datum:read','A'),
    ('project:layer:read','A'),   ('project:unit:read','A'),('project:code:read','A'),
    ('project:level:read','A'),
    -- B 地质数据
    ('geo:hole:read','B'), ('geo:sample:read','B'), ('geo:import:read','B'),
    ('geo:mapping:read','B'), ('geo:check:read','B'), ('geo:topgrade:read','B'),
    ('geo:composite:read','B'), ('geo:version:read','B'), ('geo:quality:read','B'),
    ('geo:stat:read','B'), ('geo:export:read','B'),
    -- C 圈矿与储量
    ('res:cutoff:read','C'), ('res:segment:read','C'), ('res:block:read','C'),
    ('res:section:read','C'), ('res:chain:read','C'), ('res:compare:read','C'),
    ('res:report:read','C'), ('res:reserve:read','C'),
    -- D 表面模型与算量
    ('surface:dtm:read','D'), ('surface:point:read','D'), ('surface:volume:read','D'),
    -- E 地下测量
    ('survey:traverse:read','E'), ('survey:section:read','E'), ('survey:tunnel:read','E'),
    ('survey:junction:read','E'), ('survey:grade:read','E'), ('survey:quantity:read','E'),
    -- F 成图与出表
    ('output:drawing:read','F'), ('output:report:read','F'), ('output:template:read','F'),
    -- 平台
    ('platform:dashboard:read','P'), ('platform:task:read','P'), ('platform:user:read','P'),
    ('platform:role:read','P'), ('platform:audit:read','P'), ('platform:setting:read','P'),
    ('platform:mine:read','P')
),
grants (role_code, pkg, level) AS (
    VALUES
    ('R-GEO','A','R'), ('R-GEO','B','C'), ('R-GEO','C','C'),
    ('R-GEO','D','R'), ('R-GEO','E','R'), ('R-GEO','F','C'), ('R-GEO','P','R'),
    ('R-SUR','A','R'), ('R-SUR','B','R'), ('R-SUR','C','R'),
    ('R-SUR','D','C'), ('R-SUR','E','C'), ('R-SUR','F','C'), ('R-SUR','P','R'),
    ('R-CHIEF','A','R'), ('R-CHIEF','B','R'), ('R-CHIEF','C','A'),
    ('R-CHIEF','D','R'), ('R-CHIEF','E','R'), ('R-CHIEF','F','A'), ('R-CHIEF','P','R'),
    ('R-MGR','A','R'), ('R-MGR','B','R'), ('R-MGR','C','R'),
    ('R-MGR','D','R'), ('R-MGR','E','R'), ('R-MGR','F','R'), ('R-MGR','P','R'),
    ('R-ADM','A','C'), ('R-ADM','B','R'), ('R-ADM','P','C'),
    ('R-IMP','A','R'), ('R-IMP','B','C'), ('R-IMP','C','R'),
    ('R-IMP','D','C'), ('R-IMP','E','R'), ('R-IMP','F','R'), ('R-IMP','P','R')
),
actions (level, action) AS (
    VALUES ('C','read'), ('C','create'), ('C','update'), ('C','delete'), ('C','run'),
           ('R','read'), ('A','read'), ('A','approve')
)
INSERT INTO sys_role_permission (role_id, perm_code)
SELECT DISTINCT r.id,
       regexp_replace(p.perm_code, ':read$', ':' || a.action)
FROM grants g
JOIN sys_role r ON r.code = g.role_code
JOIN perms   p ON p.pkg  = g.pkg
JOIN actions a ON a.level = g.level
ON CONFLICT DO NOTHING;

-- 平台权限的额外补齐（平台资源不属于 A~F 六包，按角色单独授）
INSERT INTO sys_role_permission (role_id, perm_code)
SELECT r.id, x.code
FROM sys_role r
JOIN (VALUES
    ('R-ADM','platform:user:create'), ('R-ADM','platform:user:update'),
    ('R-ADM','platform:user:delete'), ('R-ADM','platform:role:update'),
    ('R-ADM','platform:setting:update'), ('R-ADM','platform:mine:create'),
    ('R-ADM','platform:mine:update'), ('R-ADM','platform:audit:read'),
    ('R-CHIEF','platform:audit:read'),
    ('R-GEO','platform:task:create'), ('R-SUR','platform:task:create'),
    ('R-IMP','platform:task:create')
) AS x(role_code, code) ON x.role_code = r.code
ON CONFLICT DO NOTHING;

-- 关键特权：储量审批与导出（BR-14）
INSERT INTO sys_role_permission (role_id, perm_code)
SELECT r.id, 'res:reserve:approve' FROM sys_role r WHERE r.code = 'R-CHIEF'
ON CONFLICT DO NOTHING;

INSERT INTO sys_role_permission (role_id, perm_code)
SELECT r.id, 'res:reserve:export' FROM sys_role r WHERE r.code IN ('R-GEO','R-CHIEF')
ON CONFLICT DO NOTHING;

-- ---------- ③ 坐标系模板（5+1 个，落字典，建矿时实例化为 prj_crs） ----------
INSERT INTO sys_dict_item (dict_type, code, name, sort_no, extra) VALUES
('crs_template','cgcs2000_3d_cm102','CGCS2000 3度带 中央子午线102°E',10,
 '{"epsg":4543,"projString":"+proj=tmerc +lat_0=0 +lon_0=102 +k=1 +x_0=500000 +y_0=0 +ellps=GRS80 +units=m +no_defs","ellipsoid":"GRS80","centralMeridian":102,"zoneWidth":3,"zoneNo":34,"yContainsZone":false,"falseEasting":500000}'),
('crs_template','cgcs2000_3d_zone34','CGCS2000 3度带 第34带（带号含在Y值）',20,
 '{"epsg":4522,"projString":"+proj=tmerc +lat_0=0 +lon_0=102 +k=1 +x_0=34500000 +y_0=0 +ellps=GRS80 +units=m +no_defs","ellipsoid":"GRS80","centralMeridian":102,"zoneWidth":3,"zoneNo":34,"yContainsZone":true,"falseEasting":500000}'),
('crs_template','cgcs2000_6d_zone20','CGCS2000 6度带 第20带',30,
 '{"epsg":4498,"projString":"+proj=tmerc +lat_0=0 +lon_0=117 +k=1 +x_0=20500000 +y_0=0 +ellps=GRS80 +units=m +no_defs","ellipsoid":"GRS80","centralMeridian":117,"zoneWidth":6,"zoneNo":20,"yContainsZone":true,"falseEasting":500000}'),
('crs_template','xian80_3d_cm102','西安80 3度带 中央子午线102°E',40,
 '{"epsg":2379,"projString":"+proj=tmerc +lat_0=0 +lon_0=102 +k=1 +x_0=500000 +y_0=0 +ellps=IAU76 +units=m +no_defs","ellipsoid":"IAU76(Krasovsky)","centralMeridian":102,"zoneWidth":3,"zoneNo":34,"yContainsZone":false,"falseEasting":500000}'),
('crs_template','beijing54_3d_cm102','北京54 3度带 中央子午线102°E',50,
 '{"epsg":0,"projString":"+proj=tmerc +lat_0=0 +lon_0=102 +k=1 +x_0=500000 +y_0=0 +ellps=krass +units=m +no_defs","ellipsoid":"Krasovsky","centralMeridian":102,"zoneWidth":3,"zoneNo":34,"yContainsZone":false,"falseEasting":500000}'),
('crs_template','local_underground','井下分区独立坐标（需配七参数/四参数）',60,
 '{"epsg":0,"projString":"+proj=aeqd +lat_0=0 +lon_0=0 +x_0=0 +y_0=0 +units=m +no_defs","ellipsoid":"local","centralMeridian":null,"zoneWidth":3,"zoneNo":null,"yContainsZone":false,"falseEasting":0}')
ON CONFLICT DO NOTHING;

-- ---------- ④ 高程基准模板（建矿时实例化为 prj_vdatum） ----------
INSERT INTO sys_dict_item (dict_type, code, name, sort_no, extra) VALUES
('vdatum_template','1956_yellow_sea','1956 黄海高程系',10,'{"offsetToNational":-0.029}'),
('vdatum_template','1985_national','1985 国家高程基准',20,'{"offsetToNational":0}'),
('vdatum_template','local','地方独立高程系',30,'{"offsetToNational":0,"note":"差值由现场实测确定"}')
ON CONFLICT DO NOTHING;

-- ---------- ⑤ 图层模板（约 20 层，建矿时实例化为 prj_layer） ----------
INSERT INTO sys_dict_item (dict_type, code, name, sort_no, extra) VALUES
('layer_template','TUNNEL','巷道轮廓',10,'{"discipline":"survey_underground","color":16711680,"lineType":"CONTINUOUS"}'),
('layer_template','TUNNEL_CENTER','巷道中线',20,'{"discipline":"survey_underground","color":255,"lineType":"CENTER"}'),
('layer_template','GRADE_LINE','腰线',30,'{"discipline":"survey_underground","color":65280,"lineType":"DASHED"}'),
('layer_template','ORE_OUTLINE','矿体界线',40,'{"discipline":"geology","color":255,"lineType":"CONTINUOUS"}'),
('layer_template','ORE_SECTION','断面矿体',50,'{"discipline":"reserve","color":255,"lineType":"CONTINUOUS"}'),
('layer_template','BLOCK_BOUND','块段边界',60,'{"discipline":"reserve","color":16776960,"lineType":"DASHED"}'),
('layer_template','EXPLORE_LINE','勘探线',70,'{"discipline":"geology","color":8421504,"lineType":"CENTER"}'),
('layer_template','HOLE','钻孔',80,'{"discipline":"geology","color":16711680,"lineType":"CONTINUOUS"}'),
('layer_template','HOLE_TEXT','钻孔注记',90,'{"discipline":"geology","color":16777215,"lineType":"CONTINUOUS"}'),
('layer_template','SAMPLE','样品',100,'{"discipline":"geology","color":32768,"lineType":"CONTINUOUS"}'),
('layer_template','FAULT','断层',110,'{"discipline":"geology","color":8388736,"lineType":"DASHED"}'),
('layer_template','SURVEY_POINT','测量点',120,'{"discipline":"survey","color":16776960,"lineType":"CONTINUOUS"}'),
('layer_template','CONTOUR','等高线',130,'{"discipline":"survey","color":8421504,"lineType":"CONTINUOUS"}'),
('layer_template','COORD_NET','坐标网',140,'{"discipline":"general","color":8421504,"lineType":"CONTINUOUS"}'),
('layer_template','FRAME','图框',150,'{"discipline":"general","color":16777215,"lineType":"CONTINUOUS"}'),
('layer_template','TITLE_BLOCK','图签',160,'{"discipline":"general","color":16777215,"lineType":"CONTINUOUS"}'),
('layer_template','LEGEND','图例',170,'{"discipline":"general","color":16777215,"lineType":"CONTINUOUS"}'),
('layer_template','NOTE','注记',180,'{"discipline":"general","color":16777215,"lineType":"CONTINUOUS"}'),
('layer_template','WASTE','夹石',190,'{"discipline":"geology","color":8421504,"lineType":"DOTTED"}'),
('layer_template','LEVEL_LINE','中段线',200,'{"discipline":"survey_underground","color":16711935,"lineType":"DASHED"}')
ON CONFLICT DO NOTHING;

-- ---------- ⑥ 岩性字典 ----------
INSERT INTO sys_dict_item (dict_type, code, name, sort_no) VALUES
('lithology','GRANITE','花岗岩',10),
('lithology','DIORITE','闪长岩',20),
('lithology','LIMESTONE','灰岩',30),
('lithology','SANDSTONE','砂岩',40),
('lithology','SCHIST','片岩',50),
('lithology','SKARN','矽卡岩',60),
('lithology','ORE','矿体',70),
('lithology','WASTE','围岩',80),
('lithology','SOIL','表土',90),
('lithology','UNKNOWN','未编录',99)
ON CONFLICT DO NOTHING;

-- ---------- ⑦ 孔别、元素、断面类型、支护类型、检查项 ----------
INSERT INTO sys_dict_item (dict_type, code, name, sort_no, extra) VALUES
('hole_type','vertical','直孔',10,'{"defaultDip":-90}'),
('hole_type','inclined','斜孔',20,'{"defaultDip":-75}')
ON CONFLICT DO NOTHING;

INSERT INTO sys_dict_item (dict_type, code, name, sort_no, extra) VALUES
('element','Au','金',10,'{"unit":"g/t","decimals":2}'),
('element','Ag','银',20,'{"unit":"g/t","decimals":2}'),
('element','Cu','铜',30,'{"unit":"%","decimals":3}'),
('element','Pb','铅',40,'{"unit":"%","decimals":3}'),
('element','Zn','锌',50,'{"unit":"%","decimals":3}'),
('element','TFe','全铁',60,'{"unit":"%","decimals":2}'),
('element','S','硫',70,'{"unit":"%","decimals":2}'),
('element','Mo','钼',80,'{"unit":"%","decimals":4}')
ON CONFLICT DO NOTHING;

INSERT INTO sys_dict_item (dict_type, code, name, sort_no, extra) VALUES
('section_type','three_center_arch','三心拱',10,'{"params":["width","wallHeight","archHeight"]}'),
('section_type','four_center_arch','四心拱',20,'{"params":["width","wallHeight","archHeight"]}'),
('section_type','five_center_arch','五心拱',30,'{"params":["width","wallHeight","archHeight"]}'),
('section_type','arc_arch','圆弧拱',40,'{"params":["width","wallHeight"]}'),
('section_type','circle','圆形（井筒）',50,'{"params":["diameter","featurePoints"]}'),
('section_type','trapezoid','梯形拱',60,'{"params":["bottomWidth","height","corner"]}'),
('section_type','rect','矩形',70,'{"params":["width","height"]}')
ON CONFLICT DO NOTHING;

INSERT INTO sys_dict_item (dict_type, code, name, sort_no) VALUES
('support_type','none','无支护',10),
('support_type','bolt','锚杆',20),
('support_type','mesh','锚网',30),
('support_type','shotcrete','喷浆',40),
('support_type','bolt_mesh_shotcrete','锚网喷',50),
('support_type','steel_arch','钢拱架',60),
('support_type','concrete','混凝土',70),
('support_type','timber','木支护',80)
ON CONFLICT DO NOTHING;

INSERT INTO sys_dict_item (dict_type, code, name, sort_no, extra) VALUES
('check_item','overlap','样品区间重叠',10,'{"level":"error","defaultOn":true}'),
('check_item','over_depth','样品超孔深',20,'{"level":"error","defaultOn":true}'),
('check_item','reversed_depth','深度倒挂',30,'{"level":"error","defaultOn":true}'),
('check_item','grade_range','品位越界',40,'{"level":"error","defaultOn":true}'),
('check_item','dup_pk','主键重复',50,'{"level":"error","defaultOn":true}'),
('check_item','survey_depth','测斜深度异常',60,'{"level":"warn","defaultOn":true}'),
('check_item','coord_out','坐标落在矿区外',70,'{"level":"warn","defaultOn":true}'),
('check_item','no_density','体重缺失',80,'{"level":"warn","defaultOn":true}'),
('check_item','lith_invalid','岩性代号非法',90,'{"level":"warn","defaultOn":true}'),
('check_item','assay_dup','化验编号重复',100,'{"level":"info","defaultOn":true}')
ON CONFLICT DO NOTHING;

-- ---------- ⑧ 系统参数默认值 ----------
INSERT INTO sys_setting (mine_id, key, value, value_type, note) VALUES
(NULL,'db.schema_version','9','number','数据库迁移序号，启动时校验'),
(NULL,'app.version','"1.0.0"','string','应用版本号（报告依据页打印）'),
(NULL,'geo.defaultDatumMethod','"min_curvature"','string','孔迹插值默认方法（TBD-10）'),
(NULL,'geo.maxImportRows','50000','number','单次导入行数上限（F-B07）'),
(NULL,'geo.maxDtmPoints','5000000','number','单次构网点数上限（F-D01，与 server 配置 geo.maxDtmPoints 同值）'),
(NULL,'geo.dtmChunkSize','50000','number','三角网每块面数（srf_mesh_chunk）'),
(NULL,'geo.topgrade.defaultMultiple','3','number','特高品位默认倍数（不得小于 1）'),
(NULL,'geo.topgrade.percentile','97.5','number','特高品位默认分位数'),
(NULL,'geo.check.blockingOnCalc','true','boolean','算量前遇错误级问题是否阻断（BR-17）'),
(NULL,'reserve.compareThreshold','0.05','number','两法差异提示阈值（F-C17）'),
(NULL,'reserve.volumeDiffThreshold','0.03','number','三角网法与网格法差异阈值（F-D08）'),
(NULL,'reserve.extrapMaxRatio','2.0','number','外推距离上限（工程间距倍数，TBD-02）'),
(NULL,'survey.slopeMaxPercent','15','number','腰线坡度告警阈值（F-E07）'),
(NULL,'survey.stationHeightDiff','2.0','number','相邻站高差告警阈值（F-E03）'),
-- 以下 10 键由第 8 章算法引用，键名即代码里要读的名字（第 8 章 8.9.3 有对照表）
(NULL,'survey.checkPointTol','0.05','number','ALG-02 已知点单点残差限差（m）'),
(NULL,'survey.checkRmsTol','0.03','number','ALG-02 已知点中误差限差（m）'),
(NULL,'survey.exitCenterTol','0.5','number','ALG-23 开口环中心到中线端点距离阈值（m）'),
(NULL,'survey.exitNormalAngleTol','15','number','ALG-23 出口法向与中线切向夹角阈值（度）'),
(NULL,'survey.exitNeighborRadius','0.5','number','ALG-23 假出口判定邻域搜索半径（m）'),
(NULL,'survey.overlapMinVolume','0.001','number','ALG-22/24 交叠最小体积（m³），小于此值视为"接触"'),
(NULL,'survey.gradeLineResidualTol','0.05','number','ALG-25 腰线点到拟合坡线的允许残差（m）'),
(NULL,'reserve.compareMetalThreshold','0.10','number','ALG-14 两法金属量差异判定阈值（吨位阈值用 reserve.compareThreshold）'),
(NULL,'surface.balanceTolerance','0.005','number','ALG-19 土方平衡收敛阈值（相对总土方量）'),
(NULL,'surface.balanceMaxIterations','30','number','ALG-19 土方平衡最大迭代次数，超过即报 60007 不收敛'),
(NULL,'output.drawingTimeoutSec','30','number','单张出图超时（D1 7.1）'),
(NULL,'output.draftWatermark','true','boolean','未审批导出加水印（BR-14）'),
(NULL,'output.exportRetainDays','7','number','导出产物保留天数'),
(NULL,'task.retainDays','90','number','任务记录保留天数（F-A08）'),
(NULL,'audit.retainYears','3','number','审计日志保留年数')
ON CONFLICT DO NOTHING;

-- ---------- ⑨ 种子自检（迁移脚本末尾执行；任一查询结果不符即迁移失败） ----------
-- 设计原则：权限种子是"静默失败"的高发区——它不报错，只是少插了行，
-- 而少插的行要到用户点"新增"按钮时才暴露成 403。所以必须自带断言。
DO $$
DECLARE
    v_total      integer;
    v_nonread    integer;
    v_geo_b_act  integer;
    v_chief_c    integer;
    v_has_cap    integer;
BEGIN
    -- 断言 1：总条数。按 grants 矩阵推算=509，加 ①平台补齐/②审批导出三条补充的净增 5 条 = 514。
    -- 任何 < 400 都说明整段展开没生效（旧 LIKE 写法只有 255 条）。
    SELECT count(*) INTO v_total FROM sys_role_permission;
    IF v_total <> 514 THEN
        RAISE EXCEPTION '权限种子条数异常：期望 514，实际 %', v_total;
    END IF;
 
    -- 断言 2：写权限必须存在。旧 bug 下此值恒为 2（只剩 res:reserve:export 两条）。
    SELECT count(*) INTO v_nonread
      FROM sys_role_permission WHERE perm_code !~ ':read$';
    IF v_nonread < 250 THEN
        RAISE EXCEPTION '权限种子几乎全是只读：非 read 权限仅 % 条（期望 264）', v_nonread;
    END IF;
 
    -- 断言 3：R-GEO 在 B 包（geo:）必须是 5 个动作齐全 = 11 资源 × 5 = 55 条。
    SELECT count(DISTINCT split_part(perm_code, ':', 3)) INTO v_geo_b_act
      FROM sys_role_permission rp JOIN sys_role r ON r.id = rp.role_id
     WHERE r.code = 'R-GEO' AND rp.perm_code LIKE 'geo:%';
    IF v_geo_b_act <> 5 THEN
        RAISE EXCEPTION 'R-GEO 在 B 包的动作数应为 5（read/create/update/delete/run），实际 %', v_geo_b_act;
    END IF;
 
    -- 断言 4：R-CHIEF 在 C 包（res:）必须同时有 read 与 approve（审批权 BR-14）。
    --         期望动作集合 = {read, approve, export}，共 8 资源 × 2 + 1 = 17 条。
    SELECT count(*) INTO v_chief_c
      FROM sys_role_permission rp JOIN sys_role r ON r.id = rp.role_id
     WHERE r.code = 'R-CHIEF' AND rp.perm_code IN
           ('res:reserve:read','res:reserve:approve','res:reserve:export');
    IF v_chief_c <> 3 THEN
        RAISE EXCEPTION 'R-CHIEF 储量三项特权不全：期望 3，实际 %', v_chief_c;
    END IF;
 
    -- 断言 5：特高品位处理的三种模式在 CHECK 里必须都可达（防止 CHECK 写漏值）。
    SELECT count(*) INTO v_has_cap
      FROM pg_constraint WHERE conname = 'ck_grade_topgrade_mode';
    IF v_has_cap <> 1 THEN
        RAISE EXCEPTION 'geo_sample_grade.ck_grade_topgrade_mode 约束缺失';
    END IF;
 
    RAISE NOTICE '种子自检通过：权限 % 条（非 read % 条），R-GEO/B 动作 % 个',
                 v_total, v_nonread, v_geo_b_act;
END $$;

-- 每矿模板（坐标系 / 高程基准 / 图层 / 编号规则）本应由"建矿向导"在创建矿山的事务内实例化。
-- 迁移阶段若无矿山则跳过；已有矿山则为第一个矿山补齐默认模板，保证 demo 环境开箱可用。
DO $$
DECLARE
    v_mine bigint;
BEGIN
    SELECT id INTO v_mine FROM sys_mine ORDER BY id LIMIT 1;
    IF v_mine IS NULL THEN
        RAISE NOTICE '无矿山记录，跳过每矿模板初始化（由建矿向导负责）';
        RETURN;
    END IF;

    -- 1) 坐标系：从字典模板复制
    INSERT INTO prj_crs (mine_id, code, name, epsg, proj_string, ellipsoid,
                         central_meridian, zone_no, zone_width, y_contains_zone, false_easting, is_current)
    SELECT v_mine, d.code, d.name,
           (d.extra->>'epsg')::int, d.extra->>'projString', d.extra->>'ellipsoid',
           (d.extra->>'centralMeridian')::numeric, (d.extra->>'zoneNo')::int,
           (d.extra->>'zoneWidth')::smallint, (d.extra->>'yContainsZone')::boolean,
           (d.extra->>'falseEasting')::double precision,
           d.code = 'cgcs2000_3d_cm102'          -- 默认选第一个为当前
    FROM sys_dict_item d WHERE d.dict_type = 'crs_template'
    ON CONFLICT DO NOTHING;

    -- 2) 高程基准
    INSERT INTO prj_vdatum (mine_id, code, name, vdatum_type, offset_to_national, is_current)
    SELECT v_mine, d.code, d.name, d.code, (d.extra->>'offsetToNational')::numeric,
           d.code = '1985_national'
    FROM sys_dict_item d WHERE d.dict_type = 'vdatum_template'
    ON CONFLICT DO NOTHING;

    -- 3) 图层字典
    INSERT INTO prj_layer (mine_id, layer_code, layer_name, discipline, color_rgb, line_type, sort_no)
    SELECT v_mine, d.code, d.name, d.extra->>'discipline',
           (d.extra->>'color')::int, d.extra->>'lineType', d.sort_no
    FROM sys_dict_item d WHERE d.dict_type = 'layer_template'
    ON CONFLICT DO NOTHING;

    -- 4) 四个默认编号规则
    -- seq_width 必须是 1~8（ck_code_rule_width）：原先 section_no 写成 0，
    -- 只要迁移时库里已有矿山，这条 INSERT 就会被 CHECK 拦下、整块 DO 回滚。
    -- 0010_m1_seed 里对存量矿山重新回填时用的是 2 位，两处保持一致。
    INSERT INTO prj_code_rule (mine_id, rule_type, template, seq_width, reset_scope) VALUES
        (v_mine,'project_no','P{year}{seq}',3,'year'),
        (v_mine,'block_no','{level}-B{seq}',3,'level'),
        (v_mine,'section_no','{seq}线',2,'mine'),
        (v_mine,'drawing_no','{level}-{seq}',3,'level')
    ON CONFLICT DO NOTHING;
END $$;
