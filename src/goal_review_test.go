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
 "task_preflight":{"python":"echo pre >> calls; test -f ready"},
 "task_prepare":{"python":"echo prepare >> calls; cp generated stage"},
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
  grep -q "上轮退回快照：v1" prompt
  grep -q "缺少边界证据" prompt
  echo '{"type":"result","result":"{\"verdict\":\"approve\",\"reason\":\"通过\"}"}'
 else
  echo '{"type":"result","result":"{\"verdict\":\"revise\",\"reason\":\"缺少边界证据\"}"}'
 fi
else
 echo dev >> calls
 if test -e stage; then
  grep -q '缺少边界证据' prompt
  echo v2 > generated
 else
  echo v1 > generated
  touch .autoloop/state/workdir/STOP
 fi
 echo '{"type":"result","result":"已暂存"}'
fi
`
	if err := os.WriteFile(filepath.Join(root, "fake-claude"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	if runDriver(t, bin, path) == 0 {
		t.Fatal("preflight should stop")
	}
	if q := readQueue(t, wd); q.Attempts != 1 || q.Next() == nil || q.Next().Attempts != 0 {
		t.Fatalf("preflight consumed budget: %+v", q)
	}
	if err := os.WriteFile(filepath.Join(root, "ready"), nil, 0600); err != nil {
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
	if !q.Goal.Achieved || q.Goal.Rounds != 1 || q.Goal.Stalled != 0 || strings.Join(strings.Fields(string(data)), " ") != "final plan pre pre dev prepare python review pre dev prepare python review regression final" {
		t.Fatalf("%+v %s", q.Goal, data)
	}
}

// 传输只作用于选中的 Codex 角色，禁止不受支持的配置与注入。
func TestCodexTransport(t *testing.T) {
	for _, mode := range []string{"https", "websocket", "auto"} {
		path := testConfigPath(t, t.TempDir())
		if err := os.WriteFile(path, []byte(`{"workdir":".autoloop/state","binding":"b.md","shell":"sh","agent":{"provider":"codex"},"agents":{"dev":{"transport":"`+mode+`","transport_provider":"custom"}}}`), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := LoadConfig(path)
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
	if kind, _ := r.checkStage(ctx, c, approve); kind != "host-blocked" {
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
	for _, bad := range []GoalConfig{
		{TaskChecks: g.TaskChecks, Checks: g.Checks, TaskPreflight: map[string]string{"other": "true"}},
		{TaskChecks: g.TaskChecks, Checks: g.Checks, TaskPrepare: map[string]string{"service": " "}},
	} {
		if err := bad.validateWorkflow(); err == nil {
			t.Fatal("accepted invalid task hook")
		}
	}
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

// 受阻后撤下有依赖的任务，新批次只规划一次。两个业务能力分别审阅，最终验收提前返回 0 也不能跳步。
func TestE2EGoalBusinessBatch(t *testing.T) {
	bin := buildDriver(t)
	path, wd, root := e2eEnv(t, `, "agents":{"audit":{}}, "goal":{"objective":"交付","verify":"echo SCORE=900",
 "milestones":{"A":"test -f A","B":"test -f B"},"defer_if_clean":"test ! -e dirty",
 "checks":{"unit":"test -s stage","all":"test -f stage"},"task_checks":{"go":"unit"},
 "review":{"agent":"audit","snapshot":"cat stage","regression":"all"}}`)
	script := `#!/bin/sh
set -e
cat > prompt
if grep -q '编号：goal-plan-1$' prompt; then
 echo '{"type":"result","result":"{\"reason\":\"first\",\"tasks\":[{\"title\":\"blocked\",\"brief\":\"one\",\"type\":\"go\"},{\"title\":\"dependent\",\"brief\":\"two\",\"type\":\"go\"}]}"}'
elif grep -q '编号：goal-plan-2$' prompt; then
 grep -q 'waiting for contract' prompt
 echo '{"type":"result","result":"{\"reason\":\"independent\",\"tasks\":[{\"title\":\"A\",\"brief\":\"A\",\"type\":\"go\"},{\"title\":\"B\",\"brief\":\"B\",\"type\":\"go\"}]}"}'
elif grep -q '当前角色：audit' prompt; then
 echo '{"type":"result","result":"{\"verdict\":\"approve\",\"reason\":\"ok\"}"}'
