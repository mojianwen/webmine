package geom

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestPointZRoundTrip(t *testing.T) {
	p := PointZ{E: 123.456, N: -789.012, Z: 345.678}
	b := p.MarshalEWKB()

	if len(b) != 29 {
		t.Fatalf("EWKB 应为 29 字节，实得 %d", len(b))
	}
	// 小端标记
	if b[0] != 1 {
		t.Fatalf("byte0 应为 01（小端），实得 %d", b[0])
	}

	var back PointZ
	if err := back.UnmarshalEWKB(b); err != nil {
		t.Fatalf("反序列化失败：%v", err)
	}
	if back != p {
		t.Fatalf("往返不相等：期望 %+v，实得 %+v", p, back)
	}
}

func TestPointZEWKBFormat(t *testing.T) {
	// 手算一个已知值：E=1, N=2, Z=3
	p := PointZ{E: 1, N: 2, Z: 3}
	b := p.MarshalEWKB()

	// 前 5 字节：01 01 00 00 80（小端 type=0x80000001）
	want := []byte{0x01, 0x01, 0x00, 0x00, 0x80}
	if !bytes.Equal(b[:5], want) {
		t.Fatalf("头部应为 % x，实得 % x", want, b[:5])
	}
}

func TestPointZUnmarshalErrors(t *testing.T) {
	// 长度不对
	if err := (&PointZ{}).UnmarshalEWKB([]byte{1, 2, 3}); err == nil {
		t.Error("长度不对应报错")
	}
	// 大端标记
	bad := make([]byte, 29)
	bad[0] = 0 // big-endian
	if err := (&PointZ{}).UnmarshalEWKB(bad); err == nil {
		t.Error("大端应报错（只支持小端）")
	}
	// 类型不对（type=1 是 Point，不是 PointZ）
	wrong := make([]byte, 29)
	wrong[0] = 1
	wrong[1] = 1 // type = 0x00000001
	if err := (&PointZ{}).UnmarshalEWKB(wrong); err == nil {
		t.Error("非 PointZ 类型应报错")
	}
}

func TestPointZValueScan(t *testing.T) {
	p := PointZ{E: 10, N: 20, Z: 30}
	// Value 返回 WKT 字符串（PostGIS geometry_in 只认 WKT/hex-EWKB 文本）
	v, err := p.Value()
	if err != nil {
		t.Fatalf("Value 失败：%v", err)
	}
	s, ok := v.(string)
	if !ok {
		t.Fatalf("Value 应返回 string，实得 %T", v)
	}
	if s != "POINTZ(10 20 30)" {
		t.Fatalf("WKT 应为 POINTZ(10 20 30)，实得 %q", s)
	}

	// Scan 仍从 PostGIS 返回的 binary EWKB 反序列化
	var back PointZ
	if err := back.Scan(p.MarshalEWKB()); err != nil {
		t.Fatalf("Scan 失败：%v", err)
	}
	if back != p {
		t.Fatalf("Value/Scan 往返不相等：%+v vs %+v", p, back)
	}

	// Scan nil → 零值
	if err := back.Scan(nil); err != nil {
		t.Fatalf("Scan(nil) 失败：%v", err)
	}
	if back != (PointZ{}) {
		t.Fatalf("Scan(nil) 应为零值，实得 %+v", back)
	}

	// Scan WKT 字符串（部分驱动以文本返回）应能解析
	if err := back.Scan("POINTZ(1 2 3)"); err != nil {
		t.Fatalf("Scan(WKT) 失败：%v", err)
	}
	if back != (PointZ{E: 1, N: 2, Z: 3}) {
		t.Fatalf("Scan(WKT) 应为 {1,2,3}，实得 %+v", back)
	}

	// Scan hex EWKB 文本（PG 实际返回格式）应能解析
	hexEWKB := hex.EncodeToString(PointZ{E: 7, N: 8, Z: 9}.MarshalEWKB())
	if err := back.Scan(hexEWKB); err != nil {
		t.Fatalf("Scan(hex EWKB) 失败：%v", err)
	}
	if back != (PointZ{E: 7, N: 8, Z: 9}) {
		t.Fatalf("Scan(hex EWKB) 应为 {7,8,9}，实得 %+v", back)
	}
}
