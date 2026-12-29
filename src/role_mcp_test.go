package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 会话内工具隔离｜三个助手共享同一主会话｜检索与编码各见自己的服务，审查未分配则无 MCP。
func TestClaudeHelperMCP(t *testing.T) {
	withTestHome(t, fakeHome(t, `{"mcpServers":{"docs":{"command":"docs"},"repo":{"command":"repo"}}}`, nil))
	cfg, err := LoadConfig(roleTestCfg(t, t.TempDir(), `, "agents":{"worker":{
 "mcp_allow":["docs","repo"],"subagent_models":{"lookup":"haiku","coder":"sonnet","reviewer":"sonnet"},
 "subagent_mcp":{"lookup":["docs"],"coder":["repo"]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	a := effectiveAgent(cfg, agentCell())
	c := newSession("claude")
	defer c.close()
	dir := t.TempDir()
	args, err := c.arguments(a, dir)
	cmd := strings.Join(args, " ")
	if err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "claude-agents-*.json"))
	if len(files) != 1 || !strings.Contains(cmd, "--strict-mcp-config") {
		t.Fatal(cmd)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	var roles map[string]struct{ Tools []string }
	if err := json.Unmarshal(data, &roles); err != nil {
		t.Fatal(err)
	}
	for role, want := range map[string]string{"lookup": "mcp__docs__*", "coder": "mcp__repo__*", "reviewer": ""} {
		var names []string
		tools := roles["loop_"+role].Tools
		for _, tool := range tools {
			if strings.HasPrefix(tool, "mcp__") {
				names = append(names, tool)
			}
		}
		if len(tools) == 0 || strings.Join(names, ",") != want {
			t.Fatalf("%s: %v", role, tools)
		}
	}
}

// 错误配置｜越权、通配、未知助手、Codex 原生子角色｜加载阶段拒绝。
func TestInvalidHelperMCP(t *testing.T) {
	for _, sub := range []string{`"lookup":["ssh"]`, `"lookup":["*"]`, `"unknown":[]`, `"lookup":null`, `"lookup":["docs","docs"]`} {
		path := roleTestCfg(t, t.TempDir(), `, "agents":{"worker":{"mcp_allow":["docs"],"subagent_models":{"lookup":"haiku"},"subagent_mcp":{`+sub+`}}}`)
		if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), "subagent_mcp") {
			t.Fatal(sub, err)
		}
	}
}

// Codex 角色白名单｜模拟本地命令列举、复查、发车｜禁用无关服务，不能启用禁用项，复查不一致拒绝启动。
func TestCodexScopedMCP(t *testing.T) {
	cfg, exe := fakeEnv(t, "", "0")
	script := `#!/bin/sh
case " $* " in
 *" mcp list "*)
 enabled=true
 case "$*" in *"mcp_servers.docs.enabled=false"*) if test -z "$IGNORE"; then enabled=false; fi;; esac
 echo '[{"name":"docs","enabled":'$enabled',"transport":{"type":"streamable_http"}},{"name":"repo","enabled":true,"transport":{"type":"stdio"}},{"name":"off","enabled":false}]'
 ;;
 *" exec "*)
 cat >/dev/null
 echo "$*" >> "$ARGS_OUT"
 echo '{"type":"turn.completed"}'
 ;;
esac
`
	if err := os.WriteFile(cfg.Agent.Cmd, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	cfg.Agent = AgentCfg{Provider: "codex", Cmd: cfg.Agent.Cmd + " exec", Sandbox: "read-only", MCPAllow: []string{"repo"}}
	run := func() bool {
		ok, _, _, _, _ := RunAgentCell(context.Background(), cfg, agentCell(), 1, "", exe, nil, "")
		return ok
	}
	if !run() {
		t.Fatal("scoped launch failed")
	}
	cfg.Env["IGNORE"] = "1"
	if run() {
		t.Fatal("unfiltered launch")
	}
	cfg.Agent.MCPAllow = []string{"off"}
	if run() {
		t.Fatal("disabled server accepted")
	}
	args, err := os.ReadFile(cfg.Env["ARGS_OUT"])
	if err != nil || strings.Count(string(args), "exec") != 1 || !strings.Contains(string(args), "mcp_servers.docs.enabled=false") || strings.Contains(string(args), "enabled=true") {
		t.Fatalf("%s %v", args, err)
	}
}

// 空名单与热载｜从允许一个服务改成全禁｜不能回落默认环境或遗留助手权限。
func TestEmptyMCPAndReload(t *testing.T) {
	root := t.TempDir()
	path := roleTestCfg(t, root, `, "agents":{"worker":{"mcp_allow":["docs"],"subagent_models":{"coder":"sonnet"},"subagent_mcp":{"coder":["docs"]}}}`)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	roleTestCfg(t, root, `, "agents":{"worker":{"mcp_allow":[],"subagent_models":{"coder":"sonnet"},"subagent_mcp":{}}}`)
	if err := reloadHot(&cfg, path); err != nil {
		t.Fatal(err)
	}
	a := effectiveAgent(cfg, agentCell())
	if a.MCPAllow == nil || len(a.MCPAllow) != 0 || a.SubagentMCP == nil || len(a.SubagentMCP) != 0 {
		t.Fatal(a)
	}
	c := newSession("claude")
	defer c.close()
	args, err := c.arguments(a, root)
	cmd := strings.Join(args, " ")
	if err != nil || !strings.Contains(cmd, "--strict-mcp-config") {
		t.Fatal(cmd, err)
	}
	files, _ := filepath.Glob(filepath.Join(root, "mcp-allow-*.json"))
	if len(files) != 1 {
		t.Fatal(files)
	}
	data, err := os.ReadFile(files[0])
	if err != nil || !strings.Contains(string(data), `"mcpServers": {}`) {
		t.Fatalf("%s %v", data, err)
	}
	roleTestCfg(t, root, `, "agents":{"worker":{"mcp_allow":null}}`)
	if err := reloadHot(&cfg, path); err == nil || effectiveAgent(cfg, agentCell()).MCPAllow == nil {
		t.Fatal("invalid reload changed policy")
	}
}
