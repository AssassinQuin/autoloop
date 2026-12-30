package main

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// 只覆盖已配置的自定义提供方。内置 openai 忽略该开关，不能宣称已切换。
func validateTransport(a AgentCfg) error {
	if a.Transport == "" && a.TransportProvider == "" {
		return nil
	}
	if a.Provider != "codex" {
		return fmt.Errorf("transport: only supported by codex")
	}
	switch a.Transport {
	case "auto", "https", "websocket":
	default:
		return fmt.Errorf("transport: expected auto, https or websocket")
	}
	id := a.TransportProvider
	if id == "" && a.Transport == "auto" {
		return nil
	}
	if id == "" || id == "openai" || strings.Trim(id, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") != "" {
		return fmt.Errorf("transport_provider: expected an existing custom Codex provider ID")
	}
	return nil
}

var codexThreadID = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

func (c *codexStream) execute(ctx context.Context, r executionRequest) (executionResult, error) {
	defer c.close()
	var policy []string
	if r.agent.MCPAllow != nil {
		flags, err := codexMCPFlags(ctx, r.cfg, r.agent)
		if err != nil {
			return executionResult{}, err
		}
		policy = flags
	}
	// 权限与配置放在 resume 前。只认本次进程观察到的 UUID，不按名称或 --last 恢复。
	persistent := !slices.Contains(r.agent.ExtraArgs, "--ephemeral")
	if persistent && codexThreadID.MatchString(r.resumeID) {
		c.resumeID = r.resumeID
		r.prompt += "\n\n继续同一任务。先核对当前文件和最新验收反馈，以本轮编号、权限和放弃路径为准，不重复已完成的工作。"
	}
	args, err := c.arguments(r.agent, r.cfg.Workdir)
	if err != nil {
		return executionResult{}, err
	}
	if r.schema != nil {
		data, err := json.Marshal(r.schema)
		if err != nil {
			return executionResult{}, err
		}
		dir, err := filepath.Abs(r.cfg.Workdir)
		if err != nil {
			return executionResult{}, err
		}
		path, err := writeTempData(dir, "codex-output-*.json", data)
		if err != nil {
			return executionResult{}, err
		}
		c.temp = append(c.temp, path)
		args = append([]string{"--output-schema", path}, args...)
	}
	result := r.runCLI(ctx, r.agent.Cmd, append(policy, args...), []byte(r.prompt), c.observe)
	if result.err == nil {
		result.message, result.usage, result.err = c.finish(result.exit)
	}
	result.usage.Resumed = c.resumeID != ""
	if persistent && codexThreadID.MatchString(c.threadID) {
		result.sessionID = c.threadID
	}
	return result, nil
}

func (c *codexStream) arguments(a AgentCfg, workdir string) ([]string, error) {
	if a.Model != "" && !validModelID(a.Model) {
		return nil, fmt.Errorf("invalid codex model name")
	}
	cmd := []string{"--json", "--sandbox", a.Sandbox}
	if len(a.SubagentModels) > 0 {
		dir, err := filepath.Abs(workdir)
		if err != nil {
			return nil, err
		}
		var roles []string
		for role := range a.SubagentModels {
			roles = append(roles, role)
		}
		sort.Strings(roles)
		for _, role := range roles {
			name := "loop_" + role
			desc := helperRoles[role]
			data := fmt.Sprintf("name = %q\ndescription = %q\nmodel = %q\ndeveloper_instructions = %q", name, desc, a.SubagentModels[role], desc+helperLimits)
			if role != "coder" {
				data += "\nsandbox_mode = \"read-only\""
			}
			path, err := writeTempData(dir, "codex-role-*.toml", []byte(data))
			if err != nil {
				return nil, fmt.Errorf("write codex role: %w", err)
			}
			c.temp = append(c.temp, path)
			cmd = append(cmd, "-c", fmt.Sprintf("agents.%s.config_file=%q", name, filepath.ToSlash(path)))
		}
	}
	if err := validateTransport(a); err != nil {
		return nil, err
	}
	cmd = withModelAndArgs(cmd, a)
	if a.Transport != "" && a.Transport != "auto" {
		cmd = append(cmd, "-c", "model_provider="+a.TransportProvider, "-c", fmt.Sprintf("model_providers.%s.supports_websockets=%t", a.TransportProvider, a.Transport == "websocket"))
	}
	if c.resumeID != "" {
		cmd = append(cmd, "resume", c.resumeID)
	}
	return append(cmd, "-"), nil
}

func (c *codexStream) finish(code int) (string, SessionUsage, error) {
	u := extractUsage(c.completed)
	u.CacheReadInputTokens = c.cached
	if c.completed == nil || code != 0 {
		return "", u, fmt.Errorf("codex session failed or incomplete (exit=%d)", code)
	}
	return c.message, u, nil
}

// 只消费 stdout 的协议事件，避免 stderr 的诊断或工具输出被误判为会话结束。
type codexStream struct {
	sessionFiles
	threadID, resumeID string
	completed          map[string]any
	message            string
	cached             int64
}

func (c *codexStream) observe(line string) ([]string, bool) {
	event, _ := decodeEvent(line)
	switch event["type"] {
	case "thread.started":
		c.threadID, _ = event["thread_id"].(string)
	case "turn.started", "turn.failed", "error":
		c.completed, c.message, c.cached = nil, "", 0
	case "turn.completed":
		c.completed = event
		usage, _ := event["usage"].(map[string]any)
		cached, _ := usage["cached_input_tokens"].(float64)
		c.cached = int64(cached)
	case "item.started", "item.completed":
		item, _ := event["item"].(map[string]any)
		kind, _ := item["type"].(string)
		switch kind {
		case "agent_message":
			if event["type"] == "item.completed" {
				c.message, _ = item["text"].(string)
			}
		case "tool_call":
			if name, _ := item["tool"].(string); name != "" {
				return []string{name}, true
			}
		case "mcp_tool_call":
			server, _ := item["server"].(string)
			tool, _ := item["tool"].(string)
			return []string{"mcp__" + server + "__" + tool}, true
		case "command_execution", "file_change", "web_search", "collab_tool_call":
			return []string{kind}, true
		}
	}
	return nil, true
}

// 某个计数器重置时单独使用本轮读数，避免负数或抵扣其他计数器。
func codexDelta(now, prev SessionUsage) SessionUsage {
	delta := func(n, p int64) int64 {
		if n >= p {
			return n - p
		}
		return n
	}
	now.InputTokens = delta(now.InputTokens, prev.InputTokens)
	now.OutputTokens = delta(now.OutputTokens, prev.OutputTokens)
	now.CacheReadInputTokens = delta(now.CacheReadInputTokens, prev.CacheReadInputTokens)
	now.CacheCreationInputTokens = delta(now.CacheCreationInputTokens, prev.CacheCreationInputTokens)
	return now
}
