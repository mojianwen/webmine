// assemble.go 出图装配：体检 → 坐标网 → 主图 → 图例 → 图签 → 写 DXF。
//
// 一个装配器两个渲染器（见包注释第 1 条）：prepare / preview / export 都调 buildSheet，
// 区别只在最后把 sheet 交给 toDXF 还是 toPreview。要让"统计与预览一致"成立，
// 这是唯一可靠的结构——两份装配代码迟早漂移。
//
// 坐标系：世界 (E,N) → 图纸 (x,y) 毫米，比例 k = 1000 / 比例分母（mm per m）。
// 图纸原点在图框左下角，Y 轴朝北。R12 打开后 1 图形单位 = 1 mm，打印即 1:比例。
package output

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/dxf"
	"github.com/daoyuntech/webmine/pkg/geom"
)

// nowFn 时钟钩子：图签日期要在单测里可控，否则"日期"这一项永远只能断言"非空"。
var nowFn = time.Now

// 要素类型（与设计 7.3.32 的 elements[].type 一致；drillhole / ore_block 见 Q4 的答复）。
const (
	elTraverse  = "traverse"
	elSection   = "tunnel_section"
	elGrade     = "grade_line"
	elPoint     = "sample_point"
	elDrillhole = "drillhole"
	elBlock     = "ore_block"
	elText      = "text"
	elLegend    = "legend"
	elGrid      = "coord_net"
	elTitle     = "title_block"
)

// 主图要素类型（参与要素统计，也决定绘制顺序）。坐标网/图例/图签是装饰，不计入统计——
// 设计示例的 total 就是主图要素之和，用户拿它跟"图上有多少条线"对不上才有问题。
//
// 顺序是**固定**的，不按用户勾选顺序：勾选顺序变了图就变了字节，而"两次出图
// 完全一致"是可复现性的验收条件。钻孔/块段插在测量点之后、注记之前——注记
// 永远画在最上层，否则手写的说明会被图形压住。
var mainTypes = []string{elTraverse, elSection, elGrade, elPoint, elDrillhole, elBlock, elText}

// layerSpec 一个图层的出图属性。
type layerSpec struct {
	Code     string
	Name     string // 中文名，进图例（GBK 代码页，可以写中文）
	ColorRGB int
	LineType string
	InLegend bool
}

// defaultLayers 内置图层。矿山没建 prj_layer 字典时用它，
// 保证"新矿第一次出图"也有一张图层规范的图，而不是所有线挤在 0 层。
var defaultLayers = map[string]layerSpec{
	elTraverse:  {"SUR-TRAVERSE", "导线", 0xFF0000, "CONTINUOUS", true},
	elSection:   {"SUR-SECTION", "巷道断面", 0x00AA00, "CONTINUOUS", true},
	elGrade:     {"SUR-GRADE", "腰线", 0x0000FF, "DASHED", true},
	elPoint:     {"SUR-POINT", "测量点", 0x000000, "CONTINUOUS", true},
	elDrillhole: {"GEO-DRILL", "钻孔", 0x008080, "CONTINUOUS", true},
	elBlock:     {"RES-BLOCK", "矿段边界", 0xCC00CC, "DASHED", true},
	elText:      {"SUR-ANNO", "注记", 0x000000, "CONTINUOUS", false},
	elGrid:      {"DRW-GRID", "坐标网", 0x888888, "CONTINUOUS", false},
	elLegend:    {"DRW-LEGEND", "图例", 0x000000, "CONTINUOUS", false},
	elTitle:     {"DRW-TITLE", "图签", 0x000000, "CONTINUOUS", false},
}

// geoItem 从库里读出来的一项要素（世界坐标）。
type geoItem struct {
	ID   int64
	Name string
	Pts  [][3]float64
	Text string
}

// enrich 图签需要的"库里的名字"。缺项即为空串，由 buildSheet 判成 Missing。
type enrich struct {
	MineName  string
	LevelName string
	// LevelCode 中段代号（图号模板 {level}-{seq} 用的是代号，不是名称）
	LevelCode string
	CRSName   string
	UserName  string
}

// sheetEnt 图纸上的一个图元（**图纸毫米**）。
type sheetEnt struct {
	Closed bool
	Kind   string // polyline / text / circle
	Pts    [][2]float64
	Text   string
	H      float64
	Rot    float64
}

// sheetLayer 一个图层。
type sheetLayer struct {
	Spec layerSpec
	Ents []sheetEnt
}

// sheet 一张排好版的图。
type sheet struct {
	PaperW     float64
	PaperH     float64
	Margin     float64
	ScaleDenom int
	Win        WorldRect
	Layers     []*sheetLayer
	Stats      map[string]int
	Checks     []CheckView
	Warnings   []string
	TitleBlock []TitleFieldView
	// FrameLabel 图签九项里"锚点"的来源：default（默认九宫格）或 custom（图框自带）。
	FrameLabel string
}

// k 每米对应多少毫米图纸。
func (s *sheet) k() float64 { return 1000.0 / float64(s.ScaleDenom) }

