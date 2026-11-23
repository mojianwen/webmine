// block_prism_service.go 块段棱柱的数据组装（PG-43 三维增强 / S3）。
//
// 这一层只做"把已有的只读数据拼成三维需要的形状"，不做任何几何计算：
//
//	多边形怎么三角化、棱柱怎么挤出、重叠怎么高亮，全部在前端
//	（web/src/three/block-prism.ts）。与 S1/S2 同一条边界——三维不成为第二个计算口径。
//
// 三条落位约定（写在这里是因为它们决定"画得像不像真的"）：
//
//	① 厚度用 thickness_vertical，不用 thickness_used。挤出是沿竖直方向做的，
//	   必须配垂直厚度；thickness_used 是当年参与体积计算的那个口径（可能是真厚度
//	   或水平厚度），拿它当竖直高度会画出一个厚度错 30%~200% 的棱柱，而它看起来
//	   和真的没区别。
//	② 高程只认 prj_level.elevation，不猜。没有中段的块段 LevelElevation 回 null，
//	   前端把它放到"未定位层"并报 issue，绝不按全场平均标高硬塞。
//	③ 重叠口径与写入时逐字一致（ST_Intersects + 交面积 > 1e-6），不能用包围盒相交
//	   ——相邻块段共用一条边界，包围盒天然相交。
//
// 契约：levels / blocks / overlaps 永远是 []，不是 null（nonnull.go 的 PG-42 教训）。
package reserve

