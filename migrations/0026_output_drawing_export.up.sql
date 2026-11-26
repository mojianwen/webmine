-- 0026_output_drawing_export 出图导出权限（M6）
--
-- ① output:drawing:export 落在四档展开（read/create/update/delete/run）之外，
--    必须显式授权。漏了这一步，路由挂上去就对所有人永久 403——M5-6 的
--    res:reserve:submit / publish 都踩过同一个坑（详见 0016 与 extraGrants 台账）。
-- ② 出处：设计 3.4.1「权限码清单」明确 output:drawing:export（出 DXF）→ **仅 R-SUR**。
--    R-GEO 虽然同属 F 包 C 档（能做更新），但"出正式图纸"是测量主管的动作，
--    给多了等于谁都能签发图纸。
-- ③ 同步登记 internal/platform/seed_permission_integration_test.go 的 extraGrants，
--    否则那条测试会红——它的职责就是盯住"矩阵之外的授权有没有台账"。

INSERT INTO sys_role_permission (role_id, perm_code)
SELECT r.id, 'output:drawing:export'
FROM sys_role r
WHERE r.code = 'R-SUR'
ON CONFLICT DO NOTHING;
