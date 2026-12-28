//go:build !windows

// claude 解析（unix）：PATH 上的 claude，形态记 "path"。
package main

import "os/exec"

// ResolveClaude 返回 claude 的绝对路径与形态（path/cmd/exe）。
func ResolveClaude() (string, string, error) {
	p, err := exec.LookPath("claude")
	if err != nil {
		return "", "", err
	}
	return p, "path", nil
}
