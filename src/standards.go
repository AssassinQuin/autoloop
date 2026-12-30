package main

import (
	"autoloop"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 项目和角色只能补充内置约束。保留各层来源，方便模型在冲突时准确指出依据。
func loadStandards(cfg Config, cell *Cell, exe string) (string, string, error) {
	base, err := assets.Files.ReadFile("rules.md")
	if err != nil {
		return "", "", err
	}
	var sections []string
	seen := map[string]bool{}
	add := func(name string, data []byte, segmented bool) error {
		text := strings.TrimSpace(string(data))
		if text == "" {
			return fmt.Errorf("%s: empty standards file", name)
		}
		if segmented && cell.Kind != "" {
			text = roleGuidance(text, cell)
		}
		if !seen[text] && text != "" {
			seen[text] = true
			sections = append(sections, "## "+name+"\n"+text)
		}
		return nil
	}
	if err := add("AutoLoop 内置规则", base, true); err != nil {
		return "", "", err
	}
	local, err := readRulesFile(exe)
	if err != nil {
		return "", "", err
	}
	if err := add("发行包 rules.md", local, true); err != nil {
		return "", "", err
	}
	read := func(path string, optional, segmented bool) error {
		if path == "" {
			return nil
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(cfg.Root, path)
		}
		if optional {
			info, err := os.Lstat(path)
			if os.IsNotExist(err) {
				return nil
			}
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("自动发现的规范须为普通文件，请核对 %s", path)
			}
		}
		data, err := os.ReadFile(path)

		if err != nil {
			return err
		}
		return add(path, data, segmented)
	}
	if cfg.Root != "" {
		for _, name := range []string{"AGENTS.md", "CLAUDE.md", "coding-rules.md", "CONTRIBUTING.md"} {
			if err := read(name, true, false); err != nil {
				return "", "", err
			}
		}
	}
	for _, path := range cfg.StandardsFiles {
		if err := read(path, false, false); err != nil {
			return "", "", err
		}
	}
	for _, path := range []string{cfg.RulesFile, resolveRulesPath(cfg, cell)} {
		if err := read(path, false, true); err != nil {
			return "", "", err
		}
	}
	binding, err := os.ReadFile(cfg.Binding)
	if err != nil {
		return "", "", fmt.Errorf("binding file: %w", err)
	}
	if strings.TrimSpace(string(binding)) == "" {
		return "", "", fmt.Errorf("empty binding: %s", cfg.Binding)
	}
	return strings.Join(sections, "\n\n"), string(binding), nil
}

func checkStandards(cfg Config, exe string) error {
	for _, role := range roleNames(cfg) {
		if _, _, err := loadStandards(cfg, &Cell{Kind: "agent", Agent: role}, exe); err != nil {
			return fmt.Errorf("role %s: %w", role, err)
		}
	}
	return nil
}

// 规划和审阅各有机器协议。开发自检只提供审查依据，不能代替命令验收。
func (r *runner) needsChecklist(c *Cell) bool {
	return r.supervised && c.Kind == "agent" && c.ReviewOf == "" && !(r.cfg.Goal != nil && r.cfg.Goal.Review == nil && roleFor(c) == "reviewer")
}

const checklistPrompt = `交付前按项目规则核对下列六项。回复末行必须是 AUTOLOOP_CHECKS 后接单行 JSON，值写实际证据，不能复述字段说明。无相关改动时说明不适用的原因。受阻时走放弃通道，不能编造通过记录。
AUTOLOOP_CHECKS {"goal":"交付的目标和边界","code":"代码规范及涉及文件","comments":"关键约束和注释依据","docs":"文档影响及同步位置","tests":"实际执行的命令和结果","process":"遵循的规则来源、流程及剩余风险"}`

func checkEvidence(message string) error {
	const prefix = "AUTOLOOP_CHECKS "
	last := strings.TrimSpace(lastLines(strings.TrimSpace(message), 1))
	var fields map[string]string
	if !strings.HasPrefix(last, prefix) || json.Unmarshal([]byte(strings.TrimPrefix(last, prefix)), &fields) != nil {
		return fmt.Errorf("缺少末行 AUTOLOOP_CHECKS 自检 JSON")
	}
	for _, key := range []string{"goal", "code", "comments", "docs", "tests", "process"} {
		value := strings.TrimSpace(fields[key])
		switch strings.ToLower(value) {
		case "", "ok", "pass", "yes", "n/a", "无", "不适用", "通过", "已完成", "已检查", "待补充":
			return fmt.Errorf("AUTOLOOP_CHECKS.%s 缺少具体证据或不适用原因", key)
		}
		if strings.Contains(checklistPrompt, `"`+key+`":"`+value+`"`) {
			return fmt.Errorf("AUTOLOOP_CHECKS.%s 仍是模板", key)
		}
	}
	return nil
}

func qualityNames(cfg Config) []string {
	var names []string
	for k := range cfg.QualityChecks {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// 只有项目配置可指定可执行命令。每项结果独立记账，失败时阻止进入后续交付步骤。
func runQuality(ctx context.Context, cfg Config, id string, attempt int) error {
	for _, name := range qualityNames(cfg) {
		if err := ctx.Err(); err != nil {
			return err
		}
		shell, err := ResolveShell(cfg.Shell)
		if err != nil {
			return err
		}
		out, code, timeout, err := RunViaShellCtx(ctx, shell, cfg.QualityChecks[name], cfg.Root, envSlice(cfg.Env), verifyTimeout(cfg))
		note := fmt.Sprintf("quality_checks.%s exit=%d", name, code)
		if timeout || err != nil || code != 0 {
			note += fmt.Sprintf(" timeout=%t err=%v\n%s", timeout, err, clipEvidence(lastLines(string(out), 10)))
		}
		if writeErr := AppendJournal(cfg.Workdir, JournalEntry{Cell: id, Attempt: attempt, Kind: "quality-check", Exit: &code, Note: note}); writeErr != nil {
			return fmt.Errorf("%s: journal: %w", note, writeErr)
		}
		if timeout || err != nil || code != 0 {
			return fmt.Errorf("%s", note)
		}
	}
	return nil
}
