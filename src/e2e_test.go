package main

// 端到端四情形（假模型）：A 三格正常完成；B 一格红到拦停；C 连续基础设施故障停机；
// D 运行中杀掉驱动器后重启续跑。跑的是编译好的自身二进制 + 真文件断言。
import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// buildDriver 编译驱动器自身，返回二进制路径。
// 并把 rules.md 落到与真实安装布局一致的位置（bin 的上一级）——
// 驱动器按「可执行文件旁上一级」找规则文件（台账 Task6 裁决）。
func buildDriver(t *testing.T) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "bin", "autoloop")
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-o", out, ".")
	cmd.Dir = "."
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build driver: %v\n%s", err, b)
	}
	rules := filepath.Join(filepath.Dir(out), "..", "rules.md")
	if err := os.WriteFile(rules, []byte("规则：端到端测试规则。"), 0o644); err != nil {
		t.Fatal(err)
	}
	return out
}

// e2eEnv 搭一套端到端环境：配置、规则、绑定、假 claude（exit 0 带结果），
// 返回配置路径与 workdir。
func e2eEnv(t *testing.T, extraCfg string) (cfgPath, workdir, selfDir string) {
	t.Helper()
	dir := t.TempDir()
	workdir = filepath.Join(dir, "workdir")
	if err := os.MkdirAll(workdir, 0o755); err != nil {
		t.Fatal(err)
	}
	fake := filepath.Join(dir, "fake-claude")
	body := "#!/bin/sh\ncat >/dev/null\necho '{\"type\":\"result\",\"result\":\"session ok\"}'\nexit 0\n"
	if err := os.WriteFile(fake, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rules.md"), []byte("规则：测试规则。"), 0o644); err != nil {
		t.Fatal(err)
	}
	binding := filepath.Join(dir, "binding.md")
	if err := os.WriteFile(binding, []byte("绑定：测试绑定。"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf(`{
  "workdir": %q, "binding": %q, "shell": "/bin/sh",
  "agent": {"cmd": %q, "permission_mode": "auto", "max_turns": 3}%s
}`, workdir, binding, fake, extraCfg)
	cfgPath = filepath.Join(dir, "autoloop.json")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	return cfgPath, workdir, dir
}

// runDriver 跑驱动器到结束（前台，驱动器自己会退出）。
func runDriver(t *testing.T, bin, cfgPath string) int {
	t.Helper()
	cmd := exec.Command(bin, "-c", cfgPath, "run")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			t.Logf("driver output:\n%s", out.String())
			return ee.ExitCode()
		}
		t.Fatalf("driver run: %v", err)
	}
	return 0
}

// writeQueue 直接落一份队列文件（驱动器会捡起现成的）。
func writeQueue(t *testing.T, workdir string, cells []*Cell) {
	t.Helper()
	q := &Queue{Cells: cells}
	if err := q.Save(filepath.Join(workdir, "queue.json")); err != nil {
		t.Fatal(err)
	}
}

func readQueue(t *testing.T, workdir string) *Queue {
	t.Helper()
	q, err := LoadQueue(filepath.Join(workdir, "queue.json"))
	if err != nil {
		t.Fatalf("load queue after run: %v", err)
	}
	return q
}

func journalCounts(t *testing.T, workdir string) map[string]int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(workdir, "journal.jsonl"))
	if err != nil {
		return map[string]int{}
	}
	counts := map[string]int{}
	for _, ln := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var e JournalEntry
		if json.Unmarshal([]byte(ln), &e) == nil {
			counts[e.Kind]++
		}
	}
	return counts
}

