// 二进制热换检测（提示档）的测试。
package main

import (
	"os"
	"path/filepath"
	"testing"
)

// 测什么：格边界检测磁盘二进制被换 → 播报一次且只一次；换回/再换的行为。
// 输入：临时文件当 exePath，依次不改/改/不改/再改内容。
// 期望：未换不播；换后恰好播一次；同一份新文件不重复播；再换再播。
func TestBinarySwapAnnounceOnce(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "autoloop")
	os.WriteFile(exe, []byte("aaa"), 0o755)
	r := testRunner(t)
	r.exePath = exe
	r.exeID = exeIdentity(exe)
	calls := 0
	r.logf = func(string, ...any) { calls++ }

	r.checkBinarySwap()
	if calls != 0 {
		t.Fatalf("unchanged binary must not announce, got %d", calls)
	}
	os.WriteFile(exe, []byte("new-code"), 0o755)
	r.checkBinarySwap()
	if calls != 1 {
		t.Fatalf("swapped binary must announce once, got %d", calls)
	}
	r.checkBinarySwap()
	if calls != 1 {
		t.Fatalf("same new file must not re-announce, got %d", calls)
	}
	os.WriteFile(exe, []byte("newer-code"), 0o755)
	r.checkBinarySwap()
	if calls != 2 {
		t.Fatalf("another swap must announce again, got %d", calls)
	}
}
