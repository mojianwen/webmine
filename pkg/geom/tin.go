// tin.go WMTIN1 三角网分块二进制编解码（M4 / F-D01）。
//
// 依据《webMine 系统概要设计说明书》4.4.3：DTM 不用 PostGIS 的 TIN 类型，
// 而是"分块自定义二进制"——顶点 float64[3] + 面索引 uint32[3] + 头部元信息，
// 每块独立可解，读取时按块粒度流式处理。构网在库里（ST_DelaunayTriangles），
// 本包只负责把结果按块序列化/反序列化，不做任何几何运算。
//
// 与设计文档的一处必要偏离（头长度）：
//
//	设计写"Header (32B)"，但同段列出的字段实际是 7+2+2+4+4+8+8+8+8 = 51 字节，
//	32 字节装不下。照抄会在实现时被迫"悄悄改字段"或"截断 minZ/maxZ"。
//	本实现定版为 **64 字节定长头**（多出 13 字节正好放下 chunkNo 与 CRC32），
//	并把布局写死在这里；解码端严格校验 magic/版本/长度/CRC，不做"尽量读"的容错。
//
// 头部布局（小端）：
//
//	 0.. 7  magic "WMTIN1\0"（7 字节）+ 1 字节保留（0）
//	 8.. 9  version u16（当前 1）
//	10..11  flags u16（位 0 = 含空洞；其余保留）
//	12..15  vertexCount u32
//	16..19  faceCount u32
//	20..27  minX f64
//	28..35  minY f64
//	36..43  minZ f64
//	44..51  maxZ f64
//	52..55  chunkNo u32（同一 DTM 内的块序号，便于日志定位）
//	56..59  crc32 u32（对"顶点区 + 面区"计算，IEEE 多项式）
//	60..63  reserved（0）
//
// 顶点区：vertexCount × 3 × f64，顺序 (E, N, Z)。
// 面区：  faceCount × 3 × u32，顶点索引，逆时针为正面。
package geom

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math"
	"strconv"
	"strings"
)

const (
	// TinMagic WMTIN1 魔数（含结尾 \x00，共 7 字节）。
	TinMagic = "WMTIN1\x00"
	// TinVersion 当前格式版本。
	TinVersion uint16 = 1
	// TinHeaderSize 定长头字节数（见文件头布局说明）。
	TinHeaderSize = 64
	// TinFlagHasHole flags 位 0：该块覆盖范围内存在无三角面区域。
	TinFlagHasHole uint16 = 1 << 0
)

// TriMesh 三角网（顶点 + 面索引）。
//
// 顶点用 [3]float64 而不是单独的结构体，是为了和 WMTIN1 的行布局一一对应，
// 序列化时不需要再做字段展开，也避免 24 字节结构体被填充成 32 字节。
type TriMesh struct {
	Vertices [][3]float64 `json:"vertices"`
	Faces    [][3]uint32  `json:"faces"`
}

// TinHeader 解码后的头信息（编码时由 TriMesh 推导，不单独传入）。
type TinHeader struct {
	Version     uint16
	Flags       uint16
	VertexCount uint32
	FaceCount   uint32
	MinX        float64
	MinY        float64
	MinZ        float64
	MaxZ        float64
	ChunkNo     uint32
	CRC32       uint32
}

// Bounds 计算顶点包围盒。空网格返回 ok=false。
func (m TriMesh) Bounds() (min, max [3]float64, ok bool) {
	if len(m.Vertices) == 0 {
		return min, max, false
	}
	min, max = m.Vertices[0], m.Vertices[0]
	for _, v := range m.Vertices[1:] {
		for i := 0; i < 3; i++ {
			if v[i] < min[i] {
				min[i] = v[i]
			}
			if v[i] > max[i] {
				max[i] = v[i]
			}
		}
	}
	return min, max, true
}

