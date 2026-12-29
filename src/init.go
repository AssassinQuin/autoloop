// init 子命令：新项目接入的一条命令。探测本机能力（claude/shell/MCP/插件），
// 生成 autoloop.json 骨架与知识文件骨架。已有配置一律不碰——改配置是人的事。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// bindingTemplatePath 插件自带的绑定模板：bin/autoloop → ../docs/binding-template.md。
// 函数变量：测试注入临时模板。
var bindingTemplatePath = func(selfExe string) string {
	return filepath.Join(filepath.Dir(selfExe), "..", "docs", "binding-template.md")
}

// agentTemplateDir 插件自带的子 agent 种子模板目录：bin/autoloop → ../templates/agents/。
// 文件即注册表的数据源：模板里 __STACK__/__TEST_CMD__ 占位由 init 按项目栈替换。
// 函数变量：测试注入临时目录。
var agentTemplateDir = func(selfExe string) string {
	return filepath.Join(filepath.Dir(selfExe), "..", "templates", "agents")
}

func cmdInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	objective := fs.String("goal", "", "目标模式的固定目标")
	verify := fs.String("verify", "", "最终验收命令（0 达标，1 未达标）")
	direction := fs.String("direction", "", "SCORE 指标优化方向 min|max")
	provider := fs.String("provider", "claude", "claude or codex")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || (*provider != "claude" && *provider != "codex") {
		return fmt.Errorf("usage: init [--provider claude|codex] [--goal objective --verify command [--direction min|max]]")
	}
	var goal *GoalConfig
	if *objective != "" || *verify != "" || *direction != "" {
		goal = &GoalConfig{Objective: *objective, Verify: *verify, Direction: *direction}
		if err := goal.validate(); err != nil {
			return err
		}
	}
	cfgAbs, err := filepath.Abs(cfgPath)
	if err != nil {
		return err
	}
	root := filepath.Dir(cfgAbs)
	if _, err := os.Stat(cfgAbs); err == nil {
		return fmt.Errorf("init: %s already exists — init never overwrites; edit it or run validate", cfgAbs)
	}

	// —— 探测本机能力 ——
	selfExe, _ := os.Executable()
	var mcpNames, plugins []string
	claudeForm := "unresolved"
	if *provider == "claude" {
		if _, form, err := ResolveClaude(); err == nil {
			claudeForm = form
		}
		mcpNames = availableMCPServers()
		plugins = installedPlugins()
	}
	shell := "/bin/bash"
	if runtime.GOOS == "windows" {
		shell = "cmd"
	}

	// —— 生成配置骨架（键序稳定：用结构体不用 map）——
	cfg := struct {
		Goal      *GoalConfig   `json:"goal,omitempty"`
		Workdir   string        `json:"workdir"`
		Binding   string        `json:"binding"`
		Shell     string        `json:"shell"`
		MinWindow int           `json:"min_window"`
		Preflight []string      `json:"preflight"`
		Agent     agentScaffold `json:"agent"`
		Agents    struct{}      `json:"agents"`
	}{}
	cfg.Workdir = filepath.ToSlash(filepath.Join("private", "autoloop"))
	cfg.Goal = goal
	if goal != nil {
		cfg.Workdir = filepath.ToSlash(filepath.Join("private", "autoloop", filepath.Base(cfgAbs)+".goal"))
		if _, err := os.Stat(filepath.Join(root, cfg.Workdir)); !os.IsNotExist(err) {
			return fmt.Errorf("goal workdir already exists or inaccessible: %s", cfg.Workdir)
		}
	}
	cfg.Binding = filepath.ToSlash(filepath.Join(cfg.Workdir, "binding.md"))
	cfg.Shell = shell
	cfg.MinWindow = 5
	cfg.Preflight = []string{}
	cfg.Agent = agentScaffold{
		Cmd: "claude -p", PermissionMode: "auto", MaxTurns: 200, QuietMinutes: 10,
		DisallowedTools: []string{"AskUserQuestion"}, MCPAllow: mcpNames, BundledSkills: new(bool),
	}
	if *provider == "codex" {
		cfg.Agent = agentScaffold{Provider: "codex", Cmd: "codex exec", Sandbox: "workspace-write", MaxWallMinutes: 40, QuietMinutes: 10}
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(cfgAbs, append(data, '\n'), 0o644); err != nil {
		return err
	}

	// —— 知识文件骨架 ——
	workdir := filepath.Join(root, cfg.Workdir)
	if err := os.MkdirAll(workdir, 0o755); err != nil {
		return err
	}
	bindingPath := filepath.Join(workdir, "binding.md")
	if err := writeBindingScaffold(bindingPath, selfExe); err != nil {
		return err
	}
	coderRules := filepath.Join(workdir, "rules-coder.md")
	if err := os.WriteFile(coderRules, []byte(coderRulesScaffold), 0o644); err != nil {
		return err
	}

	// —— 报告 ——
	var b strings.Builder
	fmt.Fprintf(&b, "init: 骨架就绪\n  配置：%s\n  绑定：%s\n  代码角色纪律册：%s（单元测试是第一交付物）\n", cfgAbs, bindingPath, coderRules)
	if *provider == "claude" {
		stacks := scanStacks(root)
		agentDir := filepath.Join(root, ".claude", "agents")
		generated, skipped, err := writeProjectAgents(selfExe, agentDir, stacks)
		if err != nil {
			return err
		}

		fmt.Fprintf(&b, "  claude：%s 形态；shell：%s\n", claudeForm, shell)
		fmt.Fprintf(&b, "  可用 MCP（已写进 agent.mcp_allow，机器有什么挂什么）：%s\n", strings.Join(mcpNames, ", "))
		fmt.Fprintf(&b, "  已装插件（可作子 agent 能力源）：%s\n", strings.Join(plugins, ", "))
		if len(stacks) > 0 {
			fmt.Fprintf(&b, "  项目栈（%s）：%s\n", strings.Join(stacks, "/"), strings.Join(stacks, "/"))
		}
		fmt.Fprintf(&b, "  项目子 agent（.claude/agents 即注册表，格子会话经 Agent 工具派发；增删改文件即注册，能力归项目装配）：%s\n", agentGenSummary(generated, skipped))
	} else {
		fmt.Fprintf(&b, "  codex exec：workspace-write；shell：%s\n", shell)
	}
	b.WriteString("下一步（都由项目自己定，init 不预设）：\n")
	if goal != nil {
		fmt.Fprintf(&b, "  1. 目标模式：%s。核对验收脚本和项目约束，首次 run 自动测基线和规划，无需手工入队。\n", goal.Objective)
	} else {
		b.WriteString("  1. 填绑定文件的排产路线（全绿定义 + 任务来源 + 后台启动方式）\n")
	}
	b.WriteString("  2. agent.model 选执行模型；agents 注册表按需配规划/执行分层（内置 worker/planner 角色各给 model 即分层）与角色纪律册\n")
	fmt.Fprintf(&b, "  3. autoloop -c %s validate  →  autoloop -c %s run\n", quoteIfNeeded(cfgAbs), quoteIfNeeded(cfgAbs))
	fmt.Print(b.String())
	return nil
}

