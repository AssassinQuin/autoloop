package main

// LoadConfig 的行为测试：合法最小配置、逐字段缺失、权限模式白名单、
// 未知键、数值边界、admit 半缺、多错一次全列。
import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeCfg 是测试辅助：把 JSON 写进临时文件返回路径。
func writeCfg(t *testing.T, body string) string {
	t.Helper()
	p := testConfigPath(t, t.TempDir())
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

const minimalCfg = `{
  "workdir": ".autoloop/state/wd",
  "binding": "binding.md",
  "shell": "/bin/bash",
  "agent": {"cmd": "claude -p", "permission_mode": "auto"}
}`

func TestLoadConfigValid(t *testing.T) {
	cfgPath := writeCfg(t, minimalCfg)
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("minimal config rejected: %v", err)
	}
	dir := projectRoot(cfgPath)
	// 相对路径以配置文件所在目录为基准——从任何目录调用都指向同一份状态
	if cfg.Workdir != filepath.Join(dir, ".autoloop", "state", "wd") || cfg.Binding != filepath.Join(dir, "binding.md") || cfg.Shell != "/bin/bash" {
		t.Fatalf("string fields roundtrip broken: %+v", cfg)
	}
	if cfg.Agent.Cmd != "claude -p" || cfg.Agent.PermissionMode != "auto" {
		t.Fatalf("agent fields roundtrip broken: %+v", cfg.Agent)
	}
	// 缺省值（台账 Task2 裁决）：min_window 0 / max_retries 3 / max_turns 200 / max_attempts 1000
	if cfg.MinWindow != 0 || cfg.MaxRetries != 3 || cfg.Agent.MaxTurns != 200 || cfg.MaxAttempts != 1000 {
		t.Fatalf("defaults wrong: %+v", cfg)
	}
	if cfg.Admit != nil {
		t.Fatalf("admit should be nil when absent, got %+v", cfg.Admit)
	}
}

func TestLoadConfigMissingFields(t *testing.T) {
	cases := map[string]string{
		"workdir":    `{"binding":"b","shell":"/bin/bash","agent":{"cmd":"c","permission_mode":"auto"}}`,
		"binding":    `{"workdir":".autoloop/state/w","shell":"/bin/bash","agent":{"cmd":"c","permission_mode":"auto"}}`,
		"shell":      `{"workdir":".autoloop/state/w","binding":"b","agent":{"cmd":"c","permission_mode":"auto"}}`,
		"cmd":        `{"workdir":".autoloop/state/w","binding":"b","shell":"/bin/bash","agent":{"permission_mode":"auto"}}`,
		"permission": `{"workdir":".autoloop/state/w","binding":"b","shell":"/bin/bash","agent":{"cmd":"c"}}`,
	}
	for name, body := range cases {
		_, err := LoadConfig(writeCfg(t, body))
		if err == nil {
			t.Fatalf("missing %s: expected error, got nil", name)
		}
	}
	// 每条错误里要点名字段本身
	_, err := LoadConfig(writeCfg(t, cases["workdir"]))
	if !strings.Contains(err.Error(), "workdir") {
		t.Fatalf("error should name workdir: %v", err)
	}
	_, err = LoadConfig(writeCfg(t, cases["permission"]))
	if !strings.Contains(err.Error(), "permission_mode") {
		t.Fatalf("error should name permission_mode: %v", err)
	}
}

func TestLoadConfigPermissionModeWhitelist(t *testing.T) {
	for _, mode := range []string{"auto", "acceptEdits", "dontAsk", "bypassPermissions"} {
		body := strings.Replace(minimalCfg, `"auto"`, `"`+mode+`"`, 1)
		if _, err := LoadConfig(writeCfg(t, body)); err != nil {
			t.Fatalf("mode %s should be accepted: %v", mode, err)
		}
	}
	for _, mode := range []string{"default", "manual", "plan"} {
		body := strings.Replace(minimalCfg, `"auto"`, `"`+mode+`"`, 1)
		_, err := LoadConfig(writeCfg(t, body))
		if err == nil || !strings.Contains(err.Error(), "permission_mode") {
			t.Fatalf("mode %s should be rejected naming permission_mode: %v", mode, err)
		}
	}
}

