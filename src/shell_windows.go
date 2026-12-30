//go:build windows

// windows 侧进程组控制：新进程组启动，超时 taskkill /T 整树杀。
package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const createNewProcessGroup = 0x00000200

func setProcGroup(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewProcessGroup}
	// cmd.exe 使用自己的命令行语法，避免 Go 按 C 运行库规则转义嵌套引号。
	if strings.EqualFold(filepath.Base(c.Path), "cmd.exe") && len(c.Args) == 5 && c.Args[3] == "/c" {
		c.SysProcAttr.CmdLine = `cmd.exe /d /s /c "` + c.Args[4] + `"`
	}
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

func detachDriver(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewProcessGroup | 0x08000000} // CREATE_NO_WINDOW
}
