package main

import (
	"fmt"
	"os"
	"sort"
	"strings"
)

// 使用专用名字，不覆盖项目已有的 autoloop-coder 等角色。
var helperRoles = map[string]string{
	"lookup":   "只读检索。定位相关定义、调用点或失败证据，给出文件与行号。",
	"coder":    "在指定文件范围内完成最小改动并运行相关测试，只报告改动与验证结果。",
	"reviewer": "只读审查。核对改动和验证证据，只报告可复现问题、影响与位置。",
}

const helperLimits = "只完成分配的子任务，不再派发，不操作队列。结论限 300 字，不粘贴长日志。"

func validModelID(model string) bool {
	return model != "" && !strings.HasPrefix(model, "-") && strings.Trim(model, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-/:+@[]") == ""
}

func helperList(a AgentCfg) string {
	var items []string
	for role, model := range a.SubagentModels {
		item := "loop_" + role + "=" + model
		if a.SubagentMCP != nil {
			item += " mcp=[" + strings.Join(a.SubagentMCP[role], ",") + "]"
		}
		items = append(items, item)
	}
	sort.Strings(items)
	return strings.Join(items, ", ")
}

func modelPolicy(a AgentCfg) string {
	var b strings.Builder
	if a.Transport != "" {
		fmt.Fprintf(&b, " transport=%s", a.Transport)
		if a.Transport != "auto" {
			fmt.Fprintf(&b, " transport_provider=%s", a.TransportProvider)
		}
	}
	if a.MCPAllow != nil {
		fmt.Fprintf(&b, " mcp_allow=[%s]", strings.Join(a.MCPAllow, ","))
	}
	if a.Model != "" {
		fmt.Fprintf(&b, " model=%s", a.Model)
	}
	if a.RetryModel != "" {
		fmt.Fprintf(&b, " retry_model=%s", a.RetryModel)
	}
	if a.ResumeInputLimit > 0 {
		fmt.Fprintf(&b, " resume_input_limit=%d", a.ResumeInputLimit)
	}
	if a.ContextChars > 0 {
		fmt.Fprintf(&b, " context_chars=%d", a.ContextChars)
	}
	if len(a.SubagentModels) > 0 {
		fmt.Fprintf(&b, " subagents=[%s]", helperList(a))
	}
	return b.String()
}

// 文件只在本次会话存在。解析事件时不能重置文件清单，否则异常退出会遗留临时配置。
type sessionFiles struct{ temp []string }

func (f *sessionFiles) close() {
	for _, file := range f.temp {
		os.Remove(file)
	}
}
