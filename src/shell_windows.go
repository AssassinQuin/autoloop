//go:build windows

// windows 侧进程组控制：新进程组启动，超时 taskkill /T 整树杀。
package main

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

const createNewProcessGroup = 0x00000200

func setProcGroup(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewProcessGroup}
}

func killProcGroup(p *os.Process) {
	if p == nil {
		return
	}
	// taskkill /T 杀整树；失败退回单杀
	if exec.Command("taskkill", "/PID", strconv.Itoa(p.Pid), "/T", "/F").Run() != nil {
		_ = p.Kill()
	}
}
