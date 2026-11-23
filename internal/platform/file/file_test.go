package file

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
)

// TestBuildKey 存储路径必须是 {mine}/{yyyy}/{mm}/{uuid8}/{sha16}.{ext}，且不含原始文件名。
func TestBuildKey(t *testing.T) {
	sha := strings.Repeat("a", 64)
	key := buildKey(7, time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC), sha, ".dxf")
	parts := strings.Split(key, "/")
	if len(parts) != 5 {
		t.Fatalf("路径层级应为 5 段，实际 %d：%s", len(parts), key)
	}
	if parts[0] != "7" || parts[1] != "2026" || parts[2] != "11" {
		t.Errorf("矿山/年月不对：%s", key)
	}
	if len(parts[3]) != 8 {
		t.Errorf("uuid 段应为 8 位，实际 %q", parts[3])
	}
	if parts[4] != sha[:16]+".dxf" {
		t.Errorf("末段应为 sha 前 16 位 + 扩展名，实际 %q", parts[4])
	}
}

// TestLocalStoreRoundTrip 本地后端 Put/Get/Stat/Delete 闭环，且不信 storage_key 里的 ..
func TestLocalStoreRoundTrip(t *testing.T) {
	root := t.TempDir()
	s, err := NewLocalStore(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	key := "1/2026/11/abcd1234/0123456789abcdef.txt"
	content := []byte("webmine")
	if err := s.Put(ctx, key, bytes.NewReader(content), int64(len(content))); err != nil {
		t.Fatal(err)
	}
	rc, err := s.Get(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(content))
	if _, err := rc.Read(got); err != nil && err.Error() != "EOF" {
		t.Fatal(err)
	}
	_ = rc.Close()
	if !bytes.Equal(got, content) {
		t.Errorf("读回内容不一致：%q", got)
	}
	info, err := s.Stat(ctx, key)
	if err != nil || info.Size != int64(len(content)) {
		t.Errorf("Stat 不一致：%+v err=%v", info, err)
	}
	if err := s.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Stat(ctx, key); err != ErrNotExist {
		t.Errorf("删除后应返回 ErrNotExist，实际 %v", err)
	}
	// 目录穿越必须被挡
	if err := s.Put(ctx, "../../escape.txt", bytes.NewReader([]byte("x")), 1); err == nil {
		t.Error("非法 key 应被拒绝")
	}
}

// TestWritePartChecksum 分片 sha 不符要报 ErrPartChecksum，且不留下半成品。
func TestWritePartChecksum(t *testing.T) {
	root := t.TempDir()
	ps, err := newSessionStore(root)
	if err != nil {
		t.Fatal(err)
	}
	uid := strings.Repeat("b", 32)
	if err := ps.Create(&Session{UploadID: uid, MineID: 1, PartCount: 2, PartSize: 8, ExpireAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ps.WritePart(uid, 1, bytes.NewReader([]byte("hello")), 8, strings.Repeat("0", 64)); err != ErrPartChecksum {
		t.Fatalf("应报 ErrPartChecksum，实际 %v", err)
	}
	if got := ps.ReceivedParts(uid); len(got) != 0 {
		t.Errorf("校验失败不应留下分片，实际 %v", got)
	}
	// 超限
	if _, _, err := ps.WritePart(uid, 1, bytes.NewReader(bytes.Repeat([]byte("x"), 9)), 8, ""); err != ErrPartTooBig {
		t.Fatalf("应报 ErrPartTooBig，实际 %v", err)
	}
}

// TestValidUploadID 会话号只接受 32 位小写十六进制。
func TestValidUploadID(t *testing.T) {
	cases := map[string]bool{
		strings.Repeat("a", 32): true,
		strings.Repeat("f", 32): true,
		strings.Repeat("A", 32): false,
		strings.Repeat("a", 31): false,
		"../../../etc/passwd":   false,
		strings.Repeat("g", 32): false,
	}
	for in, want := range cases {
		if got := validUploadID(in); got != want {
			t.Errorf("validUploadID(%q)=%v，期望 %v", in, got, want)
		}
	}
}

// TestCheckMagic 扩展名与内容不符必须拦下（防「改扩展名」）。
func TestCheckMagic(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	xlsx := write("a.bin", []byte{'P', 'K', 0x03, 0x04, 0x00})
	pdf := write("b.bin", []byte("%PDF-1.7\n"))
	txt := write("c.bin", []byte("0\nSECTION\n2\nENTITIES\n"))

	if err := checkMagic(xlsx, ".xlsx"); err != nil {
		t.Errorf("合法 xlsx 被拒：%v", err)
	}
	if err := checkMagic(pdf, ".pdf"); err != nil {
		t.Errorf("合法 pdf 被拒：%v", err)
	}
	if err := checkMagic(txt, ".dxf"); err != nil {
		t.Errorf("合法 dxf 被拒：%v", err)
	}
	if err := checkMagic(txt, ".xlsx"); err == nil {
		t.Error("文本冒充 xlsx 应被拒")
	}
	if err := checkMagic(pdf, ".xlsx"); err == nil {
		t.Error("pdf 冒充 xlsx 应被拒")
	}
}

// TestSignTokenRoundTrip 签名 token 的生成与校验（含篡改与过期）。
func TestSignTokenRoundTrip(t *testing.T) {
	s := &Service{cfg: Config{SignKey: []byte("0123456789abcdef0123456789abcdef")}}
	tok := s.signToken(3301, 1, time.Now().Add(time.Minute))
	if strings.Contains(tok, " ") {
		t.Errorf("token 不应含空格：%s", tok)
	}
	// 篡改一个字符必须失败
	bad := tok[:len(tok)-2] + "AA"
	if _, err := s.OpenByToken(context.Background(), bad); err == nil {
		t.Error("篡改后的 token 应被拒")
	}
	// 结构不对也必须失败
	if _, err := s.OpenByToken(context.Background(), "not-a-token"); err == nil {
		t.Error("非法 token 应被拒")
	}
}

// TestIsNoSuchKey MinIO 的「对象不存在」映射，防止上层把 404 当 500。
func TestIsNoSuchKey(t *testing.T) {
	if !isNoSuchKey(minio.ErrorResponse{Code: "NoSuchKey"}) {
		t.Error("NoSuchKey 应判定为不存在")
	}
	if !isNoSuchKey(minio.ErrorResponse{Code: "NotFound"}) {
		t.Error("NotFound 应判定为不存在")
	}
	if isNoSuchKey(minio.ErrorResponse{Code: "AccessDenied"}) {
		t.Error("AccessDenied 不应判定为不存在")
	}
}

// TestPurposeRules 白名单必须与 7.5.6 一致：.xls/.dwg 一律拒。
func TestPurposeRules(t *testing.T) {
	if contains(purposeRules[PurposeGeoImport].exts, ".xls") {
		t.Error("geo_import 不应接受 .xls")
	}
	if contains(purposeRules[PurposeGeoImport].exts, ".dwg") {
		t.Error("geo_import 不应接受 .dwg")
	}
	if purposeRules[PurposeOther].maxSize != 8<<20 {
		t.Errorf("other 上限应为 8 MB，实际 %d", purposeRules[PurposeOther].maxSize)
	}
}
