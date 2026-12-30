// 模型分层走 agents 注册表内置角色（design §18/§19）与拆解格 plan 的测试。
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// —— 模型分层（内置角色） ——

func TestConfigTeamSectionRetired(t *testing.T) {
	// team 段退役：模型分层收敛进 agents 注册表内置角色，写 team 直接报未知键
	dir := t.TempDir()
	cfgPath := testConfigPath(t, dir)
	body := fmt.Sprintf(`{"workdir":%q,"binding":"b.md","shell":"/bin/sh","agent":{"cmd":"x","permission_mode":"auto"},
		"team":{"planner_model":"opus-x"}}`, dir)
	if err := os.WriteFile(cfgPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(cfgPath); err == nil || !strings.Contains(err.Error(), "unknown key") {
		t.Fatalf("retired team key must be rejected: %v", err)
	}
}

func TestPlannerWorkerModelsViaRoles(t *testing.T) {
	// 分层=内置角色覆盖：agents.planner.model 给规划格（refill/retro/plan 按 kind
	// 缺省落到 planner 角色），agents.worker.model 给执行格；插入时不写 model 字段，
	// 选型推迟到发车（cell.Model > 角色覆盖 > agent.model）
	r := testRunner(t)
	plannerM, workerM := "planner-x", "worker-x"
	r.cfg.Agents = map[string]*rawAgent{
		"planner": {Model: &plannerM},
		"worker":  {Model: &workerM},
	}
	if !r.insertRefill("/abs/autoloop") {
		t.Fatal("refill should insert")
	}
	refill := r.queue.Cells[len(r.queue.Cells)-1]
	if refill.Model != "" {
		t.Fatalf("inserted cells must not carry a model; resolution happens at spawn: %q", refill.Model)
	}
	if got := effectiveAgent(r.cfg, refill).Model; got != "planner-x" {
		t.Fatalf("refill must resolve planner role model at spawn: %q", got)
	}
	run := &Cell{ID: "c1", Kind: "run", Cmd: "x", Verify: "true", Status: "pending"}
	if got := effectiveAgent(r.cfg, run).Model; got != "worker-x" {
		t.Fatalf("run cell must resolve worker role model at spawn: %q", got)
	}
}

// —— 拆解格 ——

func TestPlanTargetAndInsert(t *testing.T) {
	r := testRunner(t) // MinWindow=5
	target := &Cell{ID: "big", Kind: "run", Cmd: "x", Verify: "true", Decompose: true, Status: "pending"}
	r.queue.Cells = []*Cell{target, {ID: "c2", Kind: "run", Cmd: "x", Verify: "true", Status: "pending"}}

	if !r.insertPlan("/abs/autoloop") {
		t.Fatal("decompose-marked pending cell should get a plan cell")
	}
	plan := r.queue.Cells[0]
	if plan.Kind != "plan" || plan.PlanFor != "big" || plan.Model != "" {
		t.Fatalf("plan cell shape wrong: %+v", plan)
	}
	if !strings.Contains(plan.Brief, "big-p1") || !strings.Contains(plan.Brief, "/abs/autoloop") {
		t.Fatalf("plan brief should name subcell prefix and selfExe: %s", plan.Brief)
	}
	// plan 插在目标格之前
	if r.queue.Cells[1].ID != "big" {
		t.Fatalf("plan must precede its target: %v", cellIDs(r.queue))
	}
	// 在途 plan 挡住第二个
	if r.insertPlan("/abs/autoloop") {
		t.Fatal("one plan cell at a time")
	}
	// plan 收口后摘标记，不再重拆
	plan.Status = "done"
	r.clearDecompose(plan)
	if target.Decompose {
		t.Fatal("target flag should be cleared after plan completes")
	}
	if r.planTarget() != -1 {
		t.Fatal("no plan should trigger after flag cleared")
	}
}

func TestPlanTargetSkipsNonPending(t *testing.T) {
	r := testRunner(t)
	r.queue.Cells = []*Cell{
		{ID: "big", Kind: "run", Cmd: "x", Verify: "true", Decompose: true, Status: "red"},
		{ID: "c2", Kind: "run", Cmd: "x", Verify: "true", Status: "pending"},
	}
	if i := r.planTarget(); i != -1 {
		t.Fatalf("red cell must not be planned in place: %d", i)
	}
}

func TestPlanLiveCountAndJournal(t *testing.T) {
	r := testRunner(t)
	r.queue.Cells = []*Cell{
		{ID: "a", Kind: "run", Cmd: "x", Verify: "true", Status: "pending"},
		{ID: "plan-a", Kind: "plan", Status: "pending"},
	}
	if got := r.queue.LiveCount(); got != 1 {
		t.Fatalf("LiveCount must exclude plan cells: %d", got)
	}
	// plan 的 pass：journal 记 plan 类别，不喂复盘节奏，累计 Token 用量
	cell := &Cell{ID: "plan-a", Kind: "plan", Status: "running"}
	stop := r.applyOutcome(cell, outcome{kind: "pass", usage: SessionUsage{InputTokens: 12}})
	if stop != "" || cell.Status != "done" {
		t.Fatalf("plan normal end should pass: stop=%q status=%s", stop, cell.Status)
	}
	if r.completions != 0 || r.retroArmed {
		t.Fatalf("plan must not feed retro trigger: completions=%d armed=%v", r.completions, r.retroArmed)
	}
	if r.queue.InputTokens != 12 {
		t.Fatalf("plan usage must enter the ledger: %v", r.queue.InputTokens)
	}
	if kinds := readJournalKinds(t, r); len(kinds) != 1 || kinds[0] != "plan" {
		t.Fatalf("plan pass journals as plan kind: %v", kinds)
	}
}

func TestLoadQueueAcceptsPlanKind(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "queue.json")
	body := `{"cells":[{"id":"plan-x","kind":"plan","title":"拆解","brief":"盘","plan_for":"x","status":"pending"},
		{"id":"x","kind":"run","cmd":"true","verify":"true","decompose":true,"status":"pending"}],"attempts":1}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	q, err := LoadQueue(path)
	if err != nil {
		t.Fatalf("plan kind and new fields must load: %v", err)
	}
	if !q.Cells[1].Decompose || q.Cells[0].PlanFor != "x" {
		t.Fatalf("decompose/plan_for must round-trip: %+v %+v", q.Cells[0], q.Cells[1])
	}
}

func TestQueueAddDecomposeFlag(t *testing.T) {
	bin := buildDriver(t)
	cfgPath, _, _ := e2eEnv(t, "")
	if code, out := cliRun(t, bin, "-c", cfgPath, "queue", "add", "--kind", "run", "--cmd", "echo hi",
		"--verify", "true", "--decompose", "big1"); code != 0 {
		t.Fatalf("add with decompose: %d %s", code, out)
	}
	q, err := LoadQueue(filepath.Join(projectRoot(cfgPath), ".autoloop", "state", "workdir", "queue.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !q.Cells[0].Decompose {
		t.Fatal("decompose flag must persist to disk")
	}
	// 内置格不收 --decompose（run/agent 才收）
	if code, _ := cliRun(t, bin, "-c", cfgPath, "queue", "add", "--kind", "refill", "--brief", "b",
		"--decompose", "big2"); code == 0 {
		t.Fatal("decompose on refill cell should be rejected")
	}
}

func TestPlanPromptHasNoVerifyNoGiveup(t *testing.T) {
	plan := &Cell{ID: "plan-big", Kind: "plan", Title: "拆解", Brief: "拆解说明"}
	p := BuildPrompt("规则", "绑定", "", plan, 1, "", "/abs/autoloop", "/wd/GIVEUP-plan-big.md", "")
	if strings.Contains(p, "放弃通道") {
		t.Fatalf("plan prompt must not offer the giveup channel: %s", p)
	}
	if !strings.Contains(p, "无（会话正常结束即过）") {
		t.Fatalf("plan prompt should say no verify: %s", p)
	}
}

func cellIDs(q *Queue) []string {
	out := make([]string, 0, len(q.Cells))
	for _, c := range q.Cells {
		out = append(out, c.ID)
	}
	return out
}
