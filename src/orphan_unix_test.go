//go:build !windows

package main

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// 超时回收｜独立会话的孙进程占住管道｜杀组后由 WaitDelay 限时返回。
func TestWaitDelayBoundsOrphanPipe(t *testing.T) {
	if os.Getenv("AUTOLOOP_TEST_ORPHAN") == "1" {
		if _, err := syscall.Setsid(); err != nil {
			t.Fatal(err)
		}
		fmt.Println("session-ready")
		time.Sleep(10 * time.Second)
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	out, _, timedOut, err := RunViaShell("/bin/sh", `"$TEST_BINARY" -test.run='^TestWaitDelayBoundsOrphanPipe$' & exec sleep 30`, "", []string{"AUTOLOOP_TEST_ORPHAN=1", "TEST_BINARY=" + exe}, 700*time.Millisecond)
	elapsed := time.Since(start)
	if !timedOut || err != nil || !strings.Contains(string(out), "session-ready") || elapsed < 2*time.Second || elapsed > 5*time.Second {
		t.Fatalf("timeout=%v err=%v elapsed=%v output=%s", timedOut, err, elapsed, out)
	}
}
