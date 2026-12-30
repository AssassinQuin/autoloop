// agent 格执行：每次独立启动 headless 进程。
// 提示词永远走 stdin（中文与 GBK 控制台安全，spec 约束）；
// 各 CLI 的会话结束判定由适配器处理，验收命令由驱动器执行。
package main

import (
	"autoloop"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

const defaultAgentTimeout = 7200 * time.Second

// 调度器只提交一次会话请求。执行器独立选择启动方式和结束协议。
type agentExecutor interface {
	execute(context.Context, executionRequest) (executionResult, error)
}

// 仅在本次运行内传递，队列文件不能指定要恢复的本地会话。
type sessionRef struct {
	id, role, root string
	total          SessionUsage
	agent          AgentCfg
}

type executionRequest struct {
	schema   schemaFields
	resumeID string
	cfg      Config
	agent    AgentCfg
	prompt   string
	timeout  time.Duration
	onEvent  func(line string, tools []string)
}

type executionResult struct {
	sessionID string
	output    []byte
	exit      int
	timedOut  bool
	message   string
	usage     SessionUsage
	err       error // 启动或协议错误，保留进程日志。准备失败由 execute 直接返回。
}

func executorFor(provider string) (agentExecutor, error) {
	switch provider {
	case "", "claude":
		return &claudeSession{}, nil
	case "codex":
		return &codexStream{}, nil
	default:
		return nil, fmt.Errorf("unknown agent provider: %q", provider)
	}
}

func withModelAndArgs(args []string, a AgentCfg) []string {
	if a.Model != "" {
		args = append(args, "--model", a.Model)
	}
	return append(args, a.ExtraArgs...)
}

// SessionUsage 是一次会话的用量观测。
type SessionUsage struct {
	Resumed                  bool
	Model                    string // 发车时请求的模型，不能根据判级后的 retries 倒推
	InputTokens              int64
	OutputTokens             int64
	CacheReadInputTokens     int64
	CacheCreationInputTokens int64
}

// extractUsage 从 result 事件对象里取 usage 的输入/输出/缓存读写 token。
// 键缺席或类型不对一律取零——用量是观测数据，不是判定数据，缺了不影响完成判定。
func extractUsage(m map[string]any) SessionUsage {
	var u SessionUsage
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

// RunAgentCell 跑一个 agent 格：normalEnd=会话按协议正常结束，
// 出错细节进 tail，日志落盘。轮数用满（exit 1+结果）也是 normalEnd——那是格子红。
// tools 是本次会话用过的工具名（去重、保序）供审计；usage 是会话 Token 用量；
// logf 可为 nil（驱动器日志出口）。
func RunAgentCell(ctx context.Context, cfg Config, cell *Cell, attempt int, lastFail string, selfExe string, logf func(string, ...any), runtimeNote string) (normalEnd bool, tail string, logPath string, tools []string, usage SessionUsage) {
	if err := singleProvider(cfg); err != nil {
		return false, err.Error(), "", nil, SessionUsage{}
	}
	if !RoleKnown(cfg, roleFor(cell)) {
		return false, "unknown agent role: " + roleFor(cell), "", nil, SessionUsage{}
	}
	eff := effectiveAgent(cfg, cell)
	executor, err := executorFor(eff.Provider)
	if err != nil {
		return false, err.Error(), "", nil, SessionUsage{}
	}
	rules, binding, err := loadStandards(cfg, cell, selfExe)
	if err != nil {
		return false, "rules file: " + err.Error(), "", nil, SessionUsage{}
	}
	giveupPath := filepath.Join(cfg.Workdir, "GIVEUP-"+cell.ID+".md")
	// 踩坑本每次 spawn 现读——格子运行中改了坑本，下一个格子初始化就生效
	runtimeNote += fmt.Sprintf("\n- 当前角色：%s（%s）", roleFor(cell), eff.Provider)
	if eff.MCPAllow != nil {
		if len(eff.MCPAllow) == 0 {
			runtimeNote += "\n- 当前角色禁用 MCP。"
		} else {
			runtimeNote += "\n- MCP 白名单（可用性以实际工具为准）：" + strings.Join(eff.MCPAllow, "、") + "。按需检索相关片段，避免重复读取大文件。索引过期或未命中时直接读取目标文件相关行。"
		}
	}
	if cfg.Goal != nil {
		runtimeNote += "\n- 固定目标：" + cfg.Goal.Objective + "。禁止操作队列、配置和验收标准。"
	} else if cell.Kind == "plan" || cell.Kind == "refill" || cell.Kind == "retro" {
		runtimeNote += "\n- 可分派角色：" + roleRoutes(cfg) + "。queue add --kind agent 可用 --agent 指定角色，用 --handoff <前格ID> 接收已验收结果。"
	}
	if len(eff.SubagentModels) > 0 {
		runtimeNote += "\n- 会话内助手：" + helperList(eff) + "。简单任务直接完成；如确需派发，仅选对应助手，给最小范围和验收标准，勿重复读取或递归派发。"
		if eff.SubagentModels["lookup"] != "" && eff.SubagentModels["reviewer"] != "" {
			runtimeNote += "项目允许并行委派时，可将相互独立的只读检索与核查并行交给已配置助手。不要并行写入或代替驱动器独立审阅。"
		}
	}
	lessons := ""
	if cell.ReviewOf == "" {
		lessons = contextTail(loadLessons(cfg.LessonsFile), eff.ContextChars)
	}
	prompt := BuildPrompt(rules, binding, lessons, cell, attempt, contextTail(lastFail, eff.ContextChars), selfExe, giveupPath, runtimeNote)

	timeout, budgetCut := agentTimeout(eff, cell)
	if err := ctx.Err(); err != nil {
		return false, "cancelled before agent", "", nil, SessionUsage{}
	}
	started := time.Now()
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
	req := executionRequest{schema: outputSchema(cfg, cell, eff), cfg: cfg, agent: eff, prompt: prompt, timeout: timeout}
	req.onEvent = func(ln string, names []string) {
		if len(names) > 0 {
			tools = appendToolsDedup(tools, seenTools, names)
			lastToolNano.Store(time.Now().UnixNano())
		}
		if liveErr == nil {
			fmt.Fprintln(live, time.Now().Format(logTimeLayout)+" "+ln)
		}
	}
	canResume := cell.Kind == "agent" && cell.ReviewOf == "" && roleFor(cell) != "planner" && cell.FailureCount < 2 && cell.Revision < 2
	switch cell.RetryCause {
	case "permission", "protocol", "infra", "artifact", "session", "snapshot":
		canResume = false
	}
	prev := cell.session
	if canResume && prev != nil && prev.role == roleFor(cell) && prev.root == cfg.Root &&
		(eff.ResumeInputLimit == 0 || prev.total.InputTokens < eff.ResumeInputLimit) && reflect.DeepEqual(prev.agent, eff) {
		req.resumeID = prev.id
	}
	cell.session = nil
	result, err := executor.execute(ctx, req)
	if err != nil {
		return false, err.Error(), "", nil, SessionUsage{}
	}
	out, code, timedOut := result.output, result.exit, result.timedOut
	message, u, sessionErr := result.message, result.usage, result.err
	// 同线程续接返回累计用量。保留原始读数供下轮使用，仅将增量交给流水。
	total := u
	if eff.Provider == "codex" && u.Resumed && prev != nil && result.sessionID == prev.id {
		u = codexDelta(total, prev.total)
		// 协议允许省略 usage。空读数不能抹去已记账的基线。
		if total.InputTokens == 0 && total.OutputTokens == 0 && total.CacheReadInputTokens == 0 {
			total = prev.total
		}
	}
	u.Model = eff.Model
	normalEnd = sessionErr == nil && !timedOut
	if canResume && normalEnd && result.sessionID != "" {
		cell.session = &sessionRef{total: total, id: result.sessionID, role: roleFor(cell), root: cfg.Root, agent: eff}
	}
	switch {
	case timedOut:
		tail = timeoutTail(budgetCut, eff.MaxWallMinutes, out)
	case sessionErr != nil:
		tail = sessionErr.Error() + "\n" + lastLines(string(out), 20)
	default:
		tail = lastLines(message, 20)
		if req.schema != nil || cfg.Goal != nil && (cell.Kind == "plan" || cell.ReviewOf != "") {
			tail = message
		}
	}
	var exitPtr *int
	if !timedOut {
		exitPtr = &code
	}
	header := "agent: " + cell.Title + "\nrole: " + roleFor(cell) + " provider: " + eff.Provider + " model: " + eff.Model + "\nprompt bytes: " + fmt.Sprint(len(prompt))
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

// builtinRoles 内置角色名；agents 段可按同名覆盖其行为，未配置=纯回落。
var builtinRoles = map[string]bool{"worker": true, "planner": true}

// RoleKnown 角色是否存在（内置或注册表）。
func RoleKnown(cfg Config, role string) bool {
	return builtinRoles[role] || cfg.Agents[role] != nil
}

// roleNames 去重后的已注册角色清单（内置 + 项目自定义）。
func roleNames(cfg Config) []string {
	names := make([]string, 0, len(cfg.Agents)+2)
	for name := range builtinRoles {
		names = append(names, name)
	}
	for name, ov := range cfg.Agents {
		if !builtinRoles[name] && ov != nil {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func registeredRoles(cfg Config) string { return strings.Join(roleNames(cfg), ",") }

func roleRoutes(cfg Config) string {
	var routes []string
	for _, name := range roleNames(cfg) {
		a := effectiveAgent(cfg, &Cell{Agent: name})
		label := name + "=" + a.Provider
		if a.Model != "" {
			label += "/" + a.Model
		}
		if a.Sandbox != "" {
			label += " (" + a.Sandbox + ")"
		}
		if a.MCPAllow != nil {
			label += " mcp=[" + strings.Join(a.MCPAllow, ",") + "]"
		}
		routes = append(routes, label)
	}
	return strings.Join(routes, ", ")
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
	// 切换 CLI 时只沿用时间与上下文限制，防止模型、工具权限、额外参数串到另一个后端。
	if ov.Provider != nil && *ov.Provider != base.Provider {
		next := AgentCfg{Provider: *ov.Provider, MaxWallMinutes: base.MaxWallMinutes, QuietMinutes: base.QuietMinutes, ContextChars: base.ContextChars}
		switch next.Provider {
		case "codex":
			next.Cmd = "codex exec"
			next.Sandbox = "workspace-write"
		case "claude":
			next.Cmd = "claude -p"
			next.MaxTurns = defaultMaxTurns
			next.BundledSkills = true
		}
		base = next
	}
	if ov.Transport != nil {
		base.Transport = *ov.Transport
	}
	if ov.TransportProvider != nil {
		base.TransportProvider = *ov.TransportProvider
	}
	if ov.Sandbox != nil {
		base.Sandbox = *ov.Sandbox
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
	if ov.SubagentMCP != nil {
		base.SubagentMCP = ov.SubagentMCP
	}
	if ov.SubagentModels != nil {
		base.SubagentModels = ov.SubagentModels
	}
	if ov.RetryModel != nil {
		base.RetryModel = *ov.RetryModel
	}
	if ov.ResumeInputLimit != nil {
		base.ResumeInputLimit = *ov.ResumeInputLimit
	}
	if ov.ContextChars != nil {
		base.ContextChars = *ov.ContextChars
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
	a := applyOverrides(cfg.Agent, cfg.Agents[roleFor(cell)])
	// 只在验收红后切换。基础设施重试不改变模型，显式逐格指定始终优先。
	if cell.Model != "" {
		a.Model = cell.Model
	} else if cell.Retries > 0 && a.RetryModel != "" {
		a.Model = a.RetryModel
	}
	return a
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
	data, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return assets.Files.ReadFile("rules.md")
	}
	return data, err
}