// toPaper 世界 (E,N) → 图纸 mm。
func (s *sheet) toPaper(e, n float64) [2]float64 {
	k := s.k()
	return [2]float64{
		s.Margin + (e-s.Win.MinE)*k,
		s.Margin + (n-s.Win.MinN)*k,
	}
}

// drawable 去边框后的可画区域（mm）。
func (s *sheet) drawable() (w, h float64) {
	return s.PaperW - 2*s.Margin, s.PaperH - 2*s.Margin
}

// assembleInput buildSheet 的入参（把 DB 依赖挡在外面，便于单测）。
type assembleInput struct {
	In     PrepareRequest
	Frame  *Frame
	Enrich enrich
	Geo    map[string][]geoItem
	// Layers 图层字典解析结果（key = 要素类型）。nil 表示全用内置默认。
	Layers map[string]layerSpec
	// ExtraChecks 来自库里的体检结果（BR-17），装配阶段只负责合并进清单。
	ExtraChecks []CheckView
}

// buildSheet 六阶段装配。
//
// 阶段顺序不能变：体检必须在算窗口之前（否则体检不通过时已经算完一遍几何），
// 图签装配必须在写图元之前（九项缺项要现在报，不能等文件落盘才发现）。
func buildSheet(ai assembleInput) (*sheet, error) {
	in := ai.In
	if ai.Frame == nil {
		return nil, errs.New(errs.CodeBadParam, "缺少图框模板")
	}
	cfg := parseFrameConfig(ai.Frame.FrameConfig)
	paperW, paperH, err := paperDims(ai.Frame.PaperSize, cfg)
	if err != nil {
		return nil, err
	}
	margin := 25.0
	if v, ok := numOpt(cfg, "margin"); ok && v > 0 && v < math.Min(paperW, paperH)/3 {
		margin = v
	}
	spacing := 100.0
	if v, ok := numOpt(cfg, "coordNetSpacing"); ok && v > 0 {
		spacing = v
	}
	// 单个要素的 coord_net 选项可以覆盖图框默认间距（同一矿不同图要求不同）。
	for _, e := range in.Elements {
		if e.Type == elGrid {
			if v, ok := numOpt(e.Options, "spacing"); ok && v >= 10 {
				spacing = v
			}
		}
	}

	scale := in.ScaleDenom
	if scale <= 0 {
		scale = ai.Frame.ScaleDenom
	}
	if scale <= 0 || scale > 20000 {
		return nil, errs.New(errs.CodeFrameUnsupported, fmt.Sprintf(
			"比例分母 %d 不在 1~20000 之间：请填 500 / 1000 / 2000 这类整数（1:2000 就填 2000）", scale))
	}

	sh := &sheet{
		PaperW: paperW, PaperH: paperH, Margin: margin, ScaleDenom: scale,
		Stats: map[string]int{}, Checks: []CheckView{}, Warnings: []string{},
	}

	// ---- 阶段 1：体检 ----
	sh.Checks = append(sh.Checks, ai.ExtraChecks...)
	anchors := parseTitleBlock(ai.Frame.TitleBlock)
	if miss := missingTitleAnchors(anchors); len(miss) > 0 {
		return nil, errs.New(errs.CodeTplMissingCol, fmt.Sprintf(
			"图框模板「%s」的图签字段映射缺 %d 项（%s）：九项必须齐全，"+
				"要么删掉 title_block 用默认版式，要么把九项锚点补齐",
			ai.Frame.Code, len(miss), strings.Join(miss, "、")))
	}
	sh.FrameLabel = "default"
	if len(anchors) > 0 {
		sh.FrameLabel = "custom"
	}

	// 只有被选中的要素类型才有内容；空清单直接拒——否则会生成一张只有图框的"空图"，
	// 用户以为出图成功，打印出来才发现没东西。
	types := map[string]bool{}
	for _, e := range in.Elements {
		types[e.Type] = true
	}
	if len(types) == 0 {
		// 中文名取自 defaultLayers，不手写：加一类要素时这里自动跟着变，
		// 免得提示里少一项、用户以为那类要素不存在。
		names := make([]string, 0, len(mainTypes))
		for _, t := range mainTypes {
			names = append(names, defaultLayers[t].Name)
		}
		return nil, errs.New(errs.CodeBadParam,
			"要素清单为空：请至少勾选一类要素（"+strings.Join(names, " / ")+"）")
	}

	// ---- 阶段 0.5：算世界窗口（要先把几何捞进来，所以放在体检之后）----
	bbox, ok := contentBBox(ai.Geo, types)
	if !ok {
		if types[elGrid] || types[elTitle] || types[elLegend] {
			return nil, errs.New(errs.CodeBadParam,
				"当前筛选条件下没有可画的几何：只有坐标网/图例/图签，出图会得到一张空图。"+
					"请换中段或项目，或先补录导线与断面")
		}
		return nil, errs.New(errs.CodeBadParam, "没有可画的几何：请检查中段/项目筛选条件")
	}

	k := sh.k()
	drawW, drawH := sh.drawable()
	winW, winH := drawW/k, drawH/k // 该图幅+比例能看到的世界范围（米）

	// 装不下就报 80004。这条判据是"图幅/比例不支持"真正的含义：
	// 不是比例不在白名单，而是这批要素在这张图上放不下。
	if bbox.Width() > winW+1e-6 || bbox.Height() > winH+1e-6 {
		return nil, errs.New(errs.CodeFrameUnsupported, fmt.Sprintf(
			"%s 图幅在 1:%d 下可画范围 %.0f×%.0f m（去边框后），当前要素范围 %.0f×%.0f m 装不下："+
				"建议改用 1:%d 或换更大图幅",
			ai.Frame.PaperSize, scale, winW, winH, bbox.Width(), bbox.Height(),
			suggestScale(bbox.Width(), bbox.Height(), drawW, drawH, scale)))
	}

	// 窗口对齐到坐标网：不取整的话网格线是"500137.5"这种数，图上标注全是零头，
	// 现场核对时没法用"这条线是 500100 还是 500200"来定位。
	ce := (bbox.MinE + bbox.MaxE) / 2
	cn := (bbox.MinN + bbox.MaxN) / 2
	minE := math.Floor((ce-winW/2)/spacing) * spacing
	minN := math.Floor((cn-winH/2)/spacing) * spacing
	sh.Win = WorldRect{MinE: minE, MinN: minN, MaxE: minE + winW, MaxN: minN + winH}

	// ---- 阶段 2~5：按固定顺序建图层，保证两次出图字节级可比 ----
	sh.addLayer(defaultLayers[elGrid])
	if types[elGrid] {
		sh.drawCoordNet(spacing)
	}

	// 主图：按 mainTypes 的顺序，不按用户勾选顺序——勾选顺序变了图就变了字节，
	// 而"两次出图完全一致"是可复现性的验收条件。
	for _, t := range mainTypes {
		if !types[t] {
			continue
		}
		spec := layerSpecOf(ai, t)
		if t == elText {
			sh.drawTexts(spec, ai.Geo[t])
			continue
		}
		sh.drawGeometry(spec, t, ai.Geo[t])
	}

	if types[elLegend] {
		sh.addLayer(defaultLayers[elLegend])
		sh.drawLegend(spacing)
	}

	// ---- 阶段 5：图签（九项）----
	tf := sh.titleFields(in, ai.Enrich, ai.Frame)
	sh.TitleBlock = tf
	if types[elTitle] {
		sh.addLayer(defaultLayers[elTitle])
		sh.drawTitleBlock(anchors)
	}

	return sh, nil
}

