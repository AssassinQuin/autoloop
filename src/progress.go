package main

import (
	"fmt"
	"sort"
	"strings"
)

type ProgressConfig struct {
	Current  bool `json:"current"`
	Recent   int  `json:"recent"`
	Upcoming int  `json:"upcoming"`
	Titles   bool `json:"titles"`
	Summary  bool `json:"summary"`
	Reasons  bool `json:"reasons"`
}

func defaultProgress() ProgressConfig {
	return ProgressConfig{Current: true, Recent: 5, Upcoming: 5, Titles: true, Summary: true, Reasons: true}
}
func (cfg Config) progressOptions() ProgressConfig {
	if cfg.Progress == nil {
		return defaultProgress()
	}
	return *cfg.Progress
}

// 只读快照。按执行序号取最近结果，旧版没有序号时按队列逆序展示。
type taskProgress struct {
	current, blocked *Cell
	recent, next     []*Cell
}

func (q *Queue) progress(opts ProgressConfig) taskProgress {
	var p taskProgress
	for i := len(q.Cells) - 1; i >= 0; i-- {
		c := q.Cells[i]
		switch c.Status {
		case "running", "measuring":
			p.current = c
		case "done", "blocked", "red", "evaluated", "deferred":
			p.recent = append(p.recent, c)
		case "pending":
			if c.LastResult == "infra" || c.LastResult == "evidence-missing" {
				p.recent = append(p.recent, c)
			}
		}
	}
	sort.SliceStable(p.recent, func(i, j int) bool { return p.recent[i].ResultSeq > p.recent[j].ResultSeq })
	if len(p.recent) > opts.Recent {
		p.recent = p.recent[:opts.Recent]
	}
	if q.Goal != nil && q.Goal.Achieved {
		return p
	}
	for _, c := range q.Cells {
		if c.Status == "blocked" {
			p.blocked = c
			break
		}
		if len(p.next) < opts.Upcoming && (c.Status == "pending" || c.Status == "red") {
			p.next = append(p.next, c)
			if len(p.next) == opts.Upcoming {
				break
			}
		}
	}
	return p
}

func progressText(text string, n int) string {
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > n {
		return string(runes[:n]) + "…"
	}
	return text
}

func taskAction(c *Cell) string {
	switch {
	case c.ReviewOf != "" && c.EvidenceRetries > 0:
		return "补核证据并独立复审"
	case c.ReviewOf != "":
		return "独立审阅并回归验证"
	case c.Kind == "plan" && c.PlanFor != "":
		return "拆解任务"
	case c.Kind == "plan":
		return "规划下一批任务"
	case c.Kind == "refill":
		return "补充队列"
	case c.Kind == "retro":
		return "复盘执行结果"
	case c.Decompose:
		return "先拆解再执行"
	case c.Kind == "run":
		return "执行命令并验收"
	case c.Verify == "":
		return "执行模型任务"
	default:
		if c.Revision > 0 {
			return "根据审阅意见修订并验收"
		}
		if c.Handoff != "" {
			return "接续已验收任务并验证"
		}
		return "模型执行并验收"
	}
}

// 依据驱动器判级生成原因，避免把模型自述当成验收结论。
func resultReason(c *Cell) string {
	switch c.Status {
	case "blocked":
		if c.LastResult == "evidence-missing" {
			return "审阅证据仍不足，待裁决"
		}
		if c.LastResult == "host-blocked" || c.Category == "infra" {
			return "宿主检查受阻，待裁决"
		}
		if c.LastResult == "giveup" {
			return "阻塞，执行角色放弃"
		}
		if c.LastResult == "revise" {
			return "阻塞，审阅修订未完成"
		}
		if c.LastResult == "cell-red" {
			return "阻塞，验收失败且重试耗尽"
		}
		return "阻塞，需核对记录"
	case "red":
		return "未通过，等待重试"
	case "pending":
		if c.LastResult == "evidence-missing" {
			return "待补证据并复审"
		}
		return "执行环境异常，待重试"
	case "deferred":
		return "已暂缓，等待重新规划"
	case "evaluated":
		if c.LastResult == "revise" || c.ReviewOf != "" {
			return "审阅退回，需修订"
		}
		return "已评估，目标未达标"
	}
	switch {
	case c.LastResult == "refill-miss" || c.Kind == "refill" && strings.HasPrefix(c.Note, "refill-miss:"):
		return "补充结束，无可补任务"
	case c.LastResult == "goal-step":
		return "完成，最终验收达标"
	case c.ReviewOf != "":
		return "完成，审阅批准且回归通过"
	case c.Kind == "plan":
		if c.PlanFor != "" {
			return "完成，拆解会话正常结束"
		}
		return "完成，规划结果已接收"
	case c.Kind == "refill" && c.LastResult == "":
		return "补充流程已结束，旧记录未标明结果"
	case c.Kind == "refill":
		return "完成，队列已补足"
	case c.Kind == "retro":
		return "完成，复盘会话正常结束"
	case c.Kind == "run" && c.Verify != "":
		return "完成，执行和验收均通过"
	case c.Verify != "":
		return "完成，任务验收通过"
	default:
		return "会话结束，未设独立验收"
	}
}

