// stat_service.go 基本统计与分区统计（F-B11 / F-B12）。
//
// 口径（与 ALG-07 C7 一致）：只统计"参与平均"的样品
// （topgrade_mode IS NULL OR 'cap'）——否则 separate/exclude 的特高值会把均值拉虚高。
// 空品位单独计入 null_count，绝不当 0（F-B11 规则①）。
package geo

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// StatRun 统计入参。
type StatRun struct {
	DatasetID    int64    `json:"datasetId"`
	ElementCodes []string `json:"elementCodes"`
	Weighted     bool     `json:"weighted"`
	ZoneDim      string   `json:"zoneDim"` // 空 = 基本统计；lithology/level/hole_type/segment
	VersionID    *int64   `json:"versionId"`
}

// StatRunResult 统计结果（返回给前端的视图）。
type StatRunResult struct {
	VersionID int64          `json:"versionId"`
	StatType  string         `json:"statType"`
	ZoneDim   string         `json:"zoneDim"`
	Items     []StatItemView `json:"items"`
}

// StatItemView 单元素（单分区）统计视图。
type StatItemView struct {
	ElementCode string         `json:"elementCode"`
	ZoneCode    string         `json:"zoneCode,omitempty"`
	SampleCount int            `json:"sampleCount"`
	NullCount   int            `json:"nullCount"`
	IsWeighted  bool           `json:"isWeighted"`
	Stats       calc.Stats     `json:"stats"`
	Histogram   calc.Histogram `json:"histogram"`
}

