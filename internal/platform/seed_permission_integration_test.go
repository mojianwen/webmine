// M1 判据⑥：sys_role_permission 展开后的权限码与设计 3.4.1 的角色—能力包矩阵逐条一致。
//
// 为什么要有这条测试：
//
//	权限矩阵是"看起来对、实际少一条也没人发现"的典型——少一条 update，
//	只有某个角色的某个按钮点了才 403，测试不点就永远绿。
//	0009_seed 里已经踩过一次（旧写法只生成只读权限，整库变只读），
//	所以这里把矩阵写进代码，与库里的实际行做**集合相等**比对。
//
// 运行方式（与迁移测试同一套门控）：
//
//	WEBMINE_TEST_DSN='postgres://user:pass@127.0.0.1:5432/webmine_test?sslmode=disable' \
//	  go test ./internal/platform/ -run TestIntegrationRolePermissionMatrix -v
package platform_test

import (
	"database/sql"
	"sort"
	"strings"
	"testing"
)

// rolePackLevels 设计 3.4.1 的「角色—能力包权限矩阵」，四档：
//
//	C 创建编辑（展开为 read/create/update/delete/run）
//	R 只读（展开为 read）
//	A 审批发布（展开为 read/approve）
//	— 无权限（不生成记录）
//
// 原表按能力包为行、角色为列，这里转成"角色 → 能力包 → 档位"，
// 因为比对时是按角色逐个进行的。
//
// P（平台）不在设计矩阵的 A~F 六行里：平台包由 0009_seed 补充，
// 规则是 R-ADM 可写、其余角色只读——写在这里是为了让"库里多出来的
// platform:* 权限"有明确出处，而不是被当成偏差放过。
var rolePackLevels = map[string]map[string]string{
	"R-GEO":   {"A": "R", "B": "C", "C": "C", "D": "R", "E": "R", "F": "C", "P": "R"},
	"R-SUR":   {"A": "R", "B": "R", "C": "R", "D": "C", "E": "C", "F": "C", "P": "R"},
	"R-CHIEF": {"A": "R", "B": "R", "C": "A", "D": "R", "E": "R", "F": "A", "P": "R"},
	"R-MGR":   {"A": "R", "B": "R", "C": "R", "D": "R", "E": "R", "F": "R", "P": "R"},
	"R-ADM":   {"A": "C", "B": "R", "C": "—", "D": "—", "E": "—", "F": "—", "P": "C"},
	"R-IMP":   {"A": "R", "B": "C", "C": "R", "D": "C", "E": "R", "F": "R", "P": "R"},
}

// packModule 能力包 → 权限码模块前缀（三段式的第一段）。
var packModule = map[string]string{
	"A": "project",
	"B": "geo",
	"C": "res",
	"D": "surface",
	"E": "survey",
	"F": "output",
	"P": "platform",
}

// packBaseCount 每个能力包的 :read 基码条数（设计 3.4.1「一期约 70 条」的分解：
// A7 + B11 + C8 + D3 + E6 + F3 + P9 = 47 个基码，再按档位展开）。
//
// 单独断言条数，是为了抓"整条基码都不见了"：少了基码，按档位展开的期望值
// 也会跟着少，集合比对就成了两边一起错的假绿灯。
//
// P 从 7 变 9 是 0028 补的 platform:notice:read / platform:dict:read：
// 设计 3.4.1 的接口清单里一直有这两个码（API-018/019/020 的权限码列），
// 是 0009 的种子漏了它们——漏的表现是"挂上通知与字典路由即对所有人永久 403"。
var packBaseCount = map[string]int{"A": 7, "B": 11, "C": 8, "D": 3, "E": 6, "F": 3, "P": 9}

// readOnlyBases 天生只有 :read 一档的基码。
//
// 通知（看自己的通知、标已读）与受控词表（岩性/孔别/元素）都不存在
// create/update/delete/run 这些动作，设计 3.4.1 也只给了 :read。
// 若按"档位展开"一视同仁，R-ADM 的 P=C 档会推出 platform:notice:create 这类
// **设计里根本没有的码**，于是比对结果永远是 missing——而缺的那个码不该存在。
var readOnlyBases = map[string]bool{
	"platform:notice:read": true,
	"platform:dict:read":   true,
}