// scanStacks 识别项目技术栈：按特征文件判断，命中即返回标签。
// 只做「最小必要」识别——栈标签只用于给子 agent 配对测试命令。
func scanStacks(root string) []string {
	var stacks []string
	add := func(markers []string, tag string) {
		for _, m := range markers {
			if _, err := os.Stat(filepath.Join(root, m)); err == nil {
				stacks = append(stacks, tag)
				return
			}
		}
	}
	add([]string{"go.mod"}, "go")
	add([]string{"package.json"}, "node")
	add([]string{"pyproject.toml", "requirements.txt", "setup.py"}, "python")
	add([]string{"Cargo.toml"}, "rust")
	add([]string{"pom.xml", "build.gradle", "build.gradle.kts"}, "java")
	return stacks
}

// stackTestCmd 各栈的单测命令——子 agent 纪律里「先写失败测试」的落点。
var stackTestCmd = map[string]string{
	"go":     "cd <module> && go test ./...",
	"node":   "npm test",
	"python": "pytest",
	"rust":   "cargo test",
	"java":   "mvn test",
}

// projectAgentSpec 子 agent 种子的注册条目：这里只定名字、一句职责与最小纪律；
// 能力（用什么 MCP、skill、tools 白名单）归项目改文件装配——改能力不进 Go。
type projectAgentSpec struct {
	role       string // autoloop- 前缀后的角色名
	desc       string // frontmatter 一句职责
	discipline string // 核心纪律行；%s = 该栈测试命令
}

