package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProgressWindows(t *testing.T) {
	r := testRunner(t)
	r.queue.Cells = nil
	for i := 1; i <= 7; i++ {
		r.queue.Cells = append(r.queue.Cells, &Cell{ID: fmt.Sprintf("d%d", i), Kind: "run", Status: "done", Verify: "private verify", ResultSeq: i, Note: "private log", Summary: "private summary"})
	}
	r.queue.Cells[0].ResultSeq = 8
	r.queue.Cells = append(r.queue.Cells, &Cell{ID: "now", Title: "更新\n索引", Brief: "private prompt", Verify: "private verify", Cmd: "private cmd", Status: "running", Kind: "agent", Attempts: 2})
	for i := 1; i <= 7; i++ {
		r.queue.Cells = append(r.queue.Cells, &Cell{ID: fmt.Sprintf("n%d", i), Title: "待办", Kind: "run", Status: "pending"})
	}
	_, text := r.notificationText(NotifyEvent{Event: "report"}, "demo")
	for _, want := range []string{"当前任务：now 更新 索引", "执行概述", "第 3 次", "最近 5 条任务\n1. d1", "5. d4", "执行和验收均通过", "接下来 5 条任务\n1. n1", "5. n5"} {
		if !strings.Contains(text, want) {
			t.Fatal(want, text)
		}
	}
	for _, bad := range []string{"private", "d2", "d3", "n6", "n7"} {
		if strings.Contains(text, bad) {
			t.Fatal(bad, text)
		}
	}
	r.queue.Cells[8].Status = "blocked"
	r.queue.Cells[8].LastResult = "giveup"
	text = r.progressPanel(true)
	if !strings.Contains(text, "待解除阻塞") || strings.Contains(text, "接下来 5") || strings.Contains(text, "n2") {
		t.Fatal(text)
	}
	r.cfg.Progress = &ProgressConfig{Recent: 1, Upcoming: 0}
	if got := r.progressPanel(true); got != "最近 1 条任务\n1. d1 · done" {
		t.Fatal(got)
	}
}

func TestProgressHot(t *testing.T) {
	path, _, _ := e2eEnv(t, "")
	original, _ := os.ReadFile(path)
	write := func(part string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(strings.TrimSuffix(string(original), "}")+","+part+"}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	id, err := planID(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	write(`"progress":{"titles":false,"upcoming":2,"recent":0},"report_minutes":1`)
	if err = reloadHot(&cfg, path); err != nil {
		t.Fatal(err)
	}
	p := cfg.progressOptions()
	if p.Titles || p.Upcoming != 2 || p.Recent != 0 || !p.Summary || !p.Current || !p.Reasons {
		t.Fatal(p)
	}
	if fresh, e := planID(cfg, nil); e != nil || fresh != id {
		t.Fatal("display changed approval", e)
	}
	for _, bad := range []string{`null`, `{"recent":null}`, `{"recent":-1}`, `{"upcoming":21}`, `{"summary":"yes"}`, `{"resons":true}`} {
		write(`"progress":` + bad)
		if err = reloadHot(&cfg, path); err == nil || p != cfg.progressOptions() {
			t.Fatal(bad, err)
		}
	}
}

func TestProgressDuringTask(t *testing.T) {
	path, wd, root := e2eEnv(t, `, "notify":"cat > report.json"`)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	r := testRunner(t)
	r.cfg, r.cfgAbsPath, r.workdir = cfg, path, wd
	r.lastReport = time.Now().Add(-2 * time.Minute)
	c := &Cell{Kind: "run", ID: "demo", Title: "隐藏标题", Cmd: "for i in $(seq 1 100); do test -s report.json && exit 0; sleep 0.1; done; exit 1", Verify: "true", Status: "running"}
	r.queue.Cells = []*Cell{c}
	queuePath := filepath.Join(wd, "queue.json")
	if err = r.queue.Save(queuePath); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	changed := strings.Replace(string(raw), `"notify":"cat > report.json"`, `"notify":"touch forbidden","report_minutes":1,"progress":{"titles":false,"recent":2}`, 1)
	if err = os.WriteFile(path, []byte(changed), 0600); err != nil {
		t.Fatal(err)
	}
	oc := r.executeWithReports(context.Background(), c, "", queuePath)
	data, e := os.ReadFile(filepath.Join(root, "report.json"))
	if e != nil || oc.kind != "pass" || !strings.Contains(string(data), "最近 2 条任务") || !strings.Contains(string(data), "当前任务：demo") || strings.Contains(string(data), "隐藏标题") {
		t.Fatal(e, oc.kind, string(data))
	}
	if _, err = os.Stat(filepath.Join(root, "forbidden")); !os.IsNotExist(err) {
		t.Fatal("changed notify command was executed")
	}
}
