// 模型选型（cell 覆盖 agent.model，都空不传）与踩坑本注入（有/无/超限截断、每 spawn 现读）。
package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func argsOf(t *testing.T, cfg Config) []string {
	t.Helper()
	args, err := os.ReadFile(cfg.Env["ARGS_OUT"])
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(args)), "\n")
}

func hasModelPair(a []string, model string) bool {
	for i := 0; i+1 < len(a); i++ {
		if a[i] == "--model" && a[i+1] == model {
			return true
		}
	}
	return false
}

func hasAny(a []string, s string) bool {
	for _, x := range a {
		if x == s {
			return true
		}
	}
	return false
}

// —— 7. 模型选型：cell.Model 优先，否则 agent.model，都空不传 ——

func TestModelSelection(t *testing.T) {
	spawn := func(agentModel, cellModel string) Config {
		cfg, selfExe := fakeEnv(t, "{\"type\":\"result\",\"result\":\"ok\"}\n", "0")
		cfg.Agent.Model = agentModel
		cell := agentCell()
		cell.Model = cellModel
		normal, _, _, _, _ := RunAgentCell(context.Background(), cfg, cell, 1, "", selfExe, nil, "")
		if !normal {
			t.Fatal("setup should end normally")
		}
		return cfg
	}

	a := argsOf(t, spawn("global-m", ""))
	if !hasModelPair(a, "global-m") {
		t.Fatalf("agent.model should be passed as --model, args=%v", a)
	}

	a = argsOf(t, spawn("global-m", "cell-m"))
	if hasAny(a, "global-m") || !hasModelPair(a, "cell-m") {
		t.Fatalf("cell.Model must override agent.model, args=%v", a)
	}

	a = argsOf(t, spawn("", ""))
	if hasAny(a, "--model") {
		t.Fatalf("no model configured: --model must be absent, args=%v", a)
	}
}

