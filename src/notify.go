// 自定义命令保留完整 JSON，个人微信只接收选定事件的摘要。
// 通知不是闸门：失败或超时不停循环——记 journal（notify-fail）并打一行日志，不静默。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// notifyTimeout 是单次通知命令的硬超时：通知挂死不能拖住循环。
const notifyTimeout = 30 * time.Second

// NotifyEvent 是交给通知命令的结构化事件（一行 JSON，stdin）。
type NotifyEvent struct {
	Instance         string `json:"instance,omitempty"`
	RunID            string `json:"run_id,omitempty"`
	DecisionRequired bool   `json:"decision_required,omitempty"`
	Question         string `json:"question,omitempty"`
	AttentionPath    string `json:"attention_path,omitempty"`
	LogPath          string `json:"log_path,omitempty"`
	ConfigPath       string `json:"config_path,omitempty"`
	NotifyStatus     string `json:"notify_status,omitempty"`
	Event            string `json:"event"` // cell-done / cell-red / stopped / retro / report / binary-swapped
	CellID           string `json:"cell_id,omitempty"`
	Title            string `json:"title,omitempty"`
	Attempt          int    `json:"attempt,omitempty"`
	InputTokens      int64  `json:"input_tokens,omitempty"`
	OutputTokens     int64  `json:"output_tokens,omitempty"`
	Tail             string `json:"tail,omitempty"`   // 验证输出尾部 / 复盘改动摘要 / journal 尾部（report）
	Reason           string `json:"reason,omitempty"` // stopped：停机原因
	Detail           string `json:"detail,omitempty"` // stopped：细节
	Panel            string `json:"panel,omitempty"`  // 当前面板文本
}

// 两个出口独立执行，部分失败须明确告知主对话。
func (r *runner) sendNotify(ev NotifyEvent) string {
	push := r.mobileNotify(ev)
	if r.cfg.Notify == "" {
		return push
	}
	cmd := r.sendCommand(ev)
	if push == "unconfigured" || push == "filtered" {
		return cmd
	}
	if cmd == "failed" && push == "failed" {
		return "failed"
	}
	if cmd == "command_ok" && push == "accepted" {
		return "accepted"
	}
	return "partial"
}

func (r *runner) sendCommand(ev NotifyEvent) string {
	if r.cfg.Notify == "" {
		return "unconfigured"
	}
	ev.Panel = r.renderPanel()
	shell, err := ResolveShell(r.cfg.Shell)
	if err != nil {
		r.notifyFail(ev.CellID, "notify: shell resolve: "+err.Error())
		return "failed"
	}
	payload, err := json.Marshal(ev)
	if err != nil {
		r.notifyFail(ev.CellID, "notify: marshal: "+err.Error())
		return "failed"
	}
	ctx, cancel := context.WithTimeout(context.Background(), notifyTimeout)
	defer cancel()
	out, code, timeout, serr := RunViaShellStdinCtx(ctx, shell, r.cfg.Notify, r.cfg.Root, envSlice(r.cfg.Env), payload, notifyTimeout)
	if serr != nil || timeout || code != 0 {
		r.notifyFail(ev.CellID, fmt.Sprintf("notify %s failed: exit=%v err=%v out=%s",
			ev.Event, code, serr, lastLines(string(out), 3)))
		return "failed"
	}
	return "command_ok"
}

// notifyFail 通知失败的显性记录：journal 一行（notify-fail）+ 驱动器日志一行，不停循环。
func (r *runner) notifyFail(cellID, msg string) {
	if r.logf != nil {
		r.logf("%s", msg)
	}
	if err := AppendJournal(r.workdir, JournalEntry{Cell: cellID, Kind: "notify-fail", Note: msg}); err != nil && r.logf != nil {
		r.logf("journal write failed: %v", err)
	}
}

// notifyCell 格级事件（cell-done / cell-red / retro）的统一入口。
func (r *runner) notifyCell(event string, cell *Cell, oc outcome) {
	r.sendNotify(NotifyEvent{Event: event, CellID: cell.ID, Title: cell.Title,
		Attempt: cell.Attempts, InputTokens: oc.usage.InputTokens, OutputTokens: oc.usage.OutputTokens, Tail: oc.tail})
}

// reportDue 定期报告到点判断：report_minutes=0 关。长任务由计时器报告，
// 零模型调用）——调用点在每格结束与 admit 等待循环每轮。
func (r *runner) reportDue() bool {
	return r.cfg.ReportMinutes > 0 && !r.lastReport.IsZero() &&
		time.Since(r.lastReport) >= time.Duration(r.cfg.ReportMinutes)*time.Minute
}

// sendReport 定期进度报告：当前面板 + 最近几条 journal。纯驱动器动作。
func (r *runner) sendReport() {
	r.sendNotify(NotifyEvent{Event: "report", InputTokens: r.queue.InputTokens, OutputTokens: r.queue.OutputTokens,
		Tail: r.journalTail(10)})
	r.lastReport = time.Now()
}

var errDecisionRequired = errors.New("main conversation decision required")

