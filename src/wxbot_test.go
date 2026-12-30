package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func wxFixture(t *testing.T) (string, wxSession) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir, err := wxDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s := wxSession{Base: wxBase, Token: "private", Owner: "user", Bot: "bot", Context: "ctx"}
	if err := s.save(dir); err != nil {
		t.Fatal(err)
	}
	return dir, s
}

func TestWXStopIsolation(t *testing.T) {
	dir, _ := wxFixture(t)
	start := func(name, id string) *runner {
		r := testRunner(t)
		r.cfg.WXBot = name
		r.runID = id
		if err := r.registerWX(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(r.unregisterWX)
		return r
	}
	a := start("one", "0123456789abcdef")
	b := start("two", "fedcba9876543210")
	command := func(text string) string {
		value, err := wxCommand(dir, text, time.Now().UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	if list := command("列表"); !strings.Contains(list, a.runID) || !strings.Contains(list, b.runID) {
		t.Fatal(list)
	}
	if state := command("状态 " + b.runID); !strings.Contains(state, "two") || strings.Contains(state, "one") {
		t.Fatal(state)
	}
	for _, bad := range []string{"继续 " + a.runID, "停止 one", "停止 ../", "停止 " + a.runID + " && sleep 10", "停止 0000000000000000"} {
		command(bad)
	}
	wxCommand(dir, "停止 "+a.runID, a.wxStarted-1)
	if a.stopFilePresent() != "" || b.stopFilePresent() != "" {
		t.Fatal("invalid stop accepted")
	}
	if !strings.Contains(command("停止 "+a.runID), "已请求停止") || a.stopFilePresent() != "stop-file" || b.stopFilePresent() != "" {
		t.Fatal("wrong instance")
	}
	if _, err := os.Stat(filepath.Join(a.workdir, "STOP")); !os.IsNotExist(err) {
		t.Fatal("left stop outside run")
	}
}

func TestWXMessageIdentity(t *testing.T) {
	_, s := wxFixture(t)
	now := time.Now()
	body := fmt.Sprintf(`{"from_user_id":"user","to_user_id":"bot","message_id":12345678901234567890,"message_type":1,"create_time_ms":%d,"context_token":"new","item_list":[{"type":1,"text_item":{"text":"列表"}}]}`, now.UnixMilli())
	var good wxMessage
	if err := json.Unmarshal([]byte(body), &good); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*wxMessage){
		func(m *wxMessage) { m.From = "someone" },
		func(m *wxMessage) { m.To = "other" },
		func(m *wxMessage) { m.Group = "public" },
		func(m *wxMessage) { m.Time -= 121000 },
		func(m *wxMessage) { m.Time += 60000 },
		func(m *wxMessage) { m.ID = nil },
		func(m *wxMessage) { m.Kind = 2 },
	} {
		m := good
		change(&m)
		if _, ok := s.receive(m, now); ok {
			t.Fatal("unauthorized message accepted")
		}
	}
	if s.Context != "ctx" {
		t.Fatal("context overwritten")
	}
	if text, ok := s.receive(good, now); !ok || text != "列表" {
		t.Fatal(text, ok)
	}
	if _, ok := s.receive(good, now); ok {
		t.Fatal("replay")
	}
}

func TestWXDelivery(t *testing.T) {
	_, s := wxFixture(t)
	r := testRunner(t)
	r.cfg.WXBot = "sample"
	r.runID = "0123456789abcdef"
	reply := `{"ret":0}`
	r.pushTransport = pushRoundTrip(func(req *http.Request) (*http.Response, error) {
		if req.Method != "POST" || req.URL.String() != wxBase+"/ilink/bot/sendmessage" || req.Header.Get("Authorization") != "Bearer private" {
			t.Fatal("unexpected request")
		}
		payload, err := io.ReadAll(req.Body)
		if err != nil || !strings.Contains(string(payload), "待裁决") || !strings.Contains(string(payload), s.Context) || strings.Contains(string(payload), "private") {
			t.Fatal("invalid summary")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})
	ev := NotifyEvent{Event: "stopped", Detail: "private", Tail: "private", Reason: "max_retries", DecisionRequired: true}
	if got := r.sendNotify(ev); got != "accepted" {
		t.Fatal(got)
	}
	for _, invalid := range []string{`{"ret":-14}`, `{"errcode":12,"errmsg":"private"}`, `{}`, ""} {
		reply = invalid
		if got := r.sendNotify(ev); got != "failed" {
			t.Fatal(got)
		}
	}
	s.Base = "https://evil.invalid"
	if err := s.send(context.Background(), r.pushTransport, "test"); err == nil {
		t.Fatal("untrusted host")
	}
}

func TestWXListen(t *testing.T) {
	dir, s := wxFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sent := 0
	r := testRunner(t)
	r.cfg.WXBot = "test"
	r.runID = "1122334455667788"
	if err := r.registerWX(); err != nil {
		t.Fatal(err)
	}
	defer r.unregisterWX()
	tr := pushRoundTrip(func(req *http.Request) (*http.Response, error) {
		body := `{"ret":0}`
		switch req.URL.Path {
		case "/ilink/bot/getupdates":
			m := fmt.Sprintf(`{"from_user_id":"user","to_user_id":"bot","message_id":122,"message_type":1,"create_time_ms":%d,"context_token":"new","item_list":[{"type":1,"text_item":{"text":"停止 %s"}}]}`, time.Now().UnixMilli(), r.runID)
			body = fmt.Sprintf(`{"ret":0,"get_updates_buf":"last","msgs":[%s,%s]}`, m, m)
		case "/ilink/bot/sendmessage":
			sent++
			cancel()
		default:
			t.Fatal(req.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	if err := s.listen(ctx, dir, tr, ""); err != nil {
		t.Fatal(err)
	}
	stored, err := wxLoad(dir)
	if err != nil || stored.Cursor != "last" || stored.Context != "new" || len(stored.Seen) != 1 || sent != 1 || r.stopFilePresent() != "stop-file" {
		t.Fatal("state mismatch", err, sent)
	}
}

func TestWXConfig(t *testing.T) {
	bin := buildDriver(t)
	path := testConfigPath(t, t.TempDir())
	if code, out := cliRun(t, bin, "-c", path, "init", "--wxbot", "sample"); code != 0 || !strings.Contains(out, "按运行编号请求停止") {
		t.Fatal(code, out)
	}
	if code, out := cliRun(t, bin, "-c", path, "notify-test"); code != 0 || !strings.Contains(out, "未发送") {
		t.Fatal(code, out)
	}
	if code, out := cliRun(t, bin, "-c", path, "status"); code != 0 || !strings.Contains(out, "ClawBot") {
		t.Fatal(code, out)
	}
}

func TestWXListenerHealth(t *testing.T) {
	dir, _ := wxFixture(t)
	check := func(want string, ok bool) {
		t.Helper()
		got, up := wxListenerStatus(dir)
		if up != ok || !strings.Contains(got, want) {
			t.Fatalf("%s %v", got, up)
		}
	}
	check("未运行", false)
	guard, err := lockGuard(filepath.Join(dir, "listen.guard"))
	if err != nil {
		t.Fatal(err)
	}
	defer guard.Close()
	check("无法确认", false)
	wxMark(dir, "starting")
	check("等待首次", true)
	wxMark(dir, "ready")
	check("轮询成功", true)
	wxMark(dir, "retrying")
	check("重试", false)
	b, err := json.Marshal(wxHeartbeat{os.Getpid(), "ready", time.Now().Add(-2 * time.Minute)})
	if err != nil || writePrivateFile(dir, "listener.json", b) != nil {
		t.Fatal("write heartbeat")
	}
	check("心跳超时", false)
	wxMark(dir, "stopped")
	check("未运行", false)
}

func TestWXListenerWarning(t *testing.T) {
	dir, _ := wxFixture(t)
	r := testRunner(t)
	r.cfg.WXBot = "test"
	r.runID = "0123456789abcdef"
	if err := r.registerWX(); err != nil {
		t.Fatal(err)
	}
	defer r.unregisterWX()
	r.checkWXListener()
	r.checkWXListener()
	wxMark(dir, "ready")
	r.checkWXListener()
	wxMark(dir, "stopped")
	r.checkWXListener()
	data, err := os.ReadFile(filepath.Join(r.workdir, "journal.jsonl"))
	if err != nil || strings.Count(string(data), "共享监听未运行") != 2 || r.decisionRequired || r.stopFilePresent() != "" {
		t.Fatal(string(data), err)
	}
	if _, err := os.Stat(filepath.Join(dir, "listen.guard")); err != nil {
		t.Fatal(err)
	}
	guard, err := lockGuard(filepath.Join(dir, "listen.guard"))
	if err != nil {
		t.Fatal("unexpected listener", err)
	}
	guard.Close()
}
