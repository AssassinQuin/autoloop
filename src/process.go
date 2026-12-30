package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Windows 的 cmd 不认识 -c。其他平台允许配置 Bash 或兼容 shell。
func shellCommand(shell, command string) *exec.Cmd {
	switch strings.ToLower(filepath.Base(shell)) {
	case "cmd", "cmd.exe":
		return exec.Command(shell, "/d", "/s", "/c", command)
	default:
		return exec.Command(shell, "-c", command)
	}
}

// CLI 主进程、版本探测、MCP 清单共用此入口。指令内容始终走 stdin。
func runCLI(ctx context.Context, shell, base string, args []string, dir string, env []string, stdin []byte, timeout time.Duration, onLine func(string)) ([]byte, int, bool, error) {
	c, err := cliProcess(shell, base, args, dir)
	if err != nil {
		return nil, 127, false, err
	}
	return streamProcess(ctx, c, dir, env, stdin, timeout, onLine)
}

func cliProcess(shell, base string, args []string, dir string) (*exec.Cmd, error) {
	fields := strings.Fields(base)
	if len(fields) == 0 {
		return nil, fmt.Errorf("empty CLI command")
	}
	// 保留带空格的可执行文件完整路径，同时兼容常见的固定子命令。
	path := strings.TrimSpace(base)
	var prefix []string
	for _, suffix := range []string{" exec", " -p"} {
		if strings.HasSuffix(path, suffix) {
			path = strings.TrimSuffix(path, suffix)
			prefix = []string{strings.TrimSpace(suffix)}
			break
		}
	}
	path = strings.Trim(path, "\"'")
	resolved := path
	if !filepath.IsAbs(path) {
		resolved = filepath.Join(dir, path)
	}
	if info, err := os.Stat(resolved); err == nil && info.Mode().IsRegular() && strings.ContainsAny(path, "/\\") {
		fields = append([]string{path}, prefix...)
	} else if strings.ContainsAny(base, "|&;<>$`'\"()\n") || strings.Contains(fields[0], "=") {
		// 旧项目明确指定的 shell 包装命令；动态参数仍逐项引用。
		if runtime.GOOS == "windows" {
			return nil, fmt.Errorf("use an executable path and extra_args on Windows")
		}
		for _, arg := range args {
			if arg == "" {
				base += " ''"
			} else {
				base += " " + quoteIfNeeded(arg)
			}
		}
		return shellCommand(shell, base), nil
	}
	argv := append(fields[1:], args...)
	if runtime.GOOS == "windows" && strings.EqualFold(fields[0], "claude") {
		exe, _, err := ResolveClaude()
		if err != nil {
			return nil, err
		}
		fields[0] = exe
	}
	c := exec.Command(fields[0], argv...)
	if runtime.GOOS == "windows" && (strings.EqualFold(filepath.Ext(c.Path), ".cmd") || strings.EqualFold(filepath.Ext(c.Path), ".bat")) {
		// npm 垫片必须经解释器。复杂参数不能安全表示时明确要求原生二进制。
		var quoted []string
		for _, arg := range append([]string{c.Path}, argv...) {
			if strings.ContainsAny(arg, "\"%!\r\n") {
				return nil, fmt.Errorf("use a native executable for complex arguments instead of a Windows batch shim")
			}
			quoted = append(quoted, "\""+arg+"\"")
		}
		return shellCommand("cmd.exe", strings.Join(quoted, " ")), nil
	}
	return c, nil
}

// 两种 CLI 共用进程管理。各执行器决定命令、输入和哪些事件交给审计。
func (r executionRequest) runCLI(ctx context.Context, command string, args []string, stdin []byte, observe func(string) ([]string, bool)) executionResult {
	if err := ctx.Err(); err != nil {
		return executionResult{exit: 127, err: err}
	}
	env := envSlice(r.cfg.Env)
	if runtime.GOOS == "windows" {
		env = append(env, "MSYS_NO_PATHCONV=1")
	}
	root := r.cfg.Root
	if root == "" {
		root = "."
	}
	var result executionResult
	result.output, result.exit, result.timedOut, result.err = runCLI(ctx, r.cfg.Shell, command, args, root, env, stdin, r.timeout, func(line string) {
		if names, logLine := observe(line); logLine {
			r.onEvent(line, names)
		}
	})
	return result
}