func TestConfigModelAndLessonsFile(t *testing.T) {
	cfgJSON := `{
	  "workdir": ".autoloop/state/wd", "binding": "b.md", "shell": "/bin/sh", "lessons_file": "lessons.md",
	  "agent": {"cmd": "claude -p", "permission_mode": "auto", "model": "glm-5.3"}
	}`
	p := testConfigPath(t, t.TempDir())
	if err := os.WriteFile(p, []byte(cfgJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(p)
	if err != nil {
		t.Fatalf("model/lessons_file must parse: %v", err)
	}
	if cfg.Agent.Model != "glm-5.3" || cfg.LessonsFile != filepath.Join(projectRoot(p), "lessons.md", "") {
		t.Fatalf("fields lost: model=%q lessons=%q", cfg.Agent.Model, cfg.LessonsFile)
	}
}

// —— 8. 踩坑本注入：有/无/超限 ——

func TestLessonsInjection(t *testing.T) {
	cell := &Cell{ID: "c9", Kind: "agent", Title: "t", Brief: "b", Verify: "v"}

	// 无 lessons：整段缺席，prompt 与现状逐字一致
	none := BuildPrompt("RULES", "BINDING", "", cell, 1, "", "/exe", "/gv", "")
	if strings.Contains(none, "前格踩坑") {
		t.Fatalf("empty lessons must leave the prompt untouched:\n%s", none)
	}
	if !strings.HasPrefix(none, "RULES\n\nBINDING\n\n## 本格任务") {
		t.Fatalf("prompt shape changed: %q", none[:60])
	}

	// 有 lessons：插在 binding 之后、本格任务之前
	yes := BuildPrompt("RULES", "BINDING", "坑一：别裸跑 rm", cell, 1, "", "/exe", "/gv", "")
	iBind := strings.Index(yes, "BINDING")
	iLess := strings.Index(yes, "## 前格踩坑（每格初始化必读）")
	iTask := strings.Index(yes, "## 本格任务")
	if iBind < 0 || iLess < 0 || iTask < 0 || !(iBind < iLess && iLess < iTask) {
		t.Fatalf("lessons section must sit between binding and task (%d,%d,%d)", iBind, iLess, iTask)
	}
	if !strings.Contains(yes, "坑一：别裸跑 rm") {
		t.Fatal("lessons content missing")
	}
}

func TestLessonsTruncationKeepsTail(t *testing.T) {
	body := "HEADMARK" + strings.Repeat("x", 200) + strings.Repeat("m", 5000) +
		strings.Repeat("y", 200) + "TAILMARK"
	p := filepath.Join(t.TempDir(), "lessons.md", "")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got := loadLessons(p)
	if !strings.Contains(got, "（前段已截断）") {
		t.Fatal("over-limit lessons must be marked as truncated")
	}
	if !strings.Contains(got, "TAILMARK") {
		t.Fatal("tail (newer lessons) must be kept")
	}
	if strings.Contains(got, "HEADMARK") {
		t.Fatal("head (older lessons) must be dropped")
	}
	if got := loadLessons(filepath.Join(t.TempDir(), "absent.md", "")); got != "" {
		t.Fatalf("missing file must yield empty, got %q", got)
	}
	if got := loadLessons(""); got != "" {
		t.Fatalf("unconfigured must yield empty, got %q", got)
	}
	empty := filepath.Join(t.TempDir(), "empty.md", "")
	if err := os.WriteFile(empty, []byte("  \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := loadLessons(empty); got != "" {
		t.Fatalf("blank file must yield empty, got %q", got)
	}
}

// 每 spawn 现读：格子运行中改坑本，下一个格子立即生效（不要求重启驱动器）。
func TestLessonsFreshPerSpawn(t *testing.T) {
	cfg, selfExe := fakeEnv(t, "{\"type\":\"result\",\"result\":\"ok\"}\n", "0")
	lp := filepath.Join(cfg.Workdir, "lessons.md", "")
	if err := os.WriteFile(lp, []byte("坑v1：先跑 preflight"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg.LessonsFile = lp
	if normal, _, _, _, _ := RunAgentCell(context.Background(), cfg, agentCell(), 1, "", selfExe, nil, ""); !normal {
		t.Fatal("setup should end normally")
	}
	p1, err := os.ReadFile(cfg.Env["PROMPT_OUT"])
	if err != nil || !strings.Contains(string(p1), "坑v1") {
		t.Fatalf("first spawn should carry lessons v1: %v %s", err, p1)
	}
	if err := os.WriteFile(lp, []byte("坑v2：改用 stream-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if normal, _, _, _, _ := RunAgentCell(context.Background(), cfg, agentCell(), 2, "", selfExe, nil, ""); !normal {
		t.Fatal("setup should end normally")
	}
	p2, err := os.ReadFile(cfg.Env["PROMPT_OUT"])
	if err != nil || !strings.Contains(string(p2), "坑v2") {
		t.Fatalf("second spawn should carry fresh lessons v2: %v %s", err, p2)
	}
	if strings.Contains(string(p2), "坑v1") {
		t.Fatal("stale lessons must not leak into the next spawn")
	}
}

// —— 追加：rules_file 一等配置（不再绑死二进制位置）——

func TestRulesFileConfigField(t *testing.T) {
	cfgJSON := `{
	  "workdir": ".autoloop/state/wd", "binding": "b.md", "shell": "/bin/sh", "rules_file": "my/rules.md",
	  "agent": {"cmd": "claude -p", "permission_mode": "auto"}
	}`
	p := testConfigPath(t, t.TempDir())
	if err := os.WriteFile(p, []byte(cfgJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(p)
	if err != nil {
		t.Fatalf("rules_file must parse: %v", err)
	}
	if cfg.RulesFile != filepath.Join(projectRoot(p), "my/rules.md", "") {
		t.Fatalf("rules_file lost: %q", cfg.RulesFile)
	}

	// spawn 侧：rules_file 配置优先；未配置沿用 exeDir/../rules.md 现状
	run, selfExe := fakeEnv(t, "{\"type\":\"result\",\"result\":\"ok\"}\n", "0")
	if _, err := readRulesAt(run.RulesFile, selfExe); err != nil {
		t.Fatalf("fallback must resolve exe-relative rules.md: %v", err)
	}
	alt := filepath.Join(t.TempDir(), "my-rules.md", "")
	if err := os.WriteFile(alt, []byte("规则来自配置字段"), 0o644); err != nil {
		t.Fatal(err)
	}
	run.RulesFile = alt
	data, err := readRulesAt(resolveRulesPath(run, agentCell()), selfExe)
	if err != nil || !strings.Contains(string(data), "规则来自配置字段") {
		t.Fatalf("rules_file must take priority, got err=%v data=%q", err, data)
	}
	// 会话提示词确实吃到配置的规则
	run2, selfExe2 := fakeEnv(t, "{\"type\":\"result\",\"result\":\"ok\"}\n", "0")
	run2.RulesFile = alt
	if normal, _, _, _, _ := RunAgentCell(context.Background(), run2, agentCell(), 1, "", selfExe2, nil, ""); !normal {
		t.Fatal("setup should end normally")
	}
	prompt, err := os.ReadFile(run2.Env["PROMPT_OUT"])
	if err != nil || !strings.Contains(string(prompt), "规则来自配置字段") {
		t.Fatalf("session prompt must carry configured rules: %v", err)
	}
}
