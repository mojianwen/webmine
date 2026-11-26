// task 包的纯函数单测：通知标题/正文的截断。
//
// 没有这一层，截断只能靠"varchar(128)/varchar(500) 的 DDL 兜底"，
// 而 DDL 兜底的表现是 INSERT 报 22001、通知丢失，任务却显示成功。
package task

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestClipRunes(t *testing.T) {
	// 中文按字符截：128 个汉字是 384 字节，按字节截必出半个字。
	long := strings.Repeat("矿", 200)
	got := clipRunes(long, 128)
	if n := utf8.RuneCountInString(got); n != 128 {
		t.Fatalf("应截到 128 个字符，实际 %d", n)
	}
	if !utf8.ValidString(got) {
		t.Fatal("截断后必须仍是合法 UTF-8（半个汉字会让 PG 报 22021）")
	}

	// 不超长时原样返回，不加省略号——省略号本身占一格，128 字符的标题
	// 加上省略号会变成 129 个字符再次超限。
	short := "巷道贯通测量已完成"
	if clipRunes(short, 128) != short {
		t.Fatalf("短文本应原样返回，实际 %q", clipRunes(short, 128))
	}

	if clipRunes("abc", 0) != "" {
		t.Fatal("上限为 0 应返回空串")
	}
	if clipRunes("", 10) != "" {
		t.Fatal("空串应返回空串")
	}
}
