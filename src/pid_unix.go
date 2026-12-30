//go:build !windows

// unix 侧的进程存活探测（store.go 引用）。
package main

import (
	"os"
	"syscall"
)

// pidAlive：Signal(0) 只查权限与存在，不真发信号。
func pidAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	err = p.Signal(syscall.Signal(0))
	return err == nil || err == syscall.EPERM
}
