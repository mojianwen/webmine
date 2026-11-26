// M7-1 纯函数单测：档位反解与入参校验。
//
// 用内部测试包（package platform）而不是 platform_test：
// 被测的 packagesOf / checkPassword 都不导出，它们是"只在服务层内部成立"的规则，
// 导出只会让别的模块以为可以复用。
package platform

import (
	"strings"
	"testing"
)

// permCodesFor 造一套像 seed 展开出来的码（每包 2 个 :read 基码，C 档 5 动作）。
func permCodesFor(pkg string, actions ...string) []string {
	bases := []string{"hole", "sample"}
	out := make([]string, 0, len(bases)*len(actions))
	for _, b := range bases {
		for _, a := range actions {
			out = append(out, pkg+":"+b+":"+a)
		}
	}
	return out
}

func pkgOf(t *testing.T, pkgs []PkgView, pkg string) PkgView {
	t.Helper()
	for _, p := range pkgs {
		if p.Pkg == pkg {
			return p
		}
	}
	t.Fatalf("能力包 %s 不存在", pkg)
	return PkgView{}
}

func TestPackagesOfLevels(t *testing.T) {
	// 真实场景里 byPkg 来自 SELECT DISTINCT perm_code，含该包所有动作码；
	// 只放 read 进去会造出"editSet 为空 → 全判成只读"的假象。
	all := permCodesFor("geo", "read", "create", "update", "delete", "run", "approve")
	byPkg := groupByPkg(all)

	cases := []struct {
		name string
		held []string
		want string
	}{
		{"全动作 → 可编辑", permCodesFor("geo", "read", "create", "update", "delete", "run"), "C"},
		{"只读 → 只读", permCodesFor("geo", "read"), "R"},
		{"只读+审批 → 可审批", permCodesFor("geo", "read", "approve"), "A"},
		{"空 → 无权限", nil, "none"},
		// 只有 update 没有 read 也要判成"可编辑"：这种组合是人工改出来的，
		// 判成"无权限"会让人以为权限没生效，实际它能改数据。
		{"只有 update → 可编辑", []string{"geo:hole:update"}, "C"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// 能力包代号是 B（geo 是权限码前缀），不是 geo
			got := pkgOf(t, packagesOf(c.held, byPkg), "B")
			if got.Level != c.want {
				t.Fatalf("档位应为 %s，实际 %s（held=%v）", c.want, got.Level, c.held)
			}
		})
	}
}

// TestPackagesOfExtra 跨档位特权必须落进 extra，而不是被悄悄算成"可编辑"。
//
// 现实里的例子：R-SUR 的 F 包是 C 档，另外由 0026 单独授了 output:drawing:export。
// 如果 extra 不显示，界面上"可编辑"三个字会让人以为它有出报表的权限（其实没有）。
func TestPackagesOfExtra(t *testing.T) {
	all := append(permCodesFor("output", "read", "create", "update", "delete", "run"),
		"output:drawing:export", "output:report:export")
	byPkg := groupByPkg(all)

	held := append(permCodesFor("output", "read", "create", "update", "delete", "run"),
		"output:drawing:export")
	got := pkgOf(t, packagesOf(held, byPkg), "F")
	if got.Level != "C" {
		t.Fatalf("F 包应为可编辑，实际 %s", got.Level)
	}
	if len(got.Extra) != 1 || got.Extra[0] != "output:drawing:export" {
		t.Fatalf("extra 应只有 output:drawing:export，实际 %v", got.Extra)
	}
	// 没授的 export 不能出现在 held 里
	for _, c := range got.Held {
		if c == "output:report:export" {
			t.Fatal("未授予的 output:report:export 不应出现在 held")
		}
	}
}

func TestPackagesOfEmptyPackage(t *testing.T) {
	// 库里某个包一条码都没有（比如砍掉整个模块）时，矩阵行仍要在，只是全空。
	got := packagesOf(nil, groupByPkg(nil))
	if len(got) != len(pkgMetas) {
		t.Fatalf("应返回 %d 个能力包，实际 %d 个", len(pkgMetas), len(got))
	}
	for _, p := range got {
		if p.Level != "none" {
			t.Fatalf("%s 包应为 none，实际 %s", p.Pkg, p.Level)
		}
		if p.Codes == nil || p.Extra == nil || p.Held == nil {
			t.Fatalf("%s 包的三个切片必须非 nil（前端会直接遍历）", p.Pkg)
		}
	}
}

func TestCheckPassword(t *testing.T) {
	// 密码策略是 10 位（设计 10.4.2 / auth.passwordMinLen），这里必须一致：
	// 两处不一致会出现"建账号能过、改密码被拒"。
	if err := checkPassword(strings.Repeat("a", passwordMinLen-1), ""); err == nil {
		t.Fatal("9 位密码应被拒")
	}
	if err := checkPassword(strings.Repeat("a", passwordMinLen), ""); err != nil {
		t.Fatalf("10 位密码应通过：%v", err)
	}
	if err := checkPassword("qa_geo12345", "qa_geo12345"); err == nil {
		t.Fatal("密码与用户名相同应被拒")
	}
	// 大小写不同也算相同：QA_GEO12345 与 qa_geo12345 在登录时不区分大小写的是用户名，
	// 密码区分，但"密码=用户名"这种组合本身就该拒，不因大小写放过。
	if err := checkPassword("QA_GEO12345", "qa_geo12345"); err == nil {
		t.Fatal("密码与用户名仅大小写不同也应被拒")
	}
}

func TestUsernamePattern(t *testing.T) {
	ok := []string{"qa_geo", "zhang.san", "li-4", "abc", "A1234567890"}
	bad := []string{"", "ab", "张 三", "zhang san", "_abc", "-abc", "zhang@corp"}
	for _, s := range ok {
		if !usernamePattern.MatchString(s) {
			t.Fatalf("应接受用户名 %q", s)
		}
	}
	for _, s := range bad {
		if usernamePattern.MatchString(s) {
			t.Fatalf("应拒绝用户名 %q", s)
		}
	}
}
