//go:build ignore

package main

import (
	"debug/pe"
	"encoding/binary"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const windowsImportPath = "golang.org/x/sys/windows"

var sensitiveLoaders = map[string]bool{
	"NewLazyDLL":       true,
	"NewLazySystemDLL": true,
	"LoadDLL":          true,
	"MustLoadDLL":      true,
	"LoadLibrary":      true,
	"LoadLibraryA":     true,
	"LoadLibraryW":     true,
	"LoadLibraryEx":    true,
	"LoadLibraryExA":   true,
	"LoadLibraryExW":   true,
}

var allowedDynamicDLLs = map[string]bool{
	"user32.dll":   true,
	"gdi32.dll":    true,
	"shell32.dll":  true,
	"kernel32.dll": true,
	"shcore.dll":   true,
	"advapi32.dll": true,
	"winmm.dll":    true,
}

var forbiddenNetworkDLLs = map[string]bool{
	"ws2_32.dll":   true,
	"winhttp.dll":  true,
	"wininet.dll":  true,
	"dnsapi.dll":   true,
	"mswsock.dll":  true,
	"iphlpapi.dll": true,
}

var allowedPEStaticDLLs = map[string]bool{
	"kernel32.dll": true,
	"ntdll.dll":    true,
	"user32.dll":   true,
	"gdi32.dll":    true,
	"shell32.dll":  true,
	"shcore.dll":   true,
	"advapi32.dll": true,
	"winmm.dll":    true,
}

func isSensitiveLoader(name string) bool {
	return sensitiveLoaders[name] || strings.HasPrefix(name, "NewLazy")
}

func main() {
	mode := flag.String("mode", "", "audit mode: source or pe")
	root := flag.String("root", ".", "repository root directory (for -mode=source)")
	exe := flag.String("exe", "", "path to Windows PE executable (for -mode=pe)")
	flag.Parse()

	switch *mode {
	case "source":
		if err := auditSource(*root); err != nil {
			fmt.Fprintf(os.Stderr, "FAIL: %v\n", err)
			os.Exit(1)
		}
	case "pe":
		if strings.TrimSpace(*exe) == "" {
			fmt.Fprintln(os.Stderr, "FAIL: -exe 参数不能为空")
			os.Exit(1)
		}
		if err := auditPE(*exe); err != nil {
			fmt.Fprintf(os.Stderr, "FAIL: %v\n", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "FAIL: 不支持的 -mode=%q（仅支持 source 或 pe）\n", *mode)
		os.Exit(1)
	}
}

func auditSource(root string) error {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("解析根目录失败: %w", err)
	}

	var goFiles []string
	for _, sub := range []string{"cmd", "internal"} {
		base := filepath.Join(absRoot, sub)
		info, err := os.Stat(base)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return fmt.Errorf("访问目录 %s 失败: %w", base, err)
		}
		if !info.IsDir() {
			continue
		}
		err = filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			if strings.HasSuffix(d.Name(), ".go") {
				goFiles = append(goFiles, path)
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("遍历目录 %s 失败: %w", base, err)
		}
	}
	sort.Strings(goFiles)

	if len(goFiles) == 0 {
		return fmt.Errorf("未在 %s/{cmd,internal} 下找到任何 .go 文件", absRoot)
	}

	fset := token.NewFileSet()
	var violations []string
	foundDLLs := make(map[string]bool)
	validCallCount := 0

	for _, path := range goFiles {
		rel, err := filepath.Rel(absRoot, path)
		if err != nil {
			rel = path
		}

		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			violations = append(violations, fmt.Sprintf("%s: Go AST 解析失败: %v", rel, err))
			continue
		}

		windowsAliases := make(map[string]bool)
		for _, imp := range file.Imports {
			importPath, err := strconv.Unquote(imp.Path.Value)
			if err != nil || importPath != windowsImportPath {
				continue
			}
			if imp.Name == nil {
				windowsAliases["windows"] = true
			} else if imp.Name.Name != "_" && imp.Name.Name != "." {
				windowsAliases[imp.Name.Name] = true
			}
		}

		checkedIdents := make(map[*ast.Ident]bool)
		var stack []ast.Node

		ast.Inspect(file, func(n ast.Node) bool {
			if n == nil {
				if len(stack) > 0 {
					stack = stack[:len(stack)-1]
				}
				return false
			}

			var parent ast.Node
			if len(stack) > 0 {
				parent = stack[len(stack)-1]
			}

			switch node := n.(type) {
			case *ast.SelectorExpr:
				if isSensitiveLoader(node.Sel.Name) {
					checkedIdents[node.Sel] = true
					pos := fset.Position(node.Pos())
					loc := fmt.Sprintf("%s:%d", rel, pos.Line)

					call, isCall := parent.(*ast.CallExpr)
					if !isCall || call.Fun != node {
						violations = append(violations, fmt.Sprintf("%s: 敏感动态加载标识符 %s 必须作为直接函数调用，禁止函数值/别名传递", loc, node.Sel.Name))
						break
					}

					recv, ok := node.X.(*ast.Ident)
					if !ok || !windowsAliases[recv.Name] {
						violations = append(violations, fmt.Sprintf("%s: 敏感调用 %s 接收者未绑定到 %s", loc, node.Sel.Name, windowsImportPath))
						break
					}

					if node.Sel.Name != "NewLazySystemDLL" {
						violations = append(violations, fmt.Sprintf("%s: 禁止使用 %s.%s，仅允许 %s.NewLazySystemDLL", loc, recv.Name, node.Sel.Name, recv.Name))
						break
					}

					if len(call.Args) != 1 {
						violations = append(violations, fmt.Sprintf("%s: NewLazySystemDLL 实参个数必须为 1（实际 %d）", loc, len(call.Args)))
						break
					}

					lit, ok := call.Args[0].(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						violations = append(violations, fmt.Sprintf("%s: NewLazySystemDLL 参数必须为纯字符串字面量，禁止变量或表达式拼接", loc))
						break
					}

					dllName, err := strconv.Unquote(lit.Value)
					if err != nil {
						violations = append(violations, fmt.Sprintf("%s: NewLazySystemDLL 字符串字面量解码失败: %v", loc, err))
						break
					}

					dllLower := strings.ToLower(dllName)
					if !allowedDynamicDLLs[dllLower] {
						violations = append(violations, fmt.Sprintf("%s: DLL %q 不在严格 7 项系统白名单内", loc, dllName))
						break
					}

					foundDLLs[dllLower] = true
					validCallCount++
				}

			case *ast.Ident:
				if checkedIdents[node] {
					break
				}
				if isSensitiveLoader(node.Name) {
					pos := fset.Position(node.Pos())
					loc := fmt.Sprintf("%s:%d", rel, pos.Line)
					violations = append(violations, fmt.Sprintf("%s: 禁止出现未绑定 %s 的敏感动态加载标识符 %s", loc, windowsImportPath, node.Name))
				}
			}

			stack = append(stack, n)
			return true
		})
	}

	if len(violations) > 0 {
		for _, v := range violations {
			fmt.Fprintf(os.Stderr, "ERROR: %s\n", v)
		}
		return fmt.Errorf("Go AST 动态 DLL 审计发现 %d 项违规", len(violations))
	}

	if validCallCount == 0 || len(foundDLLs) == 0 {
		return fmt.Errorf("未在 %d 个 Go 源码文件中审计到任何有效的 windows.NewLazySystemDLL 调用（防空扫描静默放行）", len(goFiles))
	}

	dllList := make([]string, 0, len(foundDLLs))
	for dll := range foundDLLs {
		dllList = append(dllList, dll)
	}
	sort.Strings(dllList)

	fmt.Printf("OK: Go AST 动态 DLL 审计通过（扫描 %d 个文件，有效调用 %d 处，实际加载白名单 DLL: %s）\n",
		len(goFiles), validCallCount, strings.Join(dllList, ", "))
	return nil
}