// layerSpecOf 取某类要素的图层属性：元素自带 layerId → 图框图层字典 → 内置默认。
//
// 优先级这样定：调用方显式指定的一定要生效（现场可能把腰线画到"巷道"层）；
// 没指定才看矿山的图层字典；字典没有就用内置。三层兜底保证"总有地方画"。
func layerSpecOf(ai assembleInput, t string) layerSpec {
	if ai.Layers != nil {
		if sp, ok := ai.Layers[t]; ok {
			return sp
		}
	}
	return defaultLayers[t]
}

// contentBBox 所有待画要素的世界包围盒。
func contentBBox(geo map[string][]geoItem, types map[string]bool) (WorldRect, bool) {
	var r WorldRect
	first := true
	for _, t := range mainTypes {
		if !types[t] {
			continue
		}
		for _, it := range geo[t] {
			for _, p := range it.Pts {
				if first {
					r = WorldRect{MinE: p[0], MaxE: p[0], MinN: p[1], MaxN: p[1]}
					first = false
					continue
				}
				r.MinE = math.Min(r.MinE, p[0])
				r.MaxE = math.Max(r.MaxE, p[0])
				r.MinN = math.Min(r.MinN, p[1])
				r.MaxN = math.Max(r.MaxN, p[1])
			}
		}
	}
	return r, !first
}

// suggestScale 建议一个装得下的比例（取标准比例的上一档）。
//
// 单位要小心：cw/ch 是世界米，drawW/drawH 是图纸毫米，
// 1 mm 图纸对应 scale/1000 米，所以所需分母 = 米 / 毫米 × 1000。
// 写成 × 当前分母 会把 3000 m 的图建议成 1:20000（差 4 倍），
// 用户照着改了还是装不下，然后就不信这个提示了。
func suggestScale(cw, ch, drawW, drawH float64, cur int) int {
	need := math.Max(cw/drawW, ch/drawH) * 1000
	for _, s := range []float64{200, 500, 1000, 2000, 5000, 10000, 20000} {
		if s >= need-1e-9 {
			return int(s)
		}
	}
	return 20000
}

// addLayer 建图层（同码只建一次）。
func (s *sheet) addLayer(spec layerSpec) *sheetLayer {
	for _, l := range s.Layers {
		if l.Spec.Code == spec.Code {
			return l
		}
	}
	l := &sheetLayer{Spec: spec, Ents: []sheetEnt{}}
	s.Layers = append(s.Layers, l)
	return l
}

// layerByCode 找已有图层。
func (s *sheet) layerByCode(code string) *sheetLayer {
	for _, l := range s.Layers {
		if l.Spec.Code == code {
			return l
		}
	}
	return nil
}

