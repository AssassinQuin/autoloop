// agent 格执行：起一个全新的 headless 短会话。
// 提示词永远走 stdin（中文与 GBK 控制台安全，spec 约束）；
// 结果判定只认输出里能完整解析的 JSON——告警行混杂、exit 1 带结果都不误判（Review Focus 2/5）。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const defaultAgentTimeout = 7200 * time.Second

// ExtractResultJSON 从混杂输出里提取第一个能完整解析且含 "type" 键的 JSON 对象。
// 逐个 '{' 试解——Decoder 从偏移处读一个完整值，跨行 JSON 也能吃下。
func ExtractResultJSON(out []byte) (map[string]any, bool) {
	s := string(out)
	for i := 0; i < len(s); i++ {
		if s[i] != '{' {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(s[i:]))
		var m map[string]any
		if err := dec.Decode(&m); err != nil || m == nil {
			continue
		}
		if _, ok := m["type"]; ok {
			return m, true
		}
	}
	return nil, false
}

// RunAgentCell 跑一个 agent 格：normalEnd=会话正常结束（有无 result JSON），
// 出错细节进 tail，日志落盘。轮数用满（exit 1+结果）也是 normalEnd——那是格子红。
func RunAgentCell(ctx context.Context, cfg Config, cell *Cell, attempt int, lastFail string, selfExe string) (normalEnd bool, tail string, logPath string) {
	shell, err := ResolveShell(cfg.Shell)
	if err != nil {
		return false, "shell resolve: " + err.Error(), ""
	}
	rules, err := readRulesFile(selfExe)
	if err != nil {
		return false, "rules file: " + err.Error(), ""
	}
	binding, err := os.ReadFile(cfg.Binding)
	if err != nil {
		return false, "binding file: " + err.Error(), ""
	}
	giveupPath := filepath.Join(cfg.Workdir, "GIVEUP-"+cell.ID+".md")
	prompt := BuildPrompt(string(rules), string(binding), cell, attempt, lastFail, selfExe, giveupPath)

	cmd := cfg.Agent.Cmd +
		" --max-turns " + strconv.Itoa(cfg.Agent.MaxTurns) +
		" --output-format json" +
		" --permission-mode " + cfg.Agent.PermissionMode
	if len(cfg.Agent.AllowedTools) > 0 {
		cmd += " --allowedTools " + strings.Join(cfg.Agent.AllowedTools, ",")
	}
	if len(cfg.Agent.DisallowedTools) > 0 {
		cmd += " --disallowedTools " + strings.Join(cfg.Agent.DisallowedTools, ",")
	}
	env := envSlice(cfg.Env)
	if runtime.GOOS == "windows" {
		// Git Bash 调原生程序会把 /foo 改写成安装根路径——提示词走 stdin 不经参数，
		// 但 flag 值与路径一律短格式，再关改写兜底（spec 第 11 节）
		env = append(env, "MSYS_NO_PATHCONV=1")
	}
	timeout := defaultAgentTimeout
	if cell.TimeoutSec > 0 {
		timeout = time.Duration(cell.TimeoutSec) * time.Second
	}
	if err := ctx.Err(); err != nil {
		return false, "cancelled before agent", ""
	}
	started := time.Now()
	root := cfg.Root
	if root == "" {
		root = "."
	}
	out, code, timedOut, _ := RunViaShellStdinCtx(ctx, shell, cmd, root, env, []byte(prompt), timeout)

	m, ok := ExtractResultJSON(out)
	normalEnd = ok && !timedOut
	// Review I2：结果带 is_error:true（API/登录态类故障）= 基础设施故障——
	// 会话正常退出但产物不可信，烧格子重试只会把坏格标成 blocked
	if normalEnd {
		if isErr, _ := m["is_error"].(bool); isErr {
			normalEnd = false
			tail = "result carries is_error:true (session-level failure, not a cell failure)"
		}
	}
	if !normalEnd && tail == "" {
		tail = "no result JSON from agent session"
		if timedOut {
			tail = "agent session killed at timeout"
		}
		tail += "\n" + lastLines(string(out), 20)
	} else if normalEnd {
		if r, isStr := m["result"].(string); isStr && r != "" {
			tail = lastLines(r, 20)
		} else {
			tail = lastLines(string(out), 20)
		}
	}
	var exitPtr *int
	if !timedOut {
		exitPtr = &code
	}
	header := "agent: " + cell.Title + "\nprompt bytes: " + fmt.Sprint(len(prompt))
	logPath, _ = WriteLog(cfg.Workdir, cell.ID, attempt, header, out, exitPtr, time.Since(started))
	return normalEnd, tail, logPath
}

// readRulesFile 按「可执行文件旁边上一级」找 rules.md：bin/autoloop → ../rules.md，
// 仓库根与 dist/autoloop 布局都成立。
func readRulesFile(selfExe string) ([]byte, error) {
	if selfExe == "" {
		exe, err := os.Executable()
		if err != nil {
			return nil, err
		}
		selfExe = exe
	}
	p := filepath.Join(filepath.Dir(selfExe), "..", "rules.md")
	return os.ReadFile(p)
}
