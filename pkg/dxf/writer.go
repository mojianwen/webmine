// Package dxf 生成最小可用的 DXF R12（AC1009）文件。
//
// 为什么自己写而不引第三方库：
//  1. 本项目交付形态是单文件 exe，每多一个依赖就多一份体积与升级负担；
//  2. 需要的实体只有 POLYLINE / LINE / TEXT 三种、表只有 LTYPE / LAYER 两张，
//     通用 DXF 库 90% 的代码（块、尺寸标注、3D 面、样条）这里用不上；
//  3. R12 是兼容性最好的版本：AutoCAD R12+、中望、浩辰、LibreCAD、CADViewer 都能读；
//     新版 LWPOLYLINE 反而是兼容坑（R12 没有这个实体）。
//
// 四条硬约束，都是"不写就出错"的：
//  1. **浮点禁用科学计数法**。DXF 解析器普遍只认定点小数，1e+06 会被读成 0 或直接报错，
//     所以统一 %.6f。
//  2. **文字与图层名一律 ASCII**。R12 的 $DWGCODEPAGE 没有 UTF-8 选项，写 UTF-8 中文
//     必然乱码（要中文得转 GBK，代价是引 x/text 且跨 CAD 表现不一致）。中文只放下载文件名，
//     图内标注用行业惯用的英文缩写（ELEV./SECTION/SITE PLAN），这本来就是工程图惯例。
//  3. **必须写 $EXTMIN/$EXTMAX**。矿区工程坐标是 (500000, 3200000) 量级，不给范围 CAD
//     打开后视口停在原点，用户看到一张空图——和"三维包围盒被撑爆导致 canvas 全空"同源。
//  4. **3D POLYLINE 要 70=8、每个 VERTEX 要 70=32**。用 2D polyline（70=0）时 z 会被
//     忽略，等高线在 CAD 里全部塌到 z=0 平面，剖切核对时高程全丢。
package dxf

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// Point 三维点。X=东坐标(E)，Y=北坐标(N)，Z=高程。
type Point struct{ X, Y, Z float64 }

// 线型名（写进 LTYPE 表的两条，够用）。
const (
	LineContinuous = "CONTINUOUS"
	LineDashed     = "DASHED"
)

// Layer 图层定义。
type Layer struct {
	Name     string
	Color    int    // ACI 颜色号 1~255；7 = 白/黑（随背景反色）
	LineType string // 空 = CONTINUOUS
}

// Writer 累积实体，最后一次 Bytes() 拼装成完整文件。
//
// 为什么不边写边输出：HEADER 里的 $EXTMIN/$EXTMAX 依赖所有实体算出的包围盒，
// 而 HEADER 在文件最前面。先缓实体、最后拼，比"先扫一遍再写"少一半遍历。
type DrawingUnit int

const (
	Millimeters DrawingUnit = 4
	Meters      DrawingUnit = 6
)

type Writer struct {
	unit     DrawingUnit
	layers   []Layer
	declared map[string]bool
	ent      strings.Builder
	nEnt     int
	min, max Point
	hasBound bool
	codePage string
}

// NewWriter 建一个空文件。
func NewWriter() *Writer {
	return &Writer{declared: make(map[string]bool, 8)}
}

// CodePageGBK 中文代码页。R12 用 $DWGCODEPAGE 声明，文件字节按 GBK 编码。
const CodePageGBK = "ANSI_936"

// SetCodePage 指定文字代码页。空字符串 = 纯 ASCII（非 ASCII 字符降级成 '?'）。
//
// 为什么需要 GBK：M4 的等高线标注全是英文缩写（ELEV./SECTION），可以纯 ASCII；
// 但出图的图签九项里有矿名、图名、中段、审核人，全是中文，转成拼音就不是工程图了。
// R12 + $DWGCODEPAGE=ANSI_936 + GBK 字节是国内 CAD（中望/浩辰/AutoCAD 中文版）
// 三十年来的通行做法，代价是纯英文 CAD 打开中文会显示成乱码——所有国产图纸都这样。
//
// 实现上只在 Bytes() 出口转一次码：几何与数值全是 ASCII，整体转与逐字段转等价，
// 而整体转不会漏掉任何一处文字（Layer 表、TEXT、以后加的 MTEXT 都在里面）。
func (w *Writer) SetCodePage(cp string) { w.codePage = cp }

