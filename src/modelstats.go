package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 只在显式请求时回放流水。按发车时指定的模型聚合，避免用今天的配置回填历史。
func reportModels(workdir string, out io.Writer) error {
	f, err := os.Open(filepath.Join(workdir, "journal.jsonl"))
	if os.IsNotExist(err) {
		fmt.Fprintln(out, "暂无会话记录")
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	type totals struct {
		attempts, red, infra, giveup, rework                      int
		mcp, helpers, resumed, revisions, legacy                  int
		input, output, cache, reworkInput, reworkOutput, uncached int64
	}
	rows := map[string]totals{}
	failed, followup := map[string]totals{}, map[string]totals{}
	add := func(group map[string]totals, reason string, e JournalEntry) {
		if reason == "" {
			return
		}
		t := group[reason]
		t.attempts++
		t.input += e.InputTokens
		t.output += e.OutputTokens
		t.uncached += e.InputTokens
		if e.Provider == "codex" {
			t.uncached -= min(e.CacheReadInputTokens, e.InputTokens)
		}
		group[reason] = t
	}
	failedChecks := map[string]int{}
	reader := bufio.NewReader(f)
	skipped := 0
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil && err != io.EOF {
			return err
		}
		if len(line) == 0 {
			break
		}
		var e JournalEntry
		if json.Unmarshal(line, &e) != nil {
			skipped++
			continue
		}
		if e.Provider == "" {
			switch e.Kind {
			case "task-preflight", "task-prepare", "quality-check":
				if e.Exit != nil && *e.Exit != 0 {
					failedChecks[e.Kind]++
				}
			}
			continue
		}
		add(failed, e.Category, e)
		add(followup, e.RetryCause, e)
		if e.Model == "" {
			e.Model = "(default)"
		}
		key := e.Provider + " / " + e.Role + " / " + e.Model
		t := rows[key]
		t.attempts++
		if e.Resumed {
			t.resumed++
		}
		if e.Kind == "revise" {
			t.revisions++
		}
		if e.Kind == "pass" && e.Role == "reviewer" {
			note, _, _ := strings.Cut(e.Note, " | ")
			if reviewReturned(note) {
				t.legacy++
			}
		}
		var mcp, helper bool
		for _, name := range e.ToolsUsed {
			if strings.HasPrefix(name, "mcp__") {
				mcp = true
			}
			switch name {
			case "Agent", "Task", "collab_tool_call", "spawn_agent":
				helper = true
			}
		}
		if mcp {
			t.mcp++
		}
		if helper {
			t.helpers++
		}
		if e.Kind == "giveup" {
			t.giveup++
		}
		if e.Attempt > 1 || e.Revision > 0 {
			t.rework++
			t.reworkInput += e.InputTokens
			t.reworkOutput += e.OutputTokens
		}
		if e.Provider == "codex" {
			t.uncached += max(0, e.InputTokens-e.CacheReadInputTokens)
		} else {
			t.uncached += e.InputTokens
		}
		if e.Kind == "cell-red" {
			t.red++
		}
		if e.Kind == "infra" {
			t.infra++
		}
		t.input += e.InputTokens
		t.output += e.OutputTokens
		t.cache += e.CacheReadInputTokens
		rows[key] = t
	}
	fmt.Fprintln(out, "后端 / 角色 / 请求模型（按会话计数，MCP 和助手仅统计流水可见事件）")
	var keys []string
	for key := range rows {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		t := rows[key]
		fmt.Fprintf(out, "%s  尝试 %d  验收失败 %d  设施故障 %d  输入 %d  输出 %d  缓存读 %d  退回 %d  旧记录退回信号 %d  续接 %d  MCP %d  助手 %d  非缓存输入 %d  放弃 %d  重试或修订 %d（输入 %d 输出 %d）\n", key, t.attempts, t.red, t.infra, t.input, t.output, t.cache, t.revisions, t.legacy, t.resumed, t.mcp, t.helpers, t.uncached, t.giveup, t.rework, t.reworkInput, t.reworkOutput)
	}
	printCosts := func(label string, group map[string]totals) {
		var reasons []string
		for reason := range group {
			reasons = append(reasons, reason)
		}
		sort.Strings(reasons)
		for _, reason := range reasons {
			t := group[reason]
			fmt.Fprintf(out, "%s %s · %d 次 · 输入 %d · 非缓存 %d · 输出 %d\n", label, reason, t.attempts, t.input, t.uncached, t.output)
		}
	}
	printCosts("失败会话", failed)
	printCosts("后续处理", followup)
	if len(failedChecks) > 0 {
		fmt.Fprintf(out, "宿主检查非零退出 · 任务前置 %d · 交付准备 %d · 质量检查 %d\n", failedChecks["task-preflight"], failedChecks["task-prepare"], failedChecks["quality-check"])
	}
	if len(rows) == 0 {
		fmt.Fprintln(out, "暂无带后端标记的会话记录")
	}
	if skipped > 0 {
		fmt.Fprintf(out, "跳过 %d 条无法解析的流水记录\n", skipped)
	}
	return nil
}

