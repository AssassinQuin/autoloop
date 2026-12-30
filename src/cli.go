// 子命令的落地。validate 是目标机验收入口：
// 一条命令查完配置、各角色命令、shell、workdir，任何一项坏都逐条列出。
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// permissionModeWarning 高风险权限模式的提醒（validate 提示，不算失败）。
func permissionModeWarning(mode string) string {
	if mode == "bypassPermissions" {
		return "permission_mode: 警告：bypassPermissions 绕过全部确认，无人值守仅在隔离容器/专用机器上使用"
	}
	return ""
}

// newFlagSet 安静的旗标解析（解析失败不打满屏 usage，错误原样返回给调用方）。
func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// cmdRun 进主循环（SIGINT/SIGTERM 经 NotifyContext 进 ctx——
// 在跑的格子的整组子进程被杀掉，格子退回 pending，不烧重试）。
func cmdRun(args []string) error {
	supervised := len(args) > 0 && args[0] == "--supervised"
	if supervised {
		args = args[1:]
	}
	background := supervised && len(args) > 0 && args[0] == "--background"
	worker := supervised && len(args) > 0 && args[0] == "--background-worker"
	if background || worker {
		args = args[1:]
	}
	ticketDir := ""
	if worker {
		if len(args) == 0 || !ticketName.MatchString(args[0]) {
			return fmt.Errorf("后台票据无效")
		}
		root, err := ticketRoot()
		if err != nil {
			return err
		}
		ticketDir = filepath.Join(root, args[0])
		args = args[1:]
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if len(args) > 1 || len(args) == 1 && (strings.TrimSpace(args[0]) == "" || strings.HasPrefix(args[0], "-")) {
		return fmt.Errorf("usage: run [--supervised [--background]] [objective]")
	}
	if background {
		return startBackground(args)
	}
	if worker {
		fmt.Fprintf(os.Stderr, "AUTOLOOP_WORKER_PID %d\n", os.Getpid())
	}
	err := runObjective(ctx, cfgPath, strings.Join(args, ""), supervised, ticketDir)
	if supervised && err != nil && err != errDecisionRequired {
		// 启动失败时配置或锁可能不可用，不触碰其他实例的现场。
		emitDecision(NotifyEvent{Event: "stopped", Reason: "startup", ConfigPath: cfgPath, Detail: err.Error(), DecisionRequired: true, Question: decisionQuestion("startup"), NotifyStatus: "not_attempted"})
		return errDecisionRequired
	}
	if worker && err == nil {
		fmt.Fprintln(os.Stderr, "AUTOLOOP_WORKER_EXIT 0")
	}
	return err
}

func cmdValidate(args []string) error {
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		return err
	}
	var errs []string
	fmt.Printf("config: ok (workdir=%s)\n", cfg.Workdir)
	path := filepath.Join(cfg.Workdir, "queue.json")
	if _, statErr := os.Stat(path); statErr == nil {
		if q, err := LoadQueue(path); err != nil {
			errs = append(errs, err.Error())
		} else {
			r := runner{cfg: cfg, queue: q}
			if err := r.bindGoal(); err != nil {
				errs = append(errs, err.Error())
			} else {
				cfg.Goal = r.cfg.Goal
			}
		}
	} else if !os.IsNotExist(statErr) {
		errs = append(errs, statErr.Error())
	}
	if cfg.Goal != nil {
		fmt.Printf("goal: %s (max_rounds=%d, max_stalled=%d)\n", cfg.Goal.Objective, cfg.Goal.MaxRounds, cfg.Goal.MaxStalled)
	}
	// 高风险权限模式出提醒（不算失败）：白名单里保留 bypassPermissions 是给隔离容器的
	if w := permissionModeWarning(cfg.Agent.PermissionMode); w != "" {
		fmt.Println(w)
	}

	// shell：解析 + 真跑一次 echo ok
	shell, err := ResolveShell(cfg.Shell)
	if err != nil {
		errs = append(errs, err.Error())
	} else {
		_, code, _, serr := RunViaShell(shell, "echo ok", "", envSlice(cfg.Env), 30*time.Second)
		if serr != nil || code != 0 {
			errs = append(errs, fmt.Sprintf("shell %s cannot run 'echo ok' (exit %v, err %v)", shell, code, serr))
		} else {
			fmt.Printf("shell: ok (%s)\n", shell)
		}
	}

	// 逐角色探测实际命令，纯 Codex 环境不依赖 Claude。
	fmt.Println(capabilityReport(cfg))
	if cfg.WXBot != "" {
		dir, e := wxDir()
		if e == nil {
			_, e = wxLoad(dir)
			if e == nil {
				msg, _ := wxListenerStatus(dir)
				fmt.Println(msg)
			}
		}
		if e != nil {
			errs = append(errs, e.Error())
		}
	}
	if cfg.PushPlus != nil {
		for _, target := range cfg.PushPlus.Targets {
			alias, _, _ := strings.Cut(target, ":")
			if _, err := pushToken(alias); err != nil {
				errs = append(errs, err.Error())
			}
		}
	}
	agents := []AgentCfg{cfg.Agent}
	for _, role := range roleNames(cfg) {
		a := effectiveAgent(cfg, &Cell{Agent: role})
		agents = append(agents, a)

		if a.RulesFile != "" {
			if _, err := os.ReadFile(a.RulesFile); err != nil {
				errs = append(errs, fmt.Sprintf("role %s rules_file: %v", role, err))
			}
		}
		if ov := cfg.Agents[role]; ov != nil && a.MCPAllow != nil {
			if err := checkMCP(cfg, a); err != nil {
				errs = append(errs, fmt.Sprintf("role %s: %v", role, err))
			}
		}
		if w := permissionModeWarning(a.PermissionMode); w != "" {
			fmt.Println(w)
		}
	}
	seen := map[string]bool{}
	for _, a := range agents {
		if seen[a.Cmd] {
			continue
		}
		seen[a.Cmd] = true
		if a.Cmd == "claude -p" || a.Cmd == "claude" {
			if _, form, err := ResolveClaude(); err != nil {
				errs = append(errs, "claude resolution: "+err.Error())
			} else {
				fmt.Printf("claude resolution: %s form\n", form)
			}
		}
		probeEnv := envSlice(cfg.Env)
		if runtime.GOOS == "windows" {
			probeEnv = append(probeEnv, "MSYS_NO_PATHCONV=1")
		}
		probe := a.Cmd + " --version"
		out, code, _, serr := runCLI(context.Background(), cfg.Shell, a.Cmd, []string{"--version"}, cfg.Root, probeEnv, nil, 60*time.Second, func(string) {})
		if serr != nil || code != 0 {
			errs = append(errs, fmt.Sprintf("agent cmd probe failed (%s): exit=%v err=%v", probe, code, serr))
		} else {
			fmt.Printf("agent cmd: ok (%s) %s\n", probe, firstNonEmptyLine(string(out)))
		}
	}
	// workdir：可创建、可写
	if err := os.MkdirAll(cfg.Workdir, 0o755); err != nil {
		errs = append(errs, fmt.Sprintf("workdir %s not creatable: %v", cfg.Workdir, err))
	} else {
		probe := filepath.Join(cfg.Workdir, ".validate-probe")
		if err := os.WriteFile(probe, []byte("ok"), 0o644); err != nil {
			errs = append(errs, fmt.Sprintf("workdir %s not writable: %v", cfg.Workdir, err))
		} else {
			_ = os.Remove(probe)
			fmt.Printf("workdir: ok (%s)\n", cfg.Workdir)
		}
	}

	if err := checkStandards(cfg, ""); err != nil {
		errs = append(errs, err.Error())
	} else {
		fmt.Printf("rules and binding: ok (%s)\n", cfg.Binding)
	}
	if cfg.LessonsFile != "" {
		if _, err := os.ReadFile(cfg.LessonsFile); err != nil {
			fmt.Printf("lessons_file: %s absent (cells start without lessons)\n", cfg.LessonsFile)
		} else {
			fmt.Printf("lessons_file: ok (%s)\n", cfg.LessonsFile)
		}
	}

	// mcp_allow 名单：解析不到的名字在这里就报（列出缺名），不等到格子运行时才炸
	if cfg.Agent.MCPAllow != nil {
		if err := checkMCP(cfg, cfg.Agent); err != nil {
			errs = append(errs, err.Error())
		} else {
			fmt.Printf("mcp_allow: ok (%d servers)\n", len(cfg.Agent.MCPAllow))
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("validate failed, %d problem(s):\n  - %s", len(errs), strings.Join(errs, "\n  - "))
	}
	fmt.Println("validate: all checks passed")
	return nil
}

func cmdPreflight(args []string) error {
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		return err
	}
	return runPreflight(context.Background(), cfg)
}