func (writer *Writer) SetUnit(unit DrawingUnit) { writer.unit = unit }

// gbk 当前是否走 GBK 代码页。
func (w *Writer) gbk() bool { return w.codePage == CodePageGBK }

// txt 按代码页处理一段文字。ASCII 模式下把非 ASCII 换成 '?'（长度保留、看得出降级）。
func (w *Writer) txt(s string) string {
	if w.gbk() {
		return s
	}
	return asciiOnly(s)
}

// AddLayer 声明图层。重复声明同名图层会被忽略（后加的不会覆盖先加的）。
//
// 显式声明很重要：实体引用一个没在 LAYER 表里定义过的图层时，AutoCAD 会把它
// 塞进 "0" 层或自动建层，前者的后果是所有线挤在一层，图层规范验收直接不达标。
func (w *Writer) AddLayer(l Layer) {
	if l.Name == "" || w.declared[l.Name] {
		return
	}
	if l.Color <= 0 || l.Color > 255 {
		l.Color = 7
	}
	if l.LineType == "" {
		l.LineType = LineContinuous
	}
	w.declared[l.Name] = true
	w.layers = append(w.layers, l)
}

// Polyline3D 三维多段线。pts 少于 2 个点时不写（CAD 里会成为一个孤立点）。
func (w *Writer) Polyline3D(layer string, pts []Point, closed bool) {
	vertices := make([]Point, 0, len(pts))
	for _, point := range pts {
		if len(vertices) == 0 || vertices[len(vertices)-1] != point {
			vertices = append(vertices, point)
		}
	}
	if closed && len(vertices) > 1 && vertices[0] == vertices[len(vertices)-1] {
		vertices = vertices[:len(vertices)-1]
	}
	pts = vertices
	closed = closed && len(pts) >= 3
	if len(pts) < 2 {
		return
	}
	w.ensureLayer(layer)
	flags := 8 // bit3 = 3D polyline
	if closed {
		flags |= 1
	}
	w.gc(0, "POLYLINE")
	w.str(8, layer)
	w.gc(66, "1") // 后面跟 VERTEX 序列
	w.gc(70, strconv.Itoa(flags))
	w.num(10, 0)
	w.num(20, 0)
	w.num(30, 0)
	for _, p := range pts {
		w.gc(0, "VERTEX")
		w.str(8, layer)
		w.num(10, p.X)
		w.num(20, p.Y)
		w.num(30, p.Z)
		w.gc(70, "32") // bit6 = 3D polyline vertex
		w.grow(p)
	}
	w.gc(0, "SEQEND")
	w.str(8, layer)
	w.nEnt++
}

// Line 单条直线段。
func (w *Writer) Line(layer string, a, b Point) {
	w.ensureLayer(layer)
	w.gc(0, "LINE")
	w.str(8, layer)
	w.num(10, a.X)
	w.num(20, a.Y)
	w.num(30, a.Z)
	w.num(11, b.X)
	w.num(21, b.Y)
	w.num(31, b.Z)
	w.grow(a)
	w.grow(b)
	w.nEnt++
}

// Text 单行文字。height 是图面字高（工程图常用 2.5 / 3.5 / 5），rotationDeg 逆时针。
func (w *Writer) Text(layer string, at Point, height float64, content string, rotationDeg float64) {
	if content == "" {
		return
	}
	if height <= 0 {
		height = 2.5
	}
	w.ensureLayer(layer)
	w.gc(0, "TEXT")
	w.str(8, layer)
	w.num(10, at.X)
	w.num(20, at.Y)
	w.num(30, at.Z)
	w.num(40, height)
	w.str(1, w.txt(content))
	if rotationDeg != 0 {
		w.num(50, rotationDeg)
	}
	w.grow(at)
	w.nEnt++
}

// EntityCount 已写入的实体数（POLYLINE 计 1 条，不含 VERTEX）。
func (w *Writer) EntityCount() int { return w.nEnt }

// Bounds 当前包围盒；没有任何实体时 ok=false。
func (w *Writer) Bounds() (min, max Point, ok bool) { return w.min, w.max, w.hasBound }