// 这里只报告配置。MCP 继承不代表服务可用，配置助手也不表示实际调用。
func capabilityReport(cfg Config) string {
	var b strings.Builder
	fmt.Fprintf(&b, "规范 · 内置规则 + 项目规则 + 角色规则 · 预检 %d 项 · 质量检查 %v\n", len(cfg.Preflight), qualityNames(cfg))
	if len(cfg.QualityChecks) == 0 {
		b.WriteString("提醒：未配置 quality_checks，代码、注释和文档的自动检查范围取决于项目验收命令。\n")
	}
	if g := cfg.Goal; g != nil {
		fmt.Fprintf(&b, "目标模式 · 每批 1–6 项 · 串行 · decompose/refill/retro 不运行 · 专项映射 %d · 业务清单 %d\n", len(g.TaskChecks), len(g.Milestones))
		fmt.Fprintf(&b, "任务前置检查 %d · 交付准备 %d\n", len(g.TaskPreflight), len(g.TaskPrepare))
		if g.Review == nil {
			b.WriteString("提醒：未启用 goal.review，队列角色不会自动触发独立审阅和修订。\n")
		} else {
			if strings.Contains(g.Review.Snapshot, "git add") {
				b.WriteString("提醒：snapshot 包含 git add，会反复改变暂存区。请将暂存移到 task_prepare，快照改用 git-index。\n")
			}
			fmt.Fprintf(&b, "独立审阅 %s · 最多修订 %d 次 · 安全搁置 %t\n", g.Review.Agent, g.Review.MaxRevisions, g.DeferIfClean != "")
		}
		fmt.Fprintf(&b, "强制模型分离 %t\n", g.RequireDistinctModels)
		if g.Review != nil {
			if err := modelSeparation(cfg); err != nil {
				fmt.Fprintf(&b, "提醒：模型分离检查未通过 · %v\n", err)
			}
		} else {
			seen := map[string]string{}
			for _, role := range []string{"planner", "worker", "reviewer"} {
				if !RoleKnown(cfg, role) {
					continue
				}
				m := effectiveAgent(cfg, &Cell{Agent: role}).Model
				if prev := seen[m]; prev != "" {
					fmt.Fprintf(&b, "提醒：%s 和 %s 共用模型或 CLI 默认设置\n", prev, role)
				}
				seen[m] = role
			}
		}
	} else {
		fmt.Fprintf(&b, "普通队列 · 串行 · decompose 按格指定 · 补格窗口 %d · 复盘间隔 %d\n", cfg.MinWindow, cfg.RetroEvery)
	}
	for _, role := range roleNames(cfg) {
		a := effectiveAgent(cfg, &Cell{Agent: role})
		fmt.Fprintf(&b, "role %s: %s%s", role, a.Provider, modelPolicy(a))
		if a.Sandbox != "" {
			fmt.Fprintf(&b, " sandbox=%s", a.Sandbox)
		}
		if a.Model == "" {
			b.WriteString(" model=CLI默认")
		}
		if a.MCPAllow == nil {
			b.WriteString(" MCP=继承")
		} else if len(a.MCPAllow) == 0 {
			b.WriteString(" MCP=禁用")
		}
		if len(a.SubagentModels) == 0 {
			b.WriteString(" 助手=未配置")
		}
		b.WriteByte('\n')
	}
	return strings.TrimSpace(b.String())
}

// 只数已发车的格，避免把等待中的计划、待审任务算作执行记录。
func queueUsage(q *Queue) string {
	var plans, splits, refills, retros, handoffs, reviews, revisions int
	for _, c := range q.Cells {
		if c.Attempts == 0 {
			continue
		}
		switch c.Kind {
		case "plan":
			if c.PlanFor != "" {
				splits++
			} else {
				plans++
			}
		case "refill":
			refills++
		case "retro":
			retros++
		case "agent":
			if c.Handoff != "" {
				handoffs++
			}
			if c.ReviewOf != "" {
				reviews++
			} else if c.Revision > 0 {
				revisions++
			}
		}
	}
	return fmt.Sprintf("已执行任务（按格） · 目标规划 %d · 拆解 %d · 补格 %d · 复盘 %d · 显式交接 %d · 原生审阅 %d · 原生修订 %d", plans, splits, refills, retros, handoffs, reviews, revisions)
}
