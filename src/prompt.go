// 短会话提示词的三段拼装：当前角色规则 + 项目绑定 + 本格任务。
// 同一角色共用前两段——缓存命中与逐字稳定都靠这一点。
// lessons（踩坑本）插在 binding 之后、任务段之前：这段逐格可变，故意牺牲它的
// prompt cache 换新鲜度，rules+binding 前缀仍然稳定。
package main

import (
	"fmt"
	"os"
	"strings"
)

// PromptPrefix 同角色规则和绑定逐字稳定。
func PromptPrefix(rules, binding string) string {
	return rules + "\n\n" + binding
}

// BuildPrompt 组装一次短会话的完整提示词。
// lessons 非空时插在 binding 之后、本格任务之前（踩坑回灌段）；空则整段缺席。
// lastFail 非空时进末段（上次失败的验证尾部与日志尾），空则整段缺席。
func BuildPrompt(rules, binding, lessons string, cell *Cell, attempt int, lastFail string, selfExe string, giveupPath string, runtimeNote string) string {
	// 复盘/拆解格不跑验证命令，没有放弃通道。目标规划还须通过结构校验。
	//（「现状不改/不值得拆」是合法结论，GIVEUP 文件对它们不生效）
	verifyLine := "- 验证命令：" + cell.Verify
	giveupLine := fmt.Sprintf("\n- 放弃通道：这一格确实做不了时，把原因写进 %s 然后退出。不要改动其他任务或自行清理工作区，驱动器会按配置停机或重新规划。", giveupPath)
	if cell.Kind == "retro" || cell.Kind == "plan" {
		verifyLine = "- 验证命令：无（会话正常结束即过）"
		if cell.Kind == "plan" && strings.HasPrefix(cell.ID, "goal-plan-") && cell.PlanFor == "" {
			verifyLine = "- 验收条件：只提交规划结果，整批通过驱动器的 JSON 校验才会入队。"
		}
		giveupLine = ""
	}
	if cell.ReviewOf != "" {
		verifyLine = "- 批准后由驱动器执行回归：" + cell.Verify
		giveupLine = ""
	}
	task := fmt.Sprintf(`## 本格任务

- 编号：%s
- 标题：%s
- 说明：%s
%s
- 第 %d 次尝试
- 驱动器可执行文件：%s%s`, cell.ID, cell.Title, cell.Brief, verifyLine, attempt, selfExe, giveupLine)
	if cell.StopIf != "" {
		task += "\n- 停机检查（做完后驱动器自己跑）：" + cell.StopIf
	}
	if attempt > 1 && cell.ReviewOf == "" && cell.Kind != "plan" {
		task += "\n- 重试提醒：上一轮可能留下半截产物。动手前先核对现状（哪些已存在、哪些已完成），在现状上接着做，别重复已有效的部分。"
	}
	if lastFail != "" {
		task += "\n\n## 上次失败\n\n" + lastFail
	}
	if runtimeNote != "" {
		task += "\n\n## 运行参数快照（发车时点，判断红因与预算以此为准）\n\n" + runtimeNote
	}
	head := PromptPrefix(rules, binding)
	if lessons != "" {
		head += "\n\n## 前格踩坑（每格初始化必读）\n\n" + lessons
	}
	return head + "\n\n" + task
}

// maxLessonsRunes 是踩坑本注入的长度上限（字符）——新坑比旧坑值钱，超限保尾部。
const maxLessonsRunes = 4096

// loadLessons 每次 spawn 前现读踩坑本：文件缺席、空内容、未配置都返回空
// （prompt 里整段缺席，与不注入逐字一致）。超限保留尾部，截断处注明。
func loadLessons(path string) string {
	if path == "" {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil || len(strings.TrimSpace(string(data))) == 0 {
		return ""
	}
	s := string(data)
	if r := []rune(s); len(r) > maxLessonsRunes {
		s = "（前段已截断）\n" + string(r[len(r)-maxLessonsRunes:])
	}
	return s
}

// 仅约束可裁剪的历史证据，规则、绑定、任务与验收命令始终保留全文。
func contextTail(text string, limit int) string {
	if limit <= 0 {
		return text
	}
	r := []rune(text)
	if len(r) <= limit {
		return text
	}
	return "…" + string(r[len(r)-limit+1:])
}

// 只有显式分段的规则才裁剪，普通项目文件逐字保留。
func roleGuidance(rules string, c *Cell) string {
	const marker = "<!-- role:"
	if !strings.Contains(rules, marker) {
		return rules
	}
	role := c.Kind
	if c.ReviewOf != "" {
		role = "review"
	} else if role == "agent" {
		role = "worker"
	}
	parts := strings.Split(rules, marker)
	var b strings.Builder
	b.WriteString(parts[0])
	for _, section := range parts[1:] {
		name, body, ok := strings.Cut(section, "-->")
		if !ok {
			return rules
		}
		if strings.TrimSpace(name) == role {
			b.WriteString(body)
		}
	}
	return strings.TrimSpace(b.String())
}
