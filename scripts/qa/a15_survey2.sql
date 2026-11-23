-- A-15 勘察二：所有带 mine_id 的表里，哪些同时有 project_id（可直接按项目切分）。
\pset footer off

-- 1) 有 project_id 的表：列出 project 分布
SELECT format('SELECT %L AS tbl, project_id, count(*) AS n FROM %I WHERE mine_id = 1 GROUP BY 2 ORDER BY 2', c.table_name, c.table_name)
FROM information_schema.columns c
WHERE c.column_name = 'project_id'
  AND c.table_schema = 'public'
  AND c.table_name NOT LIKE '\_bak%'
  AND EXISTS (
    SELECT 1 FROM information_schema.columns m
    WHERE m.table_schema = 'public' AND m.table_name = c.table_name AND m.column_name = 'mine_id'
  )
  AND NOT EXISTS (
    SELECT 1 FROM information_schema.views v
    WHERE v.table_schema = 'public' AND v.table_name = c.table_name
  )
ORDER BY c.table_name
\gexec

-- 2) 有 mine_id 但没有 project_id 的表（需要靠上级对象归属）
SELECT format(
  'SELECT %L AS tbl_no_project, count(*) AS n FROM %I WHERE mine_id = 1',
  c.table_name, c.table_name)
FROM information_schema.columns c
WHERE c.column_name = 'mine_id'
  AND c.table_schema = 'public'
  AND c.table_name NOT LIKE '\_bak%'
  AND NOT EXISTS (
    SELECT 1 FROM information_schema.columns p
    WHERE p.table_schema = 'public' AND p.table_name = c.table_name AND p.column_name = 'project_id'
  )
  AND NOT EXISTS (
    SELECT 1 FROM information_schema.views v
    WHERE v.table_schema = 'public' AND v.table_name = c.table_name
  )
ORDER BY c.table_name
\gexec