// RunStats 执行统计（基本或分区），覆盖写该版本的同类结果。
func (s *Service) RunStats(ctx context.Context, mineID, userID int64, in StatRun) (*StatRunResult, error) {
	if _, err := s.repo.DatasetGet(ctx, mineID, in.DatasetID); err != nil {
		return nil, err
	}
	if len(in.ElementCodes) == 0 {
		return nil, errs.New(errs.CodeBadParam, "请至少选择一个统计元素")
	}
	statType := "basic"
	if in.ZoneDim != "" {
		statType = "zone"
		switch in.ZoneDim {
		case "lithology", "level", "hole_type":
		case "segment":
			return nil, errs.New(errs.CodeBadParam, "按矿段分区统计依赖 M3 圈矿结果，当前阶段请用岩性/中段/孔别分区")
		default:
			return nil, errs.New(errs.CodeBadParam, "分区维度必须是 lithology / level / hole_type / segment")
		}
	}

	// 绑定版本：优先用指定版本，否则确保有当前版本
	var versionID int64
	if in.VersionID != nil {
		v, err := s.GetVersion(ctx, mineID, *in.VersionID)
		if err != nil {
			return nil, err
		}
		versionID = v.ID
	} else {
		v, err := s.EnsureCurrentVersion(ctx, mineID, in.DatasetID, userID)
		if err != nil {
			return nil, err
		}
		versionID = v.ID
	}

	// 取数：元素 + 分区键 + 值 + 长度（一次 SQL，按需分组在应用层做）
	type row struct {
		Element    string   `gorm:"column:element_code"`
		Zone       *string  `gorm:"column:zone"`
		GradeValue *float64 `gorm:"column:grade_value"`
		Length     float64  `gorm:"column:length"`
	}
	zoneExpr := "NULL"
	switch in.ZoneDim {
	case "lithology":
		zoneExpr = "s.lith_code"
	case "level":
		zoneExpr = "h.level_id::text"
	case "hole_type":
		zoneExpr = "h.hole_type"
	}
	sql := fmt.Sprintf(`
		SELECT g.element_code, %s AS zone, g.grade_value,
		       (s.depth_to - s.depth_from) AS length
		FROM geo_sample s
		JOIN geo_sample_grade g ON g.sample_id = s.id
		JOIN geo_hole h ON s.hole_id = h.id
		WHERE s.mine_id = ? AND s.dataset_id = ? AND s.deleted_at IS NULL
		  AND (g.topgrade_mode IS NULL OR g.topgrade_mode = 'cap')
		  AND g.element_code = ANY(?::varchar[])`, zoneExpr)

	var rows []row
	if err := s.repo.DB().WithContext(ctx).Raw(sql, mineID, in.DatasetID, StringSlice(in.ElementCodes)).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errs.New(errs.CodeGradeOutRange,
			"所选元素在该数据集中没有可用品位数据（请确认已导入化验品位）")
	}

	// 分桶：element(+zone) → []StatValue
	type key struct{ element, zone string }
	buckets := map[key][]calc.StatValue{}
	keys := make([]key, 0)
	for _, r := range rows {
		z := ""
		if r.Zone != nil {
			z = *r.Zone
		}
		k := key{r.Element, z}
		if _, ok := buckets[k]; !ok {
			keys = append(keys, k)
		}
		buckets[k] = append(buckets[k], calc.StatValue{Value: r.GradeValue, Length: r.Length})
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].element != keys[j].element {
			return keys[i].element < keys[j].element
		}
		return keys[i].zone < keys[j].zone
	})

	// 计算 + 组装落库行
	out := &StatRunResult{VersionID: versionID, StatType: statType, ZoneDim: in.ZoneDim,
		Items: make([]StatItemView, 0, len(keys))}
	dbRows := make([]StatResult, 0, len(keys))
	for _, k := range keys {
		r := calc.ComputeStats(buckets[k], in.Weighted)
		view := StatItemView{
			ElementCode: k.element, ZoneCode: k.zone,
			SampleCount: r.SampleCount, NullCount: r.NullCount,
			IsWeighted: r.IsWeighted, Stats: r.Stats, Histogram: r.Histogram,
		}
		out.Items = append(out.Items, view)

		statsJSON, _ := json.Marshal(r.Stats)
		histJSON, _ := json.Marshal(r.Histogram)
		dbr := StatResult{
			MineID: mineID, DatasetID: in.DatasetID, DatasetVersionID: versionID,
			StatType: statType, ElementCode: k.element,
			SampleCount: r.SampleCount, NullCount: r.NullCount, IsWeighted: r.IsWeighted,
			Stats: statsJSON, Histogram: histJSON, CreatedBy: userID,
		}
		if in.ZoneDim != "" {
			zd, zc := in.ZoneDim, k.zone
			dbr.ZoneDim, dbr.ZoneCode = &zd, &zc
		}
		dbRows = append(dbRows, dbr)
	}

	if err := s.repo.StatResultReplace(ctx, nil, versionID, statType, dbRows); err != nil {
		return nil, err
	}
	return out, nil
}

// ListStats 读已落库的统计结果（页面刷新用，不重算）。
func (s *Service) ListStats(ctx context.Context, mineID, datasetID int64, statType string) ([]StatItemView, error) {
	if _, err := s.repo.DatasetGet(ctx, mineID, datasetID); err != nil {
		return nil, err
	}
	v, err := s.repo.VersionCurrent(ctx, datasetID)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return []StatItemView{}, nil
	}
	rows, err := s.repo.StatResultList(ctx, v.ID, statType)
	if err != nil {
		return nil, err
	}
	out := make([]StatItemView, 0, len(rows))
	for _, r := range rows {
		var st calc.Stats
		var hg calc.Histogram
		_ = json.Unmarshal(r.Stats, &st)
		_ = json.Unmarshal(r.Histogram, &hg)
		zone := ""
		if r.ZoneCode != nil {
			zone = *r.ZoneCode
		}
		out = append(out, StatItemView{
			ElementCode: r.ElementCode, ZoneCode: zone,
			SampleCount: r.SampleCount, NullCount: r.NullCount,
			IsWeighted: r.IsWeighted, Stats: st, Histogram: hg,
		})
	}
	return out, nil
}
