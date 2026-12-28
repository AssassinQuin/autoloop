package main

// 状态存储的行为测试：queue.json 往返与坏文件、锁的收编与互斥、journal 追加、日志文件首尾行。
import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func cellFixture() *Cell {
	return &Cell{
		ID: "c1", Kind: "run", Title: "采样一轮",
		Cmd: "bash sample.sh", Brief: "", Verify: "bash check.sh",
		TimeoutSec: 3600, StopIf: "bash stopcheck.sh",
		Status: "pending", Retries: 1, Note: "ok",
		History: []string{"2026-12-28T00:00:00Z pass"},
	}
}

func TestLoadQueueCorrupt(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "queue.json")
	// 坏 JSON：某行中间截断
	if err := os.WriteFile(bad, []byte("{\"cells\": [{\"id\": \"c1\", \"ki"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := LoadQueue(bad)
	if err == nil {
		t.Fatal("truncated queue.json should error")
	}
	if !strings.Contains(err.Error(), "line") {
		t.Fatalf("error should carry a line number: %v", err)
	}
	if !strings.Contains(err.Error(), "\"ki") {
		t.Fatalf("error should quote the offending fragment: %v", err)
	}
	// 不是对象而是数组
	if err := os.WriteFile(bad, []byte("[1,2]"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadQueue(bad); err == nil || !strings.Contains(err.Error(), "object") {
		t.Fatalf("non-object queue.json should error naming object: %v", err)
	}
}

func TestLoadQueueCellValidation(t *testing.T) {
	// 盘上队列的格子完整性：run 格缺验证命令时 shell -c '' 退出 0，完成判定空转——
	// queue add 的入口校验挡不住手工编辑的文件，装载时同一口径再拦一次。
	dir := t.TempDir()
	p := filepath.Join(dir, "queue.json")
	load := func(body string) error {
		t.Helper()
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := LoadQueue(p)
		return err
	}
	err := load(`{"cells":[{"id":"r1","kind":"run","cmd":"echo hi","status":"pending"}]}`)
	if err == nil || !strings.Contains(err.Error(), "r1") || !strings.Contains(err.Error(), "verify") {
		t.Fatalf("run cell without verify must be rejected naming cell and verify: %v", err)
	}
	err = load(`{"cells":[{"id":"r2","kind":"run","verify":"true","status":"pending"}]}`)
	if err == nil || !strings.Contains(err.Error(), "r2") || !strings.Contains(err.Error(), "cmd") {
		t.Fatalf("run cell without cmd must be rejected naming cell and cmd: %v", err)
	}
	err = load(`{"cells":[{"id":"x1","kind":"mystery","verify":"true","status":"pending"}]}`)
	if err == nil || !strings.Contains(err.Error(), "x1") || !strings.Contains(err.Error(), "mystery") {
		t.Fatalf("unknown kind must be rejected naming cell and kind: %v", err)
	}
	err = load(`{"cells":[{"id":"r3","kind":"run","status":"pending"},{"id":"x2","kind":"nope","status":"pending"}]}`)
	if err == nil || !strings.Contains(err.Error(), "r3") || !strings.Contains(err.Error(), "x2") {
		t.Fatalf("problems must accumulate into one error: %v", err)
	}
	// 合法队列不受影响：refill 验证可空（判据在驱动器），齐件的 run 格照常装载
	if err := load(`{"cells":[{"id":"rf","kind":"refill","brief":"补","status":"pending"},{"id":"ok1","kind":"run","cmd":"echo","verify":"true","status":"pending"}]}`); err != nil {
		t.Fatalf("valid queue must load: %v", err)
	}
}

func TestQueueRoundTrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "queue.json")
	q := &Queue{Cells: []*Cell{cellFixture()}, Attempts: 7}
	if err := q.Save(p); err != nil {
		t.Fatal(err)
	}
	got, err := LoadQueue(p)
	if err != nil {
		t.Fatal(err)
	}
	if got.Attempts != 7 || len(got.Cells) != 1 {
		t.Fatalf("roundtrip broken: attempts=%d cells=%d", got.Attempts, len(got.Cells))
	}
	c := got.Cells[0]
	if c.ID != "c1" || c.Kind != "run" || c.Title != "采样一轮" || c.Cmd != "bash sample.sh" ||
		c.Verify != "bash check.sh" || c.TimeoutSec != 3600 || c.StopIf != "bash stopcheck.sh" ||
		c.Status != "pending" || c.Retries != 1 || c.Note != "ok" || len(c.History) != 1 ||
		c.History[0] != "2026-12-28T00:00:00Z pass" {
		t.Fatalf("cell fields not equal after roundtrip: %+v", c)
	}
}

func TestQueueEnumRoundTrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "queue.json")
	for _, kind := range []string{"run", "agent", "refill"} {
		for _, status := range []string{"pending", "running", "done", "red", "blocked"} {
			// run 格补上 cmd/verify——这里测的是枚举往返，格子要过装载完整性校验
			q := &Queue{Cells: []*Cell{{ID: "x", Kind: kind, Status: status, Cmd: "echo", Verify: "true", Brief: "b"}}}
			if err := q.Save(p); err != nil {
				t.Fatalf("kind=%s status=%s save: %v", kind, status, err)
			}
			got, err := LoadQueue(p)
			if err != nil {
				t.Fatalf("kind=%s status=%s load: %v", kind, status, err)
			}
			if got.Cells[0].Kind != kind || got.Cells[0].Status != status {
				t.Fatalf("enum not preserved: %+v", got.Cells[0])
			}
		}
	}
}