// EncodeTin 把网格编码为 WMTIN1 字节流。
//
// 只做结构校验（索引越界、数量溢出 uint32），不校验几何合法性——
// 退化三角形在构网阶段已被丢弃，这里再判一次只会让错误来源变模糊。
func EncodeTin(m TriMesh, chunkNo uint32) ([]byte, error) {
	if len(m.Vertices) == 0 || len(m.Faces) == 0 {
		return nil, fmt.Errorf("geom: 空网格不能编码（顶点 %d、面 %d）", len(m.Vertices), len(m.Faces))
	}
	if uint64(len(m.Vertices)) > math.MaxUint32 || uint64(len(m.Faces)) > math.MaxUint32 {
		return nil, fmt.Errorf("geom: 网格规模超出 WMTIN1 上限（顶点 %d、面 %d）", len(m.Vertices), len(m.Faces))
	}
	nv := uint32(len(m.Vertices))
	for i, f := range m.Faces {
		if f[0] >= nv || f[1] >= nv || f[2] >= nv {
			return nil, fmt.Errorf("geom: 第 %d 个面索引越界（%d,%d,%d 共 %d 个顶点）", i, f[0], f[1], f[2], nv)
		}
	}

	payload := make([]byte, 0, len(m.Vertices)*24+len(m.Faces)*12)
	payload = append(payload, make([]byte, len(m.Vertices)*24)...)
	for i, v := range m.Vertices {
		off := i * 24
		binary.LittleEndian.PutUint64(payload[off:], math.Float64bits(v[0]))
		binary.LittleEndian.PutUint64(payload[off+8:], math.Float64bits(v[1]))
		binary.LittleEndian.PutUint64(payload[off+16:], math.Float64bits(v[2]))
	}
	faceOff := len(payload)
	payload = append(payload, make([]byte, len(m.Faces)*12)...)
	for i, f := range m.Faces {
		off := faceOff + i*12
		binary.LittleEndian.PutUint32(payload[off:], f[0])
		binary.LittleEndian.PutUint32(payload[off+4:], f[1])
		binary.LittleEndian.PutUint32(payload[off+8:], f[2])
	}

	min, max, _ := m.Bounds()

	out := make([]byte, TinHeaderSize, TinHeaderSize+len(payload))
	copy(out[0:8], TinMagic)
	out[7] = 0
	binary.LittleEndian.PutUint16(out[8:10], TinVersion)
	binary.LittleEndian.PutUint16(out[10:12], 0)
	binary.LittleEndian.PutUint32(out[12:16], nv)
	binary.LittleEndian.PutUint32(out[16:20], uint32(len(m.Faces)))
	binary.LittleEndian.PutUint64(out[20:28], math.Float64bits(min[0]))
	binary.LittleEndian.PutUint64(out[28:36], math.Float64bits(min[1]))
	binary.LittleEndian.PutUint64(out[36:44], math.Float64bits(min[2]))
	binary.LittleEndian.PutUint64(out[44:52], math.Float64bits(max[2]))
	binary.LittleEndian.PutUint32(out[52:56], chunkNo)
	binary.LittleEndian.PutUint32(out[56:60], crc32.ChecksumIEEE(payload))

	return append(out, payload...), nil
}

