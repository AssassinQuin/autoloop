package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// 收件锁也用于扫码，不能仅凭锁文件判定私聊可用。只有 wx listen 写入心跳。
type wxHeartbeat struct {
	PID     int
	State   string
	Updated time.Time
}

func wxMark(dir, state string) {
	data, err := json.Marshal(wxHeartbeat{os.Getpid(), state, time.Now()})
	if err == nil {
		err = writePrivateFile(dir, "listener.json", data)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "微信监听状态写入失败：", err)
	}
}

func wxListenerStatus(dir string) (string, bool) {
	const off = "共享监听未运行，微信私聊查询和停止不可用。请主对话决定是否在独立终端运行 autoloop wx listen。"
	data, err := os.ReadFile(filepath.Join(dir, "listener.json"))
	if os.IsNotExist(err) {
		// 兼容未写心跳的老版本。收件锁也可能由登录流程持有。
		guard, e := lockGuard(filepath.Join(dir, "listen.guard"))
		if e != nil {
			return "无法确认共享监听状态，请主对话检查旧版监听、扫码进程或收件锁权限。", false
		}
		guard.Close()
		return off, false
	}
	var h wxHeartbeat
	if err != nil || json.Unmarshal(data, &h) != nil || h.PID <= 0 {
		return "无法读取共享监听状态，请主对话检查本机微信监听窗口。", false
	}
	if h.State == "stopped" || !pidAlive(h.PID) {
		return off, false
	}
	// 单次长轮询上限 40 秒，给处理消息和调度留出余量。
	if age := time.Since(h.Updated); age > 90*time.Second || age < -time.Second {
		return "共享监听心跳超时或时钟异常，请主对话检查监听窗口并私聊「列表」核验。", false
	}
	switch h.State {
	case "ready":
		return "共享监听正在运行，最近收件轮询成功。可私聊「列表」核验。", true
	case "starting":
		return "共享监听已启动，等待首次收件轮询，请私聊「列表」核验。", true
	default:
		return "共享监听连接异常，正在重试，请主对话检查监听窗口。", false
	}
}

func (r *runner) checkWXListener() {
	if r.wxRunDir == "" {
		return
	}
	msg, ok := wxListenerStatus(filepath.Dir(filepath.Dir(r.wxRunDir)))
	if msg == r.wxListenerLast {
		return
	}
	r.wxListenerLast = msg
	if ok {
		r.logf("%s", msg)
		return
	}
	ev := NotifyEvent{Event: "wx-listener-warning", Instance: r.cfg.WXBot, RunID: r.runID, Question: msg}
	payload, _ := json.Marshal(ev)
	fmt.Fprintf(os.Stderr, "AUTOLOOP_WX_LISTENER_WARNING %s\n", payload)
	r.notifyFail("", msg)
}
