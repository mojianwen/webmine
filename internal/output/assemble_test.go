package output

import (
	"bytes"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// 单测只打纯函数（buildSheet / toDXF / toPreview / paperDims）。
// 数据库相关的（体检闸门、图号、状态机）放集成测试——它们的前提是真库。

func mkFrame(paper string, scale int) *Frame {
	return &Frame{
		ID: 1, Code: "A1-2000", Name: "A1 标准图框", PaperSize: paper, ScaleDenom: scale,
		FrameConfig: []byte(`{"margin":25,"coordNetSpacing":100}`),
	}
}

// line 沿 +E 的一条导线（世界坐标）。
func line(id int64, x0, y0, x1, y1 float64) geoItem {
	return geoItem{ID: id, Name: "T", Pts: [][3]float64{{x0, y0, 100}, {x1, y1, 100}}}
}

func fullElements() []ElementInput {
	return []ElementInput{
		{Type: elGrid, Options: map[string]any{"spacing": float64(100)}},
		{Type: elTraverse},
		{Type: elLegend},
		{Type: elTitle},
	}
}

func baseInput() assembleInput {
	return assembleInput{
		In: PrepareRequest{
			FrameID: 1, ScaleDenom: 2000, Name: "红旗铁矿 -50 中段平面图",
			Drawer: "张三", Checker: "李四", Code: "00-001",
			Elements: fullElements(),
		},
		Frame: mkFrame("A1", 2000),
		Enrich: enrich{
			MineName: "红旗铁矿", LevelName: "-50 中段", LevelCode: "00", CRSName: "CGCS2000 3度带",
		},
		Geo: map[string][]geoItem{
			elTraverse: {line(1, 500000, 3200000, 500050, 3200000)},
		},
	}
}

// TestBuildSheetWorldWindow 图幅+比例换算出世界窗口：A1 @1:2000 → 1582×1088 m。
//
// 这个数是一切的前提：装不装得下（80004）、网格线落哪儿、坐标注记写什么，
// 全部由它派生。算错一位的后果是要素跑到图框外面，而图看起来"有内容"。
func TestBuildSheetWorldWindow(t *testing.T) {
	sh, err := buildSheet(baseInput())
	if err != nil {
		t.Fatalf("buildSheet: %v", err)
	}
	// A1 = 841×594 mm，边框 25 → 可画 791×544 mm；1:2000 时 1 mm = 2 m
	if got, want := sh.Win.Width(), 1582.0; math.Abs(got-want) > 1e-6 {
		t.Errorf("窗口宽 %.3f，期望 %.1f m", got, want)
	}
	if got, want := sh.Win.Height(), 1088.0; math.Abs(got-want) > 1e-6 {
		t.Errorf("窗口高 %.3f，期望 %.1f m", got, want)
	}
	// 窗口对齐到坐标网（100 m）：否则网格注记是 500137.5 这种零头。
	if math.Mod(sh.Win.MinE, 100) != 0 || math.Mod(sh.Win.MinN, 100) != 0 {
		t.Errorf("窗口原点未对齐坐标网：%+v", sh.Win)
	}
	// 内容要在窗口里
	if sh.Win.MinE > 500000 || sh.Win.MaxE < 500050 {
		t.Errorf("内容不在窗口内：win=%+v", sh.Win)
	}
}

// TestBuildSheetTooBig 图幅装不下 → 80004，并给出建议比例。
func TestBuildSheetTooBig(t *testing.T) {
	in := baseInput()
	in.Geo[elTraverse] = []geoItem{line(1, 500000, 3200000, 503000, 3203000)} // 3000×3000 m
	_, err := buildSheet(in)
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeFrameUnsupported {
		t.Fatalf("期望 80004，实得 %v", err)
	}
	// 3000×3000 m 在 A1 上：宽 3000/791=3.8、高 3000/544=5.5 m/mm，
	// 取两者较大者 → 需要 1:5515，标准档只能给 1:10000。
	// （只按宽度算会得 1:5000，而 1:5000 时高度只装得下 2720 m，仍然装不下。）
	if !strings.Contains(e.Msg, "1:10000") {
		t.Errorf("建议比例不对：%s", e.Msg)
	}
	if !strings.Contains(e.Msg, "装不下") {
		t.Errorf("提示没讲清是装不下：%s", e.Msg)
	}
}

// TestBuildSheetTitleBlock 图签九项：值缺了要标 Missing（由 service 报 80001 阻断）。
func TestBuildSheetTitleBlock(t *testing.T) {
	in := baseInput()
	in.In.Checker = "" // 审核人没填
	sh, err := buildSheet(in)
	if err != nil {
		t.Fatalf("buildSheet: %v", err)
	}
	if len(sh.TitleBlock) != 9 {
		t.Fatalf("图签应恒为 9 项，实得 %d", len(sh.TitleBlock))
	}
	miss := missingTitleValues(sh.TitleBlock)
	if len(miss) != 1 || miss[0] != "审核" {
		t.Errorf("缺项应只有「审核」，实得 %v", miss)
	}
	for _, f := range sh.TitleBlock {
		if f.Key == "scale" && f.Value != "1:2000" {
			t.Errorf("比例应写成 1:2000，实得 %q", f.Value)
		}
		if f.Key == "mineName" && f.Value != "红旗铁矿" {
			t.Errorf("矿名取自库，实得 %q", f.Value)
		}
	}
}

// TestBuildSheetHalfAnchors 图框只给了半套图签锚点 → 80001。
// 半套锚点画出来的图签是错位的，而错位只能打印出来才发现。
func TestBuildSheetHalfAnchors(t *testing.T) {
	in := baseInput()
	in.Frame.TitleBlock = []byte(`{"mineName":[10,10],"drawingName":[70,10]}`)
	_, err := buildSheet(in)
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != errs.CodeTplMissingCol {
		t.Fatalf("期望 80001，实得 %v", err)
	}
	if !strings.Contains(e.Msg, "scale") {
		t.Errorf("提示应点名缺了哪些项：%s", e.Msg)
	}
}

// TestBuildSheetEmptyElements 空清单：要报错，不能生成一张只有图框的空图。
func TestBuildSheetEmptyElements(t *testing.T) {
	in := baseInput()
	in.In.Elements = nil
	if _, err := buildSheet(in); err == nil {
		t.Fatal("空要素清单应当被拒")
	}
}

// TestBuildSheetGridAligned 坐标网线必须落在整 spacing 的坐标上。
func TestBuildSheetGridAligned(t *testing.T) {
	sh, err := buildSheet(baseInput())
	if err != nil {
		t.Fatalf("buildSheet: %v", err)
	}
	var g *sheetLayer
	for _, l := range sh.Layers {
		if l.Spec.Code == defaultLayers[elGrid].Code {
			g = l
		}
	}
	if g == nil || len(g.Ents) == 0 {
		t.Fatal("没有画出坐标网")
	}
	texts := 0
	for _, e := range g.Ents {
		if e.Kind != "text" {
			continue
		}
		texts++
		// 注记形如 "E500000" / "N3200000"，尾数必须是 0（整 spacing）
		if !strings.HasSuffix(e.Text, "00") {
			t.Errorf("坐标注记不是整百：%q", e.Text)
		}
	}
	if texts == 0 {
		t.Error("坐标网没有注记：现场无法判读坐标")
	}
}

// TestBuildSheetLegendOnlyUsed 图例只列"图上有内容"的层。
func TestBuildSheetLegendOnlyUsed(t *testing.T) {
	sh, err := buildSheet(baseInput())
	if err != nil {
		t.Fatalf("buildSheet: %v", err)
	}
	var lg *sheetLayer
	for _, l := range sh.Layers {
		if l.Spec.Code == defaultLayers[elLegend].Code {
			lg = l
		}
	}
	if lg == nil {
		t.Fatal("没有图例图层")
	}
	var names []string
	for _, e := range lg.Ents {
		if e.Kind == "text" {
			names = append(names, e.Text)
		}
	}
	joined := strings.Join(names, "|")
	if !strings.Contains(joined, "导线") {
		t.Errorf("图例缺少「导线」：%s", joined)
	}
	// 没有断面要素，图例里不该出现"巷道断面"
	if strings.Contains(joined, "巷道断面") {
		t.Errorf("图例列了图上没有的图层：%s", joined)
	}
	if strings.Contains(joined, "坐标网") {
		t.Errorf("坐标网不该进图例：%s", joined)
	}
}

// TestToDXFDeterministic 两次出图必须字节级一致（可复现是验收条件）。
func TestToDXFDeterministic(t *testing.T) {
	sh1, err := buildSheet(baseInput())
	if err != nil {
		t.Fatalf("buildSheet: %v", err)
	}
	a, err := toDXF(sh1)
	if err != nil {
		t.Fatalf("toDXF: %v", err)
	}
	sh2, err := buildSheet(baseInput())
	if err != nil {
		t.Fatalf("buildSheet(two): %v", err)
	}
	b, err := toDXF(sh2)
	if err != nil {
		t.Fatalf("toDXF(two): %v", err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("同一份输入两次出图的 DXF 不一致——要素排序不稳定")
	}
}

// TestToDXFTitleBlockGBK 图签中文必须按 GBK 落进 DXF。
func TestToDXFTitleBlockGBK(t *testing.T) {
	sh, err := buildSheet(baseInput())
	if err != nil {
		t.Fatalf("buildSheet: %v", err)
	}
	raw, err := toDXF(sh)
	if err != nil {
		t.Fatalf("toDXF: %v", err)
	}
	s := string(raw)
	if !strings.Contains(s, "ANSI_936") {
		t.Error("缺少 $DWGCODEPAGE=ANSI_936：中文图签在 CAD 里会乱码")
	}
	// "红旗铁矿" 的 GBK 字节：BA EC C6 EC CC FA BF F3
	if !strings.Contains(s, string([]byte{0xBA, 0xEC, 0xC6, 0xEC})) {
		t.Error("图签里的矿名没有按 GBK 写入")
	}
	if strings.Contains(s, "??") {
		t.Error("出现了 '?' 降级：GBK 模式下不应再走 asciiOnly")
	}
}

// TestToPreviewInPaper 预览坐标必须落在纸内（含边框）。
func TestToPreviewInPaper(t *testing.T) {
	sh, err := buildSheet(baseInput())
	if err != nil {
		t.Fatalf("buildSheet: %v", err)
	}
	layers := toPreview(sh)
	if len(layers) == 0 {
		t.Fatal("预览没有图层")
	}
	for _, l := range layers {
		for _, e := range l.Entities {
			for _, p := range e.Pts {
				if p[0] < sh.Margin-1e-6 || p[0] > sh.PaperW-sh.Margin+1e-6 ||
					p[1] < sh.Margin-1e-6 || p[1] > sh.PaperH-sh.Margin+1e-6 {
					t.Fatalf("图元跑出图框：layer=%s pt=(%.2f,%.2f) paper=%.0f×%.0f",
						l.Code, p[0], p[1], sh.PaperW, sh.PaperH)
				}
			}
		}
	}
}

// TestStatsMatchPreview 统计数与预览图元数一致（设计硬要求）。
func TestStatsMatchPreview(t *testing.T) {
	in := baseInput()
	in.Geo[elTraverse] = []geoItem{
		line(1, 500000, 3200000, 500050, 3200000),
		line(2, 500000, 3200050, 500050, 3200050),
	}
	sh, err := buildSheet(in)
	if err != nil {
		t.Fatalf("buildSheet: %v", err)
	}
	if sh.Stats[elTraverse] != 2 {
		t.Errorf("导线统计应为 2，实得 %d", sh.Stats[elTraverse])
	}
	stats := statsWithTotal(sh.Stats)
	if stats["total"] != 2 {
		t.Errorf("total 应只含主图要素（2），实得 %d", stats["total"])
	}
	// 预览里的导线折线数必须等于统计数
	n := 0
	for _, l := range toPreview(sh) {
		if l.Code == defaultLayers[elTraverse].Code {
			n = len(l.Entities)
		}
	}
	if n != 2 {
		t.Errorf("预览里导线图元 %d 个，统计 2 个——两份数据已经漂移", n)
	}
}

// TestPaperDims 图幅换算与 custom 竖放纠正。
func TestPaperDims(t *testing.T) {
	cases := []struct {
		size    string
		cfg     map[string]any
		w, h    float64
		wantErr bool
	}{
		{"A0", nil, 1189, 841, false},
		{"A4", nil, 297, 210, false},
		{"custom", map[string]any{"paperW": 600.0, "paperH": 900.0}, 900, 600, false}, // 竖放→横放
		{"custom", map[string]any{"paperW": 50.0, "paperH": 60.0}, 0, 0, true},        // 太小
		{"B5", nil, 0, 0, true}, // 不认识
	}
	for _, c := range cases {
		w, h, err := paperDims(c.size, c.cfg)
		if c.wantErr {
			if err == nil {
				t.Errorf("%s %v 应当报错", c.size, c.cfg)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s %v 报错：%v", c.size, c.cfg, err)
			continue
		}
		if math.Abs(w-c.w) > 1e-6 || math.Abs(h-c.h) > 1e-6 {
			t.Errorf("%s %v = %.0f×%.0f，期望 %.0f×%.0f", c.size, c.cfg, w, h, c.w, c.h)
		}
	}
}

// TestSafeFileName 图名里的斜杠不能跑出目录。
func TestSafeFileName(t *testing.T) {
	if got := safeFileName("A1/2000 图"); strings.ContainsAny(got, `/\:`) {
		t.Errorf("路径分隔符没清理：%q", got)
	}
	if got := safeFileName(""); got != "drawing" {
		t.Errorf("空名应回落 drawing，实得 %q", got)
	}
}

// TestBuildSheetDrillholeAndBlock 钻孔与矿段（Q4 决议：中段平面图必画）真的落图。
//
// 这两类要素的失败方式很隐蔽：统计里有数（Stats 按 len(items) 计），图上一个
// 图元都没有——导出的 DXF 格式完全合法，用户要到 CAD 里打开才发现是空白。
// 所以断言必须落在图层的图元上，不能只看统计。
func TestBuildSheetDrillholeAndBlock(t *testing.T) {
	in := baseInput()
	in.In.Elements = append(in.In.Elements, ElementInput{Type: elDrillhole}, ElementInput{Type: elBlock})
	in.Geo[elDrillhole] = []geoItem{
		{ID: 1, Name: "ZK001", Pts: [][3]float64{{500010, 3200000, 0}}},
		{ID: 2, Name: "ZK002", Pts: [][3]float64{{500020, 3200010, 0}}},
	}
	// 矿段边界：10 m × 10 m 的方框（顺时针/逆时针都该能画，这里用逆时针）
	in.Geo[elBlock] = []geoItem{{ID: 3, Name: "B-01", Pts: [][3]float64{
		{500000, 3200000, 0}, {500010, 3200000, 0}, {500010, 3200010, 0}, {500000, 3200010, 0},
	}}}

	sh, err := buildSheet(in)
	if err != nil {
		t.Fatalf("buildSheet: %v", err)
	}

	drill := sh.layerByCode(defaultLayers[elDrillhole].Code)
	if drill == nil {
		t.Fatal("钻孔图层没建：勾了钻孔却图上全空，DXF 依然合法，打开才发现是白图")
	}
	// 每个钻孔 2 条十字线 + 1 条孔号
	if got, want := len(drill.Ents), 6; got != want {
		t.Errorf("2 个钻孔应有 %d 个图元（十字×2 + 孔号×1 各一个），实得 %d", want, got)
	}
	var holeNames []string
	for _, e := range drill.Ents {
		if e.Kind == "text" {
			holeNames = append(holeNames, e.Text)
		}
	}
	if strings.Join(holeNames, ",") != "ZK001,ZK002" {
		t.Errorf("孔号必须跟着孔口走，实得 %v", holeNames)
	}

	blk := sh.layerByCode(defaultLayers[elBlock].Code)
	if blk == nil {
		t.Fatal("矿段图层没建")
	}
	// 1 条闭合边界 + 1 个块段号
	if got, want := len(blk.Ents), 2; got != want {
		t.Fatalf("1 个矿段应有 %d 个图元，实得 %d", want, got)
	}
	ring := blk.Ents[0]
	raw, exportErr := toDXF(sh)
	if exportErr != nil {
		t.Fatal(exportErr)
	}
	if !strings.Contains(string(raw), "$INSUNITS\n70\n4\n") {
		t.Error("图纸未声明毫米")
	}
	if !strings.Contains(string(raw), "POLYLINE\n8\nRES-BLOCK\n66\n1\n70\n9\n") {
		t.Error("块段未设置闭合位")
	}
	if len(ring.Pts) != 5 {
		t.Fatalf("块段边界应闭合（4 点 + 首点重复 = 5），实得 %d 点", len(ring.Pts))
	}
	if ring.Pts[0] != ring.Pts[4] {
		t.Error("块段边界首尾必须重合：不闭合的多段线在 CAD 里是开口折线")
	}
	if blk.Ents[1].Kind != "text" || blk.Ents[1].Text != "B-01" {
		t.Errorf("块段号应画在多边形中心，实得 %+v", blk.Ents[1])
	}

	// 统计只算主图要素，装饰类不进 total 的来源
	if sh.Stats[elDrillhole] != 2 || sh.Stats[elBlock] != 1 {
		t.Errorf("统计应 drillhole=2 ore_block=1，实得 %v", sh.Stats)
	}
}

// TestBuildSheetSamplePointDrawsCross 测量点是**单点**要素，必须绕过"至少两点"的
// 多段线分支——早期实现把它放在分支之后，统计有值、图上永远空白。
func TestBuildSheetSamplePointDrawsCross(t *testing.T) {
	in := baseInput()
	in.In.Elements = append(in.In.Elements, ElementInput{Type: elPoint})
	in.Geo[elPoint] = []geoItem{{ID: 9, Name: "S1", Pts: [][3]float64{{500010, 3200000, 100}}}}

	sh, err := buildSheet(in)
	if err != nil {
		t.Fatalf("buildSheet: %v", err)
	}
	l := sh.layerByCode(defaultLayers[elPoint].Code)
	if l == nil || len(l.Ents) != 2 {
		t.Fatalf("测量点应画成 2 条十字线，实得 %+v", l)
	}
	if sh.Stats[elPoint] != 1 {
		t.Errorf("统计应为 1，实得 %d", sh.Stats[elPoint])
	}
}
