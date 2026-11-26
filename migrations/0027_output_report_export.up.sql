-- 0027_output_report_export 报表导出权限（M6-2）
--
-- ① output:report:export 与 output:drawing:export 同理：落在四档展开
--    （read/create/update/delete/run）之外，必须显式授权，否则挂上路由就是对所有人
--    永久 403。台账在 internal/platform/seed_permission_integration_test.go 的 extraGrants。
-- ② 出处：设计 3.4.1「权限码清单」明确 output:report:export（出报表）→ **仅 R-GEO**。
--    与出图授给 R-SUR 不同，理由在设计里写得很清楚：储量表是地质技术员的产出，
--    出 DXF 是测量主管的动作。两个 export 权限分属两条产品线，不能"顺手都给"。
-- ③ 不授 R-CHIEF / R-MGR：他们在 F 包是 A（读+审批）/ R（只读）档，
--    总工程师看表、矿长看表，但不亲手导表——这是"职责分离"，不是权限遗漏。

INSERT INTO sys_role_permission (role_id, perm_code)
SELECT r.id, 'output:report:export'
FROM sys_role r
WHERE r.code = 'R-GEO'
ON CONFLICT DO NOTHING;
