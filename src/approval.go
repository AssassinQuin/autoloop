package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// 只签收任务定义，不把重试、交接摘要、模型生成的目标阶段等进度当成新目标。
func planTasks(r *runner) []Cell {
	var tasks []Cell
	if r.cfg.Goal == nil {
		for _, c := range r.queue.Cells {
			if c.Kind != "agent" && c.Kind != "run" {
				continue
			}
			tasks = append(tasks, Cell{ID: c.ID, Kind: c.Kind, Title: c.Title, Cmd: c.Cmd, Brief: c.Brief, Verify: c.Verify, StopIf: c.StopIf, Agent: c.Agent, Model: c.Model, Handoff: c.Handoff, TimeoutSec: c.TimeoutSec, Decompose: c.Decompose, TaskType: c.TaskType})
		}
	}
	return tasks
}

func planID(cfg Config, tasks []Cell) (string, error) {
	exe, _ := os.Executable()
	h := sha256.New()
	enc := json.NewEncoder(h)
	cfg.ReportMinutes = 0 // 报告频率不改变执行约定。
	if err := enc.Encode(cfg); err != nil {
		return "", err
	}
	if err := enc.Encode(tasks); err != nil {
		return "", err
	}
	for _, role := range roleNames(cfg) {
		// 空 Kind 读取所有段，确保规划和审阅规则的修改也能使旧确认失效。
		rules, binding, err := loadStandards(cfg, &Cell{Agent: role}, exe)
		if err != nil {
			return "", err
		}
		if err := enc.Encode([]string{role, rules, binding}); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func approvalPath(cfg Config) string { return filepath.Join(cfg.Workdir, "approval.id") }
func approved(cfg Config, id string) bool {
	data, err := os.ReadFile(approvalPath(cfg))
	return err == nil && strings.TrimSpace(string(data)) == id
}

func cmdApproval(action string, args []string) error {
	var want string
	if action == "confirm" {
		if len(args) == 0 || len(args[0]) != 64 {
			return fmt.Errorf("usage: confirm <review-id> [objective]")
		}
		want, args = args[0], args[1:]
	}
	if len(args) > 1 || len(args) == 1 && (strings.TrimSpace(args[0]) == "" || strings.HasPrefix(args[0], "-")) {
		return fmt.Errorf("usage: review [objective] / confirm <review-id> [objective]")
	}
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		return err
	}
	if action == "confirm" {
		release, err := acquireInstance(cfg, cfgPath)
		if err != nil {
			return err
		}
		defer release()
	}
	q, err := LoadQueue(filepath.Join(cfg.Workdir, "queue.json"))
	if errors.Is(err, os.ErrNotExist) {
		q = &Queue{}
	} else if err != nil {
		return err
	}
	r := runner{cfg: cfg, queue: q}
	if err := r.bindObjective(strings.Join(args, "")); err != nil {
		return err
	}
	cfg = r.cfg
	tasks := planTasks(&r)
	id, err := planID(cfg, tasks)
	if err != nil {
		return err
	}
	if action == "confirm" {
		if want != id {
			return fmt.Errorf("目标或规范已变化，请重新 review 并由用户确认")
		}
		tmp, err := writeTempData(cfg.Workdir, "approval-*.tmp", []byte(id))
		if err != nil {
			return err
		}
		if err := os.Rename(tmp, approvalPath(cfg)); err != nil {
			os.Remove(tmp)
			return err
		}
		fmt.Println("已记录本次确认，尚未启动任务。")
		return nil
	}
	fmt.Printf("项目执行约定（草案） %s  技术栈 %v\n", cfg.Root, scanStacks(cfg.Root))
	for _, stack := range scanStacks(cfg.Root) {
		example := stackTestCmd[stack]
		if stack == "go" {
			example = "go test ./... && go vet ./..."
		}
		fmt.Printf("按 %s 项目推断的检查示例（未自动配置） %s\n", stack, example)
	}
	if cfg.Goal != nil {
		spec, _ := json.Marshal(cfg.Goal)
		fmt.Printf("目标与验收 %s\n", spec)
	} else if len(tasks) == 0 {
		fmt.Printf("待补充目标或排入任务。默认验收 %s\n", cfg.DefaultVerify)
	}
	for _, t := range tasks {
		fmt.Printf("任务 %s %s %s %s %s 角色 %s 模型 %s 验收 %s 停止 %s 拆分 %t\n", t.ID, t.Kind, t.Title, t.Brief, t.Cmd, t.Agent, t.Model, t.Verify, t.StopIf, t.Decompose)
	}
	fmt.Printf("%s\n执行上限 %d 次，每格重试 %d，补格窗口 %d，预检 %q\n", capabilityReport(cfg), cfg.MaxAttempts, cfg.MaxRetries, cfg.MinWindow, cfg.Preflight)
	for _, k := range qualityNames(cfg) {
		fmt.Printf("quality_checks.%s = %s\n", k, cfg.QualityChecks[k])
	}
	for _, name := range append([]string{"AGENTS.md", "CLAUDE.md", "coding-rules.md", "CONTRIBUTING.md"}, cfg.StandardsFiles...) {
		path := name
		if !filepath.IsAbs(path) {
			path = filepath.Join(cfg.Root, path)
		}
		if _, err := os.Stat(path); err == nil {
			fmt.Println("项目规范", path)
		}
	}
	if cfg.Admit != nil {
		fmt.Printf("机器准入 %s\n", cfg.Admit.Cmd)
	}
	p := cfg.progressOptions()
	fmt.Printf("进度展示（可热加载）：当前任务 %t，最近 %d 条，后续 %d 条，标题 %t，执行概述 %t，完成原因 %t。\n", p.Current, p.Recent, p.Upcoming, p.Titles, p.Summary, p.Reasons)
	if cfg.WXBot != "" {
		fmt.Printf("微信 ClawBot · %s · 按展示选项发送任务摘要，标题勿含敏感信息。绑定人可查询进度和按运行编号请求停止。仅主对话可裁决续跑。定期报告 %d 分钟（0 关闭）。\n", cfg.WXBot, cfg.ReportMinutes)
	}
	if cfg.PushPlus != nil {
		fmt.Printf("%s · 定期报告间隔 %d 分钟（0 关闭） · 通过第三方按展示选项发送任务摘要及裁决提示，标题勿含敏感信息。请核对接收方。\n", cfg.PushPlus.summary(), cfg.ReportMinutes)
	}
	if cfg.Notify != "" {
		fmt.Println("已配置通知命令，请核对配置的 notify 及接收方。")
	}
	fmt.Println("规则来源 AutoLoop 内置规则、发行包 rules.md")
	for _, role := range roleNames(cfg) {
		a := effectiveAgent(cfg, &Cell{Agent: role})
		fmt.Printf("%s 权限 %q 沙箱 %q 全局规则 %q 生效规则 %q\n", role, a.PermissionMode, a.Sandbox, cfg.RulesFile, resolveRulesPath(cfg, &Cell{Agent: role}))
	}
	binding, err := os.ReadFile(cfg.Binding)
	if err != nil {
		return err
	}
	fmt.Printf("项目约定与偏好来源 %s\n%s\n", cfg.Binding, binding)
	fmt.Println("示例（仅供核对）沿用现有接口，注释解释重试为何幂等，改命令同步 README 和回归测试。检查失败不得交付，无法处理交主对话裁决。")
	if approved(cfg, id) {
		fmt.Println("已确认，可原样续跑。")
	} else {
		fmt.Println("待用户确认。核对目标、代码、注释、文档、测试、流程与权限，用户同意后用 confirm <编号> [原目标] 记录。")
	}
	fmt.Println("review-id", id)
	return nil
}
