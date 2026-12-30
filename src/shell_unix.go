//go:build !windows

// unix 侧进程组控制：整组启动，超时整组杀（防孤儿子进程继续占 GPU/CPU）。
package main

import (
	"os"
	"os/exec"
	"syscall"
)

func setProcGroup(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killProcGroup(p *os.Process) {
	if p == nil {
		return
	}
	// 负 pid = 杀整组；组可能已散，退回单杀
	if syscall.Kill(-p.Pid, syscall.SIGKILL) != nil {
		_ = p.Kill()
	}
}

func detachDriver(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