// DecodeTin 解码 WMTIN1 字节流。
//
// 严格校验：magic、版本、长度、CRC、面索引范围。任何一项不符都返回错误，
// 不做"跳过坏块继续渲染"——半张地形比没有地形更容易误导人。
func DecodeTin(b []byte) (TriMesh, TinHeader, error) {
	var h TinHeader
	var m TriMesh
	if len(b) < TinHeaderSize {
		return m, h, fmt.Errorf("geom: WMTIN1 长度 %d 小于头部 %d", len(b), TinHeaderSize)
	}
	if string(b[0:7]) != TinMagic {
		return m, h, fmt.Errorf("geom: 不是 WMTIN1 数据（magic=%q）", string(b[0:7]))
	}
	h.Version = binary.LittleEndian.Uint16(b[8:10])
	if h.Version != TinVersion {
		return m, h, fmt.Errorf("geom: 不支持的 WMTIN1 版本 %d（本程序支持 %d）", h.Version, TinVersion)
	}
	h.Flags = binary.LittleEndian.Uint16(b[10:12])
	h.VertexCount = binary.LittleEndian.Uint32(b[12:16])
	h.FaceCount = binary.LittleEndian.Uint32(b[16:20])
	h.MinX = math.Float64frombits(binary.LittleEndian.Uint64(b[20:28]))
	h.MinY = math.Float64frombits(binary.LittleEndian.Uint64(b[28:36]))
	h.MinZ = math.Float64frombits(binary.LittleEndian.Uint64(b[36:44]))
	h.MaxZ = math.Float64frombits(binary.LittleEndian.Uint64(b[44:52]))
	h.ChunkNo = binary.LittleEndian.Uint32(b[52:56])
	h.CRC32 = binary.LittleEndian.Uint32(b[56:60])

	want := TinHeaderSize + int(h.VertexCount)*24 + int(h.FaceCount)*12
	if len(b) != want {
		return m, h, fmt.Errorf("geom: WMTIN1 长度不符（头部声明 %d 字节，实得 %d）", want, len(b))
	}
	payload := b[TinHeaderSize:]
	if got := crc32.ChecksumIEEE(payload); got != h.CRC32 {
		return m, h, fmt.Errorf("geom: WMTIN1 校验和不符（期望 %08x，实得 %08x）", h.CRC32, got)
	}

	m.Vertices = make([][3]float64, h.VertexCount)
	for i := range m.Vertices {
		off := i * 24
		m.Vertices[i] = [3]float64{
			math.Float64frombits(binary.LittleEndian.Uint64(payload[off:])),
			math.Float64frombits(binary.LittleEndian.Uint64(payload[off+8:])),
			math.Float64frombits(binary.LittleEndian.Uint64(payload[off+16:])),
		}
	}
	m.Faces = make([][3]uint32, h.FaceCount)
	faceOff := len(m.Vertices) * 24
	for i := range m.Faces {
		off := faceOff + i*12
		f := [3]uint32{
			binary.LittleEndian.Uint32(payload[off:]),
			binary.LittleEndian.Uint32(payload[off+4:]),
			binary.LittleEndian.Uint32(payload[off+8:]),
		}
		if f[0] >= h.VertexCount || f[1] >= h.VertexCount || f[2] >= h.VertexCount {
			return m, h, fmt.Errorf("geom: 第 %d 个面索引越界（顶点数 %d）", i, h.VertexCount)
		}
		m.Faces[i] = f
	}
	return m, h, nil
}

// TinFlag 判断头部标志位（供渲染端决定是否显示"空洞"提示）。
func (h TinHeader) HasFlag(flag uint16) bool { return h.Flags&flag != 0 }

// PolygonZWKT 把顶点环写成 "POLYGON Z ((e n z, ...))"。
//
// 用途：srf_dtm.boundary 是 geometry(PolygonZ,0)，而 Go 侧没有通用的多边形类型。
// 构网边界来自三角网的边环（顶点索引），序列化成 WKT 交给 PostGIS 落库最省事，
// 也避免为"一个只在三处出现的形状"新增一套 EWKB 编解码。
// ring 不需要重复首点，本函数负责闭合。
func PolygonZWKT(verts [][3]float64, ring []uint32) string {
	if len(ring) < 3 {
		return ""
	}
	var b strings.Builder
	b.WriteString("POLYGON Z ((")
	for i, idx := range ring {
		if i > 0 {
			b.WriteString(", ")
		}
		v := verts[idx]
		b.WriteString(strconv.FormatFloat(v[0], 'f', -1, 64))
		b.WriteByte(' ')
		b.WriteString(strconv.FormatFloat(v[1], 'f', -1, 64))
		b.WriteByte(' ')
		b.WriteString(strconv.FormatFloat(v[2], 'f', -1, 64))
	}
	first := verts[ring[0]]
	b.WriteString(", ")
	b.WriteString(strconv.FormatFloat(first[0], 'f', -1, 64))
	b.WriteByte(' ')
	b.WriteString(strconv.FormatFloat(first[1], 'f', -1, 64))
	b.WriteByte(' ')
	b.WriteString(strconv.FormatFloat(first[2], 'f', -1, 64))
	b.WriteString("))")
	return b.String()
}

// Polygon2DWKT 生成无 Z 的矩形 WKT（分块 bbox 用）。
func Polygon2DWKT(minX, minY, maxX, maxY float64) string {
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	return "POLYGON((" + f(minX) + " " + f(minY) + ", " + f(maxX) + " " + f(minY) + ", " +
		f(maxX) + " " + f(maxY) + ", " + f(minX) + " " + f(maxY) + ", " +
		f(minX) + " " + f(minY) + "))"
}
