//go:build !windows

package main

import (
	"os"
	"syscall"
)

// 内核持有互斥权，进程崩溃即释放。不要删除 guard，否则新 inode 会绕过旧锁。
func lockGuard(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