// Bytes 拼装完整 DXF。没有实体时报错——空文件在 CAD 里打开只会得到一个空图，
// 调用方应当先判断"有没有东西可导"，而不是生成一个让人误以为"导出成功"的空文件。
func (w *Writer) Bytes() ([]byte, error) {
	if w.nEnt == 0 {
		return nil, errors.New("没有可导出的实体")
	}
	var b strings.Builder
	b.Grow(w.ent.Len() + 2048)

	// ---- HEADER ----
	b.WriteString("0\nSECTION\n2\nHEADER\n")
	writeVar(&b, "$ACADVER", 1, "AC1009")
	if w.unit != 0 {
		writeVar(&b, "$INSUNITS", 70, strconv.Itoa(int(w.unit)))
	}
	if w.codePage != "" {
		// 代码页必须与文件字节的实际编码一致：声明了 ANSI_936 却写 UTF-8，
		// 中文会变成"锟斤拷"；不声明而写 GBK，CAD 按 ANSI_1252 解释同样乱码。
		writeVar(&b, "$DWGCODEPAGE", 3, w.codePage)
	}
	writeVarPts(&b, "$INSBASE", Point{})
	writeVarPts(&b, "$EXTMIN", w.min)
	writeVarPts(&b, "$EXTMAX", w.max)
	writeVarPts2(&b, "$LIMMIN", w.min.X, w.min.Y)
	writeVarPts2(&b, "$LIMMAX", w.max.X, w.max.Y)
	b.WriteString("0\nENDSEC\n")

	// ---- TABLES ----
	b.WriteString("0\nSECTION\n2\nTABLES\n")
	writeLTypeTable(&b)
	writeLayerTable(&b, w.layers, w.txt)
	b.WriteString("0\nENDSEC\n")

	// ---- BLOCKS（空段：部分 CAD 缺这一段会提示文件不完整）----
	b.WriteString("0\nSECTION\n2\nBLOCKS\n0\nENDSEC\n")

	// ---- ENTITIES ----
	b.WriteString("0\nSECTION\n2\nENTITIES\n")
	b.WriteString(w.ent.String())
	b.WriteString("0\nENDSEC\n")

	b.WriteString("0\nEOF\n")
	out := b.String()
	if !w.gbk() {
		return []byte(out), nil
	}
	// GBK 编码：拆成两条错误分支说明白——这个函数只返回 error 不给 detail，
	// 上层（出图任务）拿到"no such codepage"会以为是文件写失败。
	enc := simplifiedchinese.GBK.NewEncoder()
	raw, err := enc.Bytes([]byte(out))
	if err != nil {
		return nil, fmt.Errorf("DXF 按 GBK 编码失败：%w（图签里有 GBK 无法表示的字符？）", err)
	}
	return raw, nil
}

// ensureLayer 实体引用了未声明的图层时补一个默认色图层。
//
// 不直接报错：图层漏声明是导出代码的疏忽，但让整张图导不出来是更大的损失；
// 补 7 号色（白/黑）至少线还在正确图层名下，验收时能一眼看出来。
func (w *Writer) ensureLayer(name string) {
	if name == "" {
		return
	}
	if !w.declared[name] {
		w.AddLayer(Layer{Name: name, Color: 7})
	}
}

func (w *Writer) grow(p Point) {
	if math.IsNaN(p.X) || math.IsNaN(p.Y) || math.IsNaN(p.Z) {
		return // 脏点不进包围盒，否则 $EXTMIN 变 NaN 整份文件报废
	}
	if !w.hasBound {
		w.min, w.max = p, p
		w.hasBound = true
		return
	}
	w.min.X = math.Min(w.min.X, p.X)
	w.min.Y = math.Min(w.min.Y, p.Y)
	w.min.Z = math.Min(w.min.Z, p.Z)
	w.max.X = math.Max(w.max.X, p.X)
	w.max.Y = math.Max(w.max.Y, p.Y)
	w.max.Z = math.Max(w.max.Z, p.Z)
}

func (w *Writer) gc(code int, val string) {
	b := &w.ent
	b.WriteString(strconv.Itoa(code))
	b.WriteByte('\n')
	b.WriteString(val)
	b.WriteByte('\n')
}

