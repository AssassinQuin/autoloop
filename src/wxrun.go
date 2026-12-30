package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// 注册表只记录运行摘要。停止信号限定在随机编号目录内，禁止根据远程输入读写项目路径。
type wxRun struct {
	PID                   int
	Started               int64
	Instance, ID, Summary string
}

var wxID = regexp.MustCompile(`^[0-9a-f]{16}$`)

func (r *runner) wxSnapshot() error {
	if r.wxRunDir == "" {
		return nil
	}
	ev := NotifyEvent{Event: "report"}
	for _, cell := range r.queue.Cells {
		if cell.Status == "running" {
			ev.CellID = cell.ID
			break
		}
	}
	_, summary := r.notificationText(ev, r.cfg.WXBot)
	data, err := json.Marshal(wxRun{os.Getpid(), r.wxStarted, r.cfg.WXBot, r.runID, summary})
	if err != nil {
		return err
	}
	return wxWrite(r.wxRunDir, "status.json", data)
}

func (r *runner) registerWX() error {
	dir, err := wxDir()
	if err != nil {
		return err
	}
	if _, err = wxLoad(dir); err != nil {
		return err
	}
	runs := filepath.Join(dir, "runs")
	if err = os.MkdirAll(runs, 0700); err != nil {
		return err
	}
	run := filepath.Join(runs, r.runID)
	if err = os.Mkdir(run, 0700); err != nil {
		return err
	}
	r.wxRunDir = run
	r.wxStarted = time.Now().UnixMilli()
	return r.wxSnapshot()
}

func (r *runner) unregisterWX() {
	if r.wxRunDir == "" {
		return
	}
	for _, name := range []string{"status.json", "STOP", ""} {
		if err := os.Remove(filepath.Join(r.wxRunDir, name)); err != nil && !os.IsNotExist(err) {
			r.logf("微信运行记录清理失败：%v", err)
		}
	}
}

func wxActive(dir, id string) (wxRun, bool) {
	var a wxRun
	if !wxID.MatchString(id) {
		return a, false
	}
	b, err := os.ReadFile(filepath.Join(dir, "runs", id, "status.json"))
	if err != nil || json.Unmarshal(b, &a) != nil || a.ID != id || a.PID <= 0 || !pushName.MatchString(a.Instance) || !pidAlive(a.PID) {
		return wxRun{}, false
	}
	return a, true
}

func wxCommand(dir, text string, issued int64) (string, error) {
	const help = "可用指令：列表、状态 <运行编号>、停止 <运行编号>。续跑请联系主对话。"
	if text == "列表" || text == "状态" {
		items, err := os.ReadDir(filepath.Join(dir, "runs"))
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		var out []string
		for _, entry := range items {
			if !entry.IsDir() {
				continue
			}
			if a, ok := wxActive(dir, entry.Name()); ok {
				out = append(out, a.Instance+" · "+a.ID)
			}
		}
		if len(out) == 0 {
			return "本机没有正在运行的微信通知任务。", nil
		}
		return strings.Join(out, "\n") + "\n" + help, nil
	}
	args := strings.Fields(text)
	if len(args) != 2 || (args[0] != "状态" && args[0] != "停止") || !wxID.MatchString(args[1]) {
		return help, nil
	}
	a, ok := wxActive(dir, args[1])
	if !ok || issued < a.Started {
		return "编号无效或本轮运行已结束，未执行操作。请发送「列表」。", nil
	}
	stop := filepath.Join(dir, "runs", a.ID, "STOP")
	if args[0] == "状态" {
		if _, err := os.Stat(stop); err == nil {
			return a.Summary + "\n已请求停止。", nil
		}
		return a.Summary, nil
	}
	f, err := os.OpenFile(stop, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if os.IsExist(err) {
		return "本轮已经请求停止。", nil
	}
	if err != nil {
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s · %s 已请求停止，将在任务边界处理。请等待停机通知。", a.Instance, a.ID), nil
}

func (r *runner) sendWX(ev NotifyEvent) string {
	if r.cfg.WXBot == "" {
		return "unconfigured"
	}
	_, content := r.notificationText(ev, r.cfg.WXBot)
	if content == "" {
		return "filtered"
	}
	dir, err := wxDir()
	if err == nil {
		var session wxSession
		session, err = wxLoad(dir)
		if err == nil {
			err = session.send(context.Background(), r.pushTransport, content)
		}
	}
	if err != nil {
		r.notifyFail(ev.CellID, "微信 Bot "+ev.Event+"："+err.Error())
		return "failed"
	}
	return "accepted"
}

func combineNotify(first, second string) string {
	if first == "unconfigured" || first == "filtered" {
		return second
	}
	if second == "unconfigured" || second == "filtered" {
		return first
	}
	if first == second {
		return first
	}
	return "partial"
}
func (r *runner) mobileNotify(ev NotifyEvent) string {
	return combineNotify(r.sendWX(ev), r.sendPushPlus(ev))
}
