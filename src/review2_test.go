// 第二份外部评审（2026-12-28，基于 b4059a3）的回归测试：
// 重试证据、subtype 判级、残留文件清理、blocked 队首、全格重读合并、
// id 校验、WaitDelay、路径引号、相对路径基准、rune 截断。
package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// R1: 重试格必须把上次验证尾部带进提示词证据（旧实现看 Status=="red"，但建提示词时已是 running）。
func TestLastFailNoteOnRetry(t *testing.T) {
	cell := &Cell{ID: "r1", Status: "running", Retries: 1, Note: "verify exit=7\ntail line"}
	if got := lastFailNote(cell); !strings.Contains(got, "verify exit=7") {
		t.Fatalf("retry cell should carry last fail note, got %q", got)
	}
	cell.Retries = 0
	if got := lastFailNote(cell); got != "" {
		t.Fatalf("first attempt must not carry last fail, got %q", got)
	}
}

// R2: 轮数用满（error_max_turns，新版 claude 带 is_error:true）按格子红走，不是基础设施故障。
func TestResultMaxTurnsIsNotInfra(t *testing.T) {
	if resultLooksInfra(map[string]any{"subtype": "error_max_turns", "is_error": true}) {
		t.Fatal("error_max_turns must not be infra (design §7.7: 轮数用满算红)")
	}
	if !resultLooksInfra(map[string]any{"is_error": true}) {
		t.Fatal("plain is_error:true must stay infra")
	}
	if resultLooksInfra(map[string]any{"is_error": false}) || resultLooksInfra(map[string]any{}) {
		t.Fatal("non-error results must not be infra")
	}
}

func TestAgentMaxTurnsEndsNormally(t *testing.T) {
	cfg, selfExe := fakeEnv(t, "{\"type\":\"result\",\"subtype\":\"error_max_turns\",\"is_error\":true,\"result\":\"hit turn limit\"}\n", "0")
	normal, _, _, _, _ := RunAgentCell(context.Background(), cfg, agentCell(), 1, "", selfExe, nil)
	if !normal {
		t.Fatal("error_max_turns should be a normal end (cell goes to verify/red), not infra")
	}
}

