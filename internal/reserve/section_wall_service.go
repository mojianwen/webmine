// section_wall_service.go 断面切片墙的数据组装（PG-47 三维增强 / S2）。
//
// 这一层只做"把已有的只读数据拼成三维需要的形状"，不做任何几何计算：
//
//	坐标怎么落到世界、多边形怎么三角化，全部在前端（web/src/three/section-wall.ts）。
//	原因和 S1 单孔一样——三维是"看清楚"的工具，不能成为第二个计算口径。
//	面积、桩号、是否自交这些判定，一律用后端已经算好并落库的值。
//
// 契约：
//   - sections / polygons 永远是 []，不是 null（nonnull.go 的 PG-42 教训）；
//   - 只暴露三维用得到的字段，不把 created_by / version 这类内部列泄漏给前端。
package reserve

import "context"

// SectionWallSeries 系列摘要（三维图例与"墙是不是歪的"提示要用）。
type SectionWallSeries struct {
	ID            int64   `json:"id"`
	Code          string  `json:"code"`
	Name          string  `json:"name"`
	DirectionMode string  `json:"directionMode"`
	Azimuth       float64 `json:"azimuth"`
	Spacing       float64 `json:"spacing"`
	CutThickness  float64 `json:"cutThickness"`
	SectionCount  int     `json:"sectionCount"`
}

// SectionWallPolygon 一条轮廓（几何是断面局部坐标 WKT：[U, V]，V 即高程）。
type SectionWallPolygon struct {
	ID              int64    `json:"id"`
	PolygonNo       string   `json:"polygonNo"`
	Kind            string   `json:"kind"` // ore / waste / outline
	AreaValue       *float64 `json:"areaValue"`
	IsClosed        bool     `json:"isClosed"`
	IsSelfIntersect bool     `json:"isSelfIntersect"`
	Geometry        string   `json:"geometry"`
}

// SectionWallItem 一片断面（位置线 + 轮廓）。
type SectionWallItem struct {
	ID             int64                `json:"id"`
	SectionNo      string               `json:"sectionNo"`
	Station        float64              `json:"station"`
	Azimuth        float64              `json:"azimuth"`
	CutThickness   float64              `json:"cutThickness"`
	AreaTotal      *float64             `json:"areaTotal"`
	PolygonCount   int                  `json:"polygonCount"`
	IsClosed       bool                 `json:"isClosed"`
	IsExtrapolated bool                 `json:"isExtrapolated"`
	Trace          string               `json:"trace"`
	Polygons       []SectionWallPolygon `json:"polygons"`
}

// SectionWallResult 一个系列的完整切片墙。
type SectionWallResult struct {
	Series   SectionWallSeries `json:"series"`
	Sections []SectionWallItem `json:"sections"`
}

// SectionWall 取系列下所有断面与轮廓（三维切片墙的唯一数据入口）。
//
// 只读：不加事务、不加锁、写任何东西。前端拿到它就是"一次成型"的静态快照，
// 编辑保存后重新拉一次即可（不做增量推送——切片数量在几十的量级，重拉更简单也更不容易错）。
func (s *Service) SectionWall(ctx context.Context, mineID, seriesID int64) (*SectionWallResult, error) {
	if seriesID <= 0 {
		return nil, errBadParam("必须指定断面系列（seriesId）")
	}
	series, err := s.repo.SeriesGet(ctx, mineID, seriesID)
	if err != nil {
		return nil, notFoundOr(err, "断面系列不存在或不属于该矿山")
	}
	sections, err := s.repo.SectionListBySeries(ctx, mineID, seriesID)
	if err != nil {
		return nil, err
	}
	polys, err := s.repo.PolygonListBySeries(ctx, mineID, seriesID)
	if err != nil {
		return nil, err
	}

	// 一次遍历归并：轮廓按 section_id 分组，避免对每条断面再查一次
	bySection := make(map[int64][]SectionWallPolygon, len(sections))
	for _, p := range polys {
		bySection[p.SectionID] = append(bySection[p.SectionID], SectionWallPolygon{
			ID:              p.ID,
			PolygonNo:       p.PolygonNo,
			Kind:            p.PolygonKind,
			AreaValue:       p.AreaValue,
			IsClosed:        p.IsClosed,
			IsSelfIntersect: p.IsSelfIntersect,
			Geometry:        p.GeomWKT,
		})
	}

	items := make([]SectionWallItem, 0, len(sections))
	for _, sec := range sections {
		items = append(items, SectionWallItem{
			ID:             sec.ID,
			SectionNo:      sec.SectionNo,
			Station:        sec.Station,
			Azimuth:        sec.Azimuth,
			CutThickness:   sec.CutThickness,
			AreaTotal:      sec.AreaTotal,
			PolygonCount:   sec.PolygonCount,
			IsClosed:       sec.IsClosed,
			IsExtrapolated: sec.IsExtrapolated,
			Trace:          sec.TraceWKT,
			// 没有轮廓的断面（还没画）也要出现：空切片而不是 nil
			Polygons: nonNil(bySection[sec.ID]),
		})
	}

	return &SectionWallResult{
		Series: SectionWallSeries{
			ID:            series.ID,
			Code:          series.Code,
			Name:          series.Name,
			DirectionMode: series.DirectionMode,
			Azimuth:       series.Azimuth,
			Spacing:       series.Spacing,
			CutThickness:  series.CutThickness,
			SectionCount:  series.SectionCount,
		},
		Sections: items,
	}, nil
}
