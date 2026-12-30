// 状态存储：queue.json（唯一状态源，只有驱动器写）、RUN.lock 互斥、
// journal.jsonl 流水、logs/ 每次尝试一个日志文件。
// 所有文件 UTF-8、LF。
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// logTimeLayout 是行式日志的本机时间戳格式（用户要求：所有日志打本机时间，不打 UTC）。
const logTimeLayout = "2006-01-02 15:04:05"

// Cell 是队列里的一格任务。
// Kind: run（跑 cmd）/ agent（启动执行器）/ refill（补格）/ retro（复盘）/
// plan（拆解）——后三类是驱动器内置格，判级都在驱动器。
// Status: pending/running/done/red/blocked/deferred/measuring/evaluated/superseded——只有驱动器写。
type Cell struct {
	reviewContext   string
	RetryCause      string `json:"retry_cause,omitempty"`
	checklist       bool
	hostOnly        bool
	Category        string `json:"failure_category,omitempty"`
	EvidenceRetries int    `json:"evidence_retries,omitempty"`
	FailureKey      string `json:"failure_key,omitempty"`
	FailureCount    int    `json:"failure_count,omitempty"`
	session         *sessionRef
	ResultSeq       int      `json:"result_seq,omitempty"`
	LastResult      string   `json:"last_result,omitempty"`
	TaskType        string   `json:"task_type,omitempty"`
	ReviewOf        string   `json:"review_of,omitempty"`
	Revision        int      `json:"revision,omitempty"`
	Snapshot        string   `json:"snapshot,omitempty"`
	Feedback        string   `json:"feedback,omitempty"`
	ID              string   `json:"id"`
	Kind            string   `json:"kind"`
	Title           string   `json:"title"`
	Cmd             string   `json:"cmd"`                 // run 类：要执行的命令
	Brief           string   `json:"brief"`               // agent/refill/plan 类：喂给短会话的任务说明
	Verify          string   `json:"verify"`              // 验证命令；refill/retro/plan 留空（判级在驱动器）
	TimeoutSec      int      `json:"timeout_sec"`         // 0 取类缺省（run 3600 / agent 7200）
	StopIf          string   `json:"stop_if"`             // 格子做完后跑；退出 0 整条循环停止
	Model           string   `json:"model,omitempty"`     // 模型逐格覆盖；空=按角色分层回落（worker/planner）
	Agent           string   `json:"agent,omitempty"`     // 角色名（agents 注册表或内置 worker/planner）；空=按 kind 缺省
	Decompose       bool     `json:"decompose,omitempty"` // 大任务标记：轮到前先插 plan 格拆解；plan 结论后由驱动器清除
	Handoff         string   `json:"handoff,omitempty"`   // 只允许引用排在本格之前的任务
	Summary         string   `json:"summary,omitempty"`   // 已验收 agent 的交接摘要
	PlanFor         string   `json:"plan_for,omitempty"`  // plan 格专用：被拆格的 id
	Status          string   `json:"status"`
	Retries         int      `json:"retries"`
	Attempts        int      `json:"attempts,omitempty"` // 本格执行到的尝试数；queue add 重建格时归零重算
	Note            string   `json:"note"`               // 最近一次验证输出的尾部
	History         []string `json:"history"`
}

func (c *Cell) canHandOff() bool {
	return (c.Kind == "run" || c.Kind == "agent") && c.Verify != "" && !c.Decompose
}

// Queue 是 queue.json 的解析结果。Attempts 是驱动器执行尝试的总数，重启续计。
// InputTokens/OutputTokens 与缓存读写 token 记录累计用量（result 事件的用量；键缺席不计）。
type Queue struct {
	Goal         *GoalState `json:"goal,omitempty"`
	Cells        []*Cell    `json:"cells"`
	Attempts     int        `json:"attempts"`
	Retros       int        `json:"retros,omitempty"` // 已插入的复盘格总数（跨重启续计，max_retros 闸）
	InputTokens  int64      `json:"input_tokens,omitempty"`
	OutputTokens int64      `json:"output_tokens,omitempty"`

	CacheReadInputTokens     int64 `json:"cache_read_input_tokens,omitempty"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens,omitempty"`
}

