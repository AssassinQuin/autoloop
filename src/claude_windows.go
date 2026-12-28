//go:build windows

// claude 解析（windows）三形态依次：原生 claude.exe 直接用；npm 的 claude.cmd 垫片记
// "cmd" 形态（调用方经 cmd /c）；最后才认 PATH 上的 claude（spec 第 11 节）。
// 解析全程跳过 System32 与 WindowsApps 目录下的同名项——WSL 的 bash、商店的假
// python 都从这里来（PITFALLS 教训的通用化）。
package main

import (
	"fmt"
	"os/exec"
	"strings"
)

// shadowed 命中系统目录的同名假程序。
func shadowed(path string) bool {
	p := strings.ToLower(path)
	return strings.Contains(p, "\\system32\\") || strings.Contains(p, "\\windowsapps\\")
}

func ResolveClaude() (string, string, error) {
	if p, err := exec.LookPath("claude.exe"); err == nil && !shadowed(p) {
		return p, "exe", nil
	}
	if p, err := exec.LookPath("claude.cmd"); err == nil && !shadowed(p) {
		return p, "cmd", nil
	}
	if p, err := exec.LookPath("claude"); err == nil && !shadowed(p) {
		return p, "path", nil
	}
	return "", "", fmt.Errorf("claude: not found (looked for claude.exe, claude.cmd, claude; skipped System32/WindowsApps)")
}
