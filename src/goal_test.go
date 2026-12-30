package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 复盘频率｜每两次成功，期间补格或已有复盘排队｜不提前插入，不重复堆积。
func TestRetroInterval(t *testing.T) {
	r := testRunner(t)
	r.cfg.RetroEvery = 2
	r.cfg.MinWindow = 1
	pass := func() { r.applyOutcome(&Cell{Kind: "agent", ID: "task"}, outcome{kind: "pass"}) }
	pass()
	if r.insertRetro("bin") {
		t.Fatal("early retro")
	}
	pass()
	if !r.insertRetro("bin") {
		t.Fatal("missing retro")
	}
	pass()
	pass()
	if r.insertRetro("bin") {
		t.Fatal("duplicate active retro")
	}
	r.queue.Cells[len(r.queue.Cells)-1].Status = "done"
	if !r.insertRetro("bin") {
		t.Fatal("missed deferred retro")
	}
}

// 目标循环｜基线 8，首步无收益，改道 4，最终 2｜自动重排，旧任务不执行，验收优先于尝试预算。
func TestE2EGoalAdaptive(t *testing.T) {
	bin := buildDriver(t)
	path, wd, root := e2eEnv(t, `, "max_attempts":5,"goal":{"objective":"达到两秒","verify":"n=$(cat score); echo SCORE=$n; test $n -le 2","checks":{"test":"test -s score"},"direction":"min","max_stalled":2}`)
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0755); err != nil {
			t.Fatal(err)
		}
	}
	write("score", "8")
	write("fake-claude", `#!/bin/sh
set -e
cat > prompt
if grep -q '编号：goal-plan-1$' prompt; then
 echo '{"type":"result","result":"{\"reason\":\"先试索引\",\"tasks\":[{\"title\":\"索引\",\"brief\":\"尝试索引\",\"check\":\"test\"},{\"title\":\"旧路线\",\"brief\":\"旧任务\",\"check\":\"test\"}]}"}'
elif grep -q '编号：goal-plan-2$' prompt; then
 grep -q 'SCORE=8' prompt
 grep -q '索引' prompt
 echo '{"type":"result","result":"{\"reason\":\"改走缓存\",\"tasks\":[{\"title\":\"缓存\",\"brief\":\"调缓存\",\"check\":\"test\"},{\"title\":\"网络\",\"brief\":\"调网络\",\"check\":\"test\"}]}"}'
else
 if grep -q '标题：旧路线$' prompt; then touch wrong; fi
 if grep -q '标题：缓存$' prompt; then echo 4 > score; fi
 if grep -q '标题：网络$' prompt; then echo 2 > score; fi
 echo '{"type":"result","result":"ok"}'
fi
`)
	if code := runDriver(t, bin, path); code != 0 {
		t.Fatal(code)
	}
	q := readQueue(t, wd)
	if q.Goal == nil || !q.Goal.Achieved || q.Goal.Rounds != 2 || q.Attempts != 5 || q.Cells[2].Status != "superseded" {
		t.Fatalf("state=%+v attempts=%d", q.Goal, q.Attempts)
	}
	if _, err := os.Stat(filepath.Join(root, "wrong")); !os.IsNotExist(err) {
		t.Fatal("obsolete task ran")
	}
	data, err := os.ReadFile(filepath.Join(wd, "GOAL-REPORT.md"))
	if err != nil || !strings.Contains(string(data), "SCORE=2") {
		t.Fatalf("%s %v", data, err)
	}
	if code := runDriver(t, bin, path); code != 0 || readQueue(t, wd).Attempts != 5 {
		t.Fatal("completed goal reissued")
	}
}

// 已达标｜空队列且初验通过｜无需规划；更换目标不能沿用原来的完成记录。
func TestE2EGoalBaseline(t *testing.T) {
	bin := buildDriver(t)
	path, wd, _ := e2eEnv(t, `, "goal":{"objective":"already","verify":"true"}`)
	if code := runDriver(t, bin, path); code != 0 {
		t.Fatal(code)
	}
	q := readQueue(t, wd)
	if q.Goal == nil || !q.Goal.Achieved || q.Attempts != 0 {
		t.Fatalf("%+v", q)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), "already", "changed", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if code, _ := cliRun(t, bin, "-c", path, "run"); code == 0 {
		t.Fatal("changed goal accepted")
	}
}