// projectAgentSpecs init 播种的注册表。.claude/agents 目录本身才是注册表：
// 项目要别的角色/能力，直接增删改这里的 .md 文件，无需动 autoloop。
var projectAgentSpecs = []projectAgentSpec{
	{role: "coder", desc: "实现最小可测改动", discipline: "单元测试是第一交付物：先写失败测试，再实现到 %s 通过。"},
	{role: "reviewer", desc: "审查改动正确性与惯例一致性", discipline: "只报告可验证的问题，给文件与行号；不直接改代码。"},
}

// projectAgentBody 种子模板缺席时的兜底正文（正式内容在 templates/agents/）。
// name 已带 autoloop- 前缀；不写 tools 白名单，能力装配归项目改文件。
func projectAgentBody(spec projectAgentSpec, stack string) string {
	testCmd, ok := stackTestCmd[stack]
	if !ok {
		testCmd = "按项目惯例跑测试"
	}
	name := "autoloop-" + spec.role
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "name: %s\n", name)
	fmt.Fprintf(&b, "description: %s（%s 项目）。仅供 autoloop 循环的格子会话派发，普通会话勿自动调用。\n", spec.desc, stack)
	b.WriteString("---\n\n")
	fmt.Fprintf(&b, "你是 autoloop 循环为本项目准备的 %s 子 agent，由格子会话派发；普通会话不要主动用。\n\n", spec.role)
	b.WriteString("- 先读任务与相关代码再动手；改动最小化，不顺手重构。\n")
	fmt.Fprintf(&b, "- %s\n", fmt.Sprintf(spec.discipline, testCmd))
	b.WriteString("- 错误显性上报，严禁吞掉或默认成功。\n")
	b.WriteString("- 能力装配归项目：本文件未设 tools 白名单，机器上的 MCP 工具与 skill 默认全可用；要限定或换能力，直接改写本文件（加 tools、把 MCP/skill 写进职责）。\n")
	return b.String()
}

// projectAgentContent 种子内容：优先插件模板（数据，项目改模板即改种子），
// 缺席回落内置正文。__STACK__/__TEST_CMD__ 按项目栈替换。
func projectAgentContent(selfExe string, spec projectAgentSpec, stack string) (string, error) {
	path := filepath.Join(agentTemplateDir(selfExe), "autoloop-"+spec.role+".md")
	data, err := os.ReadFile(path)
	body := projectAgentBody(spec, stack)
	if err == nil {
		body = string(data)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	testCmd, ok := stackTestCmd[stack]
	if !ok {
		testCmd = "按项目惯例跑测试"
	}
	return strings.ReplaceAll(strings.ReplaceAll(body, "__STACK__", stack), "__TEST_CMD__", testCmd), nil
}

// writeProjectAgents 把最小子 agent 写进 .claude/agents：已有文件一律跳过
// （init 不覆盖项目已有配置）。内容来自插件模板（projectAgentContent）。
// selfExe 供模板定位；返回生成与跳过的名字。
func writeProjectAgents(selfExe, agentDir string, stacks []string) (generated, skipped []string, err error) {
	if len(stacks) == 0 {
		return nil, nil, nil
	}
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		return nil, nil, err
	}
	stack := stacks[0]
	// autoloop- 前缀：与项目自己的子 agent 划清归属——这些只为 autoloop
	// 循环派发而设，普通会话不该误触；细则与能力归项目改文件。
	for _, spec := range projectAgentSpecs {
		name := "autoloop-" + spec.role
		path := filepath.Join(agentDir, name+".md")
		if _, err := os.Stat(path); err == nil {
			skipped = append(skipped, name)
			continue
		}
		content, err := projectAgentContent(selfExe, spec, stack)
		if err != nil {
			return generated, skipped, err
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return generated, skipped, err
		}
		generated = append(generated, name)
	}
	return generated, skipped, nil
}

