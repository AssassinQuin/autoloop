// MCP 白名单解析（user 级 → 插件清单，版本 glob 取最高）与 bundled_skills 收编：
// 驱动器一等机制，项目不再手写 mcp 配置/settings 文件；extra_args 退居逃生舱。
// 一切路径经 os.UserHomeDir 展开（可注入以便测试），平台无关。
package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 造一个假 home：~/.claude.json 与 ~/.claude/plugins/cache/<org>/<plugin>/<版本>/
func fakeHome(t *testing.T, claudeJSON string, plugins map[string]map[string]string) string {
	t.Helper()
	home := t.TempDir()
	if claudeJSON != "" {
		if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(claudeJSON), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for rel, manifests := range plugins { // rel 形如 "org/plugin"，值形如 版本→plugin.json 内容
		for ver, manifest := range manifests {
			dir := filepath.Join(home, ".claude", "plugins", "cache", rel, ver, ".claude-plugin")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return home
}

func withTestHome(t *testing.T, home string) {
	t.Helper()
	oldJ, oldP := userClaudeJSONPath, pluginsCachePath
	userClaudeJSONPath = func() string { return filepath.Join(home, ".claude.json") }
	pluginsCachePath = func() string { return filepath.Join(home, ".claude", "plugins", "cache") }
	t.Cleanup(func() { userClaudeJSONPath, pluginsCachePath = oldJ, oldP })
}

// —— 1. user 级解析 ——

func TestResolveMCPAllowUserLevel(t *testing.T) {
	home := fakeHome(t, `{"mcpServers":{"ssh-mcp":{"type":"stdio","command":"/bin/echo","args":["hi"]}}}`, nil)
	withTestHome(t, home)
	defs, missing, err := resolveMCPAllow([]string{"ssh-mcp"})
	if err != nil || len(missing) != 0 {
		t.Fatalf("user-level server should resolve: err=%v missing=%v", err, missing)
	}
	def, ok := defs["ssh-mcp"].(map[string]any)
	if !ok || def["command"] != "/bin/echo" {
		t.Fatalf("server definition lost: %v", defs)
	}
}

// —— 2. 插件版本 glob 取最高（2.10.0 > 2.9.0 按数值，不是字典序）——

func TestResolveMCPAllowPluginHighestVersion(t *testing.T) {
	manifest := `{"name":"cool","mcpServers":{"srv":{"command":"node","args":["${CLAUDE_PLUGIN_ROOT}/server.mjs","--agent","claude-code"]}}}`
	home := fakeHome(t, "", map[string]map[string]string{
		"acme/cool-mcp": {"1.0.0": manifest, "2.9.0": manifest, "2.10.0": manifest},
	})
	withTestHome(t, home)
	defs, missing, err := resolveMCPAllow([]string{"srv"})
	if err != nil || len(missing) != 0 {
		t.Fatalf("plugin server should resolve: err=%v missing=%v", err, missing)
	}
	def, ok := defs["srv"].(map[string]any)
	if !ok {
		t.Fatalf("plugin server def lost: %v", defs)
	}
	args := def["args"].([]any)
	wantRoot := filepath.Join(home, ".claude", "plugins", "cache", "acme", "cool-mcp", "2.10.0")
	if args[0] != filepath.Join(wantRoot, "server.mjs") {
		t.Fatalf("CLAUDE_PLUGIN_ROOT must expand to the highest version dir %q, got %v", wantRoot, args)
	}
}

// —— 3. 解析不到 → 报错并列出缺名，不静默降级 ——

func TestResolveMCPAllowMissing(t *testing.T) {
	home := fakeHome(t, `{"mcpServers":{"ssh-mcp":{"type":"stdio","command":"/bin/echo"}}}`, nil)
	withTestHome(t, home)
	_, missing, err := resolveMCPAllow([]string{"ssh-mcp", "nope"})
	if err == nil {
		t.Fatal("missing names must produce an error, not silent degradation")
	}
	if len(missing) != 1 || missing[0] != "nope" {
		t.Fatalf("missing list should be exactly [nope], got %v", missing)
	}
	if !strings.Contains(err.Error(), "nope") {
		t.Fatalf("error must name the missing server, got %v", err)
	}
}

// 同名时 user 级优先于插件清单。
func TestResolveMCPAllowUserFirst(t *testing.T) {
	home := fakeHome(t, `{"mcpServers":{"dup":{"type":"stdio","command":"user-cmd"}}}`,
		map[string]map[string]string{
			"org/p": {"1.0.0": `{"mcpServers":{"dup":{"command":"plugin-cmd"}}}`},
		})
	withTestHome(t, home)
	defs, _, err := resolveMCPAllow([]string{"dup"})
	if err != nil {
		t.Fatal(err)
	}
	if defs["dup"].(map[string]any)["command"] != "user-cmd" {
		t.Fatalf("user-level definition must win, got %v", defs)
	}
}

// 版本比较：数值分段（9 < 10），与字典序区分。
func TestVersionLessNumeric(t *testing.T) {
	if !versionLess("2.9.0", "2.10.0") {
		t.Fatal("2.9.0 must be less than 2.10.0 numerically")
	}
	if versionLess("2.10.0", "2.9.0") || versionLess("1.0.0", "1.0.0") {
		t.Fatal("version comparison broken")
	}
}

// —— 4. bundled_skills=false 生成临时 settings（0600，workdir 下）——

func TestBundledSkillsSettings(t *testing.T) {
	cfg, selfExe := fakeEnv(t, "{\"type\":\"result\",\"result\":\"ok\"}\n", "0")
	cfg.Agent.BundledSkills = false
	normal, _, _, _, _ := RunAgentCell(context.Background(), cfg, agentCell(), 1, "", selfExe, nil, "")
	if !normal {
		t.Fatal("setup should end normally")
	}
	// settings 是一次性临时文件，会话结束即删——盘上不残留，旗标必须指到它
	if m, _ := filepath.Glob(filepath.Join(cfg.Workdir, "settings-agent-*.json")); len(m) != 0 {
		t.Fatalf("temp settings file must be removed after the session, found %v", m)
	}
	args := argsOf(t, cfg)
	settingsFlag := -1
	for i, a := range args {
		if a == "--settings" {
			settingsFlag = i
		}
	}
	if settingsFlag < 0 {
		t.Fatalf("spawn must pass --settings, args=%v", args)
	}
	got := args[settingsFlag+1]
	if filepath.Dir(got) != cfg.Workdir || !strings.HasPrefix(filepath.Base(got), "settings-agent-") {
		t.Fatalf("--settings must point at a generated temp file in workdir, got %q", got)
	}
	// 生成器的产物契约单独验：0600 + 只带 disableBundledSkills:true
	f, err := writeTempJSON(cfg.Workdir, "settings-agent-*.json", map[string]any{"disableBundledSkills": true})
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(f)
	data, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	var s map[string]any
	if err := json.Unmarshal(data, &s); err != nil || s["disableBundledSkills"] != true {
		t.Fatalf("settings file should only carry disableBundledSkills:true, got %s", data)
	}
	if fi, err := os.Stat(f); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("temp settings file must be 0600, got %v", fi.Mode().Perm())
	}
}

// bundled_skills 缺省 true = 完全不碰（无 --settings 旗标、无文件）。
func TestBundledSkillsDefaultNoop(t *testing.T) {
	cfg, selfExe := fakeEnv(t, "{\"type\":\"result\",\"result\":\"ok\"}\n", "0")
	normal, _, _, _, _ := RunAgentCell(context.Background(), cfg, agentCell(), 1, "", selfExe, nil, "")
	if !normal {
		t.Fatal("setup should end normally")
	}
	if m, _ := filepath.Glob(filepath.Join(cfg.Workdir, "settings-agent-*.json")); len(m) != 0 {
		t.Fatal("default must not write a settings file")
	}
	for _, a := range argsOf(t, cfg) {
		if a == "--settings" {
			t.Fatal("default must not pass --settings")
		}
	}
}

// —— 5. mcp_allow + bundled_skills + extra_args 共存：旗标顺序固定，extra_args 殿后 ——

func TestMCPBundledExtraArgsOrder(t *testing.T) {
	home := fakeHome(t, `{"mcpServers":{"ssh-mcp":{"type":"stdio","command":"/bin/echo"}}}`, nil)
	withTestHome(t, home)
	cfg, selfExe := fakeEnv(t, "{\"type\":\"result\",\"result\":\"ok\"}\n", "0")
	cfg.Agent.BundledSkills = false
	cfg.Agent.ExtraArgs = []string{"--verbose-model", "on"}
	cfg.Agent.MCPAllow = []string{"ssh-mcp"}
	normal, _, _, _, _ := RunAgentCell(context.Background(), cfg, agentCell(), 1, "", selfExe, nil, "")
	if !normal {
		t.Fatal("setup should end normally")
	}
	args := argsOf(t, cfg)
	pos := func(flag string) int {
		for i, a := range args {
			if a == flag {
				return i
			}
		}
		t.Fatalf("flag %q missing, args=%v", flag, args)
		return -1
	}
	pStrict, pCfg, pSettings, pExtra := pos("--strict-mcp-config"), pos("--mcp-config"), pos("--settings"), pos("--verbose-model")
	if !(pStrict < pCfg && pCfg < pSettings && pSettings < pExtra) {
		t.Fatalf("flag order must be strict-mcp-config < mcp-config < settings < extra_args, got %v", args)
	}
	if args[len(args)-1] != "on" {
		t.Fatalf("extra_args values must stay at the very end, args=%v", args)
	}
	mcpFile := args[pCfg+1]
	if filepath.Dir(mcpFile) != cfg.Workdir || !strings.HasPrefix(filepath.Base(mcpFile), "mcp-allow-") {
		t.Fatalf("--mcp-config must point at a generated temp file in workdir, got %q", mcpFile)
	}
}

// —— 6. config 解析：mcp_allow / bundled_skills ——

func TestConfigMCPAndBundled(t *testing.T) {
	cfgJSON := `{
	  "workdir": ".autoloop/state/wd", "binding": "b.md", "shell": "/bin/sh",
	  "agent": {"cmd": "claude -p", "permission_mode": "auto",
	            "mcp_allow": ["ssh-mcp", "context-mode"], "bundled_skills": false}
	}`
	p := testConfigPath(t, t.TempDir())
	if err := os.WriteFile(p, []byte(cfgJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(p)
	if err != nil {
		t.Fatalf("mcp_allow/bundled_skills must parse: %v", err)
	}
	if len(cfg.Agent.MCPAllow) != 2 || cfg.Agent.MCPAllow[1] != "context-mode" {
		t.Fatalf("mcp_allow lost: %v", cfg.Agent.MCPAllow)
	}
	if cfg.Agent.BundledSkills != false {
		t.Fatal("bundled_skills:false lost")
	}
	// 缺省 = true（不碰）
	p2 := testConfigPath(t, t.TempDir())
	minimal := `{"workdir":".autoloop/state/wd","binding":"b","shell":"/bin/sh","agent":{"cmd":"claude -p","permission_mode":"auto"}}`
	if err := os.WriteFile(p2, []byte(minimal), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg2, err := LoadConfig(p2)
	if err != nil || !cfg2.Agent.BundledSkills {
		t.Fatalf("bundled_skills must default to true, got %v err=%v", cfg2.Agent.BundledSkills, err)
	}
}
