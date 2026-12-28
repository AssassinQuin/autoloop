package main

// RunViaShell 的行为测试：输出、退出码、超时杀进程组、env 追加、引号与 $ 不炸。
import (
	"strings"
	"testing"
	"time"
)

func TestRunViaShellOutput(t *testing.T) {
	out, code, timedOut, err := RunViaShell("/bin/sh", "echo hello", "", nil, 10*time.Second)
	if err != nil {
		t.Fatalf("spawn error: %v", err)
	}
	if code != 0 || timedOut {
		t.Fatalf("code=%d timedOut=%v", code, timedOut)
	}
	if !strings.Contains(string(out), "hello") {
		t.Fatalf("output missing hello: %q", string(out))
	}
}

func TestRunViaShellExitCode(t *testing.T) {
	_, code, timedOut, err := RunViaShell("/bin/sh", "exit 3", "", nil, 10*time.Second)
	if err != nil {
		t.Fatalf("spawn error: %v", err)
	}
	if code != 3 || timedOut {
		t.Fatalf("want exit 3 clean, got code=%d timedOut=%v", code, timedOut)
	}
}

func TestRunViaShellTimeoutKills(t *testing.T) {
	start := time.Now()
	out, code, timedOut, err := RunViaShell("/bin/sh", "sleep 30; echo late", "", nil, 1*time.Second)
	if err != nil {
		t.Fatalf("spawn error: %v", err)
	}
	if !timedOut {
		t.Fatalf("want timedOut, got code=%d out=%q", code, string(out))
	}
	if code == 0 {
		t.Fatalf("timed-out run must not report exit 0")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("kill must be prompt, took %v", d)
	}
}

func TestRunViaShellEnvAppend(t *testing.T) {
	out, _, _, err := RunViaShell("/bin/sh", "echo $FOO", "", []string{"FOO=bar"}, 10*time.Second)
	if err != nil {
		t.Fatalf("spawn error: %v", err)
	}
	if !strings.Contains(string(out), "bar") {
		t.Fatalf("appended env not visible: %q", string(out))
	}
}

func TestRunViaShellQuoting(t *testing.T) {
	out, code, _, err := RunViaShell("/bin/sh", `echo "a b" $HOME`, "", nil, 10*time.Second)
	if err != nil || code != 0 {
		t.Fatalf("quoting broken: err=%v code=%d", err, code)
	}
	if !strings.Contains(string(out), "a b") {
		t.Fatalf("quoted arg mangled: %q", string(out))
	}
}

func TestRunViaShellWorkDir(t *testing.T) {
	dir := t.TempDir()
	out, _, _, err := RunViaShell("/bin/sh", "pwd", dir, nil, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), dir) {
		t.Fatalf("workdir not honored: %q vs %q", string(out), dir)
	}
}

func TestResolveShell(t *testing.T) {
	s, err := ResolveShell("/bin/sh")
	if err != nil || s != "/bin/sh" {
		t.Fatalf("absolute path passthrough broken: %s %v", s, err)
	}
	s, err = ResolveShell("sh")
	if err != nil || s == "" {
		t.Fatalf("name lookup broken: %s %v", s, err)
	}
	if _, err := ResolveShell("/no/such/shell-xyz"); err == nil {
		t.Fatal("missing shell should error")
	}
}
