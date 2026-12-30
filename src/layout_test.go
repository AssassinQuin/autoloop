package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestHiddenLayout(t *testing.T) {
	root := t.TempDir()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	saved := cfgPath
	if err = os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	defer func() { cfgPath = saved; os.Chdir(old) }()
	root, _ = os.Getwd()
	if err = exec.Command("git", "init", "-q").Run(); err != nil {
		t.Fatal(err)
	}
	cfgPath = localConfig
	if cfgPath != localConfig {
		t.Fatal(cfgPath)
	}
	if err = cmdInit([]string{"--provider", "codex", "--verify", "go test ./..."}); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(cfgPath)
	if err != nil || cfg.Root != root || cfg.Workdir != filepath.Join(root, ".autoloop", "state", "autoloop.json.goal") {
		t.Fatalf("%+v %v", cfg, err)
	}
	if b, e := exec.Command("git", "status", "--porcelain", "--untracked-files=all").CombinedOutput(); e != nil || len(b) != 0 {
		t.Fatalf("%q %v", b, e)
	}
	if err = os.WriteFile("autoloop.json", []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = LoadConfig("autoloop.json"); err == nil {
		t.Fatal("old path accepted")
	}
	if err = os.Rename(localConfig, localConfig+".saved"); err != nil {
		t.Fatal(err)
	}
	if err = cmdInit(nil); err == nil {
		t.Fatal("initialized over legacy queue")
	}
}

func testConfigPath(t *testing.T, root string) string {
	t.Helper()
	p := filepath.Join(root, localConfig)
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		t.Fatal(e)
	}
	return p
}

func TestRejectOldState(t *testing.T) {
	root := t.TempDir()
	path := testConfigPath(t, root)
	for _, s := range []string{"private/autoloop", "workdir", ".autoloop/state/../../other"} {
		if err := os.WriteFile(path, []byte(`{"workdir":"`+s+`","binding":"b","shell":"sh","agent":{"cmd":"c","permission_mode":"auto"}}`), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadConfig(path); err == nil {
			t.Fatal(s)
		}
	}
}
