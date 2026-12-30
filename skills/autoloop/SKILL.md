---
name: autoloop
description: Use when 负责人说「自主模式」「自主运转」「自主循环」「继续跑」授权离开期间全程主导，或要从上一次自主循环的交接接续时。不触发：无授权的普通单任务、交互式协作。
---

# 自主模式（autoloop 驱动器）

负责人离开期间的循环由外部驱动器 `autoloop` 接手。先检查平台与版本。插件 bin 下 Apple Silicon 使用 autoloop，Intel Mac 用 autoloop-darwin-amd64，Windows x64 用 autoloop.exe，Linux 用 autoloop-linux-amd64 或 autoloop-linux-arm64。以下命令里的 autoloop 指所选可执行文件。

项目已提供交付检查时，可用 `init --verify '<检查命令>'` 生成 default_verify，核对绑定文件并 validate 后执行 `run "目标描述"`，续跑只需 run。未指定验收时不要猜测交付标准。

**先检查布局**。首次使用已有项目时，若发现根目录 autoloop*.json、旧 private/autoloop*、workdir、旧绑定或脚本，先按项目授权迁移。核实无活动驱动与运行锁，在每个工作树独立创建 .autoloop/ 并确认 Git 忽略，将配置放 config/、角色放 agents/、绑定放 rules/、运行目录放 state/。核对实际用途，保留无关数据。原样保留队列、日志、STOP、预算与未提交改动，更新 workdir、绑定、命令与脚本引用。所有相对路径以项目根为准。核验 git 状态、validate、status，未经恢复授权不得运行。禁止旧路径回退、重置队列或用 init 跳过迁移。

**目标模式**（已配置 `goal`）使用独立工作目录。新目标可用 `autoloop -c .autoloop/config/perf.json init --goal '<目标>' --verify '<最终验收命令>'` 初始化。核对项目约束和验收命令后，依次执行同一配置的 `validate`、`run` 和 `status`。由驱动器测基线、规划和复测，跳过手工入队。若基线已达标，直接核对 `GOAL-REPORT.md`。遇到停滞或异常，查看 `NEEDS-ATTENTION.md`。

发车前核对 `validate` 的角色模型、MCP、助手与审阅配置。目标模式按阶段批量规划，不运行普通队列的 decompose、refill 或 retro。要求三组模型分离的新目标使用 `goal.review` 和 `goal.require_distinct_models`。不擅自启用模型或服务。复查运行结果用 `status --models`，区分配置、实际观测和旧版退回信号。

**普通队列模式**按以下五步操作。

1. **缺配置就先补**：默认读取 `.autoloop/config/autoloop.json`，显式 -c 也只接受该目录的 JSON。新项目用 init，管理记录留在本工作树 .autoloop/，不得强制加入 Git。缺绑定文件，按 `docs/binding-template.md` 补出来（没有模板就先问负责人要路线）。配置校验不过 `autoloop validate` 就不发车。
2. **preflight**：`autoloop preflight`，绑定文件定义的「全绿」全过才继续，缺一不发。
3. **写队列**：从绑定文件的排产路线往队列里加格，默认只执行已排任务，每格必带验证命令：
   `autoloop queue add --kind run --cmd '<命令>' --verify '<验证>' --title '<标题>' <id>`
4. **后台发车并自证**：用绑定文件写明的后台启动方式拉起 `autoloop run`，然后核对三件：进程存在、`配置的 workdir 下的 logs/` 出现新日志、日志在推进。若任务已经退出，查 status 和验收记录，正常排空不要求仍有进程。
5. **报告并收摊**：贴 `autoloop status` 的输出 + 下一步。本会话到此结束——循环由驱动器接手，不靠这个会话活着。

负责人回来或需要人介入时看 `工作目录中的 NEEDS-ATTENTION.md`（异常停机时生成）；负责人要主动叫停时 `autoloop stop`，跑着的格做完后循环即停。
接续旧循环：先 `status` 核对现场（锁、队列、日志尾），再决定续跑还是处置。