// exclusiveBases 不参与档位展开、必须逐角色显式授权的基码。
//
// platform:audit:read 在 0009 里被写进了 perms(P) 基础只读，于是 P=R 档展开时
// 授给了所有角色——但设计 3.4.1 明确只给 R-ADM / R-CHIEF。0028 把它摘了回来。
// 摘回来之后它就不再是"P 包自动展开"的一部分，只能靠 extraGrants 逐条登记，
// 否则这张对账表会认为"所有角色的 P 包都缺 audit:read"而全线报红。
var exclusiveBases = map[string]bool{
	"platform:audit:read": true,
}

// extraGrants 四档展开表覆盖不到的显式授权，必须逐条在此登记（含出处），
// 相当于"与矩阵的偏差台账"：没登记的多一条就红，登记了却没授也会红。
//
// 来源都是设计 3.4.1 的「权限码清单（按模块分段，节选）」——那份清单按权限码
// 给默认角色，粒度比能力包更细，所以必然有 export / task:create 这类
// 落在 read/create/update/delete/run 之外的码。
var extraGrants = map[string]map[string]string{
	// archive 不在 C=read/create/update/delete/run 的展开表里，0010 第⑧节单独授给 R-ADM。
	"R-ADM": {
		"project:project:archive": "0010 ⑧：归档是 API-040 独有动作，四档展开覆盖不到",
		"platform:audit:read":     "3.4.1 权限码清单：审计检索 → 仅 R-ADM、R-CHIEF（0028 从 P 包基础只读摘出）",
	},
	// 3.4.1 权限码清单：res:reserve:export（导出储量成果）→ R-GEO、R-CHIEF
	"R-GEO": {
		"res:reserve:export":   "3.4.1 权限码清单：导出储量成果 → R-GEO、R-CHIEF",
		"platform:task:create": "3.4.1 权限码清单：提交任务 → R-GEO/R-SUR/R-IMP（P 包只给只读）",
		// 0016：提交审批不属于四档展开的五个动作，必须显式授。
		// 这一条漏了，API-121 对任何角色都是永久 403。
		"res:reserve:submit": "0016：提交审批是 API-121 独有动作，四档展开覆盖不到",
		// 0027：出报表是 API-155 独有动作，四档展开覆盖不到。
		// 与 output:drawing:export（授 R-SUR）分开：出表是地质的产出，出图是测量的产出。
		"output:report:export": "3.4.1 权限码清单：出报表 → R-GEO（储量表由地质技术员签发）",
	},
	"R-CHIEF": {
		"res:reserve:export": "3.4.1 权限码清单：导出储量成果 → R-GEO、R-CHIEF",
		// 0016：发布同理，给总工（与 res:reserve:approve 同持，审批完才能发布）。
		"res:reserve:publish": "0016：发布是 API-123 独有动作，四档展开覆盖不到",
		// 矿长要看本矿的变更留痕，但看不到别矿与平台级（服务层按 mine 收窄）。
		"platform:audit:read": "3.4.1 权限码清单：审计检索 → 仅 R-ADM、R-CHIEF（0028 从 P 包基础只读摘出）",
	},
	"R-SUR": {
		"platform:task:create": "3.4.1 权限码清单：提交任务 → R-GEO/R-SUR/R-IMP（P 包只给只读）",
		// 0026：出 DXF 是 API-150 独有动作，四档展开覆盖不到。
		// 这一条漏了，导出接口对任何角色都是永久 403。
		"output:drawing:export": "3.4.1 权限码清单：出 DXF → R-SUR（仅测量主管可签发图纸）",
	},
	"R-IMP": {"platform:task:create": "3.4.1 权限码清单：提交任务 → R-GEO/R-SUR/R-IMP（P 包只给只读）"},
}

