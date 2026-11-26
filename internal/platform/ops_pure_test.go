// M7-2 纯函数单测：参数值校验、时间窗、分页、分组、只读键。
//
// 这些函数不含 SQL，却决定了"用户看到的报错对不对"：
// 参数值校验错了，运维把阈值填成字符串也不会被拦，系统静默用默认值跑半年。
package platform

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

func codeOfErr(err error) int {
	if err == nil {
		return 0
	}
	if e, ok := err.(*errs.Error); ok {
		return e.Code
	}
	return -1
}

func TestNormalizeSettingValue(t *testing.T) {
	cases := []struct {
		name      string
		valueType string
		raw       string
		wantErr   bool
	}{
		{"数值正常", "number", `50000`, false},
		{"数值带小数", "number", `97.5`, false},
		{"数值拒绝字符串", "number", `"50000"`, true},
		{"布尔正常", "boolean", `true`, false},
		{"布尔拒绝字符串", "boolean", `"true"`, true},
		{"文本正常", "string", `"min_curvature"`, false},
		{"文本拒绝数字", "string", `1.0`, true},
		{"json 任意对象", "json", `{"a":1}`, false},
		{"空值拒绝", "number", ``, true},
		{"null 拒绝", "string", `null`, true},
		{"非法 JSON", "json", `{a:1}`, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := normalizeSettingValue(c.valueType, json.RawMessage(c.raw))
			if c.wantErr && err == nil {
				t.Fatalf("期望被拒，实际通过：type=%s raw=%s", c.valueType, c.raw)
			}
			if !c.wantErr && err != nil {
				t.Fatalf("期望通过，实际被拒：%v", err)
			}
			if c.wantErr && codeOfErr(err) != errs.CodeBadParam {
				t.Fatalf("拒绝时应用 10001，实际 %d", codeOfErr(err))
			}
		})
	}
}

func TestNormalizeAuditWindow(t *testing.T) {
	now := time.Now()

	// 都不传 → 最近 7 天。
	from, to, err := normalizeAuditWindow(time.Time{}, time.Time{})
	if err != nil {
		t.Fatalf("缺省窗口不该报错：%v", err)
	}
	if d := to.Sub(from); d < 6*24*time.Hour || d > 8*24*time.Hour {
		t.Fatalf("缺省窗口应约 7 天，实际 %v", d)
	}

	// 只传 to → from 自动推到 to-7d。
	from, to, err = normalizeAuditWindow(time.Time{}, now)
	if err != nil {
		t.Fatalf("只传结束时间不该报错：%v", err)
	}
	if d := to.Sub(from); d < 6*24*time.Hour || d > 8*24*time.Hour {
		t.Fatalf("只传 to 时窗口应约 7 天，实际 %v", d)
	}

	// 超过 366 天 → 拒绝（分区表不能无限扫）。
	_, _, err = normalizeAuditWindow(now.AddDate(-2, 0, 0), now)
	if codeOfErr(err) != errs.CodeBadParam {
		t.Fatalf("超长窗口应报 10001，实际 %v", err)
	}
	if !strings.Contains(err.Error(), "366") {
		t.Fatalf("报错要点明上限，实际：%v", err)
	}

	// from >= to → 拒绝。
	_, _, err = normalizeAuditWindow(now, now.Add(-time.Hour))
	if codeOfErr(err) != errs.CodeBadParam {
		t.Fatalf("倒置区间应报 10001，实际 %v", err)
	}

	// 恰好 366 天应放行（边界不能多关一天）。
	_, _, err = normalizeAuditWindow(now.AddDate(0, 0, -366), now)
	if err != nil {
		t.Fatalf("366 天应放行：%v", err)
	}
}

func TestNormalizePage(t *testing.T) {
	cases := []struct{ page, size, wantPage, wantSize int }{
		{0, 0, 1, 20},
		{-3, -1, 1, 20},
		{2, 50, 2, 50},
		{1, 500, 1, 200},
	}
	for _, c := range cases {
		p, s := normalizePage(c.page, c.size)
		if p != c.wantPage || s != c.wantSize {
			t.Fatalf("normalizePage(%d,%d) = (%d,%d)，期望 (%d,%d)",
				c.page, c.size, p, s, c.wantPage, c.wantSize)
		}
	}
}

func TestSettingGroups(t *testing.T) {
	cases := map[string]string{
		"geo.maxImportRows":      "geo",
		"db.schema_version":      "db",
		"survey.slopeMaxPercent": "survey",
		"noDotKey":               "其他",
		".leadingDot":            "其他",
	}
	for key, want := range cases {
		if got := groupOf(key); got != want {
			t.Fatalf("groupOf(%q) = %q，期望 %q", key, got, want)
		}
	}
	if groupLabel("geo") != "地质数据" {
		t.Fatalf("geo 的中文名应为地质数据，实际 %q", groupLabel("geo"))
	}
	// 未知前缀回落前缀本身，不能一律塞"其他"。
	if groupLabel("brandnew") != "brandnew" {
		t.Fatalf("未知前缀应回落前缀本身，实际 %q", groupLabel("brandnew"))
	}
}

func TestReadOnlySettings(t *testing.T) {
	// 这两个键改了会让系统自证不一致，必须恒为只读。
	for _, k := range []string{"db.schema_version", "app.version"} {
		if keyEditable(k) {
			t.Fatalf("%s 必须只读", k)
		}
		if _, ok := readOnlySettings[k]; !ok {
			t.Fatalf("%s 缺不可改的原因说明（错误提示要能讲清为什么）", k)
		}
	}
	if !keyEditable("geo.maxImportRows") {
		t.Fatal("普通参数应可编辑")
	}
}

func TestAuditCondScope(t *testing.T) {
	q := AuditQuery{From: time.Now().Add(-time.Hour), To: time.Now()}

	// 管理员不指定矿山：不得出现任何 mine_id 限制（否则看不到平台级记录）。
	where, _ := auditCond(auditScope{all: true}, q)
	if strings.Contains(where, "a.mine_id") {
		t.Fatalf("管理员全租户查询不该带 mine_id 条件：%s", where)
	}

	// 非管理员：必须落到 IN 列表。
	where, args := auditCond(auditScope{mineIDs: []int64{2, 3}}, q)
	if !strings.Contains(where, "a.mine_id IN (?,?)") {
		t.Fatalf("非管理员应按矿山集合收窄：%s", where)
	}
	if len(args) != 4 { // from, to, 2, 3
		t.Fatalf("参数个数应为 4，实际 %d：%v", len(args), args)
	}

	// 无任何可见矿山：条件必须是 false，返回空集而不是全量。
	where, _ = auditCond(auditScope{}, q)
	if !strings.Contains(where, "false") {
		t.Fatalf("无可见矿山时必须返回空集：%s", where)
	}

	// 动作按前缀匹配（用户常常只输"user"）。
	where, args = auditCond(auditScope{all: true}, AuditQuery{
		From: q.From, To: q.To, Action: "user",
	})
	if !strings.Contains(where, "a.action LIKE ?") {
		t.Fatalf("动作应走 LIKE 前缀匹配：%s", where)
	}
	if args[len(args)-1] != "user%" {
		t.Fatalf("LIKE 值应为 user%%，实际 %v", args[len(args)-1])
	}
}