// drawCoordNet 坐标网 + 边注。
//
// 只画落到图内的整 spacing 倍数，不画"边上一半"的线：那种线在图上看着像图框，
// 实际是 500123.7 这种非整值，核对坐标时会误导。
func (s *sheet) drawCoordNet(spacing float64) {
	l := s.layerByCode(defaultLayers[elGrid].Code)
	if l == nil {
		return
	}
	nx := int(math.Floor(s.Win.MaxE/spacing) - math.Ceil(s.Win.MinE/spacing) + 1)
	ny := int(math.Floor(s.Win.MaxN/spacing) - math.Ceil(s.Win.MinN/spacing) + 1)
	if nx*ny > 40000 {
		s.Warnings = append(s.Warnings, fmt.Sprintf(
			"坐标网间距 %.0f m 在图内要画 %d×%d 格，已跳过坐标网：请把间距改大", spacing, nx, ny))
		return
	}
	// 坐标换算只做一次：toPaper 里已经减过窗口原点，
	// 再叠加一次"原点偏移"会让网格线飞到图纸外面（实测 -249575 mm）。
	for e := math.Ceil(s.Win.MinE/spacing) * spacing; e <= s.Win.MaxE; e += spacing {
		x := s.toPaper(e, s.Win.MinN)[0]
		l.Ents = append(l.Ents, sheetEnt{Kind: "polyline", Pts: [][2]float64{
			{x, s.Margin}, {x, s.PaperH - s.Margin},
		}})
		// 注记放在下边框内侧，字高 2.5 mm（GB/T 14689 对 2.5 是允许的最小档）
		l.Ents = append(l.Ents, sheetEnt{Kind: "text", Pts: [][2]float64{{x + 0.5, s.Margin + 0.8}},
			Text: fmt.Sprintf("E%.0f", e), H: 2.5})
	}
	for n := math.Ceil(s.Win.MinN/spacing) * spacing; n <= s.Win.MaxN; n += spacing {
		y := s.toPaper(s.Win.MinE, n)[1]
		l.Ents = append(l.Ents, sheetEnt{Kind: "polyline", Pts: [][2]float64{
			{s.Margin, y}, {s.PaperW - s.Margin, y},
		}})
		l.Ents = append(l.Ents, sheetEnt{Kind: "text", Pts: [][2]float64{{s.Margin + 0.8, y + 0.5}},
			Text: fmt.Sprintf("N%.0f", n), H: 2.5})
	}
}

// drawGeometry 画一类几何（导线/断面/腰线/点/钻孔/块段）。
//
// 断面是竖直平面上的多边形：投影到平面上退化成一条线，这是中段平面图的正确画法
// （断面在平面图上就是一条轮廓线）。想画"双线巷道"要按断面的左右帮点生成，
// 那是实体剪影的活，不在本批。
//
// 单点要素（测量点/钻孔）必须**先于** `len(Pts) < 2` 那一步处理：它们的 Pts
// 只有 1 个点，放进多段线分支会被直接跳过——图上一个十字都画不出来，而统计
// 里照样计数（曾经就是这样：entity_stats 有值、图上空白）。
func (s *sheet) drawGeometry(spec layerSpec, typ string, items []geoItem) {
	if len(items) == 0 {
		return
	}
	l := s.addLayer(spec)
	for _, it := range items {
		if len(it.Pts) == 0 {
			continue
		}
		// 测量点 / 钻孔孔口：画成十字。R12 的 POINT 实体在多数 CAD 里看不见
		// （无点样式），十字线是工程图里"点"的通行画法。
		if typ == elPoint || typ == elDrillhole {
			c := s.toPaper(it.Pts[0][0], it.Pts[0][1])
			d := 1.5
			if typ == elDrillhole {
				d = 1.2
			}
			l.Ents = append(l.Ents,
				sheetEnt{Kind: "polyline", Pts: [][2]float64{{c[0] - d, c[1]}, {c[0] + d, c[1]}}},
				sheetEnt{Kind: "polyline", Pts: [][2]float64{{c[0], c[1] - d}, {c[0], c[1] + d}}})
			// 钻孔必须带孔号：图上十几个十字没有名字，现场对不上是哪一孔。
			if typ == elDrillhole && strings.TrimSpace(it.Name) != "" {
				l.Ents = append(l.Ents, sheetEnt{
					Kind: "text", Pts: [][2]float64{{c[0] + 1.8, c[1] + 1.8}},
					Text: it.Name, H: 2.5,
				})
			}
			continue
		}
		if len(it.Pts) < 2 {
			continue
		}
		pts := make([][2]float64, 0, len(it.Pts))
		for _, p := range it.Pts {
			pts = append(pts, s.toPaper(p[0], p[1]))
		}
		closed := typ == elSection || typ == elBlock
		if closed && len(pts) > 2 && pts[0] != pts[len(pts)-1] {
			pts = append(pts, pts[0])
		}
		l.Ents = append(l.Ents, sheetEnt{Kind: "polyline", Pts: pts, Closed: closed})
		// 块段号放在外接矩形中心：块段边界是任意多边形，形心可能落在凹口外面，
		// 外接矩形中心对"图上一眼找到这块"这个用途更稳。
		if typ == elBlock && strings.TrimSpace(it.Name) != "" {
			minX, maxX := pts[0][0], pts[0][0]
			minY, maxY := pts[0][1], pts[0][1]
			for _, p := range pts[1:] {
				minX, maxX = math.Min(minX, p[0]), math.Max(maxX, p[0])
				minY, maxY = math.Min(minY, p[1]), math.Max(maxY, p[1])
			}
			l.Ents = append(l.Ents, sheetEnt{
				Kind: "text", Pts: [][2]float64{{(minX + maxX) / 2, (minY + maxY) / 2}},
				Text: it.Name, H: 2.5,
			})
		}
	}
	s.Stats[typ] += len(items)
}

