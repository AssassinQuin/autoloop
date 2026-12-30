package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// 后台票据按项目、配置和本次启动隔离。即使配置损坏或抢锁失败，也能取回 stderr。
func ticketRoot() (string, error) {
	root, err := configRoot(cfgPath)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, ".autoloop", "supervision", filepath.Base(cfgPath)), nil
}

var ticketName = regexp.MustCompile(`^run-[0-9]+$`)

func startBackground(args []string) error {
	root, err := ticketRoot()
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(root, "run-")
	if err != nil {
		return err
	}
	ticket := filepath.Base(dir)
	log, err := os.OpenFile(filepath.Join(dir, "driver.log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	events, err := os.OpenFile(filepath.Join(dir, "events.log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer events.Close()
	// 只有子进程执行原有的审批、项目锁和队列逻辑。重定向所有标准流，避免宿主等管道关闭。
	argv := append([]string{"-c", cfgPath, "run", "--supervised", "--background-worker", ticket}, args...)
	cmd := exec.Command(exe, argv...)
	cmd.Stdout, cmd.Stderr = log, events
	detachDriver(cmd)
	if err = cmd.Start(); err != nil {
		return err
	}
	defer cmd.Process.Release()
	fmt.Printf("AUTOLOOP_BACKGROUND %s PID %d\n日志：%s\n", ticket, cmd.Process.Pid, dir)
	// 仅等待启动检查，不等待任务。审批失败时直接把原裁决返回发起方。
	pidLine := fmt.Sprintf("AUTOLOOP_WORKER_PID %d\n", cmd.Process.Pid)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if info, e := log.Stat(); e == nil && info.Size() > 0 {
			break
		}
		if info, e := events.Stat(); e == nil && info.Size() > int64(len(pidLine)) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	return ticketStatus(ticket)
}

func ticketStatus(ticket string) error {
	if !ticketName.MatchString(ticket) {
		return fmt.Errorf("无效的后台票据")
	}
	root, err := ticketRoot()
	if err != nil {
		return err
	}
	dir := filepath.Join(root, ticket)
	f, err := os.Open(filepath.Join(dir, "events.log"))
	if err != nil {
		return err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(nil, 2<<20)
	pid := 0
	done, decision := false, false
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "AUTOLOOP_WORKER_PID "):
			pid, _ = strconv.Atoi(strings.TrimPrefix(line, "AUTOLOOP_WORKER_PID "))
		case strings.HasPrefix(line, "AUTOLOOP_DECISION_REQUIRED "):
			decision = true
			fmt.Fprintln(os.Stderr, line)
		case line == "AUTOLOOP_WORKER_EXIT 0":
			done = true
		case strings.HasPrefix(line, "AUTOLOOP_WX_LISTENER_WARNING "):
			fmt.Fprintln(os.Stderr, line)
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if data, e := os.ReadFile(filepath.Join(dir, "progress.txt")); e == nil {
		fmt.Println(string(data))
	} else if !os.IsNotExist(e) {
		fmt.Fprintln(os.Stderr, "无法读取任务概述：", e)
	}
	if decision {
		return errDecisionRequired
	}
	if done {
		fmt.Printf("后台票据 %s 已退出，退出码 0。请核对 status 和验收结果。\n", ticket)
		return nil
	}
	if pid <= 0 || !pidAlive(pid) {
		emitDecision(NotifyEvent{Event: "stopped", Reason: "monitor-lost", DecisionRequired: true, ConfigPath: cfgPath, LogPath: dir, Question: fmt.Sprintf("后台票据 %s 没有可靠退出结果，请主对话核对进程和日志，不得重复启动", ticket)})
		return errDecisionRequired
	}
	info, err := os.Stat(filepath.Join(dir, "driver.log"))
	if err != nil {
		return err
	}
	state := "启动检查中"
	if info.Size() > 0 {
		state = "运行中"
	}
	fmt.Printf("后台票据 %s · PID %d · %s。请使用同一配置的 status --ticket %s 复查。票据本身不会唤醒主对话。\n", ticket, pid, state, ticket)
	return nil
}
