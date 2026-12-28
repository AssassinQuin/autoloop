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
