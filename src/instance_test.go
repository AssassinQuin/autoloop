package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestProjectExclusive(t *testing.T) {
	root := t.TempDir()
	path := testConfigPath(t, root)
	cfg := Config{Root: root, Workdir: filepath.Join(root, ".autoloop", "state", "a")}
	var wins atomic.Int32
	var wait sync.WaitGroup
	done := make(chan struct{})
	var finished sync.WaitGroup
	for i := 0; i < 20; i++ {
		wait.Add(1)
		finished.Add(1)
		go func() {
			defer finished.Done()
			release, err := acquireInstance(cfg, path)
			wait.Done()
			if err == nil {
				wins.Add(1)
				<-done
				release()
			}
		}()
	}
	wait.Wait()
	close(done)
	finished.Wait()
	if wins.Load() != 1 {
		t.Fatal(wins.Load())
	}
	release, err := acquireInstance(cfg, path)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	other := t.TempDir()
	otherRelease, err := acquireInstance(Config{Root: other, Workdir: filepath.Join(other, ".autoloop", "state")}, testConfigPath(t, other))
	if err != nil {
		t.Fatal(err)
	}
	otherRelease()
}
func TestProjectConflict(t *testing.T) {
	bin := buildDriver(t)
	path, wd, root := e2eEnv(t, "")
	other := filepath.Join(root, ".autoloop", "state", "other")
	config := filepath.Join(filepath.Dir(path), "other.json")
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Workdir = other
	release, err := acquireInstance(cfg, config)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for _, args := range [][]string{{"run", "--supervised"}, {"stop"}, {"status"}} {
		code, out := cliRun(t, bin, append([]string{"-c", path}, args...)...)
		if !strings.Contains(out, "other.json") || args[0] == "run" && code != 3 || args[0] == "stop" && code == 0 || args[0] == "status" && code != 0 {
			t.Fatal(code, out)
		}
	}
	for _, p := range []string{"queue.json", "STOP", "RUN.lock"} {
		if _, err := os.Stat(filepath.Join(wd, p)); !os.IsNotExist(err) {
			t.Fatal(p)
		}
	}
}
func TestLegacyInstance(t *testing.T) {
	path, _, root := e2eEnv(t, "")
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(root, ".autoloop", "state", "legacy", "nested")
	unlock, err := AcquireLock(old)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if release, err := acquireInstance(cfg, path); err == nil {
		release()
		t.Fatal("legacy run ignored")
	} else if !strings.Contains(err.Error(), "legacy") {
		t.Fatal(err)
	}
}

func TestMixedProviderRecovery(t *testing.T) {
	bin := buildDriver(t)
	path, wd, root := e2eEnv(t, `,"preflight":["touch ran"],"agents":{"planner":{"provider":"codex","model":"model-a"},"audit":{"provider":"codex","sandbox":"read-only","model":"model-b"}}`)
	writeQueue(t, wd, []*Cell{{Kind: "agent", ID: "work", Agent: "audit", Model: "model-c", Brief: "review", Verify: "true", Status: "pending"}})
	queue := filepath.Join(wd, "queue.json")
	before, _ := os.ReadFile(queue)
	original, _ := os.ReadFile(path)
	for _, args := range [][]string{{"validate"}, {"review"}, {"run", "--supervised"}, {"preflight"}, {"queue", "rm", "work"}} {
		code, out := cliRun(t, bin, append([]string{"-c", path}, args...)...)
		if code == 0 || !strings.Contains(out, "agents.audit.provider=codex") || !strings.Contains(out, "agents.planner.provider=codex") || args[0] == "run" && (code != 3 || !strings.Contains(out, "AUTOLOOP_DECISION_REQUIRED")) {
			t.Fatal(code, out)
		}
	}
	for _, args := range [][]string{{"status"}, {"queue", "list"}, {"stop"}} {
		if code, out := cliRun(t, bin, append([]string{"-c", path}, args...)...); code != 0 {
			t.Fatal(code, out)
		}
	}
	after, _ := os.ReadFile(queue)
	config, _ := os.ReadFile(path)
	if string(before) != string(after) || string(original) != string(config) {
		t.Fatal("queue or config changed")
	}
	if _, err := os.Stat(filepath.Join(root, "ran")); !os.IsNotExist(err) {
		t.Fatal("ran preflight")
	}
}
func TestSingleBackendCommands(t *testing.T) {
	for _, cmd := range []string{"codex exec", "/opt/bin/codex exec", `"C:\Program Files\codex.exe" exec`} {
		if err := singleProvider(Config{Agent: AgentCfg{Provider: "claude", Cmd: cmd}}); err == nil {
			t.Fatal(cmd)
		}
	}
}
