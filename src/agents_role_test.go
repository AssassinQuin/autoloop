// 通用 agent 角色注册表（design §19）的测试：解析、稀疏覆盖、角色解析、校验。
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func roleTestCfg(t *testing.T, dir, extra string) string {
	t.Helper()
	cfgPath := testConfigPath(t, dir)
	body := fmt.Sprintf(`{"workdir":%q,"binding":"b.md","shell":"/bin/sh","agent":{"cmd":"claude -p","permission_mode":"auto","model":"base-model","max_turns":200}%s}`, filepath.Join(dir, ".autoloop", "state", "workdir"), extra)
	if err := os.WriteFile(cfgPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return cfgPath
}

func TestConfigAgentsRegistry(t *testing.T) {
	dir := t.TempDir()
	cfg, err := LoadConfig(roleTestCfg(t, dir, `,
		"agents": {
			"coder": {"model": "strong-x", "max_turns": 80, "rules_file": "private/rules-coder.md"},
			"docs":  {"model": "mid-x", "disallowed_tools": ["Edit"]}
		}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Agents) != 2 {
		t.Fatalf("two roles expected: %v", cfg.Agents)
	}
	// 相对纪律册以配置目录为基准
	if got := *cfg.Agents["coder"].RulesFile; got != filepath.Join(dir, "private/rules-coder.md") {
		t.Fatalf("role rules_file must resolve against config dir: %q", got)
	}
	// 角色内拼错的键逐条报
	if _, err = LoadConfig(roleTestCfg(t, dir, `,
		"agents": {"coder": {"modle": "x"}}`)); err == nil || !strings.Contains(err.Error(), "agents.coder") {
		t.Fatalf("typo'd role key must be reported: %v", err)
	}
	// 全局 agent 段不认 rules_file（纪律册覆盖只属于角色）
	if _, err = LoadConfig(roleTestCfg(t, dir, `, "agent": {"cmd":"c","permission_mode":"auto","rules_file":"r.md"}`)); err == nil || !strings.Contains(err.Error(), "rules_file") {
		t.Fatalf("rules_file in global agent section must be rejected: %v", err)
	}
}

func TestRoleForDefaults(t *testing.T) {
	cases := map[string]string{
		"run": "worker", "agent": "worker",
		"refill": "planner", "retro": "planner", "plan": "planner",
	}
	for kind, want := range cases {
		if got := roleFor(&Cell{Kind: kind}); got != want {
			t.Fatalf("kind %s: role %q, want %q", kind, got, want)
		}
	}
	if got := roleFor(&Cell{Kind: "run", Agent: "coder"}); got != "coder" {
		t.Fatalf("cell-level role must win: %q", got)
	}
}

func TestEffectiveAgentSparseMerge(t *testing.T) {
	cfg := Config{
		Agent: AgentCfg{Cmd: "claude -p", MaxTurns: 200, PermissionMode: "auto",
			Model: "base-model", DisallowedTools: []string{"AskUserQuestion"}, BundledSkills: true},
		Agents: map[string]*rawAgent{
			"coder": {Model: strPtr("strong-x"), MaxTurns: intPtr(80), DisallowedTools: []string{"Edit"}},
			"docs":  {RulesFile: strPtr("/x/rules-docs.md")},
		},
	}
	// coder：model/max_turns/disallowed 覆盖，其余承底座
	eff := effectiveAgent(cfg, &Cell{Kind: "run", Agent: "coder"})
	if eff.Model != "strong-x" || eff.MaxTurns != 80 || eff.Cmd != "claude -p" || eff.PermissionMode != "auto" {
		t.Fatalf("sparse merge wrong: %+v", eff)
	}
	if len(eff.DisallowedTools) != 1 || eff.DisallowedTools[0] != "Edit" {
		t.Fatalf("slice override must replace, not merge: %v", eff.DisallowedTools)
	}
	// docs：只带纪律册——model 承底座
	eff = effectiveAgent(cfg, &Cell{Kind: "agent", Agent: "docs"})
	if eff.Model != "base-model" || eff.RulesFile != "/x/rules-docs.md" {
		t.Fatalf("docs role merge wrong: %+v", eff)
	}
	// 未注册角色覆盖缺席=纯底座
	eff = effectiveAgent(cfg, &Cell{Kind: "run"})
	if eff.Model != "base-model" || eff.MaxTurns != 200 {
		t.Fatalf("worker default must fall back to base: %+v", eff)
	}
}

func TestResolveRulesPath(t *testing.T) {
	cfg := Config{
		RulesFile: "/global/rules.md",
		Agents:    map[string]*rawAgent{"coder": {RulesFile: strPtr("/coder/rules.md")}},
	}
	if got := resolveRulesPath(cfg, &Cell{Kind: "run", Agent: "coder"}); got != "/coder/rules.md" {
		t.Fatalf("role rules_file must win: %q", got)
	}
	if got := resolveRulesPath(cfg, &Cell{Kind: "run", Agent: "docs"}); got != "/global/rules.md" {
		t.Fatalf("no role override falls to global: %q", got)
	}
	if got := resolveRulesPath(Config{}, &Cell{Kind: "run"}); got != "" {
		t.Fatalf("nothing configured yields empty (exe-relative fallback): %q", got)
	}
}

func TestUnknownRolesRejected(t *testing.T) {
	cfg := Config{}
	q := &Queue{Cells: []*Cell{
		{ID: "ok", Kind: "run", Cmd: "x", Verify: "true", Status: "pending"},
		{ID: "bad", Kind: "agent", Brief: "b", Verify: "true", Agent: "ghost", Status: "pending"},
	}}
	bad := unknownRoles(cfg, q)
	if len(bad) != 1 || !strings.Contains(bad[0], "bad") || !strings.Contains(bad[0], "ghost") {
		t.Fatalf("unknown role must name the cell: %v", bad)
	}
	// 内置角色恒有效
	q.Cells[1].Agent = "planner"
	if bad = unknownRoles(cfg, q); len(bad) != 0 {
		t.Fatalf("builtin roles always known: %v", bad)
	}
	// 注册表角色有效
	cfg.Agents = map[string]*rawAgent{"coder": {}}
	q.Cells[1].Agent = "coder"
	if bad = unknownRoles(cfg, q); len(bad) != 0 {
		t.Fatalf("registered role must be known: %v", bad)
	}
}

func TestQueueAddAgentRole(t *testing.T) {
	bin := buildDriver(t)
	dir := t.TempDir()
	cfgPath := roleTestCfg(t, dir, `,
		"agents": {"coder": {"model": "strong-x"}}`)
	if code, out := cliRun(t, bin, "-c", cfgPath, "queue", "add", "--kind", "agent", "--brief", "写代码",
		"--verify", "true", "--agent", "coder", "c1"); code != 0 {
		t.Fatalf("add with registered role: %d %s", code, out)
	}
	q, err := LoadQueue(filepath.Join(dir, ".autoloop", "state", "workdir", "queue.json"))
	if err != nil {
		t.Fatal(err)
	}
	if q.Cells[0].Agent != "coder" {
		t.Fatalf("role must persist: %q", q.Cells[0].Agent)
	}
	// 未注册角色当场拒
	if code, out := cliRun(t, bin, "-c", cfgPath, "queue", "add", "--kind", "agent", "--brief", "b",
		"--verify", "true", "--agent", "ghost", "c2"); code == 0 || !strings.Contains(out, "ghost") {
		t.Fatalf("unknown role must be rejected naming it: %d %s", code, out)
	}
}

func strPtr(s string) *string { return &s }
func intPtr(i int) *int       { return &i }