func runPreflight(ctx context.Context, cfg Config) error {
	if len(cfg.Preflight) == 0 {
		fmt.Println("preflight: no commands configured, passing")
		return nil
	}
	shell, err := ResolveShell(cfg.Shell)
	if err != nil {
		return err
	}
	root := cfg.Root
	if root == "" {
		root = "."
	}
	var failed []string
	for _, c := range cfg.Preflight {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		out, code, timeout, serr := RunViaShellCtx(ctx, shell, c, root, envSlice(cfg.Env), 600*time.Second)
		if serr != nil || timeout || code != 0 {
			failed = append(failed, fmt.Sprintf("  - exit=%v timeout=%t err=%v cmd: %s\n%s", code, timeout, serr, c, clipEvidence(lastLines(string(out), 10))))
		} else {
			fmt.Printf("preflight ok: %s\n", c)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("preflight failed, %d/%d command(s):\n%s", len(failed), len(cfg.Preflight), strings.Join(failed, "\n"))
	}
	fmt.Printf("preflight: all %d passed\n", len(cfg.Preflight))
	return nil
}

func cmdQueue(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("queue: need list|add|rm")
	}
	cfg, err := loadConfig(cfgPath, args[0] == "list")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.Workdir, 0o755); err != nil {
		return err
	}
	queuePath := filepath.Join(cfg.Workdir, "queue.json")
	var q *Queue
	if _, err := os.Stat(queuePath); err == nil {
		if q, err = LoadQueue(queuePath); err != nil {
			return err
		}
	} else {
		q = &Queue{}
	}
	if args[0] != "list" && (cfg.Goal != nil || q.Goal != nil) {
		return fmt.Errorf("goal queue is managed by the driver")
	}
	switch args[0] {
	case "list":
		fmt.Print(renderQueueText(q))
		return nil
	case "add":
		return queueAdd(cfg, q, queuePath, args[1:])
	case "rm":
		if len(args) < 2 {
			return fmt.Errorf("queue rm: need an id")
		}
		for _, dep := range q.Cells {
			if dep.Handoff == args[1] && args[1] != "" {
				return fmt.Errorf("queue rm: %s is required by %s", args[1], dep.ID)
			}
		}
		for i, c := range q.Cells {
			if c.ID == args[1] {
				// 只放行 pending（复盘删格权限按此收口：done/running/red/blocked 删不掉）
				if c.Status != "pending" {
					return fmt.Errorf("queue rm: cell %s is %s, only pending cells can be removed", args[1], c.Status)
				}
				q.Cells = append(q.Cells[:i], q.Cells[i+1:]...)
				return q.Save(queuePath)
			}
		}
		return fmt.Errorf("queue rm: no cell %s", args[1])
	default:
		return fmt.Errorf("queue: unknown subcommand %q", args[0])
	}
}