// LoadQueue 读 queue.json；坏文件报出行号与原文片段，绝不静默当空队列。
func LoadQueue(path string) (*Queue, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("queue: %w", err)
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	var q Queue
	if err := dec.Decode(&q); err != nil {
		// 空文件（0 字节：崩溃留下的半截写入或被人清空）单独给可读错误——
		// 裸 "invalid JSON: EOF" 既不带文件名也不解释成因
		if errors.Is(err, io.EOF) && len(data) == 0 {
			return nil, fmt.Errorf("queue: %s is empty (0 bytes — a crashed write or an emptied file); restore it or delete it", filepath.Base(path))
		}
		// 截断文件走 ErrUnexpectedEOF（没有偏移），按文件尾定位；语法错走 SyntaxError 带偏移
		off := -1
		var syn *json.SyntaxError
		if errors.As(err, &syn) {
			off = int(syn.Offset)
		} else if errors.Is(err, io.ErrUnexpectedEOF) {
			off = len(data)
		}
		if off >= 0 {
			line, frag := lineAndFragment(string(data), off)
			return nil, fmt.Errorf("queue: invalid JSON at line %d near %q: %v", line, frag, err)
		}
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) {
			return nil, fmt.Errorf("queue: not a queue object (want {\"cells\": [...]}): %v", err)
		}
		return nil, fmt.Errorf("queue: invalid JSON: %v", err)
	}
	dec = json.NewDecoder(strings.NewReader(string(data)))
	var keys map[string]any
	_ = dec.Decode(&keys)
	if _, ok := keys["cells"]; !ok {
		return nil, fmt.Errorf("queue: not a queue object (no \"cells\" key); file starts with %q", firstFragment(string(data)))
	}
	for _, c := range q.Cells {
		if c == nil {
			return nil, fmt.Errorf("queue: null cell entry")
		}
	}
	// 格子完整性：run 格缺 verify 时 shell -c '' 退出 0，完成判定空转；
	// queue add 的入口校验挡不住手工编辑的盘上文件，装载时同一口径再拦一次。
	// agent 格 verify 可空是已实现语义（会话正常结束即过），不在此拦。
	var probs []string
	seenIDs := map[string]bool{}
	sources := map[string]bool{}
	for _, c := range q.Cells {
		if c.ID == "" {
			probs = append(probs, "cell with empty id")
			continue
		}
		if seenIDs[c.ID] {
			probs = append(probs, fmt.Sprintf("cell %s: duplicate id", c.ID))
		}
		if c.Handoff != "" && (c.Kind != "agent" || !sources[c.Handoff]) {
			probs = append(probs, fmt.Sprintf("cell %s: handoff requires an earlier verified task definition: %s", c.ID, c.Handoff))
		}
		sources[c.ID] = c.canHandOff()
		seenIDs[c.ID] = true
		// id 进文件名（GIVEUP-<id>.md、logs/<id>.log）——带路径分隔符会把文件写出 workdir
		if strings.ContainsAny(c.ID, "/\\") || strings.HasPrefix(c.ID, ".") {
			probs = append(probs, fmt.Sprintf("cell %s: id must be a plain name (no path separators, no leading dot)", c.ID))
		}
		switch c.Kind {
		case "run":
			if c.Cmd == "" {
				probs = append(probs, fmt.Sprintf("cell %s: run cell needs cmd", c.ID))
			}
			if c.Verify == "" {
				probs = append(probs, fmt.Sprintf("cell %s: run cell needs verify", c.ID))
			}
		case "agent", "refill", "retro", "plan":
			// refill 的判据在驱动器（活格过线）；retro/plan 的判据是会话正常结束——验证命令都可空
		default:
			probs = append(probs, fmt.Sprintf("cell %s: unknown kind %q", c.ID, c.Kind))
		}
	}
	if len(probs) > 0 {
		return nil, fmt.Errorf("queue has %d problem(s):\n  - %s", len(probs), strings.Join(probs, "\n  - "))
	}
	return &q, nil
}

