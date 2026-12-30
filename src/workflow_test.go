package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostRetryWithSnapshot(t *testing.T) {
	r := testRunner(t)
	r.cfg.Root = r.workdir
	r.cfg.Goal = &GoalConfig{Review: &ReviewConfig{Snapshot: "cat stage"}}
	os.WriteFile(filepath.Join(r.workdir, "stage"), []byte("a"), 0600)
	c := &Cell{Kind: "agent", ID: "review", ReviewOf: "dev", Snapshot: "a", Verify: `if test -f once; then echo passed; else touch once; echo 'AUTOLOOP_FAILURE={"category":"infra","retryable":true,"summary":"offline"}'; exit 2; fi`}
	msg := `{"verdict":"approve","reason":"ok"}`
	if k, n := r.checkStage(context.Background(), c, msg); k != "pass" || n != "passed" {
		t.Fatal(k, n)
	}
	c.Verify = `echo 'AUTOLOOP_FAILURE={"category":"lint","summary":"bad style"}'; exit 2`
	if k, n := r.checkStage(context.Background(), c, msg); k != "revise" || !strings.Contains(n, "bad style") {
		t.Fatal(k, n)
	}
	c.Verify = `echo b > stage; echo 'AUTOLOOP_FAILURE={"category":"infra","retryable":true,"summary":"offline"}'; exit 2`
	if k, _ := r.checkStage(context.Background(), c, msg); k != "host-blocked" {
		t.Fatal("snapshot drift")
	}
}

func TestEvidenceDoesNotRevise(t *testing.T) {
	r := testRunner(t)
	r.cfg.Goal = &GoalConfig{Review: &ReviewConfig{Snapshot: "echo a", MaxRevisions: 1}}
	c := &Cell{ID: "review", Kind: "agent", ReviewOf: "dev", Snapshot: "a", Revision: 1, Verify: "exit 3"}
	r.queue.Cells = []*Cell{c}
	k, n := r.checkStage(context.Background(), c, `{"verdict":"evidence_missing","reason":"index stale"}`)
	if k != "evidence-missing" {
		t.Fatal(k, n)
	}
	for i := 0; i < 2; i++ {
		oc := outcome{kind: k, tail: n}
		stop := r.applyOutcome(c, oc)
		if i == 0 && (stop != "" || c.Status != "pending" || r.advanceReview(c, oc) != "") {
			t.Fatal(c, stop)
		}
		if i == 1 && (stop != "evidence-missing" || c.Status != "blocked") {
			t.Fatal(c, stop)
		}
		if c.Revision != 1 || c.Retries != 0 || len(r.queue.Cells) != 1 {
			t.Fatal(c)
		}
	}
}

func TestStatusJSONBlocked(t *testing.T) {
	bin := buildDriver(t)
	path, wd, _ := e2eEnv(t, "")
	writeQueue(t, wd, []*Cell{{ID: "dev", Kind: "agent", Status: "blocked", Note: "private log", Brief: "private task", LastResult: "cell-red"}})
	code, out := cliRun(t, bin, "-c", path, "status", "--json")
	var report map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &report) != nil || report["state"] != "blocked" || report["decision_required"] != true || strings.Contains(out, "private") {
		t.Fatal(out)
	}
}

