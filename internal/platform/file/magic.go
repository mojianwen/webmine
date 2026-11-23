package file

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// checkMagic 按文件头魔数二次校验（7.5.6「防改扩展名」）。
//
// init 时已按扩展名快速失败，这里是第二道：客户端把 a.exe 改名 a.xlsx 时，
// 扩展名过得去，魔数过不去。校验失败按 40006 返回并删除临时文件。
func checkMagic(path, ext string) error {
	f, err := os.Open(path)
	if err != nil {
		return errs.New(errs.CodeStorageUnavail, "读取临时文件失败").Wrap(err)
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, 512)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return errs.New(errs.CodeStorageUnavail, "读取文件头失败").Wrap(err)
	}
	head = head[:n]

	ok := true
	var want string
	switch ext {
	case ".xlsx":
		want = "PK\\x03\\x04"
		ok = bytes.HasPrefix(head, []byte{'P', 'K', 0x03, 0x04})
	case ".pdf":
		want = "%PDF"
		ok = bytes.HasPrefix(head, []byte("%PDF"))
	case ".png":
		want = "\\x89PNG"
		ok = bytes.HasPrefix(head, []byte{0x89, 'P', 'N', 'G'})
	case ".jpg", ".jpeg":
		want = "\\xFF\\xD8\\xFF"
		ok = len(head) >= 3 && head[0] == 0xFF && head[1] == 0xD8 && head[2] == 0xFF
	case ".glb":
		want = "glTF"
		ok = bytes.HasPrefix(head, []byte("glTF"))
	case ".gltf":
		want = "{"
		trimmed := bytes.TrimLeft(head, " \r\n\t")
		ok = len(trimmed) > 0 && trimmed[0] == '{'
	case ".wmb":
		want = "WMB1"
		ok = bytes.HasPrefix(head, []byte("WMB1"))
	case ".wmtin":
		want = "WMTIN1"
		ok = bytes.HasPrefix(head, []byte("WMTIN1"))
	case ".dxf", ".dat", ".txt":
		// DXF 是 ASCII 组码文本（AutoCAD 2018 及以下），二进制 DXF 在 7.5.6 已被排除
		want = "文本（ASCII 组码）"
		ok = isTextLike(head)
	default:
		return nil // 未列入白名单的类型不猜
	}
	if !ok {
		return errs.New(errs.CodeImportUnsup,
			fmt.Sprintf("文件内容与扩展名 %s 不符（应为 %s），已拒绝并清理", ext, want))
	}
	return nil
}

// isTextLike 判断前 512 字节是否都是可打印字符/常见空白。
func isTextLike(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	for _, c := range b {
		switch {
		case c == '\r' || c == '\n' || c == '\t':
		case c >= 0x20 && c <= 0x7E:
		case c >= 0x80: // 中文等非 ASCII 仍可能是合法文本
		default:
			return false
		}
	}
	return true
}

func hmacSHA256(key, msg []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(msg)
	return m.Sum(nil)
}

func hmacEqual(a, b []byte) bool { return hmac.Equal(a, b) }
