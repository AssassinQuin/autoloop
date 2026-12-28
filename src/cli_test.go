package main

// CLI 六命令的行为测试：validate 逐项报错、preflight 列败项、queue 往返、
// status 空面板与机器守护行、stop 落文件并让下一轮 run 立即停。
import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// cliRun 跑一条驱动器子命令，返回退出码与合并输出。
func cliRun(t *testing.T, bin string, args ...string) (int, string) {
	t.Helper()
	full := append([]string{bin}, args...)
	cmd := exec.Command(full[0], full[1:]...)
	var out strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatalf("run %v: %v", args, err)
		}
	}
	return code, out.String()
}

func TestValidateBypassWarning(t *testing.T) {
	// bypassPermissions 不拒（白名单合法），但 validate 必须出提醒——
	// 无人值守高风险口径在 binding-template 第 6 节：仅隔离容器考虑
	bin := buildDriver(t)
	cfgPath, _, _ := e2eEnv(t, "")
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	upgraded := strings.Replace(string(data), `"permission_mode": "auto"`, `"permission_mode": "bypassPermissions"`, 1)
	if upgraded == string(data) {
		t.Fatal("fixture lost: permission_mode not found in generated config")
	}
	if err := os.WriteFile(cfgPath, []byte(upgraded), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := cliRun(t, bin, "-c", cfgPath, "validate")
	if code != 0 {
		t.Fatalf("bypassPermissions stays legal: exit %d: %s", code, out)
	}
	if !strings.Contains(out, "bypassPermissions") || !strings.Contains(out, "警告") {
		t.Fatalf("validate should warn on bypassPermissions: %s", out)
	}
}

func TestValidateReportsBadShell(t *testing.T) {
	bin := buildDriver(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "autoloop.json")
	cfg := fmt.Sprintf(`{"workdir":%q,"binding":"b.md","shell":"/no/such/shell-xyz","agent":{"cmd":"claude -p","permission_mode":"auto"}}`, filepath.Join(dir, "wd"))
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := cliRun(t, bin, "-c", cfgPath, "validate")
	if code != 1 {
		t.Fatalf("validate should fail exit 1, got %d: %s", code, out)
	}
	if !strings.Contains(out, "/no/such/shell-xyz") {
		t.Fatalf("validate should name the broken shell: %s", out)
	}
}

func TestValidateOk(t *testing.T) {
	bin := buildDriver(t)
	cfgPath, _, _ := e2eEnv(t, "")
	code, out := cliRun(t, bin, "-c", cfgPath, "validate")
	if code != 0 {
		t.Fatalf("validate should pass: %d: %s", code, out)
	}
	if !strings.Contains(out, "claude") {
		t.Fatalf("validate should print the claude resolution: %s", out)
	}
}

func TestPreflightListsFailures(t *testing.T) {
	bin := buildDriver(t)
	cfgPath, _, _ := e2eEnv(t, `, "preflight": ["exit 0", "exit 5", "true"]`)
	code, out := cliRun(t, bin, "-c", cfgPath, "preflight")
	if code != 1 {
		t.Fatalf("preflight should fail exit 1, got %d: %s", code, out)
	}
	if !strings.Contains(out, "exit 5") {
		t.Fatalf("preflight should list the failing command: %s", out)
	}
	cfgPath, _, _ = e2eEnv(t, `, "preflight": ["true", "exit 0"]`)
	if code, _ = cliRun(t, bin, "-c", cfgPath, "preflight"); code != 0 {
		t.Fatalf("all-pass preflight should exit 0, got %d", code)
	}
}

func TestQueueAddListRm(t *testing.T) {
	bin := buildDriver(t)
	cfgPath, workdir, _ := e2eEnv(t, "")
	if code, out := cliRun(t, bin, "-c", cfgPath, "queue", "add", "--kind", "run", "--cmd", "echo hi", "--verify", "true", "--title", "任务一", "c1"); code != 0 {
		t.Fatalf("queue add: %d %s", code, out)
	}
	if code, out := cliRun(t, bin, "-c", cfgPath, "queue", "add", "--kind", "agent", "--brief", "做一下", "--verify", "true", "--title", "任务二", "c2"); code != 0 {
		t.Fatalf("queue add agent: %d %s", code, out)
	}
	code, out := cliRun(t, bin, "-c", cfgPath, "queue", "list")
	if code != 0 || !strings.Contains(out, "c1") || !strings.Contains(out, "任务一") {
		t.Fatalf("queue list: %d %s", code, out)
	}
	if code, _ := cliRun(t, bin, "-c", cfgPath, "queue", "rm", "c2"); code != 0 {
		t.Fatal("queue rm")
	}
	_, out = cliRun(t, bin, "-c", cfgPath, "queue", "list")
	if strings.Contains(out, "c2") {
		t.Fatalf("c2 should be gone: %s", out)
	}
	// agent 格没有 brief 必须被拒
	if code, _ := cliRun(t, bin, "-c", cfgPath, "queue", "add", "--kind", "agent", "--verify", "true", "--title", "x", "c9"); code == 0 {
		t.Fatal("agent cell without brief should be rejected")
	}
	if _, err := os.Stat(filepath.Join(workdir, "queue.json")); err != nil {
		t.Fatalf("queue.json should exist after add: %v", err)
	}
}

func TestStatusEmptyAndGuard(t *testing.T) {
	bin := buildDriver(t)
	cfgPath, _, _ := e2eEnv(t, "")
	code, out := cliRun(t, bin, "-c", cfgPath, "status")
	if code != 0 || !strings.Contains(out, "面板空") {
		t.Fatalf("empty status: %d %s", code, out)
	}
	if !strings.Contains(out, "机器守护：关") {
		t.Fatalf("status should print guard off: %s", out)
	}
	// 配了 admit 的项目打守护命令名
	cfgPath, _, _ = e2eEnv(t, `, "admit": {"cmd": "bash gate.sh", "interval_sec": 60, "max_wait_sec": 600}`)
	_, out = cliRun(t, bin, "-c", cfgPath, "status")
	if !strings.Contains(out, "bash gate.sh") {
		t.Fatalf("status should name the guard command: %s", out)
	}
}

func TestStopThenRunStopsImmediately(t *testing.T) {
	bin := buildDriver(t)
	cfgPath, workdir, _ := e2eEnv(t, "")
	if code, _ := cliRun(t, bin, "-c", cfgPath, "stop"); code != 0 {
		t.Fatal("stop should exit 0")
	}
	if _, err := os.Stat(filepath.Join(workdir, "STOP")); err != nil {
		t.Fatalf("STOP file missing: %v", err)
	}
	writeQueue(t, workdir, []*Cell{{ID: "x", Kind: "run", Cmd: "echo hi", Verify: "true", Status: "pending"}})
	code, _ := cliRun(t, bin, "-c", cfgPath, "run")
	if code != 0 {
		t.Fatalf("run with STOP should exit 0, got %d", code)
	}
	q := readQueue(t, workdir)
	if q.Cells[0].Status != "pending" || q.Attempts != 0 {
		t.Fatalf("STOP must stop before any attempt: status=%s attempts=%d", q.Cells[0].Status, q.Attempts)
	}
	if _, err := os.Stat(filepath.Join(workdir, "NEEDS-ATTENTION.md")); err != nil {
		t.Fatalf("NEEDS-ATTENTION.md missing: %v", err)
	}
}
