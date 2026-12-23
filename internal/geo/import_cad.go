// import_cad.go 主线2 的 CAD/DXF 与 CASS 点位解析（简化实现）。
//
// 设计取舍（与用户确认）：CAD/DXF 做**文本 DXF 点/线提取**，不实现完整 CAD 图元；
// CASS 点位本质是坐标数据行，按文本逐行解析。
//
// DXF 是文本格式（ASCII），最小实现只需识别 ENTITIES 段里的 POINT / LINE 图元，
// 提取坐标，够导入孔口/测点用。二进制 DXF 不在本阶段支持（报 CodeImportUnsup）。
package geo

import (
	"fmt"
	"strconv"
	"strings"
)

// CadPoint CAD/DXF 提取出的一个点。
type CadPoint struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	Z     float64 `json:"z"` // 无 Z 时为 0
	Layer string  `json:"layer"`
}

// CadLine CAD/DXF 提取出的一条线段（两点）。
type CadLine struct {
	Start CadPoint `json:"start"`
	End   CadPoint `json:"end"`
	Layer string   `json:"layer"`
}

// CadExtractResult DXF 解析结果。
type CadExtractResult struct {
	Points []CadPoint `json:"points"`
	Lines  []CadLine  `json:"lines"`
	Layers []string   `json:"layers"`
}

// isBinaryDxf 检测是否为二进制 DXF（前 22 字节是 "AutoCAD Binary DXF"）。
func isBinaryDxf(data []byte) bool {
	return len(data) >= 22 && string(data[:18]) == "AutoCAD Binary DXF"
}

// ParseDXF 解析文本 DXF，提取 POINT 与 LINE 图元的坐标。
//
// 简化实现：逐行扫描，遇 "POINT"/"LINE" 开始收集后续的 10/20/30（X/Y/Z）与 11/21/31（线终点）、
// 8（图层）组码。不做块、多段线、圆弧等高级图元。
func ParseDXF(data []byte) (*CadExtractResult, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("文件为空")
	}
	if isBinaryDxf(data) {
		return nil, fmt.Errorf("二进制 DXF 暂不支持，请在 CAD 中另存为 ASCII DXF（DXF 版本选 R12/2000 ASCII）")
	}

	text := string(data)
	lines := strings.Split(text, "\n")
	result := &CadExtractResult{
		Points: make([]CadPoint, 0),
		Lines:  make([]CadLine, 0),
		Layers: make([]string, 0),
	}
	layerSet := map[string]bool{}

	// 组码配对解析：DXF 每两行一组（组码行 + 值行）。
	// 简化：用索引扫描，跟踪当前图元类型。
	var curType string
	var curPoint CadPoint
	var curLine CadLine
	hasX, hasY := false, false

	flushPoint := func() {
		if hasX || hasY {
			result.Points = append(result.Points, curPoint)
		}
		curPoint = CadPoint{}
		hasX, hasY = false, false
	}
	flushLine := func() {
		if curLine.Start.X != 0 || curLine.Start.Y != 0 || curLine.End.X != 0 || curLine.End.Y != 0 {
			result.Lines = append(result.Lines, curLine)
		}
		curLine = CadLine{}
	}

	for i := 0; i+1 < len(lines); i += 2 {
		code := strings.TrimSpace(lines[i])
		val := strings.TrimSpace(lines[i+1])
		if code == "" {
			i-- // 非严格两行对齐时回退，容忍空行
			continue
		}
		switch code {
		case "0":
			// 图元类型切换：先冲刷上一个
			switch curType {
			case "POINT":
				flushPoint()
			case "LINE":
				flushLine()
			}
			curType = val
			switch val {
			case "POINT":
				curPoint = CadPoint{}
			case "LINE":
				curLine = CadLine{}
			}
		case "8":
			if curType == "POINT" {
				curPoint.Layer = val
			} else if curType == "LINE" {
				curLine.Layer = val
			}
			if val != "" {
				layerSet[val] = true
			}
		case "10":
			if curType == "POINT" {
				curPoint.X, _ = parseF(val)
				hasX = true
			} else if curType == "LINE" {
				curLine.Start.X, _ = parseF(val)
			}
		case "20":
			if curType == "POINT" {
				curPoint.Y, _ = parseF(val)
				hasY = true
			} else if curType == "LINE" {
				curLine.Start.Y, _ = parseF(val)
			}
		case "30":
			if curType == "POINT" {
				curPoint.Z, _ = parseF(val)
			} else if curType == "LINE" {
				curLine.Start.Z, _ = parseF(val)
			}
		case "11":
			if curType == "LINE" {
				curLine.End.X, _ = parseF(val)
			}
		case "21":
			if curType == "LINE" {
				curLine.End.Y, _ = parseF(val)
			}
		case "31":
			if curType == "LINE" {
				curLine.End.Z, _ = parseF(val)
			}
		}
	}
	// 末尾未冲刷的图元
	switch curType {
	case "POINT":
		flushPoint()
	case "LINE":
		flushLine()
	}

	for l := range layerSet {
		result.Layers = append(result.Layers, l)
	}
	if len(result.Points) == 0 && len(result.Lines) == 0 {
		return nil, fmt.Errorf("未从 DXF 中提取到 POINT 或 LINE 图元（本阶段仅支持这两类图元）")
	}
	return result, nil
}

