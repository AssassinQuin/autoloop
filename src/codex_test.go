package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 同后端角色｜Codex 底座、执行格和逐格模型｜参数隔离、中文走 stdin、统计缓存和工具。
func TestCodexRole(t *testing.T) {
	cfg, exe := fakeEnv(t, `{"type":"thread.started"}
{"type":"item.started","item":{"type":"command_execution"}}
{"type":"item.completed","item":{"type":"command_execution"}}
{"type":"item.completed","item":{"type":"agent_message","text":"交付"}}
{"type":"turn.completed","usage":{"input_tokens":12,"cached_input_tokens":4,"output_tokens":5}}`, "0")
	cfg.Agent = AgentCfg{Provider: "codex", Cmd: cfg.Agent.Cmd + " exec", Sandbox: "workspace-write", Model: "base-model"}
	cfg.Agents = map[string]*rawAgent{"coder": {Model: strPtr("coder-model")}}
	cell := agentCell()
	cell.Agent = "coder"
	cell.Model = "test-model"
	ok, tail, _, tools, u := RunAgentCell(context.Background(), cfg, cell, 1, "", exe, nil, "")
	args, _ := os.ReadFile(cfg.Env["ARGS_OUT"])
	prompt, _ := os.ReadFile(cfg.Env["PROMPT_OUT"])
	if !ok || tail != "交付" || strings.Join(tools, ",") != "command_execution" || u.InputTokens != 12 || u.CacheReadInputTokens != 4 || u.OutputTokens != 5 || !strings.Contains(string(prompt), cell.Brief) || string(args) != "exec\n--json\n--sandbox\nworkspace-write\n--model\ntest-model\n-\n" {
		t.Fatalf("ok=%v tail=%s tools=%v usage=%+v args=%s", ok, tail, tools, u, args)
	}
}

// 失败判定｜截断、失败、非零退出｜均不能提交验证。
func TestCodexIncomplete(t *testing.T) {
	for _, tc := range []struct{ body, code string }{{`{"type":"thread.started"}`, "0"}, {`{"type":"turn.failed"}`, "0"}, {`{"type":"turn.completed"}`, "1"}} {
		cfg, exe := fakeEnv(t, tc.body, tc.code)
		cfg.Agent = AgentCfg{Provider: "codex", Cmd: cfg.Agent.Cmd, Sandbox: "read-only"}
		if ok, _, _, _, _ := RunAgentCell(context.Background(), cfg, agentCell(), 1, "", exe, nil, ""); ok {
			t.Fatal(tc)
		}
	}
}

