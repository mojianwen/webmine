---
name: webmine-postgresql
description: Use when editing WebMine self-hosted PostgreSQL schemas, golang-migrate SQL, GORM queries, indexes or transactional integration tests.
---

# PostgreSQL

1. 从 `migrations/` 查表的完整演变，再对照仓储查询和 GORM 映射。沿用现有 schema、项目范围和唯一性规则。参数绑定值，动态排序字段用允许列表。
2. 分配未占用的下一个四位版本，成对新增 `NNNN_topic.up.sql` 与 `NNNN_topic.down.sql`。不重写已发布版本。按依赖逆序回退；删除数据前说明备份和恢复方式。大表变更评估锁时间、分批回填与旧版本读写兼容。
3. 多步写入使用同一个事务句柄，传播错误并验证中途失败回滚。按实际过滤和排序条件设计索引，在测试数据上比较查询计划。
4. 只在明确确认可清空的独立测试库设置 `WEBMINE_TEST_DSN`，参照 `.github/workflows/ci.yml` 初始化服务。不要输出 DSN。依次运行：

```sh
go test ./internal/platform/ -run TestMigrateUpDown -v -count=1 -p 1
go test ./internal/project/ -run TestIntegration -v -count=1 -p 1
```

补跑受影响模块的读写测试。核对日志中实际执行的用例，`SKIP` 或无匹配测试不算迁移通过。
