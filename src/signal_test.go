package main

// SIGTERM 打到驱动器，正在跑的格子整组进程必须被杀掉
// （不留孤儿会话烧 token），格子退回 pending 且不烧重试数。
import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSigtermKillsInflightCell(t *testing.T) {
	bin := buildDriver(t)
	dir := t.TempDir()
	workdir := filepath.Join(dir, ".autoloop", "state", "workdir")
	if err := os.MkdirAll(workdir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := testConfigPath(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "rules.md"), []byte("规则。"), 0o644); err != nil {
		t.Fatal(err)
	}
	binding := filepath.Join(dir, "binding.md")
	if err := os.WriteFile(binding, []byte("绑定。"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf(`{"workdir":%q,"binding":%q,"shell":"/bin/sh","min_window":2,
	  "agent":{"cmd":"%s","permission_mode":"auto","max_turns":3}}`, workdir, binding, filepath.Join(dir, "fake-claude"))
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	probe := fmt.Sprintf("autoloop-orphan-%d", os.Getpid())
	// 注意：# 在 shell 里是注释，标记必须作为真参数进入 cmdline 才能被 pgrep 看见；
	// tail 接受多余文件名参数，进程存活且 cmdline 带标记。
	cell := &Cell{ID: "long", Kind: "run",
		Cmd:    fmt.Sprintf("tail -f /dev/null %s", probe),
		Verify: "true", Status: "pending"}
	writeQueue(t, workdir, []*Cell{cell})

	confirmTestPlan(t, bin, cfgPath)
	cmd := exec.Command(bin, "-c", cfgPath, "run")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// 等子进程真起来
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if out, err := exec.Command("pgrep", "-f", probe).Output(); err == nil && len(strings.TrimSpace(string(out))) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("interrupt driver: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("driver did not exit within 10s of SIGINT")
	}
	// 孤儿检查：标记进程必须在几秒内消失
	deadline = time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		out, err := exec.Command("pgrep", "-f", probe).Output()
		if err != nil || len(strings.TrimSpace(string(out))) == 0 {
			// 没有孤儿了
			q := readQueue(t, workdir)
			if q.Cells[0].Status != "pending" {
				t.Fatalf("interrupted cell must return to pending, got %s", q.Cells[0].Status)
			}
			if q.Cells[0].Retries != 0 {
				t.Fatalf("interrupt must not burn retries, got %d", q.Cells[0].Retries)
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	out, _ := exec.Command("pgrep", "-f", probe).Output()
	t.Fatalf("orphan survived SIGINT of the driver: pgrep -f %s -> %s", probe, string(out))
}
