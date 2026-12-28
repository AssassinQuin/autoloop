package main

// 终审 Important 三条的回归测试：
// I1 admit 在主循环每轮开头都跑（不是只在启动时）；
// I2 结果 JSON 带 is_error:true = 基础设施故障（不烧格子重试）；
// I4 validate 用 cfg.agent.cmd 真跑探测（与 run 同一条命令路）。
import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdmitRunsEveryLoopIteration(t *testing.T) {
	bin := buildDriver(t)
	dir := t.TempDir()
	workdir := filepath.Join(dir, "workdir")
	if err := os.MkdirAll(workdir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "autoloop.json")
	// 守护脚本：每次调用计数 +1，恒放行
	counter := filepath.Join(dir, "count")
	gate := filepath.Join(dir, "gate.sh")
	gateBody := "#!/bin/sh\nn=0; [ -f " + counter + " ] && n=$(cat " + counter + "); n=$((n+1)); echo $n > " + counter + "; exit 0\n"
	if err := os.WriteFile(gate, []byte(gateBody), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rules.md"), []byte("规则。"), 0o644); err != nil {
		t.Fatal(err)
	}
	binding := filepath.Join(dir, "binding.md")
	if err := os.WriteFile(binding, []byte("绑定。"), 0o644); err != nil {
		t.Fatal(err)
	}
	fake := filepath.Join(dir, "fake-claude")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho '{\"type\":\"result\",\"result\":\"ok\"}'\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := `{"workdir":` + q(workdir) + `,"binding":` + q(binding) + `,"shell":"/bin/sh","min_window":2,
	  "admit":{"cmd":` + q(gate) + `,"interval_sec":1,"max_wait_sec":5},
	  "agent":{"cmd":` + q(fake) + `,"permission_mode":"auto","max_turns":3}}`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	writeQueue(t, workdir, []*Cell{
		{ID: "x", Kind: "run", Cmd: "true", Verify: "true", Status: "pending"},
		{ID: "y", Kind: "run", Cmd: "true", Verify: "true", Status: "pending"},
	})
	if code := runDriverEnv(t, bin, cfgPath, nil); code != 0 {
		t.Fatalf("exit %d", code)
	}
	data, err := os.ReadFile(counter)
	if err != nil {
		t.Fatalf("guard never ran: %v", err)
	}
	n := strings.TrimSpace(string(data))
	if n == "" || n == "1" {
		t.Fatalf("admit must run at the top of every loop iteration, ran %s time(s)", n)
	}
}

func q(s string) string { return "\"" + s + "\"" }

func TestAgentIsErrorIsInfra(t *testing.T) {
	// Review I2：结果带 is_error:true（API/登录态故障）= 基础设施故障，不是格子红
	cfg, selfExe := fakeEnv(t, "{\"type\":\"result\",\"is_error\":true,\"result\":\"api overloaded\"}\n", "0")
	normal, _, _, _, _ := RunAgentCell(context.Background(), cfg, agentCell(), 1, "", selfExe, nil)
	if normal {
		t.Fatal("is_error:true must not count as a normal end (it would burn cell retries)")
	}
}

func TestValidateProbesAgentCmd(t *testing.T) {
	// Review I4：validate 探测的必须与 run 同一条命令路（cfg.agent.cmd），不是另找的 claude
	bin := buildDriver(t)
	cfgPath, _, _ := e2eEnv(t, "")
	code, out := cliRun(t, bin, "-c", cfgPath, "validate")
	if code != 0 {
		t.Fatalf("validate should pass: %d: %s", code, out)
	}
	if !strings.Contains(out, "agent cmd") {
		t.Fatalf("validate should probe via cfg.agent.cmd and say so: %s", out)
	}
}
