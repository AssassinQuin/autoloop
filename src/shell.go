// 项目命令走指定 shell，CLI 参数按原值传给进程。
// cmd.exe 经 /d /s /c，兼容 POSIX 的 shell 经 -c。
package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// ResolveShell 解析配置给的 shell：绝对路径直接用，名字走 LookPath。
func ResolveShell(cfgShell string) (string, error) {
	if cfgShell == "" {
		return "", fmt.Errorf("shell: not configured")
	}
	if strings.ContainsRune(cfgShell, os.PathSeparator) {
		if st, err := os.Stat(cfgShell); err != nil {
			return "", fmt.Errorf("shell: %s not found", cfgShell)
		} else if st.IsDir() {
			return "", fmt.Errorf("shell: %s is a directory", cfgShell)
		}
		return cfgShell, nil
	}
	p, err := exec.LookPath(cfgShell)
	if err != nil {
		return "", fmt.Errorf("shell: %s not found in PATH", cfgShell)
	}
	return p, nil
}

// RunViaShell 经 shell 跑一条命令串：返回合并输出、退出码、是否超时、spawn 级错误。
// 超时杀整个进程组；env 是追加（os.Environ 之后），同名后者生效。
// exitCode 约定：spawn 失败 127；超时被杀非 0（杀后读到 0 的罕见情形按 124 记）。
func RunViaShell(shell, command, dir string, env []string, timeout time.Duration) ([]byte, int, bool, error) {
	return RunViaShellCtx(context.Background(), shell, command, dir, env, timeout)
}

// RunViaShellCtx 是带取消的同款执行：ctx 取消（驱动器收到信号）时整组杀掉在跑的子进程。
func RunViaShellCtx(ctx context.Context, shell, command, dir string, env []string, timeout time.Duration) ([]byte, int, bool, error) {
	return runShellCommon(ctx, shell, command, dir, env, nil, timeout)
}