import (
	"context"
	"sort"
	"time"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// BlockPrismLevel 三维里可用的中段层（由块段实际引用的中段派生，不是矿山的全部中段）。
type BlockPrismLevel struct {
	ID         int64   `json:"id"`
	Code       string  `json:"code"`
	Name       string  `json:"name"`
	Elevation  float64 `json:"elevation"`
	BlockCount int     `json:"blockCount"`
}

// BlockPrism 一块的棱柱原料（boundary 是世界坐标 WKT，厚度与标高可能为空）。
type BlockPrism struct {
	ID              int64    `json:"id"`
	BlockNo         string   `json:"blockNo"`
	BlockName       string   `json:"blockName"`
	Boundary        string   `json:"boundary"`
	ReserveCategory string   `json:"reserveCategory"`
	SourceMode      string   `json:"sourceMode"`
	CalcStatus      string   `json:"calcStatus"`
	IsExtrapolated  bool     `json:"isExtrapolated"`
	LevelID         *int64   `json:"levelId"`
	LevelCode       string   `json:"levelCode"`
	LevelElevation  *float64 `json:"levelElevation"`
	// FloorElevation 底板高程（B-06）：三维棱柱的起算面。
	// LevelElevation 只是它的一种来源，所以前端应优先读这个，读不到再退回中段标高。
	FloorElevation *float64 `json:"floorElevation"`
	FloorSource    string   `json:"floorSource"`
	AreaHorizontal *float64 `json:"areaHorizontal"`
	// ThicknessVertical 竖直厚度：三维挤出的唯一依据（见文件头 ①）。
	ThicknessVertical *float64 `json:"thicknessVertical"`
	ThicknessUsed     *float64 `json:"thicknessUsed"`
	ThicknessSource   string   `json:"thicknessSource"`
	ChainID           *int64   `json:"chainId"`
	CalcAt            *string  `json:"calcAt"`
	CalcValid         *bool    `json:"calcValid"`
	// Tonnage / Volume / Grades 来自与厚度同一条"最近一次计算"（见 repo 注释）。
	// 三维展示级用它做品位着色、拾取卡与图例统计；没算过的块段三者都为空。
	Tonnage *float64           `json:"tonnage"`
	Volume  *float64           `json:"volume"`
	Grades  map[string]float64 `json:"grades"`
	// Overlaps 与之真正重叠的块段 id（口径见文件头 ③）。
	Overlaps []int64 `json:"overlaps"`
}

// BlockPrismResult 一个项目的整片块段棱柱。
type BlockPrismResult struct {
	ProjectID int64             `json:"projectId"`
	Levels    []BlockPrismLevel `json:"levels"`
	Blocks    []BlockPrism      `json:"blocks"`
	// Elements 出现过的元素代号，按"覆盖块数"降序——第一个就是前端默认着色元素。
	// 空数组表示整片都没算过（不是 null，见文件头契约）。
	Elements []string `json:"elements"`
	// TotalTonnage / TotalVolume 只累加**有效**计算（is_valid=true）。
	// 失格结果（DTM/矿段变更后自动打标）不计入总量，另外用 InvalidCalcCount 提示。
	TotalTonnage float64 `json:"totalTonnage"`
	TotalVolume  float64 `json:"totalVolume"`
	// UnlocatedCount 既没有底板高程也没有中段标高的块段数（三维放到未定位层，不猜标高）。
	UnlocatedCount int `json:"unlocatedCount"`
	// FloorFilledCount 有底板高程的块段数（B-06 回填的成果；三维用它对高度）。
	FloorFilledCount int `json:"floorFilledCount"`
	// NoThicknessCount 没有厚度的块段数（三维只画轮廓线，不猜厚度）。
	NoThicknessCount int `json:"noThicknessCount"`
	// OverlapPairCount 重叠对数（每对算一次）。
	OverlapPairCount int `json:"overlapPairCount"`
	// InvalidCalcCount 最近一次计算已失格的块段数（有数字但不可用于出数）。
	InvalidCalcCount int `json:"invalidCalcCount"`
}

// BlockPrisms 取项目内所有块段的棱柱原料（三维块段体的唯一数据入口）。
//
// 只读：不加事务、不加锁、不写任何东西。块段一改（划分/合并/分解），
// 前端重新拉一次即可——块段数量在几百的量级，重拉比增量推送简单也更不容易错。
func (s *Service) BlockPrisms(ctx context.Context, mineID, projectID int64) (*BlockPrismResult, error) {
	if projectID <= 0 {
		return nil, errBadParam("必须指定储量项目（projectId）")
	}
	ok, err := s.repo.ProjectExistsInMine(ctx, mineID, projectID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errs.New(errs.CodeBadParam, "储量项目不存在或不属于该矿山")
	}

	rows, err := s.repo.BlockPrismList(ctx, mineID, projectID)
	if err != nil {
		return nil, err
	}
	pairs, err := s.repo.BlockOverlapPairs(ctx, mineID, projectID)
	if err != nil {
		return nil, err
	}

	// 重叠对按块段反推：一块可能同时压着好几块，列表直接给前端用
	overlaps := make(map[int64][]int64, len(rows))
	for _, p := range pairs {
		overlaps[p.A] = append(overlaps[p.A], p.B)
		overlaps[p.B] = append(overlaps[p.B], p.A)
	}

	// 中段层由块段实际引用派生：只列"画得出东西"的层，避免图例里一排空层。
	//
	// 用 map[id]*BlockPrismLevel 而不是"边 append 边取 &levels[len-1]"：
	// append 扩容会换底层数组，之前拿到的指针全部失效，后续 BlockCount++ 会写到
	// 已经没人引用的旧数组里（块段一多就静默少算，单测里块段少还看不出来）。
	levelByID := make(map[int64]*BlockPrismLevel, 8)
	// 元素覆盖块数：用来决定前端默认着色元素（覆盖最多的那个最可能是主元素）。
	// 不读"项目主元素"是有意的——prism 接口拿不到数据集上下文，
	// 而"实际被算出品位最多的元素"本身就是最可靠的答案。
	elementHits := make(map[string]int, 4)

	out := make([]BlockPrism, 0, len(rows))
	unlocated := 0
	noThickness := 0
	floorFilled := 0
	invalidCalc := 0
	var totalTonnage, totalVolume float64

	for _, r := range rows {
		grades := decodeGrades(r.GradesRaw)
		out = append(out, BlockPrism{
			ID:                r.ID,
			BlockNo:           r.BlockNo,
			BlockName:         derefStr(r.BlockName),
			Boundary:          r.BoundaryWKT,
			ReserveCategory:   r.ReserveCategory,
			SourceMode:        r.SourceMode,
			CalcStatus:        r.CalcStatus,
			IsExtrapolated:    r.IsExtrapolated,
			LevelID:           r.LevelID,
			LevelCode:         derefStr(r.LevelCode),
			LevelElevation:    r.LevelElevation,
			FloorElevation:    r.FloorElevation,
			FloorSource:       derefStr(r.FloorSource),
			AreaHorizontal:    r.AreaHorizontal,
			ThicknessVertical: r.ThicknessVert,
			ThicknessUsed:     r.ThicknessUsed,
			ThicknessSource:   derefStr(r.ThicknessSource),
			ChainID:           r.ChainID,
			CalcAt:            fmtTimePtr(r.CalcAt),
			CalcValid:         r.CalcValid,
			Tonnage:           r.Tonnage,
			Volume:            r.Volume,
			Grades:            grades,
			Overlaps:          nonNil(overlaps[r.ID]),
		})

		for code := range grades {
			elementHits[code]++
		}
		// 汇总只吃有效计算：失格结果有数字，但那是"上一版图形算出来的数"，
		// 混进总量会让明细之和与汇总对不上（而且没人看得出对不上）。
		if r.CalcValid != nil && *r.CalcValid {
			if r.Tonnage != nil {
				totalTonnage += *r.Tonnage
			}
			if r.Volume != nil {
				totalVolume += *r.Volume
			}
		} else if r.CalcValid != nil {
			invalidCalc++
		}

		if r.FloorElevation != nil {
			floorFilled++
		}
		// 三维定位优先用底板高程（B-06）：中段标高只是它的来源之一，
		// 回填过的块段即使没挂中段也能落到正确高度，不该再算"未定位"。
		if r.FloorElevation == nil && r.LevelElevation == nil {
			unlocated++
		}
		if r.LevelID != nil && r.LevelElevation != nil {
			if lv, seen := levelByID[*r.LevelID]; seen {
				lv.BlockCount++
			} else {
				levelByID[*r.LevelID] = &BlockPrismLevel{
					ID:         *r.LevelID,
					Code:       derefStr(r.LevelCode),
					Name:       derefStr(r.LevelName),
					Elevation:  *r.LevelElevation,
					BlockCount: 1,
				}
			}
		}
		if r.ThicknessVert == nil {
			noThickness++
		}
	}

	levels := make([]BlockPrismLevel, 0, len(levelByID))
	for _, lv := range levelByID {
		levels = append(levels, *lv)
	}
	// 从上到下排：三维里上层压在层之上，图例顺序也要对得上
	sort.Slice(levels, func(i, j int) bool {
		if levels[i].Elevation != levels[j].Elevation {
			return levels[i].Elevation > levels[j].Elevation
		}
		return levels[i].ID < levels[j].ID
	})

	// 元素按覆盖块数降序；块数相同按字母序，保证同一份数据每次返回顺序一致
	// （否则前端"默认元素"会在两次刷新之间跳来跳去，同一张图两种颜色）。
	elements := make([]string, 0, len(elementHits))
	for code := range elementHits {
		elements = append(elements, code)
	}
	sort.Slice(elements, func(i, j int) bool {
		if elementHits[elements[i]] != elementHits[elements[j]] {
			return elementHits[elements[i]] > elementHits[elements[j]]
		}
		return elements[i] < elements[j]
	})

	return &BlockPrismResult{
		ProjectID:        projectID,
		Levels:           nonNil(levels),
		Blocks:           nonNil(out),
		Elements:         nonNil(elements),
		TotalTonnage:     totalTonnage,
		TotalVolume:      totalVolume,
		UnlocatedCount:   unlocated,
		FloorFilledCount: floorFilled,
		NoThicknessCount: noThickness,
		OverlapPairCount: len(pairs),
		InvalidCalcCount: invalidCalc,
	}, nil
}

// fmtTimePtr 时间指针 → 字符串指针（nil 保持 nil，前端好判"有没有算过"）。
//
// 不直接透传 time.Time：零值会被序列化成 "0001-01-01T00:00:00Z"，
// 前端一看"有值"就当成算过了，属于最容易被忽略的一类假数据。
func fmtTimePtr(t *time.Time) *string {
	if t == nil || t.IsZero() {
		return nil
	}
	s := t.Format(time.RFC3339)
	return &s
}
