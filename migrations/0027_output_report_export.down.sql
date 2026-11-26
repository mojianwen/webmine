-- 0027 回滚：摘掉 output:report:export 的授权。
--
-- 只删权限，不删数据：rpt_template 与 rpt_export 是业务事实，
-- 回滚一次迁移不该把客户上传的表样和导出凭据一起带走。
-- 重建 forward 也安全：up 里是 INSERT ... ON CONFLICT DO NOTHING。
DELETE FROM sys_role_permission WHERE perm_code = 'output:report:export';
