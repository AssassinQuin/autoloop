// run 主循环（spec 第 7 节）：取格 → 执行 → 验证 → 记账，红了不跳格。
// 停止规则全部是配置里的数；任何停机都写 NEEDS-ATTENTION.md，不静默退出。
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// runner 持有一轮 run 的全部状态。queue 之外的字段不入盘（重启归零是可接受的口径：
// 连续 infra 计数跨重启清零意味着重启本身就证明了进程断过一次）。
type runner struct {
	cfg              Config
	queue            *Queue
	workdir          string
	cfgAbsPath       string // 绝对配置路径：进补格提示词（会话 cwd 在项目根，必须给全路径）
	logf             func(string, ...any)
	consecutiveInfra int
	lastRefillMiss   bool // 补格落空后不再连插补格——排空队列就是终点
}

// outcome 是一次尝试的结论。kind: pass / cell-red / infra / giveup。
type outcome struct {
	kind    string
	tail    string
	logPath string
	tools   []string     // agent 会话用过的工具名（审计用，其他 kind 为 nil）
	usage   SessionUsage // 会话用量（成本账本）；run 格为零值
}

// stampLog 给驱动器日志行加本机时间前缀（driver.log 的每一行都出自 logf → 这里）。
func stampLog(f string, a ...any) string {
	return time.Now().Format(logTimeLayout) + " " + fmt.Sprintf(f, a...)
}

// Next 取下一个可做的格：第一个 pending 或 red（red 在队首挡住后面的格——不跳格）。
func (q *Queue) Next() *Cell {
	for _, c := range q.Cells {
		if c.Status == "pending" || c.Status == "red" {
			return c
		}
	}
	return nil
}

// BlockedHead 队首（第一个非 done 格）是 blocked 时返回其 id——整条循环停，不跳格（§7.7），
// 重启后同样成立：不绕过堵住的格去跑后面的。
func (q *Queue) BlockedHead() string {
	for _, c := range q.Cells {
		if c.Status == "done" {
			continue
		}
		if c.Status == "blocked" {
			return c.ID
		}
		return ""
	}
	return ""
}

// LiveCount 活格数：非 done、非 blocked、refill 格不计（它自己补的是别的格）。
func (q *Queue) LiveCount() int {
	n := 0
	for _, c := range q.Cells {
		if c.Kind == "refill" || c.Status == "done" || c.Status == "blocked" {
			continue
		}
		n++
	}
	return n
}

// applyOutcome 把一次尝试的结论落进队列与 journal，返回停机原因（空=继续）。
func (r *runner) applyOutcome(cell *Cell, oc outcome) string {
	// 成本账本：会话用量随结论累计（红/infra/giveup 也记——token 已花掉就要记账）。
	// 信号停机不走这里，那一格的用量不记，与 journal 无行保持一致。
	r.queue.CostUSD += oc.usage.CostUSD
	r.queue.InputTokens += oc.usage.InputTokens
	r.queue.OutputTokens += oc.usage.OutputTokens
	note := strings.TrimSpace(oc.tail + " | " + oc.logPath)
	switch oc.kind {
	case "pass":
		cell.Status = "done"
		cell.Note = note
	case "cell-red":
		cell.Retries++
		if cell.Retries > r.cfg.MaxRetries {
			cell.Status = "blocked"
			r.journal(cell, "cell-red", note, oc.tools, oc.usage)
			return "max_retries"
		}
		cell.Status = "red"
		cell.Note = note
	case "infra":
		r.consecutiveInfra++
		cell.Status = "pending" // 退回队列，重试数不动——机器问题不烧格子额度
		if r.consecutiveInfra >= 2 {
			r.journal(cell, "infra", note, oc.tools, oc.usage)
			return "infra-2"
		}
		cell.Note = note
	case "giveup":
		cell.Status = "blocked"
		r.journal(cell, "giveup", note, oc.tools, oc.usage)
		return "giveup"
	case "refill":
		// 补格落空：done 但 journal 记 refill-miss（不算红，不算 pass）
		cell.Status = "done"
		cell.Note = note
		r.journal(cell, "refill-miss", note, oc.tools, oc.usage)
		r.consecutiveInfra = 0
		return ""
	default:
		cell.Status = "pending"
		r.journal(cell, "infra", "unknown outcome kind "+oc.kind, oc.tools, oc.usage)
		return "infra-2"
	}
	r.journal(cell, oc.kind, note, oc.tools, oc.usage)
	if oc.kind == "pass" || oc.kind == "cell-red" {
		r.consecutiveInfra = 0
	}
	return ""
}

