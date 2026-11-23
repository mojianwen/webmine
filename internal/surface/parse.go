// parse.go 点集文件的解析（CSV / CASS .dat）。
//
// 输入是"测量人从 CASS 或 Excel 导出的散点文本"，行业里常见的坑有三个：
//
//	① 编码：CASS 默认 GBK，直接按 UTF-8 读会把中文编码/点号读成乱码，甚至写库失败。
//	   一期只接受 UTF-8——发现非法字节就明确报"请另存为 UTF-8"，不做猜测性转码
//	   （猜错编码比报错更难查，而且同一份文件在不同机器上会猜出不同结果）。
//	② 轴向：CASS .dat 的列序是「点号,编码,Y,X,H」，其中 Y 是东坐标、X 是北坐标；
//	   而 CAD 的 CSV 常写成「X,Y,Z」但 X 是东坐标。两种约定互相矛盾，
//	   所以 CSV **不自动把 X/Y 当 E/N**，必须显式映射；只自动识别"东坐标/北坐标"
//	   这类无歧义表头。
//	③ 表头/空行/注释：导出文件常见 BOM、空行、# 注释行、尾随逗号，逐条容错并计数。
package surface

import (
	"bufio"
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/daoyuntech/webmine/pkg/calc"
)

// ColumnMapping CSV 表头映射（值为表头名，不是列序号）。
//
// 用表头名而不是列序号：列序号在"用户插了一列备注"之后会静默错位，
// 而错位后的坐标仍然"看起来像数字"，是最难发现的一类导入事故。
type ColumnMapping struct {
	No   string `json:"no"`
	Code string `json:"code"`
	E    string `json:"e"`
	N    string `json:"n"`
	Z    string `json:"z"`
}

// ParseResult 解析结果。
type ParseResult struct {
	Points  []calc.SurfacePoint
	Skipped int // 空行/注释行之外，因字段不足被跳过的行数
}

// parseTextFile 把字节流切成"有内容的行"，并完成 BOM 与编码校验。
func parseTextFile(data []byte) ([]string, error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}) // UTF-8 BOM
	if len(data) == 0 {
		return nil, fmt.Errorf("文件为空")
	}
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("文件编码不是 UTF-8（CASS 导出常为 GBK），请用记事本/Excel 另存为 UTF-8 后重试")
	}

	lines := make([]string, 0, 256)
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024) // 单行上限 1 MB，超出即报错
	for sc.Scan() {
		lines = append(lines, strings.TrimSuffix(sc.Text(), "\r"))
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("读取文件失败：%w", err)
	}
	if len(lines) == 0 {
		return nil, fmt.Errorf("文件没有可读的行")
	}
	return lines, nil
}

// isIgnorableLine 空行与注释行（# 或 // 开头）。
func isIgnorableLine(s string) bool {
	t := strings.TrimSpace(s)
	return t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "//")
}

// splitFields 按分隔符切列：优先逗号，其次制表符，最后按空白切。
func splitFields(line string) []string {
	switch {
	case strings.Contains(line, ","):
		return strings.Split(line, ",")
	case strings.Contains(line, "\t"):
		return strings.Split(line, "\t")
	default:
		return strings.Fields(line)
	}
}

// ParseCASS 解析 CASS 明码坐标文件（点号,编码,Y,X,H）。
//
// 列序按 CASS 约定：第 3 列是 Y（东坐标），第 4 列是 X（北坐标）。
// 第 6 列起（如地物编码附加字段）忽略。
func ParseCASS(data []byte) (*ParseResult, error) {
	lines, err := parseTextFile(data)
	if err != nil {
		return nil, err
	}
	res := &ParseResult{Points: make([]calc.SurfacePoint, 0, len(lines))}
	for i, raw := range lines {
		if isIgnorableLine(raw) {
			continue
		}
		f := splitFields(raw)
		if len(f) < 5 {
			res.Skipped++
			continue
		}
		e, err := parseCoord(f[2])
		if err != nil {
			return nil, fmt.Errorf("第 %d 行东坐标不是有效数字：%q", i+1, strings.TrimSpace(f[2]))
		}
		n, err := parseCoord(f[3])
		if err != nil {
			return nil, fmt.Errorf("第 %d 行北坐标不是有效数字：%q", i+1, strings.TrimSpace(f[3]))
		}
		z, err := parseCoord(f[4])
		if err != nil {
			return nil, fmt.Errorf("第 %d 行高程不是有效数字：%q", i+1, strings.TrimSpace(f[4]))
		}
		res.Points = append(res.Points, calc.SurfacePoint{
			No:   strings.TrimSpace(f[0]),
			Code: strings.TrimSpace(f[1]),
			E:    e, N: n, Z: z,
		})
	}
	if len(res.Points) == 0 {
		return nil, fmt.Errorf("没有解析到任何点（CASS 格式应为：点号,编码,Y,X,H）")
	}
	return res, nil
}

// csvIndex 解析后的列下标（-1 表示未提供）。
type csvIndex struct{ no, code, e, n, z int }

