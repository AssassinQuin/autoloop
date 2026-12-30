package main

import (
	"os"
	"path/filepath"
	"testing"
)

// 清单解析｜稳定版、预发布版与无效输入｜保留原版本或拒绝构建。
func TestVersion(t *testing.T) {
	for input, want := range map[string]string{
		`{"version":"0.7.0"}`:          "0.7.0",
		`{"version":"1.2.3-rc.1+abc"}`: "1.2.3-rc.1+abc",
		`{}`:                           "", `{"version":`: "", `{"version":"1.2.3 -X bad"}`: "",
	} {
		got, err := version([]byte(input))
		if got != want || (err != nil) != (want == "") {
			t.Errorf("%s: got %q, %v", input, got, err)
		}
	}
}

// 发布进位覆盖旧版迁移、两级进位及主版本超过 5 的情况。
func TestNextVersion(t *testing.T) {
	for current, want := range map[string]string{
		"0.10.0": "1.0.0", "1.0.0": "1.0.1", "1.0.5": "1.1.0", "1.5.5": "2.0.0",
		"5.5.5": "6.0.0", "9.5.5": "10.0.0", "99999999999999999999.5.5": "100000000000000000000.0.0",
		"1.6.0": "", "1.0.6": "", "01.1.2": "", "1.2.3-rc.1": "", "1.2.3+dev": "", "1.0": "", "": ""} {
		got, err := nextVersion(current)
		if got != want || (err != nil) != (want == "") {
			t.Errorf("%q => %q, %v; want %q", current, got, err, want)
		}
	}
}

func TestBump(t *testing.T) {
	dir := t.TempDir()
	plugin, release := filepath.Join(dir, "plugin.json"), filepath.Join(dir, "release.json")
	for _, p := range []string{plugin, release} {
		if err := os.WriteFile(p, []byte(`{"name":"demo","version": "1.0.5","description":"1.0.5"}`), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := bump(plugin, release); err != nil || got != "1.1.0" {
		t.Fatal(got, err)
	}
	if _, err := bump(plugin, release); err == nil {
		t.Fatal("double bump")
	}
	data, err := os.ReadFile(plugin)
	if err != nil || string(data) != `{"name":"demo","version": "1.1.0","description":"1.0.5"}` {
		t.Fatal(string(data), err)
	}
}