// drawTexts 手写注记：options 里给世界坐标与内容。
func (s *sheet) drawTexts(spec layerSpec, items []geoItem) {
	if len(items) == 0 {
		return
	}
	l := s.addLayer(spec)
	for _, it := range items {
		if it.Text == "" || len(it.Pts) == 0 {
			continue
		}
		h := 3.5
		if len(it.Pts[0]) > 2 && it.Pts[0][2] > 0 {
			h = it.Pts[0][2]
		}
		p := s.toPaper(it.Pts[0][0], it.Pts[0][1])
		l.Ents = append(l.Ents, sheetEnt{Kind: "text", Pts: [][2]float64{p}, Text: it.Text, H: h})
	}
	s.Stats[elText] += len(items)
}

// drawLegend 图例：左上角自上而下，只列"图上有内容且在图层字典里允许进图例"的层。
//
// 为什么按图层而不是按要素：图例回答的是"这种颜色的线是什么"，一个图层一句话。
// 图上没有的层不进图例——列一堆空图层会让人以为图没画全。
func (s *sheet) drawLegend(spacing float64) {
	l := s.layerByCode(defaultLayers[elLegend].Code)
	if l == nil {
		return
	}
	used := make([]*sheetLayer, 0, len(s.Layers))
	for _, ly := range s.Layers {
		if ly.Spec.Code == defaultLayers[elLegend].Code || ly.Spec.Code == defaultLayers[elGrid].Code ||
			ly.Spec.Code == defaultLayers[elTitle].Code {
			continue
		}
		if ly.Spec.InLegend && len(ly.Ents) > 0 {
			used = append(used, ly)
		}
	}
	if len(used) == 0 {
		return
	}
	x := s.Margin + 4
	y := s.PaperH - s.Margin - 8
	l.Ents = append(l.Ents, sheetEnt{Kind: "text", Pts: [][2]float64{{x, y}}, Text: "图例 LEGEND", H: 3.5})
	y -= 7
	for _, ly := range used {
		l.Ents = append(l.Ents,
			sheetEnt{Kind: "polyline", Pts: [][2]float64{{x, y + 1.2}, {x + 12, y + 1.2}}},
			sheetEnt{Kind: "text", Pts: [][2]float64{{x + 15, y}}, Text: ly.Spec.Name, H: 3})
		y -= 6
		if y < s.Margin+4 {
			s.Warnings = append(s.Warnings, "图例超过图框高度，后面的图层没有列出：请减少要素类型或换更大图幅")
			break
		}
	}
}

// titleFields 装配图签九项的值。
//
// 缺值不在这里报错，只标 Missing：报错要等阶段汇总（一次把缺的都说出来，
// 而不是让用户改一项报一项）。真正阻断在 service.prepare 里做。
func (s *sheet) titleFields(in PrepareRequest, en enrich, frame *Frame) []TitleFieldView {
	level := strings.TrimSpace(en.LevelName)
	if level == "" && in.LevelID != nil {
		level = fmt.Sprintf("ID %d", *in.LevelID)
	}
	if level == "" {
		level = "全矿"
	}
	vals := map[string]string{
		"mineName":    strings.TrimSpace(en.MineName),
		"drawingName": strings.TrimSpace(in.Name),
		"scale":       fmt.Sprintf("1:%d", s.ScaleDenom),
		"level":       level,
		"crs":         strings.TrimSpace(en.CRSName),
		"drawer":      strings.TrimSpace(in.Drawer),
		"checker":     strings.TrimSpace(in.Checker),
		"date":        today(),
		"drawingNo":   strings.TrimSpace(in.Code),
	}
	out := make([]TitleFieldView, 0, len(titleKeys))
	for _, k := range titleKeys {
		v := vals[k.Key]
		out = append(out, TitleFieldView{Key: k.Key, Label: k.Label, Value: v, Missing: v == ""})
	}
	return out
}