func auditPE(exePath string) error {
	f, err := pe.Open(exePath)
	if err != nil {
		return fmt.Errorf("打开 PE 文件 %s 失败: %w", exePath, err)
	}
	defer f.Close()

	if f.FileHeader.Machine != pe.IMAGE_FILE_MACHINE_AMD64 {
		return fmt.Errorf("PE 架构不匹配：期望 IMAGE_FILE_MACHINE_AMD64 (0x%04x)，实际 0x%04x",
			pe.IMAGE_FILE_MACHINE_AMD64, f.FileHeader.Machine)
	}

	optHdr, ok := f.OptionalHeader.(*pe.OptionalHeader64)
	if !ok || optHdr == nil {
		return fmt.Errorf("缺少 PE32+ OptionalHeader64（实际类型 %T）", f.OptionalHeader)
	}

	if optHdr.Subsystem != pe.IMAGE_SUBSYSTEM_WINDOWS_GUI {
		return fmt.Errorf("PE 子系统不匹配：期望 IMAGE_SUBSYSTEM_WINDOWS_GUI (%d)，实际 %d",
			pe.IMAGE_SUBSYSTEM_WINDOWS_GUI, optHdr.Subsystem)
	}

	libs, symCount, err := extractPEImportedLibraries(f, optHdr)
	if err != nil {
		return fmt.Errorf("解析 PE 静态导入表失败: %w", err)
	}
	if len(libs) == 0 {
		return fmt.Errorf("PE 静态导入表为空（防解析失败或空导入表静默放行）")
	}

	var violations []string
	for _, lib := range libs {
		lower := strings.ToLower(strings.TrimSpace(lib))
		if forbiddenNetworkDLLs[lower] {
			violations = append(violations, fmt.Sprintf("静态导入表包含禁止的网络 DLL: %s", lib))
			continue
		}
		if !allowedPEStaticDLLs[lower] {
			violations = append(violations, fmt.Sprintf("静态导入表包含非白名单系统核心 DLL: %s", lib))
		}
	}

	fmt.Printf("PE Machine:   IMAGE_FILE_MACHINE_AMD64 (0x%04x)\n", f.FileHeader.Machine)
	fmt.Printf("PE Subsystem: IMAGE_SUBSYSTEM_WINDOWS_GUI (%d)\n", optHdr.Subsystem)
	fmt.Printf("PE 静态导入 DLL (%d 个 DLL, %d 个导入符号): %s\n", len(libs), symCount, strings.Join(libs, ", "))

	if len(violations) > 0 {
		for _, v := range violations {
			fmt.Fprintf(os.Stderr, "ERROR: %s\n", v)
		}
		return fmt.Errorf("PE 静态导入表校验发现 %d 项违规", len(violations))
	}

	fmt.Println("OK: PE 头 (AMD64)、Windows GUI 子系统 (2) 与静态导入表零网络 DLL 校验通过")
	return nil
}