// parseF 容错解析浮点（非法返回 0）。
func parseF(s string) (float64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	return strconv.ParseFloat(s, 64)
}

// ===== CASS 点位解析 =====

// CassPoint CASS 点位数据行（点号 + 编码 + 坐标）。
type CassPoint struct {
	Code  string  `json:"code"`  // 点号
	Field string  `json:"field"` // 特征编码（如地物编码，可空）
	E     float64 `json:"e"`     // 东坐标
	N     float64 `json:"n"`     // 北坐标
	Z     float64 `json:"z"`     // 高程
}

// CassExtractResult CASS 点位解析结果。
type CassExtractResult struct {
	Points []CassPoint `json:"points"`
}

// ParseCass 解析 CASS 点位文本。
//
// CASS 导出常见格式（dat 文件）：
//
//	点号,编码,Y坐标,X坐标,高程
//	1,,3821000.123,512345.678,123.45
//
// 注意 CASS 的 XY 顺序与地质常用 E/N 相反：第 3 列是 Y（北）、第 4 列是 X（东）。
// 这里按「点号,编码,E,N,Z」输出，调用方（service）在写孔口时映射 E/N。
// 支持逗号或空白分隔。
func ParseCass(data []byte) (*CassExtractResult, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("文件为空")
	}
	text := string(data)
	lines := strings.Split(text, "\n")
	result := &CassExtractResult{Points: make([]CassPoint, 0, len(lines))}
	eastColumn, northColumn := 3, 2

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		// 分隔符：逗号优先，否则空白
		var parts []string
		if strings.Contains(line, ",") {
			parts = strings.Split(line, ",")
		} else {
			parts = strings.Fields(line)
		}
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		if len(parts) < 4 {
			continue // 少于 4 列不是合法点位行，跳过
		}
		p := CassPoint{Code: parts[0]}
		if len(parts) >= 2 {
			p.Field = parts[1]
		}
		switch HeaderKey(parts[2])+","+HeaderKey(parts[3]) {
		case "e,n", "东坐标,北坐标":
			eastColumn, northColumn = 2, 3
			continue
		case "n,e", "北坐标,东坐标":
			eastColumn, northColumn = 3, 2
			continue
		}
		var err error
		if p.N, err = parseF(parts[northColumn]); err != nil {
			continue
		}
		if p.E, err = parseF(parts[eastColumn]); err != nil {
			continue
		}
		if len(parts) >= 5 {
			p.Z, _ = parseF(parts[4])
		}
		result.Points = append(result.Points, p)
	}
	if len(result.Points) == 0 {
		return nil, fmt.Errorf("未解析到有效点位：无表头按点号,编码,N,E[,Z]读取，东坐标在前请加 E,N 表头")
	}
	return result, nil
}
