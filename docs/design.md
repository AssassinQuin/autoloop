# autoloop：通用自主循环执行插件 — 设计

状态：负责人 2026-12-28 批准。来源：2026-12-28「优化重构自主模式插件」一轮，先做了三路调研（Claude Code 官方机制、社区连续循环的做法与翻车记录、Windows Git Bash 命令坑与语言选型），调研结论见本文「做法比较」。

## 1. 意图

负责人离开期间，让 Claude Code 或 Codex CLI 把一串任务做完，并且满足四条：

1. **规则不随时间变松。** 循环跑多久，纪律都是全文。
2. **完成有凭据。** 一格任务做完没做完，不由模型说了算。
3. **长任务跑完有人接。** 几小时的采样、训练结束后，下一步自动开始。
4. **命令可靠。** 不靠模型每轮现拼 shell 命令。

并且**通用**：任何项目装上就能用，项目专属的东西全部外置；**不依赖 Python**；真正跑循环的是 Windows 训练机（Git Bash 宿主），这台 Mac 只做开发和自测。

## 2. 现有自主模式为什么不行

读代码与配置得出，负责人确认属实：

- **规则只靠模型记住。** 纪律写在 skill 正文里读一次；唯一的重新注入是用户发消息时贴面板，没人发消息就没有。官方文档写明压缩后只有 `CLAUDE.md` 保证重读，`PostCompact` hook 不能注入内容。
- **长会话本身会死。** tracker 2.3 记的两次会话死因都是上下文冲顶。
- **hook 坏了等于放行。** `Stop` hook 只有退出码 2 才拦停，其他退出码和启动失败都照常放行；hook 命令依赖当前目录和宿主 Python，`.claude/settings.json` 被 `.gitignore` 排除从未入库。
- **闸门读模型自己写的状态。** `check` 判 `panel.json`，面板由模型 `set`，标完成、凑格数即可过关。
- **面板脚本只认 Windows。** `tools/league/taskpanel.py` 写死 `D:\` 和 `powershell`，在 Mac 上读不到的指标静默当成正常。

## 3. 目标、非目标、反目标

**目标**

- 循环由一个外部程序驱动，每做一格起一个全新的短会话，做完就退。
- 一格是否完成，由驱动器运行该格声明的验证命令判定。
- 等后台任务期间零模型调用。
- 命令入口固定，带超时、日志、退出码。
- 同一份插件在 Windows（Git Bash）和 macOS 上运行。

**非目标（这一版不做）**

- 交互会话里的 hook 强制层、任务面板界面。
- 通知渠道（停机只落文件和退出码）。
- Claude Code 和 Codex CLI 之外的会话协议，以及同一工作区多格并行写入。
- 任务依赖图、多队列并发。
- 把 `tools/league/taskpanel.py` 等旧机制迁进来。

**反目标（做成这样即失败）**

- 模型有任何途径把一格标成完成。
- 用一个越来越长的会话承载循环。
- 探针、验证、闸门坏了或读不到时静默当成通过。

## 4. 约束

- 不依赖 Python；驱动器用 Go，目标机零安装（本机实测 Go 1.26.3 交叉编译 windows/amd64、darwin/arm64、linux/amd64 各约 2 MB）。
- Windows 上 hook 和 `claude` 的 shell 工具都依赖 Git Bash；PATH 里的 `bash`、`python` 可能被 System32 的 WSL 版和 WindowsApps 的假程序顶替。
- Git Bash 调原生程序时会把 `/foo` 改写成安装根下的路径（`MSYS_NO_PATHCONV=1` 可关）。
- macOS 自带 bash 3.2、没有 `timeout`。
- headless 实测（本机，Claude Code 2.1.345，经代理端点）：`claude -p … --max-turns 1 --output-format json` 可用，起一个全新短会话 13 秒，基础开销 2.9 万 token。
- 仓库硬规则不变：不入库凭据和真实对局日志，不起服务器，不涉及金钱。

## 5. 做法比较

| 做法 | 规则衰减 | 完成凭据 | 长任务跑完有人接 | 命令可靠 | 等待期花费 |
|---|---|---|---|---|---|
| A 修现有的：同会话循环，hook 改成坏了也拦停，面板换 Go | 根治不了 | 仍读模型写的面板 | 没有 | 模型现拼 | 高，每轮重计费 |
| **B 外层驱动器 + 每格一个短会话（选定）** | 每次全文重读 | 驱动器跑验证命令 | 等进程即可 | 固定入口 | 零 |
| C 现成的：原生 `/loop`、ralph-loop 插件、GSD、task-master | 多数仍在同一会话里 | ralph 的完成承诺作者自述不可靠 | `/loop` 间隔上限 1 小时 | 各异 | 中到高 |

选 B 的理由：A 治不了同会话的衰减和死亡；C 是交互式框架，不给外部验证，也不解决等待期唤醒。三个独立来源（GSD「文件系统验证才是真相源」、OpenAI 的验证失败先修再走、Anthropic 的从环境取事实评估进度）都指向把完成判定移出模型。

## 6. 形态

独立仓库，仓库根即插件根目录（名称与位置待定，见第 12 节）：

```
autoloop/
  .claude-plugin/plugin.json
  .claude-plugin/marketplace.json      本地 marketplace，供 /plugin marketplace add 与 install
  bin/autoloop                          启动脚本（POSIX shell，按 uname 选平台产物再 exec），入库
  bin/autoloop-<平台>.<ext>             三个平台构建产物，发布时入库（第 17 节）；bin/ 自动进 Bash 的 PATH
  skills/autoloop/SKILL.md              薄 skill：负责人说「自主模式」时模型做什么
  rules.md                              驱动器每次喂给短会话的规则全文
  scripts/build.sh                      一次构建三个平台，产出 dist/（可安装的插件目录）
  src/                                  Go 模块与测试
