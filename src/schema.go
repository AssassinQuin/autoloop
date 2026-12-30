package main

import (
	"encoding/json"
	"sort"
	"strings"
)

// 只约束已有机器协议，普通开发、拆分及自定义输出保持原样。
// CLI 负责输出形状；宿主仍须校验白名单、执行权限和实际验收结果。
type schemaFields map[string]any

func strictObject(props schemaFields) schemaFields {
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return schemaFields{"type": "object", "properties": props, "required": keys, "additionalProperties": false}
}
func choice(values []string) schemaFields {
	sort.Strings(values)
	return schemaFields{"type": "string", "enum": values}
}
func outputSchema(cfg Config, c *Cell, a AgentCfg) schemaFields {
	if a.Provider != "codex" {
		return nil
	}
	for _, arg := range a.ExtraArgs {
		if arg == "--output-schema" || strings.HasPrefix(arg, "--output-schema=") {
			return nil
		}
	}
	text := schemaFields{"type": "string"}
	switch {
	case c.ReviewOf != "":
		return strictObject(schemaFields{"verdict": choice([]string{"approve", "revise", "evidence_missing"}), "reason": text})
	case c.Kind == "plan" && cfg.Goal != nil:
		g := cfg.Goal
		roles := []string{}
		for _, role := range roleNames(cfg) {
			if g.Review == nil || (role != "planner" && role != g.Review.Agent) {
				roles = append(roles, role)
			}
		}
		field, options := "check", g.Checks
		if len(g.TaskChecks) > 0 {
			field, options = "type", g.TaskChecks
		}
		var values []string
		for k := range options {
			values = append(values, k)
		}
		if len(values) == 0 {
			return nil
		}
		task := strictObject(schemaFields{"title": text, "brief": text, "agent": choice(roles), field: choice(values), "scenarios": schemaFields{"type": "array", "items": text, "minItems": 1, "maxItems": 8}})
		return strictObject(schemaFields{"reason": text, "tasks": schemaFields{"type": "array", "items": task, "minItems": 1, "maxItems": 6}})
	case c.checklist:
		return strictObject(schemaFields{"goal": text, "code": text, "comments": text, "docs": text, "tests": text, "process": text})
	}
	return nil
}

func checklistMessage(raw string) string {
	var fields map[string]string
	if json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 6 {
		return raw
	}
	b, _ := json.Marshal(fields)
	return "AUTOLOOP_CHECKS " + string(b)
}
