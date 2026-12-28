// 机器守护：发车前跑 admit 命令，退出 0 才放行（spec 第 7 节第 3 步）。
// 不通过按间隔重试并每次打一行读数——无痕的等待与挂死从外部不可区分（PITFALLS 教训）。
// 命令起不来或单次超 60s 一律按非 0 处理，绝不静默放行。
package main

import (
	"context"
	"errors"
	"os/exec"
	"runtime"
	"time"
)

// errAdmitTimeout 是等待超过 MaxWaitSec（或外层 ctx 取消）的哨兵错误。
var errAdmitTimeout = errors.New("admit: machine guard did not pass within the wait window")

// attemptHardCap 是单次 admit 尝试的硬超时：守护命令自己挂死时不无限等。
const attemptHardCap = 60 * time.Second

// WaitAdmit 阻塞直到放行（nil）或超时（errAdmitTimeout）。
// 外层 ctx 取消同样以 errAdmitTimeout 返回——调用方把它当「不放行」。
// logf 收到每次失败后的读数行，形如 admit waiting (12/1800s)。
// onRound 可变参：等待的每一轮（含 sleep 后的下一轮前）回调一次，供定期报告借道检查
// （第 16 节）；不传则行为与从前逐字一致。
func WaitAdmit(ctx context.Context, cfg AdmitCfg, logf func(string, ...any), onRound ...func()) error {
	var round func()
	if len(onRound) > 0 {
		round = onRound[0]
	}
	start := time.Now()
	for {
		attemptCtx, cancel := context.WithTimeout(ctx, attemptHardCap)
		ok := admitOnce(attemptCtx, cfg.Cmd)
		cancel() // 先撤 ctx 再判结果，避免漏杀子进程
		if ok {
			return nil
		}
		elapsed := time.Since(start)
		if elapsed > time.Duration(cfg.MaxWaitSec)*time.Second {
			return errAdmitTimeout
		}
		if logf != nil {
			logf("admit waiting (%d/%ds)", int(elapsed.Seconds()), cfg.MaxWaitSec)
		}
		select {
		case <-ctx.Done():
			return errAdmitTimeout
		case <-time.After(time.Duration(cfg.IntervalSec) * time.Second):
		}
		if round != nil {
			round()
		}
	}
}

// admitOnce 跑一次守护命令，退出 0 才算过。
// shell 按平台自选（台账 Task4 裁决）：unix sh -c，windows cmd /c。
func admitOnce(ctx context.Context, cmd string) bool {
	var c *exec.Cmd
	if runtime.GOOS == "windows" {
		c = exec.CommandContext(ctx, "cmd", "/c", cmd)
	} else {
		c = exec.CommandContext(ctx, "sh", "-c", cmd)
	}
	return c.Run() == nil
}