// runShellCommon 是 shell 执行的唯一主体：进程组启动、超时/取消整组杀、合并输出。
func runShellCommon(ctx context.Context, shell, command, dir string, env []string, stdin []byte, timeout time.Duration) ([]byte, int, bool, error) {
	c := shellCommand(shell, command)
	c.Dir = dir
	if len(env) > 0 {
		c.Env = append(os.Environ(), env...)
	}
	setProcGroup(c)
	if stdin != nil {
		c.Stdin = strings.NewReader(string(stdin))
	}
	// 被杀进程组里有孙进程攥着输出管道时，Wait 会一直等——WaitDelay 兜底硬切
	c.WaitDelay = 2 * time.Second
	var buf strings.Builder
	c.Stdout = &buf
	c.Stderr = &buf

	if err := c.Start(); err != nil {
		return nil, 127, false, err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	timedOut := false
	var waitErr error
	select {
	case <-timer.C:
		timedOut = true
		killProcGroup(c.Process)
		waitErr = <-done
	case <-ctx.Done():
		// 驱动器收到信号：先整组杀子进程，不留孤儿会话烧 token
		timedOut = true
		killProcGroup(c.Process)
		waitErr = <-done
	case waitErr = <-done:
	}
	out := []byte(buf.String())
	if timedOut {
		code := 124
		if ee, ok := waitErr.(*exec.ExitError); ok && ee.ExitCode() != 0 {
			code = ee.ExitCode()
		}
		return out, code, true, nil
	}
	if waitErr == nil {
		return out, 0, false, nil
	}
	if ee, ok := waitErr.(*exec.ExitError); ok {
		return out, ee.ExitCode(), false, nil
	}
	return out, 127, false, waitErr
}

// RunViaShellStdin 是带 stdin 的同款执行（台账 Task6 裁决：Task 5 签名不动，
// agent 格的提示词经此进 stdin，不经 argv）。stdin 为 nil 时等价 RunViaShell。
func RunViaShellStdin(shell, command, dir string, env []string, stdin []byte, timeout time.Duration) ([]byte, int, bool, error) {
	return RunViaShellStdinCtx(context.Background(), shell, command, dir, env, stdin, timeout)
}

// RunViaShellStdinCtx 是带取消的同款执行（信号驱动的整组杀同 RunViaShellCtx）。
func RunViaShellStdinCtx(ctx context.Context, shell, command, dir string, env []string, stdin []byte, timeout time.Duration) ([]byte, int, bool, error) {
	// 借道环境变量把字节交给内层：临时包装脚本会破坏「单出口」原则，
	// 所以在 exec 层直连——复制 RunViaShell 的主体，多一行 Stdin 管线
	return runShellCommon(ctx, shell, command, dir, env, stdin, timeout)
}

// RunViaShellStreamCtx 是带行回调的同款执行：stdout 每到一行就调 onLine（实时，
// 供驱动器把格内活动流式写 live log），超时/取消/整组杀与合并输出的语义同 runShellCommon。
// stderr 不进回调（只进合并输出）。onLine 在 exec 的 stdout 拷贝 goroutine 里单线程调用。
func RunViaShellStreamCtx(ctx context.Context, shell, command, dir string, env []string, stdin []byte, timeout time.Duration, onLine func(string)) ([]byte, int, bool, error) {
	return streamProcess(ctx, shellCommand(shell, command), dir, env, stdin, timeout, onLine)
}

func streamProcess(ctx context.Context, c *exec.Cmd, dir string, env []string, stdin []byte, timeout time.Duration, onLine func(string)) ([]byte, int, bool, error) {
	c.Dir = dir
	if len(env) > 0 {
		c.Env = append(os.Environ(), env...)
	}
	setProcGroup(c)
	if stdin != nil {
		c.Stdin = bytes.NewReader(stdin)
	}
	// 同上：管道被脱离进程组的孙进程攥住时 WaitDelay 兜底
	c.WaitDelay = 2 * time.Second
	// 合并缓冲共用一把锁：stdout 行拆分与 stderr 原样写入分属两个拷贝 goroutine
	var mu sync.Mutex
	var buf bytes.Buffer
	lw := &lineWriter{mu: &mu, buf: &buf, onLine: onLine}
	c.Stdout = lw
	c.Stderr = &muWriter{mu: &mu, buf: &buf}

	if err := c.Start(); err != nil {
		return nil, 127, false, err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	timedOut := false
	var waitErr error
	select {
	case <-timer.C:
		timedOut = true
		killProcGroup(c.Process)
		waitErr = <-done
	case <-ctx.Done():
		// 驱动器收到信号：先整组杀子进程，不留孤儿会话烧 token
		timedOut = true
		killProcGroup(c.Process)
		waitErr = <-done
	case waitErr = <-done:
	}
	// 尾行（无换行结尾的残余）也交回调，一行都不丢
	if last := lw.flush(); last != "" && onLine != nil {
		onLine(last)
	}
	mu.Lock()
	out := []byte(buf.String())
	mu.Unlock()
	if timedOut {
		code := 124
		if ee, ok := waitErr.(*exec.ExitError); ok && ee.ExitCode() != 0 {
			code = ee.ExitCode()
		}
		return out, code, true, nil
	}
	if waitErr == nil {
		return out, 0, false, nil
	}
	if ee, ok := waitErr.(*exec.ExitError); ok {
		return out, ee.ExitCode(), false, nil
	}
	return out, 127, false, waitErr
}

// lineWriter 按行拆 stdout：全文进合并缓冲，完整行实时交 onLine，
// 无换行的残余留在 pending，收尾由 flush 交出。
type lineWriter struct {
	mu      *sync.Mutex
	buf     *bytes.Buffer
	onLine  func(string)
	pending []byte
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.buf.Write(p)
	w.pending = append(w.pending, p...)
	var lines []string
	for {
		i := bytes.IndexByte(w.pending, '\n')
		if i < 0 {
			break
		}
		lines = append(lines, string(w.pending[:i]))
		w.pending = w.pending[i+1:]
	}
	w.mu.Unlock()
	for _, ln := range lines {
		if w.onLine != nil {
			w.onLine(ln)
		}
	}
	return len(p), nil
}

// flush 交出无换行结尾的残余行；EOF 后缓冲里不该再留东西。
func (w *lineWriter) flush() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	last := string(w.pending)
	w.pending = nil
	return last
}

// muWriter 是带锁的丢弃式写入目标（stderr 进合并缓冲）。
type muWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (w *muWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

// envSlice 把配置的 env 映射转成 KEY=VAL 追加片。
func envSlice(m map[string]string) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	return out
}

// lastLines 取输出末 n 行（tail 的证据口径）。
func lastLines(s string, n int) string {
	s = strings.TrimRight(s, "\n")
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
