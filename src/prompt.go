// 短会话提示词的三段拼装（spec 第 8 节）：规则全文 + 项目绑定 + 本格任务。
// 前两段所有格逐字共用——缓存命中与逐字稳定都靠这一点。
package main

import "fmt"

// PromptPrefix 是提示词的前两段：规则全文 + 绑定全文，逐字稳定。
func PromptPrefix(rules, binding string) string {
	return rules + "\n\n" + binding
}

// BuildPrompt 组装一次短会话的完整提示词。
// lastFail 非空时进末段（上次失败的验证尾部与日志尾），空则整段缺席。
func BuildPrompt(rules, binding string, cell *Cell, attempt int, lastFail string, selfExe string, giveupPath string) string {
	task := fmt.Sprintf(`## 本格任务

- 编号：%s
- 标题：%s
- 说明：%s
- 验证命令：%s
- 第 %d 次尝试
- 驱动器可执行文件：%s
- 放弃通道：这一格确实做不了时，把原因写进 %s 然后退出——循环会停下等人，不要硬耗。`, cell.ID, cell.Title, cell.Brief, cell.Verify, attempt, selfExe, giveupPath)
	if cell.StopIf != "" {
		task += "\n- 停机检查（做完后驱动器自己跑）：" + cell.StopIf
	}
	if lastFail != "" {
		task += "\n\n## 上次失败\n\n" + lastFail
	}
	return PromptPrefix(rules, binding) + "\n\n" + task
}
