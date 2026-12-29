---
name: autoloop
description: Use when 负责人说「自主模式」「自主运转」「自主循环」「继续跑」授权离开期间全程主导，或要从上一次自主循环的交接接续时。不触发：无授权的普通单任务、交互式协作。
---

# 自主模式（autoloop 驱动器）

负责人离开期间的循环由外部驱动器 `autoloop` 接手。先检查平台与版本。插件 bin 下 Apple Silicon 使用 autoloop，Intel Mac 用 autoloop-darwin-amd64，Windows x64 用 autoloop.exe，Linux 用 autoloop-linux-amd64 或 autoloop-linux-arm64。以下命令里的 autoloop 指所选可执行文件。

项目已提供交付检查时，可用 `init --verify '<检查命令>'` 生成 default_verify，核对绑定文件并 validate 后执行 `run "目标描述"`，续跑只需 run。未指定验收时不要猜测交付标准。

**目标模式**（已配置 `goal`）使用独立工作目录。新目标可用 `autoloop -c perf.json init --goal '<目标>' --verify '<最终验收命令>'` 初始化。核对项目约束和验收命令后，依次执行同一配置的 `validate`、`run` 和 `status`。由驱动器测基线、规划和复测，跳过手工入队。若基线已达标，直接核对 `GOAL-REPORT.md`。遇到停滞或异常，查看 `NEEDS-ATTENTION.md`。

**普通队列模式**按以下五步操作。

1. **缺配置就先补**：项目根没有 `autoloop.json` 或绑定文件，按 `docs/binding-template.md` 补出来（没有模板就先问负责人要路线）。配置校验不过 `autoloop -c autoloop.json validate` 就不发车。
2. **preflight**：`autoloop -c autoloop.json preflight`，绑定文件定义的「全绿」全过才继续，缺一不发。
3. **写队列**：从绑定文件的排产路线往队列里加格，默认只执行已排任务，每格必带验证命令：
   `autoloop -c autoloop.json queue add --kind run --cmd '<命令>' --verify '<验证>' --title '<标题>' <id>`
4. **后台发车并自证**：用绑定文件写明的后台启动方式拉起 `autoloop -c autoloop.json run`，然后核对三件：进程存在、`workdir/logs/` 出现新日志、日志在推进。若任务已经退出，查 status 和验收记录，正常排空不要求仍有进程。
5. **报告并收摊**：贴 `autoloop -c autoloop.json status` 的输出 + 下一步。本会话到此结束——循环由驱动器接手，不靠这个会话活着。

负责人回来或需要人介入时看 `workdir/NEEDS-ATTENTION.md`（异常停机时生成）；负责人要主动叫停时 `autoloop -c autoloop.json stop`，跑着的格做完后循环即停。
接续旧循环：先 `status` 核对现场（锁、队列、日志尾），再决定续跑还是处置。