func (w *Writer) str(code int, val string) { w.gc(code, val) }

func (w *Writer) num(code int, v float64) { w.gc(code, fmtF(v)) }

// fmtF 定点小数、6 位、去尾零。科学计数法是 DXF 的头号杀手，见包注释。
func fmtF(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "0.0"
	}
	s := strconv.FormatFloat(v, 'f', 6, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(s, "0")
		if strings.HasSuffix(s, ".") {
			s += "0"
		}
	}
	return s
}

func writeVar(b *strings.Builder, name string, code int, val string) {
	b.WriteString("9\n")
	b.WriteString(name)
	b.WriteByte('\n')
	b.WriteString(strconv.Itoa(code))
	b.WriteByte('\n')
	b.WriteString(val)
	b.WriteByte('\n')
}

func writeVarPts(b *strings.Builder, name string, p Point) {
	b.WriteString("9\n")
	b.WriteString(name)
	b.WriteByte('\n')
	// 点的组码固定是 10/20/30（X/Y/Z）。**不是** 10/11/12——11/21/31 是 LINE
	// 实体第二个端点专用的，写错会让 CAD 认为 $EXTMIN 只有一个分量，视口定位失败。
	for i, v := range []float64{p.X, p.Y, p.Z} {
		b.WriteString(strconv.Itoa(10 + i*10))
		b.WriteByte('\n')
		b.WriteString(fmtF(v))
		b.WriteByte('\n')
	}
}

func writeVarPts2(b *strings.Builder, name string, x, y float64) {
	b.WriteString("9\n")
	b.WriteString(name)
	b.WriteByte('\n')
	b.WriteString("10\n")
	b.WriteString(fmtF(x))
	b.WriteString("\n20\n")
	b.WriteString(fmtF(y))
	b.WriteByte('\n')
}

func writeLTypeTable(b *strings.Builder) {
	b.WriteString("0\nTABLE\n2\nLTYPE\n70\n2\n")
	// CONTINUOUS：必需项，几乎所有 CAD 都假定它存在
	b.WriteString("0\nLTYPE\n2\n" + LineContinuous + "\n70\n0\n3\nSolid line\n72\n65\n73\n0\n40\n0.0\n")
	// DASHED：剖切辅助线用
	b.WriteString("0\nLTYPE\n2\n" + LineDashed + "\n70\n0\n3\nDashed __ __ __\n72\n65\n73\n2\n40\n0.75\n49\n0.5\n49\n-0.25\n")
	b.WriteString("0\nENDTAB\n")
}

func writeLayerTable(b *strings.Builder, layers []Layer, txt func(string) string) {
	// 0 层必须存在：很多 CAD 假定实体默认层 0 可写
	b.WriteString("0\nTABLE\n2\nLAYER\n70\n")
	b.WriteString(strconv.Itoa(len(layers) + 1))
	b.WriteString("\n")
	b.WriteString("0\nLAYER\n2\n0\n70\n0\n62\n7\n6\n" + LineContinuous + "\n")
	for _, l := range layers {
		b.WriteString("0\nLAYER\n2\n")
		b.WriteString(txt(l.Name))
		b.WriteString("\n70\n0\n62\n")
		b.WriteString(strconv.Itoa(l.Color))
		b.WriteString("\n6\n")
		lt := l.LineType
		if lt == "" {
			lt = LineContinuous
		}
		b.WriteString(lt)
		b.WriteByte('\n')
	}
	b.WriteString("0\nENDTAB\n")
}

// asciiOnly 把非 ASCII 字符替换成 '?'。
//
// 直接丢弃会让"DIST 累计距离"变成"DIST"，语义丢失；替换成 '?' 既保持长度又能看出
// 哪里被降级了。正常调用不会触发——所有标注文字都应当在调用方就写成 ASCII。
func asciiOnly(s string) string {
	needConv := false
	for _, r := range s {
		if r > 127 {
			needConv = true
			break
		}
	}
	if !needConv {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r < 128 {
			b.WriteRune(r)
		} else {
			b.WriteByte('?')
		}
	}
	return b.String()
}