// ParseCSV 解析带表头的 CSV/TXT。
//
// mapping 为空时按无歧义别名自动识别；显式给 mapping 时要求表头里确实存在该列。
func ParseCSV(data []byte, mapping *ColumnMapping) (*ParseResult, error) {
	lines, err := parseTextFile(data)
	if err != nil {
		return nil, err
	}

	headerAt := -1
	var header []string
	for i, raw := range lines {
		if isIgnorableLine(raw) {
			continue
		}
		headerAt = i
		header = splitFields(raw)
		break
	}
	if headerAt < 0 {
		return nil, fmt.Errorf("文件没有表头行")
	}

	idx, err := resolveColumns(header, mapping)
	if err != nil {
		return nil, err
	}

	res := &ParseResult{Points: make([]calc.SurfacePoint, 0, len(lines)-headerAt-1)}
	for i := headerAt + 1; i < len(lines); i++ {
		raw := lines[i]
		if isIgnorableLine(raw) {
			continue
		}
		f := splitFields(raw)
		need := maxInt(idx.no, idx.e, idx.n, idx.z)
		if need >= len(f) {
			res.Skipped++
			continue
		}
		e, err := parseCoord(f[idx.e])
		if err != nil {
			return nil, fmt.Errorf("第 %d 行东坐标不是有效数字：%q", i+1, strings.TrimSpace(f[idx.e]))
		}
		n, err := parseCoord(f[idx.n])
		if err != nil {
			return nil, fmt.Errorf("第 %d 行北坐标不是有效数字：%q", i+1, strings.TrimSpace(f[idx.n]))
		}
		z, err := parseCoord(f[idx.z])
		if err != nil {
			return nil, fmt.Errorf("第 %d 行高程不是有效数字：%q", i+1, strings.TrimSpace(f[idx.z]))
		}
		p := calc.SurfacePoint{No: strings.TrimSpace(f[idx.no]), E: e, N: n, Z: z}
		if idx.code >= 0 && idx.code < len(f) {
			p.Code = strings.TrimSpace(f[idx.code])
		}
		res.Points = append(res.Points, p)
	}
	if len(res.Points) == 0 {
		return nil, fmt.Errorf("表头之后没有有效数据行")
	}
	return res, nil
}

// resolveColumns 把表头映射成列下标。
func resolveColumns(header []string, mapping *ColumnMapping) (csvIndex, error) {
	norm := make([]string, len(header))
	pos := make(map[string]int, len(header))
	for i, h := range header {
		norm[i] = normalizeHeader(h)
		if norm[i] == "" {
			continue
		}
		if _, dup := pos[norm[i]]; dup {
			return csvIndex{}, fmt.Errorf("表头有重复列：%q", strings.TrimSpace(h))
		}
		pos[norm[i]] = i
	}

	idx := csvIndex{no: -1, code: -1, e: -1, n: -1, z: -1}
	pick := func(field, name string) (int, error) {
		if name == "" {
			return -1, nil
		}
		k := normalizeHeader(name)
		i, ok := pos[k]
		if !ok {
			return -1, fmt.Errorf("%s列 %q 不在表头里（实际表头：%s）", field, name, strings.Join(header, ", "))
		}
		return i, nil
	}

	if mapping != nil && (mapping.No != "" || mapping.E != "" || mapping.N != "" || mapping.Z != "") {
		var err error
		if idx.no, err = pick("点号", mapping.No); err != nil {
			return idx, err
		}
		if idx.code, err = pick("编码", mapping.Code); err != nil {
			return idx, err
		}
		if idx.e, err = pick("东坐标", mapping.E); err != nil {
			return idx, err
		}
		if idx.n, err = pick("北坐标", mapping.N); err != nil {
			return idx, err
		}
		if idx.z, err = pick("高程", mapping.Z); err != nil {
			return idx, err
		}
	} else {
		// 自动识别只认无歧义别名：X/Y 在 CAD 与测量里含义相反，绝不能猜。
		idx.no = findAny(pos, "点号", "no", "pointno", "点号no", "id")
		idx.code = findAny(pos, "编码", "code", "图层", "layer")
		idx.e = findAny(pos, "东坐标", "e", "easting", "east", "y坐标(东)")
		idx.n = findAny(pos, "北坐标", "n", "northing", "north", "x坐标(北)")
		idx.z = findAny(pos, "高程", "z", "h", "elevation", "height")
	}

	missing := make([]string, 0, 4)
	if idx.no < 0 {
		missing = append(missing, "点号")
	}
	if idx.e < 0 {
		missing = append(missing, "东坐标")
	}
	if idx.n < 0 {
		missing = append(missing, "北坐标")
	}
	if idx.z < 0 {
		missing = append(missing, "高程")
	}
	if len(missing) > 0 {
		return idx, fmt.Errorf("表头缺少 %s 列（实际表头：%s）；"+
			"若表头是 X/Y，请显式指定映射：X 是东坐标则 mapping.e=X，X 是北坐标则 mapping.n=X",
			strings.Join(missing, "、"), strings.Join(header, ", "))
	}
	return idx, nil
}

// normalizeHeader 表头归一：去引号/BOM/首尾空白，转小写，去掉所有空白与下划线。
func normalizeHeader(s string) string {
	s = strings.TrimSpace(strings.TrimPrefix(s, "\uFEFF"))
	s = strings.Trim(s, `"'`)
	s = strings.ToLower(s)
	repl := strings.NewReplacer(" ", "", "\t", "", "_", "", "　", "")
	return repl.Replace(s)
}

func findAny(pos map[string]int, names ...string) int {
	for _, n := range names {
		if i, ok := pos[normalizeHeader(n)]; ok {
			return i
		}
	}
	return -1
}

// parseCoord 解析坐标：拒绝 NaN/Inf（它们能通过 ParseFloat，却会让后续构网整段崩掉）。
func parseCoord(s string) (float64, error) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0, err
	}
	if v != v || v > 1e308 || v < -1e308 {
		return 0, fmt.Errorf("不是有限数值")
	}
	return v, nil
}

func maxInt(v ...int) int {
	m := 0
	for _, x := range v {
		if x > m {
			m = x
		}
	}
	return m
}
