package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

type claudeSession struct {
	sessionFiles
	result map[string]any
	legacy strings.Builder
}

func (c *claudeSession) execute(ctx context.Context, r executionRequest) (executionResult, error) {
	defer c.close()

	args, err := c.arguments(r.agent, r.cfg.Workdir)
	if err != nil {
		return executionResult{}, err
	}
	result := r.runCLI(ctx, r.agent.Cmd, args, []byte(r.prompt), c.observe)
	if result.err == nil {
		result.message, result.usage, result.err = c.finish(result.exit)
	}
	return result, nil
}

func (c *claudeSession) arguments(eff AgentCfg, workdir string) ([]string, error) {
	cmd := []string{"--max-turns", strconv.Itoa(eff.MaxTurns), "--output-format", "stream-json", "--verbose", "--permission-mode", eff.PermissionMode}
	if len(eff.AllowedTools) > 0 {
		cmd = append(cmd, "--allowedTools", strings.Join(eff.AllowedTools, ","))
	}
	if len(eff.DisallowedTools) > 0 {
		cmd = append(cmd, "--disallowedTools", strings.Join(eff.DisallowedTools, ","))
	}
	// MCP 白名单：驱动器自己解析每个名字的定义（user 级 → 插件清单），生成临时
	// 配置（0600）再用 --strict-mcp-config 独占挂载——项目不再手写 mcp 配置文件。
	// 解析不到 → 显性失败（validate 同样拦），绝不静默降级
	if eff.MCPAllow != nil {
		defs, _, err := resolveMCPAllow(eff.MCPAllow)
		if err != nil {
			return nil, fmt.Errorf("mcp_allow resolve: %w", err)
		}
		mcpFile, err := writeTempJSON(workdir, "mcp-allow-*.json", map[string]any{"mcpServers": defs})
		if err != nil {
			return nil, fmt.Errorf("mcp config write: %w", err)
		}
		c.temp = append(c.temp, mcpFile) // 临时白名单可能含凭证，会话结束即删
		cmd = append(cmd, "--strict-mcp-config", "--mcp-config", mcpFile)
	}
	// bundled_skills=false：驱动器生成最小 settings（0600），项目不再手写 settings 文件
	if !eff.BundledSkills {
		settingsFile, err := writeTempJSON(workdir, "settings-agent-*.json", map[string]any{"disableBundledSkills": true})
		if err != nil {
			return nil, fmt.Errorf("settings write: %w", err)
		}
		c.temp = append(c.temp, settingsFile)
		cmd = append(cmd, "--settings", settingsFile)
	}
	if len(eff.SubagentModels) > 0 {
		defs := map[string]map[string]any{}
		for role, model := range eff.SubagentModels {
			desc := helperRoles[role]
			def := map[string]any{"description": desc, "model": model, "prompt": desc + helperLimits}
			if role != "coder" || eff.SubagentMCP != nil {
				tools := []string{"Read", "Grep", "Glob"}
				if role == "coder" {
					tools = append(tools, "Edit", "Write", "Bash")
				}
				for _, name := range eff.SubagentMCP[role] {
					tools = append(tools, "mcp__"+name+"__*")
				}
				def["tools"] = tools
			}
			defs["loop_"+role] = def
		}
		path, err := writeTempJSON(workdir, "claude-agents-*.json", defs)
		if err != nil {
			return nil, fmt.Errorf("write claude roles: %w", err)
		}
		c.temp = append(c.temp, path)
		cmd = append(cmd, "--agents", path)
	}
	return withModelAndArgs(cmd, eff), nil
}

// 流式协议只接收 stdout，旧版单对象和带告警前缀的输出单独兼容。
func (c *claudeSession) observe(line string) ([]string, bool) {
	event, ok := decodeEvent(line)
	if !ok {
		c.legacy.WriteString(line)
		c.legacy.WriteByte('\n')
		return nil, true
	}
	if event["type"] == "result" {
		c.result = event
	}
	if event["type"] == "system" && event["subtype"] == "thinking_tokens" {
		return nil, false
	}
	return extractToolNames(event), true
}

func (c *claudeSession) finish(code int) (string, SessionUsage, error) {
	m := c.result
	if m == nil {
		var ok bool
		if m, ok = ExtractResultEvent([]byte(c.legacy.String())); !ok {
			return "", SessionUsage{}, fmt.Errorf("no result JSON from agent session (exit=%d)", code)
		}
	}
	u := extractUsage(m)
	if resultLooksInfra(m) {
		return "", u, fmt.Errorf("result carries is_error:true (session-level failure)")
	}
	msg, _ := m["result"].(string)
	return msg, u, nil
}

// ExtractResultJSON 从混杂输出里提取第一个能完整解析且含 "type" 键的 JSON 对象。
// 逐个 '{' 试解——Decoder 从偏移处读一个完整值，跨行 JSON 也能吃下。
func ExtractResultJSON(out []byte) (map[string]any, bool) {
	s := string(out)
	for i := 0; i < len(s); i++ {
		if s[i] != '{' {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(s[i:]))
		var m map[string]any
		if err := dec.Decode(&m); err != nil || m == nil {
			continue
		}
		if _, ok := m["type"]; ok {
			return m, true
		}
	}
	return nil, false
}

// ExtractResultEvent 从 stream-json 输出里取最后一个 type=result 事件（完成判定只认它——
// stream-json 首行是 init 事件，旧的首个 JSON 扫描会把 init 当结果）。没有显式 result
// 事件时退回旧的混杂全量扫描（告警行混杂、单对象输出的历史形态兼容）。
func ExtractResultEvent(out []byte) (map[string]any, bool) {
	lines := strings.Split(string(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		ln := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(ln, "{") {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(ln), &m); err != nil || m == nil {
			continue
		}
		if t, _ := m["type"].(string); t == "result" {
			return m, true
		}
	}
	m, ok := ExtractResultJSON(out)
	return m, ok && m["type"] == "result"
}

// extractToolNames 从 stream 事件里取 tool_use 的工具名：覆盖 assistant 整消息
// 与 content_block_start 两种形态。
func extractToolNames(m map[string]any) []string {
	var names []string
	if m["type"] == "assistant" {
		if msg, ok := m["message"].(map[string]any); ok {
			if content, ok := msg["content"].([]any); ok {
				for _, b := range content {
					if blk, ok := b.(map[string]any); ok && blk["type"] == "tool_use" {
						if n, _ := blk["name"].(string); n != "" {
							names = append(names, n)
						}
					}
				}
			}
		}
	}
	if m["type"] == "content_block_start" {
		if blk, ok := m["content_block"].(map[string]any); ok && blk["type"] == "tool_use" {
			if n, _ := blk["name"].(string); n != "" {
				names = append(names, n)
			}
		}
	}
	return names
}

// resultLooksInfra 结果事件是否按基础设施故障处理。subtype 优先于 is_error：
// 新版 claude 对「轮数用满」（error_max_turns）也带 is_error:true，而 §7.7 已定
// 轮数用满算格子红（交给验证命令判定），不是基础设施故障；其余 is_error:true
// （API/登录态类故障）仍是基础设施故障——会话正常退出但产物不可信，烧格子重试
// 只会把坏格标成 blocked。
func resultLooksInfra(m map[string]any) bool {
	if st, _ := m["subtype"].(string); st == "error_max_turns" {
		return false
	}
	isErr, _ := m["is_error"].(bool)
	return isErr
}