// drawTitleBlock 画图签。
//
// 默认版式画九宫格线 + 标签 + 值；自定义锚点只填文字、不画格子——自定义版式的
// 格子线应该来自图框底图（drw_frame.file_id），程序不猜格子怎么摆。
func (s *sheet) drawTitleBlock(anchors map[string][2]float64) {
	l := s.layerByCode(defaultLayers[elTitle].Code)
	if l == nil {
		return
	}
	if len(anchors) == 0 {
		anchors = defaultTitleAnchors(s.PaperW, s.PaperH, s.Margin)
		// 九宫格外框：180×45，位于右下角
		const cellW, cellH = 60.0, 15.0
		x0 := s.PaperW - s.Margin - cellW*3
		y0 := s.Margin
		// 外框
		l.Ents = append(l.Ents, sheetEnt{Kind: "polyline", Pts: [][2]float64{
			{x0, y0}, {x0 + cellW*3, y0}, {x0 + cellW*3, y0 + cellH*3}, {x0, y0 + cellH*3}, {x0, y0},
		}})
		for i := 1; i < 3; i++ {
			l.Ents = append(l.Ents,
				sheetEnt{Kind: "polyline", Pts: [][2]float64{
					{x0 + cellW*float64(i), y0}, {x0 + cellW*float64(i), y0 + cellH*3}}},
				sheetEnt{Kind: "polyline", Pts: [][2]float64{
					{x0, y0 + cellH*float64(i)}, {x0 + cellW*3, y0 + cellH*float64(i)}}})
		}
	}
	for _, f := range s.TitleBlock {
		a, ok := anchors[f.Key]
		if !ok {
			continue
		}
		l.Ents = append(l.Ents,
			sheetEnt{Kind: "text", Pts: [][2]float64{{a[0], a[1] + 4.2}}, Text: f.Label, H: 2.0},
			sheetEnt{Kind: "text", Pts: [][2]float64{{a[0], a[1]}}, Text: f.Value, H: 3.2})
	}
}

// ===== 渲染器 1：DXF =====

// toDXF 把 sheet 写成 DXF 字节（GBK 代码页，图签中文才能显示）。
func toDXF(s *sheet) ([]byte, error) {
	w := dxf.NewWriter()
	w.SetUnit(dxf.Millimeters)
	// 图签九项含矿名/图名/中段/审核人，必须走 GBK 代码页（见 pkg/dxf.SetCodePage）。
	w.SetCodePage(dxf.CodePageGBK)
	for _, l := range s.Layers {
		if len(l.Ents) == 0 {
			continue
		}
		w.AddLayer(dxf.Layer{
			Name:     l.Spec.Code,
			Color:    aciOf(l.Spec.ColorRGB),
			LineType: l.Spec.LineType,
		})
		// 组内顺序即装配顺序，装配本身已按 (类型, id) 稳定排序，
		// 所以两次出图的实体序列逐字节相同（可复现是验收条件）。
		for _, e := range l.Ents {
			switch e.Kind {
			case "text":
				w.Text(l.Spec.Code, dxf.Point{X: e.Pts[0][0], Y: e.Pts[0][1]}, e.H, e.Text, e.Rot)
			default:
				pts := make([]dxf.Point, 0, len(e.Pts))
				for _, p := range e.Pts {
					pts = append(pts, dxf.Point{X: p[0], Y: p[1], Z: 0})
				}
				w.Polyline3D(l.Spec.Code, pts, e.Closed)
			}
		}
	}
	raw, err := w.Bytes()
	if err != nil {
		return nil, errs.New(errs.CodeInternal, "DXF 组装失败："+err.Error()).Wrap(err)
	}
	return raw, nil
}

// ===== 渲染器 2：预览 JSON =====

// toPreview 把 sheet 转成前端能直接画的 JSON（坐标仍是图纸毫米）。
func toPreview(s *sheet) []PreviewLayer {
	out := make([]PreviewLayer, 0, len(s.Layers))
	for _, l := range s.Layers {
		if len(l.Ents) == 0 {
			continue
		}
		pl := PreviewLayer{
			Code: l.Spec.Code, Name: l.Spec.Name, Color: hexOf(l.Spec.ColorRGB),
			LineType: l.Spec.LineType, InLegend: l.Spec.InLegend,
			Entities: make([]PreviewEnt, 0, len(l.Ents)),
		}
		for _, e := range l.Ents {
			pl.Entities = append(pl.Entities, PreviewEnt{
				Kind: e.Kind, Pts: e.Pts, Text: e.Text, H: e.H, Rot: e.Rot, Layer: l.Spec.Code,
			})
		}
		out = append(out, pl)
	}
	return out
}

