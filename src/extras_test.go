// 第二批改造的契约：extra_args 透传、live log 节流、attempt 按 add 重置、
// 预算超时、静默警告、tools_used 审计。
package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// —— 1. extra_args 逐字追加在旗标末尾 ——

func TestAgentExtraArgsPassthrough(t *testing.T) {
	cfg, selfExe := fakeEnv(t, "{\"type\":\"result\",\"result\":\"ok\"}\n", "0")
	cfg.Agent.ExtraArgs = []string{"--model", "glm-5.3", "--fallback-model", "glm-4"}
	normal, _, _, _, _ := RunAgentCell(context.Background(), cfg, agentCell(), 1, "", selfExe, nil)
	if !normal {
		t.Fatal("setup should end normally")
	}
	args, err := os.ReadFile(cfg.Env["ARGS_OUT"])
	if err != nil {
		t.Fatal(err)
	}
	a := strings.Split(strings.TrimSpace(string(args)), "\n")
	if len(a) < 2 || a[len(a)-4] != "--model" || a[len(a)-3] != "glm-5.3" ||
		a[len(a)-2] != "--fallback-model" || a[len(a)-1] != "glm-4" {
		t.Fatalf("extra_args must be appended verbatim at the very end, got %v", a)
	}
	pm := -1
	for i, s := range a {
		if s == "--permission-mode" {
			pm = i
		}
	}
	if pm < 0 || pm > len(a)-4 {
		t.Fatalf("extra_args must come after the built-in flags, permission-mode at %d of %v", pm, a)
	}
}

