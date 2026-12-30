// 复盘格与通知/定期报告的测试。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// —— 配置键 ——

func TestConfigRetroNotifyKeys(t *testing.T) {
	dir := t.TempDir()
	cfgPath := testConfigPath(t, dir)
	body := fmt.Sprintf(`{"workdir":%q,"binding":"b.md","shell":"/bin/sh","agent":{"cmd":"x","permission_mode":"auto"},
		"retro_every":10,"max_retros":4,"notify":"osascript -e 'ok'","report_minutes":30}`, filepath.Join(dir, ".autoloop", "state"))
	if err := os.WriteFile(cfgPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RetroEvery != 10 || cfg.MaxRetros != 4 || cfg.Notify == "" || cfg.ReportMinutes != 30 {
		t.Fatalf("retro/notify keys not parsed: %+v", cfg)
	}
	// 负数逐条拒
	body = fmt.Sprintf(`{"workdir":%q,"binding":"b.md","shell":"/bin/sh","agent":{"cmd":"x","permission_mode":"auto"},
		"retro_every":-1,"max_retros":-2,"report_minutes":-3}`, dir)
	if err := os.WriteFile(cfgPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = LoadConfig(cfgPath)
	if err == nil || !strings.Contains(err.Error(), "retro_every") || !strings.Contains(err.Error(), "max_retros") || !strings.Contains(err.Error(), "report_minutes") {
		t.Fatalf("negative values must be rejected: %v", err)
	}
	// 拼错的键仍然逐条报
	body = fmt.Sprintf(`{"workdir":%q,"binding":"b.md","shell":"/bin/sh","agent":{"cmd":"x","permission_mode":"auto"},"retro_evry":5}`, dir)
	if err := os.WriteFile(cfgPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err = LoadConfig(cfgPath); err == nil || !strings.Contains(err.Error(), "retro_evry") {
		t.Fatalf("typo'd key must be reported: %v", err)
	}
}

// —— 复盘触发与闸 ——

func TestLiveCountExcludesRetro(t *testing.T) {
	r := testRunner(t)
	r.queue.Cells = []*Cell{
		{ID: "a", Status: "pending"},
		{ID: "retro-1", Kind: "retro", Status: "pending"},
		{ID: "b", Status: "done"},
	}
	if got := r.queue.LiveCount(); got != 1 {
		t.Fatalf("LiveCount must exclude retro cells: %d", got)
	}
}

func TestRetroTriggerAndGates(t *testing.T) {
	r := testRunner(t) // MinWindow=5, 活格 c1/c2
	// 正格 pass 才上膛；refill/retro 不数
	r.queue.Cells[0].Status = "running"
	r.applyOutcome(r.queue.Cells[0], outcome{kind: "pass"})
	if !r.retroArmed || r.completions != 1 {
		t.Fatalf("pass should arm retro: armed=%v completions=%d", r.retroArmed, r.completions)
	}
	// 未配 retro_every=0：永不插
	if r.insertRetro("/abs/autoloop") {
		t.Fatal("retro_every=0 must never insert")
	}
	r.cfg.RetroEvery = 1
	r.cfg.MaxRetros = 0
	// 补格优先：活格不足（1 < 5）时复盘让路
	if r.insertRetro("/abs/autoloop") {
		t.Fatal("refill priority: live<MinWindow must block retro insertion")
	}
	r.cfg.MinWindow = 1
	if !r.insertRetro("/abs/autoloop") {
		t.Fatal("retro should insert when armed and window met")
	}
	cell := r.queue.Cells[len(r.queue.Cells)-1]
	if cell.Kind != "retro" || cell.Status != "pending" || cell.ID != "retro-1" {
		t.Fatalf("retro cell shape wrong: %+v", cell)
	}
	if r.queue.Retros != 1 || r.retroArmed {
		t.Fatalf("insert must count and disarm: retros=%d armed=%v", r.queue.Retros, r.retroArmed)
	}
	if !strings.Contains(cell.Brief, "/abs/autoloop") || !strings.Contains(cell.Brief, "queue add") || !strings.Contains(cell.Brief, "queue rm") {
		t.Fatalf("retro brief should carry selfExe and the two queue subcommands: %s", cell.Brief)
	}
	// 插过一次后未再上膛，不得连插（同时最多一格）
	if r.insertRetro("/abs/autoloop") {
		t.Fatal("must not insert twice on one trigger")
	}
	// max_retros 闸
	r.completions++
	r.retroArmed = true
	r.cfg.MaxRetros = 1
	if r.insertRetro("/abs/autoloop") {
		t.Fatal("max_retros cap must block insertion")
	}
	if r.retroArmed {
		t.Fatal("cap reached should disarm, not retry forever")
	}
}

func TestRetroJournalKindAndTokens(t *testing.T) {
	r := testRunner(t)
	cell := &Cell{ID: "retro-1", Kind: "retro", Status: "running"}
	stop := r.applyOutcome(cell, outcome{kind: "pass", tail: "改动摘要", usage: SessionUsage{InputTokens: 5, OutputTokens: 6}})
	if stop != "" || cell.Status != "done" {
		t.Fatalf("retro normal end should pass: stop=%q status=%s", stop, cell.Status)
	}
	if r.completions != 0 || r.retroArmed {
		t.Fatalf("retro must not feed its own trigger: completions=%d armed=%v", r.completions, r.retroArmed)
	}
	if r.queue.InputTokens != 5 {
		t.Fatalf("retro usage must enter the ledger: %v", r.queue.InputTokens)
	}
	kinds := readJournalKinds(t, r)
	if len(kinds) != 1 || kinds[0] != "retro" {
		t.Fatalf("retro pass journals as retro kind: %v", kinds)
	}
}

func TestRetroInfraNotRed(t *testing.T) {
	// 复盘启动失败/无结果 JSON/超时按基础设施故障——不烧重试数，不红
	r := testRunner(t)
	cell := &Cell{ID: "retro-1", Kind: "retro", Status: "running"}
	stop := r.applyOutcome(cell, outcome{kind: "infra"})
	if stop != "" || cell.Status != "pending" || cell.Retries != 0 {
		t.Fatalf("retro failure is infra: stop=%q status=%s retries=%d", stop, cell.Status, cell.Retries)
	}
}

func TestRetroPromptHasNoGiveupNoVerify(t *testing.T) {
	retro := &Cell{ID: "retro-1", Kind: "retro", Title: "复盘", Brief: "复盘说明"}
	p := BuildPrompt("规则", "绑定", "", retro, 1, "", "/abs/autoloop", "/wd/GIVEUP-retro-1.md", "")
	if strings.Contains(p, "放弃通道") {
		t.Fatalf("retro prompt must not offer the giveup channel: %s", p)
	}
	if !strings.Contains(p, "无（会话正常结束即过）") {
		t.Fatalf("retro prompt should say no verify: %s", p)
	}
	agent := &Cell{ID: "a1", Kind: "agent", Title: "t", Brief: "b", Verify: "true"}
	p = BuildPrompt("规则", "绑定", "", agent, 1, "", "/abs/autoloop", "/wd/GIVEUP-a1.md", "")
	if !strings.Contains(p, "放弃通道") || !strings.Contains(p, "- 验证命令：true") {
		t.Fatal("agent prompt must keep verify and giveup lines")
	}
}

func TestLoadQueueAcceptsRetroKind(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "queue.json")
	body := `{"cells":[{"id":"r1","kind":"retro","title":"复盘","brief":"盘一下","status":"pending"}],"attempts":1,"retros":1}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	q, err := LoadQueue(path)
	if err != nil {
		t.Fatalf("retro cell must load: %v", err)
	}
	if q.Retros != 1 {
		t.Fatalf("retros counter must load: %d", q.Retros)
	}
}

// —— 通知 ——

func TestNotifyEventDelivery(t *testing.T) {
	dir := t.TempDir()
	sink := filepath.Join(dir, "events.jsonl")
	r := testRunner(t)
	r.cfg.Root = dir
	r.cfg.Notify = "cat >> " + sink
	r.queue.InputTokens = 15
	r.sendNotify(NotifyEvent{Event: "cell-done", CellID: "c1", Title: "标题", Attempt: 2, InputTokens: 25, Tail: "ok"})
	data, err := os.ReadFile(sink)
	if err != nil {
		t.Fatalf("notify command never received the event: %v", err)
	}
	var ev NotifyEvent
	if err := json.Unmarshal(data, &ev); err != nil {
		t.Fatalf("event must be one JSON object on stdin: %v (%s)", err, data)
	}
	if ev.Event != "cell-done" || ev.CellID != "c1" || ev.Panel == "" || ev.InputTokens != 25 {
		t.Fatalf("event payload incomplete: %+v", ev)
	}
}

func TestNotifyFailureNonFatal(t *testing.T) {
	// 通知不是闸门：失败记 journal（notify-fail）+ 日志，循环照常
	r := testRunner(t)
	r.cfg.Notify = "exit 5"
	r.notifyCell("cell-done", &Cell{ID: "c1", Title: "t", Attempts: 1}, outcome{kind: "pass"})
	kinds := readJournalKinds(t, r)
	if len(kinds) != 1 || kinds[0] != "notify-fail" {
		t.Fatalf("notify failure must be journalled: %v", kinds)
	}
	// 起不来的命令同样只记不炸
	r2 := testRunner(t)
	r2.cfg.Notify = "definitely-not-a-command-xyz"
	r2.sendNotify(NotifyEvent{Event: "stopped", Reason: "max_attempts"})
	if ks := readJournalKinds(t, r2); len(ks) != 1 || ks[0] != "notify-fail" {
		t.Fatalf("unspawnable notify must also land in journal: %v", ks)
	}
}

func TestNotifyOffIsNoop(t *testing.T) {
	r := testRunner(t) // Notify 未配置
	r.sendNotify(NotifyEvent{Event: "report"})
	if ks := readJournalKinds(t, r); len(ks) != 0 {
		t.Fatalf("notify off must be a no-op: %v", ks)
	}
}

func TestReportDue(t *testing.T) {
	r := testRunner(t)
	if r.reportDue() {
		t.Fatal("report_minutes=0 must never be due")
	}
	r.cfg.ReportMinutes = 5
	if r.reportDue() {
		t.Fatal("fresh clock must not be due")
	}
	r.lastReport = time.Now().Add(-6 * time.Minute)
	if !r.reportDue() {
		t.Fatal("past the interval should be due")
	}
	r.lastReport = time.Now().Add(-1 * time.Minute)
	if r.reportDue() {
		t.Fatal("inside the interval should not be due")
	}
}

func TestNeedsAttentionSendsStopped(t *testing.T) {
	dir := t.TempDir()
	sink := filepath.Join(dir, "events.jsonl")
	r := testRunner(t)
	r.cfg.Root = dir
	r.cfg.Notify = "cat >> " + sink
	r.needsAttention("max_retries", "格子 c1 触顶")
	data, err := os.ReadFile(sink)
	if err != nil {
		t.Fatalf("stopped event must fire on needsAttention: %v", err)
	}
	var ev NotifyEvent
	if err := json.Unmarshal(data, &ev); err != nil {
		t.Fatal(err)
	}
	if ev.Event != "stopped" || ev.Reason != "max_retries" || ev.Panel == "" {
		t.Fatalf("stopped payload wrong: %+v", ev)
	}
	if _, err := os.Stat(filepath.Join(r.workdir, "NEEDS-ATTENTION.md", "")); err != nil {
		t.Fatalf("needsAttention must still write the file: %v", err)
	}
}

// —— queue rm 只放行 pending ——

func TestQueueRmPendingOnly(t *testing.T) {
	bin := buildDriver(t)
	cfgPath, _, _ := e2eEnv(t, "")
	if code, out := cliRun(t, bin, "-c", cfgPath, "queue", "add", "--kind", "run", "--cmd", "echo hi", "--verify", "true", "c1"); code != 0 {
		t.Fatalf("add: %d %s", code, out)
	}
	// 把 c1 改成 blocked，再 rm 必须被拒
	qpath := filepath.Join(projectRoot(cfgPath), ".autoloop", "state", "workdir", "queue.json")
	q, err := LoadQueue(qpath)
	if err != nil {
		t.Fatal(err)
	}
	q.Cells[0].Status = "blocked"
	if err := q.Save(qpath); err != nil {
		t.Fatal(err)
	}
	if code, out := cliRun(t, bin, "-c", cfgPath, "queue", "rm", "c1"); code == 0 {
		t.Fatalf("rm of blocked cell must be refused: %s", out)
	}
}

// —— admit 等待轮回调 ——

func TestWaitAdmitRoundCallback(t *testing.T) {
	cfg := AdmitCfg{Cmd: "exit 1", IntervalSec: 1, MaxWaitSec: 1}
	rounds := 0
	err := WaitAdmit(context.Background(), cfg, nil, func() { rounds++ })
	if !errors.Is(err, errAdmitTimeout) {
		t.Fatalf("failing guard should time out: %v", err)
	}
	if rounds == 0 {
		t.Fatal("round callback should fire while waiting")
	}
}

func TestSupervisedDecision(t *testing.T) {
	bin := buildDriver(t)
	for _, tc := range []struct{ notify, want string }{
		{"", "unconfigured"},
		{"exit 9", "failed"},
		{"test -s .autoloop/state/workdir/NEEDS-ATTENTION.md && cat > event", "command_ok"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			path, wd, root := e2eEnv(t, `, "max_retries":1, "notify":"`+tc.notify+`"`)
			writeQueue(t, wd, []*Cell{{ID: "bad", Title: "权限", Kind: "run", Cmd: "true", Verify: "echo missing-contract; exit 1", Status: "pending"}, {ID: "later", Kind: "run", Cmd: "touch unexpected", Verify: "true", Status: "pending"}})
			confirmTestPlan(t, bin, path)
			code, out := cliRun(t, bin, "-c", path, "run", "--supervised")
			_, raw, ok := strings.Cut(out, "AUTOLOOP_DECISION_REQUIRED ")
			var e map[string]any
			if code != 3 || !ok || json.Unmarshal([]byte(strings.Split(raw, "\n")[0]), &e) != nil || e["reason"] != "max_retries" || e["cell_id"] != "bad" || e["notify_status"] != tc.want || e["question"] == nil || !strings.Contains(out, "missing-contract") {
				t.Fatalf("code=%d %s", code, out)
			}
			if q := readQueue(t, wd); q.Cells[0].Status != "blocked" || q.Cells[1].Status != "pending" {
				t.Fatal("advanced after escalation")
			}
			if tc.want == "command_ok" {
				data, err := os.ReadFile(filepath.Join(root, "event"))
				if err != nil || !strings.Contains(string(data), `"decision_required":true`) {
					t.Fatalf("%v %s", err, data)
				}
			}
		})
	}
}

func TestSupervisedRoutineStop(t *testing.T) {
	bin := buildDriver(t)
	path, wd, _ := e2eEnv(t, "")
	writeQueue(t, wd, []*Cell{{ID: "ok", Kind: "run", Cmd: "true", Verify: "true", StopIf: "true", Status: "pending"}})
	confirmTestPlan(t, bin, path)
	if code, out := cliRun(t, bin, "-c", path, "run", "--supervised"); code != 0 || strings.Contains(out, "AUTOLOOP_DECISION_REQUIRED") {
		t.Fatalf("%d %s", code, out)
	}
}

func TestSupervisedStartupAndGiveup(t *testing.T) {
	bin := buildDriver(t)
	path, wd, root := e2eEnv(t, "")
	if code, out := cliRun(t, bin, "-c", path+"-missing", "run", "--supervised"); code != 3 || !strings.Contains(out, `"reason":"startup"`) {
		t.Fatalf("%d %s", code, out)
	}
	script := `#!/bin/sh
cat >/dev/null
echo '缺少接口契约，请裁决' > .autoloop/state/workdir/GIVEUP-api.md
echo '{"type":"result","result":"blocked"}'
`
	if err := os.WriteFile(filepath.Join(root, "fake-claude"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	writeQueue(t, wd, []*Cell{{ID: "api", Title: "API", Kind: "agent", Brief: "b", Verify: "touch unexpected", Status: "pending"}})
	confirmTestPlan(t, bin, path)
	code, out := cliRun(t, bin, "-c", path, "run", "--supervised")
	if code != 3 || !strings.Contains(out, `"reason":"giveup"`) || !strings.Contains(out, "缺少接口契约") || strings.Count(out, "AUTOLOOP_DECISION_REQUIRED ") != 1 {
		t.Fatalf("%d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(root, "unexpected")); !os.IsNotExist(err) {
		t.Fatal("verification ran after GIVEUP")
	}
}