func queueAdd(cfg Config, q *Queue, queuePath string, argv []string) error {
	fs := newFlagSet("queue add")
	kind := fs.String("kind", "run", "run|agent|refill")
	cmd := fs.String("cmd", "", "run 类要执行的命令")
	brief := fs.String("brief", "", "agent/refill 类的任务说明")
	verify := fs.String("verify", "", "验证命令（必填，refill 除外）")
	title := fs.String("title", "", "标题")
	timeout := fs.Int("timeout", 0, "超时秒数，0 取类缺省")
	stopIf := fs.String("stop-if", "", "做完后的停机检查命令")
	model := fs.String("model", "", "本格模型覆盖（缺省 角色model > agent.model，都空不传）")
	decompose := fs.Bool("decompose", false, "大任务标记：轮到执行前先派拆解会话（仅 run/agent）")
	handoff := fs.String("handoff", "", "交接来源格 ID（已排队且带验证命令）")
	agentRole := fs.String("agent", "", "角色名（agents 注册表或内置 worker/planner）；空=按 kind 缺省")
	if err := fs.Parse(argv); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("queue add: need exactly one <id>")
	}
	id := fs.Arg(0)
	sourceOK := false
	for _, c := range q.Cells {
		if c.ID == *handoff && c.canHandOff() {
			sourceOK = true
		}
		if c.ID == id {
			return fmt.Errorf("queue add: %s already exists", id)
		}
	}
	if *handoff != "" && (*kind != "agent" || !sourceOK) {
		return fmt.Errorf("queue add: --handoff requires an agent recipient and an earlier run or agent task with verify and no pending decomposition")
	}
	switch *kind {
	case "run":
		if *cmd == "" {
			return fmt.Errorf("queue add: --cmd is required for run cells")
		}
	case "agent", "refill":
		if *brief == "" {
			return fmt.Errorf("queue add: --brief is required for %s cells", *kind)
		}
	default:
		return fmt.Errorf("queue add: --kind must be run|agent|refill")
	}
	if strings.TrimSpace(*verify) == "" && *kind != "refill" {
		return fmt.Errorf("queue add: --verify is required (completion is only ever decided by a verify command)")
	}
	if *decompose && *kind != "run" && *kind != "agent" {
		return fmt.Errorf("queue add: --decompose applies to run|agent cells only")
	}
	if *agentRole != "" && !RoleKnown(cfg, *agentRole) {
		return fmt.Errorf("queue add: unknown agent role %q (registered: %s)", *agentRole, registeredRoles(cfg))
	}
	q.Cells = append(q.Cells, &Cell{ID: id, Kind: *kind, Title: *title, Cmd: *cmd,
		Brief: *brief, Verify: *verify, TimeoutSec: *timeout, StopIf: *stopIf, Model: *model,
		Agent: *agentRole, Handoff: *handoff, Decompose: *decompose, Status: "pending"})
	if err := q.Save(queuePath); err != nil {
		return err
	}
	fmt.Printf("added %s [%s] %s\n", id, *kind, *title)
	return nil
}