func expandLevel(level string) []string {
	switch level {
	case "C":
		return []string{"read", "create", "update", "delete", "run"}
	case "R":
		return []string{"read"}
	case "A":
		return []string{"read", "approve"}
	default: // "—" 或空：不生成任何记录
		return nil
	}
}

// compareRole 按矩阵推出某角色应有的权限码，与实际集合比对。
// 返回的 missing/extra 都为空表示一致；extra 已剔除登记在 extraGrants 里的偏差。
func compareRole(role string, basesByPack map[string]map[string]bool, actual map[string]bool) (missing, extra map[string]bool) {
	levels, ok := rolePackLevels[role]
	if !ok {
		return nil, nil
	}
	expected := make(map[string]bool, 128)
	for pack, level := range levels {
		for _, base := range sortedKeys(basesByPack[pack]) {
			parts, _ := splitPermCode(base)
			if exclusiveBases[base] {
				// 显式授权的基码不由档位推导，交给 extraGrants
				continue
			}
			actions := expandLevel(level)
			if len(actions) > 0 && readOnlyBases[base] {
				actions = []string{"read"}
			}
			for _, action := range actions {
				expected[parts.module+":"+parts.resource+":"+action] = true
			}
		}
	}
	for code := range extraGrants[role] {
		expected[code] = true
	}

	missing = diffSorted(expected, actual)
	extra = diffSorted(actual, expected)
	for code := range extra {
		if _, registered := extraGrants[role][code]; registered {
			delete(extra, code)
		}
	}
	return missing, extra
}

// TestIntegrationRolePermissionMatrix 覆盖判据⑥。
func TestIntegrationRolePermissionMatrix(t *testing.T) {
	dsn := testDSN(t)
	db := openExistingDB(t, dsn)
	t.Cleanup(func() { db.Close() })

	actual := loadRolePermissions(t, db)

	// ① 内置角色必须正好是矩阵里的 6 个（多一个少一个都说明种子被人改过）
	roles := sortedKeys(actual)
	if len(roles) != len(rolePackLevels) {
		t.Fatalf("内置角色 %d 个 %v，期望 %d 个 %v",
			len(roles), roles, len(rolePackLevels), sortedKeys(rolePackLevels))
	}
	for _, code := range roles {
		if _, ok := rolePackLevels[code]; !ok {
			t.Fatalf("库里多出角色 %s，矩阵里没有它的档位", code)
		}
	}

	// ② 基码盘点：每个能力包的 :read 基码条数必须与设计一致
	basesByPack := collectBases(t, actual)
	for pack, want := range packBaseCount {
		got := len(basesByPack[pack])
		if got != want {
			t.Fatalf("能力包 %s（%s:*）基码 %d 条，期望 %d 条\n实际：%v",
				pack, packModule[pack], got, want, sortedKeys(basesByPack[pack]))
		}
	}
	for pack := range basesByPack {
		if _, ok := packBaseCount[pack]; !ok {
			t.Fatalf("出现了矩阵未定义的能力包 %q（模块前缀 %q）", pack, packModule[pack])
		}
	}

	// ③ 逐角色比对展开结果
	for _, role := range roles {
		missing, extra := compareRole(role, basesByPack, actual[role])
		if len(missing) > 0 || len(extra) > 0 {
			t.Fatalf("角色 %s 的权限码与 3.4.1 矩阵不一致\n  缺 %d 条：%v\n  多 %d 条：%v",
				role, len(missing), missing, len(extra), extra)
		}
	}

	// ④ 反向自检：删掉一条再比对，必须被抓出来。
	//
	// 集合比对最容易犯的错是"两边都是空的"，那样每条判据都会绿。
	// 这里在事务里造一个真实的缺口，验完回滚，不污染测试库。
	tx, err := db.Begin()
	if err != nil {
		t.Fatalf("开事务失败：%v", err)
	}
	if _, err := tx.Exec(`DELETE FROM sys_role_permission rp
		USING sys_role r
		WHERE rp.role_id = r.id AND r.code = 'R-MGR' AND rp.perm_code = 'project:project:read'`); err != nil {
		_ = tx.Rollback()
		t.Fatalf("反向自检删除失败：%v", err)
	}
	tampered := loadRolePermissions(t, tx)
	missing, _ := compareRole("R-MGR", basesByPack, tampered["R-MGR"])
	if !missing["project:project:read"] {
		_ = tx.Rollback()
		t.Fatal("反向自检失败：删掉 R-MGR 的 project:project:read 后比对没有报缺口，说明这条判据是空转的")
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("回滚反向自检失败（测试库可能残留缺口）：%v", err)
	}
}

