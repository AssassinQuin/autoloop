// init 子命令（design §19 初始化段）的测试：探测、骨架生成、已有配置不碰。
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitScaffoldsProject(t *testing.T) {
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "autoloop.json")
	// 注入假的本机能力：一个 user 级 MCP + 一个插件 MCP + 插件缓存
	home := dir
	userJSON := filepath.Join(home, ".claude.json")
	os.WriteFile(userJSON, []byte(`{"mcpServers":{"ssh-mcp":{"command":"x"}}}`), 0o644)
	cache := filepath.Join(home, ".claude", "plugins", "cache", "org", "someplug", "1.0.0", ".claude-plugin")
	os.MkdirAll(cache, 0o755)
	os.WriteFile(filepath.Join(cache, "plugin.json"), []byte(`{"mcpServers":{"plug-mcp":{"command":"y"}}}`), 0o644)
	savedUser, savedCache := userClaudeJSONPath, pluginsCachePath
	userClaudeJSONPath = func() string { return userJSON }
	pluginsCachePath = func() string { return filepath.Join(home, ".claude", "plugins", "cache") }
	defer func() { userClaudeJSONPath, pluginsCachePath = savedUser, savedCache }()
	// 注入绑定模板
	tplDir := filepath.Join(dir, "docs")
	os.MkdirAll(tplDir, 0o755)
	os.WriteFile(filepath.Join(tplDir, "binding-template.md"), []byte("# 模板：全绿/管线/路线"), 0o644)
	savedTpl := bindingTemplatePath
	bindingTemplatePath = func(selfExe string) string { return filepath.Join(tplDir, "binding-template.md") }
	defer func() { bindingTemplatePath = savedTpl }()

	savedCfg := cfgPath
	cfgPath = cfgFile
	defer func() { cfgPath = savedCfg }()

	if err := cmdInit(nil); err != nil {
		t.Fatalf("init: %v", err)
	}
	// 配置骨架：JSON 合法、探测到的 MCP 进了 mcp_allow、agents 空注册表在场
	data, err := os.ReadFile(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	for _, want := range []string{`"private/autoloop"`, `"ssh-mcp"`, `"plug-mcp"`, `"AskUserQuestion"`, `"agents": {}`} {
		if !strings.Contains(s, want) {
			t.Fatalf("scaffold missing %s:\n%s", want, s)
		}
	}
	if _, err := LoadConfig(cfgPath); err != nil {
		t.Fatalf("scaffold must pass LoadConfig: %v", err)
	}
	// 知识文件骨架
	if data, err = os.ReadFile(filepath.Join(dir, "private", "autoloop", "binding.md")); err != nil || !strings.Contains(string(data), "模板：全绿") {
		t.Fatalf("binding scaffold should come from template: err=%v data=%q", err, data)
	}
	coder, err := os.ReadFile(filepath.Join(dir, "private", "autoloop", "rules-coder.md"))
	if err != nil || !strings.Contains(string(coder), "单元测试是第一交付物") {
		t.Fatalf("coder rules scaffold must carry unit-test discipline: err=%v", err)
	}
	// 再跑一次必须拒绝——init 不覆盖
	if err := cmdInit(nil); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("second init must refuse: %v", err)
	}
}

