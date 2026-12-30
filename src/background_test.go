package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBackgroundHandoff(t *testing.T) {
	bin := buildDriver(t)
	for _, fail := range []bool{false, true} {
		path, wd, root := e2eEnv(t, `, "max_retries":1`)
		verify := "true"
		if fail {
			verify = "echo evidence-required; exit 1"
		}
		// 只有启动方拿回控制权后才放行，防止把前台等待误测成异步成功。
		writeQueue(t, wd, []*Cell{{ID: "one", Title: "one", Kind: "run", Cmd: "for i in $(seq 1 100); do test -f released && exit 0; sleep 0.1; done; exit 1", Verify: verify, Status: "pending"}})
		confirmTestPlan(t, bin, path)
		run := func(args ...string) (int, string) { return cliRun(t, bin, append([]string{"-c", path}, args...)...) }
		code, out := run("run", "--supervised", "--background")
		fields := strings.Fields(out)
		if code != 0 || len(fields) < 2 || fields[0] != "AUTOLOOP_BACKGROUND" || !ticketName.MatchString(fields[1]) || !strings.Contains(out, "运行中") {
			t.Fatal(code, out)
		}
		id := fields[1]
		if code, out = run("run", "--supervised", "--background"); code != 3 || !strings.Contains(out, "项目已有") {
			t.Fatal(code, out)
		}
		if code, out = run("status", "--ticket", id); code != 0 || !strings.Contains(out, "运行中") {
			t.Fatal(code, out)
		}
		if err := os.WriteFile(filepath.Join(root, "released"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		until := time.Now().Add(5 * time.Second)
		for time.Now().Before(until) {
			code, out = run("status", "--ticket", id)
			if code != 0 || strings.Contains(out, "已退出") {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if fail {
			if code != 3 || !strings.Contains(out, "AUTOLOOP_DECISION_REQUIRED") || !strings.Contains(out, "evidence-required") {
				t.Fatal(code, out)
			}
		} else if code != 0 || !strings.Contains(out, "退出码 0") || !strings.Contains(out, "执行和验收均通过") || readQueue(t, wd).Cells[0].Status != "done" {
			t.Fatal(code, out)
		}
		if code, _ = run("status", "--ticket", "../run-1"); code == 0 {
			t.Fatal("unsafe ticket")
		}
	}
}

func TestBackgroundLostResult(t *testing.T) {
	bin := buildDriver(t)
	path, _, root := e2eEnv(t, "")
	dir := filepath.Join(root, ".autoloop", "supervision", filepath.Base(path), "run-123")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "events.log"), []byte("partial\n"), 0600); err != nil {
		t.Fatal(err)
	}
	code, out := cliRun(t, bin, "-c", path, "status", "--ticket", "run-123")
	if code != 3 || !strings.Contains(out, "AUTOLOOP_DECISION_REQUIRED") || !strings.Contains(out, "monitor-lost") {
		t.Fatal(code, out)
	}
}
