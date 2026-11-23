-- ============================================================
-- webMine 0010_m1_seed.down.sql
-- 回退 M1 数据补齐：只删本迁移写入的行，不动现场新增的数据
-- ============================================================
--
-- 顺序与 up 相反：先解开 sys_mine 的三件套外键，再删被引用的主数据。
-- 删主数据时不带 mine_id 条件（本迁移是"所有矿山的默认模板"），
-- 但严格按 code / 组合白名单删，避免把现场自建的坐标系一起删掉。
-- ============================================================

-- ① 归档权限
DELETE FROM sys_role_permission rp
 USING sys_role r
 WHERE rp.role_id = r.id
   AND r.code = 'R-ADM'
   AND rp.perm_code = 'project:project:archive';

-- ② 解开三件套绑定（只解指向默认模板的那几个）
UPDATE sys_mine m
   SET unit_scheme_id = NULL, updated_at = now()
  FROM prj_unit_scheme u
 WHERE u.id = m.unit_scheme_id AND u.code = 'STD-GT-T';

UPDATE sys_mine m
   SET vdatum_id = NULL, updated_at = now()
  FROM prj_vdatum v
 WHERE v.id = m.vdatum_id AND v.code IN (
       SELECT code FROM sys_dict_item WHERE dict_type = 'vdatum_template');

UPDATE sys_mine m
   SET current_crs_id = NULL, updated_at = now()
  FROM prj_crs c
 WHERE c.id = m.current_crs_id AND c.code IN (
       SELECT code FROM sys_dict_item WHERE dict_type = 'crs_template');

-- ③ 单位方案与系数
DELETE FROM prj_unit_scheme WHERE code = 'STD-GT-T';

DELETE FROM prj_unit_factor
 WHERE is_override = false
   AND (grade_unit, ore_unit, metal_unit) IN (
        ('g/t',  't',  't'),
        ('g/t',  't',  'kg'),
        ('g/t',  't',  'g'),
        ('%',    't',  't'),
        ('g/m3', 'm3', 'g'),
        ('kg/t', 't',  'kg'));

-- ④ 编号规则（只删默认四类，且只删模板与默认值完全一致的）
DELETE FROM prj_code_rule
 WHERE (rule_type, template, reset_scope) IN (
        ('project_no', 'P{year}{seq}',    'year'),
        ('block_no',   '{level}-B{seq}',  'level'),
        ('section_no', '{seq}线',         'mine'),
        ('drawing_no', '{level}-{seq}',   'level'));

-- ⑤ 图层 / 基准 / 坐标系（按字典模板的 code 白名单）
DELETE FROM prj_layer
 WHERE layer_code IN (SELECT code FROM sys_dict_item WHERE dict_type = 'layer_template');

DELETE FROM prj_vdatum
 WHERE code IN (SELECT code FROM sys_dict_item WHERE dict_type = 'vdatum_template');

DELETE FROM prj_crs
 WHERE code IN (SELECT code FROM sys_dict_item WHERE dict_type = 'crs_template');
