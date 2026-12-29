package main

import (
	"os"
	"path/filepath"
	"testing"
)

// 发布替换｜已打开旧驱动文件时换版｜旧句柄继续读原版本，新进程读新版本。
func TestPublishReplacesFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bin", "driver")
	if err := publish(p, []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := publish(p, []byte("new"), 0755); err != nil {
		t.Fatal(err)
	}
	old := make([]byte, 3)
	if _, err := f.Read(old); err != nil || string(old) != "old" {
		t.Fatal(err, string(old))
	}
	if b, err := os.ReadFile(p); err != nil || string(b) != "new" {
		t.Fatal(err, string(b))
	}
}
