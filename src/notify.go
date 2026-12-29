// 通知与定期报告：结构化事件以一行 JSON 从 stdin 交给配置的
// notify 命令，cwd 在项目根。驱动器不挑渠道（osascript、toast、webhook 都是项目配置）。
// 通知不是闸门：失败或超时不停循环——记 journal（notify-fail）并打一行日志，不静默。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// notifyTimeout 是单次通知命令的硬超时：通知挂死不能拖住循环。
const notifyTimeout = 30 * time.Second

// NotifyEvent 是交给通知命令的结构化事件（一行 JSON，stdin）。
type NotifyEvent struct {
	Event        string `json:"event"` // cell-done / cell-red / stopped / retro / report / binary-swapped
	CellID       string `json:"cell_id,omitempty"`
	Title        string `json:"title,omitempty"`
	Attempt      int    `json:"attempt,omitempty"`
	InputTokens  int64  `json:"input_tokens,omitempty"`
	OutputTokens int64  `json:"output_tokens,omitempty"`
	Tail         string `json:"tail,omitempty"`   // 验证输出尾部 / 复盘改动摘要 / journal 尾部（report）
	Reason       string `json:"reason,omitempty"` // stopped：停机原因
	Detail       string `json:"detail,omitempty"` // stopped：细节
	Panel        string `json:"panel"`            // 当前面板文本
}

// sendNotify 把事件交给通知命令。cfg.Notify 为空=关，直接返回。
func (r *runner) sendNotify(ev NotifyEvent) {
	if r.cfg.Notify == "" {
		return
	}
	ev.Panel = r.renderPanel()
	shell, err := ResolveShell(r.cfg.Shell)
	if err != nil {
		r.notifyFail(ev.CellID, "notify: shell resolve: "+err.Error())
		return
	}
	payload, err := json.Marshal(ev)
	if err != nil {
		r.notifyFail(ev.CellID, "notify: marshal: "+err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), notifyTimeout)
	defer cancel()
	out, code, _, serr := RunViaShellStdinCtx(ctx, shell, r.cfg.Notify, r.cfg.Root, envSlice(r.cfg.Env), payload, notifyTimeout)
	if serr != nil || code != 0 {
		r.notifyFail(ev.CellID, fmt.Sprintf("notify %s failed: exit=%v err=%v out=%s",
			ev.Event, code, serr, lastLines(string(out), 3)))
	}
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

// reportDue 定期报告到点判断：report_minutes=0 关。「定期」以格为界（驱动器单线程，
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
