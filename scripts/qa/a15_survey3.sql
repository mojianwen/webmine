-- A-15 勘察三：精确统计每个待搬子集的行数。只读。
\pset footer off
\timing off

SELECT 'geo_dataset' t, count(*) n FROM geo_dataset WHERE mine_id=1 AND project_id=1
UNION ALL SELECT 'geo_dataset_version', count(*) FROM geo_dataset_version WHERE mine_id=1 AND dataset_id IN (SELECT id FROM geo_dataset WHERE mine_id=1 AND project_id=1)
UNION ALL SELECT 'geo_dataset_change', count(*) FROM geo_dataset_change WHERE mine_id=1 AND dataset_id IN (SELECT id FROM geo_dataset WHERE mine_id=1 AND project_id=1)
UNION ALL SELECT 'geo_field_mapping', count(*) FROM geo_field_mapping WHERE mine_id=1 AND dataset_id IN (SELECT id FROM geo_dataset WHERE mine_id=1 AND project_id=1)
UNION ALL SELECT 'geo_import_batch', count(*) FROM geo_import_batch WHERE mine_id=1 AND dataset_id IN (SELECT id FROM geo_dataset WHERE mine_id=1 AND project_id=1)
UNION ALL SELECT 'geo_hole', count(*) FROM geo_hole WHERE mine_id=1 AND dataset_id IN (SELECT id FROM geo_dataset WHERE mine_id=1 AND project_id=1)
UNION ALL SELECT 'geo_hole_survey', count(*) FROM geo_hole_survey WHERE mine_id=1 AND hole_id IN (SELECT id FROM geo_hole WHERE mine_id=1 AND dataset_id IN (SELECT id FROM geo_dataset WHERE mine_id=1 AND project_id=1))
UNION ALL SELECT 'geo_lithology_interval', count(*) FROM geo_lithology_interval WHERE mine_id=1 AND dataset_id IN (SELECT id FROM geo_dataset WHERE mine_id=1 AND project_id=1)
UNION ALL SELECT 'geo_sample', count(*) FROM geo_sample WHERE mine_id=1 AND dataset_id IN (SELECT id FROM geo_dataset WHERE mine_id=1 AND project_id=1)
UNION ALL SELECT 'geo_sample_grade', count(*) FROM geo_sample_grade WHERE mine_id=1 AND dataset_id IN (SELECT id FROM geo_dataset WHERE mine_id=1 AND project_id=1)
UNION ALL SELECT 'geo_sample_density', count(*) FROM geo_sample_density WHERE mine_id=1 AND dataset_id IN (SELECT id FROM geo_dataset WHERE mine_id=1 AND project_id=1)
UNION ALL SELECT 'geo_stat_result', count(*) FROM geo_stat_result WHERE mine_id=1 AND dataset_id IN (SELECT id FROM geo_dataset WHERE mine_id=1 AND project_id=1)
UNION ALL SELECT 'geo_check_batch', count(*) FROM geo_check_batch WHERE mine_id=1 AND dataset_id IN (SELECT id FROM geo_dataset WHERE mine_id=1 AND project_id=1)
UNION ALL SELECT 'geo_check_issue', count(*) FROM geo_check_issue WHERE mine_id=1 AND check_batch_id IN (SELECT id FROM geo_check_batch WHERE mine_id=1 AND dataset_id IN (SELECT id FROM geo_dataset WHERE mine_id=1 AND project_id=1))
UNION ALL SELECT 'geo_quality_report', count(*) FROM geo_quality_report WHERE mine_id=1 AND dataset_id IN (SELECT id FROM geo_dataset WHERE mine_id=1 AND project_id=1)
UNION ALL SELECT 'res_cutoff_scheme', count(*) FROM res_cutoff_scheme WHERE mine_id=1 AND project_id=1
UNION ALL SELECT 'res_cutoff_item', count(*) FROM res_cutoff_item WHERE mine_id=1 AND cutoff_scheme_id IN (SELECT id FROM res_cutoff_scheme WHERE mine_id=1 AND project_id=1)
UNION ALL SELECT 'res_segment', count(*) FROM res_segment WHERE mine_id=1 AND project_id=1
UNION ALL SELECT 'res_segment_evidence', count(*) FROM res_segment_evidence WHERE mine_id=1 AND segment_id IN (SELECT id FROM res_segment WHERE mine_id=1 AND project_id=1)
UNION ALL SELECT 'res_block', count(*) FROM res_block WHERE mine_id=1 AND project_id=1
UNION ALL SELECT 'res_block_calc', count(*) FROM res_block_calc WHERE mine_id=1 AND project_id=1
UNION ALL SELECT 'res_calc_chain', count(*) FROM res_calc_chain WHERE mine_id=1 AND project_id=1
UNION ALL SELECT 'res_compare', count(*) FROM res_compare WHERE mine_id=1 AND project_id=1
UNION ALL SELECT 'res_section_series', count(*) FROM res_section_series WHERE mine_id=1 AND project_id=1
UNION ALL SELECT 'res_section', count(*) FROM res_section WHERE mine_id=1 AND series_id IN (SELECT id FROM res_section_series WHERE mine_id=1 AND project_id=1)
UNION ALL SELECT 'res_section_polygon', count(*) FROM res_section_polygon WHERE mine_id=1 AND section_id IN (SELECT id FROM res_section WHERE mine_id=1 AND series_id IN (SELECT id FROM res_section_series WHERE mine_id=1 AND project_id=1))
UNION ALL SELECT 'res_section_calc', count(*) FROM res_section_calc WHERE mine_id=1 AND project_id=1
UNION ALL SELECT 'res_section_calc_item', count(*) FROM res_section_calc_item WHERE mine_id=1 AND section_calc_id IN (SELECT id FROM res_section_calc WHERE mine_id=1 AND project_id=1)
UNION ALL SELECT 'res_reserve_version', count(*) FROM res_reserve_version WHERE mine_id=1 AND project_id=1
UNION ALL SELECT 'srf_point_set', count(*) FROM srf_point_set WHERE mine_id=1 AND project_id=1
UNION ALL SELECT 'srf_point', count(*) FROM srf_point WHERE mine_id=1 AND point_set_id IN (SELECT id FROM srf_point_set WHERE mine_id=1 AND project_id=1)
UNION ALL SELECT 'srf_dtm', count(*) FROM srf_dtm WHERE mine_id=1 AND project_id=1
UNION ALL SELECT 'srf_mesh_chunk', count(*) FROM srf_mesh_chunk WHERE mine_id=1 AND dtm_id IN (SELECT id FROM srf_dtm WHERE mine_id=1 AND project_id=1)
UNION ALL SELECT 'srf_volume_result', count(*) FROM srf_volume_result WHERE mine_id=1 AND project_id=1
UNION ALL SELECT 'srf_volume_layer', count(*) FROM srf_volume_layer WHERE mine_id=1 AND volume_result_id IN (SELECT id FROM srf_volume_result WHERE mine_id=1 AND project_id=1)
UNION ALL SELECT 'srf_balance', count(*) FROM srf_balance WHERE mine_id=1 AND project_id=1
UNION ALL SELECT 'sys_task(project=1)', count(*) FROM sys_task WHERE mine_id=1 AND project_id=1
ORDER BY 1;