// 计划约束｜篡改命令、未知角色、部分有效任务｜不允许写入任何任务。
func TestGoalPlanAtomic(t *testing.T) {
	r := testRunner(t)
	r.queue = &Queue{Goal: &GoalState{Spec: GoalConfig{Checks: map[string]string{"unit": "go test ./..."}}}}
	for _, msg := range []string{
		`{"reason":"x","tasks":[{"title":"a","brief":"b","check":"unit","verify":"true"}]}`,
		`{"reason":"x","tasks":[{"title":"a","brief":"b","check":"unit"},{"title":"bad","brief":"b","check":"unknown"}]}`,
		`{"reason":"x","tasks":[{"title":"a","brief":"b","check":"unit","agent":"unknown"}]}`,
		`{"reason":"nope","tasks":[]}`,
	} {
		if _, err := r.acceptGoalPlan(msg); err == nil || len(r.queue.Cells) != 0 {
			t.Fatal(msg)
		}
	}
}

// 直接验收模式｜两次未达标，重启后继续停机｜没有虚假的 done，达到停滞阈值不再调用模型。
func TestE2EGoalStalled(t *testing.T) {
	bin := buildDriver(t)
	path, wd, root := e2eEnv(t, `, "goal":{"objective":"目标","verify":"echo no; exit 1","max_stalled":2}`)
	script := `#!/bin/sh
if grep -q '编号：goal-plan-' ; then
 echo '{"type":"result","result":"{\"reason\":\"试验\",\"tasks\":[{\"title\":\"试验\",\"brief\":\"修改\",\"check\":\"final\"}]}"}'
else
 echo '{"type":"result","result":"自称已完成"}'
fi
`
	if err := os.WriteFile(filepath.Join(root, "fake-claude"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if code := runDriver(t, bin, path); code != 0 {
			t.Fatal(code)
		}
		q := readQueue(t, wd)
		if q.Goal.Achieved || q.Goal.Stalled != 2 || q.Attempts != 4 || q.Cells[1].Status != "evaluated" {
			t.Fatalf("%+v %d", q.Goal, q.Attempts)
		}
		data, err := os.ReadFile(filepath.Join(wd, "NEEDS-ATTENTION.md"))
		if err != nil || !strings.Contains(string(data), "goal-stalled") {
			t.Fatalf("%s %v", data, err)
		}
	}
}

// 中断恢复｜上一次工作已落盘但未验收，脚本暂时故障｜不误判、不重发任务，恢复后优先补验收。
func TestGoalResumeCheck(t *testing.T) {
	r := testRunner(t)
	r.cfg.Root = r.workdir
	spec := GoalConfig{Objective: "test", Verify: "test -f ready || exit 2; echo SCORE=12", Direction: "max"}
	if err := spec.validate(); err != nil {
		t.Fatal(err)
	}
	r.cfg.Goal = &spec
	r.queue = &Queue{Attempts: 1, Goal: &GoalState{Spec: spec, PendingCheck: "task"}, Cells: []*Cell{{ID: "task", Kind: "agent", Verify: spec.Verify, Status: "measuring"}}}
	path := filepath.Join(r.workdir, "queue.json")
	if err := r.queue.Save(path); err != nil {
		t.Fatal(err)
	}
	if _, err := r.prepareGoal(context.Background(), path); err == nil || r.queue.Goal.Achieved {
		t.Fatal("invalid verifier result accepted")
	}
	r.queue = readQueue(t, r.workdir)
	if err := r.bindGoal(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.workdir, "ready"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if stop, err := r.prepareGoal(context.Background(), path); !stop || err != nil {
		t.Fatal(err)
	}
	q := readQueue(t, r.workdir)
	if !q.Goal.Achieved || q.Cells[0].Status != "done" || q.Attempts != 1 || *q.Goal.Best != 12 {
		t.Fatalf("%+v", q)
	}
}

// Codex 目标入口｜模拟规划与执行，最后有人要求手动改队列｜目标文件独立、验收只跑两次、人工加格被拒。
func TestE2EGoalCodexInit(t *testing.T) {
	bin := buildDriver(t)
	root := t.TempDir()
	path := filepath.Join(root, ".autoloop", "config", "perf.json")
	if code, out := cliRun(t, bin, "-c", path, "init", "--provider", "codex", "--goal", "加速", "--verify", "echo check >> calls; test -f ready"); code != 0 {
		t.Fatal(out)
	}
	cfg, err := LoadConfig(path)
	if err != nil || cfg.Goal == nil || cfg.Goal.MaxRounds != 8 || cfg.Goal.MaxStalled != 3 {
		t.Fatal(cfg, err)
	}
	if code, _ := cliRun(t, bin, "-c", path, "queue", "add", "--kind", "run", "--cmd", "true", "--verify", "true", "x"); code == 0 {
		t.Fatal("manual insert accepted")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	raw["agent"].(map[string]any)["cmd"] = "./fake exec"
	data, err = json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
if grep -q '编号：goal-plan-'; then
 echo '{"type":"item.completed","item":{"type":"agent_message","text":"{\"reason\":\"试缓存\",\"tasks\":[{\"title\":\"缓存\",\"brief\":\"测试缓存\",\"check\":\"final\"}]}"}}'
else
 touch ready
fi
echo '{"type":"turn.completed"}'
`
	if err := os.WriteFile(filepath.Join(root, "fake"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	if code := runDriver(t, bin, path); code != 0 {
		t.Fatal(code)
	}
	q := readQueue(t, cfg.Workdir)
	data, err = os.ReadFile(filepath.Join(root, "calls"))
	if !q.Goal.Achieved || q.Attempts != 2 || err != nil || string(data) != "check\ncheck\n" {
		t.Fatalf("%+v %s %v", q.Goal, data, err)
	}
}

// 目标规划｜与普通拆解共用 plan 类型｜提示词必须说明整批 JSON 验收条件。
func TestGoalPlanPrompt(t *testing.T) {
	p := BuildPrompt("", "", "", &Cell{Kind: "plan", ID: "goal-plan-1"}, 1, "", "", "", "")
	if strings.Contains(p, "正常结束即过") || !strings.Contains(p, "JSON 校验") {
		t.Fatal(p)
	}
}

// 指标歧义｜重复、缺值或非有限数｜不可被当作有效进展。
func TestGoalScoreInvalid(t *testing.T) {
	for _, s := range []string{"no score", "SCORE=NaN", "SCORE=Inf", "SCORE=1\nSCORE=2"} {
		if _, err := parseScore(s); err == nil {
			t.Fatal(s)
		}
	}
}

// 项目分数、提交和新快照都不能代替业务验收。回退后恢复旧水平也不能重复记账。
func TestGoalMilestones(t *testing.T) {
	r := testRunner(t)
	r.cfg.Root = r.workdir
	g := &GoalState{Spec: GoalConfig{Objective: "交付", Verify: "echo SCORE=900", Milestones: map[string]string{"login": "test -f login", "send": "test -f send"}}}
	if err := g.Spec.validate(); err != nil {
		t.Fatal(err)
	}
	r.queue = &Queue{Goal: g}
	check := func(id string, done bool, stalled int, passed string) {
		t.Helper()
		g.PendingCheck = id
		if err := r.evaluateGoal(context.Background()); err != nil {
			t.Fatal(err)
		}
		if g.Achieved != done || g.Stalled != stalled || strings.Join(g.Passed, ",") != passed {
			t.Fatalf("%+v", g)
		}
	}
	check("baseline", false, 0, "")
	check("commit", false, 1, "")
	for _, name := range []string{"login", "send"} {
		if err := os.WriteFile(filepath.Join(r.workdir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
		if name == "login" {
			check("one", false, 0, "login")
			check("again", false, 1, "login")
			g.Spec.Milestones["login"] = "exit 1"
			check("regressed", false, 2, "")
			g.Spec.Milestones["login"] = "test -f login"
			check("restored", false, 3, "login")
		}
	}
	g.Spec.Verify = "exit 1"
	check("regression", false, 0, "login,send")
	g.Spec.Verify = "exit 0"
	check("all", true, 0, "login,send")
	g.Spec.Milestones["broken"] = "exit 2"
	g.PendingCheck = "broken"
	if err := r.evaluateGoal(context.Background()); err == nil || g.PendingCheck == "" {
		t.Fatal("broken check accepted")
	}
}

func TestGoalDeferredWork(t *testing.T) {
	r := testRunner(t)
	r.cfg.Goal = &GoalConfig{DeferIfClean: "exit 0", Review: &ReviewConfig{Agent: "audit"}}
	r.queue.Goal = &GoalState{Spec: *r.cfg.Goal}
	dev := &Cell{ID: "dev", Kind: "agent", Title: "blocked feature", Status: "running"}
	next := &Cell{ID: "next", Kind: "agent", Status: "pending"}
	r.queue.Cells = []*Cell{dev, next}
	for _, cmd := range []string{"", "exit 1", "exit 2", "exit 0"} {
		r.cfg.Goal.DeferIfClean = cmd
		got := r.canDefer(context.Background(), dev)
		if got != (cmd == "exit 0") {
			t.Fatal(cmd)
		}
	}
	r.applyOutcome(dev, outcome{kind: "deferred", tail: "needs decision"})
	if dev.Status != "deferred" || next.Status != "superseded" || r.queue.Goal.Stalled != 1 || r.queue.BlockedHead() != "" {
		t.Fatal("unsafe continuation")
	}
	r.nextGoalPlan()
	if !strings.Contains(r.queue.Next().Brief, "needs decision") {
		t.Fatal("lost blocker evidence")
	}
	dev.ReviewOf = "other"
	if r.canDefer(context.Background(), dev) {
		t.Fatal("deferred reviewer")
	}
}
