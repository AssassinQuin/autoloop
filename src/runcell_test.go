package main

// RunRunCell 的行为测试：双 0 才过、verify 失败带退出信息、verify/cmd 起不来都不过、日志落盘。
import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runCfg(t *testing.T) Config {
	t.Helper()
	return Config{Workdir: t.TempDir(), Shell: "/bin/sh"}
}

func TestRunCellPass(t *testing.T) {
	cfg := runCfg(t)
	cell := &Cell{ID: "c1", Kind: "run", Cmd: "exit 0", Verify: "exit 0"}
	pass, tail, logPath := RunRunCell(context.Background(), cfg, cell, 1)
	if !pass {
		t.Fatalf("should pass, tail=%q", tail)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("log not written: %v", err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if !strings.Contains(lines[0], "run:") {
		t.Fatalf("log first line should name the run: %q", lines[0])
	}
	if !strings.Contains(lines[len(lines)-1], "exit=0") {
		t.Fatalf("log last line should carry exit=0: %q", lines[len(lines)-1])
	}
}

func TestRunCellVerifyFails(t *testing.T) {
	cfg := runCfg(t)
	cell := &Cell{ID: "c2", Kind: "run", Cmd: "exit 0", Verify: "echo bad; exit 7"}
	pass, tail, _ := RunRunCell(context.Background(), cfg, cell, 1)
	if pass {
		t.Fatal("verify failure must not pass")
	}
	if !strings.Contains(tail, "exit=7") {
		t.Fatalf("tail should carry verify exit info: %q", tail)
	}
}

func TestRunCellVerifyMissing(t *testing.T) {
	// Review Focus 3：verify 起不来 = 未验证 = 不通过（不是基础设施故障）
	cfg := runCfg(t)
	cell := &Cell{ID: "c3", Kind: "run", Cmd: "exit 0", Verify: "/no/such/verifier-xyz"}
	pass, tail, _ := RunRunCell(context.Background(), cfg, cell, 1)
	if pass {
		t.Fatal("unverifiable cell must not pass")
	}
	if tail == "" {
		t.Fatal("tail should carry the failure evidence")
	}
}

func TestRunCellCmdMissing(t *testing.T) {
	cfg := runCfg(t)
	cell := &Cell{ID: "c4", Kind: "run", Cmd: "/no/such/command-xyz", Verify: "exit 0"}
	if pass, _, _ := RunRunCell(context.Background(), cfg, cell, 1); pass {
		t.Fatal("cmd that cannot start must not pass")
	}
}

func TestRunCellWorkdirIsCellScope(t *testing.T) {
	// Review C2 重定口径：命令的工作目录是项目根（配置文件所在目录），workdir 只放驱动器状态
	cfg := runCfg(t)
	cfg.Root = t.TempDir() // 项目根
	cell := &Cell{ID: "c5", Kind: "run", Cmd: "touch artifact.bin", Verify: "test -f artifact.bin"}
	if pass, _, _ := RunRunCell(context.Background(), cfg, cell, 1); !pass {
		t.Fatal("artifact written into project root should verify")
	}
	if _, err := os.Stat(filepath.Join(cfg.Root, "artifact.bin")); err != nil {
		t.Fatalf("artifact not in project root: %v", err)
	}
}
