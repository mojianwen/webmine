-- 0026 回滚：摘掉 output:drawing:export 的授权。
--
-- 只删权限，不删数据：出图产生的 drw_drawing 与 sys_file 属于业务事实，
-- 回滚一次迁移不该把用户的图纸一起带走。
-- 重建 forward 也安全：up 里是 INSERT ... ON CONFLICT DO NOTHING。
DELETE FROM sys_role_permission WHERE perm_code = 'output:drawing:export';
