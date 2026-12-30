// autoloop.json 的加载与校验。
// 校验逐条累积、一次全列，不带病启动。
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var legacyBudgetWarning sync.Once

// AgentCfg 是每格短会话的调用参数。
type AgentCfg struct {
	Transport         string              `json:"transport,omitempty"`
	TransportProvider string              `json:"transport_provider,omitempty"`
	RetryModel        string              `json:"retry_model"`
	ContextChars      int                 `json:"context_chars"`
	ResumeInputLimit  int64               `json:"resume_input_limit,omitempty"`
	SubagentMCP       map[string][]string `json:"subagent_mcp"`
	SubagentModels    map[string]string   `json:"subagent_models"`
	Provider          string              `json:"provider"`
	Sandbox           string              `json:"sandbox"`
	Cmd               string              `json:"cmd"`
	MaxTurns          int                 `json:"max_turns"`
	PermissionMode    string              `json:"permission_mode"`
	AllowedTools      []string            `json:"allowed_tools"`
	DisallowedTools   []string            `json:"disallowed_tools"`
	Model             string              `json:"model"`            // 全局模型；空=不传。cell.Model 可逐格覆盖
	MCPAllow          []string            `json:"mcp_allow"`        // 缺省沿用 CLI，显式空数组禁用全部配置服务
	BundledSkills     bool                `json:"bundled_skills"`   // true=不干预（缺省）；false=驱动器生成 settings 关掉内置技能
	ExtraArgs         []string            `json:"extra_args"`       // 逐字追加到 spawn 参数末尾（内置旗标之后）；逃生舱
	MaxWallMinutes    int                 `json:"max_wall_minutes"` // 墙钟预算（分钟），0=off；到点杀会话按失败重试
	QuietMinutes      int                 `json:"quiet_minutes"`    // 无 tool_use 静默告警阈值（分钟），0=off
	RulesFile         string              `json:"-"`                // 角色生效的纪律册路径；由角色覆盖解析，序列化不落盘
}

// AdmitCfg 是机器守护命令与等待口径。
type AdmitCfg struct {
	Cmd         string `json:"cmd"`
	IntervalSec int    `json:"interval_sec"`
	MaxWaitSec  int    `json:"max_wait_sec"`
}

// Config 是 autoloop.json 的解析结果。
type Config struct {
	WXBot          string `json:"wxbot,omitempty"`
	PushPlus       *PushPlusConfig
	StandardsFiles []string
	QualityChecks  map[string]string
	DefaultVerify  string
	Goal           *GoalConfig
	Workdir        string
	Binding        string
	Shell          string
	Root           string // 项目根由 projectRoot 解析（绝对路径）；格子命令与会话的 cwd
	Env            map[string]string
	Agent          AgentCfg
	Admit          *AdmitCfg
	Preflight      []string
	MinWindow      int
	MaxAttempts    int
	MaxRetries     int
	LessonsFile    string               // 踩坑本路径；空=不注入。每次 spawn 前现读，改了即时生效
	RulesFile      string               // 规则文件路径；空=沿用 exeDir/../rules.md 现状。三个知识文件里最后一个进配置的
	RetroEvery     int                  // 每完成 N 格插一格复盘；0=关（缺省）。全部项目级配置，autoloop.json 里的键
	MaxRetros      int                  // 整次 run 复盘插入上限；0=不限（仍有全局 max_attempts 兜底）
	Notify         string               // 通知命令；空=关。事件一行 JSON 从 stdin 交给它，cwd 在项目根
	Progress       *ProgressConfig      `json:"-"` // 展示选项不参与执行约定编号
	ReportMinutes  int                  // 定期进度报告墙钟间隔（分钟）；0=关
	VerifyTimeout  time.Duration        // verify 墙钟上限；0=缺省 300s。长验收（两遍幂等脚本）按项目配大
	Agents         map[string]*rawAgent // 角色注册表；worker/planner 内置角色可在此覆盖，模型分层也归这里
}

// permissionModes 是无人值守可用的权限模式白名单。
// default/manual/plan 不收：无人在场的循环要么逐条分类放行，要么预先锁定。
var permissionModes = map[string]bool{
	"auto": true, "acceptEdits": true, "dontAsk": true, "bypassPermissions": true,
}