func progressName(c *Cell, titles, mobile bool) string {
	id := c.ID
	if mobile && !pushName.MatchString(id) {
		id = "未公开编号"
	}
	if !titles {
		return id
	}
	title := progressText(c.Title, 36)
	// 标题是唯一允许外发的自由文本，避免把误填为标题的整段命令或任务书发出去。
	if mobile {
		if c.Kind == "plan" && c.PlanFor != "" && !pushName.MatchString(c.PlanFor) {
			title = "拆解任务"
		}
		for _, raw := range []string{c.Cmd, c.Verify, c.Brief, c.StopIf, c.Note, c.Summary} {
			if raw != "" && (c.Title == raw || len(raw) >= 6 && strings.Contains(c.Title, raw)) {
				title = ""
				break
			}
		}
	}
	if title != "" && title != id {
		if mobile && strings.HasPrefix(c.ID, "goal-") {
			return title
		}
		return id + " " + title
	}
	return id
}

func (r *runner) progressPanel(mobile bool) string {
	opts := r.cfg.progressOptions()
	p := r.queue.progress(opts)
	var b strings.Builder
	name := func(c *Cell) string { return progressName(c, opts.Titles, mobile) }
	if opts.Current {
		b.WriteString("当前任务")
		if c := p.current; c != nil {
			if r.inactive && c.Status == "running" {
				fmt.Fprintf(&b, "：无活动驱动，上次中断于 %s", name(c))
			} else {
				fmt.Fprintf(&b, "：%s", name(c))
				if opts.Summary {
					b.WriteString("\n执行概述：")
					if c.Status == "measuring" {
						b.WriteString("等待目标验收")
					} else {
						fmt.Fprintf(&b, "%s · 第 %d 次尝试", taskAction(c), c.Attempts+1)
						if !mobile && c.Kind != "run" {
							a := effectiveAgent(r.cfg, c)
							fmt.Fprintf(&b, " · %s", roleFor(c))
							if a.Model != "" {
								fmt.Fprintf(&b, " · %s", a.Model)
							}
						}
					}
				}
			}
		} else if p.blocked != nil && r.queue.BlockedHead() != "" {
			fmt.Fprintf(&b, "：已阻塞 · %s", name(p.blocked))
		} else if r.queue.Goal != nil && r.queue.Goal.PendingCheck != "" {
			b.WriteString("：等待目标验收")
		} else {
			b.WriteString("：无正在执行的任务")
		}
	}
	if opts.Recent > 0 && (!mobile || len(p.recent) > 0) {
		if mobile {
			fmt.Fprintf(&b, "\n\n最近 %d 条任务", len(p.recent))
		} else {
			fmt.Fprintf(&b, "\n最近 %d 条任务", opts.Recent)
		}
		if len(p.recent) == 0 {
			b.WriteString("：暂无")
		}
		for i, c := range p.recent {
			fmt.Fprintf(&b, "\n%d. %s · ", i+1, name(c))
			if opts.Reasons {
				b.WriteString(resultReason(c))
			} else {
				b.WriteString(c.Status)
			}
			if opts.Summary && !mobile && c.Summary != "" && c.Status == "done" {
				fmt.Fprintf(&b, " · %s", progressText(c.Summary, 80))
			}
		}
	}
	if opts.Upcoming > 0 && (!mobile || len(p.next) > 0 || p.blocked != nil) {
		if mobile && len(p.next) == 0 {
			b.WriteString("\n\n后续任务")
		} else if mobile {
			fmt.Fprintf(&b, "\n\n接下来 %d 条任务", len(p.next))
		} else {
			fmt.Fprintf(&b, "\n接下来 %d 条任务", opts.Upcoming)
		}
		if len(p.next) > 0 && r.decisionRequired {
			b.WriteString("（待裁决后方可执行）")
		}
		if len(p.next) == 0 {
			switch {
			case p.blocked != nil:
				b.WriteString("：待解除阻塞")
			case r.queue.Goal != nil && !r.queue.Goal.Achieved:
				b.WriteString("：待验收或规划")
			default:
				b.WriteString("：暂无")
			}
		}
		for i, c := range p.next {
			action := taskAction(c)
			if c.Status == "red" || c.LastResult == "infra" {
				action = "重试 · " + action
			}
			fmt.Fprintf(&b, "\n%d. %s", i+1, name(c))
			if opts.Summary {
				fmt.Fprintf(&b, " · %s", action)
			}
		}
	}
	return strings.TrimSpace(b.String())
}

// 每张后台票据保留自己的最后一次进度，查询旧票据不会读到新一轮任务。
func (r *runner) saveProgress() {
	if r.ticketDir == "" {
		return
	}
	if err := writePrivateFile(r.ticketDir, "progress.txt", []byte(r.progressPanel(false))); err != nil {
		r.notifyFail("", "后台进度保存失败："+err.Error())
	}
}
