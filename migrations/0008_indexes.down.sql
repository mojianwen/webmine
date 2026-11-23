-- 回退 0008_indexes（逆序）
DROP MATERIALIZED VIEW IF EXISTS mv_geo_dataset_health;
DROP MATERIALIZED VIEW IF EXISTS mv_res_reserve_by_category;
DROP VIEW IF EXISTS v_res_metal_by_element;
DROP VIEW IF EXISTS v_sur_tunnel_length;
DROP VIEW IF EXISTS v_res_block_chain;
DROP VIEW IF EXISTS v_res_segment_grade;
DROP FUNCTION IF EXISTS fn_purge_expired_files(int);
DROP FUNCTION IF EXISTS fn_purge_expired_tasks(int);
DROP FUNCTION IF EXISTS fn_archive_audit_partition(date);
DROP FUNCTION IF EXISTS fn_ensure_audit_partition(date);