// R3: 新一次 run 清掉残留 STOP / 旧面板，格开跑清掉旧 GIVEUP——人修好重跑不再空转。
func TestRunClearsStaleStopGiveupAndPanel(t *testing.T) {
	bin := buildDriver(t)
	cfgPath, workdir, _ := e2eEnv(t, `, "min_window": 2`)
	if code, _ := cliRun(t, bin, "-c", cfgPath, "stop"); code != 0 {
		t.Fatal("stop should exit 0")
	}
	if err := os.WriteFile(filepath.Join(workdir, "GIVEUP-x.md"), []byte("旧一轮的放弃理由"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workdir, "NEEDS-ATTENTION.md"), []byte("旧面板"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeQueue(t, workdir, []*Cell{
		{ID: "x", Kind: "run", Cmd: "echo hi", Verify: "true", Status: "pending"},
		{ID: "y", Kind: "run", Cmd: "echo yo", Verify: "true", Status: "pending"},
	})
	if code, _ := cliRun(t, bin, "-c", cfgPath, "run"); code != 0 {
		t.Fatal("run should proceed after clearing stale STOP")
	}
	q := readQueue(t, workdir)
	if q.Cells[0].Status != "done" || q.Cells[1].Status != "done" {
		t.Fatalf("cells should have run after clearing stale STOP: %s %s", q.Cells[0].Status, q.Cells[1].Status)
	}
	for _, f := range []string{"STOP", "GIVEUP-x.md"} {
		if _, err := os.Stat(filepath.Join(workdir, f)); !os.IsNotExist(err) {
			t.Fatalf("%s should be cleared at start: %v", f, err)
		}
	}
	// 队列排空后驱动器会写新的 queue-empty 面板——旧内容必须不在其中
	if data, err := os.ReadFile(filepath.Join(workdir, "NEEDS-ATTENTION.md")); err == nil && strings.Contains(string(data), "旧面板") {
		t.Fatal("stale panel content should be cleared at start")
	}
}

// R4: 重启后队首 blocked 即停——不跳格跨重启成立。
func TestBlockedHeadStopsOnRestart(t *testing.T) {
	q := &Queue{Cells: []*Cell{
		{ID: "d", Status: "done"}, {ID: "b", Status: "blocked"}, {ID: "p", Status: "pending"},
	}}
	if got := q.BlockedHead(); got != "b" {
		t.Fatalf("blocked head should be found: %q", got)
	}
	q = &Queue{Cells: []*Cell{{ID: "d", Status: "done"}, {ID: "p", Status: "pending"}}}
	if got := q.BlockedHead(); got != "" {
		t.Fatalf("runnable head is not blocked: %q", got)
	}
	bin := buildDriver(t)
	cfgPath, workdir, _ := e2eEnv(t, "")
	writeQueue(t, workdir, []*Cell{
		{ID: "b", Kind: "run", Cmd: "echo blocked", Verify: "true", Status: "blocked", Retries: 3},
		{ID: "c", Kind: "run", Cmd: "echo later", Verify: "true", Status: "pending"},
	})
	if code, _ := cliRun(t, bin, "-c", cfgPath, "run"); code != 0 {
		t.Fatalf("blocked head should stop cleanly: %d", code)
	}
	q2 := readQueue(t, workdir)
	if q2.Cells[1].Status != "pending" {
		t.Fatalf("must not skip a blocked head: %s", q2.Cells[1].Status)
	}
	if data, err := os.ReadFile(filepath.Join(workdir, "NEEDS-ATTENTION.md")); err != nil || !strings.Contains(string(data), "b") {
		t.Fatalf("panel should name the blocked cell: %q %v", data, err)
	}
}

// R6: 装载校验补 id 口径——重复 id 与带路径分隔符的 id（会借 GIVEUP/log 文件名写出 workdir）。
func TestLoadQueueRejectsBadCellIDs(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "queue.json")
	good := `"kind":"run","cmd":"x","verify":"true","status":"pending"`
	if err := os.WriteFile(p, []byte(`{"cells":[{"id":"a",`+good+`},{"id":"a",`+good+`}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadQueue(p); err == nil || !strings.Contains(err.Error(), "duplicate id") {
		t.Fatalf("duplicate id should be rejected: %v", err)
	}
	if err := os.WriteFile(p, []byte(`{"cells":[{"id":"../evil",`+good+`}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadQueue(p); err == nil || !strings.Contains(err.Error(), "path separator") {
		t.Fatalf("path-ish id should be rejected: %v", err)
	}
}

// R7: 超时杀组后孙进程攥住输出管道，WaitDelay 兜底——等待有上界。
func TestWaitDelayBoundsOrphanPipe(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not in PATH")
	}
	shell, err := ResolveShell("/bin/sh")
	if err != nil {
		t.Skip("no /bin/sh")
	}
	start := time.Now()
	_, _, timedOut, err := RunViaShell(shell,
		`python3 -c "import os, time; os.setsid(); time.sleep(10)" & exec sleep 30`,
		"", nil, 700*time.Millisecond)
	if !timedOut || err != nil {
		t.Fatalf("timeout expected: timedOut=%v err=%v", timedOut, err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("WaitDelay should bound the pipe wait, took %v", d)
	}
}

func TestQuoteIfNeeded(t *testing.T) {
	cases := map[string]string{
		"/w/mcp-allow-1.json": "/w/mcp-allow-1.json",
		"/w/with space.json":  "'/w/with space.json'",
		"/w/i't's.json":       `'/w/i'\''t'\''s.json'`,
		"/w/$(rm -rf).json":   "'/w/$(rm -rf).json'",
	}
	for in, want := range cases {
		if got := quoteIfNeeded(in); got != want {
			t.Fatalf("quoteIfNeeded(%q) = %q, want %q", in, got, want)
		}
	}
}

// R5: 任何格跑完都重读合并；外来格一律 pending，已知 id 状态归驱动器。
func TestReloadMergedAddsForeignCellsAsPending(t *testing.T) {
	r := testRunner(t)
	r.queue.Cells = []*Cell{{ID: "a", Kind: "run", Status: "running", Retries: 2, Note: "n"}}
	writeQueue(t, r.workdir, []*Cell{
		{ID: "a", Kind: "run", Cmd: "x", Verify: "true", Status: "done"},
		{ID: "new1", Kind: "run", Cmd: "x", Verify: "true", Status: "pending"},
		{ID: "bad", Kind: "run", Cmd: "x", Verify: "true", Status: "done"},
	})
	if err := r.reloadMerged(filepath.Join(r.workdir, "queue.json"), "a"); err != nil {
		t.Fatal(err)
	}
	if len(r.queue.Cells) != 3 {
		t.Fatalf("foreign cells should be appended, got %d", len(r.queue.Cells))
	}
	for _, c := range r.queue.Cells {
		switch c.ID {
		case "a":
			if c.Status != "running" || c.Retries != 2 {
				t.Fatalf("known id keeps driver-owned state: %+v", c)
			}
		case "bad":
			if c.Status != "pending" {
				t.Fatalf("foreign cell must be forced pending: %+v", c)
			}
		}
	}
}

// TestReloadMergedDeletion：盘上删掉的格以盘为准从内存移除（queue rm 的格曾被内存态复活，
// 2026-12-28 hachat 实测）；在跑格例外——它不在盘上是 save 时机，不是被删。
func TestReloadMergedDeletion(t *testing.T) {
	r := testRunner(t)
	r.queue.Cells = []*Cell{
		{ID: "keep", Kind: "run", Status: "done"},
		{ID: "removed", Kind: "run", Status: "blocked"},
		{ID: "running", Kind: "agent", Status: "running"},
	}
	writeQueue(t, r.workdir, []*Cell{
		{ID: "keep", Kind: "run", Cmd: "x", Verify: "true", Status: "done"},
	})
	if err := r.reloadMerged(filepath.Join(r.workdir, "queue.json"), "running"); err != nil {
		t.Fatal(err)
	}
	if len(r.queue.Cells) != 2 {
		t.Fatalf("deleted cell should not resurrect: %d cells", len(r.queue.Cells))
	}
	for _, c := range r.queue.Cells {
		if c.ID == "removed" {
			t.Fatal("removed cell resurrected from memory state")
		}
	}
	if r.queue.Cells[1].ID != "running" {
		t.Fatalf("running cell must survive reload, got %s", r.queue.Cells[1].ID)
	}
}

// R14: 相对路径以配置文件所在目录为基准——从任何目录调用都指向同一份状态。
func TestConfigPathsRelativeToConfigDir(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "autoloop.json")
	body := `{"workdir":"work","binding":"binding.md","shell":"/bin/sh","agent":{"cmd":"claude","permission_mode":"dontAsk"}}`
	if err := os.WriteFile(cfgPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Workdir != filepath.Join(dir, "work") {
		t.Fatalf("workdir should resolve under config dir: %q", cfg.Workdir)
	}
	if cfg.Binding != filepath.Join(dir, "binding.md") {
		t.Fatalf("binding should resolve under config dir: %q", cfg.Binding)
	}
	if cfg.Root != dir {
		t.Fatalf("root is config dir: %q", cfg.Root)
	}
}

// R17: 面板 note 按 rune 截断，中文不出现乱码。
func TestPanelNoteTruncatesByRune(t *testing.T) {
	r := testRunner(t)
	r.queue.Cells = []*Cell{{ID: "c", Kind: "run", Status: "red", Retries: 1, Note: strings.Repeat("汉", 100)}}
	p := r.renderPanel()
	if strings.ContainsRune(p, '�') {
		t.Fatalf("rune cut must not produce mojibake: %q", p)
	}
	if !strings.Contains(p, "…") {
		t.Fatalf("long note should be truncated with ellipsis")
	}
}