func decisionQuestion(reason string) string {
	switch reason {
	case "repeat-failure":
		return "连续三次出现相同失败，请核对根因和验收条件后再决定是否重试。"
	case "host-blocked":
		return "请检查宿主命令、权限及快照，处理阻塞后再续跑。"
	case "evidence-missing":
		return "请补齐指定快照的审阅证据，再安排独立复审。"
	case "review-limit":
		return "已达修订上限，请核对审阅意见，决定追加修订、调整范围或终止。"
	case "stop-file", "stop_if", "queue-empty":
		return ""
	case "max_attempts", "goal-round-limit", "goal-stalled":
		return "当前预算或进度限制已触发。请主对话核对验收证据，裁决是否调整路线、申请追加预算或终止。"
	case "startup", "config-reload", "stop-check-error", "infra-2", "machine-guard", "queue-save", "queue-reload", "goal-error":
		return "请主对话核对运行环境与队列完整性，裁决修复后能否安全续跑。"
	default:
		return "请主对话核对阻塞证据，裁决如何修复、调整任务或终止。未经裁决不要继续。"
	}
}

func (r *runner) needsAttention(reason, detail string) {
	r.stopWithEvidence(reason, detail, nil, "")
}

// 先保留现场，再调用通知命令。向监控进程的主对话输出事件，不依赖外部通知配置。
func (r *runner) stopWithEvidence(reason, detail string, cell *Cell, logPath string) {
	path := filepath.Join(r.workdir, "NEEDS-ATTENTION.md")
	question := decisionQuestion(reason)
	r.decisionRequired = question != ""
	r.saveProgress()
	ev := NotifyEvent{Event: "stopped", Reason: reason, Detail: detail, Question: question, DecisionRequired: r.decisionRequired,
		AttentionPath: path, ConfigPath: r.cfgAbsPath, LogPath: logPath, InputTokens: r.queue.InputTokens, OutputTokens: r.queue.OutputTokens}
	if cell != nil {
		ev.CellID = cell.ID
		ev.Title = cell.Title
		ev.Attempt = cell.Attempts
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# NEEDS-ATTENTION\n\n原因：%s\n\n%s\n\n", reason, question)
	if cell != nil {
		fmt.Fprintf(&b, "任务：%s · %s · 第 %d 次尝试\n\n", cell.ID, cell.Title, cell.Attempts)
	}
	fmt.Fprintf(&b, "现场证据（仅供核验）：%s\n\n%s\n\n流水尾部：\n%s\n\n日志目录：%s\n", detail, r.renderPanel(), r.journalTail(5), filepath.Join(r.workdir, "logs"))
	if err := os.WriteFile(path, []byte(b.String()), 0600); err != nil {
		fmt.Fprintf(os.Stderr, "无法保存裁决现场：%v\n", err)
		ev.AttentionPath = ""
	}
	if r.cfg.WXBot != "" {
		ev.Instance = r.cfg.WXBot
		ev.RunID = r.runID
	} else if r.cfg.PushPlus != nil {
		ev.Instance = r.cfg.PushPlus.Instance
		ev.RunID = r.runID
	}
	ev.NotifyStatus = r.sendNotify(ev)
	if !r.decisionRequired {
		return
	}
	emitDecision(ev)
}

func emitDecision(ev NotifyEvent) {
	ev.Detail = clipEvidence(ev.Detail)
	ev.Title = clipEvidence(ev.Title)
	payload, _ := json.Marshal(ev)
	fmt.Fprintf(os.Stderr, "AUTOLOOP_DECISION_REQUIRED %s\n", payload)
}

// 任务执行中只刷新展示选项，绝不从新配置接管通知命令、接收方或执行权限。
func (r *runner) refreshProgress() (bool, error) {
	if r.cfgAbsPath == "" {
		return false, nil
	}
	fresh, err := LoadConfig(r.cfgAbsPath)
	if err != nil {
		return false, err
	}
	changed := r.cfg.progressOptions() != fresh.progressOptions() || r.cfg.ReportMinutes != fresh.ReportMinutes
	r.cfg.Progress, r.cfg.ReportMinutes = fresh.Progress, fresh.ReportMinutes
	return changed, nil
}

// 由已落盘的队列生成快照，不并发读取执行器正在修改的任务。
func (r *runner) executeWithReports(ctx context.Context, cell *Cell, selfExe, queuePath string) outcome {
	if r.ticketDir == "" && r.cfg.Notify == "" && r.cfg.WXBot == "" && r.cfg.PushPlus == nil {
		oc := r.executeCell(ctx, cell, selfExe)
		if _, err := r.refreshProgress(); err != nil {
			r.notifyFail(cell.ID, "进度配置读取失败："+err.Error())
		}
		return oc
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	reports := *r
	result := make(chan outcome, 1)
	go func() { result <- r.executeCell(ctx, cell, selfExe) }()
	lastError := ""
	for {
		select {
		case oc := <-result:
			r.lastReport = reports.lastReport
			if _, err := r.refreshProgress(); err != nil && err.Error() != lastError {
				r.notifyFail(cell.ID, "进度配置读取失败："+err.Error())
			}
			return oc
		case <-ctx.Done():
			return <-result
		case <-ticker.C:
			changed, err := reports.refreshProgress()
			if err != nil {
				if err.Error() != lastError {
					reports.notifyFail(cell.ID, "进度配置读取失败："+err.Error())
					lastError = err.Error()
				}
				continue
			}
			lastError = ""
			if !changed && !reports.reportDue() {
				continue
			}
			q, err := LoadQueue(queuePath)
			if err != nil {
				reports.notifyFail(cell.ID, "读取进度失败："+err.Error())
				continue
			}
			reports.queue = q
			reports.saveProgress()
			if err := reports.wxSnapshot(); err != nil {
				reports.notifyFail(cell.ID, "微信进度更新失败："+err.Error())
			}
			if reports.reportDue() {
				reports.sendReport()
			}
		}
	}
}
