package main

// 状态机转移的纯测试：不起任何会话，直接打判定函数。
// 九种转移各自断言队列状态、journal 行、停机原因。
import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testRunner(t *testing.T) *runner {
	t.Helper()
	dir := t.TempDir()
	return &runner{
		cfg: Config{Workdir: dir, Shell: "/bin/sh", MinWindow: 5, MaxAttempts: 1000, MaxRetries: 3,
			Agent: AgentCfg{Cmd: "fake", PermissionMode: "auto", MaxTurns: 10}},
		queue:   &Queue{Cells: []*Cell{{ID: "c1", Kind: "run", Status: "pending"}, {ID: "c2", Kind: "run", Status: "pending"}}},
		workdir: dir,
		logf:    func(string, ...any) {},
	}
}

func readJournalKinds(t *testing.T, r *runner) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(r.workdir, "journal.jsonl"))
	if err != nil {
		return nil
	}
	var kinds []string
	for _, ln := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var e JournalEntry
		if json.Unmarshal([]byte(ln), &e) == nil {
			kinds = append(kinds, e.Kind)
		}
	}
	return kinds
}

func TestNextPicksFirstWorkable(t *testing.T) {
	r := testRunner(t)
	if got := r.queue.Next(); got == nil || got.ID != "c1" {
		t.Fatalf("Next should pick c1, got %+v", got)
	}
	r.queue.Cells[0].Status = "red"
	if got := r.queue.Next(); got == nil || got.ID != "c1" {
		t.Fatalf("red head must be retried before later cells (不跳格): %+v", got)
	}
	r.queue.Cells[0].Status = "blocked"
	if got := r.queue.Next(); got == nil || got.ID != "c2" {
		t.Fatalf("blocked is skipped: %+v", got)
	}
	r.queue.Cells[1].Status = "done"
	if r.queue.Next() != nil {
		t.Fatal("exhausted queue should return nil")
	}
}

func TestLiveCountExcludesDoneBlockedRefill(t *testing.T) {
	r := testRunner(t)
	r.queue.Cells = []*Cell{
		{ID: "a", Status: "pending"},
		{ID: "b", Status: "red"},
		{ID: "c", Status: "done"},
		{ID: "d", Status: "blocked"},
		{ID: "r1", Kind: "refill", Status: "pending"},
	}
	if got := r.queue.LiveCount(); got != 2 {
		t.Fatalf("LiveCount should be 2 (done/blocked/refill excluded), got %d", got)
	}
}

