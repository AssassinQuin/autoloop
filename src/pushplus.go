// 个人微信只发结构化进度摘要。原始日志、路径和模型输出留在本机。
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type PushPlusConfig struct {
	Instance string   `json:"instance"`
	Targets  []string `json:"targets"`
}

var pushName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,48}$`)

func (p PushPlusConfig) validate() error {
	if !pushName.MatchString(p.Instance) {
		return fmt.Errorf("pushplus.instance 须为 1 至 48 位字母、数字、下划线或短横线")
	}
	if len(p.Targets) == 0 {
		return fmt.Errorf("pushplus.targets 不能为空")
	}
	seen := map[string]bool{}
	for _, target := range p.Targets {
		alias, topic, group := strings.Cut(target, ":")
		if !pushName.MatchString(alias) || !filepath.IsLocal(alias+".token") || group && !pushName.MatchString(topic) || seen[target] {
			return fmt.Errorf("pushplus.targets 必须是唯一的账号别名或 别名:群组编码")
		}
		seen[target] = true
	}
	return nil
}

func (p PushPlusConfig) summary() string {
	return fmt.Sprintf("个人微信 PushPlus · 实例 %s · 接收目标 %s", p.Instance, strings.Join(p.Targets, ", "))
}

// 密钥按别名读取，避免出现在命令行、项目配置和子进程环境中。
func pushToken(alias string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("无法定位用户主目录")
	}
	path := filepath.Join(home, ".autoloop", "pushplus", alias+".token")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1024 {
		return "", fmt.Errorf("请检查 ~/.autoloop/pushplus/%s.token", alias)
	}
	data, err := os.ReadFile(path)
	token := strings.TrimSpace(string(data))
	if err != nil || token == "" || strings.ContainsAny(token, " \t\n\r") {
		return "", fmt.Errorf("无法读取有效的 PushPlus token")
	}
	return token, nil
}

func (r *runner) notificationText(ev NotifyEvent, instance string) (string, string) {
	label := map[string]string{"test": "通知测试", "started": "已启动", "report": "进度报告", "queue-done": "队列已完成", "goal-done": "目标已达标", "stopped": "已停止"}[ev.Event]
	if label == "" {
		return "", ""
	}
	if ev.DecisionRequired {
		label = "待裁决"
	}
	title := "AutoLoop · " + instance + " · " + label
	icon := map[string]string{"started": "▶️", "report": "📊", "queue-done": "✅", "goal-done": "✅", "stopped": "⏸️", "test": "🔔"}[ev.Event]
	if ev.DecisionRequired {
		icon = "🟠"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s · %s", icon, instance, label)
	switch ev.Event {
	case "test":
		b.WriteString("\n\n测试消息，无任务执行。")
	case "stopped":
		b.WriteString(r.mobileStop(ev))
	default:
		if panel := r.progressPanel(true); panel != "" {
			fmt.Fprintf(&b, "\n\n%s", panel)
		}
		if r.cfg.progressOptions().Reasons {
			switch ev.Event {
			case "queue-done":
				b.WriteString("\n\n队列已排空，无待执行或阻塞任务。")
			case "goal-done":
				b.WriteString("\n\n最终验收已通过。")
			}
		}
	}
	b.WriteString("\n\nAutoLoop")
	if ev.Event != "test" {
		if ev.Event != "stopped" {
			done, total := 0, 0
			for _, c := range r.queue.Cells {
				if c.Kind == "run" || c.Kind == "agent" {
					total++
					if c.Status == "done" {
						done++
					}
				}
			}
			if total > 0 {
				fmt.Fprintf(&b, " · 已完成 %d/%d 步", done, total)
			}
		}
		fmt.Fprintf(&b, " · 共尝试 %d 次", r.queue.Attempts)
		if g := r.queue.Goal; g != nil && ev.Event != "stopped" {
			fmt.Fprintf(&b, "\n规划 %d 轮", g.Rounds)
			if g.Stalled > 0 {
				fmt.Fprintf(&b, " · 连续无进展 %d 轮", g.Stalled)
			}
		}
	}
	fmt.Fprintf(&b, "\n运行编号 %s", r.runID)
	return title, b.String()
}

// 停机提醒只展示本次阻塞。证据与路径留在本机，外发标题仍走进度面板的过滤规则。
func (r *runner) mobileStop(ev NotifyEvent) string {
	var b strings.Builder
	opts := r.cfg.progressOptions()
	var task *Cell
	for _, c := range r.queue.Cells {
		if c.ID == ev.CellID && ev.CellID != "" {
			task = c
			break
		}
	}
	if opts.Current {
		if task != nil {
			name := progressName(task, opts.Titles, true)
			if task.ReviewOf != "" && ev.Reason == "review-limit" {
				name = strings.TrimPrefix(name, "审阅 ")
			}
			fmt.Fprintf(&b, "\n%s", name)
		} else if pushName.MatchString(ev.CellID) {
			fmt.Fprintf(&b, "\n%s", ev.CellID)
		}
	}
	reason := map[string]string{
		"review-preflight":      "快照或审阅证据不可用，尚未启动审阅",
		"review-limit":          "审阅未通过，已达到修订上限",
		"repeat-failure":        "连续 3 次出现相同问题，已暂停重试",
		"host-blocked":          "宿主检查受阻，已暂停执行",
		"evidence-missing":      "补查后仍缺少审阅证据，未退回开发",
		"review-source-missing": "找不到对应的开发任务，无法安排修订",
		"startup":               "启动检查未通过",
		"config-reload":         "配置重载失败",
		"max_retries":           "验收失败，重试次数已用完",
		"max_attempts":          "任务尝试次数已达上限",
		"infra-2":               "连续两次执行环境异常",
		"blocked-head":          "队首任务仍被阻塞",
		"giveup":                "执行角色报告无法继续",
		"stop-file":             "收到停止请求",
		"stop_if":               "命中停止条件",
		"queue-empty":           "队列已排空",
		"goal-stalled":          "目标连续无进展",
		"goal-round-limit":      "规划轮次已达上限",
		"goal-error":            "目标验收或规划异常",
		"standards":             "执行约定或任务发生变化，需复核",
		"preflight":             "项目预检失败",
		"machine-guard":         "机器准入检查失败",
		"queue-save":            "队列保存失败",
		"queue-reload":          "重新读取队列失败",
		"stop-check-error":      "停止条件检查异常",
	}[ev.Reason]
	if reason == "" {
		reason = "请在主对话查看停机记录"
	}
	if ev.Reason == "host-blocked" && task != nil {
		if detail := map[string]string{"permission": "当前任务缺少必要权限", "infra": "验收环境异常", "protocol": "验收结果格式不符合约定", "artifact": "交付物未准备好", "snapshot": "验收快照异常", "evidence": "审阅证据获取失败"}[task.Category]; detail != "" {
			reason = detail
		}
	}
	if ev.Reason == "review-limit" && task != nil && task.Revision > 0 {
		reason = fmt.Sprintf("已修订 %d 次，仍未通过审阅，已达上限", task.Revision)
	} else if ev.Reason == "max_retries" && ev.Attempt > 0 {
		reason = fmt.Sprintf("第 %d 次尝试未通过验收，重试次数已用完", ev.Attempt)
	}
	fmt.Fprintf(&b, "\n\n%s。", reason)
	if ev.DecisionRequired {
		next := "请在主对话核对原因，决定如何恢复。"
		switch ev.Reason {
		case "evidence-missing":
			next = "请在主对话补齐快照证据，再安排复审。"
		case "repeat-failure":
			next = "请在主对话核对根因，调整修复方式。"
		case "review-limit":
			next = "请在主对话选择下一步\n追加修订、调整范围或终止任务。"
		case "max_attempts", "goal-round-limit", "goal-stalled":
			next = "请在主对话决定是否追加预算、调整计划或终止。"
		case "preflight", "infra-2", "machine-guard":
			next = "请在主对话检查运行环境，再决定是否续跑。"
		}
		b.WriteString("\n\n" + next)
	}
	return b.String()
}

// 不跟随重定向，不回显响应内容。code 200 只代表平台受理。
func sendPush(ctx context.Context, client *http.Client, target, title, content string) error {
	alias, topic, _ := strings.Cut(target, ":")
	token, err := pushToken(alias)
	if err != nil {
		return err
	}
	payload := map[string]string{"token": token, "title": title, "content": content, "template": "txt", "channel": "wechat"}
	if topic != "" {
		payload["topic"] = topic
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("请求编码失败")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://www.pushplus.plus/send", bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("请求创建失败")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("PushPlus 请求失败或超时")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var result struct {
		Code int `json:"code"`
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if err != nil || len(body) > 65536 || json.Unmarshal(body, &result) != nil {
		return fmt.Errorf("PushPlus 响应格式异常")
	}
	if result.Code != 200 {
		return fmt.Errorf("PushPlus 拒绝请求，code=%d", result.Code)
	}
	return nil
}

func (r *runner) sendPushPlus(ev NotifyEvent) string {
	p := r.cfg.PushPlus
	if p == nil {
		return "unconfigured"
	}
	title, content := r.notificationText(ev, p.Instance)
	if title == "" {
		return "filtered"
	}
	ctx, cancel := context.WithTimeout(context.Background(), notifyTimeout)
	defer cancel()
	client := &http.Client{Transport: r.pushTransport, Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	accepted := 0
	for _, target := range p.Targets {
		if err := sendPush(ctx, client, target, title, content); err != nil {
			r.notifyFail(ev.CellID, fmt.Sprintf("PushPlus %s %s: %v", target, ev.Event, err))
			continue
		}
		accepted++
		if r.logf != nil {
			r.logf("PushPlus %s %s 已受理", target, ev.Event)
		}
	}
	if accepted == 0 {
		return "failed"
	}
	if accepted != len(p.Targets) {
		return "partial"
	}
	return "accepted"
}

func (r *runner) startMobile() error {
	if r.cfg.PushPlus == nil && r.cfg.WXBot == "" {
		return nil
	}
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	r.runID = fmt.Sprintf("%x", id)
	if r.cfg.WXBot != "" {
		if err := r.registerWX(); err != nil {
			return err
		}
		r.logf("微信 ClawBot %s · 运行编号 %s", r.cfg.WXBot, r.runID)
		r.checkWXListener()
	}
	if r.cfg.PushPlus != nil {
		r.logf("%s · 运行编号 %s", r.cfg.PushPlus.summary(), r.runID)
	}
	if r.queue.Goal == nil || !r.queue.Goal.Achieved {
		r.mobileNotify(NotifyEvent{Event: "started"})
	}
	return nil
}

func cmdNotifyTest(args []string) error {
	fs := newFlagSet("notify-test")
	send := fs.Bool("send", false, "向所有已配置的微信目标发送测试消息")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("usage: notify-test [--send]")
	}
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		return err
	}
	if cfg.PushPlus == nil && cfg.WXBot == "" {
		return fmt.Errorf("未配置 wxbot 或 pushplus")
	}
	if cfg.WXBot != "" {
		fmt.Println("微信 ClawBot", cfg.WXBot)
	}
	if cfg.PushPlus != nil {
		fmt.Println(cfg.PushPlus.summary())
	}
	r := runner{cfg: cfg, workdir: cfg.Workdir, runID: "preview", queue: &Queue{}, logf: func(f string, args ...any) { fmt.Printf(f+"\n", args...) }}
	ev := NotifyEvent{Event: "test"}
	if !*send {
		names := []string{cfg.WXBot}
		if cfg.PushPlus != nil {
			names = append(names, cfg.PushPlus.Instance)
		}
		for _, name := range names {
			if name != "" {
				_, content := r.notificationText(ev, name)
				fmt.Println(content, "仅本地预览，未发送。")
			}
		}
		return nil
	}
	r.runID = "test"
	if status := r.mobileNotify(ev); status != "accepted" {
		return fmt.Errorf("测试通知未全部受理：%s", status)
	}
	fmt.Println("测试消息已受理，请在微信核对实际送达。")
	return nil
}