// 缺省值（台账 Task2 裁决）：键缺席时取此值，出现时按边界校验。
const (
	defaultMinWindow   = 0
	defaultMaxAttempts = 1000
	defaultMaxRetries  = 3
	defaultMaxTurns    = 200
)

type rawConfig struct {
	WXBot            string               `json:"wxbot"`
	PushPlus         *PushPlusConfig      `json:"pushplus"`
	StandardsFiles   []string             `json:"standards_files"`
	QualityChecks    map[string]string    `json:"quality_checks"`
	DefaultVerify    string               `json:"default_verify"`
	Goal             *GoalConfig          `json:"goal"`
	Workdir          *string              `json:"workdir"`
	Binding          *string              `json:"binding"`
	Shell            *string              `json:"shell"`
	Env              map[string]string    `json:"env"`
	Agent            *rawAgent            `json:"agent"`
	Admit            *rawAdmit            `json:"admit"`
	Preflight        []string             `json:"preflight"`
	MinWindow        *int                 `json:"min_window"`
	MaxAttempts      *int                 `json:"max_attempts"`
	MaxRetries       *int                 `json:"max_retries"`
	LessonsFile      *string              `json:"lessons_file"`
	RulesFile        *string              `json:"rules_file"`
	RetroEvery       *int                 `json:"retro_every"`
	MaxRetros        *int                 `json:"max_retros"`
	Notify           *string              `json:"notify"`
	Progress         ProgressConfig       `json:"progress"`
	ReportMinutes    *int                 `json:"report_minutes"`
	VerifyTimeoutSec *int                 `json:"verify_timeout_sec"`
	Agents           map[string]*rawAgent `json:"agents"` // 角色注册表：角色名 → agent 段的稀疏覆盖
}

type rawAgent struct {
	Transport         *string             `json:"transport"`
	TransportProvider *string             `json:"transport_provider"`
	RetryModel        *string             `json:"retry_model"`
	ContextChars      *int                `json:"context_chars"`
	ResumeInputLimit  *int64              `json:"resume_input_limit,omitempty"`
	SubagentMCP       map[string][]string `json:"subagent_mcp"`
	SubagentModels    map[string]string   `json:"subagent_models"`
	Provider          *string             `json:"provider"`
	Sandbox           *string             `json:"sandbox"`
	Cmd               *string             `json:"cmd"`
	MaxTurns          *int                `json:"max_turns"`
	PermissionMode    *string             `json:"permission_mode"`
	AllowedTools      []string            `json:"allowed_tools"`
	DisallowedTools   []string            `json:"disallowed_tools"`
	ExtraArgs         []string            `json:"extra_args"`
	MaxWallMinutes    *int                `json:"max_wall_minutes"`
	QuietMinutes      *int                `json:"quiet_minutes"`
	Model             *string             `json:"model"`
	MCPAllow          []string            `json:"mcp_allow"`
	BundledSkills     *bool               `json:"bundled_skills"`
	RulesFile         *string             `json:"rules_file"` // 角色专用纪律册；仅 agents 段用，全局 agent 段不认
}

// agentKnownKeys 是 agent 段与 agents 角色覆盖共用的合法键。
var agentKnownKeys = map[string]bool{
	"transport": true, "transport_provider": true, "provider": true, "sandbox": true, "cmd": true, "max_turns": true, "permission_mode": true, "allowed_tools": true,
	"disallowed_tools": true, "extra_args": true, "max_wall_minutes": true,
	"quiet_minutes": true, "model": true, "mcp_allow": true, "bundled_skills": true,
	"rules_file": true, "retry_model": true, "context_chars": true, "resume_input_limit": true, "subagent_models": true, "subagent_mcp": true,
}

type rawAdmit struct {
	Cmd         *string `json:"cmd"`
	IntervalSec *int    `json:"interval_sec"`
	MaxWaitSec  *int    `json:"max_wait_sec"`
}

// LoadConfig 读并校验配置文件；错误全部累积后一次返回。
func LoadConfig(path string) (Config, error) {
	return loadConfig(path, false)
}