// Save 原子写：临时文件后 rename，半截文件不会出现。
func (q *Queue) Save(path string) error {
	data, err := json.MarshalIndent(q, "", " ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// AcquireLock 拿 RUN.lock；已有活 pid 则拒绝，死 pid 收编（崩溃恢复）。
// 返回释放函数。锁内容 {pid, started}。
func AcquireLock(workdir string) (func(), error) {
	if err := os.MkdirAll(workdir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(workdir, "RUN.lock")
	if data, err := os.ReadFile(path); err == nil {
		var l struct {
			PID int `json:"pid"`
		}
		if json.Unmarshal(data, &l) == nil && l.PID > 0 && pidAlive(l.PID) {
			return nil, fmt.Errorf("another run is active (pid %d, lock %s)", l.PID, path)
		}
		// 读不到/解析不了/pid 已死：一律收编——锁挡人，不挡恢复
	}
	body, _ := json.Marshal(map[string]any{"pid": os.Getpid(), "started": time.Now().Format(time.RFC3339)})
	if err := os.WriteFile(path, body, 0o644); err != nil {
		return nil, err
	}
	return func() { _ = os.Remove(path) }, nil
}

// JournalEntry 是 journal.jsonl 的一行。
// Kind: pass / cell-red / infra / giveup / refill-miss。
type JournalEntry struct {
	RetryCause   string   `json:"retry_cause,omitempty"`
	Category     string   `json:"failure_category,omitempty"`
	Revision     int      `json:"revision,omitempty"`
	Resumed      bool     `json:"resumed,omitempty"`
	Role         string   `json:"role,omitempty"`
	Provider     string   `json:"provider,omitempty"`
	Model        string   `json:"model,omitempty"`
	Ts           string   `json:"ts"`
	Cell         string   `json:"cell"`
	Attempt      int      `json:"attempt"`
	Kind         string   `json:"kind"`
	Exit         *int     `json:"exit,omitempty"`
	Note         string   `json:"note,omitempty"`
	ToolsUsed    []string `json:"tools_used,omitempty"` // 本次会话用过的工具名（去重、保序）；只加字段，旧条目不受影响
	InputTokens  int64    `json:"input_tokens,omitempty"`
	OutputTokens int64    `json:"output_tokens,omitempty"`

	CacheReadInputTokens     int64 `json:"cache_read_input_tokens,omitempty"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens,omitempty"`
}

// AppendJournal 追加一行流水；没有就建文件。
func AppendJournal(workdir string, e JournalEntry) error {
	if err := os.MkdirAll(workdir, 0o755); err != nil {
		return err
	}
	if e.Ts == "" {
		e.Ts = time.Now().Format(time.RFC3339)
	}
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(workdir, "journal.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return err
}

// WriteLog 落一次尝试的日志：logs/<本机戳>-<cellID>-a<n>.log。
// 首行 header（当时的命令），第二行 # started=<本机时间>，尾行 # exit=… duration=…s finished=<本机时间>。
// 子进程的输出行原样保留（那是外部程序的输出，不是 autoloop 的日志行）。返回文件路径。
func WriteLog(workdir, cellID string, attempt int, header string, out []byte, exitCode *int, dur time.Duration) (string, error) {
	logDir := filepath.Join(workdir, "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return "", err
	}
	name := fmt.Sprintf("%s-%s-a%d.log", time.Now().Format("20060102-150405"), cellID, attempt)
	path := filepath.Join(logDir, name)
	tail := "# exit="
	if exitCode == nil {
		tail += "signal"
	} else {
		tail += fmt.Sprintf("%d", *exitCode)
	}
	tail += fmt.Sprintf(" duration=%ds", int(dur.Seconds()))
	tail += " finished=" + time.Now().Format(logTimeLayout)
	var b []byte
	b = append(b, header...)
	b = append(b, '\n')
	b = append(b, "# started="+time.Now().Format(logTimeLayout)...)
	b = append(b, '\n')
	b = append(b, out...)
	b = append(b, tail...)
	b = append(b, '\n')
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// pidAlive 在平台文件里实现：unix 用 Signal(0)，windows 用 tasklist 查询。

// lineAndFragment 把 JSON 偏移换算成行号并取该行片段（截断处前后留一点上下文）。
func lineAndFragment(s string, offset int) (int, string) {
	if offset > len(s) {
		offset = len(s)
	}
	line := 1 + strings.Count(s[:offset], "\n")
	nl := strings.IndexByte(s[:offset], '\n')
	start := 0
	if nl >= 0 {
		start = nl + 1
	}
	end := offset + 40
	if end > len(s) {
		end = len(s)
	}
	frag := s[start:end]
	frag = strings.ReplaceAll(frag, "\n", " ")
	return line, frag
}

func firstFragment(s string) string {
	if len(s) > 40 {
		s = s[:40]
	}
	return strings.ReplaceAll(s, "\n", " ")
}

func writePrivateFile(dir, name string, data []byte) error {
	f, err := os.CreateTemp(dir, ".private-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}
