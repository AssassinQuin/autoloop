//go:build windows

// windows 侧的进程存活探测（store.go 引用）。
package main

import (
	"fmt"
	"os/exec"
	"strings"
)

// pidAlive 用 tasklist 查 pid：Signal(0) 在 windows 无存活语义，
// tasklist 是文档化、无权限要求的查询面。
func pidAlive(pid int) bool {
	out, err := exec.Command("tasklist", "/FI", fmt.Sprintf("PID eq %d", pid), "/FO", "CSV", "/NH").Output()
	if err != nil {
		return true // 无法确认旧进程已退出时保留锁，避免并发写同一个项目。
	}
	return strings.Contains(string(out), fmt.Sprintf("\"%d\"", pid))
}
