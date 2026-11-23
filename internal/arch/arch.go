// Package arch 校验「模块化单体、单向依赖」的落地情况（M0-d 验收判据⑤）。
//
// 为什么用 Go 测试而不是只靠 golangci-lint/depguard：
//   - depguard 的规则写在 .golangci.yml 里，需要装 golangci-lint 才生效，
//     本地开发机没装就完全静默——判据⑤「越界 import 时 CI 必须失败」等于没落地；
//   - go test 是 Go 工具链自带能力，任何能编译的环境都能跑，规则可见、可测、可断点调试。
//     .golangci.yml 里仍有一份等价的 depguard 配置作为第二道闸，两边规则要同步改。
//
// 依赖方向（README「模块化单体，单向依赖」）：
//
//	cmd  →  platform  →  kernel  →  pkg
//	 │        ↑
//	 └─── 业务模块（project/geo/reserve/surface/survey/output）
//
// 具体约束：
//   - pkg       最底层，不得依赖 internal/ 下任何东西
//   - kernel    只能依赖 kernel 与 pkg
//   - config    只能依赖 kernel 与 pkg（配置只管"读配置"，不碰业务）
//   - platform  不得依赖任何业务模块（平台是底座，不能反向知道业务）
//   - 业务模块  不得直接依赖另一个业务模块（跨模块调用走平台服务或事件）
//   - cmd       入口层，允许依赖任意内部包
package arch

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// Kind 是包在依赖分层里的角色。
type Kind string

const (
	KindCmd      Kind = "cmd"
	KindConfig   Kind = "config"
	KindKernel   Kind = "kernel"
	KindPlatform Kind = "platform"
	KindModule   Kind = "module"
	KindPkg      Kind = "pkg"
)

// Target 描述一个包在分层中的位置；Module 仅在 Kind==KindModule 时有意义。
type Target struct {
	Kind   Kind
	Module string
}

// Classify 把仓库相对目录映射到分层角色。
//
// 规则是"默认严格"的：internal/ 下出现任何没见过的一级目录，
// 一律按业务模块对待（而不是放过），这样新增模块会自动被约束。
func Classify(dir string) Target {
	dir = strings.TrimSuffix(path.Clean(strings.ReplaceAll(dir, "\\", "/")), "/")

	switch {
	case dir == "cmd" || strings.HasPrefix(dir, "cmd/"):
		return Target{Kind: KindCmd}
	case dir == "pkg" || strings.HasPrefix(dir, "pkg/"):
		return Target{Kind: KindPkg}
	case dir == "internal/config" || strings.HasPrefix(dir, "internal/config/"):
		return Target{Kind: KindConfig}
	case dir == "internal/kernel" || strings.HasPrefix(dir, "internal/kernel/"):
		return Target{Kind: KindKernel}
	case dir == "internal/platform" || strings.HasPrefix(dir, "internal/platform/"):
		return Target{Kind: KindPlatform}
	case strings.HasPrefix(dir, "internal/"):
		rest := strings.TrimPrefix(dir, "internal/")
		head := strings.SplitN(rest, "/", 2)[0]
		return Target{Kind: KindModule, Module: head}
	}
	// 其他目录（web/docs/migrations 等）不参与 Go 依赖校验
	return Target{}
}

// Check 判断 from 目录引用 to 目录是否越界；越界返回带原因的 error。
func Check(from, to string) error {
	f := Classify(from)
	t := Classify(to)

	if f.Kind == "" || t.Kind == "" {
		return nil // 非 Go 代码目录，不校验
	}

	switch f.Kind {
	case KindCmd:
		return nil // 入口层放行

	case KindPkg:
		if t.Kind != KindPkg {
			return fmt.Errorf("pkg 属最底层，只能依赖 pkg，不得依赖 %s（%s）", to, t.Kind)
		}

	case KindKernel:
		if t.Kind != KindKernel && t.Kind != KindPkg {
			return fmt.Errorf("kernel 只能依赖 kernel 与 pkg，不得依赖 %s（%s）", to, t.Kind)
		}

	case KindConfig:
		if t.Kind != KindConfig && t.Kind != KindKernel && t.Kind != KindPkg {
			return fmt.Errorf("config 只能依赖 kernel 与 pkg，不得依赖 %s（%s）", to, t.Kind)
		}

	case KindPlatform:
		switch t.Kind {
		case KindCmd, KindModule:
			return fmt.Errorf("platform 不得依赖 %s：单向依赖是「模块 → 平台」，反向引用会把底座和业务焊死", to)
		}

	case KindModule:
		switch t.Kind {
		case KindCmd:
			return fmt.Errorf("业务模块不得依赖入口层 %s", to)
		case KindModule:
			if t.Module != f.Module {
				return fmt.Errorf("模块 %s 不得直接依赖模块 %s：跨模块协作走平台服务或事件，不直连", f.Module, t.Module)
			}
		}
	}
	return nil
}

// Violation 是一条越界引用。
type Violation struct {
	File   string // 仓库相对文件路径
	From   string // 引用方包目录
	To     string // 被引用方包目录
	Reason string
}

func (v Violation) String() string {
	return fmt.Sprintf("%s：%s → %s（%s）", v.File, v.From, v.To, v.Reason)
}

// ModulePath 从 go.mod 读出模块路径，避免硬编码与目录搬家后失效。
func ModulePath(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", fmt.Errorf("读取 go.mod 失败：%w", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "module ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "module ")), nil
		}
	}
	return "", fmt.Errorf("go.mod 里找不到 module 声明")
}

// scannedTopDirs 限定扫描范围：只有这三类目录参与依赖校验，其余整棵子树跳过（少踩几万个文件）。
var scannedTopDirs = []string{"internal", "pkg", "cmd"}

// Scan 扫描 root 下所有 Go 文件的 import，返回越界引用清单（按文件与目标排序，输出稳定）。
func Scan(root string) ([]Violation, error) {
	modPath, err := ModulePath(root)
	if err != nil {
		return nil, err
	}
	prefix := modPath + "/"

	var violations []Violation

	for _, top := range scannedTopDirs {
		base := filepath.Join(root, top)
		if _, statErr := os.Stat(base); statErr != nil {
			continue
		}
		walkErr := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(p, ".go") {
				return nil
			}
			relFile, relErr := filepath.Rel(root, p)
			if relErr != nil {
				return relErr
			}
			relFile = filepath.ToSlash(relFile)
			fromDir := path.Dir(relFile)

			// ImportsOnly：只解析 import 段，比整文件解析快一个量级，也不需要类型信息
			f, parseErr := parser.ParseFile(token.NewFileSet(), p, nil, parser.ImportsOnly)
			if parseErr != nil {
				return fmt.Errorf("%s 解析失败：%w", relFile, parseErr)
			}
			for _, imp := range f.Imports {
				raw := strings.Trim(imp.Path.Value, `"`)
				if !strings.HasPrefix(raw, prefix) {
					continue // 标准库与三方库不校验
				}
				toDir := strings.TrimPrefix(raw, prefix)
				if checkErr := Check(fromDir, toDir); checkErr != nil {
					violations = append(violations, Violation{
						File: relFile, From: fromDir, To: toDir, Reason: checkErr.Error(),
					})
				}
			}
			return nil
		})
		if walkErr != nil {
			return nil, walkErr
		}
	}

	sort.Slice(violations, func(i, j int) bool {
		if violations[i].File != violations[j].File {
			return violations[i].File < violations[j].File
		}
		return violations[i].To < violations[j].To
	})
	return violations, nil
}
