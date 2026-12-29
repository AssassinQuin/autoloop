package main

import (
	"fmt"
	"path/filepath"
	"sort"
)

func (c *codexStream) command(a AgentCfg, workdir string) (string, error) {
	if a.Model != "" && !validModelID(a.Model) {
		return "", fmt.Errorf("invalid codex model name")
	}
	cmd := a.Cmd + " --json --sandbox " + a.Sandbox
	if len(a.SubagentModels) > 0 {
		dir, err := filepath.Abs(workdir)
		if err != nil {
			return "", err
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
				return "", fmt.Errorf("write codex role: %w", err)
			}
			c.temp = append(c.temp, path)
			cmd += " -c " + quoteIfNeeded(fmt.Sprintf("agents.%s.config_file=%q", name, filepath.ToSlash(path)))
		}
	}
	return withModelAndArgs(cmd, a) + " -", nil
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
	completed map[string]any
	message   string
	cached    int64
}

func (c *codexStream) observe(line string) ([]string, bool) {
	event, _ := decodeEvent(line)
	switch event["type"] {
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
