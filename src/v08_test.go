package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 单句目标｜必须从项目配置取得验收命令，续跑沿用同一目标，不覆盖原配置。
func TestQuickGoalRun(t *testing.T) {
	bin := buildDriver(t)
	root := t.TempDir()
	path := testConfigPath(t, root)
	cli := func(ok bool, args ...string) {
		code, out := cliRun(t, bin, append([]string{"-c", path}, args...)...)
		if (code == 0) != ok {
			t.Fatalf("%v exit=%d %s", args, code, out)
		}
	}
	cli(true, "init", "--provider", "codex", "--verify", "echo ok >> calls")
	before, _ := os.ReadFile(path)
	cli(false, "run")
	confirmTestPlan(t, bin, path, "完成登录")
	cli(true, "run", "完成登录")
	cli(true, "run")
	cli(false, "run", "其他目标")
	changed := strings.Replace(string(before), "echo ok", "echo changed", 1)
	if err := os.WriteFile(path, []byte(changed), 0600); err != nil {
		t.Fatal(err)
	}
	if code, out := cliRun(t, bin, "-c", path, "validate"); code == 0 || !strings.Contains(out, "goal definition changed") {
		t.Fatal(code, out)
	}
	cli(false, "run")
	if err := os.WriteFile(path, before, 0600); err != nil {
		t.Fatal(err)
	}
	cli(false, "run", "多", "参数")
	data, _ := os.ReadFile(filepath.Join(root, "calls"))
	after, _ := os.ReadFile(path)
	if string(data) != "ok\n" || string(before) != string(after) {
		t.Fatalf("calls=%q config changed=%t", data, string(before) != string(after))
	}
	p, _, _ := e2eEnv(t, "")
	if code, _ := cliRun(t, bin, "-c", p, "run", "未知验收"); code == 0 {
		t.Fatal("missing verification accepted")
	}
}

// 默认队列｜不触发额外模型，完成不生成待人工处理面板。
func TestDefaultQueueDrains(t *testing.T) {
	bin := buildDriver(t)
	path, wd, _ := e2eEnv(t, `, "max_attempts":1`)
	writeQueue(t, wd, []*Cell{{ID: "one", Kind: "run", Cmd: "true", Verify: "true", Status: "pending"}})
	if runDriver(t, bin, path) != 0 {
		t.Fatal("run")
	}
	q := readQueue(t, wd)
	if len(q.Cells) != 1 || q.Attempts != 1 || q.Cells[0].Status != "done" {
		t.Fatalf("%+v", q)
	}
	if _, err := os.Stat(filepath.Join(wd, "NEEDS-ATTENTION.md")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

// 模型参数是字面量，不可被 shell 展开。
func TestNativeArgsLiteral(t *testing.T) {
	cfg, exe := fakeEnv(t, "{\"type\":\"result\",\"result\":\"ok\"}\n", "0")
	cfg.Agent.ExtraArgs = []string{"--tag", "one $(echo expanded) *"}
	ok, tail, _, _, _ := RunAgentCell(context.Background(), cfg, &Cell{Kind: "agent", ID: "native"}, 1, "", exe, nil, "")
	if !ok {
		t.Fatal(tail)
	}
	b, err := os.ReadFile(cfg.Env["ARGS_OUT"])
	if err != nil || !strings.Contains(string(b), "one $(echo expanded) *") {
		t.Fatal(string(b), err)
	}
}

// 角色规则｜只下发当前职责，保留公共约束及未分段的项目规则。
func TestRoleGuidance(t *testing.T) {
	data, err := os.ReadFile("../rules.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		c          Cell
		want, omit string
	}{
		{Cell{Kind: "plan", ID: "goal-plan-1"}, "只返回规划", "先写失败测试"},
		{Cell{Kind: "agent", ReviewOf: "dev"}, "只读审阅", "先写失败测试"},
		{Cell{Kind: "agent"}, "先写失败测试", "只读审阅"},
	} {
		got := roleGuidance(string(data), &tc.c)
		if !strings.Contains(got, tc.want) || strings.Contains(got, tc.omit) || !strings.Contains(got, "验收标准") {
			t.Fatal(got)
		}
		if roleGuidance("自定义内容", &tc.c) != "自定义内容" {
			t.Fatal("lost custom rules")
		}
	}
}

func TestShellDispatch(t *testing.T) {
	for shell, flag := range map[string]string{"cmd.exe": "/c", "CMD": "/c", "/bin/bash": "-c"} {
		a := shellCommand(shell, "echo ok").Args
		if a[len(a)-2] != flag || a[len(a)-1] != "echo ok" {
			t.Fatal(a)
		}
	}
}

// 项目路径含空格，CLI 参数数组要原样保留。
func TestNativeExecutableSpace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cli program")
	if err := os.WriteFile(path, []byte(""), 0700); err != nil {
		t.Fatal(err)
	}
	c, err := cliProcess("not-a-shell", path+" exec", []string{"--tag", "a b"}, "")
	if err != nil || len(c.Args) != 4 || c.Args[0] != path || c.Args[1] != "exec" || c.Args[3] != "a b" {
		t.Fatal(c, err)
	}
}
