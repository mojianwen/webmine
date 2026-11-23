-- A-15 搬迁前勘察：摸清 mine_id=1 下每张表的行数。只读，不改任何数据。
\pset footer off

-- 1) 每张实体表在 mine 1 下的行数（视图跳过）
SELECT format('SELECT %L AS tbl, count(*) AS n FROM %I WHERE mine_id = 1', c.table_name, c.table_name)
FROM information_schema.columns c
WHERE c.column_name = 'mine_id'
  AND c.table_schema = 'public'
  AND c.table_name NOT LIKE '\_bak%'
  AND NOT EXISTS (
    SELECT 1 FROM information_schema.views v
    WHERE v.table_schema = 'public' AND v.table_name = c.table_name
  )
ORDER BY c.table_name
\gexec
