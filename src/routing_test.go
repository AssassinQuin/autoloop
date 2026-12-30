package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 分层与重试｜同一角色经历基础设施失败、验收失败、显式覆盖｜只按验证重试计数升级，同后端规划角色能独立关闭重试升级和助手。
func TestModelRouting(t *testing.T) {
	p := roleTestCfg(t, t.TempDir(), `, "agents":{
 "worker":{"model":"sonnet","retry_model":"opus","subagent_models":{"lookup":"haiku","reviewer":"sonnet"}},
 "planner":{"model":"plan-model","retry_model":"","subagent_models":{}}}`)
	cfg, err := LoadConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	c := &Cell{Kind: "agent", Attempts: 2}
	if m := effectiveAgent(cfg, c).Model; m != "sonnet" {
		t.Fatal(m)
	}
	c.Retries = 1
	if m := effectiveAgent(cfg, c).Model; m != "opus" {
		t.Fatal(m)
	}
	c.Model = "pinned"
	if m := effectiveAgent(cfg, c).Model; m != "pinned" {
		t.Fatal(m)
	}
	cfg.Agent.SubagentModels = map[string]string{"lookup": "haiku"}
	cfg.Agent.RetryModel = "opus"
	if a := effectiveAgent(cfg, &Cell{Kind: "plan", Retries: 1}); a.Model != "plan-model" || len(a.SubagentModels) != 0 {
		t.Fatal(a)
	}
}

// 适配器｜同一份助手选型｜两种 CLI 收到独立模型，结束清理临时文件。
func TestNativeSubagentModels(t *testing.T) {
	for _, provider := range []string{"claude", "codex"} {
		dir := filepath.Join(t.TempDir(), "with space")
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		a := AgentCfg{Cmd: "fake", Provider: provider, Model: "main-model", SubagentModels: map[string]string{"lookup": "light", "reviewer": "strong"}, BundledSkills: true, Sandbox: "workspace-write"}
		var session interface {
			arguments(AgentCfg, string) ([]string, error)
			close()
		} = new(claudeSession)
		if provider == "codex" {
			session = new(codexStream)
		}
		args, err := session.arguments(a, dir)
		cmd := strings.Join(args, " ")
		if err != nil || !strings.Contains(cmd, "--model main-model") {
			t.Fatalf("%s %v", cmd, err)
		}
		files, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]string{}
		for _, f := range files {
			if !strings.Contains(cmd, f.Name()) {
				t.Fatal(cmd)
			}
			data, err := os.ReadFile(filepath.Join(dir, f.Name()))
			if err != nil {
				t.Fatal(err)
			}
			if provider == "claude" {
				var defs map[string]struct {
					Model string
					Tools []string
				}
				if err := json.Unmarshal(data, &defs); err != nil {
					t.Fatal(err)
				}
				for name, d := range defs {
					if strings.Join(d.Tools, ",") != "Read,Grep,Glob" {
						t.Fatal(d.Tools)
					}
					seen[name] = d.Model
				}
			} else {
				if !strings.Contains(string(data), `sandbox_mode = "read-only"`) {
					t.Fatal(string(data))
				}
				for _, model := range []string{"light", "strong"} {
					if strings.Contains(string(data), `model = "`+model+`"`) {
						for _, name := range []string{"loop_lookup", "loop_reviewer"} {
							if strings.Contains(string(data), `name = "`+name+`"`) {
								seen[name] = model
							}
						}
					}
				}
			}
		}
		if seen["loop_lookup"] != "light" || seen["loop_reviewer"] != "strong" {
			t.Fatalf("%s: %v", cmd, seen)
		}
		session.close()
		if rest, err := os.ReadDir(dir); err != nil || len(rest) > 0 {
			t.Fatalf("%v %v", rest, err)
		}
	}
}

// 输入控制与记录｜长失败信息和中文踩坑本｜保留完整任务与证据尾部，首次失败不能记成重试模型。
func TestBudgetedPromptAndJournal(t *testing.T) {
	cfg, exe := fakeEnv(t, `{"type":"result","result":"ok"}`, "0")
	cfg.Agent.Model = "light"
	cfg.Agent.RetryModel = "strong"
	cfg.LessonsFile = filepath.Join(cfg.Workdir, "lessons.md")
	if err := os.WriteFile(cfg.LessonsFile, []byte("旧教训"+strings.Repeat("中", 300)+"新教训"), 0600); err != nil {
		t.Fatal(err)
	}
	c := agentCell()
	failed := "旧错误" + strings.Repeat("字", 500) + "新错误"
	cfg.Agent.ContextChars = 0
	if ok, tail, _, _, _ := RunAgentCell(context.Background(), cfg, c, 1, failed, exe, nil, ""); !ok {
		t.Fatal(tail)
	}
	before, err := os.ReadFile(cfg.Env["PROMPT_OUT"])
	if err != nil {
		t.Fatal(err)
	}
	cfg.Agent.ContextChars = 128
	ok, tail, _, _, u := RunAgentCell(context.Background(), cfg, c, 1, failed, exe, nil, "")
	data, err := os.ReadFile(cfg.Env["PROMPT_OUT"])
	if err != nil || !ok {
		t.Fatalf("%s %v", tail, err)
	}
	t.Logf("stdin: %d -> %d bytes", len(before), len(data))
	if len(before)-len(data) != 556*3 {
		t.Fatalf("unexpected reduction: %d", len(before)-len(data))
	}
	p := string(data)
	if strings.Contains(p, "旧教训") || strings.Contains(p, "旧错误") || !strings.Contains(p, "新教训") || !strings.Contains(p, "新错误") || !strings.Contains(p, c.Brief) {
		t.Fatal(p)
	}
	r := testRunner(t)
	r.cfg = cfg
	r.applyOutcome(c, outcome{kind: "cell-red", usage: u})
	data, err = os.ReadFile(filepath.Join(r.workdir, "journal.jsonl"))
	if err != nil || !strings.Contains(string(data), `"model":"light"`) {
		t.Fatalf("%s %v", data, err)
	}
}

