// 本机时间戳契约：所有 autoloop 自己写入日志文件的行都带本机时间——
// driver.log 行前缀 2006-01-02 15:04:05；JSONL/锁/STOP 时间值带本机偏移的 RFC3339。
package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var (
	reLineStamp = regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2} `)
	reStamp     = regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$`)
	// 本机时区是 UTC 时，本机偏移写作 Z——两种都收（TZ=UTC 的机器/CI 上不挂）
	reOffsetStamp = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:Z|[+-]\d{2}:\d{2})$`)
)

// driver.log 的每一行都过 stampLog——前缀必须是本机时间的 2006-01-02 15:04:05。
func TestStampLogPrefix(t *testing.T) {
	got := stampLog("cell %s attempt %d", "c1", 2)
	if !reLineStamp.MatchString(got) {
		t.Fatalf("log line should start with local timestamp 2006-01-02 15:04:05, got %q", got)
	}
	if !strings.HasSuffix(got, "cell c1 attempt 2") {
		t.Fatalf("message text must survive stamping, got %q", got)
	}
}

// journal.jsonl 的 ts 字段：带本机偏移的 RFC3339（本机时区是 UTC 时偏移写作 Z）。
func TestJournalTsLocalOffset(t *testing.T) {
	dir := t.TempDir()
	if err := AppendJournal(dir, JournalEntry{Cell: "c1", Attempt: 1, Kind: "pass"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "journal.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var e JournalEntry
	if err := json.Unmarshal(data[:len(data)-1], &e); err != nil {
		t.Fatal(err)
	}
	if !reOffsetStamp.MatchString(e.Ts) {
		t.Fatalf("journal ts should be RFC3339 with local offset, got %q", e.Ts)
	}
}

// RUN.lock 的 started：给 status 面板读，同样带本机偏移。
func TestLockStartedLocalOffset(t *testing.T) {
	dir := t.TempDir()
	release, err := AcquireLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	data, err := os.ReadFile(filepath.Join(dir, "RUN.lock"))
	if err != nil {
		t.Fatal(err)
	}
	var l struct {
		Started string `json:"started"`
	}
	if err := json.Unmarshal(data, &l); err != nil {
		t.Fatal(err)
	}
	if !reOffsetStamp.MatchString(l.Started) {
		t.Fatalf("lock started should be RFC3339 with local offset, got %q", l.Started)
	}
}

// 每格日志：文件名用本机时间；内容第二行 # started=…；尾行带 finished=…，全是本机时间。
func TestWriteLogLocalTimestamps(t *testing.T) {
	dir := t.TempDir()
	exit := 0
	p, err := WriteLog(dir, "c1", 2, "cmd: bash sample.sh", []byte("step 1\n"),
		&exit, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Base(p)
	nameTs := strings.SplitN(base, "-", 3)
	if len(nameTs) < 3 {
		t.Fatalf("log filename should start with a timestamp, got %q", base)
	}
	if _, err := time.Parse("20060102-150405", nameTs[0]+"-"+nameTs[1]); err != nil {
		t.Fatalf("log filename timestamp should parse as 20060102-150405: %q (%v)", base, err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if lines[0] != "cmd: bash sample.sh" {
		t.Fatalf("first line stays the header, got %q", lines[0])
	}
	if !strings.HasPrefix(lines[1], "# started=") ||
		!reStamp.MatchString(strings.TrimPrefix(lines[1], "# started=")) {
		t.Fatalf("second line should carry local started stamp, got %q", lines[1])
	}
	last := lines[len(lines)-1]
	idx := strings.Index(last, "finished=")
	if idx < 0 || !reStamp.MatchString(last[idx+len("finished="):]) {
		t.Fatalf("last line should carry local finished stamp, got %q", last)
	}
}