func cmdStatus(args []string) error {
	fs := newFlagSet("status")
	machine := fs.Bool("json", false, "输出精简状态和裁决信息")
	ticket := fs.String("ticket", "", "核对后台任务退出与裁决")
	models := fs.Bool("models", false, "按后端、角色和请求模型统计 Token 与验收失败次数")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *models && *ticket != "" || *machine && (*models || *ticket != "") {
		return fmt.Errorf("usage: status [--json | --models | --ticket run-ID]")
	}
	if *ticket != "" {
		return ticketStatus(*ticket)
	}
	cfg, err := loadConfig(cfgPath, true)
	if err != nil {
		if *machine {
			return err
		}
		if root, e := configRoot(cfgPath); e == nil {
			if active, _ := activeInstance(root); active != nil {
				fmt.Printf("项目当前实例：%s\n", active)
			}
		}
		return err
	}
	queuePath := filepath.Join(cfg.Workdir, "queue.json")
	var q *Queue
	if _, err := os.Stat(queuePath); err == nil {
		if q, err = LoadQueue(queuePath); err != nil {
			return err
		}
	} else {
		q = &Queue{}
	}
	r := &runner{cfg: cfg, queue: q, workdir: cfg.Workdir, cfgAbsPath: cfgPath}
	if *machine {
		active, err := activeInstance(cfg.Root)
		if err != nil {
			return err
		}
		return r.writeStatusJSON(os.Stdout, active)
	}
	fmt.Printf("AutoLoop %s · %s\n", driverVersion, driverHash)
	if err := singleProvider(cfg); err != nil {
		fmt.Println("禁止启动：", err)
	}
	active, err := activeInstance(cfg.Root)
	if err != nil {
		return err
	}
	if active != nil {
		fmt.Printf("项目当前实例：%s\n", active)
		if !matchesInstance(active, cfg, cfgPath) {
			fmt.Println("以下仅为所选配置的队列，并非当前运行的实例。")
		}
	}

	r.inactive = active == nil || !matchesInstance(active, cfg, cfgPath)
	if q.Goal == nil && cfg.Goal == nil {
		if cfg.MinWindow > 0 {
			fmt.Printf("队列自动补格 · 窗口 %d\n", cfg.MinWindow)
		} else if cfg.DefaultVerify != "" && len(q.Cells) == 0 {
			fmt.Println("等待目标 · run \"目标描述\"")
		} else {
			fmt.Println("固定队列 · 排空即停")
		}
	}
	if len(q.Cells) == 0 && q.Goal == nil {
		fmt.Println(r.progressPanel(false))
		fmt.Println("面板空（尚无任何格）")
	} else {
		fmt.Print(r.renderPanel())
	}
	if _, err := os.Stat(filepath.Join(cfg.Workdir, "RUN.lock")); err == nil {
		if data, err2 := os.ReadFile(filepath.Join(cfg.Workdir, "RUN.lock")); err2 == nil {
			fmt.Printf("锁：%s\n", strings.TrimSpace(string(data)))
		}
	} else {
		fmt.Println("当前工作目录锁：无")
	}
	if cfg.Admit != nil {
		fmt.Printf("机器守护：%s（间隔 %ds，最长等 %ds）\n", cfg.Admit.Cmd, cfg.Admit.IntervalSec, cfg.Admit.MaxWaitSec)
	} else {
		fmt.Println("机器守护：关")
	}
	if cfg.WXBot != "" {
		fmt.Printf("通知：微信 ClawBot · %s · 报告间隔 %d 分钟（0 关闭）\n", cfg.WXBot, cfg.ReportMinutes)
		if dir, err := wxDir(); err != nil {
			fmt.Println("微信监听状态未知：", err)
		} else if _, err := wxLoad(dir); err != nil {
			fmt.Println(err)
		} else {
			msg, _ := wxListenerStatus(dir)
			fmt.Println(msg)
		}
	}
	if cfg.PushPlus != nil {
		fmt.Printf("通知：%s · 定期报告间隔 %d 分钟（0 关闭）\n", cfg.PushPlus.summary(), cfg.ReportMinutes)
	}
	if cfg.Notify != "" {
		if cfg.ReportMinutes > 0 {
			fmt.Printf("通知：%s（定期报告每 %d 分钟）\n", cfg.Notify, cfg.ReportMinutes)
		} else {
			fmt.Printf("通知：%s\n", cfg.Notify)
		}
	} else if cfg.PushPlus == nil && cfg.WXBot == "" {
		fmt.Println("通知：关")
	}
	if cfg.Goal == nil && q.Goal != nil {
		cfg.Goal = &q.Goal.Spec
	}
	fmt.Println(capabilityReport(cfg))
	if cfg.Goal == nil && cfg.RetroEvery > 0 {
		fmt.Printf("复盘：每 %d 格一次（上限 %d，已插 %d）\n", cfg.RetroEvery, cfg.MaxRetros, q.Retros)
	}
	if *models {
		fmt.Println(queueUsage(q))
		if err := reportModels(cfg.Workdir, os.Stdout); err != nil {
			return err
		}
	}
	if _, err := os.Stat(filepath.Join(cfg.Workdir, "NEEDS-ATTENTION.md")); err == nil {
		fmt.Println("⚠ 存在 NEEDS-ATTENTION.md——先读它")
	}
	return nil
}

