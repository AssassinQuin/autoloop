// 三项流程复盘优化的测试：verify 红因显性化、运行参数快照注入、格边界热重载。
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 测什么：verify 红因行超时必带闸门上限值。
// 输入：超时/退出码两种形态。期望：超时行含 limit 读数，非超时行保持 exit= 码。
func TestVerifyFailNote(t *testing.T) {
	if got := verifyFailNote(true, -1, 300*time.Second); !strings.Contains(got, "limit 5m0s") {
		t.Fatalf("超时红因必须带上限值，得 %q", got)
	}
	if got := verifyFailNote(false, 7, 300*time.Second); got != "verify exit=7" {
		t.Fatalf("非超时红因保持 exit 码，得 %q", got)
	}
}

// 测什么：运行参数快照进提示词且含三类读数。
// 输入：带快照与不带两种调用。期望：带时出现专节与上限/费用/版本行；不带时整节缺席。
func TestBuildPromptRuntimeNote(t *testing.T) {
	cell := &Cell{ID: "c1", Kind: "agent", Verify: "true", Title: "t", Brief: "b", Status: "pending"}
	note := "- verify 闸门上限：20m0s\n- 费用闸：$250.00 触顶停机（已花 $10.00，4%）\n- 驱动器版本：0.6.2"
	p := BuildPrompt("R", "B", "", cell, 1, "", "/exe", "/gv", note)
	for _, want := range []string{"运行参数快照", "20m0s", "$250.00", "0.6.2"} {
		if !strings.Contains(p, want) {
			t.Fatalf("快照缺 %s", want)
		}
	}
	if strings.Contains(BuildPrompt("R", "B", "", cell, 1, "", "/exe", "/gv", ""), "运行参数快照") {
		t.Fatal("空快照不得出现专节")
	}
}

// 测什么：热重载只合安全键，启动期绑定键不被覆盖；坏配置保留旧值。
// 输入：旧配置 + 改了安全键与 cmd 的新配置文件、一份坏 JSON。
// 期望：安全键更新、cmd 不变；坏文件报错且配置零变动。
func TestReloadHotSafeKeys(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "cfg.json")
	oldJSON := `{"workdir":"wd","binding":"b.md","shell":"/bin/bash","max_cost_usd":100,
		"agent":{"cmd":"claude -p","permission_mode":"auto","mcp_allow":["a"],"model":"m1"}}`
	if err := os.WriteFile(cfgPath, []byte(oldJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	newJSON := `{"workdir":"wd","binding":"b.md","shell":"/bin/bash","max_cost_usd":250,"verify_timeout_sec":1200,"retro_every":5,
		"agent":{"cmd":"claude --dangerously-skip-permissions -p","permission_mode":"auto","mcp_allow":["a","b"]}}`
	if err := os.WriteFile(cfgPath, []byte(newJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := reloadHot(&cfg, cfgPath); err != nil {
		t.Fatalf("热重载: %v", err)
	}
	if cfg.MaxCostUSD != 250 || cfg.VerifyTimeout != 1200*time.Second || cfg.RetroEvery != 5 {
		t.Fatalf("安全键未更新: cost=%v timeout=%v retro=%v", cfg.MaxCostUSD, cfg.VerifyTimeout, cfg.RetroEvery)
	}
	if got := cfg.Agent.MCPAllow; len(got) != 2 || got[1] != "b" {
		t.Fatalf("mcp_allow 未更新: %v", got)
	}
	if cfg.Agent.Cmd != "claude -p" {
		t.Fatalf("启动期绑定键不得被热载覆盖，cmd=%q", cfg.Agent.Cmd)
	}
	if err := os.WriteFile(cfgPath, []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := reloadHot(&cfg, cfgPath); err == nil {
		t.Fatal("坏配置必须报错")
	}
	if cfg.MaxCostUSD != 250 {
		t.Fatalf("坏配置后旧值必须保留，cost=%v", cfg.MaxCostUSD)
	}
}