func TestAcquireLock(t *testing.T) {
	dir := t.TempDir()
	// 活 pid（自己）：第二个实例必须被拒
	release, err := AcquireLock(dir)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	_, err = AcquireLock(dir)
	if err == nil || !strings.Contains(err.Error(), "another run is active") {
		t.Fatalf("second acquire should be refused: %v", err)
	}
	release()
	// 锁文件里是死 pid：收编
	dead := filepath.Join(dir, "RUN.lock")
	if err := os.WriteFile(dead, []byte(`{"pid": 99999999, "started": "2026-01-01T00:00:00Z"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	rel3, err := AcquireLock(dir)
	if err != nil {
		t.Fatalf("stale lock should be adopted: %v", err)
	}
	rel3()
	// release 后锁文件被清掉
	if _, err := os.Stat(dead); !os.IsNotExist(err) {
		t.Fatalf("release should remove the lock file: %v", err)
	}
}

func TestAppendJournal(t *testing.T) {
	dir := t.TempDir()
	exit := 0
	entries := []JournalEntry{
		{Ts: "2026-12-28T01:00:00Z", Cell: "c1", Attempt: 1, Kind: "pass", Exit: &exit, Note: "verify ok"},
		{Ts: "2026-12-28T01:05:00Z", Cell: "c1", Attempt: 2, Kind: "cell-red", Note: "verify exit 3"},
		{Ts: "2026-12-28T01:10:00Z", Cell: "c2", Attempt: 1, Kind: "infra", Note: "no result json"},
	}
	for _, e := range entries {
		if err := AppendJournal(dir, e); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "journal.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("want 3 journal lines, got %d", len(lines))
	}
	for i, ln := range lines {
		var got JournalEntry
		if err := json.Unmarshal([]byte(ln), &got); err != nil {
			t.Fatalf("line %d not valid json: %v", i, err)
		}
		if got.Kind != entries[i].Kind || got.Cell != entries[i].Cell {
			t.Fatalf("line %d fields broken: %+v", i, got)
		}
	}
}

func TestWriteLog(t *testing.T) {
	dir := t.TempDir()
	p, err := WriteLog(dir, "c1", 2, "cmd: bash sample.sh", []byte("step 1 ok\nstep 2 ok\n"),
		func() *int { e := 0; return &e }(), 125*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p, "logs"+string(os.PathSeparator)) || !strings.Contains(filepath.Base(p), "c1-a2") {
		t.Fatalf("log path shape wrong: %s", p)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if lines[0] != "cmd: bash sample.sh" {
		t.Fatalf("first line should be the header: %q", lines[0])
	}
	last := lines[len(lines)-1]
	if !strings.Contains(last, "exit=0") || !strings.Contains(last, "duration=125s") {
		t.Fatalf("last line should carry exit and duration: %q", last)
	}
}
