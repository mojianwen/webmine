# scripts/qa —— 业务测试数据

配套文档：`docs/04-业务测试计划_M0-M3.md`

## 两个脚本

| 文件 | 作用 | 何时跑 |
|---|---|---|
| `01_accounts.sql` | 建 5 个测试账号（`qa_geo/qa_chief/qa_sur/qa_mgr/qa_imp`，密码 `Admin@123456`），绑角色 + 授演示矿山 | 只跑一次；可重复执行（幂等） |
| `seed.mjs` | 走真实 HTTP 接口造全链路业务数据（数据集→钻孔→圈矿→块段→断面→成果） | 每次库清空后，或需要刷新数据时 |

## 跑法

```powershell
# 1) 账号
$env:PGPASSWORD='123456'; $env:PGCLIENTENCODING='UTF8'
& "C:\Program Files\PostgreSQL\16\bin\psql.exe" -h localhost -U postgres -d webmine -f scripts/qa/01_accounts.sql

# 2) 业务数据（服务需已启动）
node scripts/qa/seed.mjs
node scripts/qa/seed.mjs --base http://127.0.0.1:18080   # 指向别的实例
node scripts/qa/seed.mjs --dry-run                        # 只看计划不写
```

参数：`--base` `--mine` `--project` `--password`。

## 产出

`seed-result.json`：本次生成的 ID 清单（datasetId / datasetVersionId / cutoffSchemeId / blockChainId / sectionCalcId / versions…）。测试用例里要填的具体 id 以它为准。

## 几个设计取舍

- **为什么走接口不直接写库**：直接 INSERT 会绕过 manifest 哈希、计算链快照、审计留痕、单位系数解析——这些恰好是最容易错的地方。造数跑通 ≈ 主干回归跑通。
- **幂等**：数据集按 code 复用、钻孔按孔号跳过、方案/系列/成果按 code 复用。重跑不会翻倍，但每次「块段计算/断面计算」都会新增一条计算链（真实计算，符合预期）。
- **故意不造得太干净**：第 3 个孔放了 6 m 厚夹石（超过最大夹石厚度 2 m，应劈成两段）；第 6 个孔尾端留 1 m 夹石（压 ALG-08 的尾端回退）；断面只画 3 条（后两条按尖灭/跳过处理）。全是"完美数据"测不出问题。
- **不用 admin 造数**：`R-ADM` 对 `geo:*` 只有读权限，写接口会 20010。造数固定用 `qa_geo`，审批用 `qa_chief`。

## 已知限制

- 成果的 `obsolete`（作废）状态没有接口，造不出来；要测只能改库。
- 用户管理页（PG-16）是骨架页，账号只能走 SQL。