func (r *runner) journal(cell *Cell, kind, note string, tools []string, usage SessionUsage) {
	e := JournalEntry{Cell: cell.ID, Attempt: cell.Attempts, Kind: kind, Note: note, ToolsUsed: tools,
		CostUSD: usage.CostUSD, InputTokens: usage.InputTokens, OutputTokens: usage.OutputTokens}
	if err := AppendJournal(r.workdir, e); err != nil && r.logf != nil {
		r.logf("journal write failed: %v", err)
	}
}

// budgetExceeded 尝试总数到顶（含补格与重试；重启续计）。
func (r *runner) budgetExceeded() string {
	if r.queue.Attempts >= r.cfg.MaxAttempts {
		return "max_attempts"
	}
	return ""
}

// stopFilePresent 负责人请求停止。
func (r *runner) stopFilePresent() string {
	if _, err := os.Stat(filepath.Join(r.workdir, "STOP")); err == nil {
		return "stop-file"
	}
	return ""
}

// runStopIf 格子做完后的停机检查：退出 0 即停；起不来或非 0 都继续（停机从保守）。
func (r *runner) runStopIf(ctx context.Context, cell *Cell) string {
	if cell.StopIf == "" {
		return ""
	}
	shell, err := ResolveShell(r.cfg.Shell)
	if err != nil {
		return ""
	}
	root := r.cfg.Root
	if root == "" {
		root = "."
	}
	_, code, _, _ := RunViaShellCtx(ctx, shell, cell.StopIf, root, envSlice(r.cfg.Env), 300*time.Second)
	if code == 0 {
		return "stop_if"
	}
	return ""
}

// needsRefill 活格不足窗口线、没有开着口的补格格、且上一格补格没有落空。
func (r *runner) needsRefill() bool {
	if r.lastRefillMiss {
		return false
	}
	if r.queue.LiveCount() >= r.cfg.MinWindow {
		return false
	}
	for _, c := range r.queue.Cells {
		if c.Kind == "refill" && (c.Status == "pending" || c.Status == "red" || c.Status == "running") {
			return false
		}
	}
	return true
}

// insertRefill 队尾插一格格格补格任务；返回是否插入。
func (r *runner) insertRefill(selfExe string) bool {
	if !r.needsRefill() {
		return false
	}
	id := fmt.Sprintf("refill-%d", len(r.queue.Cells)+1)
	// 保证 id 唯一（done 的旧 refill 还占着号）
	for i := 1; ; i++ {
		cand := fmt.Sprintf("refill-%d", i)
		taken := false
		for _, c := range r.queue.Cells {
			if c.ID == cand {
				taken = true
				break
			}
		}
		if !taken {
			id = cand
			break
		}
	}
	brief := fmt.Sprintf(`活格（活动+待办）不足 %d，从绑定文件描述的排产路线里补格。
用 %s -c %s queue add --kind run|agent --cmd <命令> --verify <验证> --title <标题> [--brief <说明>] <id> 逐格加入队列（-c 给绝对路径：你的 cwd 是项目根）。
补不出可补的格时走放弃通道（写明「无可补」），不要硬凑。`, r.cfg.MinWindow, selfExe, r.cfgAbsPath)
	r.queue.Cells = append(r.queue.Cells, &Cell{ID: id, Kind: "refill", Title: "补格",
		Brief: brief, Status: "pending"})
	return true
}

