// run 格执行：跑 cell.Cmd 再跑 cell.Verify，两个退出码全 0 才算过。
// verify 起不来 = 未验证 = 不通过——验证缺席绝不放行。
package main

import (
	"context"
	"strconv"
	"strings"
	"time"
)

const (
	defaultRunTimeout    = 3600 * time.Second
	defaultVerifyTimeout = 300 * time.Second
)

// RunRunCell 跑一个 run 格：返回是否通过、verify 输出尾部（失败时带退出信息）、日志路径。
// ctx 取消时立即返回不通过（格级取消粒度：阶段之间检查，不中断子进程——超时归 RunViaShell 管）。
// 命令的 cwd 是项目根 cfg.Root，workdir 只放驱动器状态。
func RunRunCell(ctx context.Context, cfg Config, cell *Cell, attempt int) (pass bool, tail string, logPath string) {
	shell, err := ResolveShell(cfg.Shell)
	if err != nil {
		return false, "shell resolve: " + err.Error(), ""
	}
	if err := ctx.Err(); err != nil {
		return false, "cancelled before run", ""
	}
	root := cfg.Root
	if root == "" {
		root = "."
	}
	runTimeout := defaultRunTimeout
	if cell.TimeoutSec > 0 {
		runTimeout = time.Duration(cell.TimeoutSec) * time.Second
	}
	started := time.Now()
	cmdOut, cmdCode, cmdTimedOut, _ := RunViaShellCtx(ctx, shell, cell.Cmd, root, envSlice(cfg.Env), runTimeout)
	if err := ctx.Err(); err != nil {
		return false, "cancelled before verify", ""
	}
	if cmdCode == 0 && !cmdTimedOut {
		if err := runQuality(ctx, cfg, cell.ID, attempt); err != nil {
			if failure, ok := err.(checkResult); ok {
				cell.Category = failure.category
			}
			logPath, _ = WriteLog(cfg.Workdir, cell.ID, attempt, "run: "+cell.Cmd, append(cmdOut, []byte("\n"+err.Error())...), nil, time.Since(started))
			return false, err.Error(), logPath
		}
	}
	v := hostCheck(ctx, cfg, cell.ID, attempt, "verify", "verify", cell.Verify, nil)
	verifyOut, verifyCode, verifyTimedOut := v.raw, v.code, v.timeout
	cell.Category = v.category

	pass = cmdCode == 0 && !cmdTimedOut && verifyCode == 0 && v.category == ""
	tail = lastLines(v.text, 20)
	// 失败时把退出信息补进尾部——验证的证据必须自带为什么没过
	if !pass {
		var why []string
		if cmdTimedOut {
			why = append(why, "run timed out")
		} else if cmdCode != 0 {
			why = append(why, "run exit="+strconv.Itoa(cmdCode))
		}
		why = append(why, verifyFailNote(verifyTimedOut, verifyCode, verifyTimeout(cfg)))
		tail = strings.Join(why, "; ") + "\n" + tail
	}
	verdict := "verify: FAIL"
	if pass {
		verdict = "verify: pass"
	}
	combined := string(cmdOut) + "\n--- verify ---\n" + verifyOut + "\n" + verdict + "\n"
	var exitPtr *int
	if !cmdTimedOut && !verifyTimedOut {
		code := cmdCode
		if code == 0 {
			code = verifyCode
		}
		exitPtr = &code
	}
	header := "run: " + cell.Cmd + "\nverify: " + cell.Verify
	logPath, _ = WriteLog(cfg.Workdir, cell.ID, attempt, header, []byte(combined), exitPtr, time.Since(started))
	return pass, tail, logPath
}
