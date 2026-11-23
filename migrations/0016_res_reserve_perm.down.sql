-- 0016_res_reserve_perm.down.sql
-- 回退只删本迁移新增的两条授权，不动任何业务数据。
-- 注意：若已有人凭这两条权限提交/发布过成果，回退后他们会立刻失去该能力
-- （历史数据不受影响，res_reserve_version 的状态字段不需要回滚）。
-- 下行脚本保持幂等，可重复执行。

BEGIN;

DELETE FROM sys_role_permission
WHERE perm_code IN ('res:reserve:submit', 'res:reserve:publish');

COMMIT;
