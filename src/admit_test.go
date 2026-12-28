package main

// 机器守护的行为测试：立即放行、先拒后放（等待读数留痕）、超时、命令起不来。
import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func script(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "gate.sh")
	full := "#!/bin/sh\n" + body + "\n"
	if err := os.WriteFile(p, []byte(full), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestWaitAdmitPassFirstTry(t *testing.T) {
	p := script(t, `echo "load 42"; exit 0`)
	var lines []string
	err := WaitAdmit(context.Background(), AdmitCfg{Cmd: p, IntervalSec: 1, MaxWaitSec: 30}, func(f string, a ...any) {
		lines = append(lines, f)
	})
	if err != nil {
		t.Fatalf("pass first try: %v", err)
	}
	if len(lines) != 0 {
		t.Fatalf("immediate pass should print no waiting lines: %v", lines)
	}
}

func TestWaitAdmitFailThenPass(t *testing.T) {
	dir := t.TempDir()
	cnt := filepath.Join(dir, "once")
	gate := filepath.Join(dir, "gate.sh")
	body := "#!/bin/sh\nif [ -f " + cnt + " ]; then exit 0; else touch " + cnt + "; exit 1; fi\n"
	if err := os.WriteFile(gate, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	var lines []string
	err := WaitAdmit(context.Background(), AdmitCfg{Cmd: gate, IntervalSec: 1, MaxWaitSec: 20}, func(f string, a ...any) {
		lines = append(lines, f)
	})
	if err != nil {
		t.Fatalf("fail-then-pass: %v", err)
	}
	if len(lines) < 1 {
		t.Fatalf("waiting loop must leave trace lines, got none")
	}
	if !strings.Contains(lines[0], "admit waiting") {
		t.Fatalf("trace line format wrong: %q", lines[0])
	}
}

func TestWaitAdmitTimeout(t *testing.T) {
	p := script(t, `exit 1`)
	start := time.Now()
	err := WaitAdmit(context.Background(), AdmitCfg{Cmd: p, IntervalSec: 1, MaxWaitSec: 1}, func(string, ...any) {})
	if !errors.Is(err, errAdmitTimeout) {
		t.Fatalf("want errAdmitTimeout, got %v", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("timeout should fire near MaxWaitSec=1, took %v", d)
	}
}

func TestWaitAdmitBrokenCommand(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-gate.sh")
	start := time.Now()
	err := WaitAdmit(context.Background(), AdmitCfg{Cmd: missing, IntervalSec: 1, MaxWaitSec: 2}, func(string, ...any) {})
	if !errors.Is(err, errAdmitTimeout) {
		t.Fatalf("missing command should count as not-admitted: %v", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("broken command must not hang: took %v", d)
	}
}

func TestWaitAdmitSixtySecCap(t *testing.T) {
	// 60s 硬超时按非 0 记：命令睡 90s、总窗 120s——应在 ~60s 被掐断判非 0，
	// 但测试等不了 60s：只验证「单次尝试超时会被掐断且不 panic」，窗口给 3s。
	p := script(t, `sleep 90`)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := WaitAdmit(ctx, AdmitCfg{Cmd: p, IntervalSec: 1, MaxWaitSec: 120}, func(string, ...any) {})
	if !errors.Is(err, errAdmitTimeout) {
		t.Fatalf("context cancel should end in errAdmitTimeout, got %v", err)
	}
}