// 测什么：init 扫描项目栈后以注册形式生成项目级 .claude/agents 最小子 agent。
// 输入：含 go.mod 的临时项目 + 预置一个 autoloop- 前缀同名旧 agent 文件。
// 期望：按栈生成 autoloop-coder/autoloop-reviewer（含栈测试命令）；文件不设
// tools 白名单并声明能力归项目装配；已有文件原样保留。
func TestInitGeneratesProjectAgents(t *testing.T) {
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "autoloop.json")
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n\ngo 1.22\n"), 0o644)
	// 预置旧 autoloop-reviewer agent——init 不覆盖项目已有配置
	old := filepath.Join(dir, ".claude", "agents", "autoloop-reviewer.md")
	os.MkdirAll(filepath.Dir(old), 0o755)
	os.WriteFile(old, []byte("---\nname: coder\n---\n旧的"), 0o644)

	tplDir := filepath.Join(dir, "docs")
	os.MkdirAll(tplDir, 0o755)
	os.WriteFile(filepath.Join(tplDir, "binding-template.md"), []byte("# 模板"), 0o644)
	savedTpl := bindingTemplatePath
	bindingTemplatePath = func(string) string { return filepath.Join(tplDir, "binding-template.md") }
	defer func() { bindingTemplatePath = savedTpl }()
	savedCfg := cfgPath
	cfgPath = cfgFile
	defer func() { cfgPath = savedCfg }()

	if err := cmdInit(nil); err != nil {
		t.Fatalf("init: %v", err)
	}
	coder, err := os.ReadFile(old)
	if err != nil || !strings.Contains(string(coder), "旧的") {
		t.Fatalf("existing project agent must not be overwritten: err=%v data=%q", err, coder)
	}
	newCoder, err := os.ReadFile(filepath.Join(dir, ".claude", "agents", "autoloop-coder.md"))
	if err != nil {
		t.Fatalf("coder agent should be generated: %v", err)
	}
	if !strings.Contains(string(newCoder), "go test ./...") {
		t.Fatalf("go project coder agent must carry stack test command, got:\n%s", newCoder)
	}
	if strings.Contains(string(newCoder), "tools:") {
		t.Fatalf("generated agent must not preset a tools whitelist, got:\n%s", newCoder)
	}
	if !strings.Contains(string(newCoder), "MCP") || !strings.Contains(string(newCoder), "skill") {
		t.Fatalf("generated agent must hand capability wiring to the project, got:\n%s", newCoder)
	}
}

// 测什么：种子内容优先取插件模板并替换栈占位（数据源外置，改模板即改种子）。
// 输入：注入的临时模板目录，coder 模板带 __STACK__/__TEST_CMD__ 与自定义标记。
// 期望：生成文件含替换后的栈标签、栈测试命令与模板自定义标记，无残留占位。
func TestInitAgentTemplatesTakePrecedence(t *testing.T) {
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "autoloop.json")
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n\ngo 1.22\n"), 0o644)

	tplDir := filepath.Join(dir, "docs")
	os.MkdirAll(tplDir, 0o755)
	os.WriteFile(filepath.Join(tplDir, "binding-template.md"), []byte("# 模板"), 0o644)
	savedTpl := bindingTemplatePath
	bindingTemplatePath = func(string) string { return filepath.Join(tplDir, "binding-template.md") }
	defer func() { bindingTemplatePath = savedTpl }()
	agentDir := filepath.Join(dir, "tpl", "agents")
	os.MkdirAll(agentDir, 0o755)
	os.WriteFile(filepath.Join(agentDir, "autoloop-coder.md"),
		[]byte("---\nname: autoloop-coder\n---\n自定义种子 __STACK__ @ __TEST_CMD__\n"), 0o644)
	os.WriteFile(filepath.Join(agentDir, "autoloop-reviewer.md"),
		[]byte("---\nname: autoloop-reviewer\n---\n自定义审查种子\n"), 0o644)
	savedAgentDir := agentTemplateDir
	agentTemplateDir = func(string) string { return agentDir }
	defer func() { agentTemplateDir = savedAgentDir }()
	savedCfg := cfgPath
	cfgPath = cfgFile
	defer func() { cfgPath = savedCfg }()

	if err := cmdInit(nil); err != nil {
		t.Fatalf("init: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".claude", "agents", "autoloop-coder.md"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	if !strings.Contains(got, "自定义种子 go @ cd <module> && go test ./...") {
		t.Fatalf("template markers must be substituted with stack data, got:\n%s", got)
	}
	if strings.Contains(got, "__STACK__") || strings.Contains(got, "__TEST_CMD__") {
		t.Fatalf("placeholders must not survive substitution, got:\n%s", got)
	}
}
