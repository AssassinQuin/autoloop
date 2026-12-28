package main

// Review I5 的测试缺口补齐：空 queue.json 与 agent 格验证起不来两条路钉回归。
import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 空 queue.json 必须给出干净错误（带文件名），不许 panic 也不许静默当空队列。
func TestLoadQueueEmptyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue.json")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	q, err := LoadQueue(path)
	if err == nil {
		t.Fatal("empty queue.json should error, not silently load")
	}
	if q != nil {
		t.Fatal("failed load must not return a queue")
	}
	if !strings.Contains(err.Error(), "queue.json") {
		t.Fatalf("error should name the file: %v", err)
	}
}

// agent 格会话正常结束但验证命令起不来（exit 127）→ 红，重试触顶 → blocked。
// 验证缺席绝不放行（Review Focus 3）对 agent 格同样成立。
func TestE2EAgentVerifyFailsBlocked(t *testing.T) {
	bin := buildDriver(t)
	cfgPath, workdir, _ := e2eEnv(t, `, "max_retries": 2`)
	writeQueue(t, workdir, []*Cell{
		{ID: "agv", Kind: "agent", Title: "会话过验证不过", Brief: "干活",
			Verify: "totally-missing-cmd-xyz", Status: "pending"},
	})
	code := runDriver(t, bin, cfgPath)
	if code != 0 {
		t.Fatalf("blocked stop should exit 0 with attention file, got %d", code)
	}
	q := readQueue(t, workdir)
	if q.Cells[0].Status != "blocked" {
		t.Fatalf("agent cell with failing verify should block, got %s", q.Cells[0].Status)
	}
	counts := journalCounts(t, workdir)
	if counts["cell-red"] != 3 { // MaxRetries=2 → 第 3 次红触顶
		t.Fatalf("want 3 cell-red journal lines, got %v", counts)
	}
}
