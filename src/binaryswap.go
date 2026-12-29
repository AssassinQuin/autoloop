// 二进制热换检测（提示档）：插件更新/重新构建会经原子 mv 换掉磁盘上的二进制
// 文件，跑着的进程守旧 inode 不受影响但也吃不到新版。格边界对一次文件身份，
// 发现被换只播报（日志+notify 事件 binary-swapped），不自重启——Windows 无 exec、
// 无人值守时自重启失败=循环断，停机后下次 run 自然生效。
package main

import (
	"fmt"
	"os"
)

// exeIdentity 二进制文件身份：size+mtime（跨平台通用——Unix 的原子 mv 换 inode、
// Windows 覆写都会动其中至少一个）。stat 失败返回 "?"，视为未知、不播报。
func exeIdentity(path string) string {
	fi, err := os.Stat(path)
	if err != nil {
		return "?"
	}
	return fmt.Sprintf("%d-%d", fi.Size(), fi.ModTime().UnixNano())
}

// checkBinarySwap 格边界检测：磁盘二进制与启动时身份不同且未播报过 → 播报一次。
// 进程仍用启动版跑到停机；负责人回来看到提示，重启即吃新版。
func (r *runner) checkBinarySwap() {
	cur := exeIdentity(r.exePath)
	if cur == "?" || cur == r.exeID || cur == r.exeAnnounced {
		return
	}
	r.exeAnnounced = cur
	r.logf("检测到驱动器二进制已更换（新文件已就位）；本 run 继续用启动版 %s（commit %s），停机后下次 run 生效", driverVersion, driverHash)
	r.sendNotify(NotifyEvent{Event: "binary-swapped",
		Detail: fmt.Sprintf("on-disk binary replaced; this run keeps build %s (commit %s) until restart", driverVersion, driverHash)})
}
