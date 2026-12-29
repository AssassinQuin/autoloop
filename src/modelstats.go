package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// 只在显式请求时回放流水。按发车时指定的模型聚合，避免用今天的配置回填历史。
func reportModels(workdir string, out io.Writer) error {
	f, err := os.Open(filepath.Join(workdir, "journal.jsonl"))
	if os.IsNotExist(err) {
		fmt.Fprintln(out, "暂无会话记录")
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	type totals struct {
		attempts, red, infra int
		input, output, cache int64
	}
	rows := map[string]totals{}
	reader := bufio.NewReader(f)
	skipped := 0
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil && err != io.EOF {
			return err
		}
		if len(line) == 0 {
			break
		}
		var e JournalEntry
		if json.Unmarshal(line, &e) != nil {
			skipped++
			continue
		}
		if e.Provider == "" {
			continue
		}
		if e.Model == "" {
			e.Model = "(default)"
		}
		key := e.Provider + " / " + e.Role + " / " + e.Model
		t := rows[key]
		t.attempts++
		if e.Kind == "cell-red" {
			t.red++
		}
		if e.Kind == "infra" {
			t.infra++
		}
		t.input += e.InputTokens
		t.output += e.OutputTokens
		t.cache += e.CacheReadInputTokens
		rows[key] = t
	}
	fmt.Fprintln(out, "后端 / 角色 / 请求模型（会话统计，子助手未单独计量）")
	var keys []string
	for key := range rows {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		t := rows[key]
		fmt.Fprintf(out, "%s  尝试 %d  验收失败 %d  设施故障 %d  输入 %d  输出 %d  缓存读 %d\n", key, t.attempts, t.red, t.infra, t.input, t.output, t.cache)
	}
	if len(rows) == 0 {
		fmt.Fprintln(out, "暂无带后端标记的会话记录")
	}
	if skipped > 0 {
		fmt.Fprintf(out, "跳过 %d 条无法解析的流水记录\n", skipped)
	}
	return nil
}