func cmdStop(args []string) error {
	cfg, err := loadConfig(cfgPath, true)
	if err != nil {
		return err
	}
	active, err := activeInstance(cfg.Root)
	if err != nil {
		return err
	}
	if !matchesInstance(active, cfg, cfgPath) {
		return fmt.Errorf("所选配置与当前实例不匹配：%s。请使用对应配置 -c 指定，未写 STOP", active)
	}
	if err := os.MkdirAll(cfg.Workdir, 0o755); err != nil {
		return err
	}
	stop := filepath.Join(cfg.Workdir, "STOP")
	if err := os.WriteFile(stop, []byte(time.Now().Format(time.RFC3339)+"\n"), 0o644); err != nil {
		return err
	}
	fmt.Printf("STOP 已落：%s（正在跑的格会做完，之后的轮次立即停）\n", stop)
	return nil
}

// ——小工具——

func renderQueueText(q *Queue) string {
	var b strings.Builder
	fmt.Fprintf(&b, "队列（尝试 %d）：\n", q.Attempts)
	for _, c := range q.Cells {
		fmt.Fprintf(&b, "- %s [%s] %s %s（重试 %d）\n", c.ID, c.Kind, c.Status, c.Title, c.Retries)
	}
	return b.String()
}

// quoteIfNeeded 把路径拼进 shell 命令串：不在安全字符集里的（空格、$、引号、元字符）
// 用单引号包裹并转义单引号——--mcp-config / --settings 的路径必须经此再进命令串。
func quoteIfNeeded(p string) string {
	unsafe := strings.ContainsFunc(p, func(r rune) bool {
		ok := r == '.' || r == '/' || r == '_' || r == '-' || r == ':' || r == '@' || r == '+' ||
			r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
		return !ok
	})
	if !unsafe {
		return p
	}
	return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
}

func firstNonEmptyLine(s string) string {
	for _, ln := range strings.Split(s, "\n") {
		ln = strings.TrimSpace(ln)
		if ln != "" {
			return ln
		}
	}
	return ""
}
