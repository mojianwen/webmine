package dxf

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// 测试里的 DXF 校验走"按 group code 解析"而不是字符串 Contains：
// Contains 只能证明某个片段存在，证明不了结构合法（比如 POLYLINE 少了 SEQEND 也照样能命中）。

type gcPair struct {
	Code  int
	Value string
}

// parse 把 DXF 拆成 (code, value) 序列。行数必须是偶数，且奇数行必须是整数。
func parse(t *testing.T, b []byte) []gcPair {
	t.Helper()
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines)%2 != 0 {
		t.Fatalf("DXF 行数应为偶数（code/value 成对），实际 %d", len(lines))
	}
	out := make([]gcPair, 0, len(lines)/2)
	for i := 0; i < len(lines); i += 2 {
		code, err := strconv.Atoi(strings.TrimSpace(lines[i]))
		if err != nil {
			t.Fatalf("第 %d 行不是 group code: %q", i+1, lines[i])
		}
		out = append(out, gcPair{Code: code, Value: strings.TrimSpace(lines[i+1])})
	}
	return out
}

// countEntity 数某类实体的个数（按 "0/<NAME>" 的出现次数）。
func countEntity(pairs []gcPair, name string) int {
	n := 0
	for i := 0; i+1 < len(pairs); i++ {
		if pairs[i].Code == 0 && pairs[i].Value == name {
			n++
		}
	}
	return n
}

func TestWriterEmptyRejected(t *testing.T) {
	w := NewWriter()
	if _, err := w.Bytes(); err == nil {
		t.Fatal("没有实体时导出应报错（不能生成让人误以为成功的空文件）")
	}
}

