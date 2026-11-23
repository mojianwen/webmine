-- ============================================================
-- webMine 0010_m1_seed.up.sql
-- M1 数据补齐：每矿模板回填 + 6 组标准换算系数 + 归档权限
-- ============================================================
--
-- 为什么需要这一版：
--   0009_seed 的「每矿模板」块只在**迁移当时已有矿山**的情况下才会实例化。
--   实际环境是先跑迁移、后建矿山（DEMO 矿是 M0 阶段登录演示时建的），
--   于是 prj_crs / prj_vdatum / prj_layer / prj_code_rule / prj_unit_factor 全是空的：
--   建项目必然 30001、建单位方案必然 30004，M1 的页面一个都点不通。
--
-- 本迁移做三件事，全部幂等（可重复执行，也可在空库上安全跳过）：
--   ① 为**所有**缺模板的矿山回填坐标系/高程基准/图层/编号规则/单位方案；
--   ② 为所有矿山补齐设计表 79 的 6 组标准换算系数（ALG-04）；
--   ③ 补 project:project:archive 权限（0009 的档位展开表只有 read/create/update/delete/run，
--      archive 是 API-040 独有的动作，不补则归档按钮对所有人 403）。
-- ============================================================

-- ---------- ① 坐标系：从字典模板复制（每矿一套） ----------
INSERT INTO prj_crs (mine_id, code, name, epsg, proj_string, ellipsoid,
                     central_meridian, zone_no, zone_width, y_contains_zone,
                     false_easting, is_current, created_by)
SELECT m.id, d.code, d.name,
       (d.extra->>'epsg')::int, d.extra->>'projString', d.extra->>'ellipsoid',
       (d.extra->>'centralMeridian')::numeric, (d.extra->>'zoneNo')::int,
       (d.extra->>'zoneWidth')::smallint, (d.extra->>'yContainsZone')::boolean,
       (d.extra->>'falseEasting')::double precision,
       false, 1
  FROM sys_mine m
  CROSS JOIN sys_dict_item d
 WHERE d.dict_type = 'crs_template'
   AND m.deleted_at IS NULL
   AND NOT EXISTS (
       SELECT 1 FROM prj_crs c WHERE c.mine_id = m.id AND c.deleted_at IS NULL)
ON CONFLICT DO NOTHING;

-- ---------- ② 高程基准：从字典模板复制 ----------
INSERT INTO prj_vdatum (mine_id, code, name, vdatum_type, offset_to_national, is_current, created_by)
SELECT m.id, d.code, d.name, d.code,
       COALESCE((d.extra->>'offsetToNational')::numeric, 0), false, 1
  FROM sys_mine m
  CROSS JOIN sys_dict_item d
 WHERE d.dict_type = 'vdatum_template'
   AND m.deleted_at IS NULL
   AND NOT EXISTS (
       SELECT 1 FROM prj_vdatum v WHERE v.mine_id = m.id AND v.deleted_at IS NULL)
ON CONFLICT DO NOTHING;

-- ---------- ③ 图层字典：从字典模板复制 ----------
INSERT INTO prj_layer (mine_id, layer_code, layer_name, discipline, color_rgb, line_type, sort_no, created_by)
SELECT m.id, d.code, d.name, COALESCE(d.extra->>'discipline', 'general'),
       COALESCE((d.extra->>'color')::int, 16777215),
       COALESCE(d.extra->>'lineType', 'CONTINUOUS'), d.sort_no, 1
  FROM sys_mine m
  CROSS JOIN sys_dict_item d
 WHERE d.dict_type = 'layer_template'
   AND m.deleted_at IS NULL
   AND NOT EXISTS (
       SELECT 1 FROM prj_layer l WHERE l.mine_id = m.id AND l.deleted_at IS NULL)
ON CONFLICT DO NOTHING;

-- ---------- ④ 编号规则：四类默认模板 ----------
-- 注意 seq_width 必须落在 1~8（ck_code_rule_width）。
-- 0009 里把 section_no 写成了 0，一旦真的执行到那条 INSERT 会直接被 CHECK 拒绝；
-- 这里统一改成 2 位（断面号 01、02…… 现场够用，且短）。
INSERT INTO prj_code_rule (mine_id, rule_type, template, seq_width, reset_scope, created_by)
SELECT m.id, x.rule_type, x.template, x.seq_width, x.reset_scope, 1
  FROM sys_mine m
  CROSS JOIN (VALUES
        ('project_no', 'P{year}{seq}',      3, 'year'),
        ('block_no',   '{level}-B{seq}',    3, 'level'),
        ('section_no', '{seq}线',           2, 'mine'),
        ('drawing_no', '{level}-{seq}',     3, 'level')
  ) AS x(rule_type, template, seq_width, reset_scope)
 WHERE m.deleted_at IS NULL
   AND NOT EXISTS (
       SELECT 1 FROM prj_code_rule r WHERE r.mine_id = m.id AND r.deleted_at IS NULL)