func TestLoadConfigUnknownKey(t *testing.T) {
	body := strings.Replace(minimalCfg, `"workdir"`, `"max_window": 3, "workdir"`, 1)
	_, err := LoadConfig(writeCfg(t, body))
	if err == nil || !strings.Contains(err.Error(), "max_window") || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("unknown key should be reported: %v", err)
	}
}

func TestLoadConfigNestedUnknownKey(t *testing.T) {
	// 嵌套对象拼错的键同样要报：agent.max_turms 静默丢失会让预算闸悄悄失效
	agentTypo := strings.Replace(minimalCfg, `"cmd": "claude -p"`, `"cmd": "claude -p", "max_turms": 9`, 1)
	_, err := LoadConfig(writeCfg(t, agentTypo))
	if err == nil || !strings.Contains(err.Error(), "agent") || !strings.Contains(err.Error(), "max_turms") || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("agent nested unknown key should be reported: %v", err)
	}
	admitTypo := `{"workdir":".autoloop/state/w","binding":"b","shell":"/bin/bash","agent":{"cmd":"c","permission_mode":"auto"},"admit":{"cmd":"x","interval_sec":1,"max_wait_sec":2,"intervalsec":3}}`
	_, err = LoadConfig(writeCfg(t, admitTypo))
	if err == nil || !strings.Contains(err.Error(), "admit") || !strings.Contains(err.Error(), "intervalsec") {
		t.Fatalf("admit nested unknown key should be reported: %v", err)
	}
}

func TestLoadConfigBounds(t *testing.T) {
	cases := map[string]string{
		"min_window":   strings.Replace(minimalCfg, `"workdir"`, `"min_window": 1, "workdir"`, 1),
		"max_attempts": strings.Replace(minimalCfg, `"workdir"`, `"max_attempts": 0, "workdir"`, 1),
		"max_retries":  strings.Replace(minimalCfg, `"workdir"`, `"max_retries": -1, "workdir"`, 1),
		"max_turns":    `{"workdir":".autoloop/state/w","binding":"b","shell":"/bin/bash","agent":{"cmd":"c","permission_mode":"auto","max_turns":0}}`,
	}
	for name, body := range cases {
		_, err := LoadConfig(writeCfg(t, body))
		if err == nil {
			t.Fatalf("%s below bound: expected error", name)
		}
	}
}

func TestLoadConfigAdmit(t *testing.T) {
	partial := strings.Replace(minimalCfg, `"workdir"`, `"admit": {"cmd": "echo load"}, "workdir"`, 1)
	_, err := LoadConfig(writeCfg(t, partial))
	if err == nil || !strings.Contains(err.Error(), "admit") {
		t.Fatalf("partial admit should be rejected naming admit: %v", err)
	}
	full := strings.Replace(minimalCfg, `"workdir"`, `"admit": {"cmd": "echo load", "interval_sec": 120, "max_wait_sec": 1800}, "workdir"`, 1)
	cfg, err := LoadConfig(writeCfg(t, full))
	if err != nil {
		t.Fatalf("full admit rejected: %v", err)
	}
	if cfg.Admit == nil || cfg.Admit.IntervalSec != 120 || cfg.Admit.MaxWaitSec != 1800 {
		t.Fatalf("admit roundtrip broken: %+v", cfg.Admit)
	}
}

func TestLoadConfigAllErrorsAtOnce(t *testing.T) {
	// 六处坏配置一次给出，错误输出必须全部点名，不逢错即停
	body := `{
	  "binding": "b",
	  "agent": {"permission_mode": "default", "max_turns": 0},
	  "admit": {"cmd": "x"},
	  "max_window": 9,
	  "min_window": 1
	}`
	_, err := LoadConfig(writeCfg(t, body))
	if err == nil {
		t.Fatal("expected errors")
	}
	msg := err.Error()
	for _, want := range []string{"workdir", "shell", "agent.cmd", "permission_mode", "max_window", "min_window", "admit"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error output missing %q:\n%s", want, msg)
		}
	}
}

func TestLoadConfigFileError(t *testing.T) {
	if _, err := LoadConfig(filepath.Join(t.TempDir(), "nope.json")); err == nil {
		t.Fatal("missing file should error")
	}
}