func TestWriterStructure(t *testing.T) {
	w := NewWriter()
	w.AddLayer(Layer{Name: "DGX-CONTOUR", Color: 8})
	w.Polyline3D("DGX-CONTOUR", []Point{{0, 0, 100}, {10, 0, 100}, {10, 10, 100}}, false)

	b, err := w.Bytes()
	if err != nil {
		t.Fatalf("导出失败: %v", err)
	}
	pairs := parse(t, b)

	// 版本必须是 R12
	if !strings.Contains(string(b), "AC1009") {
		t.Error("缺少 $ACADVER=AC1009（R12）")
	}
	// 必须有 HEADER / TABLES / ENTITIES 段
	for _, sec := range []string{"HEADER", "TABLES", "ENTITIES"} {
		found := false
		for i := 0; i+1 < len(pairs); i++ {
			if pairs[i].Code == 2 && pairs[i].Value == sec {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("缺少 %s 段", sec)
		}
	}
	// 必须以 EOF 收尾
	last := pairs[len(pairs)-1]
	if last.Code != 0 || last.Value != "EOF" {
		t.Errorf("文件应以 0/EOF 结尾，实际 %d/%q", last.Code, last.Value)
	}
	// 四段（HEADER/TABLES/BLOCKS/ENTITIES）各一个 ENDSEC
	if n := countEntity(pairs, "ENDSEC"); n != 4 {
		t.Errorf("ENDSEC 数量 期望 4（HEADER/TABLES/BLOCKS/ENTITIES），实际 %d", n)
	}
}

func TestWriterExtents(t *testing.T) {
	w := NewWriter()
	w.Polyline3D("L", []Point{{500000, 3200000, 1000}, {500100, 3200100, 1100}}, false)
	b, err := w.Bytes()
	if err != nil {
		t.Fatalf("导出失败: %v", err)
	}
	pairs := parse(t, b)

	findVar := func(name string) []float64 {
		for i := 0; i+1 < len(pairs); i++ {
			if pairs[i].Code == 9 && pairs[i].Value == name {
				// 后面最多跟 3 个 10x/20x/30x
				var vals []float64
				for j := i + 1; j < len(pairs) && j < i+7; j++ {
					switch pairs[j].Code {
					case 10, 20, 30:
						v, _ := strconv.ParseFloat(pairs[j].Value, 64)
						vals = append(vals, v)
					default:
						return vals
					}
				}
				return vals
			}
		}
		return nil
	}

	min := findVar("$EXTMIN")
	max := findVar("$EXTMAX")
	if len(min) != 3 || len(max) != 3 {
		t.Fatalf("$EXTMIN/$EXTMAX 应各 3 个分量，实际 %v / %v", min, max)
	}
	wantMin := []float64{500000, 3200000, 1000}
	wantMax := []float64{500100, 3200100, 1100}
	for i := range wantMin {
		if min[i] != wantMin[i] {
			t.Errorf("$EXTMIN[%d] 期望 %v，实际 %v", i, wantMin[i], min[i])
		}
		if max[i] != wantMax[i] {
			t.Errorf("$EXTMAX[%d] 期望 %v，实际 %v", i, wantMax[i], max[i])
		}
	}
}

// 科学计数法是 DXF 的头号杀手，必须全文件禁止。
func TestWriterNoScientificNotation(t *testing.T) {
	w := NewWriter()
	w.Polyline3D("L", []Point{{1e6 + 0.123456, 3e6, 1e-4}, {500000.0000001, 3200000, 1000}}, false)
	b, err := w.Bytes()
	if err != nil {
		t.Fatalf("导出失败: %v", err)
	}
	re := regexp.MustCompile(`\d[eE][+-]?\d`)
	if m := re.FindString(string(b)); m != "" {
		t.Fatalf("DXF 里出现科学计数法 %q（CAD 会读成 0 或直接报错）", m)
	}
}

func TestWriterPolylineFlags(t *testing.T) {
	w := NewWriter()
	pts := []Point{{0, 0, 0}, {1, 0, 0}, {1, 1, 0}}
	w.Polyline3D("L", pts, true)
	b, _ := w.Bytes()
	pairs := parse(t, b)

	var polyFlags, vertexCount int
	vertexFlagsOK := true
	for i := 0; i < len(pairs); i++ {
		if pairs[i].Code == 0 && pairs[i].Value == "POLYLINE" {
			// 找紧随其后的 70
			for j := i; j < len(pairs) && j < i+12; j++ {
				if pairs[j].Code == 70 {
					polyFlags, _ = strconv.Atoi(pairs[j].Value)
					break
				}
			}
		}
		if pairs[i].Code == 0 && pairs[i].Value == "VERTEX" {
			vertexCount++
			ok := false
			for j := i; j < len(pairs) && j < i+12; j++ {
				if pairs[j].Code == 70 {
					v, _ := strconv.Atoi(pairs[j].Value)
					ok = v&32 != 0
					break
				}
			}
			if !ok {
				vertexFlagsOK = false
			}
		}
	}
	// 70 = 8(3D) | 1(closed) = 9
	if polyFlags != 9 {
		t.Errorf("闭合 3D POLYLINE 的 70 应为 9，实际 %d", polyFlags)
	}
	if vertexCount != len(pts) {
		t.Errorf("VERTEX 数 期望 %d，实际 %d", len(pts), vertexCount)
	}
	if !vertexFlagsOK {
		t.Error("每个 VERTEX 的 70 都应含 32（3D 顶点），否则 z 会被 CAD 丢掉")
	}
	// 必须有 SEQEND 收尾
	if countEntity(pairs, "SEQEND") != 1 {
		t.Errorf("POLYLINE 后应跟 1 个 SEQEND，实际 %d", countEntity(pairs, "SEQEND"))
	}
}

func TestWriterLayerAutoDeclare(t *testing.T) {
	w := NewWriter()
	w.Line("UNSEEN-LAYER", Point{}, Point{1, 1, 1})
	b, _ := w.Bytes()
	if !strings.Contains(string(b), "UNSEEN-LAYER") {
		t.Fatal("实体引用的图层应被自动补声明，否则 CAD 会把它塞进 0 层")
	}
	// LAYER 表里必须有这一层：表头是 0/TABLE + 2/LAYER + 70/n，
	// 每个图层是一条 0/LAYER + 2/<层名>，所以数 0/LAYER 的个数才对。
	// （0 层必定存在，加上自动补的这一层 = 2）
	pairs := parse(t, b)
	layerEntries := countEntity(pairs, "LAYER")
	if layerEntries < 2 {
		t.Errorf("LAYER 表项过少（%d），图层未声明", layerEntries)
	}
	foundName := false
	for i := 0; i+1 < len(pairs); i++ {
		if pairs[i].Code == 0 && pairs[i].Value == "LAYER" && pairs[i+1].Code == 2 && pairs[i+1].Value == "UNSEEN-LAYER" {
			foundName = true
		}
	}
	if !foundName {
		t.Error("LAYER 表里找不到 UNSEEN-LAYER")
	}
}

func TestWriterNonASCIIDegraded(t *testing.T) {
	w := NewWriter()
	w.Text("L", Point{}, 2.5, "累计距离 120m", 0)
	b, _ := w.Bytes()
	if strings.Contains(string(b), "累计") {
		t.Fatal("非 ASCII 必须降级，否则 R12 在 CAD 里乱码")
	}
	if !strings.Contains(string(b), "????120m") && !strings.Contains(string(b), "?? 120m") {
		// 具体替换结果不强求，但必须留下可见的 '?' 痕迹
		if !strings.Contains(string(b), "?") {
			t.Error("非 ASCII 应被替换成 '?'")
		}
	}
}

func TestWriterShortPolylineSkipped(t *testing.T) {
	w := NewWriter()
	w.Polyline3D("L", []Point{{0, 0, 0}}, false) // 1 个点
	if w.EntityCount() != 0 {
		t.Errorf("单点多段线不应写入（CAD 里是孤立点），实际实体数 %d", w.EntityCount())
	}
}

func TestWriterNaNSkipped(t *testing.T) {
	w := NewWriter()
	w.Line("L", Point{0, 0, 0}, Point{1, 1, 1})
	before := w.EntityCount()
	// NaN 点不应污染包围盒
	w.grow(Point{nan(), 0, 0})
	min, max, ok := w.Bounds()
	if !ok || min.X != 0 || max.X != 1 {
		t.Errorf("NaN 不应进入包围盒，实际 min=%v max=%v", min, max)
	}
	if w.EntityCount() != before {
		t.Error("grow 不应改变实体计数")
	}
}

func nan() float64 {
	var zero float64
	return zero / zero
}

func TestFmtF(t *testing.T) {
	cases := map[float64]string{
		0:               "0.0",
		1:               "1.0",
		1.5:             "1.5",
		500000:          "500000.0",
		1000.123456:     "1000.123456",
		0.000001:        "0.000001",
		-0.5:            "-0.5",
		3200000.1234567: "3200000.123457", // 6 位定点，四舍五入
	}
	for in, want := range cases {
		if got := fmtF(in); got != want {
			t.Errorf("fmtF(%v) = %q，期望 %q", in, got, want)
		}
	}
}

// TestCodePageGBK 图签中文必须原样写进 DXF。
//
// 这条测的不是"能不能编码"，而是"编码与声明是否一致"：声明了 ANSI_936 却写 UTF-8
// 字节，CAD 里中文会变成乱码，而文件本身照样能被打开——属于肉眼才能发现的一类错。
func TestCodePageGBK(t *testing.T) {
	w := NewWriter()
	w.SetCodePage(CodePageGBK)
	w.AddLayer(Layer{Name: "TK-TITLE", Color: 7})
	w.Text("TK-TITLE", Point{X: 10, Y: 10}, 3.5, "红旗铁矿 -50 中段平面图", 0)

	raw, err := w.Bytes()
	if err != nil {
		t.Fatalf("Bytes: %v", err)
	}
	if !strings.Contains(string(raw), "$DWGCODEPAGE") || !strings.Contains(string(raw), "ANSI_936") {
		t.Error("缺少 $DWGCODEPAGE=ANSI_936 声明：CAD 会按 ANSI_1252 解释 GBK 字节")
	}
	// 中文必须按 GBK 字节出现，且不能残留 '?' 降级。
	want := []byte{0xBA, 0xEC, 0xC6, 0xEC} // "红旗"
	if !strings.Contains(string(raw), string(want)) {
		t.Error("没有找到「红旗」的 GBK 字节 BA EC C6 EC：文字没有真正转码")
	}
	if strings.Contains(string(raw), "????") {
		t.Error("出现了 '?' 降级：GBK 模式下不应再走 asciiOnly")
	}
	// 数值与结构必须仍是 ASCII，否则 CAD 连文件头都读不了。
	if strings.Contains(string(raw), "$ACADVER") == false {
		t.Error("HEADER 变量缺失")
	}
}

// TestCodePageASCIIFallback ASCII 模式（M4 等高线在用的口径）保持原行为：
// 中文降级成 '?'，长度保留，便于一眼看出哪里被降级。
func TestCodePageASCIIFallback(t *testing.T) {
	w := NewWriter()
	w.Text("0", Point{}, 2.5, "中段 50", 0)
	raw, err := w.Bytes()
	if err != nil {
		t.Fatalf("Bytes: %v", err)
	}
	if strings.Contains(string(raw), "$DWGCODEPAGE") {
		t.Error("未设置代码页时不应写 $DWGCODEPAGE")
	}
	if !strings.Contains(string(raw), "?? 50") {
		t.Errorf("ASCII 模式下中文应降级为 '??'，实得 %q", string(raw))
	}
}
