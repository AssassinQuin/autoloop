package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// J02 暂存同分，审阅退回后只修订复审，专项检查与回归不可跳过。
func TestE2EGoalReviewRevision(t *testing.T) {
	bin := buildDriver(t)
	path, wd, root := e2eEnv(t, `, "agents":{"reviewer":{}}, "goal":{"objective":"完成 J02","direction":"max","max_stalled":1,
 "verify":"echo final >> calls; echo SCORE=1; test -f approved",
 "checks":{"py":"echo python >> calls; test -s stage","go":"echo wrong >> calls","all":"echo regression >> calls; touch approved"},
 "task_checks":{"python":"py","go":"go"},
 "review":{"agent":"reviewer","regression":"all","snapshot":"cat stage","max_revisions":1}}`)
	script := `#!/bin/sh
set -e
cat > prompt
if grep -q '编号：goal-plan-' prompt; then
 echo plan >> calls
 echo '{"type":"result","result":"{\"reason\":\"按依赖\",\"tasks\":[{\"title\":\"J02\",\"brief\":\"补证据\",\"type\":\"python\"}]}"}'
elif grep -q '当前角色：reviewer' prompt; then
 echo review >> calls
 if grep -q v2 stage; then
  echo '{"type":"result","result":"{\"verdict\":\"approve\",\"reason\":\"通过\"}"}'
 else
  echo '{"type":"result","result":"{\"verdict\":\"revise\",\"reason\":\"缺少边界证据\"}"}'
 fi
else
 echo dev >> calls
 if test -e stage; then
  grep -q '缺少边界证据' prompt
  echo v2 > stage
 else
  echo v1 > stage
  touch .autoloop/state/workdir/STOP
 fi
 echo '{"type":"result","result":"已暂存"}'
fi
`
	if err := os.WriteFile(filepath.Join(root, "fake-claude"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	if runDriver(t, bin, path) != 0 {
		t.Fatal("driver failed")
	}
	q := readQueue(t, wd)
	if q.Goal.Stalled != 0 || q.Next() == nil || q.Next().ReviewOf == "" || q.Goal.PendingCheck != "" {
		t.Fatalf("unexpected pre-review state: %+v", q.Goal)
	}
	if runDriver(t, bin, path) != 0 {
		t.Fatal("resume failed")
	}
	q = readQueue(t, wd)
	data, _ := os.ReadFile(filepath.Join(root, "calls"))
	if !q.Goal.Achieved || q.Goal.Rounds != 1 || q.Goal.Stalled != 0 || strings.Join(strings.Fields(string(data)), " ") != "final plan dev python review dev python review regression final" {
		t.Fatalf("%+v %s", q.Goal, data)
	}
}

// 传输只作用于选中的 Codex 角色，禁止不受支持的配置与注入。
func TestCodexTransport(t *testing.T) {
	for _, mode := range []string{"https", "websocket", "auto"} {
		cfg, err := LoadConfig(roleTestCfg(t, t.TempDir(), `,"agents":{"dev":{"provider":"codex","transport":"`+mode+`","transport_provider":"custom"}}`))
		if err != nil {
			t.Fatal(err)
		}
		args, err := new(codexStream).arguments(effectiveAgent(cfg, &Cell{Agent: "dev"}), t.TempDir())
		cmd := strings.Join(args, " ")
		if err != nil {
			t.Fatal(err)
		}
		flag := "model_providers.custom.supports_websockets="
		if mode == "auto" && strings.Contains(cmd, flag) || mode == "https" && !strings.Contains(cmd, flag+"false") || mode == "websocket" && !strings.Contains(cmd, flag+"true") {
			t.Fatal(cmd)
		}
	}
	for _, extra := range []string{`"transport":"https"`, `"provider":"codex","transport":"https"`, `"provider":"codex","transport":"https","transport_provider":"openai"`, `"provider":"codex","transport":"https","transport_provider":"bad;echo"`, `"provider":"codex","transport":"tcp","transport_provider":"custom"`} {
		if _, err := LoadConfig(roleTestCfg(t, t.TempDir(), `,"agents":{"dev":{`+extra+`}}`)); err == nil {
			t.Fatal(extra)
		}
	}
}

// 复审只接受明确的结构化结论，回归错误与网络故障走不同预算。
func TestGoalReviewGuards(t *testing.T) {
	r := testRunner(t)
	r.cfg.Root = r.workdir
	r.cfg.Goal = &GoalConfig{Review: &ReviewConfig{Snapshot: "echo v2", MaxRevisions: 1}}
	c := &Cell{ReviewOf: "dev", Snapshot: "v2", Verify: "true", Revision: 1}
	ctx := context.Background()
	approve := `{"verdict":"approve","reason":"ok"}`
	for _, msg := range []string{"approve", approve + approve, `{"verdict":"approve","reason":""}`, `{"verdict":"approve","reason":"ok","cmd":"true"}`} {
		if kind, _ := r.checkStage(ctx, c, msg); kind != "cell-red" {
			t.Fatal(kind, msg)
		}
	}
	for cmd, want := range map[string]string{"exit 2": "infra", "exit 1": "revise", "true": "pass"} {
		c.Verify = cmd
		if kind, _ := r.checkStage(ctx, c, approve); kind != want {
			t.Fatal(kind, want)
		}
	}
	c.Snapshot = "v1"
	if kind, _ := r.checkStage(ctx, c, approve); kind != "revise" {
		t.Fatal(kind)
	}
	if stop := r.advanceReview(c, outcome{kind: "revise"}); stop != "review-limit" || c.Status != "blocked" {
		t.Fatal(stop)
	}
	c.ReviewOf = ""
	c.Snapshot = "v2"
	if kind, _ := r.checkStage(ctx, c, "fixed"); kind != "cell-red" {
		t.Fatal(kind)
	}
}

// 角色与检查项不能由模型绕过。已通过的快照重复出现不算新的成果。
func TestGoalReviewRouting(t *testing.T) {
	r := testRunner(t)
	g := GoalConfig{Objective: "test", Verify: "final", Checks: map[string]string{"unit": "unit", "all": "all"}, TaskChecks: map[string]string{"service": "unit"}, Review: &ReviewConfig{Agent: "audit", Regression: "all", Snapshot: "echo v1"}}
	if err := g.validate(); err != nil {
		t.Fatal(err)
	}
	r.cfg.Agents = map[string]*rawAgent{"audit": {}}
	r.queue = &Queue{Goal: &GoalState{Spec: g}}
	for _, attrs := range []string{`"type":"unknown"`, `"type":"service","check":"all"`, `"type":"service","agent":"audit"`, `"check":"unit"`} {
		if _, err := r.acceptGoalPlan(`{"reason":"ok","tasks":[{"title":"x","brief":"y",` + attrs + `}]}`); err == nil || len(r.queue.Cells) > 0 {
			t.Fatal(attrs)
		}
	}
	r.queue.Cells = []*Cell{{ID: "a", ReviewOf: "dev", Snapshot: "v1", Status: "done"}, {ID: "b", ReviewOf: "dev2", Snapshot: "v1", Status: "done"}}
	if !r.newApproval("a") || r.newApproval("b") {
		t.Fatal("snapshot counted twice")
	}
}