// 初始化｜纯 Codex 项目｜配置可读、没有 Claude 子角色文件。
func TestCodexInit(t *testing.T) {
	old := cfgPath
	defer func() { cfgPath = old }()
	dir := t.TempDir()
	cfgPath = testConfigPath(t, dir)
	if err := cmdInit([]string{"--provider", "codex"}); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(cfgPath)
	if err != nil || cfg.Agent.Cmd != "codex exec" || cfg.Agent.Sandbox != "workspace-write" {
		t.Fatalf("%+v %v", cfg.Agent, err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".claude")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

// 同后端交接｜Claude 两个角色｜按顺序验收两个产物。
func TestE2ESingleProviderHandoff(t *testing.T) {
	bin := buildDriver(t)
	path, wd, root := e2eEnv(t, `, "agents":{"coder":{"provider":"claude","cmd":"./fake-reviewer"}}`)
	if err := os.WriteFile(filepath.Join(root, "fake-claude"), []byte(`#!/bin/sh
if grep -q 第一格; then touch first; fi
echo '{"type":"result","result":"CC交接摘要"}'
`), 0755); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
set -e

test -f first
cat > received
grep -q 第二格 received
grep -q CC交接摘要 received
grep -q 验证证据 received
touch second
echo '{"type":"result","result":"ok"}'
`
	if err := os.WriteFile(filepath.Join(root, "fake-reviewer"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	writeQueue(t, wd, []*Cell{
		{ID: "a", Kind: "agent", Title: "第一格", Verify: "test -f first && echo 验证证据", Status: "pending"},
	})
	add := func(source string) (int, string) {
		return cliRun(t, bin, "-c", path, "queue", "add", "--kind", "agent", "--agent", "coder", "--handoff", source, "--brief", "第二格", "--verify", "test -f second", "b")
	}
	if code, _ := add("missing"); code == 0 {
		t.Fatal("missing handoff accepted")
	}
	if code, out := add("a"); code != 0 {
		t.Fatal(out)
	}
	if code, _ := cliRun(t, bin, "-c", path, "queue", "rm", "a"); code == 0 {
		t.Fatal("source removed")
	}
	if code := runDriver(t, bin, path); code != 0 || journalCounts(t, wd)["pass"] != 2 {
		t.Fatalf("exit=%d journal=%v", code, journalCounts(t, wd))
	}
	jr, err := os.ReadFile(filepath.Join(wd, "journal.jsonl"))
	if err != nil || !strings.Contains(string(jr), `"role":"coder","provider":"claude"`) || !strings.Contains(string(jr), `"role":"worker","provider":"claude"`) {
		t.Fatalf("%s %v", jr, err)
	}
}

// 角色配置｜切换后端或误用专属参数｜缺省模型隔离，错误在启动前报告。
func TestCodexConfig(t *testing.T) {
	dir := t.TempDir()
	cfg, err := loadConfig(roleTestCfg(t, dir, `, "agents":{"planner":{"provider":"codex","sandbox":"read-only"}}`), true)
	if err != nil {
		t.Fatal(err)
	}
	a := effectiveAgent(cfg, &Cell{Kind: "plan"})
	if a.Model != "" || a.Cmd != "codex exec" || a.Sandbox != "read-only" || a.PermissionMode != "" {
		t.Fatal(a)
	}
	if _, err := LoadConfig(roleTestCfg(t, dir, `, "max_cost_usd":1,"agents":{"coder":{"provider":"codex"}}`)); err == nil {
		t.Fatal("mixed providers accepted")
	}
	for _, extra := range []string{`"provider":"unknown"`, `"provider":"codex","sandbox":"danger-full-access"`, `"provider":"codex","max_turns":5`, `"provider":"codex","subagent_mcp":{"lookup":["x"]}`, `"sandbox":"read-only"`} {
		if _, err := LoadConfig(roleTestCfg(t, dir, `, "agents":{"coder":{`+extra+`}}`)); err == nil || !strings.Contains(err.Error(), "agents.coder") {
			t.Fatalf("%s: %v", extra, err)
		}
	}
}

func TestCodexRevisionResume(t *testing.T) {
	const id = "019c7714-3b77-74d1-9866-e1f484aae2ab"
	cfg, exe := fakeEnv(t, `{"type":"thread.started","thread_id":"`+id+`"}
{"type":"turn.completed"}`, "0")
	cfg.Agent = AgentCfg{Provider: "codex", Cmd: cfg.Agent.Cmd + " exec", Sandbox: "workspace-write"}
	cfg.Agents = map[string]*rawAgent{"audit": {}}
	cfg.Goal = &GoalConfig{Review: &ReviewConfig{Agent: "audit", MaxRevisions: 2}}
	dev := agentCell()
	dev.ID = "goal-1-1"
	dev.Snapshot = "v1"
	r := runner{cfg: cfg, queue: &Queue{Cells: []*Cell{dev}}}
	run := func(c *Cell, want bool) {
		t.Helper()
		ok, tail, _, _, u := RunAgentCell(context.Background(), cfg, c, 1, "", exe, nil, "")
		if u.Resumed != want {
			t.Fatalf("resumed=%v want=%v", u.Resumed, want)
		}
		args, _ := os.ReadFile(cfg.Env["ARGS_OUT"])
		got := strings.Join(strings.Fields(string(args)), " ")
		if !ok || strings.Contains(got, "resume") != want || want && got != "exec --json --sandbox workspace-write resume "+id+" -" {
			t.Fatalf("ok=%v tail=%s args=%s", ok, tail, got)
		}
	}
	run(dev, false)
	run(dev, true)
	r.advanceReview(dev, outcome{kind: "pass"})
	review := r.queue.Cells[1]
	run(review, false)
	run(review, false)
	r.advanceReview(review, outcome{kind: "revise", tail: "fix"})
	revision := r.queue.Cells[2]
	run(revision, true)
	cfg.Agent.Sandbox = "read-only"
	run(revision, false)
	run(agentCell(), false)
	cfg.Agent.ExtraArgs = []string{"--ephemeral"}
	run(dev, false)
	run(dev, false)
	cfg.Agent.ExtraArgs = nil
	if err := os.WriteFile(cfg.Env["JSON_BODY"], []byte(`{"type":"thread.started","thread_id":"--last"}
{"type":"turn.completed"}`), 0600); err != nil {
		t.Fatal(err)
	}
	run(dev, false)
	run(dev, false)
}

func TestCodexCumulativeUsage(t *testing.T) {
	cfg, exe := fakeEnv(t, "", "0")
	cfg.Agent = AgentCfg{Provider: "codex", Cmd: cfg.Agent.Cmd + " exec", Sandbox: "workspace-write", ResumeInputLimit: 300}
	c := agentCell()
	for i, tc := range []struct {
		input, output, cache, wantInput, wantOutput, wantCache int64
		resumed                                                bool
	}{
		{100, 10, 70, 100, 10, 70, false},
		{0, 0, 0, 0, 0, 0, true},
		{250, 30, 190, 150, 20, 120, true},
		{300, 35, 220, 50, 5, 30, true},
		{80, 7, 55, 80, 7, 55, false},
		{40, 4, 20, 40, 4, 20, true},
	} {
		body := fmt.Sprintf(`{"type":"thread.started","thread_id":"019c7714-3b77-74d1-9866-e1f484aae2ab"}
{"type":"turn.completed","usage":{"input_tokens":%d,"output_tokens":%d,"cached_input_tokens":%d}}`, tc.input, tc.output, tc.cache)
		if err := os.WriteFile(cfg.Env["JSON_BODY"], []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		ok, tail, _, _, u := RunAgentCell(context.Background(), cfg, c, i+1, "", exe, nil, "")
		if !ok || u.Resumed != tc.resumed || u.InputTokens != tc.wantInput || u.OutputTokens != tc.wantOutput || u.CacheReadInputTokens != tc.wantCache {
			t.Fatalf("step %d: %+v %s", i, u, tail)
		}
	}
}
