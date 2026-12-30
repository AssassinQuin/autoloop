package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// 失败协议只允许选择预定义的处理方式。命令、权限和通过条件始终由宿主控制。
type checkFailure struct {
	Category  string `json:"category"`
	Summary   string `json:"summary"`
	Retryable bool   `json:"retryable"`
}

func failureRecord(out string) (checkFailure, bool) {
	var f checkFailure
	found := false
	invalid := checkFailure{Category: "protocol", Summary: "无效或重复的 AUTOLOOP_FAILURE"}
	for _, line := range strings.Split(out, "\n") {
		data, ok := strings.CutPrefix(strings.TrimSpace(line), "AUTOLOOP_FAILURE=")
		if !ok {
			continue
		}
		d := json.NewDecoder(strings.NewReader(data))
		d.DisallowUnknownFields()
		if found || d.Decode(&f) != nil || d.Decode(new(any)) != io.EOF || strings.TrimSpace(f.Summary) == "" {
			return invalid, true
		}
		switch f.Category {
		case "code", "lint", "test", "infra", "permission", "protocol", "artifact", "evidence":
		default:
			return invalid, true
		}
		found = true
	}
	return f, found
}

type checkResult struct {
	text, category string
	code           int
	timeout        bool
	raw            string
}

func (v checkResult) Error() string { return v.text }

// 仅明确声明可重放的环境或生成故障自动重试一次。不能重放未知的发布命令。
func hostCheck(ctx context.Context, cfg Config, id string, attempt int, kind, label, cmd string, guard func() error) checkResult {
	shell, err := ResolveShell(cfg.Shell)
	if err != nil {
		return checkResult{text: err.Error(), category: "infra", code: -1}
	}
	for round := 0; ; round++ {
		if err := ctx.Err(); err != nil {
			return checkResult{text: err.Error(), category: "infra", code: -1}
		}
		out, code, timeout, err := RunViaShellCtx(ctx, shell, cmd, cfg.Root, envSlice(cfg.Env), verifyTimeout(cfg))
		v := checkResult{raw: string(out), code: code, timeout: timeout}
		v.text = strings.TrimSpace(v.raw)
		f, marked := failureRecord(v.text)
		retry := false
		switch {
		case timeout || err != nil || code < 0:
			v.category = "infra"
			v.text = fmt.Sprintf("%s timeout=%t err=%v\n%s", verifyFailNote(timeout, code, verifyTimeout(cfg)), timeout, err, clipEvidence(v.text))
		case marked:
			v.category, v.text = f.Category, clipEvidence(f.Summary)
			if code == 0 {
				v.category = "protocol"
				v.text = "退出码 0 与失败标记冲突"
			}
			retry = round == 0 && f.Retryable && (v.category == "infra" || v.category == "artifact")
		case code != 0:
			v.category = "test"
			if (kind == "stage-check" || kind == "goal-verify") && code > 1 {
				v.category = "infra"
			}
			if kind == "task-prepare" {
				v.category = "artifact"
			}
		}
		note := fmt.Sprintf("%s exit=%d", label, code)
		if v.category != "" {
			note += "\n" + clipEvidence(lastLines(v.text, 10))
		}
		recordGate := kind != "verify" && kind != "stage-check" && kind != "goal-verify"
		// 普通验收已有任务结论流水。仅需额外记录独立关卡和实际重放的检查。
		if recordGate || retry || round > 0 {
			if e := AppendJournal(cfg.Workdir, JournalEntry{Cell: id, Attempt: attempt, Kind: kind, Exit: &code, Category: v.category, Note: note}); e != nil {
				return checkResult{text: e.Error(), category: "infra", code: -1}
			}
		}
		if !retry {
			return v
		}
		if _, e := os.Stat(filepath.Join(cfg.Workdir, "STOP")); !os.IsNotExist(e) {
			return v
		}
		if guard != nil {
			if e := guard(); e != nil {
				return checkResult{text: e.Error(), category: "snapshot", code: -1}
			}
		}
	}
}

func (v checkResult) needsDecision() bool {
	switch v.category {
	case "", "test", "code", "lint":
		return false
	default:
		return true
	}
}

// 只把可由代码修复的问题转给开发。宿主或权限故障必须先裁决。
func checkKind(c *Cell, v checkResult) string {
	c.Category = v.category
	switch v.category {
	case "infra":
		return "infra"
	case "permission", "protocol", "artifact", "snapshot":
		return "host-blocked"
	case "evidence":
		if c.ReviewOf != "" {
			return "evidence-missing"
		}
		return "host-blocked"
	}
	if c.ReviewOf != "" {
		return "revise"
	}
	return "cell-red"
}
