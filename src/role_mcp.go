package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

func validateMCPPolicy(a AgentCfg) error {
	if a.Provider == "codex" {
		if a.SubagentMCP != nil {
			return fmt.Errorf("subagent_mcp: Codex helpers inherit MCP; use separate queue roles with mcp_allow")
		}
		if a.MCPAllow != nil {
			exe, ok := strings.CutSuffix(a.Cmd, " exec")
			if !ok || len(strings.Fields(exe)) != 1 || len(a.ExtraArgs) > 0 {
				return fmt.Errorf("mcp_allow: scoped Codex requires '<executable> exec' without extra_args so discovery matches execution")
			}
		}
	}
	if a.SubagentMCP != nil && a.MCPAllow == nil {
		return fmt.Errorf("subagent_mcp: parent mcp_allow must be explicit (use [] to allow none)")
	}
	for i, n := range a.MCPAllow {
		if strings.TrimSpace(n) == "" || slices.Contains(a.MCPAllow[:i], n) {
			return fmt.Errorf("mcp_allow: empty or duplicate server %q", n)
		}
	}
	for role, names := range a.SubagentMCP {
		if _, ok := a.SubagentModels[role]; !ok || names == nil {
			return fmt.Errorf("subagent_mcp.%s: requires a configured subagent model and an array", role)
		}
		for i, n := range names {
			if strings.Trim(n, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") != "" || strings.Contains(n, "__") || !slices.Contains(a.MCPAllow, n) || slices.Contains(names[:i], n) {
				return fmt.Errorf("subagent_mcp.%s: expected unique plain server names from mcp_allow, got %q", role, n)
			}
		}
	}
	return nil
}

func checkMCP(cfg Config, a AgentCfg) error {
	if a.Provider == "codex" {
		_, err := codexMCPFlags(context.Background(), cfg, a)
		return err
	}
	_, _, err := resolveMCPAllow(a.MCPAllow)
	return err
}

// 只解码名称、开关和传输类型。完整列表及诊断可能含凭证，不得写入日志或提示词。
type codexServer struct {
	Name      string `json:"name"`
	Enabled   *bool  `json:"enabled"`
	Transport struct {
		Type string `json:"type"`
	} `json:"transport"`
}

func codexInventory(ctx context.Context, cfg Config, command string, options ...string) (map[string]string, error) {
	var stdout strings.Builder
	_, code, timeout, err := runCLI(ctx, cfg.Shell, command, append(options, "mcp", "list", "--json"), cfg.Root, envSlice(cfg.Env), nil, 15*time.Second, func(line string) { stdout.WriteString(line); stdout.WriteByte('\n') })
	if err != nil || timeout || code != 0 {
		return nil, fmt.Errorf("codex mcp list failed (exit=%d, timeout=%t)", code, timeout)
	}
	var servers []codexServer
	if err := json.Unmarshal([]byte(stdout.String()), &servers); err != nil || servers == nil {
		return nil, fmt.Errorf("invalid codex mcp list response")
	}
	enabled := map[string]string{}
	for _, s := range servers {
		if s.Name == "" || s.Enabled == nil {
			return nil, fmt.Errorf("incomplete codex mcp list response")
		}
		if *s.Enabled {
			enabled[s.Name] = s.Transport.Type
		}
	}
	return enabled, nil
}

// Codex 原生子助手共享父会话权限。仅在独立格发车时缩小集合，复查名单完全匹配才执行。
func codexMCPFlags(ctx context.Context, cfg Config, a AgentCfg) ([]string, error) {
	if err := validateMCPPolicy(a); err != nil {
		return nil, err
	}
	exe := strings.TrimSuffix(a.Cmd, " exec")
	active, err := codexInventory(ctx, cfg, exe)
	if err != nil {
		return nil, err
	}
	for _, name := range a.MCPAllow {
		if _, ok := active[name]; !ok {
			return nil, fmt.Errorf("mcp_allow: Codex server %q missing or disabled", name)
		}
	}
	var flags []string
	for name, transport := range active {
		if slices.Contains(a.MCPAllow, name) {
			continue
		}
		key := name
		if strings.Trim(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") != "" {
			key = fmt.Sprintf("%q", name)
		}
		override := "mcp_servers." + key + ".enabled=false"
		// 插件注入的 stdio 服务可能没有底层配置，单独覆盖 enabled 会缺少 transport。
		if transport == "stdio" {
			override = "mcp_servers." + key + `={command="disabled",enabled=false}`
		}
		flags = append(flags, override)
	}
	sort.Strings(flags)
	var options []string
	for _, f := range flags {
		options = append(options, "-c", f)
	}
	if len(options) > 0 {
		active, err = codexInventory(ctx, cfg, exe, options...)
		if err != nil {
			return nil, err
		}
		for _, name := range a.MCPAllow {
			if _, ok := active[name]; !ok {
				return nil, fmt.Errorf("mcp_allow: Codex lost required server %q after filtering", name)
			}
		}
		if len(active) != len(a.MCPAllow) {
			return nil, fmt.Errorf("mcp_allow: Codex did not apply MCP exclusions")
		}
	}
	return options, nil
}
