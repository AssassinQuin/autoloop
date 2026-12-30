// init 子命令：新项目接入的一条命令。识别项目栈与本机 CLI，
// 生成 autoloop.json 骨架与知识文件骨架。已有配置一律不碰——改配置是人的事。
package main

import (
	"autoloop"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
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
	wx := fs.String("wxbot", "", "微信 ClawBot 实例名")
	pushInstance := fs.String("pushplus", "", "个人微信通知实例名，默认账号别名 me")
	preferences := fs.String("preferences", "", "项目偏好及来源摘要（不含敏感信息）")
	objective := fs.String("goal", "", "目标模式的固定目标")
	verify := fs.String("verify", "", "最终验收命令（0 达标，1 未达标）")
	direction := fs.String("direction", "", "SCORE 指标优化方向 min|max")
	seed := fs.Bool("project-agents", false, "生成 Claude Code 项目角色模板")
	provider := fs.String("provider", "claude", "claude or codex")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *seed && *provider != "claude" {
		return fmt.Errorf("--project-agents requires claude")
	}
	if fs.NArg() != 0 || (*provider != "claude" && *provider != "codex") {
		return fmt.Errorf("usage: init [--wxbot instance] [--pushplus instance] [--preferences text] [--provider claude|codex] [--project-agents] [--verify command] [--goal objective [--direction min|max]]")
	}
	var goal *GoalConfig
	if *verify != "" && strings.TrimSpace(*verify) == "" {
		return fmt.Errorf("empty verify command")
	}
	if *objective != "" || *direction != "" {
		goal = &GoalConfig{Objective: *objective, Verify: *verify, Direction: *direction}
		if err := goal.validate(); err != nil {
			return err
		}
	}
	cfgAbs, err := filepath.Abs(cfgPath)
	if err != nil {
		return err
	}
	root, err := configRoot(cfgAbs)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(cfgAbs); err == nil {
		return fmt.Errorf("init: %s already exists — init never overwrites; edit it or run validate", cfgAbs)
	}

	// —— 探测本机能力 ——
	selfExe, _ := os.Executable()

	claudeForm := "unresolved"
	if *provider == "claude" {
		if _, form, err := ResolveClaude(); err == nil {
			claudeForm = form
		}

	}
	shell := "/bin/bash"
	if runtime.GOOS == "windows" {
		shell = "cmd"
	}

	// —— 生成配置骨架（键序稳定：用结构体不用 map）——
	cfg := struct {
		WXBot          string            `json:"wxbot,omitempty"`
		Progress       ProgressConfig    `json:"progress"`
		ReportMinutes  int               `json:"report_minutes,omitempty"`
		PushPlus       *PushPlusConfig   `json:"pushplus,omitempty"`
		Goal           *GoalConfig       `json:"goal,omitempty"`
		Workdir        string            `json:"workdir"`
		Binding        string            `json:"binding"`
		Shell          string            `json:"shell"`
		DefaultVerify  string            `json:"default_verify,omitempty"`
		Preflight      []string          `json:"preflight"`
		StandardsFiles []string          `json:"standards_files"`
		QualityChecks  map[string]string `json:"quality_checks"`
		Agent          agentScaffold     `json:"agent"`
		Agents         struct{}          `json:"agents"`
	}{}
	cfg.Progress = defaultProgress()
	cfg.Workdir = filepath.ToSlash(filepath.Join(".autoloop", "state"))
	if name := filepath.Base(cfgAbs); name != filepath.Base(localConfig) {
		cfg.Workdir = filepath.ToSlash(filepath.Join(".autoloop", "state", name))
	}
	if *wx != "" {
		if !pushName.MatchString(*wx) {
			return fmt.Errorf("wxbot 实例名无效")
		}
		cfg.WXBot = *wx
	}
	if *pushInstance != "" {
		cfg.ReportMinutes = 60
		cfg.PushPlus = &PushPlusConfig{Instance: *pushInstance, Targets: []string{"me"}}
		if err := cfg.PushPlus.validate(); err != nil {
			return err
		}
	}
	cfg.Goal = goal
	if goal != nil || *verify != "" {
		cfg.Workdir = filepath.ToSlash(filepath.Join(".autoloop", "state", filepath.Base(cfgAbs)+".goal"))
		if _, err := os.Stat(filepath.Join(root, cfg.Workdir)); !os.IsNotExist(err) {
			return fmt.Errorf("goal workdir already exists or inaccessible: %s", cfg.Workdir)
		}
	}
	cfg.Binding = filepath.ToSlash(filepath.Join(cfg.Workdir, "binding.md"))
	cfg.Shell = shell
	if goal == nil {
		cfg.DefaultVerify = *verify
	}
	cfg.Preflight = []string{}
	cfg.StandardsFiles = []string{}
	cfg.QualityChecks = map[string]string{}
	cfg.Agent = agentScaffold{
		Cmd: "claude -p", PermissionMode: "auto", MaxTurns: 200, QuietMinutes: 10,
		DisallowedTools: []string{"AskUserQuestion"}, MCPAllow: &[]string{}, BundledSkills: new(bool),
	}
	if *provider == "codex" {
		cfg.Agent = agentScaffold{Provider: "codex", Cmd: "codex exec", Sandbox: "workspace-write", MaxWallMinutes: 40, QuietMinutes: 10}
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if strings.TrimSpace(*preferences) != "" {
		if _, err := os.Lstat(filepath.Join(root, cfg.Binding)); !os.IsNotExist(err) {
			return fmt.Errorf("已有绑定或不可访问，请核对 binding 后手动补充偏好")
		}
	}
	if err := prepareLocal(root); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(cfgAbs), 0700); err != nil {
		return err
	}
	if err := os.WriteFile(cfgAbs, append(data, '\n'), 0o600); err != nil {
		return err
	}

	// —— 知识文件骨架 ——
	workdir := filepath.Join(root, cfg.Workdir)
	if err := os.MkdirAll(workdir, 0o755); err != nil {
		return err
	}
	bindingPath := filepath.Join(workdir, "binding.md")
	if err := writeBindingScaffold(bindingPath, selfExe, strings.TrimSpace(*preferences)); err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "init: 配置 %s，绑定 %s\n", cfgAbs, bindingPath)
	stacks := scanStacks(root)
	if len(stacks) > 0 {
		fmt.Fprintf(&b, "项目栈 %s，验收以项目指定的命令为准。\n", strings.Join(stacks, "/"))
	}
	if *provider == "claude" {
		fmt.Fprintf(&b, "Claude Code (%s)，默认不挂载 MCP。\n", claudeForm)
		if *seed {
			generated, skipped, err := writeProjectAgents(selfExe, filepath.Join(root, ".autoloop", "agents"), stacks)
			if err != nil {
				return err
			}
			fmt.Fprintln(&b, agentGenSummary(generated, skipped))
		}
	} else {
		b.WriteString("codex exec：workspace-write\n")
	}
	if goal != nil {
		fmt.Fprintf(&b, "目标：%s\n", goal.Objective)
	} else if cfg.DefaultVerify != "" {
		b.WriteString("用 review 加一个带引号的目标生成确认清单。\n")
	} else {
		b.WriteString("用 queue add 排入任务；默认做完即停。\n")
	}
	fmt.Fprintf(&b, "检查配置：autoloop -c %s validate\n", quoteIfNeeded(cfgAbs))
	fmt.Print(b.String())
	return cmdApproval("review", nil)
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