```

这一版没有 hook。可执行文件随插件仓库分发：发布时三平台产物入库，目标机装/更插件即得二进制，不需要 Go（第 17 节）；`scripts/build.sh` 产出 `dist/autoloop/` 供本机自测。设计文档先落在本仓库 `docs/superpowers/specs/`，建仓时随迁。

## 7. 驱动器

命令七个：`init`（新项目铺骨架）、`validate`、`preflight`、`queue`（`list`/`add`/`rm`）、`run`、`status`、`stop`。配置用 `-c <路径>` 指定，缺省当前目录的 `autoloop.json`。

**`run` 的主循环**

1. 校验配置；把上次异常退出留在 `running` 的格复位为 `pending`；写锁文件（含 pid），重复启动直接退出并报错。
2. 每轮开头依次检查，任一命中即停并写 `NEEDS-ATTENTION.md`：有停止请求文件；尝试次数达到上限；机器守护等待超时。
3. 机器守护：运行配置里的 `admit` 命令，退出码 0 才放行。不通过则按间隔重试并每次打一行读数（已等多久、上限多久）；命令启动失败或超时按不通过处理。
4. 补格：活格（未完成）少于 `min_window` 时，在队尾加一格内置的「补格」任务，同时最多存在一格。
5. 取第一格 `pending`；没有则停（队列排空）。
6. 执行该格：
   - `run` 类：运行 `cmd`，带超时。
   - `agent` 类：起一个全新短会话（第 8 节），读取其 JSON 结果里的退出码、错误标志、轮数、耗时和 Token 用量。
7. 分两类记账：
   - **格子红**：短会话正常结束（或 `run` 类命令跑完），验证不通过；短会话把轮数用满也算。重试数加一、标 `red`；达到 `max_retries` 标 `blocked` 并整条循环停止。不跳格：重启后队首（第一个非 done 格）是 blocked 同样停机，不绕行。
   - **基础设施故障**：agent 命令 启动失败、没拿到结果 JSON、结果带错误标志、驱动器侧超时、`admit` 命令启动失败。不消耗这一格的重试数，格子退回 `pending`；连续两次即整条循环停止。任何一次正常结束的尝试都会把连续计数清零。
8. 放弃通道：短会话判断这一格做不了时，写 `workdir/GIVEUP-<格id>.md` 说明原因后退出。驱动器见到就把这一格标 `blocked` 并整条循环停止。这个通道只能让循环更早停，不能让任何一格通过。
9. 验证通过则标 `done`，然后运行 `stop_if`（如有），退出码 0 即整条循环停止。
10. 每次尝试写一行 `journal.jsonl`（含类别：通过、格子红、基础设施故障、放弃，以及会话用过的工具名与会话用量），并在标准输出打一行状态。会话用量（输入、输出与缓存 token；键缺席即不计）累计进 `queue.json`，`status` 与 `NEEDS-ATTENTION` 面板露出「Token 用量」行——只记账，不设闸。
11. 短会话的结果 JSON 按「subtype 优先」判级：`subtype:error_max_turns`（轮数用满）不算基础设施故障——按第 7 条算格子红，带验证命令的交给验证判定；其余 `is_error:true`（会话级失败：API/登录态故障）按基础设施故障处理，不烧这一格的重试。
12. 驱动器收到 SIGINT/SIGTERM：在跑的格子的整组子进程被杀掉（不留孤儿会话烧 token），格子退回 `pending`——不烧重试、不记结论，下次启动接续。
13. 队列保存失败（`queue-save`）或格子跑完后重读队列失败（`queue-reload`）：立即停机并写 `NEEDS-ATTENTION.md`。`queue.json` 是唯一状态源，盘上保不住时继续调度等于让内存态裸奔；重读失败也不拿内存态覆盖盘上文件，会话补的格不会被静默抹掉。
14. 新一次 `run` 启动清掉残留的 `STOP` 与旧 `NEEDS-ATTENTION.md`（重新发车）；每格开跑前清掉本格上一次的 `GIVEUP-<格id>.md`——人复位重跑不被旧文件判死。运行中出现的 STOP 仍当轮生效。

「补格」任务的验证由驱动器内置（活格数达到 `min_window`）；补不出来不算红，记「无可补」后继续排空队列。

**`run` 在前台运行。** 后台化是启动方的事：skill 用项目绑定文件里写的后台启动方式拉起驱动器。启动它的会话结束后驱动器是否存活，列在 Windows 验收里。

**格子命令和短会话的工作目录是项目根**（配置文件 `autoloop.json` 所在目录）；`workdir` 只放驱动器自己的状态文件。

**状态文件**（配置里的 `workdir` 下）

- `queue.json`：有序任务列表。每格：`id`、`kind`（`run`/`agent`/`refill`）、`title`、`cmd`（run 类）、`brief`（agent/refill 类）、`verify`、`timeout_sec`、`stop_if`、`model`（逐格模型覆盖）、`status`、`retries`、`attempts`（本格执行到的尝试数）、`note`（最近一次验证输出的末尾若干行）、`history`。队列级另有全局 `attempts` 与 Token 用量累计 `input_tokens`/`output_tokens`。装载时校验格子完整性：run 格必带 `cmd` 与 `verify`（否则 `shell -c ''` 退出 0，完成判定空转），未知 `kind`、空 `id` 拒载；agent 格 `verify` 可空是已实现语义（会话正常结束即过）。
- `journal.jsonl`、`logs/<UTC戳>-<格id>-<第n次>.log`（首行命令、尾行退出码与时长）、`RUN.lock`、`STOP`、`NEEDS-ATTENTION.md`。

状态字段只有驱动器写；`queue` 子命令没有改状态的入口。

**停止规则全部是配置里的数**：`max_attempts`（驱动器执行尝试的总次数，格子红的重试和补格都算，记在状态文件里，重启后续计）、`max_retries`、每格的 `stop_if`、`admit` 的最长等待、连续基础设施故障两次。项目要表达「连续三轮无提升就停」，写在一个判断脚本里挂到 `stop_if`。

## 8. 短会话

每次调用由三段拼成，前两段逐字不变（所有格共用，便于缓存命中）：

1. `rules.md` 全文：从现有 skill 提炼的通用纪律——闸门决定数字、自决三问、不问人（做不了就停下说明）、阶段闸四件套、发车自证、大读取派子代理、批量走 MCP、工具化与复盘。
2. 项目绑定文件全文：配置里 `binding` 指向的项目文件，写「全绿」定义、管线命令、路径、口径。
3. 本格任务：编号、标题、说明、验证命令、第几次尝试、上次失败时的验证输出尾部与日志尾部、`autoloop` 可执行文件的绝对路径、放弃通道的文件路径。重试格（第 2 次起）另带幂等提醒：上一轮可能留下半截产物，先核对现状再动手。

规则明写：只做这一格；不能向人提问；不能改 `queue.json` 的状态；补格只能从项目路线文件里取；做不了就走放弃通道。

调用参数来自配置的 `agent` 段：命令模板、`max_turns`、`permission_mode`、`allowed_tools`、`disallowed_tools`、`model`（全局模型，格子的 `model` 字段逐格覆盖）、`mcp_allow`（按后端限制会话内的 MCP，见 §19）、`bundled_skills`（false=驱动器生成 settings 关内置技能）、`extra_args`（逐字追加到 spawn 参数末尾的逃生舱）、`max_wall_minutes`（墙钟预算，到点整组杀掉按失败重试）、`quiet_minutes`（无 tool_use 静默告警阈值）。`permission_mode` 不设缺省，配置里没写就拒绝启动。轮数上限是硬界；`--max-budget-usd` 在代理端点下的读数未核实，不用它做闸门。

**权限模式选 `auto`**（负责人授权设计者选定并在报告里说明，2026-12-28）。官方对各模式的定位：`auto` 由分类器逐条放行或拦截，用于长任务；`bypassPermissions` 限定在隔离的容器和虚拟机里用；`dontAsk` 只放行预先列出的工具，其余拒绝。长跑发生在真机上而不是隔离环境里，所以不用 bypass；构建、测试、修红是开放动作，白名单列不全，所以不用 dontAsk。负责人现有的交互会话用的也是 `auto`。模板另外把 `AskUserQuestion` 放进 `disallowed_tools`，项目可在 `allowed_tools` 里列出常用命令以减少分类开销。`auto` 在目标机的账号和端点上是否可用，由 Windows 冒烟确认。`validate` 对 `bypassPermissions` 出提醒（不拒）——白名单保留它是给隔离容器的。

## 9. 项目配置

`autoloop.json`（纯数据，不用 Python，标准库可读）。校验出错时逐条报出，不带病启动。未知键逐条报（顶层与 `agent`/`admit` 嵌套都查）——拼错的预算键不会静默失效。相对路径（`workdir`、`binding`、`rules_file`、`lessons_file`）以配置文件所在目录为基准解析，从任何目录调用 `run`/`status` 都指向同一份状态。

- `workdir`：状态与日志目录。
- `binding`：项目绑定文件路径。
- `shell`：执行 `cmd`/`verify`/`admit` 所用的 shell。
- `env`：附加环境变量。
- `agent`：第 8 节的调用参数。
- `admit`：机器守护命令、重试间隔、最长等待；不写即关闭，`status` 显示「机器守护：关」。
- `preflight`：发车前必须全过的命令清单。
- `min_window`、`max_attempts`（全局尝试上限，重启续计）、`max_retries`。
- `lessons_file`：踩坑本路径，空=不注入；每次 spawn 前现读，改了即时生效。
- `rules_file`：规则文件路径，空=可执行文件旁上一级的 `rules.md`。

## 10. skill

`skills/autoloop/SKILL.md` 只在负责人说「自主模式」「自主循环」「继续跑」时触发，步骤固定：

1. 没有配置和绑定文件就先补出来。
2. `autoloop preflight`，缺一不发。
3. 从项目路线写首批任务进队列，不少于 `min_window` 格，每格带验证命令。
4. 后台启动 `autoloop run`，然后自证三件：进程在、日志落盘、日志在推进。
5. 报告面板与下一步，会话结束。循环不在这个会话里。

## 11. Windows 上必须做到的

- shell 与 `claude` 的路径由驱动器解析成绝对路径；解析时跳过 System32 与 WindowsApps 下的同名程序，或按配置给的绝对路径。
- 直接启动目标程序，不经 PowerShell 包装；命令字符串作为单个参数交给 shell。
- `claude` 按三种形态依次解析：原生 `claude.exe` 直接启动；npm 的 `claude.cmd` 垫片经 `cmd.exe /c` 启动；都没有再用 PATH 上的 `claude`。配置的 `agent.cmd` 可覆盖。`validate` 打印解析到的是哪一种。
- 文件读写一律 UTF-8、LF。
- `validate` 在目标机上一次查完：配置、绑定文件可读、`agent.cmd` 真探一次 `--version`（`claude -p` 这类带参形式也兼容）、解析到的 shell、跑一次 `bash -c "echo ok"`、工作目录可写。这是 Windows 上的验收入口。

## 12. 已知限制与待负责人定的事

**限制**

- 模型手改 `queue.json` 防不了，靠规则约束和 `status` 可查；不做签名。放弃通道是模型写的文件，但它只能让循环停下。
- 后台启动的驱动器在启动它的会话结束后是否存活，取决于目标机，设计上不解决，靠 Windows 验收确认。
- 每格短会话要重新读项目上下文，单格启动成本约 2.9 万 token 起。
- Windows 上从驱动器启动 `claude -p` 的行为只能在那台机器上验证。
- 代理端点下长时间 headless 的登录态是否稳定，未验证。

**已定（负责人，2026-12-28）**

1. 「活格少于 5 就拦停」改成「派一格补格任务、不拦停」。
2. 权限模式由设计者按项目规则与目标选定并在报告里说明：`auto`（第 8 节）。
3. 插件仓库 `autoloop`，独立本地仓库、独立远端，通用插件（不含任何具体项目的信息）；本文件建仓时随迁。
4. 设计批准执行。旧机制（`.claude/skills/autonomous-mode`、`tools/league/taskpanel.py` 及其测试、机器上的 `.claude/settings.json` hook）在 Windows 验收通过前一律不动，通过后退役，删除前另列清单等确认。
5. `max_attempts` 缺省 1000（按尝试计、重启续计；项目可在配置里改小）。
6. 无人值守权限模式白名单固定为 `auto` / `acceptEdits` / `dontAsk` / `bypassPermissions`，本项目缺省用 `auto`；`validate` 对 `bypassPermissions` 出提醒不算失败。（5、6 为负责人 2026-12-28 会话内确认补记）
7. 循环要有自动目标优化：复盘格机制（第 15 节），Windows 验收通过后实现。（负责人 2026-12-28 拍板；同日负责人指令「定期复盘要实现」，已提前于 Windows 验收实现，见第 15 节）
8. 要有定期报告与通知：完成通知、进度报告、队列改动与复盘结论报告（第 16 节），Windows 验收通过后实现。（负责人 2026-12-28 拍板；同日随第 15 节一并实现——复盘结论的报告通道就是它）
9. 发版要有版本号、git 插件通道分发与更新、全平台免编译：单通道 = 插件仓库本身，bin/ 平台产物入库，版本只写 plugin.json（第 17 节）。（负责人 2026-12-28 拍板）
10. 两种执行器统一记录 Token 用量。旧配置的 `max_cost_usd` 只作兼容提示，金额不参与调度。
11. 队列合并以盘为准删除：盘上消失的 id（`queue rm`）从内存移除，在跑格例外（save 时机 ≠ 被删）。（2026-12-28 真实项目循环实测暴露的复活 bug）
12. 长任务大任务进一步拆分：拆解格机制（第 18 节），`queue add --decompose` 标记、驱动器插 plan 格拆分。（负责人 2026-12-28 指令）
13. 模型分层与团队：分发/拆解/复盘用 `team.planner_model`，执行格用 `team.worker_model`，执行缺省回落 `agent.model`（第 18 节）。（负责人 2026-12-28 指令）
14. 任务执行遵守工程纪律：设计模式、解耦、文件与函数单一职责——进 rules.md 通用层，不做驱动器闸门。（负责人 2026-12-28 指令）
15. 通用 agent 角色注册表：agents 段项目自定义角色（稀疏覆盖+角色专用纪律册），格子 --agent 指定，未知角色双侧拦截（第 19 节）。（负责人 2026-12-28 指令）
16. 代码生成重点设计单元测试：测试是第一交付物，进 rules.md 通用层与代码角色纪律册骨架（第 19 节初始化段）。（负责人 2026-12-28 指令）
17. 插件初始化：`autoloop init` 一条命令探测本机 mcp/插件能力、铺项目配置与知识文件骨架、按项目栈生成最小子 agent；详细子 agent 配置归各项目，插件不预设（第 19 节初始化段）。（负责人 2026-12-28 指令）
18. 初始化生成的子 agent 带 `autoloop-` 前缀（autoloop-coder / autoloop-reviewer）：与项目自己的子 agent 划清归属，仅 autoloop 循环的格子会话派发，普通会话不自动触发。（负责人 2026-12-28 指令「属于 autoloop-项目-类型 子agent 用于区分？仅我们 autoloop 来用？」）
19. `team` 段退役，模型分层收敛进 `agents` 注册表内置角色 worker/planner（一处表达，删糖衣层）；init 的子 agent 种子改插件模板数据（templates/agents/，占位替换），种子正文兜底内置；绑定模板铺标准流程约定（decompose 拆解、复盘回灌落点、分层配法）。（负责人 2026-12-28 指令「按推荐做①③：team 段退役 + init 模板化 + 标准流程绑定模板」）
20. verify 墙钟可配：顶层 `verify_timeout_sec`（秒，正整数，缺省 300）——agent/run 格 verify 闸门共用；stopIf 快检维持 300s。起因：B 类两遍幂等验收 ≥860s，写死 300s 数学上不可能过（b3-3 giveup 实证）。（负责人 2026-12-29 授权自主修复）
21. verify 红因显性化：超时红记 `verify timeout (limit X)`，与退出码红区分——裸 exit=-1 与真失败同码曾把可配性问题伪装成普通红格，三连红才挖出根因。（2026-12-29 流程复盘裁决）
22. 运行参数快照进每格提示词：verify 上限、角色与执行器、驱动器版本与 commit 随提示词注入——格子判断红因与预算、确认「哪份二进制在跑」以发车时点参数为准，不凭过期 journal 认知行动（attempt-4 凭旧认知 giveup 实证）。（2026-12-29 流程复盘裁决）
24. 运行中二进制被换=提示档：格边界对一次文件身份（size+mtime），发现被换只播报（日志 + notify 事件 `binary-swapped`），同一份新文件只播一次；不自重启（Windows 无 exec、无人值守自重启失败=循环断），停机后下次 run 生效。自重启档等真实出现「跨天长跑必须无缝吃新版」需求再议。（负责人 2026-12-29 指令「做①提示档」）
23. 配置热重载：格边界重读 autoloop.json 的安全键（verify 上限/复盘节奏/复盘上限/补格窗口/通知/agents 注册表/mcp_allow/subagent_mcp），启动期绑定键（cmd/workdir/binding/权限模式）不热载；解析失败保留旧值记驱动器日志，不停机。角色校验仍由 spawn 时检查兜底。（2026-12-29 流程复盘裁决）

**设计者自定的事项**（实现者检查提出，按现有规则定下，负责人可改）

- 基础设施故障与格子红分开记账（第 7 节），故障不消耗重试数、连续两次停机。依据是现有纪律「同命令二连崩先停发车诊断」。
- 放弃通道（第 7 节）。依据是现有纪律「做不了就停下报告，不硬耗」；省掉不可能的格被原样重试三次。
- `max_attempts` 按尝试计、重启续计。
- 驱动器前台运行，后台化交给启动方；Windows 上是否存活列入验收。
- 可执行文件不进 git，以 `dist/` 目录分发。（第 17 节推翻，2026-12-28：发布时平台产物入库随插件分发）
- `claude` 在 Windows 上按三种形态解析。

**外部评审遗留、未拍板（2026-12-28 第二份评审提出）**

- 基础设施故障退避重试（现行：连续两次即停机，依据「二连崩先停发车诊断」纪律）
- 验证防绕弱：refill 验证命令白名单，或关键文件哈希校验
- 处理 blocked 格的显式子命令（`queue retry <id>` / `queue skip <id>`）

## 13. 验收

1. **macOS**：`go test ./...` 全过（队列选取、通过与否的判定、重试与拦停、基础设施故障的记账与二连停机、放弃通道、停止规则、补格、提示词前缀逐字稳定、配置校验、锁恢复）；用假的模型命令和验证命令跑通七种情形——三格正常完成、一格红到拦停并落 `NEEDS-ATTENTION.md`、模型命令连续两次起不来导致停机、运行中杀掉驱动器后重启续跑、队列保存失败停机、会话后重读失败停机、Token 用量累计与面板展示。
2. **Windows（负责人执行）**：`autoloop validate` 全部通过；两格冒烟循环跑完；后台启动它的会话结束后驱动器仍在运行；一次不少于 2 小时的真实等待期间模型调用数为零，结束后下一格自动开始；`bin/autoloop` 启动脚本在 Git Bash 下解析到正确平台产物；插件更新重 clone 时若驱动器正从旧 cache 目录运行，运行不损坏（Windows 文件锁行为实测）。
3. **本仓库**：用插件绑定跑完一轮真实流程。
4. 插件目录内搜不到 Python。

## 14. 留给实现者

- Go 包的划分、数据结构与测试组织。
- 提示词经标准输入还是参数传入。
- `logs/` 的轮转与清理策略（配置项留给项目）。
- `scripts/build.sh` 与 marketplace 清单的具体内容。
- `status` 的排版。

## 15. 复盘格（已实现，2026-12-28——负责人指令「定期复盘要实现」，提前于 Windows 验收）

负责人 2026-12-28 拍板「要有自动目标优化」。三条路比较：A 经验自动沉淀（每格结论自动追加踩坑本，不动队列权限）；B 复盘格（下）；C 目标自重写（复盘可改绑定文件的「全绿」定义——模型改自己的及格线，正中反目标，不做）。选 B；A 是 B 的子集（本节会话输入本来就带 journal 证据，踩坑本照常注入），不单做。

**信任边界**：模型「往队列加格」的权限补格已经开了——新格靠各自验证命令把关。复盘只推广这个边界，不碰判级：模型提议，闸门裁决。铁线两条：复盘永远不能把任何格标成 done；只能动 pending 格（done/running/red/blocked 一律不碰）。

**机制**

- 触发：每完成 `retro_every` 格（配置，0=关，缺省关）在队尾插一格 `retro` 类内置任务；同时最多一格，且与补格互斥——活格不足先补格，饿死风险优先于优化。
- 会话输入：rules.md、绑定文件、journal 尾部若干行、当前队列面板、路线文件路径、selfExe 绝对路径、这是第几次复盘、还剩几次。
- 获准三件事：改写路线文件（规则约束，驱动器不校验内容）；`queue add` 加新 pending 格；`queue rm <id>` 删格（子命令侧校验，仅 pending 放行）。不做重排——删了重加即可表达顺序，少开一个口子。
- 不获准：改任何已写入格的 `cmd`/`verify`——验证命令一经写入即冻结（设计者自定，负责人可改），改验证等于改及格线，与 C 只差一步；碰状态字段。
- 判级：正常结束即过（同 agent 格 verify 可空语义），journal 记 `retro` 类别，note 带改动摘要；「现状不改」是合法结论，不强制凑改动。启动失败、无结果 JSON、超时按基础设施故障。
- 约束：`LiveCount` 不计 retro 格（同 refill）；`max_retros`（整次 run 上限，配置）与全局 `max_attempts` 双闸；计入 Token 用量。
- 报告：复盘结束走第 16 节通知，事件带改动摘要——后续任务的修改对人可见。
- 防绕：模型加的格验证命令可能是 `true`——§12 未定项「refill 验证命令白名单」对 retro 一并适用，做就一起做。
- 等价表达：复盘想「这格不用做了」= 删 pending 格；想「换条路」= 删旧格加新格并改路线文件。blocked 格救不了（删不掉），必须人来。

**实现落点（2026-12-28）**：配置键 `retro_every` / `max_retros`（顶层，0=关/不限，负数拒）。触发节奏按正格（run/agent）的 done 计数，refill/retro 自身不计；计数与「补格优先」的让路都是内存态，重启后节奏重算——已插复盘总数 `retros` 入盘（queue.json），max_retros 闸跨重启有效。复盘格没有放弃通道：GIVEUP 文件对它不生效，「现状不改」合法。`queue rm` 自此只放行 pending 格（子命令侧校验，即本节的收口）——blocked/队首处置改由手工编辑 queue.json（NEEDS-ATTENTION 的指引不变）。

## 16. 通知与定期报告（已实现，2026-12-28，随第 15 节同批）

负责人 2026-12-28 拍板：要有定期报告、完成通知、当前进度、队列改动与复盘结论的报告。这推翻第 3 节非目标里的「通知渠道（停机只落文件和退出码）」——文件与退出码照旧，通知是加在之上的出口。

**形态与 `admit` 同构**：配置一条 `notify` 命令，驱动器在事件点调用；不设缺省，不写即关闭，`status` 显示「通知：关」。驱动器不挑渠道（osascript、Windows toast、webhook 都是项目配置的事），只保证把结构化事件以一行 JSON 从 stdin 交给命令（event、cell_id、title、attempt、cost、改动摘要、面板文本），命令走配置的 shell 与第 11 节同一套解析。

**事件点**

- `cell-done`：格子完成，带验证摘要与 Token 用量。
- `cell-red`：格子红，带验证输出尾部；达到 `max_retries` 的 blocked 归入下一类。
- `stopped`：任一停机（拦停、二连故障、放弃通道、队列保存/重读失败、`max_attempts`），带原因与面板。
- `retro`：复盘结束，带改动摘要（第 15 节）。
- `report`：定期进度报告——当前面板 + 最近几条 journal。墙钟间隔 `report_minutes`（配置，0=关）；驱动器单线程，「定期」以格为界：每格结束与 admit 等待循环每轮检查间隔，超了就发。纯驱动器动作，零模型调用，不破目标 3。

**失败处理**：通知命令失败或超时不停循环——通知不是闸门；但记 journal（类别 `notify-fail`）并打一行日志，不静默。

**实现落点（2026-12-28）**：配置键 `notify`（顶层命令串，空=关）与 `report_minutes`（顶层分钟数，0=关）。事件一行 JSON 从 stdin 进命令，字段：`event`、`cell_id`、`title`、`attempt`、`input_tokens`、`output_tokens`（格级事件=本格会话用量，stopped/report=队列累计）、`tail`、`reason`、`detail`、`panel`；cwd=项目根，走配置的 shell，30 秒硬超时。report 时钟起点 = run 启动时刻，内存态（重启重算）；检查点在每格结束与 admit 等待循环每轮。`status` 露出「通知：…」与「复盘：…」两行，关了明说。

## 17. 版本、分发与更新（已定，Windows 验收通过后实现）

负责人 2026-12-28 拍板：发版要有版本号、走 git 自动更新、所有平台不用自己编译。官方机制先核实（2026-12-28 实抓，出处见来源）：git 型 marketplace 的更新 = 检查远端后**整仓重新 clone 替换**，已装插件跑的是 cache 副本（版本变则装新副本，旧副本 14 天后清理）；`bin/` 是官方标准布局，插件启用期间挂 Bash 工具的 PATH（排在用户 PATH 之后，遮不住系统命令）；**二进制以普通 git blob 进插件仓库是机制内做法**，Git LFS 是明确反模式（clone 永不拉 LFS 内容，只得到指针文件）；marketplace 没有任何字段能替用户打开 auto-update。

**决定：单通道 = 插件仓库本身。** 不另设 GitHub Releases 渠道——官方未背书 Release 资产 URL 做 archive 源，多一条通道多一份漂移。

- **版本号**：只写在 plugin.json 的 `version`（官方推荐二选一：每次发版 bump，或两边都不写随 commit；两边都写时 plugin.json 胜出且 validate 警告）。`scripts/build.sh` 读它连同 commit short hash 一起经 `-ldflags` 注入二进制；`autoloop version` 打印「版本 + commit」，run 启动日志首行自报同一身份，每格提示词运行参数快照也带版本与 commit——模型分析「当前哪份二进制在跑」以运行二进制自报为准，不凭路径猜；git tag `v<version>` 镜像。
- **bin/ 入库**（推翻第 6 节与 §12 设计者自定的「不进 git」）：`bin/autoloop-darwin-arm64`、`bin/autoloop-linux-amd64`、`bin/autoloop-windows-amd64.exe` 三个平台产物 + `bin/autoloop` 启动脚本（POSIX shell，按 `uname` 选产物再 exec——bin/ 不做平台分发是官方明说的，选型靠启动脚本）。普通 blob，禁 LFS；每次发版约 +6 MB 历史，可接受。
- **发版**：开发机 `scripts/release.sh`：bump plugin.json → build.sh 产物写入 bin/ → commit「release vX.Y.Z」→ 打 tag → push。GitHub Actions 在 tag 上跑三平台测试矩阵（ubuntu/macos/windows × UTC/Asia/Shanghai/America/New_York）作闸门，红了删 tag 修完重来；CI 不回写仓库。
- **更新**：目标机一次 `/plugin marketplace add <owner>/autoloop`。默认手动 `claude plugin update autoloop@<marketplace>`；要自动，用户在 `/plugin` → Marketplaces 里打开 auto-update（开启后每个交互会话首条消息后随机 ≤10 分钟刷新一次）。插件侧无法替用户开启，README 写明这两条。
- **与长跑的关系**：更新替换的是盘上 cache 副本，运行中的驱动器继续跑旧二进制，下次发车生效——**不做运行中自更**（Windows 锁运行中的 exe，自更换是新的失败面）。
- **已知限制**：claude.ai/组织同步拒收带顶层 bin/ 的插件（官方明文）——本插件只走 Claude Code marketplace 渠道，不受影响；Windows 上插件 bin/ 里 `.exe` 的 PATH 行为文档未写明，由启动脚本规避，验收实测。

**实现落点（2026-12-28，提前落地部分发版机制）**：marketplace source 自此指向 `./dist/autoloop`（build.sh 的干净组装：无 src/workdir/运行时状态，实测缓存 47M→18M）；版本号只写在 plugin.json，`claude plugin marketplace update` + `claude plugin update` 按版本号快照到 `~/.claude/plugins/cache/autoloop-local/autoloop/<版本>/`，重启会话生效。build.sh 的 bin/ 副本用「临时文件 + mv」原子换 inode——macOS 对运行中可执行文件原地覆写会污染签名校验，之后经该路径的新 exec 一律 SIGKILL（当日更新插件实测踩坑）。

**bin/ 入库落地（2026-12-29，负责人确认宿主双二进制方案）**：`.gitignore` 裸 `bin/` 收窄为 `/bin/` 后，宿主双二进制（darwin + windows.exe）入库随 git 分发，远程 clone 即得 bin/，目标机免装 Go 的承诺成立；linux-amd64 产物仍只在本地 `dist-bin/` 不入库，`bin/autoloop` 启动脚本未做——名义三产物未齐，linux 目标机暂走自编译或手动放置。

**项目隔离（负责人 2026-12-28 定稿「用户级别插件，项目级别任务，所有信息保存在自己项目目录中，不提交 git」）**：①插件装 user 级——技能入口处处可见，发不发车由各项目自己决定；②任务层全项目级：`autoloop.json`、绑定文件、workdir（queue/journal/logs/锁）、驱动器二进制副本（钉在项目内如 `private/autoloop/bin/`）一律放本项目目录，绑定文件禁止引用其他仓库的 dist 路径或裸 `autoloop`——当日已断开各接入项目对本仓库 dist 的跨仓库引用；③这些项目内信息不入库：workdir 与各项目私目录（如 `private/`）由项目各自 gitignore，本仓库自己的 `autoloop.json` 亦入 ignore；不提交 git。

## 18. 团队、模型分层与拆解（已实现，负责人 2026-12-28 三条指令）

负责人指令原文：「长任务、大任务要进行进一步拆分」「任务分发、拆解、复盘要用更好模型，其他使用便宜模型，要有团队的概念」「任务执行中要注意设计模式、解耦、文件、函数单一」。三条落成一套机制：

**模型分层 = 内置角色**（§12 裁决 19 退役原 `team` 段，分层收敛进 §19 的 agents 注册表——一处表达，不再有糖衣层）：

- `planner`（**规划角色**）：refill（分发）、plan（拆解）、retro（复盘）三类内置格按 kind 缺省落到此角色，`agents: {"planner": {"model": …}}` 即给强模型。这三类动的都是「任务结构」（队列、路线、及格线周边），判断密度高，值得用好模型。
- `worker`（**执行角色**）：run / agent 格的缺省角色，`agents: {"worker": {"model": …}}` 即给便宜模型。
- 选型优先级：格子自己的 `model`（逐格覆盖）> 验收重试 retry_model > 角色覆盖 `agents[角色].model` > `agent.model` > 不传。模型名不硬编码，选型始终是配置的事。

**拆解格（kind `plan`）**：大任务的确定性拆分入口，机制与复盘格同构，信任边界照抄第 15 节（模型提议、闸门裁决；不碰状态字段；只动 pending 格；不改已写入格的 cmd/verify）：

- 标记：`queue add --decompose` 给格子打 `decompose` 标记（持久化，只收 run/agent 格）。「哪个任务大」是排产人的判断，驱动器不做体量猜测。
- 触发：取格前扫描，第一个 pending 且带标记的格，在其之前插一格 `plan` 内置格；同时最多一格；`LiveCount` 不计 plan 格。plan 格跑完由驱动器清掉目标格的标记——每格至多拆一次，重启不重拆。
- 会话输入：rules + 绑定全文（同所有格）+ 被拆格的任务书全文 + 拆分纪律（子格 id 必须带 `<原id>-pN` 前缀；每个子格必带自己的验证命令——拆分不降及格线）+ selfExe/配置路径 + journal 尾部。
- 获准：`queue add` 加子格、`queue rm` 删原 pending 格（子命令侧仅 pending 放行）、改路线文件。**「拆不了/不值得拆」是合法结论**——原格保留照跑；拆了则删原格、子格接续。
- 判级：正常结束即过（同 agent 格 verify 可空语义）；journal 记 `plan` 类别；无放弃通道；启动失败/无结果 JSON/超时按基础设施故障；计入 Token 用量；`max_attempts` 兜底。

**执行工程纪律**：进 `rules.md`（每格会话注入的通用层），不做成驱动器闸门——代码质量是模型的判断，驱动器只管完成判定。三条：单一职责（一文件一事、一函数一事，函数长了先拆再写）；解耦（依赖调用方的抽象而不是具体实现，改一处不牵连别处；反向依赖即违规）；设计模式按项目现有惯例取用，不硬套新书。

**实现落点**：`queue add --decompose`；plan 格插入在取格扫描处（`runner.go`），目标格标记清除在 plan 结论落盘后；`agent.go` 选型链（格子 → 验收重试 → 角色覆盖 → `agent.model`）在发车处解析，插入不写模型。

## 19. 通用 agent 角色注册表（已实现，负责人 2026-12-28 指令）

负责人指令：按真实运行分析——同一套 agent 配置既跑基础设施探查（单格 $20+）又跑代码生成又跑文档收口，不同性质的活该用不同的模型、工具与纪律；分发/任务/复盘各自成角色；配置通用化，各项目自配自己的 agent。

**会话与交接**：每格独占一个 `agentSession`。Claude Code 和 Codex 分别处理命令行、stdout 协议、结束事件与临时文件。驱动器统一管理提示词、时限、工具审计、验收与重试。会话判级流水记录 role/provider。agent 格可通过 handoff 引用在前的有验证命令且无待拆解标记的 run/agent 格。驱动器只在来源 done 后注入交接证据。成功验收的 agent 回复摘要保存为 summary，摘要和验证尾部各截取末尾 2048 个字符，验证命令独立保留。

**选型与上下文**。effectiveAgent 在发车时统一决定请求模型，按 retries 而非 attempts 判断是否验收重试。主模型随会话结果记入流水，避免判级后错误回填升级模型。status --models 只聚合带 provider 的历史判级事件。context_chars 分项裁剪可变历史，不改变规则和绑定前缀，不限制模型生成量。

**会话内分派**。subagent_models 是 lookup、coder、reviewer 到显式模型名的映射。角色覆盖时整表替换，跨后端不继承。仅为已配置的助手生成 loop_* 临时角色，Claude 用 --agents 文件，Codex 用 agents.<name>.config_file。检索和审查助手在 CC 使用 Read/Grep/Glob 以及显式授权的 MCP。Codex 子角色请求 read-only，强制只读请在父会话指定 sandbox。短报告与不递归派发为提示词约定。子助手不单独进入队列。跨 CLI 走队列交接。

**MCP 范围**。mcp_allow 缺省沿用 CLI 或同后端底座，空数组表示排除全部配置服务。CC 使用 --strict-mcp-config。设置 subagent_mcp 后，每个 loop_* 助手的 tools 列表只附加获准服务器的 mcp__名称__*，没分配就不附加。父会话仍可用全集。主会话可用工具与 MCP 自身权限共同决定实际能力。

Codex 子角色继承父会话 MCP，要求独立名单时拆成队列角色。validate 和发车按同一项目目录和环境读取 codex mcp list --json，仅生成排除项，再复查已启用集合，名单不符时中止。服务定义和完整探测输出不进入日志。此检查只覆盖 CLI 枚举到的服务，不能代替系统权限或进程隔离。

**后端选择**：全局和角色都可声明 `provider`，全局缺省 claude。同后端稀疏合并，跨后端只继承 max_wall_minutes、quiet_minutes 和 context_chars，保留独立的全局纪律册回落。切回 Claude 时显式指定 permission_mode。全局 provider 变更需重启。

Codex 通过 stdin 接收提示词。只解析 stdout JSONL，正常结束要求 turn.completed、进程退出码 0 且未超时，之后按原流程验收。item 事件供工具审计与末条回复提取。usage.cached_input_tokens 是输入中的缓存部分。Codex 角色拒绝 Claude 专属参数。init --provider codex 跳过 Claude 探测和子角色播种。参见 [README](../README.md#codex-cli-与多角色队列)。

**角色注册表**：config 新 `agents` 段，键是项目自定义的角色名，值是 `agent` 段同款字段的**稀疏覆盖**（缺席字段不覆盖）外加 `rules_file`（该角色专用纪律册）：

```json
"agents": {
  "worker":  {"model": "…便宜模型…"},
  "planner": {"model": "…更强模型…", "max_turns": 60},
  "coder":   {"model": "…", "disallowed_tools": []},
  "docs":    {"model": "…", "rules_file": "private/autoloop/rules-docs.md"}
}
```

- **格子 → 角色**：格子 `agent` 字段（`queue add --agent <角色>`）优先；未写按 kind 取内置缺省——run/agent → `worker`，refill/retro/plan → `planner`。`worker`/`planner` 是内置角色名：不配=纯回落，配了=覆盖内置行为。
- **同后端生效参数** = `agent` 段为底座、`agents[角色]` 稀疏覆盖。模型优先级：格子 `model` > 验收重试 `retry_model` > 角色 `model` > `agent.model`。§18 的模型分层（worker/planner）就配在这里，是同一机制的内置角色用法——不再有独立的 `team` 段（已退役，写了报未知键）。
- **角色专用纪律册**：`rules_file` 配了就给该角色注入自己的规则全文（代码角色的工程纪律、文档角色的文风纪律各自一册），未配沿用全局。相对路径以配置目录为基准。
- **校验**：`Run` 启动对整条队列核角色存在（内置 worker/planner 恒有效），未知角色拒绝启动并报出格 id；`queue add --agent` 同一口径当场拒。
- 角色怎么划（coder/docs/infra/reviewer…）是项目自己的事——驱动器只管解析、覆盖与分发，不做角色语义。真实循环的分析结论：基础设施探查类格值得配低轮数+便宜模型（结论是读数不是产物），代码生成类格配强模型+全工具，文档收口类格配中档模型+专用纪律册。

**Claude 默认初始化（`autoloop init`，负责人 2026-12-28 指令「要有个插件初始化，配置相关内容……充分利用机器上不同的 mcp、skill、插件」）**：新项目接入的一条命令。做五件事，不碰已有配置（autoloop.json 已存在即拒，改配置是人的事）：

1. **探测本机能力**：claude 解析形态、shell、可用的 MCP server（user 级 + 全部插件缓存聚合，同一套解析器）、已装插件清单。
2. **生成 `autoloop.json` 骨架**：workdir/binding 钉在 `private/autoloop/`（项目隔离定稿口径）；`agent.mcp_allow` 直接写探测到的 server 名单——机器有什么就挂什么；模型留空（选型是项目的事）；`agents: {}` 空注册表——**详细角色配置归各项目，插件不预设**。
3. **铺知识文件骨架**：workdir 建好；绑定文件从插件自带的模板铺出（缺模板则落最小占位）；`rules-coder.md` 代码角色纪律册骨架——**单元测试是第一交付物**（先测后码、边界与错误路径有测试、测行为不测实现细节）。
4. **生成项目级子 agent**：扫描项目栈特征文件（go.mod/package.json/pyproject 等）生成最小 `.claude/agents/`（`autoloop-coder`/`autoloop-reviewer`，带该栈测试命令），供格子会话经 Agent 工具派发。**注册形式**（负责人 2026-12-28 指令「不同项目需要的子 agent 功能可能不一样，应该是注册形式，他们可能使用不同 mcp、skill」）：`.claude/agents` 目录本身即注册表——项目增删改 .md 文件就是注册/注销/改能力，Go 代码里没有角色分支；生成的文件不设 tools 白名单，机器上的 MCP 工具与 skill 默认全可用，要限定或换能力（不同 MCP、skill）由项目直接改写文件。用法向每格会话声明：`rules.md` 通用层「子 agent 注册表」节写明前缀语义、能力默认全可用、增删文件即注册、与配置 `agents` 段的分工（那边管发车参数，这边管会话内派发）。`autoloop-` 前缀把归属划清——这些只为 autoloop 循环而设，普通会话不自动触发（描述里写明）；已有文件一律跳过不覆盖——项目级配置归项目。
5. **报告与下一步**：探测读数 + 该改哪几处（选模型、填排产路线、按需配 agents 角色分层）→ `validate` → 按 binding 发车。

**单元测试纪律**（负责人同指令「代码生成重点设计单元测试，让代码更健壮」）：进 `rules.md` 工程纪律通用层 + `rules-coder.md` 骨架——代码格的第一交付物是测试：关键路径先写测试再写实现；公开函数的边界条件与错误路径都有测试；测试断言行为与读数，不绑定实现细节；健壮性由「错误路径也测过」证明，不由「没炸过」证明。

## 20. 目标模式

顶层 `goal` 可选。用户定义 `objective` 与最终命令 `verify`，可补充 `direction`、`checks`、`max_rounds`、`max_stalled`。首次启动只接受空队列，规范化后将定义存入 queue.json，重启校验一致性。目标模式禁用配置热加载、手工增删格、补格、复盘及普通拆解。执行环境和脚本内容仍需项目自行保护。

1. 先在项目根目录执行最终验收。退出 0 达标，1 未达标，其余或超时转人工检查。指定 min/max 时要求恰好一行 `SCORE=<有限数>`。基线不消耗模型尝试数。
2. 未达标且无待执行任务时，planner 根据目标、最近观测、至多十条任务摘要和可用角色与检查项输出单一 JSON，如 `{"reason":"回归暴露了缓存失效","tasks":[{"title":"修复失效逻辑","brief":"覆盖过期场景并修复","agent":"worker","check":"unit"}]}`。每批 1–6 格，整批校验后入队。拒绝未知字段、未注册角色、未声明检查。模型无权下发新的验收命令。
3. 独立阶段检查失败按普通重试处理。通过后持久化待复测标识，下一轮先做最终验收，再判断尝试预算。直接使用最终命令的任务进入 measuring，只测一次，未达标记 evaluated。验收异常修复后重启可继续复测。
4. 有指标时严格刷新历史最佳才算进展，否则将剩余 pending 标为 superseded 并重排。无指标时按命令文本对首次通过的阶段检查去重，批次耗尽再规划。默认连续 3 步无进展或 8 轮用尽后转人工，沿用总尝试预算及机器守护。
5. 达标后撤下未执行任务，记录 `goal.achieved`、生成 GOAL-REPORT.md 并通知 goal-done。重复启动已达标的目标不会再次派发任务。停机原因和证据见 NEEDS-ATTENTION.md、journal 与 status。

### 20.1 专项验收与独立审阅

`goal.task_checks` 将任务类型映射到预设检查名。配置后必填 type，规划不能覆盖映射。可选 `goal.review` 要求已注册的独立审阅角色、快照命令、回归检查和类型映射。开发与审阅使用独立短会话，记录任务类型、来源格、快照、修订次数和最近意见。每次推进与下一格一起保存，重启沿用队列。

专项通过后立即插入审阅，不触发总分比较。审阅只接受含 verdict 和 reason 的单个 JSON 对象。revise 或回归失败回到原开发角色，approve 且回归通过才进入目标复测。审阅前后及检查前后校对快照，旧版本不能代替新版本。重复提交相同版本按验收失败处理。每个新获批快照仅额外贡献一次进展。修订上限缺省 3，达到上限后再退回记 review-limit。命令退出码 1 表示业务失败，超时和其他非零退出码进入基础设施故障分支。沿用总尝试预算。

Codex 角色可选 transport 与 transport_provider，仅在显式 https 或 websocket 模式向对应 CLI 传入提供方和 supports_websockets。auto 沿用本机 CLI。切换后端不继承传输参数。

## 来源

- code.claude.com/docs/en/hooks、/headless、/cli-reference、/plugins/manifest-reference（hook 退出码与拦停上限、`onFailure`、压缩后重读、插件结构）。
- anthropic.com/engineering/effective-context-engineering-for-ai-agents；developers.openai.com/blog/run-long-horizon-tasks-with-codex；github.com/gsd-build/get-shit-done（完成判定外移的三家说法）。
- msys2.org/docs/filesystem-paths（路径改写）；go.dev/wiki/WindowsCrossCompiling（交叉编译）。
- code.claude.com/docs/en/plugins/ install、loading、host-marketplace、manifest-reference、marketplace-reference、components、dependencies（marketplace 更新为整仓重 clone、auto-update 默认关且时机、bin/ 语义与 PATH 顺序、computed version 与发版推荐、archive 源限制、LFS 反模式、claude.ai 拒收 bin/）（2026-12-28 实抓）。
- 三路调研的其余引用未逐条复核。