func TestE2EAThreeCellsComplete(t *testing.T) {
	bin := buildDriver(t)
	cfgPath, workdir, _ := e2eEnv(t, "")
	writeQueue(t, workdir, []*Cell{
		{ID: "r1", Kind: "run", Title: "一", Cmd: "echo one", Verify: "true", Status: "pending"},
		{ID: "r2", Kind: "run", Title: "二", Cmd: "echo two", Verify: "true", Status: "pending"},
		{ID: "r3", Kind: "run", Title: "三", Cmd: "echo three", Verify: "true", Status: "pending"},
	})
	code := runDriver(t, bin, cfgPath)
	if code != 0 {
		t.Fatalf("exit code %d", code)
	}
	q := readQueue(t, workdir)
	for _, c := range q.Cells {
		if c.Kind != "refill" && c.Status != "done" {
			t.Fatalf("cell %s not done: %s", c.ID, c.Status)
		}
	}
	counts := journalCounts(t, workdir)
	if counts["pass"] != 3 {
		t.Fatalf("want 3 pass journal lines, got %v", counts)
	}
	// 活格不足窗口线时补格会跑一次假会话然后 refill-miss（不算红）
	if counts["refill-miss"] != 1 {
		t.Fatalf("want 1 refill-miss, got %v", counts)
	}
}

func TestE2EBRedStops(t *testing.T) {
	bin := buildDriver(t)
	cfgPath, workdir, _ := e2eEnv(t, `, "max_retries": 2`)
	writeQueue(t, workdir, []*Cell{
		{ID: "bad", Kind: "run", Title: "恒败", Cmd: "exit 0", Verify: "exit 7", Status: "pending"},
	})
	code := runDriver(t, bin, cfgPath)
	if code != 0 {
		t.Fatalf("blocked stop should still exit 0 with attention file, got %d", code)
	}
	q := readQueue(t, workdir)
	if q.Cells[0].Status != "blocked" {
		t.Fatalf("cell should be blocked, got %s", q.Cells[0].Status)
	}
	if q.Attempts != 3 { // MaxRetries=2 → 第 3 次红触顶
		t.Fatalf("attempts should be 3, got %d", q.Attempts)
	}
	if _, err := os.Stat(filepath.Join(workdir, "NEEDS-ATTENTION.md")); err != nil {
		t.Fatalf("NEEDS-ATTENTION.md missing: %v", err)
	}
}