// queryer 只用到 Query，*sql.DB 与 *sql.Tx 都满足——
// 这样反向自检能在事务里复用同一套读取逻辑。
type queryer interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

// loadRolePermissions 读出"内置角色 → 权限码集合"。
func loadRolePermissions(t *testing.T, q queryer) map[string]map[string]bool {
	t.Helper()
	rows, err := q.Query(`
		SELECT r.code, rp.perm_code
		FROM sys_role r
		JOIN sys_role_permission rp ON rp.role_id = r.id
		WHERE r.is_builtin = true AND r.deleted_at IS NULL`)
	if err != nil {
		t.Fatalf("查询角色权限失败：%v", err)
	}
	defer rows.Close()

	out := make(map[string]map[string]bool, 6)
	for rows.Next() {
		var role, code string
		if err := rows.Scan(&role, &code); err != nil {
			t.Fatalf("读取角色权限行失败：%v", err)
		}
		if out[role] == nil {
			out[role] = make(map[string]bool, 128)
		}
		out[role][code] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("遍历角色权限失败：%v", err)
	}
	// 没有任何权限行的内置角色也要出现在结果里（否则角色数断言会漏判）
	var all []string
	roleRows, err := q.Query(`SELECT code FROM sys_role WHERE is_builtin = true AND deleted_at IS NULL`)
	if err != nil {
		t.Fatalf("查询角色失败：%v", err)
	}
	defer roleRows.Close()
	for roleRows.Next() {
		var code string
		if err := roleRows.Scan(&code); err != nil {
			t.Fatalf("读取角色失败：%v", err)
		}
		all = append(all, code)
	}
	for _, code := range all {
		if out[code] == nil {
			out[code] = map[string]bool{}
		}
	}
	return out
}

// permParts 三段式权限码的分解结果。
type permParts struct {
	module   string
	resource string
	action   string
}

// splitPermCode 拆 module:resource:action；不是三段式就返回 false。
func splitPermCode(code string) (permParts, bool) {
	parts := strings.Split(code, ":")
	if len(parts) != 3 {
		return permParts{}, false
	}
	return permParts{module: parts[0], resource: parts[1], action: parts[2]}, true
}

// collectBases 把库里出现过的权限码归约成"能力包 → 基码（:read 结尾）集合"。
func collectBases(t *testing.T, actual map[string]map[string]bool) map[string]map[string]bool {
	t.Helper()
	modulePack := make(map[string]string, len(packModule))
	for pack, module := range packModule {
		modulePack[module] = pack
	}
	out := make(map[string]map[string]bool, len(packModule))
	for _, codes := range actual {
		for code := range codes {
			parts, ok := splitPermCode(code)
			if !ok {
				t.Fatalf("权限码 %q 不是 module:resource:action 三段式", code)
			}
			pack, ok := modulePack[parts.module]
			if !ok {
				t.Fatalf("权限码 %q 的模块前缀 %q 不在能力包映射表里", code, parts.module)
			}
			if parts.action != "read" {
				continue // 只收基码，派生动作由档位展开推出
			}
			if out[pack] == nil {
				out[pack] = make(map[string]bool, 12)
			}
			out[pack][code] = true
		}
	}
	return out
}

// diffSorted 返回 a 有而 b 没有的元素集合。
func diffSorted(a, b map[string]bool) map[string]bool {
	out := make(map[string]bool)
	for k := range a {
		if !b[k] {
			out[k] = true
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