// 验收升级｜轻模型产物未通过，重试切强模型｜模型参数和流水均与实际发车顺序一致。
func TestE2ERetryModel(t *testing.T) {
	bin := buildDriver(t)
	p, wd, root := e2eEnv(t, `, "agents":{"worker":{"model":"light","retry_model":"strong","subagent_models":{"lookup":"small"}}}`)
	script := `#!/bin/sh
set -e
cat >/dev/null
while [ "$#" -gt 0 ]; do
 case "$1" in
 --agents) grep -q '"model": "small"' "$2"; shift ;;
 --model) echo "$2" >> models; shift ;;
 esac
 shift
done
echo '{"type":"result","result":"ok"}'
`
	if err := os.WriteFile(filepath.Join(root, "fake-claude"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	writeQueue(t, wd, []*Cell{{ID: "work", Kind: "agent", Status: "pending", Verify: "grep -q strong models"}})
	if code := runDriver(t, bin, p); code != 0 {
		t.Fatal(code)
	}
	got, err := os.ReadFile(filepath.Join(root, "models"))
	if err != nil || string(got) != "light\nstrong\n" {
		t.Fatalf("%s %v", got, err)
	}
	data, err := os.ReadFile(filepath.Join(wd, "journal.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var attempts []string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var e JournalEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		if e.Cell == "work" {
			attempts = append(attempts, e.Kind+":"+e.Model)
		}
	}
	if code, out := cliRun(t, bin, "-c", p, "status", "--models"); code != 0 || !strings.Contains(out, "claude / worker / light  尝试 1  验收失败 1") || !strings.Contains(out, "claude / worker / strong  尝试 1  验收失败 0") {
		t.Fatalf("%d %s", code, out)
	}
	if strings.Join(attempts, ",") != "cell-red:light,pass:strong" {
		t.Fatal(attempts)
	}
}

// 非法路由｜错拼角色、缺省模型、命令片段及负预算｜加载配置时拦截。
func TestInvalidSubagentModels(t *testing.T) {
	for _, bad := range []string{`"subagent_models":{"lookpu":"small"}`, `"subagent_models":{"lookup":"inherit"}`, `"subagent_models":{"coder":""}`, `"retry_model":"big; exit"`, `"context_chars":-1`, `"resume_input_limit":-1`} {
		if _, err := LoadConfig(roleTestCfg(t, t.TempDir(), `, "agents":{"worker":{`+bad+`}}`)); err == nil || !strings.Contains(err.Error(), "agents.worker") {
			t.Fatal(bad, err)
		}
	}
}

func TestCapabilitiesAndUsage(t *testing.T) {
	cfg := Config{Agent: AgentCfg{Provider: "codex", Model: "dev", MCPAllow: []string{}, Sandbox: "read-only"}, Goal: &GoalConfig{}, RetroEvery: 3}
	got := capabilityReport(cfg)
	for _, want := range []string{"MCP=禁用", "助手=未配置", "共用模型", "未启用 goal.review", "retro 不运行", "sandbox=read-only"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s: %s", want, got)
		}
	}
	q := &Queue{Cells: []*Cell{{Kind: "plan", Attempts: 1}, {Kind: "plan", Attempts: 2, PlanFor: "big"}, {Kind: "agent", ReviewOf: "dev"}, {Kind: "agent", Attempts: 1, Handoff: "before"}}}
	if got := queueUsage(q); !strings.Contains(got, "目标规划 1 · 拆解 1") || !strings.Contains(got, "显式交接 1 · 原生审阅 0") {
		t.Fatal(got)
	}
	dir := t.TempDir()
	for _, entry := range []JournalEntry{
		{Kind: "pass", Note: "审阅退回，待修订，见 private/REVIEW.md | log"},
		{Kind: "giveup", Attempt: 2, Revision: 1, InputTokens: 100, CacheReadInputTokens: 75, OutputTokens: 10},
		{Kind: "revise", Resumed: true, ToolsUsed: []string{"mcp__docs__get", "mcp__repo__read", "collab_tool_call", "spawn_agent"}},
	} {
		entry.Role = "reviewer"
		entry.Provider = "codex"
		if err := AppendJournal(dir, entry); err != nil {
			t.Fatal(err)
		}
	}
	var out strings.Builder
	if err := reportModels(dir, &out); err != nil || !strings.Contains(out.String(), "非缓存输入 25  放弃 1  重试或修订 1（输入 100 输出 10）") || !strings.Contains(out.String(), "退回 1  旧记录退回信号 1  续接 1  MCP 1  助手 1") {
		t.Fatalf("%v %s", err, out.String())
	}
}