func TestE2ECInfraTwiceStops(t *testing.T) {
	dir := t.TempDir()
	workdir := filepath.Join(dir, "workdir")
	if err := os.MkdirAll(workdir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 必败假 claude：无输出 exit 1
	broken := filepath.Join(dir, "broken-claude")
	if err := os.WriteFile(broken, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin := buildDriver(t) // rules.md 由 buildDriver 落在二进制旁上一级
	binding := filepath.Join(dir, "binding.md")
	if err := os.WriteFile(binding, []byte("绑定。"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf(`{"workdir":%q,"binding":%q,"shell":"/bin/sh","agent":{"cmd":%q,"permission_mode":"auto","max_turns":3}}`,
		workdir, binding, broken)
	cfgPath := filepath.Join(dir, "autoloop.json")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	writeQueue(t, workdir, []*Cell{
		{ID: "ag", Kind: "agent", Title: "坏会话", Brief: "b", Verify: "", TimeoutSec: 20, Status: "pending"},
	})
	runDriver(t, bin, cfgPath)
	q := readQueue(t, workdir)
	if q.Cells[0].Status != "pending" {
		t.Fatalf("infra must not burn the cell: status=%s", q.Cells[0].Status)
	}
	if q.Cells[0].Retries != 0 {
		t.Fatalf("infra must not consume retries: %d", q.Cells[0].Retries)
	}
	if q.Attempts != 2 {
		t.Fatalf("two infra attempts then stop, got attempts=%d", q.Attempts)
	}
	if _, err := os.Stat(filepath.Join(workdir, "NEEDS-ATTENTION.md")); err != nil {
		t.Fatalf("NEEDS-ATTENTION.md missing: %v", err)
	}
}

func TestE2ERefillSessionAddsCells(t *testing.T) {
	// Review C1：补格会话经 queue add 写盘的格子，驱动器重读合并后必须保留
	bin := buildDriver(t)
	dir := t.TempDir()
	workdir := filepath.Join(dir, "workdir")
	if err := os.MkdirAll(workdir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "autoloop.json")
	fake := filepath.Join(dir, "fake-claude")
	// 补格会话：往队列里加一格真格子，然后正常结束
	body := "#!/bin/sh\n" +
		`echo "AUTOLOOP=[$AUTOLOOP] CFG=[$CFG]" >&2` + "\n" +
		`"$AUTOLOOP" -c "$CFG" queue add --kind run --cmd "true" --verify "true" --title "补上的格子" newcell-b >/dev/null` + "\n" +
		"echo '{\"type\":\"result\",\"result\":\"added\"}'\nexit 0\n"
	if err := os.WriteFile(fake, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rules.md"), []byte("规则。"), 0o644); err != nil {
		t.Fatal(err)
	}
	binding := filepath.Join(dir, "binding.md")
	if err := os.WriteFile(binding, []byte("绑定。"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf(`{"workdir":%q,"binding":%q,"shell":"/bin/sh","min_window":3,
	  "agent":{"cmd":%q,"permission_mode":"auto","max_turns":3}}`, workdir, binding, fake)
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	writeQueue(t, workdir, []*Cell{
		{ID: "a", Kind: "run", Cmd: "true", Verify: "true", Status: "pending"},
		{ID: "b", Kind: "run", Cmd: "true", Verify: "true", Status: "pending"},
	})
	code := runDriverEnv(t, bin, cfgPath, map[string]string{
		"AUTOLOOP": bin, "CFG": cfgPath,
	})
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	q := readQueue(t, workdir)
	var newcell *Cell
	var refillDone bool
	for _, c := range q.Cells {
		if c.ID == "newcell-b" {
			newcell = c
		}
		if c.Kind == "refill" && c.Status == "done" {
			refillDone = true
		}
	}
	if newcell == nil {
		for _, c := range q.Cells {
			t.Logf("cell %s [%s] %s", c.ID, c.Kind, c.Status)
		}
		data, _ := os.ReadFile(filepath.Join(workdir, "journal.jsonl"))
		t.Logf("journal:\n%s", string(data))
		if ents, _ := os.ReadDir(filepath.Join(workdir, "logs")); len(ents) > 0 {
			for _, en := range ents {
				if strings.Contains(en.Name(), "refill") {
					b, _ := os.ReadFile(filepath.Join(workdir, "logs", en.Name()))
					t.Logf("refill log %s:\n%s", en.Name(), string(b))
				}
			}
		}
		t.Fatalf("refill session added a cell but it was lost (overwritten by in-memory queue): %+v", q.Cells)
	}
	if newcell.Status != "done" {
		t.Fatalf("added cell should have run to done, got %s", newcell.Status)
	}
	if !refillDone {
		t.Fatal("refill cell should be done")
	}
	if counts := journalCounts(t, workdir); counts["pass"] != 3 { // a、b、newcell-b
		t.Fatalf("want 3 pass, got %v", counts)
	}
}

// runDriverEnv 带额外环境变量跑驱动器（给假 claude 传 AUTOLOOP/CFG 这类路径）。
func runDriverEnv(t *testing.T, bin, cfgPath string, env map[string]string) int {
	t.Helper()
	cmd := exec.Command(bin, "-c", cfgPath, "run")
	extra := os.Environ()
	for k, v := range env {
		extra = append(extra, k+"="+v)
	}
	cmd.Env = extra
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			t.Logf("driver output:\n%s", out.String())
			return ee.ExitCode()
		}
		t.Fatalf("driver run: %v", err)
	}
	return 0
}

func TestE2EAgentSessionCwdIsProjectRoot(t *testing.T) {
	// Review C2：短会话的工作目录是配置文件所在目录（项目根），不是 workdir
	bin := buildDriver(t)
	dir := t.TempDir()
	workdir := filepath.Join(dir, "workdir")
	if err := os.MkdirAll(workdir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "autoloop.json")
	pwdOut := filepath.Join(dir, "pwd.txt")
	fake := filepath.Join(dir, "fake-claude")
	body := "#!/bin/sh\npwd > \"$PWD_OUT\"\necho '{\"type\":\"result\",\"result\":\"ok\"}'\nexit 0\n"
	if err := os.WriteFile(fake, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rules.md"), []byte("规则。"), 0o644); err != nil {
		t.Fatal(err)
	}
	binding := filepath.Join(dir, "binding.md")
	if err := os.WriteFile(binding, []byte("绑定。"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf(`{"workdir":%q,"binding":%q,"shell":"/bin/sh","min_window":2,
	  "agent":{"cmd":%q,"permission_mode":"auto","max_turns":3}}`, workdir, binding, fake)
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	writeQueue(t, workdir, []*Cell{
		{ID: "ag", Kind: "agent", Brief: "b", Verify: "", TimeoutSec: 20, Status: "pending"},
	})
	if code := runDriverEnv(t, bin, cfgPath, map[string]string{"PWD_OUT": pwdOut}); code != 0 {
		t.Fatalf("exit %d", code)
	}
	got, err := os.ReadFile(pwdOut)
	if err != nil {
		t.Fatalf("fake session never ran: %v", err)
	}
	if strings.TrimSpace(string(got)) != dir {
		t.Fatalf("session cwd should be the project root %q, got %q", dir, strings.TrimSpace(string(got)))
	}
}

func TestE2EDCrashAndResume(t *testing.T) {
	bin := buildDriver(t)
	cfgPath, workdir, _ := e2eEnv(t, "")
	writeQueue(t, workdir, []*Cell{
		{ID: "d1", Kind: "run", Title: "先", Cmd: "touch d1.done", Verify: "true", Status: "pending"},
		{ID: "d2", Kind: "run", Title: "后", Cmd: "sleep 5", Verify: "true", Status: "pending"},
	})
	cmd := exec.Command(bin, "-c", cfgPath, "run")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// 等 d1 完成、d2 在跑（queue.json 里 d2=running），然后杀驱动器
	deadline := time.Now().Add(30 * time.Second)
	killed := false
	for time.Now().Before(deadline) {
		q, err := LoadQueue(filepath.Join(workdir, "queue.json"))
		if err == nil {
			var d1, d2 *Cell
			for _, c := range q.Cells {
				switch c.ID {
				case "d1":
					d1 = c
				case "d2":
					d2 = c
				}
			}
			// 补格格可能插在队里，长度不固定——只认 d1 done + d2 running
			if d1 != nil && d2 != nil && d1.Status == "done" && d2.Status == "running" {
				_ = cmd.Process.Kill()
				killed = true
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !killed {
		_ = cmd.Process.Kill()
		t.Fatal("never saw d1 done + d2 running")
	}
	_, _ = cmd.Process.Wait()
	// 重启续跑：running 复位、Attempts 续计
	code := runDriver(t, bin, cfgPath)
	if code != 0 {
		t.Fatalf("resume exit %d", code)
	}
	q := readQueue(t, workdir)
	if q.Cells[0].Status != "done" || q.Cells[1].Status != "done" {
		t.Fatalf("both cells should be done after resume: %+v %+v", q.Cells[0].Status, q.Cells[1].Status)
	}
	if q.Attempts != 4 { // d1 + d2(被杀) + d2(重做) + refill
		t.Fatalf("attempts must continue across restart (want 4), got %d", q.Attempts)
	}
	counts := journalCounts(t, workdir)
	if counts["pass"] != 2 { // d1 + d2(续跑)；d2 被杀那次不产 pass
		t.Fatalf("want 2 pass across both runs, got %v", counts)
	}
}