// needsAttention 任何停机的落盘记录：原因 + 面板 + 最近流水 + 日志路径。
func (r *runner) needsAttention(reason, detail string) {
	var b strings.Builder
	fmt.Fprintf(&b, "# NEEDS-ATTENTION\n\n原因：%s\n\n%s\n\n", reason, detail)
	b.WriteString(r.renderPanel())
	b.WriteString("\n\n流水尾部：\n")
	if data, err := os.ReadFile(filepath.Join(r.workdir, "journal.jsonl")); err == nil {
		lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
		if len(lines) > 5 {
			lines = lines[len(lines)-5:]
		}
		for _, ln := range lines {
			b.WriteString("- " + ln + "\n")
		}
	}
	fmt.Fprintf(&b, "\n日志目录：%s\n", filepath.Join(r.workdir, "logs"))
	_ = os.WriteFile(filepath.Join(r.workdir, "NEEDS-ATTENTION.md"), []byte(b.String()), 0o644)
}

// renderPanel 面板文本（status 与 NEEDS-ATTENTION 共用）。
func (r *runner) renderPanel() string {
	var b strings.Builder
	fmt.Fprintf(&b, "面板（尝试 %d/%d，活格 %d，连续基础设施故障 %d）：\n",
		r.queue.Attempts, r.cfg.MaxAttempts, r.queue.LiveCount(), r.consecutiveInfra)
	if r.queue.CostUSD > 0 || r.queue.InputTokens > 0 || r.queue.OutputTokens > 0 {
		fmt.Fprintf(&b, "成本账本：$%.4f（输入 %d tok，输出 %d tok）\n",
			r.queue.CostUSD, r.queue.InputTokens, r.queue.OutputTokens)
	}
	for _, c := range r.queue.Cells {
		note := c.Note
		if r := []rune(note); len(r) > 80 {
			note = string(r[:80]) + "…" // 按 rune 截断，中文不乱码（评审2 R17）
		}
		fmt.Fprintf(&b, "- %s [%s] %s %s（重试 %d）\n", c.ID, c.Kind, c.Status, note, c.Retries)
	}
	return b.String()
}

// executeCell 跑一格，返回结论。giveup 文件在场即放弃（模型唯一的停下通道，
// 只能让循环更早停——它改变不了任何通过判定）。
func (r *runner) executeCell(ctx context.Context, cell *Cell, selfExe string) outcome {
	// 本格尝试数自增（queue add 重建格时归零，attempt 从 1 起算——队列全局计数只管预算）
	cell.Attempts++
	giveupPath := filepath.Join(r.workdir, "GIVEUP-"+cell.ID+".md")
	// 残留的放弃文件先清掉再开跑：blocked 格被人复位重跑时，旧 GIVEUP 不该判这一次的生死（评审2 R3）
	if err := os.Remove(giveupPath); err == nil && r.logf != nil {
		r.logf("cell %s: 清除残留 %s", cell.ID, filepath.Base(giveupPath))
	}
	switch cell.Kind {
	case "run":
		pass, tail, logPath := RunRunCell(ctx, r.cfg, cell, cell.Attempts)
		if pass {
			return outcome{kind: "pass", tail: tail, logPath: logPath}
		}
		return outcome{kind: "cell-red", tail: tail, logPath: logPath}
	case "agent", "refill":
		normalEnd, tail, logPath, tools, usage := RunAgentCell(ctx, r.cfg, cell, cell.Attempts, lastFailNote(cell), selfExe, r.logf)
		if _, err := os.Stat(giveupPath); err == nil {
			gv, _ := os.ReadFile(giveupPath)
			return outcome{kind: "giveup", tail: "giveup file present: " + lastLines(string(gv), 3), logPath: logPath, tools: tools, usage: usage}
		}
		if !normalEnd {
			return outcome{kind: "infra", tail: tail, logPath: logPath, tools: tools, usage: usage}
		}
		if cell.Verify == "" {
			// refill 与未写验证的 agent 格：会话正常结束即视为过（refill 的真判据在下面）
			return outcome{kind: "pass", tail: tail, logPath: logPath, tools: tools, usage: usage}
		}
		vpass, vtail := r.verifyOnly(ctx, cell)
		if vpass {
			return outcome{kind: "pass", tail: vtail, logPath: logPath, tools: tools, usage: usage}
		}
		return outcome{kind: "cell-red", tail: vtail, logPath: logPath, tools: tools, usage: usage}
	default:
		return outcome{kind: "infra", tail: "unknown cell kind " + cell.Kind}
	}
}

