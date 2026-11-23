package geom

import (
	"encoding/binary"
	"math"
	"testing"
)

func sampleMesh() TriMesh {
	return TriMesh{
		Vertices: [][3]float64{
			{100, 200, 10},
			{110, 200, 11},
			{110, 210, 12},
			{100, 210, 13},
		},
		Faces: [][3]uint32{{0, 1, 2}, {0, 2, 3}},
	}
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	in := sampleMesh()
	raw, err := EncodeTin(in, 7)
	if err != nil {
		t.Fatalf("编码失败：%v", err)
	}
	if len(raw) != TinHeaderSize+4*24+2*12 {
		t.Fatalf("字节数不符：%d", len(raw))
	}

	out, h, err := DecodeTin(raw)
	if err != nil {
		t.Fatalf("解码失败：%v", err)
	}
	if h.ChunkNo != 7 || h.VertexCount != 4 || h.FaceCount != 2 {
		t.Fatalf("头部字段不对：%+v", h)
	}
	if h.HasFlag(TinFlagHasHole) || h.Flags != 0 {
		t.Fatalf("默认 flags 应为 0，实得 %d", h.Flags)
	}
	if h.MinX != 100 || h.MinY != 200 || h.MinZ != 10 || h.MaxZ != 13 {
		t.Fatalf("包围盒写入不对：%+v", h)
	}
	if len(out.Vertices) != len(in.Vertices) || len(out.Faces) != len(in.Faces) {
		t.Fatalf("数量不一致：%d/%d", len(out.Vertices), len(out.Faces))
	}
	for i := range in.Vertices {
		for k := 0; k < 3; k++ {
			if out.Vertices[i][k] != in.Vertices[i][k] {
				t.Fatalf("顶点 %d[%d] 不一致：%v vs %v", i, k, out.Vertices[i][k], in.Vertices[i][k])
			}
		}
	}
	for i := range in.Faces {
		if out.Faces[i] != in.Faces[i] {
			t.Fatalf("面 %d 不一致：%v vs %v", i, out.Faces[i], in.Faces[i])
		}
	}
}

func TestDecodeRejectsCorruption(t *testing.T) {
	raw, err := EncodeTin(sampleMesh(), 0)
	if err != nil {
		t.Fatal(err)
	}

	// 改一个顶点字节 → CRC 不符
	bad := append([]byte(nil), raw...)
	bad[TinHeaderSize+3] ^= 0xFF
	if _, _, err := DecodeTin(bad); err == nil {
		t.Fatal("CRC 损坏应报错")
	}

	// 截断
	if _, _, err := DecodeTin(raw[:len(raw)-1]); err == nil {
		t.Fatal("长度不符应报错")
	}

	// magic 不对
	bad2 := append([]byte(nil), raw...)
	copy(bad2[0:7], "XXXXXX\x00")
	if _, _, err := DecodeTin(bad2); err == nil {
		t.Fatal("magic 不符应报错")
	}

	// 版本不支持
	bad3 := append([]byte(nil), raw...)
	binary.LittleEndian.PutUint16(bad3[8:10], 99)
	if _, _, err := DecodeTin(bad3); err == nil {
		t.Fatal("版本不符应报错")
	}
}

func TestEncodeValidatesInput(t *testing.T) {
	if _, err := EncodeTin(TriMesh{}, 0); err == nil {
		t.Fatal("空网格应报错")
	}
	bad := TriMesh{
		Vertices: [][3]float64{{0, 0, 0}},
		Faces:    [][3]uint32{{0, 1, 1}},
	}
	if _, err := EncodeTin(bad, 0); err == nil {
		t.Fatal("索引越界应报错")
	}
}

func TestBounds(t *testing.T) {
	if _, _, ok := (TriMesh{}).Bounds(); ok {
		t.Fatal("空网格不应有包围盒")
	}
	min, max, ok := sampleMesh().Bounds()
	if !ok || min[0] != 100 || max[2] != 13 {
		t.Fatalf("包围盒不对：%v %v %v", min, max, ok)
	}
	if math.IsNaN(min[0]) {
		t.Fatal("不应出现 NaN")
	}
}
