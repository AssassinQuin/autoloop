// stream-json 流式执行与本机时间戳 live log 的契约：
// 1) shell 流式执行逐行实时回调（tail 得到格内推进）；2) 完成判定只认最后一个
// type=result 事件（stream-json 首行是 init，旧的首个 JSON 扫描会误判）；3) agent 格
// 每行的 stdout 事件带本机时间戳前缀落 workdir/logs/<cellID>.log。
package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 三行输出全部按序回调，合并输出与退出码同旧路径。
func TestRunViaShellStreamLines(t *testing.T) {
	var got []string
	out, code, timedOut, err := RunViaShellStreamCtx(context.Background(),
		"/bin/sh", "printf 'a\\nb\\nc\\n'", "", nil, nil, 10*time.Second,
		func(ln string) { got = append(got, ln) })
	if err != nil || timedOut || code != 0 {
		t.Fatalf("run failed: err=%v timedOut=%v code=%d", err, timedOut, code)
	}
	if strings.Join(got, "|") != "a|b|c" {
		t.Fatalf("lines should arrive in order, got %v", got)
	}
	if strings.TrimSpace(string(out)) != "a\nb\nc" {
		t.Fatalf("combined output should keep all lines, got %q", string(out))
	}
}

// 实时性：首行必须能在进程还活着时被回调收到（tail 的核心诉求）。
func TestRunViaShellStreamArrivesWhileRunning(t *testing.T) {
	first := make(chan string, 4)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _, _ = RunViaShellStreamCtx(context.Background(),
			"/bin/sh", "printf 'a\\n'; sleep 2; printf 'b\\n'", "", nil, nil, 20*time.Second,
			func(ln string) {
				select {
				case first <- ln:
				default:
				}
			})
	}()
	deadline := time.After(5 * time.Second)
	var head string
	select {
	case head = <-first:
	case <-deadline:
		t.Fatal("first stdout line must be delivered before the process exits")
		return
	}
	if head != "a" {
		t.Fatalf("first streamed line should be %q, got %q", "a", head)
	}
	<-done
}

// 完成判定：stream-json 里首个 JSON 是 init 事件——只认最后一个 type=result。
func TestExtractResultEventFromStream(t *testing.T) {
	out := []byte("{\"type\":\"system\",\"subtype\":\"init\",\"session_id\":\"s1\"}\n" +
		"{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"hi\"}]}}\n" +
		"{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"result\":\"done\"}\n")
	m, ok := ExtractResultEvent(out)
	if !ok {
		t.Fatal("result event must be found")
	}
	if m["result"] != "done" {
		t.Fatalf("should parse the result event, not an earlier one: %v", m)
	}
	if m["type"] != "result" {
		t.Fatalf("returned event type should be result, got %v", m["type"])
	}
}

// 无显式 result 事件时退回旧的混杂扫描（告警行、单对象输出兼容）。
func TestExtractResultEventFallback(t *testing.T) {
	out := []byte("[claude-code:warmup] {\"type\":\"result\",\"subtype\":\"success\",\"result\":\"ok\"}\n")
	m, ok := ExtractResultEvent(out)
	if !ok || m["result"] != "ok" {
		t.Fatalf("fallback scan should still find the result object, got ok=%v m=%v", ok, m)
	}
}

// agent 格：stdout 的每个 stream 事件带本机时间戳前缀实时落 workdir/logs/<cellID>.log。
func TestAgentCellStreamsLiveLog(t *testing.T) {
	cfg, selfExe := fakeEnv(t,
		"{\"type\":\"system\",\"subtype\":\"init\",\"session_id\":\"s1\"}\n"+
			"{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"result\":\"done\"}\n", "0")
	normal, _, _, _, _ := RunAgentCell(context.Background(), cfg, agentCell(), 3, "", selfExe, nil, "")
	if !normal {
		t.Fatal("stream events ending with a result event should count as normal end")
	}
	data, err := os.ReadFile(filepath.Join(cfg.Workdir, "logs", "c1.log"))
	if err != nil {
		t.Fatalf("live log missing: %v", err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if !strings.HasPrefix(lines[0], "=== attempt 3 ") {
		t.Fatalf("live log should open with an attempt header, got %q", lines[0])
	}
	if !strings.Contains(lines[1], `"subtype":"init"`) ||
		!reLineStamp.MatchString(lines[1]) {
		t.Fatalf("event lines should carry local timestamp prefix, got %q", lines[1])
	}
	last := lines[len(lines)-1]
	if !strings.Contains(last, `"result":"done"`) || !reLineStamp.MatchString(last) {
		t.Fatalf("result event should be stamped too, got %q", last)
	}
}
