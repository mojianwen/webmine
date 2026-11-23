// wkb.go EWKB（Extended Well-Known Binary）点编解码。
//
// 依据设计 5.4 表 28：geo_hole.collar 是 geometry(PointZ, 0)——SRID=0、
// 坐标是矿山当前坐标系下的 (E,N,Z)，不参与投影（投影在 M1 的 kernel/coords 完成）。
// 本包只负责 PointZ 的 EWKB 序列化与反序列化，不做任何空间运算（运算下沉 PostGIS）。
//
// EWKB PointZ 结构（小端）：
//
//	byte    1   2   3   4   5     6-13  14-21  22-29
//	内容    01  01  00  00  80    X     Y      Z
//
//	byte0 = 01（小端），byte1~4 = type（PointZ = 0x80000001），
//	其后为 X/Y/Z 三个 float64。SRID=0 表示"不内嵌 SRID"（EWKB 高位 0x20000000 未置位）。
package geom

import (
	"database/sql/driver"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// wkbPointZ 的 type 值（小端四字节里是 01 00 00 80 → 0x80000001）。
const wkbPointZ = uint32(0x80000001)

// PointZ 三维点（矿山当前坐标系下的 E/N/Z，米）。
type PointZ struct {
	E float64 `json:"e"`
	N float64 `json:"n"`
	Z float64 `json:"z"`
}

// MarshalEWKB 序列化为 EWKB PointZ（小端，不含 SRID）。
func (p PointZ) MarshalEWKB() []byte {
	buf := make([]byte, 29)
	buf[0] = 1 // little-endian
	binary.LittleEndian.PutUint32(buf[1:5], wkbPointZ)
	binary.LittleEndian.PutUint64(buf[5:13], math.Float64bits(p.E))
	binary.LittleEndian.PutUint64(buf[13:21], math.Float64bits(p.N))
	binary.LittleEndian.PutUint64(buf[21:29], math.Float64bits(p.Z))
	return buf
}

// UnmarshalEWKB 从 EWKB PointZ 反序列化；不匹配的几何类型返回错误。
func (p *PointZ) UnmarshalEWKB(b []byte) error {
	if len(b) != 29 {
		return fmt.Errorf("geom: EWKB PointZ 应为 29 字节，实得 %d", len(b))
	}
	if b[0] != 1 {
		return fmt.Errorf("geom: 仅支持小端 EWKB（byte0=%d）", b[0])
	}
	if t := binary.LittleEndian.Uint32(b[1:5]); t != wkbPointZ {
		return fmt.Errorf("geom: 期望 PointZ（0x80000001），实得 0x%08x", t)
	}
	p.E = math.Float64frombits(binary.LittleEndian.Uint64(b[5:13]))
	p.N = math.Float64frombits(binary.LittleEndian.Uint64(b[13:21]))
	p.Z = math.Float64frombits(binary.LittleEndian.Uint64(b[21:29]))
	return nil
}

// Value 实现 driver.Valuer：写入数据库时输出 WKT 文本（供 gorm 使用）。
//
// 注意：不能返回 []byte/EWKB——pgx 会把 []byte 当成 bytea 二进制发给 PostGIS，
// 而 PostGIS 的 geometry_in 只接受 WKT 文本或 hex EWKB 文本，会报
// "parse error - invalid geometry (SQLSTATE XX000)"。故这里输出 WKT 最稳妥。
func (p PointZ) Value() (driver.Value, error) {
	return fmt.Sprintf("POINTZ(%s %s %s)", formatCoord(p.E), formatCoord(p.N), formatCoord(p.Z)), nil
}

// formatCoord 把浮点坐标格式化为最短可无损还原的十进制串，避免科学计数法。
func formatCoord(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// Scan 实现 sql.Scanner：从数据库读出 EWKB 并反序列化。
func (p *PointZ) Scan(v any) error {
	switch x := v.(type) {
	case nil:
		*p = PointZ{}
		return nil
	case []byte:
		return p.UnmarshalEWKB(x)
	case string:
		// PG 可能以三种形式返回：binary EWKB([]byte，不经过此分支)、
		// hex EWKB 文本（如 "01010000..."）、WKT 文本（如 "POINTZ(1 2 3)"）。
		// 依次尝试：hex EWKB → WKT。
		if b, err := hex.DecodeString(x); err == nil {
			if err := p.UnmarshalEWKB(b); err == nil {
				return nil
			}
		}
		return p.parseWKT(x)
	default:
		return fmt.Errorf("geom: 无法解析 collar 类型 %T", v)
	}
}

// parseWKT 解析形如 "POINTZ(1 2 3)" / "POINT Z (1 2 3)" 的文本坐标。
func (p *PointZ) parseWKT(s string) error {
	trimmed := strings.TrimSpace(s)
	re := regexp.MustCompile(`(?i)^POINT\s*Z?\s*\(\s*([+-]?[0-9.eE]+)\s+([+-]?[0-9.eE]+)\s+([+-]?[0-9.eE]+)\s*\)$`)
	m := re.FindStringSubmatch(trimmed)
	if m == nil {
		return fmt.Errorf("geom: 无法解析 WKT 文本 %q", s)
	}
	e, err1 := strconv.ParseFloat(m[1], 64)
	n, err2 := strconv.ParseFloat(m[2], 64)
	z, err3 := strconv.ParseFloat(m[3], 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return fmt.Errorf("geom: WKT 坐标解析失败 %q", s)
	}
	p.E, p.N, p.Z = e, n, z
	return nil
}