func TestE2EEvidenceRetry(t *testing.T) {
	bin := buildDriver(t)
	path, wd, root := e2eEnv(t, `, "agents":{"audit":{}}, "goal":{"objective":"test","verify":"test -f done",
 "checks":{"unit":"echo unit >> calls","all":"echo regression >> calls; touch done"},
 "task_checks":{"go":"unit"},"review":{"agent":"audit","snapshot":"cat stage","evidence":"echo evidence >> calls; cat stage; echo verified-proof","regression":"all"}}`)
	script := `#!/bin/sh
set -e
cat > prompt
if grep -q '编号：goal-plan-' prompt; then
 echo '{"type":"result","result":"{\"reason\":\"plan\",\"tasks\":[{\"title\":\"work\",\"brief\":\"patch\",\"type\":\"go\",\"scenarios\":[\"boundary-case\"]}]}"}'
elif grep -q '当前角色：audit' prompt; then
 grep -q verified-proof prompt
 echo audit >> calls
 if test -e requested; then
  grep -q 'file-missing' prompt
  echo '{"type":"result","result":"{\"verdict\":\"approve\",\"reason\":\"verified\"}"}'
 else
  touch requested
  echo '{"type":"result","result":"{\"verdict\":\"evidence_missing\",\"reason\":\"file-missing\"}"}'
 fi
else
 grep -q 'boundary-case' prompt
 echo work >> calls
 echo v1 > stage
 echo '{"type":"result","result":"ready"}'
fi
`
	if err := os.WriteFile(filepath.Join(root, "fake-claude"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	if runDriver(t, bin, path) != 0 {
		t.Fatal("run failed")
	}
	q := readQueue(t, wd)
	b, _ := os.ReadFile(filepath.Join(root, "calls"))
	if !q.Goal.Achieved || len(q.Cells) != 3 || strings.Join(strings.Fields(string(b)), " ") != "work unit evidence audit evidence audit regression" {
		t.Fatal(string(b), q.Goal)
	}
}

func TestCodexSchemaRoles(t *testing.T) {
	cfg, exe := fakeEnv(t, `{"type":"turn.completed"}`, "0")
	cfg.Agent = AgentCfg{Provider: "codex", Cmd: cfg.Agent.Cmd + " exec", Sandbox: "read-only"}
	cfg.Goal = &GoalConfig{Review: &ReviewConfig{Agent: "audit"}, TaskChecks: map[string]string{"go": "unit"}}
	cfg.Agents = map[string]*rawAgent{"audit": {}}
	for _, tc := range []struct {
		c    *Cell
		want string
	}{
		{&Cell{Kind: "plan", ID: "p"}, "scenarios"},
		{&Cell{Kind: "agent", ReviewOf: "d", Agent: "audit", ID: "a"}, "evidence_missing"},
		{&Cell{Kind: "agent", ID: "d", checklist: true}, "comments"},
	} {
		schema := outputSchema(cfg, tc.c, cfg.Agent)
		b, _ := json.Marshal(schema)
		if !strings.Contains(string(b), tc.want) || schema["additionalProperties"] != false {
			t.Fatal(string(b))
		}
		ok, tail, _, _, _ := RunAgentCell(context.Background(), cfg, tc.c, 1, "", exe, nil, "")
		args, _ := os.ReadFile(cfg.Env["ARGS_OUT"])
		if !ok || strings.Count(string(args), "--output-schema") != 1 {
			t.Fatal(tail, string(args))
		}
		if files, _ := filepath.Glob(filepath.Join(cfg.Workdir, "codex-output-*")); len(files) != 0 {
			t.Fatal(files)
		}
	}
	if outputSchema(cfg, &Cell{Kind: "plan"}, AgentCfg{Provider: "claude"}) != nil {
		t.Fatal("claude CLI received codex schema")
	}
}

func TestRepeatFailureCosts(t *testing.T) {
	r := testRunner(t)
	r.cfg.Agent.Provider = "codex"
	c := &Cell{Kind: "agent", ID: "code", Category: "lint", RetryCause: "test"}
	for i := 1; i <= 3; i++ {
		c.Attempts = i
		stop := r.applyOutcome(c, outcome{kind: "cell-red", tail: "same issue", usage: SessionUsage{InputTokens: 50, CacheReadInputTokens: 40}})
		if (stop == "repeat-failure") != (i == 3) {
			t.Fatal(i, stop)
		}
	}
	var b strings.Builder
	if err := reportModels(r.workdir, &b); err != nil || !strings.Contains(b.String(), "失败会话 lint · 3 次 · 输入 150 · 非缓存 30") || !strings.Contains(b.String(), "后续处理 test") {
		t.Fatal(err, b.String())
	}
}

func TestFailureProtocolRejectsConflict(t *testing.T) {
	r := testRunner(t)
	for _, cmd := range []string{`echo 'AUTOLOOP_FAILURE={"category":"test","summary":"bad"}'`, `echo 'AUTOLOOP_FAILURE={"category":"test","summary":"bad","cmd":"true"}'; exit 1`, `echo AUTOLOOP_FAILURE=pass; exit 1`} {
		v := hostCheck(context.Background(), r.cfg, "test", 1, "stage-check", "test", cmd, nil)
		if v.category != "protocol" {
			t.Fatal(v)
		}
	}
}

func TestRunHostRetryDoesNotReplayWork(t *testing.T) {
	r := testRunner(t)
	r.cfg.Root = r.workdir
	c := &Cell{ID: "dev", Kind: "run", Cmd: "echo work >> calls", Verify: `echo verify >> calls; if ! test -f ready; then touch ready; echo 'AUTOLOOP_FAILURE={"category":"infra","retryable":true,"summary":"retry"}';exit 2; fi`}
	oc := r.executeCell(context.Background(), c, "")
	calls, _ := os.ReadFile(filepath.Join(r.workdir, "calls"))
	if oc.kind != "pass" || c.Attempts != 1 || string(calls) != "work\nverify\nverify\n" {
		t.Fatal(oc, string(calls))
	}
}

func TestNoReplayOnStopOrUnsafeFailure(t *testing.T) {
	r := testRunner(t)
	r.cfg.Root = r.workdir
	for _, cmd := range []string{`echo 'AUTOLOOP_FAILURE={"category":"permission","summary":"denied","retryable":true}';exit 1`, `touch STOP; echo 'AUTOLOOP_FAILURE={"category":"infra","summary":"retry","retryable":true}';exit 2`} {
		v := hostCheck(context.Background(), r.cfg, "id", 1, "verify", "verify", "echo check >> calls; "+cmd, nil)
		if v.category == "" {
			t.Fatal(v)
		}
	}
	data, _ := os.ReadFile(filepath.Join(r.workdir, "calls"))
	if string(data) != "check\ncheck\n" {
		t.Fatal(string(data))
	}
}
