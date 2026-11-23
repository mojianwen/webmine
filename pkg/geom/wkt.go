// wkt.go Polygon WKT 的读取（只读，用于把 SQL 回来的范围交回 Go 里做几何计算）。
//
// 为什么不用 ST_AsGeoJSON：体积积分要在 Go 里对每个格心做"在内/在外"判定，
// 直接拿环坐标比逐个点跨 JSON 解析快一个数量级；而且 JSON 的浮点文本化会引入
// 一次无谓的往返（numeric → text → float64）。
package geom

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ParsePolygonWKT 解析 POLYGON((...),(...)) 或 MULTIPOLYGON(((...)))，返回环列表。
//
// 只取第一个多边形的各环（外环在下标 0，内环在其后）——调用方在本项目里总是
// 先 ST_CollectionExtract + 按面积取最大部件，拿到的就是单多边形。
func ParsePolygonWKT(s string) ([][][2]float64, error) {
	t := strings.TrimSpace(s)
	if t == "" {
		return nil, errors.New("WKT 为空")
	}
	upper := strings.ToUpper(t)
	switch {
	case strings.HasPrefix(upper, "POLYGON"):
		body := t[len("POLYGON"):]
		rings, err := parseRingList(body)
		if err != nil {
			return nil, err
		}
		return rings, nil
	case strings.HasPrefix(upper, "MULTIPOLYGON"):
		body := strings.TrimSpace(t[len("MULTIPOLYGON"):])
		// MULTIPOLYGON(((...),(...)),((...)))：取第一个括号块。
		if !strings.HasPrefix(body, "(") {
			return nil, errors.New("MULTIPOLYGON 缺少左括号")
		}
		inner := strings.TrimPrefix(body, "(")
		// 找到与之配对的右括号，截出第一个多边形
		depth, end := 0, -1
		for i := 0; i < len(inner); i++ {
			switch inner[i] {
			case '(':
				depth++
			case ')':
				if depth == 0 {
					end = i
				} else {
					depth--
				}
			}
			if end >= 0 {
				break
			}
		}
		if end < 0 {
			return nil, errors.New("MULTIPOLYGON 括号不配对")
		}
		return parseRingList(inner[:end+1])
	default:
		return nil, fmt.Errorf("不支持的 WKT 类型（只接受 POLYGON/MULTIPOLYGON）：%s", truncate(s, 40))
	}
}

// parseRingList 解析 "((x y, ...), (x y, ...))"。
func parseRingList(body string) ([][][2]float64, error) {
	body = strings.TrimSpace(body)
	if !strings.HasPrefix(body, "(") || !strings.HasSuffix(body, ")") {
		return nil, errors.New("环列表缺少外层括号")
	}
	body = strings.TrimSpace(body[1 : len(body)-1])
	if body == "" {
		return nil, errors.New("环列表为空")
	}

	var rings [][][2]float64
	depth := 0
	start := -1
	for i := 0; i < len(body); i++ {
		switch body[i] {
		case '(':
			if depth == 0 {
				start = i + 1
			}
			depth++
		case ')':
			depth--
			if depth == 0 && start >= 0 {
				ring, err := parseRing(body[start:i])
				if err != nil {
					return nil, err
				}
				rings = append(rings, ring)
				start = -1
			}
		}
	}
	if depth != 0 {
		return nil, errors.New("环括号不配对")
	}
	if len(rings) == 0 {
		return nil, errors.New("没有解析出任何环")
	}
	return rings, nil
}

func parseRing(s string) ([][2]float64, error) {
	parts := strings.Split(s, ",")
	pts := make([][2]float64, 0, len(parts))
	for _, p := range parts {
		fields := strings.Fields(strings.TrimSpace(p))
		if len(fields) < 2 {
			return nil, fmt.Errorf("坐标点格式非法：%q", truncate(p, 30))
		}
		x, err := strconv.ParseFloat(fields[0], 64)
		if err != nil {
			return nil, fmt.Errorf("X 坐标不是数字：%q", fields[0])
		}
		y, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			return nil, fmt.Errorf("Y 坐标不是数字：%q", fields[1])
		}
		pts = append(pts, [2]float64{x, y})
	}
	if len(pts) < 3 {
		return nil, fmt.Errorf("环只有 %d 个点（至少 3 个）", len(pts))
	}
	return pts, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