// 模板只有一份源文件。部署目录允许覆盖，独立二进制读取内嵌副本。
func projectAgentContent(selfExe, role, stack string) (string, error) {
	name := "autoloop-" + role + ".md"
	data, err := os.ReadFile(filepath.Join(agentTemplateDir(selfExe), name))
	if os.IsNotExist(err) {
		data, err = assets.Files.ReadFile("templates/agents/" + name)
	}
	if err != nil {
		return "", err
	}
	body := string(data)
	testCmd, ok := stackTestCmd[stack]
	if !ok {
		testCmd = "按项目惯例跑测试"
	}
	return strings.ReplaceAll(strings.ReplaceAll(body, "__STACK__", stack), "__TEST_CMD__", testCmd), nil
}

// writeProjectAgents 把最小子 agent 写进 .autoloop/agents：已有文件一律跳过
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
	for _, role := range []string{"coder", "reviewer"} {
		name := "autoloop-" + role
		path := filepath.Join(agentDir, name+".md")
		if _, err := os.Stat(path); err == nil {
			skipped = append(skipped, name)
			continue
		}
		content, err := projectAgentContent(selfExe, role, stack)
		if err != nil {
			return generated, skipped, err
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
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
	Provider        string    `json:"provider,omitempty"`
	Sandbox         string    `json:"sandbox,omitempty"`
	MaxWallMinutes  int       `json:"max_wall_minutes,omitempty"`
	Cmd             string    `json:"cmd"`
	PermissionMode  string    `json:"permission_mode,omitempty"`
	MaxTurns        int       `json:"max_turns,omitempty"`
	QuietMinutes    int       `json:"quiet_minutes"`
	DisallowedTools []string  `json:"disallowed_tools,omitempty"`
	MCPAllow        *[]string `json:"mcp_allow,omitempty"`
	BundledSkills   *bool     `json:"bundled_skills,omitempty"`
}

// 绑定优先读发行包模板，旧文件不覆盖。
func writeBindingScaffold(path, selfExe, preferences string) error {
	data, err := os.ReadFile(bindingTemplatePath(selfExe))
	if os.IsNotExist(err) {
		data, err = assets.Files.ReadFile("docs/binding-template.md")
	}
	if err != nil {
		return err
	}
	if preferences != "" {
		data = append(data, []byte("\n## 用户偏好与来源\n"+preferences+"\n")...)
	}
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(err) && preferences == "" {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = out.Write(data)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return err
}