// extractPEImportedLibraries 直接解析 PE32+ IMAGE_DIRECTORY_ENTRY_IMPORT 目录表
// 并结合 f.ImportedSymbols() 交叉汇总静态导入 DLL（因为 Go 标准库 debug/pe 的
// (*File).ImportedLibraries() 仅为返回 nil, nil 的 TODO 占位实现）。
func extractPEImportedLibraries(f *pe.File, optHdr *pe.OptionalHeader64) ([]string, int, error) {
	seen := make(map[string]string)

	if optHdr.NumberOfRvaAndSizes > pe.IMAGE_DIRECTORY_ENTRY_IMPORT {
		idd := optHdr.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_IMPORT]
		if idd.VirtualAddress != 0 {
			var ds *pe.Section
			for _, s := range f.Sections {
				if s.Offset == 0 {
					continue
				}
				if s.VirtualAddress <= idd.VirtualAddress && idd.VirtualAddress-s.VirtualAddress < s.VirtualSize {
					ds = s
					break
				}
			}
			if ds == nil {
				return nil, 0, fmt.Errorf("未找到包含 IMAGE_DIRECTORY_ENTRY_IMPORT (RVA=0x%x) 的节区", idd.VirtualAddress)
			}

			secData, err := ds.Data()
			if err != nil {
				return nil, 0, fmt.Errorf("读取导入表节区 %s 数据失败: %w", ds.Name, err)
			}

			seek := idd.VirtualAddress - ds.VirtualAddress
			if seek >= uint32(len(secData)) {
				return nil, 0, fmt.Errorf("导入表 RVA 偏移越界: seek=%d len=%d", seek, len(secData))
			}

			d := secData[seek:]
			for len(d) >= 20 {
				origFirstThunk := binary.LittleEndian.Uint32(d[0:4])
				nameRVA := binary.LittleEndian.Uint32(d[12:16])
				firstThunk := binary.LittleEndian.Uint32(d[16:20])
				d = d[20:]

				if origFirstThunk == 0 && nameRVA == 0 && firstThunk == 0 {
					break
				}
				if nameRVA == 0 || nameRVA < ds.VirtualAddress {
					continue
				}
				nameOff := int(nameRVA - ds.VirtualAddress)
				if nameOff >= len(secData) {
					return nil, 0, fmt.Errorf("导入 DLL 名称 RVA=0x%x 越界", nameRVA)
				}
				dll := readCString(secData[nameOff:])
				if dll != "" {
					key := strings.ToLower(dll)
					if _, exists := seen[key]; !exists {
						seen[key] = dll
					}
				}
			}
		}
	}

	syms, err := f.ImportedSymbols()
	if err != nil {
		return nil, 0, fmt.Errorf("调用 ImportedSymbols() 失败: %w", err)
	}
	for _, sym := range syms {
		if idx := strings.LastIndex(sym, ":"); idx >= 0 && idx+1 < len(sym) {
			dll := strings.TrimSpace(sym[idx+1:])
			if dll != "" {
				key := strings.ToLower(dll)
				if _, exists := seen[key]; !exists {
					seen[key] = dll
				}
			}
		}
	}

	libs := make([]string, 0, len(seen))
	for _, dll := range seen {
		libs = append(libs, dll)
	}
	sort.Slice(libs, func(i, j int) bool {
		return strings.ToLower(libs[i]) < strings.ToLower(libs[j])
	})
	return libs, len(syms), nil
}

func readCString(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}
