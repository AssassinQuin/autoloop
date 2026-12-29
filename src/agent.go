// agent 格执行：起一个全新的 headless 短会话。
// 提示词永远走 stdin（中文与 GBK 控制台安全，spec 约束）；
// 结果判定只认输出里能完整解析的 JSON——告警行混杂、exit 1 带结果都不误判。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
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

// ExtractResultEvent 从 stream-json 输出里取最后一个 type=result 事件（完成判定只认它——
// stream-json 首行是 init 事件，旧的首个 JSON 扫描会把 init 当结果）。没有显式 result
// 事件时退回旧的混杂全量扫描（告警行混杂、单对象输出的历史形态兼容）。
func ExtractResultEvent(out []byte) (map[string]any, bool) {
	lines := strings.Split(string(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		ln := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(ln, "{") {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(ln), &m); err != nil || m == nil {
			continue
		}
		if t, _ := m["type"].(string); t == "result" {
			return m, true
		}
	}
	return ExtractResultJSON(out)
}

// SessionUsage 是一次会话的用量观测（成本账本取数来源）。
type SessionUsage struct {
	CostUSD                  float64
	InputTokens              int64
	OutputTokens             int64
	CacheReadInputTokens     int64
	CacheCreationInputTokens int64
}

// extractUsage 从 result 事件对象里取 total_cost_usd 与 usage 的输入/输出/缓存读写 token。
// 键缺席或类型不对一律取零——用量是观测数据，不是判定数据，缺了不影响完成判定。
func extractUsage(m map[string]any) SessionUsage {
	var u SessionUsage
	if v, ok := m["total_cost_usd"].(float64); ok {
		u.CostUSD = v
	}
	if um, ok := m["usage"].(map[string]any); ok {
		if v, ok := um["input_tokens"].(float64); ok {
			u.InputTokens = int64(v)
		}
		if v, ok := um["output_tokens"].(float64); ok {
			u.OutputTokens = int64(v)
		}
		if v, ok := um["cache_read_input_tokens"].(float64); ok {
			u.CacheReadInputTokens = int64(v)
		}
		if v, ok := um["cache_creation_input_tokens"].(float64); ok {
			u.CacheCreationInputTokens = int64(v)
		}
	}
	return u
}

// RunAgentCell 跑一个 agent 格：normalEnd=会话正常结束（有无 result JSON），
// 出错细节进 tail，日志落盘。轮数用满（exit 1+结果）也是 normalEnd——那是格子红。
// tools 是本次会话用过的工具名（去重、保序）供审计；usage 是会话用量（成本账本）；
// logf 可为 nil（驱动器日志出口）。
func RunAgentCell(ctx context.Context, cfg Config, cell *Cell, attempt int, lastFail string, selfExe string, logf func(string, ...any), runtimeNote string) (normalEnd bool, tail string, logPath string, tools []string, usage SessionUsage) {
	shell, err := ResolveShell(cfg.Shell)
	if err != nil {
		return false, "shell resolve: " + err.Error(), "", nil, SessionUsage{}
	}
	eff := effectiveAgent(cfg, cell)
	rules, err := readRulesAt(resolveRulesPath(cfg, cell), selfExe)
	if err != nil {
		return false, "rules file: " + err.Error(), "", nil, SessionUsage{}
	}
	binding, err := os.ReadFile(cfg.Binding)
	if err != nil {
		return false, "binding file: " + err.Error(), "", nil, SessionUsage{}
	}
	giveupPath := filepath.Join(cfg.Workdir, "GIVEUP-"+cell.ID+".md")
	// 踩坑本每次 spawn 现读——格子运行中改了坑本，下一个格子初始化就生效
	prompt := BuildPrompt(string(rules), string(binding), loadLessons(cfg.LessonsFile), cell, attempt, lastFail, selfExe, giveupPath, runtimeNote)

	// stream-json + verbose：边跑边吐 JSONL 事件，驱动器实时写 live log——
	// 旧的 --output-format json 攒到最后才出结果，tail 的人全程看不到格内推进
	cmd := eff.Cmd +
		" --max-turns " + strconv.Itoa(eff.MaxTurns) +
		" --output-format stream-json --verbose" +
		" --permission-mode " + eff.PermissionMode
	if len(eff.AllowedTools) > 0 {
		cmd += " --allowedTools " + strings.Join(eff.AllowedTools, ",")
	}
	if len(eff.DisallowedTools) > 0 {
		cmd += " --disallowedTools " + strings.Join(eff.DisallowedTools, ",")
	}
	// 模型选型：cell.Model 逐格覆盖；角色覆盖次之（含内置 worker/planner 分层，
	// 配在 agents 注册表里）；最后回落 agent.model；都空则不传。模型名不硬编码
	if model := cell.Model; model == "" {
		model = eff.Model
		if model == "" {
			model = cfg.Agent.Model
		}
		if model != "" {
			cmd += " --model " + model
		}
	} else {
		cmd += " --model " + model
	}
	// MCP 白名单：驱动器自己解析每个名字的定义（user 级 → 插件清单），生成临时
	// 配置（0600）再用 --strict-mcp-config 独占挂载——项目不再手写 mcp 配置文件。
	// 解析不到 → 显性失败（validate 同样拦），绝不静默降级
	if len(eff.MCPAllow) > 0 {
		defs, _, err := resolveMCPAllow(eff.MCPAllow)
		if err != nil {
			return false, "mcp_allow resolve: " + err.Error(), "", nil, SessionUsage{}
		}
		mcpFile, err := writeTempJSON(cfg.Workdir, "mcp-allow-*.json", map[string]any{"mcpServers": defs})
		if err != nil {
			return false, "mcp config write: " + err.Error(), "", nil, SessionUsage{}
		}
		defer os.Remove(mcpFile) // 临时白名单可能含凭证，会话结束即删
		cmd += " --strict-mcp-config --mcp-config " + quoteIfNeeded(mcpFile)
	}
	// bundled_skills=false：驱动器生成最小 settings（0600），项目不再手写 settings 文件
	if !eff.BundledSkills {
		settingsFile, err := writeTempJSON(cfg.Workdir, "settings-agent-*.json", map[string]any{"disableBundledSkills": true})
		if err != nil {
			return false, "settings write: " + err.Error(), "", nil, SessionUsage{}
		}
		defer os.Remove(settingsFile)
		cmd += " --settings " + quoteIfNeeded(settingsFile)
	}
	// extra_args 逐字追加在最末（负责人自己拼旗标，驱动器不解释不改写）
	for _, a := range eff.ExtraArgs {
		cmd += " " + a
	}
	env := envSlice(cfg.Env)
	if runtime.GOOS == "windows" {
		// Git Bash 调原生程序会把 /foo 改写成安装根路径——提示词走 stdin 不经参数，
		// 但 flag 值与路径一律短格式，再关改写兜底
		env = append(env, "MSYS_NO_PATHCONV=1")
	}
	timeout, budgetCut := agentTimeout(eff, cell)
	if err := ctx.Err(); err != nil {
		return false, "cancelled before agent", "", nil, SessionUsage{}
	}
	started := time.Now()
	root := cfg.Root
	if root == "" {
		root = "."
	}
	// 静默看门狗与工具审计的状态：onLine 只在 stdout 拷贝 goroutine（及收尾的
	// flush 一次性回调）里跑，tools 顺序天然保序；watchdog 经 atomic 读时间戳
	seenTools := map[string]bool{}
	var lastToolNano, lastWarnNano atomic.Int64
	lastToolNano.Store(time.Now().UnixNano())
	stopQ := make(chan struct{})
	defer close(stopQ)
	if eff.QuietMinutes > 0 {
		q := time.Duration(eff.QuietMinutes) * time.Minute
		go func() {
			tick := time.NewTicker(time.Second)
			defer tick.Stop()
			for {
				select {
				case <-stopQ:
					return
				case <-tick.C:
					now := time.Now()
					if !shouldWarnQuiet(time.Unix(0, lastToolNano.Load()), time.Unix(0, lastWarnNano.Load()), now, q) {
						continue
					}
					lastWarnNano.Store(now.UnixNano())
					msg := fmt.Sprintf("quiet %s: no tool_use since %s", q, time.Unix(0, lastToolNano.Load()).Format(logTimeLayout))
					if logf != nil {
						logf("cell %s: %s", cell.ID, msg)
					}
					if err := AppendJournal(cfg.Workdir, JournalEntry{Cell: cell.ID, Attempt: attempt, Kind: "quiet-warn", Note: msg}); err != nil && logf != nil {
						logf("quiet warn journal write failed: %v", err)
					}
				}
			}
		}()
	}
	// live log：stream 事件每行带本机时间戳实时落 workdir/logs/<cellID>.log，
	// 负责人 tail 它就能看到格内推进。打开失败不拦格——尝试日志（WriteLog）收尾仍记全量输出
	liveDir := filepath.Join(cfg.Workdir, "logs")
	_ = os.MkdirAll(liveDir, 0o755)
	livePath := filepath.Join(liveDir, cell.ID+".log")
	live, liveErr := os.OpenFile(livePath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if liveErr == nil {
		defer live.Close()
		fmt.Fprintf(live, "=== attempt %d %s ===\n", attempt, time.Now().Format(logTimeLayout))
	}
	out, code, timedOut, _ := RunViaShellStreamCtx(ctx, shell, cmd, root, env, []byte(prompt), timeout, func(ln string) {
		if m, ok := decodeEvent(ln); ok {
			// 节流：thinking_tokens 每 token 一行的增量不进 live log（其余事件照写）
			if m["type"] == "system" && m["subtype"] == "thinking_tokens" {
				return
			}
			if names := extractToolNames(m); len(names) > 0 {
				tools = appendToolsDedup(tools, seenTools, names)
				lastToolNano.Store(time.Now().UnixNano())
			}
		}
		if liveErr == nil {
			fmt.Fprintln(live, time.Now().Format(logTimeLayout)+" "+ln)
		}
	})

	m, ok := ExtractResultEvent(out)
	var u SessionUsage
	if ok {
		u = extractUsage(m)
	}
	normalEnd = ok && !timedOut
	if normalEnd && resultLooksInfra(m) {
		normalEnd = false
		tail = "result carries is_error:true (session-level failure, not a cell failure)"
	}
	if !normalEnd && tail == "" {
		tail = "no result JSON from agent session"
		if timedOut {
			// 预算砍与普通超时分开报；reason=budget-timeout 随 tail 进 journal note
			tail = timeoutTail(budgetCut, eff.MaxWallMinutes, out)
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
	return normalEnd, tail, logPath, tools, u
}

// agentTimeout 算会话超时：格超时与 max_wall_minutes 墙钟预算取小者；
// 预算生效时 budgetCut=true（到点由看门狗整组杀掉，失败说明带 reason=budget-timeout）。
func agentTimeout(agent AgentCfg, cell *Cell) (time.Duration, bool) {
	timeout := defaultAgentTimeout
	if cell.TimeoutSec > 0 {
		timeout = time.Duration(cell.TimeoutSec) * time.Second
	}
	if agent.MaxWallMinutes > 0 {
		wall := time.Duration(agent.MaxWallMinutes) * time.Minute
		if wall < timeout {
			return wall, true
		}
	}
	return timeout, false
}

// timeoutTail 超时被杀的失败说明；预算砍与普通超时分开报（journal note 可 grep reason）。
func timeoutTail(budgetCut bool, maxWallMin int, out []byte) string {
	var s string
	if budgetCut {
		s = fmt.Sprintf("reason=budget-timeout: session killed at wall budget of %dm", maxWallMin)
	} else {
		s = "agent session killed at timeout"
	}
	if t := lastLines(string(out), 20); strings.TrimSpace(t) != "" {
		s += "\n" + t
	}
	return s
}

// shouldWarnQuiet 静默告警判定：连续 quiet 无 tool_use 且距上次告警已过 quiet（每窗口最多一次）。
func shouldWarnQuiet(lastTool, lastWarn, now time.Time, quiet time.Duration) bool {
	if quiet <= 0 {
		return false
	}
	if now.Sub(lastTool) < quiet {
		return false
	}
	if !lastWarn.IsZero() && now.Sub(lastWarn) < quiet {
		return false
	}
	return true
}

// decodeEvent 把一行 stream 输出解成 JSON 对象（解不动就当普通文本行）。
func decodeEvent(ln string) (map[string]any, bool) {
	ln = strings.TrimSpace(ln)
	if !strings.HasPrefix(ln, "{") {
		return nil, false
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(ln), &m); err != nil || m == nil {
		return nil, false
	}
	return m, true
}

// extractToolNames 从 stream 事件里取 tool_use 的工具名：覆盖 assistant 整消息
// 与 content_block_start 两种形态。
func extractToolNames(m map[string]any) []string {
	var names []string
	if m["type"] == "assistant" {
		if msg, ok := m["message"].(map[string]any); ok {
			if content, ok := msg["content"].([]any); ok {
				for _, b := range content {
					if blk, ok := b.(map[string]any); ok && blk["type"] == "tool_use" {
						if n, _ := blk["name"].(string); n != "" {
							names = append(names, n)
						}
					}
				}
			}
		}
	}
	if m["type"] == "content_block_start" {
		if blk, ok := m["content_block"].(map[string]any); ok && blk["type"] == "tool_use" {
			if n, _ := blk["name"].(string); n != "" {
				names = append(names, n)
			}
		}
	}
	return names
}

// appendToolsDedup 去重保序地合并工具名。
func appendToolsDedup(tools []string, seen map[string]bool, names []string) []string {
	for _, n := range names {
		if !seen[n] {
			seen[n] = true
			tools = append(tools, n)
		}
	}
	return tools
}

// readRulesFile 按「可执行文件旁边上一级」找 rules.md：bin/autoloop → ../rules.md，
// 仓库根与 dist/autoloop 布局都成立。
// readRules 取规则全文：rules_file 配置优先（一等配置，不再绑死二进制位置——
// 二进制拷走或换目录时配置路径不受影响）；未配置沿用 exeDir/../rules.md 现状。
// resultLooksInfra 结果事件是否按基础设施故障处理。subtype 优先于 is_error：
// 新版 claude 对「轮数用满」（error_max_turns）也带 is_error:true，而 §7.7 已定
// 轮数用满算格子红（交给验证命令判定），不是基础设施故障；其余 is_error:true
// （API/登录态类故障）仍是基础设施故障——会话正常退出但产物不可信，烧格子重试
// 只会把坏格标成 blocked。
func resultLooksInfra(m map[string]any) bool {
	if st, _ := m["subtype"].(string); st == "error_max_turns" {
		return false
	}
	isErr, _ := m["is_error"].(bool)
	return isErr
}

// builtinRoles 内置角色名；agents 段可按同名覆盖其行为，未配置=纯回落。
var builtinRoles = map[string]bool{"worker": true, "planner": true}

// RoleKnown 角色是否存在（内置或注册表）。
func RoleKnown(cfg Config, role string) bool {
	return builtinRoles[role] || cfg.Agents[role] != nil
}

// registeredRoles 报错用的已注册角色清单（内置 + 项目自定义）。
func registeredRoles(cfg Config) string {
	names := make([]string, 0, len(cfg.Agents)+2)
	for name := range builtinRoles {
		names = append(names, name)
	}
	for name := range cfg.Agents {
		names = append(names, name)
	}
	sort.Strings(names)
	return strings.Join(names, ",")
}

// roleFor 格子生效角色：格子自报优先，未写按 kind 取内置缺省。
func roleFor(cell *Cell) string {
	if cell.Agent != "" {
		return cell.Agent
	}
	switch cell.Kind {
	case "refill", "retro", "plan":
		return "planner"
	default:
		return "worker"
	}
}

// applyOverrides 角色覆盖是稀疏的：缺席字段（指针 nil / 切片 nil）保留底座值。
func applyOverrides(base AgentCfg, ov *rawAgent) AgentCfg {
	if ov == nil {
		return base
	}
	if ov.Cmd != nil {
		base.Cmd = *ov.Cmd
	}
	if ov.MaxTurns != nil {
		base.MaxTurns = *ov.MaxTurns
	}
	if ov.PermissionMode != nil {
		base.PermissionMode = *ov.PermissionMode
	}
	if ov.AllowedTools != nil {
		base.AllowedTools = ov.AllowedTools
	}
	if ov.DisallowedTools != nil {
		base.DisallowedTools = ov.DisallowedTools
	}
	if ov.ExtraArgs != nil {
		base.ExtraArgs = ov.ExtraArgs
	}
	if ov.MaxWallMinutes != nil {
		base.MaxWallMinutes = *ov.MaxWallMinutes
	}
	if ov.QuietMinutes != nil {
		base.QuietMinutes = *ov.QuietMinutes
	}
	if ov.Model != nil {
		base.Model = *ov.Model
	}
	if ov.MCPAllow != nil {
		base.MCPAllow = ov.MCPAllow
	}
	if ov.BundledSkills != nil {
		base.BundledSkills = *ov.BundledSkills
	}
	if ov.RulesFile != nil {
		base.RulesFile = *ov.RulesFile
	}
	return base
}

// effectiveAgent 格子生效的 agent 参数：agent 段为底座、agents[角色] 稀疏覆盖。
func effectiveAgent(cfg Config, cell *Cell) AgentCfg {
	return applyOverrides(cfg.Agent, cfg.Agents[roleFor(cell)])
}

// resolveRulesPath 角色专用纪律册 > 全局 rules_file > 空（exe 旁兜底由读取方处理）。
func resolveRulesPath(cfg Config, cell *Cell) string {
	role := roleFor(cell)
	if ov := cfg.Agents[role]; ov != nil && ov.RulesFile != nil && *ov.RulesFile != "" {
		return *ov.RulesFile
	}
	return cfg.RulesFile
}

func readRulesAt(path, selfExe string) ([]byte, error) {
	if path != "" {
		return os.ReadFile(path)
	}
	return readRulesFile(selfExe)
}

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
