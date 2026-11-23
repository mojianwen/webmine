-- 回退 0009_seed：只删种子写入的全局数据与模板，业务数据不动。

-- 1) 每矿模板（由本文件 DO 块按字典模板生成）
DELETE FROM prj_code_rule WHERE rule_type IN ('project_no', 'block_no', 'section_no', 'drawing_no');
DELETE FROM prj_layer  WHERE layer_code IN (SELECT code FROM sys_dict_item WHERE dict_type = 'layer_template');
DELETE FROM prj_vdatum WHERE code       IN (SELECT code FROM sys_dict_item WHERE dict_type = 'vdatum_template');
DELETE FROM prj_crs    WHERE code       IN (SELECT code FROM sys_dict_item WHERE dict_type = 'crs_template');

-- 2) 系统参数（全局，mine_id IS NULL）
DELETE FROM sys_setting WHERE mine_id IS NULL;

-- 3) 受控词表
DELETE FROM sys_dict_item WHERE dict_type IN (
    'crs_template', 'vdatum_template', 'layer_template',
    'lithology', 'hole_type', 'element', 'support_type',
    'section_type', 'check_item'
);

-- 4) 角色与权限码（内置角色且未被用户引用才删，避免破坏人员授权）
DELETE FROM sys_role_permission
 WHERE role_id IN (SELECT id FROM sys_role WHERE is_builtin);

DELETE FROM sys_role
 WHERE is_builtin
   AND id NOT IN (SELECT role_id FROM sys_user_role);