else
 if grep -q '标题：blocked$' prompt; then
 echo 'waiting for contract' > .autoloop/state/workdir/GIVEUP-goal-1-1.md
 elif grep -q '标题：A$' prompt; then touch A; echo A > stage
 elif grep -q '标题：B$' prompt; then touch B; echo B > stage
 else exit 2; fi
 echo '{"type":"result","result":"ok"}'
fi
`
	if err := os.WriteFile(filepath.Join(root, "fake-claude"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	if runDriver(t, bin, path) != 0 {
		t.Fatal("driver failed")
	}
	q := readQueue(t, wd)
	if !q.Goal.Achieved || q.Goal.Rounds != 2 || q.Attempts != 7 || q.Cells[1].Status != "deferred" || q.Cells[2].Status != "superseded" || strings.Join(q.Goal.Passed, ",") != "A,B" {
		t.Fatalf("goal=%+v attempts=%d", q.Goal, q.Attempts)
	}
}

// 旧版项目 publish 写完退回意见也退出 0。不能记 done、执行后续依赖项或产生新的总验收。
func TestLegacyPublishRevision(t *testing.T) {
	for _, signal := range []string{"审阅退回，待修订，见 private/REVIEW.md", "AUTOLOOP_REVIEW=revise"} {
		cfg, exe := fakeEnv(t, `{"type":"result","result":"核验意见"}`, "0")
		cfg.Agents = map[string]*rawAgent{"reviewer": {}}
		cfg.Goal = &GoalConfig{Verify: "exit 0"}
		c := agentCell()
		c.Agent = "reviewer"
		c.Verify = "echo '" + signal + "'"
		r := testRunner(t)
		r.cfg = cfg
		r.queue.Goal = &GoalState{Spec: *cfg.Goal}
		next := &Cell{ID: "dependent", Status: "pending"}
		r.queue.Cells = []*Cell{c, next}
		oc := r.executeCell(context.Background(), c, exe)
		if oc.kind != "revise" {
			t.Fatalf("%s: %+v", signal, oc)
		}
		if stop := r.applyOutcome(c, oc); stop != "" || c.Status != "evaluated" || next.Status != "superseded" || r.queue.Goal.Stalled != 1 || r.completions != 0 {
			t.Fatal("incorrect review transition")
		}
		c.Verify = "echo '测试审阅退回，待修订流程通过'"
		if got := r.executeCell(context.Background(), c, exe); got.kind != "pass" {
			t.Fatal(got)
		}
	}
}

func TestGoalModelSeparation(t *testing.T) {
	const base = `, "goal":{"objective":"ship","verify":"final","require_distinct_models":true,"checks":{"unit":"unit","all":"all"},"task_checks":{"go":"unit"},"review":{"agent":"audit","snapshot":"snapshot","regression":"all"}}, "agents":{"planner":{"model":"plan"},"audit":{"model":"review"}`
	for _, tc := range []struct {
		extra string
		valid bool
	}{
		{"", true}, {`,"worker":{"retry_model":"review"}`, false}, {`,"coder":{"model":"plan"}`, false}, {`,"worker":{"model":""}`, false}, {`,"worker":{"extra_args":["--model=review"]}`, false},
	} {
		_, err := LoadConfig(roleTestCfg(t, t.TempDir(), base+tc.extra+"}"))
		if (err == nil) != tc.valid || err != nil && !strings.Contains(err.Error(), "require_distinct_models") {
			t.Errorf("%s: %v", tc.extra, err)
		}
	}
}

func TestTaskPrepareBlocksQuality(t *testing.T) {
	cfg, exe := fakeEnv(t, `{"type":"result","result":"ready"}`, "0")
	cfg.Goal = &GoalConfig{TaskPrepare: map[string]string{"code": "echo missing-fixture; exit 1"}}
	cfg.QualityChecks = map[string]string{"later": "echo unexpected"}
	r := runner{cfg: cfg, queue: &Queue{}}
	c := agentCell()
	c.TaskType = "code"
	oc := r.executeCell(context.Background(), c, exe)
	data, err := os.ReadFile(filepath.Join(cfg.Workdir, "journal.jsonl"))
	if err != nil || oc.kind != "host-blocked" || !strings.Contains(oc.tail, "missing-fixture") || !strings.Contains(string(data), "task-prepare") || strings.Contains(string(data), "quality-check") {
		t.Fatalf("%+v %s %v", oc, data, err)
	}
	var output strings.Builder
	if err := reportModels(cfg.Workdir, &output); err != nil || !strings.Contains(output.String(), "交付准备 1") {
		t.Fatal(err, output.String())
	}
}