ON CONFLICT DO NOTHING;

-- ---------- ⑤ 六组标准换算系数（设计表 79 / ALG-04） ----------
-- 金属量 = 矿石量 × 品位 × factor；formula_text 必须与界面展示一致（BR-22 要求给用户核对）。
INSERT INTO prj_unit_factor (mine_id, grade_unit, ore_unit, metal_unit, factor, formula_text, table_version, created_by)
SELECT m.id, x.grade_unit, x.ore_unit, x.metal_unit, x.factor, x.formula_text, 1, 1
  FROM sys_mine m
  CROSS JOIN (VALUES
        ('g/t',  't',  't',  0.000001, '金属量 = 吨位 × 品位 ÷ 10⁶'),
        ('g/t',  't',  'kg', 0.001,    '金属量 = 吨位 × 品位 ÷ 10³'),
        ('g/t',  't',  'g',  1,        '金属量 = 吨位 × 品位'),
        ('%',    't',  't',  0.01,     '金属量 = 吨位 × 品位 ÷ 100'),
        ('g/m3', 'm3', 'g',  1,        '金属量 = 体积 × 品位'),
        ('kg/t', 't',  'kg', 1,        '金属量 = 吨位 × 品位')
  ) AS x(grade_unit, ore_unit, metal_unit, factor, formula_text)
 WHERE m.deleted_at IS NULL
ON CONFLICT DO NOTHING;

-- ---------- ⑥ 默认单位方案：g/t + t → t（最常用组合），并绑定到矿山 ----------
INSERT INTO prj_unit_scheme (mine_id, code, name, grade_unit, ore_unit, metal_unit,
                             density_unit, is_current, footer_text, created_by)
SELECT m.id, 'STD-GT-T', '标准方案（品位 g/t · 矿石量 t · 金属量 t）',
       'g/t', 't', 't', 't/m3', true,
       '品位单位 g/t，矿石量单位 t，金属量单位 t，换算系数 10⁻⁶（系数表 v1）', 1
  FROM sys_mine m
 WHERE m.deleted_at IS NULL
   AND NOT EXISTS (
       SELECT 1 FROM prj_unit_scheme u WHERE u.mine_id = m.id AND u.deleted_at IS NULL)
ON CONFLICT DO NOTHING;

-- ---------- ⑦ 三件套绑定 + current 标记（每矿各取一个默认值） ----------
-- 只对「尚未绑定」的矿山补，绝不覆盖现场已经选好的那一个。
UPDATE sys_mine m
   SET current_crs_id = c.id, updated_at = now()
  FROM prj_crs c
 WHERE c.mine_id = m.id AND c.deleted_at IS NULL
   AND c.code = 'cgcs2000_3d_cm102'
   AND m.current_crs_id IS NULL;

UPDATE prj_crs c
   SET is_current = true, updated_at = now()
 WHERE c.deleted_at IS NULL
   AND c.id IN (SELECT current_crs_id FROM sys_mine WHERE current_crs_id IS NOT NULL);

UPDATE sys_mine m
   SET vdatum_id = v.id, updated_at = now()
  FROM prj_vdatum v
 WHERE v.mine_id = m.id AND v.deleted_at IS NULL
   AND v.code = '1985_national'
   AND m.vdatum_id IS NULL;

UPDATE prj_vdatum v
   SET is_current = true, updated_at = now()
 WHERE v.deleted_at IS NULL
   AND v.id IN (SELECT vdatum_id FROM sys_mine WHERE vdatum_id IS NOT NULL);

UPDATE sys_mine m
   SET unit_scheme_id = u.id, updated_at = now()
  FROM prj_unit_scheme u
 WHERE u.mine_id = m.id AND u.deleted_at IS NULL
   AND u.code = 'STD-GT-T'
   AND m.unit_scheme_id IS NULL;

UPDATE prj_unit_scheme u
   SET is_current = true, updated_at = now()
 WHERE u.deleted_at IS NULL
   AND u.id IN (SELECT unit_scheme_id FROM sys_mine WHERE unit_scheme_id IS NOT NULL);

-- ---------- ⑧ 归档权限：API-040 独有的动作，0009 的档位展开表覆盖不到 ----------
-- archive 不在 C=read,create,update,delete,run 的展开表里，只能单独授；
-- 按设计 7.2 的职责划分，归档属系统管理员（R-ADM）。
INSERT INTO sys_role_permission (role_id, perm_code)
SELECT r.id, 'project:project:archive'
  FROM sys_role r
 WHERE r.code = 'R-ADM'
ON CONFLICT DO NOTHING;
