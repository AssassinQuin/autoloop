---
name: autoloop
description: Use when 负责人说「自主模式」「自主运转」「自主循环」「继续跑」授权离开期间全程主导，或要从上一次自主循环的交接接续时。不触发：无授权的普通单任务、交互式协作。
---

# 自主模式（autoloop 驱动器）

负责人离开期间的循环由外部驱动器 `autoloop` 转，不在本会话里转。本会话只做五件事：

1. **缺配置就先补**：项目根没有 `autoloop.json` 或绑定文件，按 `docs/binding-template.md` 补出来（没有模板就先问负责人要路线）。配置校验不过 `autoloop -c autoloop.json validate` 就不发车。
2. **preflight**：`autoloop -c autoloop.json preflight`，绑定文件定义的「全绿」全过才继续，缺一不发。
3. **写队列**：从绑定文件的排产路线往队列里加格，活格不少于配置的 `min_window`，每格必带验证命令：
   `autoloop -c autoloop.json queue add --kind run --cmd '<命令>' --verify '<验证>' --title '<标题>' <id>`
4. **后台发车并自证**：用绑定文件写明的后台启动方式拉起 `autoloop -c autoloop.json run`，然后核对三件：进程存在、`workdir/logs/` 出现新日志、日志在推进。三件齐才算发车成功。
5. **报告并收摊**：贴 `autoloop -c autoloop.json status` 的输出 + 下一步。本会话到此结束——循环由驱动器接手，不靠这个会话活着。

负责人回来或需要人介入时看 `workdir/NEEDS-ATTENTION.md`（任何停机都写它）；负责人要主动叫停时 `autoloop -c autoloop.json stop`，跑着的格做完后循环即停。
接续旧循环：先 `status` 核对现场（锁、队列、日志尾），再决定续跑还是处置。