// verifyOnly 只跑验证命令（agent 格的完成判定）。
func (r *runner) verifyOnly(ctx context.Context, cell *Cell) (bool, string) {
	shell, err := ResolveShell(r.cfg.Shell)
	if err != nil {
		return false, "shell resolve: " + err.Error()
	}
	root := r.cfg.Root
	if root == "" {
		root = "."
	}
	out, code, _, _ := RunViaShellCtx(ctx, shell, cell.Verify, root, envSlice(r.cfg.Env), 300*time.Second)
	tail := lastLines(string(out), 20)
	if code != 0 {
		return false, fmt.Sprintf("verify exit=%d\n%s", code, tail)
	}
	return true, tail
}

// lastFailNote 上次失败给进提示词的证据：重试格带上次验证尾部。
func lastFailNote(cell *Cell) string {
	if cell.Retries > 0 && cell.Note != "" { // 建提示词时本格已标 running——看重试数+验证尾部，不看 Status（评审2 R1）
		return cell.Note
	}
	return ""
}

// Run 是 run 子命令的入口：装载、锁、守护、主循环。
func Run(ctx context.Context, cfgPath string) error {
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.Workdir, 0o755); err != nil {
		return fmt.Errorf("workdir: %w", err)
	}
	queuePath := filepath.Join(cfg.Workdir, "queue.json")
	var queue *Queue
	if _, err := os.Stat(queuePath); err == nil {
		// 坏文件在此处带行号原样返回（Review Focus 1）
		queue, err = LoadQueue(queuePath)
		if err != nil {
			return err
		}
	} else {
		queue = &Queue{}
	}
	// 上次异常退出留在 running 的格复位——半截产物由该格自己的重试或人处理
	for _, c := range queue.Cells {
		if c.Status == "running" {
			c.Status = "pending"
		}
	}
	r := &runner{cfg: cfg, queue: queue, workdir: cfg.Workdir, logf: func(f string, a ...any) {
		fmt.Println(stampLog(f, a...))
	}}
	if abs, err := filepath.Abs(cfgPath); err == nil {
		r.cfgAbsPath = abs
	}
	release, err := AcquireLock(cfg.Workdir)
	if err != nil {
		return err
	}
	defer release()

	selfExe, _ := os.Executable()

	// 新一次 run = 重新发车：残留的 STOP 与旧面板清掉，否则上次停机后永远起不来（评审2 R3）
	if err := os.Remove(filepath.Join(cfg.Workdir, "STOP")); err == nil {
		r.logf("清除残留 STOP——本次 run 视为重新发车")
	}
	if err := os.Remove(filepath.Join(cfg.Workdir, "NEEDS-ATTENTION.md")); err == nil {
		r.logf("清除旧 NEEDS-ATTENTION.md")
	}
	for {
		if reason := r.stopFilePresent(); reason != "" {
			r.needsAttention(reason, "STOP 文件出现，负责人请求停止")
			return nil
		}
		if ctx.Err() != nil {
			return nil // 正常收摊：锁由 defer 释放，running 复位留给下次启动
		}
		if reason := r.budgetExceeded(); reason != "" {
			r.needsAttention(reason, fmt.Sprintf("尝试已达上限 %d", r.cfg.MaxAttempts))
			return nil
		}
		if bid := r.queue.BlockedHead(); bid != "" {
			// 不跳格（§7.7）跨重启同样成立：队首 blocked 就停，等人处理，不绕过去跑后面的格（评审2 R4）
			r.needsAttention("blocked-head", "队首格 "+bid+" 处于 blocked——处理（改回 pending 或删格）后再发车")
			return nil
		}
		// 机器守护：每轮开头都跑（Review I1——启动时跑一次挡不住格与格之间机器变红）
		if cfg.Admit != nil {
			if err := WaitAdmit(ctx, *cfg.Admit, r.logf); err != nil {
				r.needsAttention("machine-guard", "admit did not pass: "+err.Error())
				return err
			}
		}
		if r.needsRefill() {
			if r.insertRefill(selfExe) {
				if err := r.saveQueue(queuePath); err != nil {
					r.needsAttention("queue-save", "补格入队后保存失败："+err.Error())
					return err
				}
			}
		}
		cell := r.queue.Next()
		if cell == nil {
			r.needsAttention("queue-empty", "队列排空：全部完成或无可做格")
			return nil
		}
		cell.Status = "running"
		r.queue.Attempts++
		if err := r.saveQueue(queuePath); err != nil {
			r.needsAttention("queue-save", "标记 running 后保存失败："+err.Error())
			return err
		}
		// 格级尝试数在 executeCell 入口自增——日志行打印的是即将开跑的那一次（+1）
		r.logf("cell %s attempt %d: %s", cell.ID, cell.Attempts+1, cell.Title)

		oc := r.executeCell(ctx, cell, selfExe)
		// 任何格跑完都重读合并——queue add 不只在会话里发生，人随时可以补格；
		// 不重读则新格被下一次 save 覆盖丢失（Review C1 扩展到全部格子，评审2 R5）
		isSession := cell.Kind == "agent" || cell.Kind == "refill"
		if err := r.reloadMerged(queuePath); err != nil {
			if isSession {
				// 盘上状态可疑（写坏/被清）时停机——拿内存态覆盖会把补的格一起抹掉
				r.needsAttention("queue-reload", "格子跑完后重读队列失败："+err.Error())
				return err
			}
			if r.logf != nil {
				r.logf("run 格后重读队列失败，继续（save 失败仍会显性停机）：%v", err)
			}
		}
		// 合并后 cell 指针可能已被换掉，取回本格的最新指针
		for _, c := range r.queue.Cells {
			if c.ID == cell.ID {
				cell = c
				break
			}
		}
		if ctx.Err() != nil {
			// 信号停机（Review I3）：先保住会话写盘的新格（上面已合并），
			// 再把在跑的格退回 pending——不烧重试、不记红；半截产物由下次启动的 running 复位接手
			cell.Status = "pending"
			if err := r.saveQueue(queuePath); err != nil {
				r.needsAttention("queue-save", "停机保存失败："+err.Error())
				return err
			}
			return nil
		}
		if cell.Kind == "refill" && oc.kind == "pass" {
			// refill 的真判据：补完之后活格过线；没过线=补不出来，不算红
			if r.queue.LiveCount() < r.cfg.MinWindow {
				oc = outcome{kind: "refill", tail: "refill-miss:无可补格", logPath: oc.logPath, tools: oc.tools, usage: oc.usage}
				r.lastRefillMiss = true
			}
		} else if cell.Kind != "refill" {
			r.lastRefillMiss = false // 有真格子可做，补格义务解除
		}
		stop := r.applyOutcome(cell, oc)
		if err := r.saveQueue(queuePath); err != nil {
			r.needsAttention("queue-save", "格子结论落盘失败："+err.Error())
			return err
		}
		if stop != "" {
			r.needsAttention(stop, "格子 "+cell.ID+" 的结论触发了停机规则")
			return nil
		}
		if cell.Status == "done" {
			if reason := r.runStopIf(ctx, cell); reason != "" {
				r.needsAttention(reason, "stop_if 对格子 "+cell.ID+" 返回 0")
				return nil
			}
		}
	}
}

// saveQueue 落盘队列。失败必须显性化：queue.json 是唯一状态源，盘上保不住
// 还继续调度等于让内存态裸奔（反目标：闸门坏了或读不到时静默当成通过）。
func (r *runner) saveQueue(path string) error {
	if err := r.queue.Save(path); err != nil {
		return fmt.Errorf("queue save: %w", err)
	}
	return nil
}

// reloadMerged 从盘上重读队列并与内存合并：已有 id 以内存状态为准（status/retries 归驱动器），
// 盘上多出来的 id（会话补的格）追加。Attempts 取两者较大值。
func (r *runner) reloadMerged(path string) error {
	disk, err := LoadQueue(path)
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for _, c := range r.queue.Cells {
		known[c.ID] = true
	}
	for _, c := range disk.Cells {
		if !known[c.ID] {
			c.Status = "pending" // 外来格一律按待做处理——状态字段归驱动器
			r.queue.Cells = append(r.queue.Cells, c)
		}
	}
	if disk.Attempts > r.queue.Attempts {
		r.queue.Attempts = disk.Attempts
	}
	return nil
}