// sortStats 统计按键名排序写库，避免 map 遍历顺序造成 jsonb 字节不同
// （"两次出图完全一致"包含统计块，顺序变了 diff 就一堆噪声）。
func sortStats(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// aciOf RGB → AutoCAD 索引色（近似）。
//
// 为什么近似就够：ACI 只有 255 色且是固定调色板，把 24 位色映射过去必然有损。
// 出图要的是"不同图层一眼能分开"，不是"颜色分毫不差"——后者想保真就得用
// TrueColor（R12 不支持），换 R14+ 又牺牲兼容性。
func aciOf(rgb int) int {
	r := (rgb >> 16) & 0xFF
	g := (rgb >> 8) & 0xFF
	b := rgb & 0xFF
	switch {
	case r > 200 && g > 200 && b > 200:
		return 7 // 白
	case r < 60 && g < 60 && b < 60:
		return 7 // 近黑（CAD 黑底上 7 号是白，浅底上自动反色）
	case r < 80 && g > 120 && b > 120 && math.Abs(float64(g-b)) <= 60:
		return 4 // 青（钻孔：ACI 4 是青，R12 里最接近 0x008080 的索引色）
	case r > 120 && b > 120 && g < 80 && math.Abs(float64(r-b)) <= 60:
		return 6 // 洋红（矿段边界：ACI 6）
	case r > g && r > b:
		return 1 // 红
	case g > r && g > b:
		return 3 // 绿
	case b > r && b > g:
		return 5 // 蓝
	}
	return 8 // 灰
}

// hexOf RGB → #RRGGBB（预览用）。
func hexOf(rgb int) string {
	return fmt.Sprintf("#%02x%02x%02x", (rgb>>16)&0xFF, (rgb>>8)&0xFF, rgb&0xFF)
}

// today 图签日期。
func today() string {
	return nowFn().Format("2006-01-02")
}

// ===== 从库里读要素（跨模块只读，走原生 SQL）=====

// isGeometryType 这一要素类型是否要真的从库里捞几何（注记由调用方给坐标，
// 坐标网/图例/图签是装饰，都不走 SQL）。
//
// 抽成函数而不是在循环里连写五个 != ：加一类新要素时，漏掉一处就是
// "勾了但图上是空的"，而这种空图能正常导出、能通过所有格式校验。
func isGeometryType(t string) bool {
	switch t {
	case elTraverse, elSection, elGrade, elPoint, elDrillhole, elBlock, elText:
		return true
	}
	return false
}

// loadGeometry 按要素类型读几何。
//
// 全部原生 SQL：出图是跨模块只读（sur_* / geo_* 都不该被 output import），
// 与 M5 的"跨模块只读用原生 SQL"约定一致。
//
// 过滤口径：项目 + 中段。中段不传时按项目全取——"全矿平面图"是真实需求，
// 而漏了中段过滤会把三个中段的线叠在一张图上，看起来像数据错乱。
func (s *Service) loadGeometry(ctx context.Context, mineID int64, in PrepareRequest) (map[string][]geoItem, error) {
	out := map[string][]geoItem{}
	db := s.repo.DB()
	proj := in.ProjectID
	lvl := in.LevelID

	for _, e := range in.Elements {
		t := e.Type
		if !isGeometryType(t) {
			continue
		}
		switch t {
		case elTraverse:
			rows := []struct {
				ID   int64
				Name string
				WKT  string
			}{}
			q := `SELECT id, code AS name, ST_AsText(geom) AS wkt FROM sur_traverse
				WHERE mine_id = ? AND deleted_at IS NULL AND geom IS NOT NULL`
			args := []any{mineID}
			if proj != nil {
				q += ` AND project_id = ?`
				args = append(args, *proj)
			}
			if lvl != nil {
				q += ` AND level_id = ?`
				args = append(args, *lvl)
			}
			q += ` ORDER BY id`
			if err := db.WithContext(ctx).Raw(q, args...).Scan(&rows).Error; err != nil {
				return nil, err
			}
			for _, r := range rows {
				pts, err := geom.ParseLineStringZWKT(r.WKT)
				if err != nil {
					continue // 单条坏几何跳过，不拖垮整张图
				}
				out[t] = append(out[t], geoItem{ID: r.ID, Name: r.Name, Pts: pts})
			}

		case elSection:
			rows := []struct {
				ID   int64
				Name string
				WKT  string
			}{}
			// 断面表没有 project/level，靠导线带出来；
			// 导线被删时 LEFT JOIN 仍然保留断面（traverse_id 是 SET NULL）。
			q := `SELECT s.id, s.section_no AS name, ST_AsText(s.geom) AS wkt
				FROM sur_tunnel_section s
				LEFT JOIN sur_traverse t ON t.id = s.traverse_id
				WHERE s.mine_id = ? AND s.deleted_at IS NULL`
			args := []any{mineID}
			if proj != nil {
				q += ` AND t.project_id = ?`
				args = append(args, *proj)
			}
			if lvl != nil {
				q += ` AND t.level_id = ?`
				args = append(args, *lvl)
			}
			q += ` ORDER BY s.id`
			if err := db.WithContext(ctx).Raw(q, args...).Scan(&rows).Error; err != nil {
				return nil, err
			}
			for _, r := range rows {
				pts, err := geom.ParsePolygonZWKT(r.WKT)
				if err != nil || len(pts) < 3 {
					continue
				}
				out[t] = append(out[t], geoItem{ID: r.ID, Name: r.Name, Pts: pts})
			}

		case elGrade:
			rows := []struct {
				ID   int64
				Name string
				WKT  string
			}{}
			q := `SELECT g.id, g.code AS name, ST_AsText(g.geom) AS wkt
				FROM sur_grade_line g
				JOIN sur_tunnel tu ON tu.id = g.tunnel_id
				WHERE g.mine_id = ? AND g.deleted_at IS NULL AND tu.deleted_at IS NULL`
			args := []any{mineID}
			if proj != nil {
				q += ` AND tu.project_id = ?`
				args = append(args, *proj)
			}
			if lvl != nil {
				q += ` AND tu.level_id = ?`
				args = append(args, *lvl)
			}
			q += ` ORDER BY g.id`
			if err := db.WithContext(ctx).Raw(q, args...).Scan(&rows).Error; err != nil {
				return nil, err
			}
			for _, r := range rows {
				pts, err := geom.ParseLineStringZWKT(r.WKT)
				if err != nil {
					continue
				}
				out[t] = append(out[t], geoItem{ID: r.ID, Name: r.Name, Pts: pts})
			}

		case elPoint:
			// sample_point 取测站（sur_station）：中段平面图上"点"这一类就是测量点/测站。
			// 地质样品点（geo_sample）在库里没有独立坐标（位置由孔迹 + 深度推导），
			// 拿它画点要先做孔迹插值，留给地质图批次；界面上这一项标的是"测量点/测站"。
			rows := []struct {
				ID   int64
				Name string
				WKT  string
			}{}
			q := `SELECT s.id, s.station_no AS name, ST_AsText(s.geom) AS wkt
				FROM sur_station s
				JOIN sur_traverse t ON t.id = s.traverse_id
				WHERE s.mine_id = ? AND t.deleted_at IS NULL`
			args := []any{mineID}
			if proj != nil {
				q += ` AND t.project_id = ?`
				args = append(args, *proj)
			}
			if lvl != nil {
				q += ` AND t.level_id = ?`
				args = append(args, *lvl)
			}
			q += ` ORDER BY s.id`
			if err := db.WithContext(ctx).Raw(q, args...).Scan(&rows).Error; err != nil {
				return nil, err
			}
			for _, r := range rows {
				p, err := geom.ParsePointZWKT(r.WKT)
				if err != nil {
					continue
				}
				out[t] = append(out[t], geoItem{ID: r.ID, Name: r.Name, Pts: [][3]float64{p}})
			}

		case elDrillhole:
			// 钻孔孔口（Q4 决议：中段平面图必画钻孔）。只取孔口点：平面图上
			// 孔迹投影成一条从孔口出发的斜线，画出来会和导线糊在一起，
			// 而现场真正要的是"孔在哪、叫什么"——孔号跟着十字走。
			rows := []struct {
				ID   int64
				Name string
				E    float64
				N    float64
			}{}
			// geo_hole 没有 project_id，项目过滤只能走数据集；
			// 数据集被删（SET NULL 不存在的场景）时仍保留钻孔——图不能因为
			// 一个数据集归档就少画一排孔。
			q := `SELECT h.id, h.hole_no AS name,
					ST_X(h.collar) AS e, ST_Y(h.collar) AS n
				FROM geo_hole h
				LEFT JOIN geo_dataset d ON d.id = h.dataset_id
				WHERE h.mine_id = ? AND h.deleted_at IS NULL`
			args := []any{mineID}
			if proj != nil {
				q += ` AND d.project_id = ?`
				args = append(args, *proj)
			}
			if lvl != nil {
				q += ` AND h.level_id = ?`
				args = append(args, *lvl)
			}
			q += ` ORDER BY h.id`
			if err := db.WithContext(ctx).Raw(q, args...).Scan(&rows).Error; err != nil {
				return nil, err
			}
			for _, r := range rows {
				out[t] = append(out[t], geoItem{
					ID: r.ID, Name: r.Name, Pts: [][3]float64{{r.E, r.N, 0}},
				})
			}

		case elBlock:
			// 矿段/块段边界（Q4 决议：必画）。取 res_block.boundary 的水平投影——
			// res_segment 只有"钻孔上的深度区间"，没有自己的平面几何，画不出线。
			//
			// ST_Force3D 是必需的：boundary 是二维 geometry(Polygon,0)，
			// 直接 ST_AsText 得到 "POLYGON((x y,...))"，而断面解析器要求三维环，
			// 会以"坐标点缺少 Z 值"整批跳过——图上一根线都没有，日志也看不出错。
			rows := []struct {
				ID   int64
				Name string
				WKT  string
			}{}
			q := `SELECT b.id, b.block_no AS name, ST_AsText(ST_Force3D(b.boundary)) AS wkt
				FROM res_block b
				WHERE b.mine_id = ? AND b.deleted_at IS NULL AND b.boundary IS NOT NULL`
			args := []any{mineID}
			if proj != nil {
				q += ` AND b.project_id = ?`
				args = append(args, *proj)
			}
			if lvl != nil {
				q += ` AND b.level_id = ?`
				args = append(args, *lvl)
			}
			q += ` ORDER BY b.id`
			if err := db.WithContext(ctx).Raw(q, args...).Scan(&rows).Error; err != nil {
				return nil, err
			}
			for _, r := range rows {
				pts, err := geom.ParsePolygonZWKT(r.WKT)
				if err != nil || len(pts) < 3 {
					continue
				}
				out[t] = append(out[t], geoItem{ID: r.ID, Name: r.Name, Pts: pts})
			}

		case elText:
			// 手写注记：世界坐标 + 内容 + 字高。没有 ID，用序号占位保证顺序稳定。
			for i, it := range in.Elements {
				if it.Type != elText {
					continue
				}
				x, okx := numOpt(it.Options, "x")
				y, oky := numOpt(it.Options, "y")
				txt := strOpt(it.Options, "text")
				if !okx || !oky || strings.TrimSpace(txt) == "" {
					continue
				}
				h, _ := numOpt(it.Options, "height")
				out[t] = append(out[t], geoItem{
					ID: int64(i), Text: txt, Pts: [][3]float64{{x, y, h}},
				})
			}
		}
	}
	return out, nil
}
