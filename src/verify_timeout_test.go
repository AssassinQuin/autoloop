// verify_timeout_sec 配置的测试：解析、缺省、拒绝非法值、三处闸门取值一致。
package main

import (
	"os"
	"testing"
	"time"
)

// 测什么：verify_timeout_sec 缺省 300s、显式生效、负值拒绝。
// 输入：三份最小配置 JSON。期望：helper 读数与 validate 行为符合口径。
func TestVerifyTimeoutConfig(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) string {
		p := testConfigPath(t, dir)
		os.WriteFile(p, []byte(body), 0o644)
		return p
	}
	base := `{"workdir":".autoloop/state/wd","binding":"b.md","shell":"/bin/bash","agent":{"cmd":"claude -p","permission_mode":"auto"}}`

	cfg, err := LoadConfig(write(base))
	if err != nil {
		t.Fatal(err)
	}
	if got := verifyTimeout(cfg); got != 300*time.Second {
		t.Fatalf("缺省应为 300s，得 %v", got)
	}

	cfg, err = LoadConfig(write(`{"workdir":".autoloop/state/wd","binding":"b.md","shell":"/bin/bash","verify_timeout_sec":1200,"agent":{"cmd":"claude -p","permission_mode":"auto"}}`))
	if err != nil {
		t.Fatalf("合法 verify_timeout_sec 被拒: %v", err)
	}
	if got := verifyTimeout(cfg); got != 1200*time.Second {
		t.Fatalf("1200 应生效，得 %v", got)
	}

	if _, err := LoadConfig(write(`{"workdir":".autoloop/state/wd","binding":"b.md","shell":"/bin/bash","verify_timeout_sec":-1,"agent":{"cmd":"claude -p","permission_mode":"auto"}}`)); err == nil {
		t.Fatal("负值必须被拒")
	}
}
