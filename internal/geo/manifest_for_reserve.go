// manifest_for_reserve.go 给 M3（圈矿与储量）提供的输入凭据查询。
//
// 为什么单独一个文件：M2 的 DatasetManifest 需要 (datasetID, versionID) 两个参数，
// 而 M3 侧只持有版本 ID（res_segment.dataset_version_id）。这里补一个按版本反查的
// 只读入口，避免下游为了拿 datasetID 去裸查 geo 表。
//
// 该方法是**只读、幂等、无副作用**的：不改任何数据、不写审计。
// 跨模块调用走 cmd 层的适配器注入（架构校验禁止业务模块互相 import）。
package geo

import (
	"context"
)

// ManifestHashByVersion 按版本 ID 取 manifest 哈希（API-064 的 M3 便捷入口）。
func (s *Service) ManifestHashByVersion(ctx context.Context, mineID, versionID int64) (string, error) {
	var rows []struct {
		DatasetID int64 `gorm:"column:dataset_id"`
	}
	if err := s.repo.DB().WithContext(ctx).Raw(
		`SELECT dataset_id FROM geo_dataset_version WHERE id = ? AND mine_id = ?`,
		versionID, mineID).Scan(&rows).Error; err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", ErrNotFound
	}
	m, err := s.DatasetManifest(ctx, mineID, rows[0].DatasetID, versionID)
	if err != nil {
		return "", err
	}
	return m.ManifestHash, nil
}
