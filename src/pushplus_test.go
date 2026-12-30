package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type pushRoundTrip func(*http.Request) (*http.Response, error)

func (f pushRoundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestPushPlusFanout(t *testing.T) {
	r := testRunner(t)
	r.cfg.PushPlus = &PushPlusConfig{Instance: "hachat-p0", Targets: []string{"me", "me:team", "backup"}}
	r.runID = "abc123"
	r.cfg.Notify = "cat > " + filepath.Join(r.workdir, "events")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := filepath.Join(home, ".autoloop", "pushplus")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"me", "backup"} {
		if err := os.WriteFile(filepath.Join(dir, name+".token"), []byte("secret-"+name+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var calls []string
	r.pushTransport = pushRoundTrip(func(req *http.Request) (*http.Response, error) {
		if req.Method != "POST" || req.URL.String() != "https://www.pushplus.plus/send" {
			t.Fatal(req.Method, req.URL)
		}
		var body map[string]string
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["channel"] != "wechat" || body["template"] != "txt" || !strings.Contains(body["title"], "hachat-p0") {
			t.Fatal(body)
		}
		for _, s := range []string{"abc123", "待裁决", "重试", "c1", "第 3 次"} {
			if !strings.Contains(body["content"], s) {
				t.Fatal(body)
			}
		}
		if strings.Contains(body["content"], "secret") {
			t.Fatal(body)
		}
		calls = append(calls, body["token"]+":"+body["topic"])
		reply := `{"code":200}`
		if body["topic"] == "team" {
			reply = `{"code":400,"msg":"secret-me"}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})
	ev := NotifyEvent{Event: "stopped", DecisionRequired: true, Reason: "max_retries", Attempt: 3, CellID: "c1", Title: "secret title", Tail: "secret tail", Detail: "secret evidence", LogPath: "secret log"}
	if got := r.sendNotify(ev); got != "partial" {
		t.Fatal(got)
	}
	if strings.Join(calls, ",") != "secret-me:,secret-me:team,secret-backup:" {
		t.Fatal(calls)
	}
	data, err := os.ReadFile(filepath.Join(r.workdir, "journal.jsonl"))
	if err != nil || strings.Contains(string(data), "secret") || !strings.Contains(string(data), "notify-fail") {
		t.Fatal(string(data), err)
	}
	if data, err := os.ReadFile(filepath.Join(r.workdir, "events")); err != nil || !strings.Contains(string(data), "secret evidence") {
		t.Fatal("legacy command lost", err)
	}
	r.cfg.Notify = ""
	r.sendNotify(NotifyEvent{Event: "cell-done"})
	if len(calls) != 3 {
		t.Fatal("unexpected notification")
	}
}

func TestPushPlusConfigPreview(t *testing.T) {
	bin := buildDriver(t)
	path := testConfigPath(t, t.TempDir())
	cli := func(args ...string) (int, string) { return cliRun(t, bin, append([]string{"-c", path}, args...)...) }
	if code, out := cli("init", "--provider", "codex", "--pushplus", "hachat-go"); code != 0 || !strings.Contains(out, "hachat-go") {
		t.Fatal(code, out)
	}
	cfg, err := LoadConfig(path)
	if err != nil || cfg.PushPlus == nil || cfg.ReportMinutes != 60 {
		t.Fatal(err)
	}
	if code, out := cli("notify-test"); code != 0 || !strings.Contains(out, "未发送") {
		t.Fatal(code, out)
	}
	if code, out := cli("status"); code != 0 || !strings.Contains(out, "hachat-go") || strings.Contains(out, "通知：关") {
		t.Fatal(code, out)
	}
	for _, bad := range []string{`{"instance":"abc","targets":["../secret"]}`, `{"instance":"a","targets":["me","me"]}`, `{"instance":"a","targets":["me:"]}`, `{"instance":"a","targets":["me"],"token":"private"}`, `{"targets":["me"]}`} {
		p, _, _ := e2eEnv(t, `,"pushplus":`+bad)
		if _, err := LoadConfig(p); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal(bad, err)
		}
	}
}

func TestPushPlusDelivery(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	r := testRunner(t)
	r.cfg.PushPlus = &PushPlusConfig{Instance: "solo", Targets: []string{"me"}}
	ev := NotifyEvent{Event: "goal-done"}
	if r.sendNotify(ev) != "failed" {
		t.Fatal("missing token")
	}
	dir := filepath.Join(home, ".autoloop", "pushplus")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "me.token"), []byte("fake"), 0600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	code, reply := 200, `{"code":200}`
	r.pushTransport = pushRoundTrip(func(req *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: code, Header: http.Header{"Location": []string{"https://example.com"}}, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})
	if err := r.startMobile(); err != nil || len(r.runID) != 16 || calls != 1 {
		t.Fatal(err, calls)
	}
	for _, kind := range []string{"goal-done", "queue-done", "report", "stopped"} {
		if got := r.sendNotify(NotifyEvent{Event: kind}); got != "accepted" {
			t.Fatal(kind, got)
		}
	}
	code = 307
	if r.sendNotify(ev) != "failed" || calls != 6 {
		t.Fatal("redirect", calls)
	}
	code, reply = 200, "not json"
	if r.sendNotify(ev) != "failed" {
		t.Fatal("bad response")
	}
}

func TestMobileReviewLimit(t *testing.T) {
	r := testRunner(t)
	r.runID = "a74f5837e38b6a1d"
	c := &Cell{ID: "goal-1-1-r3-review", Kind: "agent", Status: "blocked", Title: "审阅 C01 支持显式受影响包检查", ReviewOf: "goal-1-1-r3", Revision: 3, Note: "private log"}
	r.queue = &Queue{Cells: []*Cell{c}, Attempts: 9}
	ev := NotifyEvent{Event: "stopped", DecisionRequired: true, Reason: "review-limit", CellID: c.ID, Attempt: 1, Detail: "private detail", Title: "private title"}
	_, body := r.notificationText(ev, "GoCI")
	t.Log("\n" + body)
	for _, want := range []string{"GoCI · 待裁决\nC01 支持显式受影响包检查\n\n", "已修订 3 次", "主对话", "共尝试 9 次", "运行编号 " + r.runID} {
		if !strings.Contains(body, want) {
			t.Fatalf("want %q in %q", want, body)
		}
	}
	for _, bad := range []string{"private", "最近", "接下来", "第 1 次", "goal-1", "请检查本地运行记录", "已完成"} {
		if strings.Contains(body, bad) {
			t.Fatalf("unexpected %q in %q", bad, body)
		}
	}
	r.cfg.Progress = &ProgressConfig{Current: true}
	_, body = r.notificationText(ev, "GoCI")
	if strings.Contains(body, "C01") || !strings.Contains(body, c.ID) {
		t.Fatal(body)
	}
	c.Title = c.Note
	r.cfg.Progress = nil
	_, body = r.notificationText(ev, "GoCI")
	if strings.Contains(body, "private") {
		t.Fatal(body)
	}
}