func TestApplyOutcomeAccumulatesUsage(t *testing.T) {
	// Token 用量：会话用量随结论累计进队列（queue.json 唯一状态源，重启续计），
	// journal 行同步带上本次用量
	r := testRunner(t)
	cell := &Cell{ID: "c1", Kind: "agent", Status: "running"}
	r.applyOutcome(cell, outcome{kind: "pass", usage: SessionUsage{InputTokens: 10, OutputTokens: 20}})
	r.applyOutcome(cell, outcome{kind: "cell-red", usage: SessionUsage{InputTokens: 5, OutputTokens: 8}})
	if r.queue.InputTokens != 15 || r.queue.OutputTokens != 28 {
		t.Fatalf("usage should accumulate on the queue: in=%v out=%v", r.queue.InputTokens, r.queue.OutputTokens)
	}
	data, err := os.ReadFile(filepath.Join(r.workdir, "journal.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"cost_usd"`) || !strings.Contains(string(data), `"input_tokens":10`) {
		t.Fatalf("journal entry should carry usage: %s", data)
	}
}

func TestRenderPanelTokens(t *testing.T) {
	// 面板要露出Token 用量行：有用量才出现，零值不占行
	r := testRunner(t)
	r.queue.InputTokens = 100
	r.queue.OutputTokens = 200
	panel := r.renderPanel()
	if !strings.Contains(panel, "Token 用量") || !strings.Contains(panel, "输入 100 tok，输出 200 tok") {
		t.Fatalf("panel should show the ledger: %s", panel)
	}
	r2 := testRunner(t)
	if strings.Contains(r2.renderPanel(), "Token 用量") {
		t.Fatalf("zero usage must not render a ledger line: %s", r2.renderPanel())
	}
}

func TestApplyOutcomePass(t *testing.T) {
	r := testRunner(t)
	r.queue.Cells[0].Status = "running"
	stop := r.applyOutcome(r.queue.Cells[0], outcome{kind: "pass", tail: "ok", logPath: "l1"})
	if stop != "" || r.queue.Cells[0].Status != "done" {
		t.Fatalf("pass: stop=%q status=%s", stop, r.queue.Cells[0].Status)
	}
	kinds := readJournalKinds(t, r)
	if len(kinds) != 1 || kinds[0] != "pass" {
		t.Fatalf("journal should record pass: %v", kinds)
	}
}

func TestApplyOutcomeCellRedThenBlocked(t *testing.T) {
	r := testRunner(t)
	r.queue.Cells[0].Status = "running"
	stop := r.applyOutcome(r.queue.Cells[0], outcome{kind: "cell-red", tail: "verify exit=7", logPath: "l1"})
	if stop != "" || r.queue.Cells[0].Status != "red" || r.queue.Cells[0].Retries != 1 {
		t.Fatalf("first red: stop=%q status=%s retries=%d", stop, r.queue.Cells[0].Status, r.queue.Cells[0].Retries)
	}
	// MaxRetries=3：第 4 次红触顶
	for i := 0; i < 2; i++ {
		r.queue.Cells[0].Status = "running"
		if stop = r.applyOutcome(r.queue.Cells[0], outcome{kind: "cell-red"}); stop != "" {
			t.Fatalf("red %d should not stop: %q", i+2, stop)
		}
	}
	r.queue.Cells[0].Status = "running"
	stop = r.applyOutcome(r.queue.Cells[0], outcome{kind: "cell-red"})
	if stop != "max_retries" || r.queue.Cells[0].Status != "blocked" {
		t.Fatalf("retired cell: stop=%q status=%s", stop, r.queue.Cells[0].Status)
	}
}

func TestApplyOutcomeInfra(t *testing.T) {
	r := testRunner(t)
	r.queue.Cells[0].Retries = 2 // infra 不许消耗重试数
	r.queue.Cells[0].Status = "running"
	stop := r.applyOutcome(r.queue.Cells[0], outcome{kind: "infra"})
	if stop != "" || r.queue.Cells[0].Status != "pending" || r.queue.Cells[0].Retries != 2 {
		t.Fatalf("infra: stop=%q status=%s retries=%d", stop, r.queue.Cells[0].Status, r.queue.Cells[0].Retries)
	}
	r.queue.Cells[0].Status = "running"
	if stop = r.applyOutcome(r.queue.Cells[0], outcome{kind: "infra"}); stop != "infra-2" {
		t.Fatalf("second consecutive infra should stop: %q", stop)
	}
	// 一次正常结束清零
	r2 := testRunner(t)
	r2.consecutiveInfra = 1
	r2.queue.Cells[0].Status = "running"
	if stop = r2.applyOutcome(r2.queue.Cells[0], outcome{kind: "pass"}); stop != "" || r2.consecutiveInfra != 0 {
		t.Fatalf("normal end must reset infra streak: stop=%q streak=%d", stop, r2.consecutiveInfra)
	}
}

func TestApplyOutcomeGiveup(t *testing.T) {
	r := testRunner(t)
	r.queue.Cells[0].Status = "running"
	stop := r.applyOutcome(r.queue.Cells[0], outcome{kind: "giveup"})
	if stop != "giveup" || r.queue.Cells[0].Status != "blocked" {
		t.Fatalf("giveup: stop=%q status=%s", stop, r.queue.Cells[0].Status)
	}
}

func TestBudgetAndStopFile(t *testing.T) {
	r := testRunner(t)
	r.queue.Attempts = r.cfg.MaxAttempts
	if stop := r.budgetExceeded(); stop != "max_attempts" {
		t.Fatalf("at budget: %q", stop)
	}
	r.queue.Attempts = r.cfg.MaxAttempts - 1
	if stop := r.budgetExceeded(); stop != "" {
		t.Fatalf("under budget should allow: %q", stop)
	}
	if stop := r.stopFilePresent(); stop != "" {
		t.Fatalf("no STOP file yet: %q", stop)
	}
	if err := os.WriteFile(filepath.Join(r.workdir, "STOP"), []byte("halt"), 0o644); err != nil {
		t.Fatal(err)
	}
	if stop := r.stopFilePresent(); stop != "stop-file" {
		t.Fatalf("STOP file should stop: %q", stop)
	}
}

func TestStopIfDecides(t *testing.T) {
	r := testRunner(t)
	cell := &Cell{ID: "s1", StopIf: "exit 0"}
	if stop, _ := r.runStopIf(context.Background(), cell); stop != "stop_if" {
		t.Fatalf("stop_if exit 0 should stop: %q", stop)
	}
	cell.StopIf = "exit 1"
	if stop, _ := r.runStopIf(context.Background(), cell); stop != "" {
		t.Fatalf("stop_if exit 1 should continue: %q", stop)
	}
	r.supervised = true
	cell.StopIf = "echo broken; exit 2"
	if stop, detail := r.runStopIf(context.Background(), cell); stop != "stop-check-error" || !strings.Contains(detail, "broken") {
		t.Fatalf("%q %q", stop, detail)
	}
	cell.StopIf = ""
	if stop, _ := r.runStopIf(context.Background(), cell); stop != "" {
		t.Fatalf("no stop_if should continue: %q", stop)
	}
}

func TestRefillInsertion(t *testing.T) {
	r := testRunner(t)
	// MinWindow=5，活格 2：第一格被消费后必然触发
	r.queue.Cells = []*Cell{{ID: "a", Status: "pending"}}
	if !r.needsRefill() {
		t.Fatal("1 live < 5 should need refill")
	}
	if !r.insertRefill("/abs/autoloop") {
		t.Fatal("insert should happen")
	}
	cell := r.queue.Cells[len(r.queue.Cells)-1]
	if cell.Kind != "refill" || cell.Verify != "" {
		t.Fatalf("refill cell shape wrong: %+v", cell)
	}
	if !strings.Contains(cell.Brief, "/abs/autoloop") {
		t.Fatalf("refill brief should carry selfExe: %s", cell.Brief)
	}
	if r.insertRefill("/abs/autoloop") {
		t.Fatal("second refill must not duplicate while one is open")
	}
	if got := r.queue.LiveCount(); got != 1 {
		t.Fatalf("refill must not count itself as live: %d", got)
	}
}

func TestRunEntryCorruptQueue(t *testing.T) {
	dir := t.TempDir()
	cfgPath := testConfigPath(t, dir)
	// workdir 用绝对路径：Run 按自己进程的 cwd 解析相对路径（生产语义如此）
	cfgBody := fmt.Sprintf(`{"workdir":%q,"binding":"b.md","shell":"/bin/sh","agent":{"cmd":"x","permission_mode":"auto"}}`, filepath.Join(dir, ".autoloop", "state", "wd"))
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".autoloop", "state", "wd"), 0o755); err != nil {
		t.Fatal(err)
	}
	// 坏 queue 在 Run 入口报错带行号，绝不 panic、绝不静默当空队列
	if err := os.WriteFile(filepath.Join(dir, ".autoloop", "state", "wd", "queue.json"), []byte("{\"cells\": [{\"id\""), 0o644); err != nil {
		t.Fatal(err)
	}
	err := Run(context.Background(), cfgPath)
	if err == nil || !strings.Contains(err.Error(), "line") {
		t.Fatalf("Run must refuse a corrupt queue with a line number: %v", err)
	}
}
