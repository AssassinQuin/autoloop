package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// 运行名额属于工作树。配置和 workdir 只区分任务，不能增加运行名额。
type instance struct {
	PID      int    `json:"pid"`
	Config   string `json:"config,omitempty"`
	Provider string `json:"provider,omitempty"`
	Workdir  string `json:"workdir"`
}

func (a instance) String() string {
	if a.Config == "" {
		return fmt.Sprintf("旧版 PID %d，工作目录 %s", a.PID, a.Workdir)
	}
	return fmt.Sprintf("PID %d，后端 %s，配置 %s，工作目录 %s", a.PID, a.Provider, a.Config, a.Workdir)
}
func guardPath(root string) string { return filepath.Join(root, ".autoloop", "instance.guard") }

// 旧版只在各 workdir 写 RUN.lock。只读检查，不修改其他任务的锁或队列。
func legacyInstance(root string) (*instance, error) {
	state := filepath.Join(root, ".autoloop", "state")
	if _, err := os.Stat(state); os.IsNotExist(err) {
		return nil, nil
	}
	var found *instance
	err := filepath.WalkDir(state, func(path string, d fs.DirEntry, err error) error {
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.IsDir() || d.Name() != "RUN.lock" {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("旧锁路径必须是普通文件：%s", path)
		}
		data, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		var owner instance
		if json.Unmarshal(data, &owner) != nil || owner.PID <= 0 {
			return fmt.Errorf("无法确认旧锁状态，请核对 %s", path)
		}
		if pidAlive(owner.PID) {
			owner.Workdir = filepath.Dir(path)
			found = &owner
			return fs.SkipAll
		}
		return nil
	})
	return found, err
}

func activeInstance(root string) (*instance, error) {
	data, err := os.ReadFile(guardPath(root))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if len(data) > 0 {
		var a instance
		if json.Unmarshal(data, &a) == nil && a.PID > 0 && pidAlive(a.PID) {
			return &a, nil
		}
	}
	return legacyInstance(root)
}

func acquireInstance(cfg Config, path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(guardPath(cfg.Root)), 0700); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(guardPath(cfg.Root)); err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("项目锁路径必须是普通文件：%s", guardPath(cfg.Root))
	}
	guard, err := lockGuard(guardPath(cfg.Root))
	if err != nil {
		if active, inspectErr := activeInstance(cfg.Root); inspectErr != nil {
			return nil, fmt.Errorf("取得项目锁失败：%v，读取实例失败：%w", err, inspectErr)
		} else if active != nil {
			return nil, fmt.Errorf("项目已有 AutoLoop 实例：%s。请先核对 status，勿重复启动", active)
		}
		return nil, fmt.Errorf("无法取得项目独占锁，请核对运行状态：%w", err)
	}
	success := false
	defer func() {
		if !success {
			guard.Close()
		}
	}()
	if active, err := legacyInstance(cfg.Root); err != nil {
		return nil, err
	} else if active != nil {
		return nil, fmt.Errorf("项目已有 AutoLoop 实例：%s", active)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(instance{PID: os.Getpid(), Config: abs, Provider: cfg.Agent.Provider, Workdir: cfg.Workdir})
	if err != nil {
		return nil, err
	}
	if err = guard.Truncate(0); err != nil {
		return nil, err
	}
	if _, err = guard.Write(data); err != nil {
		return nil, err
	}
	// 保留工作目录锁，兼容旧命令和现场工具。
	release, err := AcquireLock(cfg.Workdir)
	if err != nil {
		guard.Truncate(0)
		return nil, err
	}
	success = true
	return func() { release(); guard.Truncate(0); guard.Close() }, nil
}

func matchesInstance(a *instance, cfg Config, path string) bool {
	if a == nil {
		return true
	}
	same := func(x, y string) bool {
		if filepath.Clean(x) == filepath.Clean(y) {
			return true
		}
		first, e := os.Stat(x)
		second, f := os.Stat(y)
		return e == nil && f == nil && os.SameFile(first, second)
	}
	return same(a.Workdir, cfg.Workdir) && (a.Config == "" || same(a.Config, path))
}

// 旧配置保留可读性，禁止自动替换后端或把专属参数传给另一种 CLI。
func singleProvider(cfg Config) error {
	var conflicts []string
	base := cfg.Agent.Provider
	if base == "" {
		base = "claude"
	}
	check := func(name string, a AgentCfg) {
		if a.Provider != "" && a.Provider != base {
			conflicts = append(conflicts, name+".provider="+a.Provider)
			return
		}
		fields := strings.Fields(a.Cmd)
		if len(fields) == 0 {
			return
		}
		cmd := strings.ToLower(filepath.Base(strings.Trim(fields[0], "\"'")))
		if strings.HasSuffix(a.Cmd, " exec") || strings.HasSuffix(a.Cmd, " -p") {
			full := strings.Trim(strings.TrimSuffix(strings.TrimSuffix(a.Cmd, " exec"), " -p"), "\"'")
			if strings.ContainsAny(full, "/\\") {
				cmd = strings.ToLower(filepath.Base(filepath.FromSlash(strings.ReplaceAll(full, "\\", "/"))))
			}
		}
		cmd = strings.TrimSuffix(strings.TrimSuffix(cmd, ".exe"), ".cmd")
		if (cmd == "claude" || cmd == "codex") && cmd != base {
			conflicts = append(conflicts, name+".cmd="+cmd)
		}
	}
	check("agent", cfg.Agent)
	for _, role := range roleNames(cfg) {
		if cfg.Agents[role] != nil {
			check("agents."+role, effectiveAgent(cfg, &Cell{Agent: role}))
		}
	}
	if len(conflicts) == 0 {
		return nil
	}
	return errors.New("单实例仅允许一个后端，agent.provider=" + base + "，冲突角色或命令：" + strings.Join(conflicts, "、") + "。请主对话协助选择 Claude Code 或 Codex，核对角色模型、权限和 MCP，保留队列后重新 review。")
}