func TestConfigAgentNewFields(t *testing.T) {
	cfgJSON := `{
	  "workdir": "wd", "binding": "b.md", "shell": "/bin/sh",
	  "agent": {"cmd": "claude -p", "permission_mode": "auto",
	            "extra_args": ["--model", "glm-5.3"],
	            "max_wall_minutes": 25, "quiet_minutes": 10}
	}`
	dir := t.TempDir()
	p := filepath.Join(dir, "autoloop.json")
	if err := os.WriteFile(p, []byte(cfgJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(p)
	if err != nil {
		t.Fatalf("new agent fields must parse: %v", err)
	}
	if len(cfg.Agent.ExtraArgs) != 2 || cfg.Agent.ExtraArgs[1] != "glm-5.3" {
		t.Fatalf("extra_args lost: %v", cfg.Agent.ExtraArgs)
	}
	if cfg.Agent.MaxWallMinutes != 25 || cfg.Agent.QuietMinutes != 10 {
		t.Fatalf("max_wall_minutes/quiet_minutes lost: %d/%d", cfg.Agent.MaxWallMinutes, cfg.Agent.QuietMinutes)
	}
}

// —— 2. live log 节流：thinking_tokens 增量不落盘 ——

func TestLiveLogFiltersThinkingTokens(t *testing.T) {
	cfg, selfExe := fakeEnv(t,
		"{\"type\":\"system\",\"subtype\":\"init\"}\n"+
			"{\"type\":\"system\",\"subtype\":\"thinking_tokens\",\"delta\":7}\n"+
			"{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"tool_use\",\"name\":\"Bash\"}]}}\n"+
			"{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"result\":\"done\"}\n", "0")
	normal, _, _, tools, _ := RunAgentCell(context.Background(), cfg, agentCell(), 1, "", selfExe, nil)
	if !normal {
		t.Fatal("stream with thinking tokens should end normally")
	}
	data, err := os.ReadFile(filepath.Join(cfg.Workdir, "logs", "c1.log"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "thinking_tokens") {
		t.Fatal("live log must not contain thinking_tokens increments")
	}
	if !strings.Contains(string(data), `"name":"Bash"`) {
		t.Fatal("live log must keep assistant tool_use events")
	}
	if len(tools) != 1 || tools[0] != "Bash" {
		t.Fatalf("tools should be collected despite the filter, got %v", tools)
	}
}

// —— 3. queue rm + add 同 id：attempt 从 1 重新起算 ——

func TestAttemptResetsOnReAdd(t *testing.T) {
	r := testRunner(t)
	cell := &Cell{ID: "c1", Kind: "run", Status: "pending"}
	r.queue.Attempts = 7 // 队列全局计数已跑过很多轮（重 rm/add 也清不掉）
	oc := r.executeCell(context.Background(), cell, "")
	r.applyOutcome(cell, oc)

	// 负责人 rm 后重新 add 同 id：全新 Cell 结构（add 时刻重建）
	cell2 := &Cell{ID: "c1", Kind: "run", Status: "pending"}
	r.queue.Attempts = 8
	oc2 := r.executeCell(context.Background(), cell2, "")
	r.applyOutcome(cell2, oc2)

	data, err := os.ReadFile(filepath.Join(r.workdir, "journal.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var attempts []int
	for _, ln := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var e JournalEntry
		if json.Unmarshal([]byte(ln), &e) == nil && e.Cell == "c1" {
			attempts = append(attempts, e.Attempt)
		}
	}
	if len(attempts) != 2 || attempts[0] != 1 || attempts[1] != 1 {
		t.Fatalf("re-added cell must count attempts from 1, got %v", attempts)
	}
}

// —— 4. max_wall_minutes 预算超时 ——

func TestAgentTimeoutBudget(t *testing.T) {
	// 预算 < 格超时 → 生效并标记 budgetCut
	d, cut := agentTimeout(Config{Agent: AgentCfg{MaxWallMinutes: 2}}, &Cell{TimeoutSec: 3600})
	if d != 2*time.Minute || !cut {
		t.Fatalf("wall budget should win: %v cut=%v", d, cut)
	}
	// 格超时 < 预算 → 格超时生效，不算预算砍
	d, cut = agentTimeout(Config{Agent: AgentCfg{MaxWallMinutes: 90}}, &Cell{TimeoutSec: 1800})
	if d != 30*time.Minute || cut {
		t.Fatalf("cell timeout should win: %v cut=%v", d, cut)
	}
	// 0=off
	d, cut = agentTimeout(Config{}, &Cell{})
	if d != defaultAgentTimeout || cut {
		t.Fatalf("0 must disable budget: %v cut=%v", d, cut)
	}
}

func TestBudgetTimeoutTail(t *testing.T) {
	got := timeoutTail(true, 2, nil)
	if !strings.HasPrefix(got, "reason=budget-timeout") || !strings.Contains(got, "2") {
		t.Fatalf("budget cut tail must name the reason and budget, got %q", got)
	}
	if got := timeoutTail(false, 0, nil); got != "agent session killed at timeout" {
		t.Fatalf("plain timeout tail must stay unchanged, got %q", got)
	}
}

// —— 5. quiet_minutes 静默警告 ——

func TestQuietWarnDecision(t *testing.T) {
	q := time.Minute
	now := time.Unix(1_000_000, 0)
	start := now.Add(-5 * time.Minute)
	if !shouldWarnQuiet(start, time.Time{}, now, q) {
		t.Fatal("silence since start over q with no prior warn should fire")
	}
	if shouldWarnQuiet(start, now.Add(-30*time.Second), now, q) {
		t.Fatal("must not repeat within one q window")
	}
	if shouldWarnQuiet(now.Add(-30*time.Second), time.Time{}, now, q) {
		t.Fatal("recent tool_use resets the silence clock")
	}
	if shouldWarnQuiet(start, time.Time{}, now, 0) {
		t.Fatal("0=off must never warn")
	}
}

func TestQuietWarnWiring(t *testing.T) {
	cfg, selfExe := fakeEnv(t, "{\"type\":\"result\",\"result\":\"ok\"}\n", "0")
	cfg.Agent.QuietMinutes = 30
	normal, _, _, _, _ := RunAgentCell(context.Background(), cfg, agentCell(), 1, "", selfExe, nil)
	if !normal {
		t.Fatal("setup should end normally")
	}
	if _, err := os.Stat(filepath.Join(cfg.Workdir, "journal.jsonl")); err == nil {
		data, _ := os.ReadFile(filepath.Join(cfg.Workdir, "journal.jsonl"))
		if strings.Contains(string(data), "quiet-warn") {
			t.Fatal("a fast session must not trigger quiet warnings")
		}
	}
}

// —— 6. tools_used 审计 ——

func TestExtractToolNames(t *testing.T) {
	var tools []string
	seen := map[string]bool{}
	add := func(names []string) { tools = appendToolsDedup(tools, seen, names) }
	add(extractToolNames(map[string]any{"type": "assistant", "message": map[string]any{
		"content": []any{map[string]any{"type": "tool_use", "name": "Bash"},
			map[string]any{"type": "text", "text": "hi"},
			map[string]any{"type": "tool_use", "name": "Read"}}}}))
	add(extractToolNames(map[string]any{"type": "content_block_start",
		"content_block": map[string]any{"type": "tool_use", "name": "Edit"}}))
	add(extractToolNames(map[string]any{"type": "assistant", "message": map[string]any{
		"content": []any{map[string]any{"type": "tool_use", "name": "Bash"}}}})) // 重复，应去重
	want := "Bash|Read|Edit"
	if got := strings.Join(tools, "|"); got != want {
		t.Fatalf("tools should be deduped in first-seen order, want %q got %q", want, got)
	}
}

func TestToolsUsedJournal(t *testing.T) {
	cfg, selfExe := fakeEnv(t,
		"{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"tool_use\",\"name\":\"Bash\"}]}}\n"+
			"{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"tool_use\",\"name\":\"Read\"}]}}\n"+
			"{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"result\":\"ok\"}\n", "0")
	r := testRunner(t)
	r.cfg = cfg // fake claude 脚本与 env 全套借过来
	r.workdir = cfg.Workdir
	cell := &Cell{ID: "c1", Kind: "agent", Status: "pending", Verify: ""}
	oc := r.executeCell(context.Background(), cell, selfExe)
	r.applyOutcome(cell, oc)
	data, err := os.ReadFile(filepath.Join(r.workdir, "journal.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var e JournalEntry
	if err := json.Unmarshal(data[:len(data)-1], &e); err != nil {
		t.Fatal(err)
	}
	if len(e.ToolsUsed) != 2 || e.ToolsUsed[0] != "Bash" || e.ToolsUsed[1] != "Read" {
		t.Fatalf("journal entry should carry tools_used, got %v", e.ToolsUsed)
	}
}
