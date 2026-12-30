package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func reviewTestPlan(t *testing.T, bin, path string, args ...string) string {
	t.Helper()
	code, out := cliRun(t, bin, append([]string{"-c", path, "review"}, args...)...)
	_, id, ok := strings.Cut(out, "review-id ")
	if code != 0 || !ok {
		t.Fatalf("review: %d %s", code, out)
	}
	return strings.TrimSpace(id)
}
func confirmTestPlan(t *testing.T, bin, path string, args ...string) {
	t.Helper()
	id := reviewTestPlan(t, bin, path, args...)
	if code, out := cliRun(t, bin, append([]string{"-c", path, "confirm", id}, args...)...); code != 0 {
		t.Fatalf("confirm: %d %s", code, out)
	}
}

func TestApprovalBeforeRun(t *testing.T) {
	bin := buildDriver(t)
	path, wd, root := e2eEnv(t, `, "preflight":["touch prechecked"]`)
	writeQueue(t, wd, []*Cell{{Kind: "run", ID: "once", Cmd: "touch executed", Verify: "true", Status: "pending"}})
	put := func(p string) {
		if err := os.WriteFile(p, []byte("新约定"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	stop := filepath.Join(wd, "STOP")
	put(stop)
	id := reviewTestPlan(t, bin, path)
	put(filepath.Join(root, "AGENTS.md"))
	if code, _ := cliRun(t, bin, "-c", path, "confirm", id); code == 0 {
		t.Fatal("stale confirmation")
	}
	if code, out := cliRun(t, bin, "-c", path, "run", "--supervised"); code != 3 || !strings.Contains(out, "待用户确认") {
		t.Fatal(code, out)
	}
	if _, err := os.Stat(stop); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"prechecked", "executed"} {
		if _, err := os.Stat(filepath.Join(root, f)); !os.IsNotExist(err) {
			t.Fatal(f)
		}
	}
	confirmTestPlan(t, bin, path)
	for i := 0; i < 2; i++ {
		if code, out := cliRun(t, bin, "-c", path, "run"); code != 0 {
			t.Fatal(code, out)
		}
	}
	put(filepath.Join(root, "binding.md"))
	if code, _ := cliRun(t, bin, "-c", path, "run"); code == 0 {
		t.Fatal("changed binding accepted")
	}
}

func TestApprovalInitPreferences(t *testing.T) {
	bin := buildDriver(t)
	root := t.TempDir()
	path := testConfigPath(t, root)
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module demo"), 0600); err != nil {
		t.Fatal(err)
	}
	code, out := cliRun(t, bin, "-c", path, "init", "--provider", "codex", "--preferences", "用户要求：仅用标准库", "--goal", "验证配置", "--verify", "true")
	for _, s := range []string{"用户要求：仅用标准库", "go vet", "验证配置", "待用户确认", "示例", "codex"} {
		if code != 0 || !strings.Contains(out, s) {
			t.Fatal(code, out)
		}
	}
	if code, _ := cliRun(t, bin, "-c", path, "run"); code == 0 {
		t.Fatal("init must not approve")
	}
}
func TestApprovalChangesDuringPreflight(t *testing.T) {
	bin := buildDriver(t)
	path, wd, root := e2eEnv(t, `,"preflight":["echo changed > AGENTS.md"]`)
	writeQueue(t, wd, []*Cell{{Kind: "run", ID: "test", Cmd: "touch ran", Verify: "true", Status: "pending"}})
	confirmTestPlan(t, bin, path)
	if code, out := cliRun(t, bin, "-c", path, "run", "--supervised"); code != 3 || !strings.Contains(out, "规范已变化") {
		t.Fatal(code, out)
	}
	if _, err := os.Stat(filepath.Join(root, "ran")); !os.IsNotExist(err) {
		t.Fatal("ran with changed rules")
	}
}

// 运行中的普通任务不能偷偷追加未经确认的执行命令。
func TestApprovalQueueChange(t *testing.T) {
	bin := buildDriver(t)
	path, wd, root := e2eEnv(t, "")
	writeQueue(t, wd, []*Cell{{Kind: "run", ID: "first", Cmd: `"$AUTOLOOP" -c "$CFG" queue add --kind run --cmd 'touch unexpected' --verify true second`, Verify: "true", Status: "pending"}})
	if code := runDriverEnv(t, bin, path, map[string]string{"AUTOLOOP": bin, "CFG": path}); code == 0 {
		t.Fatal("queue change accepted")
	}
	q := readQueue(t, wd)
	if len(q.Cells) != 2 || q.Cells[1].Status != "pending" {
		t.Fatal(q)
	}
	if _, err := os.Stat(filepath.Join(root, "unexpected")); !os.IsNotExist(err) {
		t.Fatal("unapproved task ran")
	}
	if code, _ := cliRun(t, bin, "-c", path, "run"); code == 0 {
		t.Fatal("changed queue resumed")
	}
}