// 仅 status、queue list 和 stop 可查看或停止旧的混合配置。
func loadConfig(path string, inspect bool) (Config, error) {
	root, err := configRoot(path)
	if err != nil {
		return Config{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	var errs []string
	var raw rawConfig
	raw.Progress = defaultProgress()
	if err := json.Unmarshal(data, &raw); err != nil {
		return Config{}, fmt.Errorf("config: invalid JSON: %w", err)
	}
	// 未知顶层键单独扫一遍：结构化解码会静默丢掉拼错的键
	var keys map[string]any
	if err := json.Unmarshal(data, &keys); err != nil {
		return Config{}, fmt.Errorf("config: invalid JSON: %w", err)
	}
	known := map[string]bool{
		"workdir": true, "binding": true, "shell": true, "env": true, "agent": true,
		"standards_files": true, "quality_checks": true, "admit": true, "preflight": true, "min_window": true, "max_attempts": true, "max_retries": true,
		"lessons_file": true, "rules_file": true,
		"retro_every": true, "max_retros": true, "notify": true, "pushplus": true, "wxbot": true, "progress": true, "report_minutes": true, "max_cost_usd": true, "verify_timeout_sec": true,
		"default_verify": true, "agents": true, "goal": true,
	}
	if _, legacy := keys["max_cost_usd"]; legacy {
		legacyBudgetWarning.Do(func() {
			fmt.Fprintln(os.Stderr, "warning: max_cost_usd has been removed and is ignored; use max_wall_minutes and max_attempts")
		})
	}
	for k := range keys {
		if !known[k] {
			errs = append(errs, fmt.Sprintf("unknown key %q", k))
		}
	}
	// 嵌套对象同样扫未知键：拼错的 agent.max_turms 会被结构化解码静默丢掉——
	// 比如 max_wall_minute 少个 s，预算闸就悄悄失效了
	globalAgentKnown := map[string]bool{}
	for k := range agentKnownKeys {
		if k != "rules_file" { // 纪律册覆盖只属于 agents 角色，全局 agent 段不认
			globalAgentKnown[k] = true
		}
	}
	nested := []struct {
		name  string
		value any
		known map[string]bool
	}{
		{"progress", keys["progress"], map[string]bool{"current": true, "recent": true, "upcoming": true, "titles": true, "summary": true, "reasons": true}},
		{"pushplus", keys["pushplus"], map[string]bool{"instance": true, "targets": true}},
		{"agent", keys["agent"], globalAgentKnown},
		{"goal", keys["goal"], map[string]bool{"require_distinct_models": true, "milestones": true, "defer_if_clean": true, "review": true, "task_checks": true, "task_preflight": true, "task_prepare": true, "objective": true, "verify": true, "checks": true, "direction": true, "max_rounds": true, "max_stalled": true}},
		{"admit", keys["admit"], map[string]bool{
			"cmd": true, "interval_sec": true, "max_wait_sec": true,
		}},
	}
	if goal, ok := keys["goal"].(map[string]any); ok {
		if review, ok := goal["review"].(map[string]any); ok {
			for k := range review {
				switch k {
				case "agent", "regression", "snapshot", "evidence", "max_revisions":
				default:
					errs = append(errs, "goal.review: unknown key "+k)
				}
			}
		}
	}
	for _, n := range nested {
		if m, ok := n.value.(map[string]any); ok {
			for k := range m {
				if (k == "mcp_allow" || k == "subagent_mcp") && m[k] == nil {
					errs = append(errs, n.name+"."+k+": null is not a policy")
				}
				if n.name == "progress" && m[k] == nil {
					errs = append(errs, "progress."+k+": null is invalid")
				}
				if !n.known[k] {
					errs = append(errs, fmt.Sprintf("%s: unknown key %q", n.name, k))
				}
			}
		}
	}
	// agents 角色注册表：逐角色扫未知键
	if roleMap, ok := keys["agents"].(map[string]any); ok {
		for role, obj := range roleMap {
			if m, ok := obj.(map[string]any); ok {
				for k := range m {
					if (k == "mcp_allow" || k == "subagent_mcp") && m[k] == nil {
						errs = append(errs, "agents."+role+"."+k+": null is not a policy")
					}
					if !agentKnownKeys[k] {
						errs = append(errs, fmt.Sprintf("agents.%s: unknown key %q", role, k))
					}
				}
			}
		}
	}

	cfg := Config{
		MinWindow:   defaultMinWindow,
		MaxAttempts: defaultMaxAttempts,
		MaxRetries:  defaultMaxRetries,
	}
	if raw.Workdir == nil || *raw.Workdir == "" {
		errs = append(errs, "workdir: required")
	} else {
		cfg.Workdir = *raw.Workdir
	}
	if raw.Binding == nil || *raw.Binding == "" {
		errs = append(errs, "binding: required")
	} else {
		cfg.Binding = *raw.Binding
	}
	if raw.Shell == nil || *raw.Shell == "" {
		errs = append(errs, "shell: required")
	} else {
		cfg.Shell = *raw.Shell
	}
	cfg.DefaultVerify = raw.DefaultVerify
	cfg.Goal = raw.Goal
	if cfg.Goal != nil && cfg.DefaultVerify != "" {
		errs = append(errs, "default_verify conflicts with goal.verify")
	}
	if cfg.Goal != nil {
		if err := cfg.Goal.validate(); err != nil {
			errs = append(errs, err.Error())
		}
	}
	cfg.Env = raw.Env
	cfg.Preflight = raw.Preflight
	cfg.StandardsFiles = raw.StandardsFiles
	cfg.QualityChecks = raw.QualityChecks
	for _, cmd := range cfg.Preflight {
		if strings.TrimSpace(cmd) == "" {
			errs = append(errs, "preflight: blank command")
		}
	}
	for _, path := range cfg.StandardsFiles {
		if strings.TrimSpace(path) == "" {
			errs = append(errs, "standards_files: blank path")
		}
	}
	for name, cmd := range cfg.QualityChecks {
		if strings.TrimSpace(name) == "" || strings.TrimSpace(cmd) == "" {
			errs = append(errs, "quality_checks: blank name or command")
		}
	}

	if raw.MinWindow != nil {
		if *raw.MinWindow != 0 && *raw.MinWindow < 2 {
			errs = append(errs, fmt.Sprintf("min_window: must be 0 or >= 2, got %d", *raw.MinWindow))
		} else {
			cfg.MinWindow = *raw.MinWindow
		}
	}
	if raw.MaxAttempts != nil {
		if *raw.MaxAttempts < 1 {
			errs = append(errs, fmt.Sprintf("max_attempts: must be >= 1, got %d", *raw.MaxAttempts))
		} else {
			cfg.MaxAttempts = *raw.MaxAttempts
		}
	}
	if raw.MaxRetries != nil {
		if *raw.MaxRetries < 1 {
			errs = append(errs, fmt.Sprintf("max_retries: must be >= 1, got %d", *raw.MaxRetries))
		} else {
			cfg.MaxRetries = *raw.MaxRetries
		}
	}
	if raw.LessonsFile != nil {
		cfg.LessonsFile = *raw.LessonsFile
	}
	if raw.RulesFile != nil {
		cfg.RulesFile = *raw.RulesFile
	}
	// 复盘与通知（第 15/16 节）：0 值即关，只拦负数
	if raw.RetroEvery != nil {
		if *raw.RetroEvery < 0 {
			errs = append(errs, fmt.Sprintf("retro_every: must be >= 0, got %d", *raw.RetroEvery))
		} else {
			cfg.RetroEvery = *raw.RetroEvery
		}
	}
	if raw.MaxRetros != nil {
		if *raw.MaxRetros < 0 {
			errs = append(errs, fmt.Sprintf("max_retros: must be >= 0, got %d", *raw.MaxRetros))
		} else {
			cfg.MaxRetros = *raw.MaxRetros
		}
	}
	cfg.WXBot = raw.WXBot
	if _, exists := keys["wxbot"]; exists && !pushName.MatchString(cfg.WXBot) {
		errs = append(errs, "wxbot: 实例名限 1 至 48 位字母、数字、短横线或下划线")
	}
	cfg.PushPlus = raw.PushPlus
	if cfg.PushPlus != nil {
		if err := cfg.PushPlus.validate(); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if raw.Notify != nil {
		cfg.Notify = *raw.Notify // 空串与缺席同义：通知关
	}
	if value, ok := keys["progress"]; ok && value == nil {
		errs = append(errs, "progress: expected object")
	}
	if raw.Progress.Recent < 0 || raw.Progress.Recent > 20 || raw.Progress.Upcoming < 0 || raw.Progress.Upcoming > 20 {
		errs = append(errs, "progress.recent and progress.upcoming must be 0..20")
	}
	cfg.Progress = &raw.Progress
	if raw.ReportMinutes != nil {
		if *raw.ReportMinutes < 0 {
			errs = append(errs, fmt.Sprintf("report_minutes: must be >= 0, got %d", *raw.ReportMinutes))
		} else {
			cfg.ReportMinutes = *raw.ReportMinutes
		}
	}
	if raw.VerifyTimeoutSec != nil {
		if *raw.VerifyTimeoutSec <= 0 {
			errs = append(errs, "verify_timeout_sec must be positive")
		} else {
			cfg.VerifyTimeout = time.Duration(*raw.VerifyTimeoutSec) * time.Second
		}
	}
	cfg.Agents = raw.Agents
	if g := cfg.Goal; g != nil && g.Review != nil && cfg.Agents[g.Review.Agent] == nil {
		errs = append(errs, "goal.review.agent: register a dedicated reviewer in agents")
	}

	if raw.Agent == nil {
		errs = append(errs, "agent: required")
	} else {
		cfg.Agent = applyOverrides(AgentCfg{Provider: "claude", MaxTurns: defaultMaxTurns, BundledSkills: true}, raw.Agent)
		if !inspect {
			if err := singleProvider(cfg); err != nil {
				errs = append(errs, err.Error())
			}
		}
		errs = append(errs, agentErrors("agent", cfg.Agent, raw.Agent)...)
		for role, ov := range cfg.Agents {
			if ov != nil {
				a := applyOverrides(cfg.Agent, ov)
				errs = append(errs, agentErrors("agents."+role, a, ov)...)
			}
		}

	}

	if cfg.Goal != nil && cfg.Goal.RequireDistinctModels {
		if err := modelSeparation(cfg); err != nil {
			errs = append(errs, "goal.require_distinct_models: "+err.Error())
		}
	}
	if raw.Admit != nil {
		a := AdmitCfg{}
		need := false
		if raw.Admit.Cmd == nil || *raw.Admit.Cmd == "" {
			need = true
		} else {
			a.Cmd = *raw.Admit.Cmd
		}
		if raw.Admit.IntervalSec == nil || *raw.Admit.IntervalSec < 1 {
			need = true
		} else {
			a.IntervalSec = *raw.Admit.IntervalSec
		}
		if raw.Admit.MaxWaitSec == nil || *raw.Admit.MaxWaitSec < 1 {
			need = true
		} else {
			a.MaxWaitSec = *raw.Admit.MaxWaitSec
		}
		if need {
			errs = append(errs, "admit: cmd, interval_sec, max_wait_sec all required when admit is present")
		} else {
			cfg.Admit = &a
		}
	}

	if len(errs) > 0 {
		return Config{}, fmt.Errorf("config has %d problem(s):\n  - %s", len(errs), joinErrors(errs))
	}
	// 项目根由 projectRoot 解析：格子命令、短会话、preflight 都以它为 cwd，
	// 相对路径（绑定里的管线命令、补格 queue add 的 -c）全部落在这里
	cfg.Root = root
	// 相对路径以项目根为基准——从任何目录调 run/status 都指向同一份状态
	for _, p := range []*string{&cfg.Workdir, &cfg.Binding, &cfg.RulesFile, &cfg.LessonsFile} {
		if *p != "" && !filepath.IsAbs(*p) {
			*p = filepath.Join(cfg.Root, *p)
		}
	}
	rel, err := filepath.Rel(filepath.Join(root, ".autoloop", "state"), cfg.Workdir)
	if err != nil || !filepath.IsLocal(rel) {
		return Config{}, fmt.Errorf("%s (workdir=%s)", migration, cfg.Workdir)
	}
	// 角色专用纪律册同口径
	for _, ov := range cfg.Agents {
		if ov != nil && ov.RulesFile != nil && *ov.RulesFile != "" && !filepath.IsAbs(*ov.RulesFile) {
			*ov.RulesFile = filepath.Join(cfg.Root, *ov.RulesFile)
		}
	}
	return cfg, nil
}

func joinErrors(errs []string) string {
	out := ""
	for i, e := range errs {
		if i > 0 {
			out += "\n  - "
		}
		out += e
	}
	return out
}

// verifyTimeout verify 闸门的墙钟上限：配置优先，缺省 300s。
func verifyTimeout(c Config) time.Duration {
	if c.VerifyTimeout > 0 {
		return c.VerifyTimeout
	}
	return 300 * time.Second
}

// verifyFailNote verify 红的机器可读原因行：超时必带闸门上限值——
// 裸 exit=-1 与真失败同码，红因得靠侦探挖（真实项目两遍幂等验收三连红实证）。
func verifyFailNote(timedOut bool, code int, limit time.Duration) string {
	if timedOut {
		return fmt.Sprintf("verify timeout (limit %s)", limit)
	}
	return fmt.Sprintf("verify exit=%d", code)
}

// reloadHot 对同一份配置先核对执行约定，再合并允许运行时更新的字段。
func reloadHot(cfg *Config, path string, checks ...func(Config) error) error {
	fresh, err := LoadConfig(path)
	if err != nil {
		return err
	}
	for _, check := range checks {
		if err := check(fresh); err != nil {
			return err
		}
	}
	if cfg.Agent.Provider != fresh.Agent.Provider {
		return fmt.Errorf("agent.provider changed: restart required")
	}
	// 热载后底座仍用启动值，校验真正生效的组合，防止收窄父名单后子角色越界。
	base := cfg.Agent
	base.MCPAllow = fresh.Agent.MCPAllow
	base.SubagentMCP = fresh.Agent.SubagentMCP
	if err := validateMCPPolicy(base); err != nil {
		return err
	}
	for role, ov := range fresh.Agents {
		if err := validateMCPPolicy(applyOverrides(base, ov)); err != nil {
			return fmt.Errorf("agents.%s: %w", role, err)
		}
	}
	cfg.VerifyTimeout = fresh.VerifyTimeout
	cfg.RetroEvery = fresh.RetroEvery
	cfg.MaxRetros = fresh.MaxRetros
	cfg.MinWindow = fresh.MinWindow
	cfg.Notify = fresh.Notify
	cfg.Progress = fresh.Progress
	cfg.ReportMinutes = fresh.ReportMinutes
	cfg.Agents = fresh.Agents
	cfg.Agent = base
	return nil
}

// 对合并后的角色也做校验，避免某个角色绕过底座的权限与预算约束。
func agentErrors(path string, a AgentCfg, raw *rawAgent) []string {
	var errs []string
	problem := func(msg string) { errs = append(errs, path+"."+msg) }
	if err := validateTransport(a); err != nil {
		problem(err.Error())
	}
	if err := validateMCPPolicy(a); err != nil {
		problem(err.Error())
	}
	if a.ResumeInputLimit < 0 {
		problem("resume_input_limit: must be >= 0")
	}
	if a.ContextChars < 0 {
		problem("context_chars: must be >= 0")
	}
	if a.RetryModel != "" && !validModelID(a.RetryModel) {
		problem("retry_model: invalid model name")
	}
	for role, model := range a.SubagentModels {
		if _, ok := helperRoles[role]; !ok {
			problem("subagent_models." + role + ": expected lookup, coder or reviewer")
		} else if !validModelID(model) || model == "inherit" {
			problem("subagent_models." + role + ": explicit model required")
		}
	}
	if strings.TrimSpace(a.Cmd) == "" {
		problem("cmd: required")
	}
	if a.MaxWallMinutes < 0 {
		problem("max_wall_minutes: must be >= 0")
	}
	if a.QuietMinutes < 0 {
		problem("quiet_minutes: must be >= 0")
	}
	switch a.Provider {
	case "claude":
		if a.PermissionMode == "" {
			problem("permission_mode: required")
		} else if !permissionModes[a.PermissionMode] {
			problem("permission_mode: not allowed (auto|acceptEdits|dontAsk|bypassPermissions)")
		}
		if a.MaxTurns < 1 {
			problem("max_turns: must be >= 1")
		}
		if raw.Sandbox != nil {
			problem("sandbox: only supported by codex")
		}
	case "codex":
		if a.Sandbox != "read-only" && a.Sandbox != "workspace-write" {
			problem("sandbox: expected read-only or workspace-write")
		}
		if raw.PermissionMode != nil || raw.MaxTurns != nil || raw.BundledSkills != nil || raw.AllowedTools != nil || raw.DisallowedTools != nil {
			problem("provider: codex does not support permission_mode, max_turns, bundled_skills, allowed_tools or disallowed_tools")
		}
	default:
		problem("provider: expected claude or codex")
	}
	return errs
}