// agentGenSummary 报告行：生成了什么、跳过了什么（跳过原因必须显性展示）。
func agentGenSummary(generated, skipped []string) string {
	parts := make([]string, 0, 2)
	if len(generated) > 0 {
		parts = append(parts, "生成 "+strings.Join(generated, "/"))
	}
	if len(skipped) > 0 {
		parts = append(parts, "跳过已有 "+strings.Join(skipped, "/"))
	}
	if len(parts) == 0 {
		return "未识别到技术栈，未生成"
	}
	return strings.Join(parts, "；")
}

type agentScaffold struct {
	Provider        string   `json:"provider,omitempty"`
	Sandbox         string   `json:"sandbox,omitempty"`
	MaxWallMinutes  int      `json:"max_wall_minutes,omitempty"`
	Cmd             string   `json:"cmd"`
	PermissionMode  string   `json:"permission_mode,omitempty"`
	MaxTurns        int      `json:"max_turns,omitempty"`
	QuietMinutes    int      `json:"quiet_minutes"`
	DisallowedTools []string `json:"disallowed_tools,omitempty"`
	MCPAllow        []string `json:"mcp_allow,omitempty"`
	BundledSkills   *bool    `json:"bundled_skills,omitempty"`
}

// availableMCPServers 本机可用的 server 名单：user 级 + 全部插件缓存聚合，名字排序。
func availableMCPServers() []string {
	seen := map[string]bool{}
	for n := range readUserMCPServers(userClaudeJSONPath()) {
		seen[n] = true
	}
	for n := range readPluginMCPServers(pluginsCachePath()) {
		seen[n] = true
	}
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// installedPlugins 插件缓存里的 <org>/<插件名> 清单，排序。
func installedPlugins() []string {
	dirs, _ := filepath.Glob(filepath.Join(pluginsCachePath(), "*", "*"))
	names := make([]string, 0, len(dirs))
	for _, d := range dirs {
		names = append(names, filepath.Base(filepath.Dir(d))+"/"+filepath.Base(d))
	}
	sort.Strings(names)
	return names
}

// writeBindingScaffold 铺绑定文件：插件自带模板优先，缺模板落最小占位。
func writeBindingScaffold(path, selfExe string) error {
	if data, err := os.ReadFile(bindingTemplatePath(selfExe)); err == nil && len(data) > 0 {
		return os.WriteFile(path, data, 0o644)
	}
	placeholder := `# 项目绑定文件（init 占位——按 docs/binding-template.md 填全）

## 1. 「全绿」定义
- （preflight 与这里保持一致）

## 2. 管线命令（每格 × 闸门）
| 格 id | 干什么 | 闸门核什么 |

## 3. 路径与口径
- 状态与日志：private/autoloop/

## 4. 排产路线（补格的来源）
任务从哪来：路线文件/清单的位置与读法。补格会话只从这里取任务，不凭空编。

## 5. 后台启动方式
- 驱动器二进制用本项目自有副本（private/autoloop/bin/），不引用其他仓库的 dist。

## 6. 权限与工具
- 无人值守权限模式；至少把提问类工具禁掉。
`
	return os.WriteFile(path, []byte(placeholder), 0o644)
}

// coderRulesScaffold 代码角色纪律册骨架：单元测试是第一交付物（负责人裁决），
// 其余条目项目按自己的惯例填。
const coderRulesScaffold = `# 代码角色纪律册（coder · 项目按惯例改写；通用层 rules.md 依然全文生效）

## 单元测试是第一交付物

- 关键路径**先写测试再写实现**：测试定义行为，实现让测试变绿。
- 每个公开函数：正常路径 + **边界条件**（空/零/极值/并发）+ **错误路径**都要有测试——错误路径没测过，健壮性就没有被证明过。
- 测试断言**行为与读数**（返回值、状态变化、副作用、错误类型），不绑定实现细节——重构不该弄断测试。
- 表驱动覆盖同型分支；一个测试一个失败原因，失败读数能直接定位分支。
- 验证命令里必须含 ` + "`go test`" + `（或项目等价物）跑过的证据，不是「测试写好了」。

## 工程纪律（通用层细则的落点）

- 单一职责：一文件一事、一函数一事。
- 解耦：依赖抽象不摸内部状态；反向依赖即违规。
- 设计模式按项目现有惯例，不硬套新书。
`
