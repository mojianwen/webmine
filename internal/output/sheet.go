// sheet.go 图纸的物理常量与图签版式。
//
// 这里只放"图纸本身"的规定：图幅尺寸、图签九项、默认版式锚点。
// 不碰数据库，也不碰几何——纯函数，便于单测（图幅换算是 80004 判据的依据，
// 算错一位就会把"装不下"判成"装得下"，而错误表现是出图后要素跑到图框外）。
package output

import (
	"encoding/json"
	"fmt"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// 九项图签（设计 6.9.1）。顺序即图签上的排列顺序，也是 PrepareResult 的返回顺序。
//
// 为什么是"九项"而不是"常用几项"：图纸的法定标识。缺"审核人"的图纸不能交付，
// 缺"坐标系"的图纸没法判读——所以缺项是**阻断**，不是警告。
var titleKeys = []struct{ Key, Label string }{
	{"mineName", "矿山名称"},
	{"drawingName", "图名"},
	{"scale", "比例"},
	{"level", "中段"},
	{"crs", "坐标系"},
	{"drawer", "制图"},
	{"checker", "审核"},
	{"date", "日期"},
	{"drawingNo", "图号"},
}

// titleKeySet 九项键集合，用于校验 frame.title_block 是否给全。
var titleKeySet = func() map[string]bool {
	m := make(map[string]bool, len(titleKeys))
	for _, k := range titleKeys {
		m[k.Key] = true
	}
	return m
}()

// 图幅尺寸（mm，横放）。GB/T 14689 的 A 系列：长边 × 短边。
var paperSizes = map[string][2]float64{
	"A0": {1189, 841},
	"A1": {841, 594},
	"A2": {594, 420},
	"A3": {420, 297},
	"A4": {297, 210},
}

// 图幅短边下限（mm）。比 A4 还小的图，1:2000 下只能装 100 m 见方，
// 中段平面图基本没有意义；拦下来让用户换图幅，而不是出一张空图。
const minPaperMM = 100.0

// paperDims 取图幅尺寸（mm）。custom 时从 frame_config 的 paperW/paperH 读，
// 缺省回落 A1——不报错：老图框（0007 建表时没有 paperW/paperH 约定）也要能出图。
func paperDims(size string, cfg map[string]any) (w, h float64, err error) {
	if d, ok := paperSizes[size]; ok {
		return d[0], d[1], nil
	}
	if size != "custom" {
		return 0, 0, errs.New(errs.CodeFrameUnsupported, fmt.Sprintf(
			"图幅「%s」不认识：只支持 A0~A4 或 custom", size))
	}
	w, h = 841, 594
	if v, ok := numOpt(cfg, "paperW"); ok && v > 0 {
		w = v
	}
	if v, ok := numOpt(cfg, "paperH"); ok && v > 0 {
		h = v
	}
	if w < minPaperMM || h < minPaperMM {
		return 0, 0, errs.New(errs.CodeFrameUnsupported, fmt.Sprintf(
			"自定义图幅 %.0f×%.0f mm 太小（短边不得小于 %.0f mm）：请核对单位是否填成了米",
			w, h, minPaperMM))
	}
	// 统一成横放：竖放的图在 R12 里没有 viewport 支持，图签会跑到纸外。
	if h > w {
		w, h = h, w
	}
	return w, h, nil
}

// defaultTitleAnchors 默认图签版式：右下角 180×45 mm，3 行 × 3 列，每格 60×15 mm。
//
// 返回每项的**文字左下角**（mm）。行序自上而下，所以 y 是"纸高 − 行号 × 格高"。
// 这套版式是工程图最常见的"九宫格图签"，与 frame.title_block 的锚点同构：
// 现场要改版式就把锚点写进 title_block，不用改代码。
func defaultTitleAnchors(paperW, paperH, margin float64) map[string][2]float64 {
	const cellW, cellH = 60.0, 15.0
	boxW, boxH := cellW*3, cellH*3
	x0 := paperW - margin - boxW
	y0 := margin // 图签底边
	out := make(map[string][2]float64, len(titleKeys))
	for i, k := range titleKeys {
		row := i / 3 // 0=最上面一行
		col := i % 3 // 0=最左一列
		x := x0 + float64(col)*cellW + 2
		// 文字画在格子内偏下：格底 + 4 mm，留出标签行的位置。
		y := y0 + boxH - float64(row+1)*cellH + 4
		out[k.Key] = [2]float64{x, y}
	}
	return out
}

// parseFrameConfig 解 frame_config jsonb。解析失败不报错——版式坏不该阻断出图，
// 回空 map 让调用方全走默认值（与"图框底图缺失"同一处置：能出就出，图形上用默认）。
func parseFrameConfig(raw []byte) map[string]any {
	if len(raw) == 0 {
		return map[string]any{}
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return map[string]any{}
	}
	return m
}

// parseTitleBlock 解 title_block jsonb，得到"键 → 锚点(mm)"。
// 元素值既支持 [x,y]，也支持旧约定 {"x":..,"y":..}，两种都收。
func parseTitleBlock(raw []byte) map[string][2]float64 {
	if len(raw) == 0 {
		return map[string][2]float64{}
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return map[string][2]float64{}
	}
	out := make(map[string][2]float64, len(m))
	for k, v := range m {
		switch t := v.(type) {
		case []any:
			if len(t) >= 2 {
				x, ok1 := toF(t[0])
				y, ok2 := toF(t[1])
				if ok1 && ok2 {
					out[k] = [2]float64{x, y}
				}
			}
		case map[string]any:
			x, ok1 := toF(t["x"])
			y, ok2 := toF(t["y"])
			if ok1 && ok2 {
				out[k] = [2]float64{x, y}
			}
		}
	}
	return out
}

// missingTitleAnchors 九项里没有锚点的键。
//
// 空 title_block 视为"用默认版式"，不算缺项——要求现场在网页上填九个坐标是
// 不现实的。但只要给了一部分，就必须给全：半套锚点画出来的图签是错位的，
// 而这种图打印出来才发现，代价比 80001 大得多。
func missingTitleAnchors(tb map[string][2]float64) []string {
	if len(tb) == 0 {
		return nil
	}
	miss := make([]string, 0, len(titleKeys))
	for _, k := range titleKeys {
		if _, ok := tb[k.Key]; !ok {
			miss = append(miss, k.Key)
		}
	}
	return miss
}

// numOpt 从 options/config 里取一个数值。JSON 解出来可能是 float64 / int / json.Number。
func numOpt(m map[string]any, key string) (float64, bool) {
	if m == nil {
		return 0, false
	}
	v, ok := m[key]
	if !ok {
		return 0, false
	}
	return toF(v)
}

func toF(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case float32:
		return float64(t), true
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	case json.Number:
		f, err := t.Float64()
		return f, err == nil
	}
	return 0, false
}

// strOpt 从 options 里取一个字符串。
func strOpt(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}
