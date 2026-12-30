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

- 循环由一个外部程序驱动，每做一格启动独立进程，做完就退。
- 一格是否完成，由驱动器运行该格声明的验证命令判定。
- 等后台任务期间零模型调用。
- 命令入口固定，带超时、日志、退出码。
- 同一份插件在 Windows（Git Bash）和 macOS 上运行。

**非目标（这一版不做）**

- 交互会话里的 hook 强制层、任务面板界面。
- 直接执行远程聊天消息中的命令。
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
| **B 外层驱动器 + 每格一个进程（选定）** | 每次全文重读 | 驱动器跑验证命令 | 等进程即可 | 固定入口 | 零 |
| C 现成的：原生 `/loop`、ralph-loop 插件、GSD、task-master | 多数仍在同一会话里 | ralph 的完成承诺作者自述不可靠 | `/loop` 间隔上限 1 小时 | 各异 | 中到高 |

选 B 的理由：A 治不了同会话的衰减和死亡；C 是交互式框架，不给外部验证，也不解决等待期唤醒。三个独立来源（GSD「文件系统验证才是真相源」、OpenAI 的验证失败先修再走、Anthropic 的从环境取事实评估进度）都指向把完成判定移出模型。

## 6. 形态

独立仓库，仓库根即插件根目录（名称与位置待定，见第 12 节）：

```
autoloop/
  .claude-plugin/plugin.json
  .claude-plugin/marketplace.json      本地 marketplace，供 /plugin marketplace add 与 install
  dist/autoloop/bin/                    五个平台原生程序，名称见 README
  skills/autoloop/SKILL.md              薄 skill：负责人点名用 AutoLoop 执行时的操作流程
  rules.md                              公共与按职责选取的规则
  scripts/build/                        Go 构建和发布一致性校验
  src/                                  Go 模块与测试
```

项目无 hook。内嵌规则和模板支持独立部署。发布包收录五个平台程序，详见 §17。

## 7. 驱动器

命令包括 `wx`、`notify-test`、`review`、`confirm`、`version`、`init`（新项目铺骨架）、`validate`、`preflight`、`queue`（`list`/`add`/`rm`）、`run`、`status`、`stop`。配置用 `-c <路径>` 指定，缺省 `.autoloop/config/autoloop.json`。

**项目约定**

init 生成草案，review 只读取并展示。主对话补充相关项目实例与用户偏好来源，收到明确确认才用 confirm 记录工作目录内的 approval.id。编号覆盖有效配置（报告频率和 progress 展示项除外）、目标或普通任务定义、绑定、内置和发行规则、根目录 AGENTS.md、CLAUDE.md、coding-rules.md、CONTRIBUTING.md、standards_files 和全局及角色规则。执行进度和目标模式生成的阶段不参与计算。普通队列任务增删会改变下次启动的编号。

run 在清理 STOP 前检查确认记录，格边界复核配置和规范。预检先于基线和任务。监督模式开发者末行 AUTOLOOP_CHECKS JSON 必含 goal、code、comments、docs、tests、process 的具体证据，缺项按失败处理。quality_checks 按键排序，每项写入 journal，阻止未通过检查的交付。规划和审阅沿用各自协议。

**项目互斥**。每个工作树的 .autoloop/instance.guard 使用系统独占写锁。Unix 使用 flock，Windows 使用拒绝其他写入者的文件共享模式。退出自动释放内核锁，保留固定文件，避免删除后产生新的锁对象。另保留工作目录 RUN.lock，并检查 .autoloop/state 下的旧版活动锁。run 和 confirm 都要先取得运行名额。冲突时不消费任务、清理 STOP 或改写已有队列。status 展示在跑的配置，stop 核对配置与工作目录。独立 worktree 互不占用运行名额。

**`run` 的主循环**

1. 校验配置；把上次异常退出留在 `running` 的格复位为 `pending`；写锁文件（含 pid），重复启动直接退出并报错。
2. 每轮开头依次检查，任一命中即停并写 `NEEDS-ATTENTION.md`：有停止请求文件；尝试次数达到上限；机器守护等待超时。
3. 机器守护：运行配置里的 `admit` 命令，退出码 0 才放行。不通过则按间隔重试并每次打一行读数（已等多久、上限多久）；命令启动失败或超时按不通过处理。
4. 补格：显式配置 min_window ≥ 2 后，活格（未完成）少于 `min_window` 时，在队尾加一格内置的「补格」任务，同时最多存在一格。
5. 取第一格 `pending`；没有则停（队列排空）。
6. 执行该格：
   - `run` 类：运行 `cmd`，带超时。
   - `agent` 类：启动一次会话（第 8 节），读取其 JSON 结果里的退出码、错误标志、轮数、耗时和 Token 用量。
7. 分两类记账：
   - **格子红**：短会话正常结束（或 `run` 类命令跑完），验证不通过；短会话把轮数用满也算。重试数加一、标 `red`；达到 `max_retries` 标 `blocked` 并整条循环停止。不跳格：重启后队首（第一个非 done 格）是 blocked 同样停机，不绕行。
   - **基础设施故障**：agent 命令 启动失败、没拿到结果 JSON、结果带错误标志、驱动器侧超时、`admit` 命令启动失败。不消耗这一格的重试数，格子退回 `pending`；连续两次即整条循环停止。任何一次正常结束的尝试都会把连续计数清零。
8. 放弃通道：短会话判断这一格做不了时，写 `workdir/GIVEUP-<格id>.md` 说明原因后退出。除 §20 的显式安全搁置外，驱动器见到就把这一格标 `blocked` 并整条循环停止。这个通道只能让循环更早停，不能让任何一格通过。
9. 验证通过则标 `done`，然后运行 `stop_if`（如有），退出码 0 即整条循环停止。
10. 每次尝试写一行 `journal.jsonl`（含类别：通过、格子红、基础设施故障、放弃，以及会话用过的工具名与会话用量），并在标准输出打一行状态。会话用量（输入、输出与缓存 token；键缺席即不计）累计进 `queue.json`，`status` 与 `NEEDS-ATTENTION` 面板露出「Token 用量」行——只记账，不设闸。
11. 短会话的结果 JSON 按「subtype 优先」判级：`subtype:error_max_turns`（轮数用满）不算基础设施故障——按第 7 条算格子红，带验证命令的交给验证判定；其余 `is_error:true`（会话级失败：API/登录态故障）按基础设施故障处理，不烧这一格的重试。
12. 驱动器收到 SIGINT/SIGTERM：在跑的格子的整组子进程被杀掉（不留孤儿会话烧 token），格子退回 `pending`——不烧重试、不记结论，下次启动接续。
13. 队列保存失败（`queue-save`）或格子跑完后重读队列失败（`queue-reload`）：立即停机并写 `NEEDS-ATTENTION.md`。`queue.json` 是唯一状态源，盘上保不住时继续调度等于让内存态裸奔；重读失败也不拿内存态覆盖盘上文件，会话补的格不会被静默抹掉。
14. 新一次 `run` 启动清掉残留的 `STOP` 与旧 `NEEDS-ATTENTION.md`（重新发车）；每格开跑前清掉本格上一次的 `GIVEUP-<格id>.md`——人复位重跑不被旧文件判死。运行中出现的 STOP 仍当轮生效。

「补格」任务的验证由驱动器内置（活格数达到 `min_window`）；补不出来不算红，记「无可补」后继续排空队列。

**监督运行**。默认 run --supervised --background，读取一次启动结果即交接。只有宿主支持跨轮回传才改用宿主后台任务直接执行 run --supervised，详见 §16。

**格子命令和短会话的工作目录是项目根**（配置文件 `autoloop.json` 所在目录）；`workdir` 只放驱动器自己的状态文件。

**状态文件**（配置里的 `workdir` 下）

- `queue.json`：有序任务列表。每格：`id`、`kind`（`run`/`agent`/`refill`）、`title`、`cmd`（run 类）、`brief`（agent/refill 类）、`verify`、`timeout_sec`、`stop_if`、`model`（逐格模型覆盖）、`status`、`retries`、`attempts`（本格执行到的尝试数）、`note`（最近一次验证输出的末尾若干行）、`history`。队列级另有全局 `attempts` 与 Token 用量累计 `input_tokens`/`output_tokens`。装载时校验格子完整性：run 格必带 `cmd` 与 `verify`（否则 `shell -c ''` 退出 0，完成判定空转），未知 `kind`、空 `id` 拒载；agent 格 `verify` 可空是已实现语义（会话正常结束即过）。
- `journal.jsonl`、`logs/<UTC戳>-<格id>-<第n次>.log`（首行命令、尾行退出码与时长）、`RUN.lock`、`STOP`、`NEEDS-ATTENTION.md`。

状态字段只有驱动器写；`queue` 子命令没有改状态的入口。

**停止规则全部是配置里的数**：`max_attempts`（驱动器执行尝试的总次数，格子红的重试和补格都算，记在状态文件里，重启后续计）、`max_retries`、每格的 `stop_if`、`admit` 的最长等待、连续基础设施故障两次。项目要表达「连续三轮无提升就停」，写在一个判断脚本里挂到 `stop_if`。

## 8. 短会话

同一角色的公共规则和项目绑定保持稳定，便于复用提示缓存。Codex 从正常完成会话的 thread.started 取 UUID。同格重试和 §20.1 退回的修订可在相同角色、根目录和执行配置下使用 `codex exec --json --sandbox <模式> resume <UUID> -`。不使用 --last。线程引用只保留在进程内，重启后从队列与反馈恢复任务。规划、独立审阅、临时会话和 Claude Code 每次新开。续接失败沿用基础设施故障预算，下次新开。`resume_input_limit` 为 0 时不限，正数表示上轮线程累计输入达到该值后新开。仅同一 UUID 的续接按累计读数差记账，计数器回退时使用当前读数，空用量保留前次基线。累计读数只随进程内线程引用传递，队列和流水只加本次增量。

1. `rules.md` 公共约束与当前角色段。未分段的项目规则全文保留。
2. 项目绑定文件全文：配置里 `binding` 指向的项目文件，写「全绿」定义、管线命令、路径、口径。
3. 本格任务：编号、标题、说明、验证命令、第几次尝试、上次失败时的验证输出尾部与日志尾部、`autoloop` 可执行文件的绝对路径、放弃通道的文件路径。重试格（第 2 次起）另带幂等提醒：上一轮可能留下半截产物，先核对现状再动手。

规则明写：只做这一格；不能向人提问；不能改 `queue.json` 的状态；补格只能从项目路线文件里取；做不了就走放弃通道。

调用参数来自配置的 `agent` 段：命令模板、`max_turns`、`permission_mode`、`allowed_tools`、`disallowed_tools`、`model`（全局模型，格子的 `model` 字段逐格覆盖）、`mcp_allow`（按后端限制会话内的 MCP，见 §19）、`bundled_skills`（false=驱动器生成 settings 关内置技能）、`extra_args`（逐字追加到 spawn 参数末尾的逃生舱）、`max_wall_minutes`（墙钟预算，到点整组杀掉按失败重试）、`quiet_minutes`（无 tool_use 静默告警阈值）。`permission_mode` 不设缺省，配置里没写就拒绝启动。轮数上限是硬界；`--max-budget-usd` 在代理端点下的读数未核实，不用它做闸门。

**权限模式选 `auto`**（负责人授权设计者选定并在报告里说明，2026-12-28）。官方对各模式的定位：`auto` 由分类器逐条放行或拦截，用于长任务；`bypassPermissions` 限定在隔离的容器和虚拟机里用；`dontAsk` 只放行预先列出的工具，其余拒绝。长跑发生在真机上而不是隔离环境里，所以不用 bypass；构建、测试、修红是开放动作，白名单列不全，所以不用 dontAsk。负责人现有的交互会话用的也是 `auto`。模板另外把 `AskUserQuestion` 放进 `disallowed_tools`，项目可在 `allowed_tools` 里列出常用命令以减少分类开销。`auto` 在目标机的账号和端点上是否可用，由 Windows 冒烟确认。`validate` 对 `bypassPermissions` 出提醒（不拒）——白名单保留它是给隔离容器的。

## 9. 项目配置

`autoloop.json`（纯数据，不用 Python，标准库可读）。校验出错时逐条报出，不带病启动。未知键逐条报（顶层与 `agent`/`admit` 嵌套都查）——拼错的预算键不会静默失效。相对路径（`workdir`、`binding`、`rules_file`、`lessons_file`）在 `.autoloop/config/` 下以项目根为基准解析，从任何目录调用 `run`/`status` 都指向同一份状态。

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

`skills/autoloop/SKILL.md` 只在负责人明确要求使用 AutoLoop 执行或续跑时启动，步骤固定：

1. 没有配置和绑定文件就先补出来。
2. 根据项目与偏好起草约定，核对预检和质量检查。
3. 从项目路线写首批任务进队列，默认只执行已排任务，每格带验证命令。
4. 排队后执行 review，按上述流程确认并 validate，按 §16 建立异步回传通道，核验启动后释放主对话。
5. 主对话接收异常并裁决，正常完成后核实面板与验收结果。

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
23. 运行中报告频率和 progress 展示项可热改，执行规范变化时停下重新确认。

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
- Go 构建工具与 marketplace 清单见 §17。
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

自定义 notify 命令经 stdin 接收完整 JSON。wxbot 和 pushplus 独立发送白名单摘要。未配置任何出口时关闭通知。接入与测试见 README 的个人微信通知。审核时展示实例和接收别名，目标变化需要重新确认。

**PushPlus 推送**。从用户主目录按别名读取 token。每次运行生成独立编号，驱动日志、个人微信和停机裁决事件可按 instance 和 run_id 关联。启动和固定队列完成单独发微信，其余选取 report、stopped、goal-done。按 progress 设置发送进度计数、限长标题、受限格式的任务编号和本地生成的概述、原因与提示。固定 HTTPS 地址，不跟随重定向，单次最多 6 秒，各目标共用 30 秒预算。分别检查 HTTP 状态和平台 code，失败不回显响应正文。accepted 只表示平台受理，partial 表示部分失败。

**ClawBot 私聊**。每个系统用户共享一个 iLink 收件锁。扫码后用同账号私聊配对。监听校验发送人、会话和时间，两分钟内的私聊文本按消息编号去重。列表和状态读取 runs 下的活动摘要，停止请求仅在对应的 16 位十六进制运行编号目录内独占创建 STOP。驱动在任务边界检查，退出后注销。续跑、改目标或追加预算交主对话裁决。禁止把聊天内容拼成 shell 命令。

**监听健康检查**。wx listen 在用户目录的 .autoloop/wxbot/listener.json 记录 PID、轮询状态和时间。超过 90 秒无更新视为心跳异常。项目在启动和任务边界检查，异常状态变化时写 notify-fail 并向 stderr 输出 AUTOLOOP_WX_LISTENER_WARNING，附带实例名和运行编号。由主对话决定是否打开监听，驱动不启动收件进程，不改变项目退出码。

**事件点**

- `cell-done`：格子完成，带验证摘要与 Token 用量。
- `cell-red`：格子红，带验证输出尾部；达到 `max_retries` 的 blocked 归入下一类。
- `stopped`：任一停机（拦停、二连故障、放弃通道、队列保存/重读失败、`max_attempts`），带原因与面板。
- `retro`：复盘结束，带改动摘要（第 15 节）。
- `report` 定期进度报告。长任务中每 5 秒检查报告配置和到期时间，读取已保存的队列快照。任务边界和准入等待时补查。只热载 report_minutes 和 progress，通知命令、接收方和权限不随此检查更新。报告不调用模型。
- 状态面板、后台票据 progress.txt 和微信共用队列数据。微信及 PushPlus 按纯文本分段，定期报告按实际条数显示最近与后续任务。停机提醒只显示受限任务名、预定义原因、必要的裁决选项、总尝试次数与运行编号。review-limit 读取审阅格的修订轮次，不展示单格尝试数。详细日志及审阅原文仅供本机查看。按任务最后一次执行序号 result_seq 排序，last_result 区分退回、无可补任务和最终验收等结果。原始执行记录以本机队列和 journal 为准。展示字段见 README。

**主对话裁决**。可恢复的错误先走原有重试和修订。需要裁决的停机先写现场，再发带 decision_required、question 的 stopped 通知，并在 stderr 返回 AUTOLOOP_DECISION_REQUIRED 和单行 JSON。监督模式退出 3，启动失败时直接返回请求，避免触碰其他实例。正常排空、stop-file 和 stop_if 命中不触发裁决。监督模式遇 GIVEUP 不自动搁置，热载或重读失败停机，stop_if 只有退出 1 才表示继续。主对话不阻塞等待。当前轮内的通知不能替代跨轮回传。

**后台票据**。无原生回调时，--background 让独立子进程执行同一监督流程，标准流与启动器隔离。每次启动独占项目 .autoloop/supervision 下按配置名分组的票据目录。driver.log 保存 stdout，events.log 保存 PID、stderr 和正常退出标记。status --ticket 只读本次记录，回放裁决并返回 3，缺失可靠退出结果且 PID 不存活时报告 monitor-lost。已有授权的异步检查可将结果送回发起对话。无法跨轮回传时交出票据并说明限制，下次接手先查结果，见 README。CLI 不创建定时任务，也不能唤醒已结束的聊天。

**失败处理**：通知命令失败或超时不停循环——通知不是闸门；但记 journal（类别 `notify-fail`）并打一行日志，不静默。

**自定义通知**。配置键 `notify`（顶层命令串，空=关）与 `report_minutes`（顶层分钟数，0=关）。事件一行 JSON 从 stdin 进命令，字段：`event`、`cell_id`、`title`、`attempt`、`input_tokens`、`output_tokens`（格级事件=本格会话用量，stopped/report=队列累计）、`tail`、`reason`、`detail`、`panel`；cwd=项目根，走配置的 shell，30 秒硬超时。report 时钟起点 = run 启动时刻，内存态（重启重算）；长任务执行期间、每格结束与 admit 等待循环每轮检查。`status` 露出「通知：…」与「复盘：…」两行，关了明说。

## 17. 版本、分发与更新

版本来自 `.claude-plugin/plugin.json`。正式发布执行一次 `go run ./scripts/version -bump`。从 1.0.0 起，次版本和补丁位各取 0 至 5，主版本为十进制递增整数。递增前核对 dist/autoloop/release.json 中的版本，防止构建失败后重复进位。普通读取、编译和校验均不写版本。发布流程为递增版本、提交源码和清单、运行 `go run ./scripts/build`、运行 `go run ./scripts/build -check`、提交发行物、打标签并推送。构建工具用 Go 和 Git，先编译五个平台到忽略目录 dist-bin，再通过同目录临时文件替换插件文件。运行中的进程不会自更新。未提交的构建输入会在 commit 后标记 dirty。

marketplace 指向 `dist/autoloop`。bin 下的 autoloop 保持 Apple Silicon 路径，autoloop.exe 对应 Windows x64，其余文件按系统和架构命名。每个程序内嵌项目绑定模板、项目角色模板与默认规则。发布清单 release.json 保存源文件摘要、版本和各平台二进制摘要，-check 同时逐项比对发布资源。历史规划和验收记录仅保存在源码仓库。version 输出当前程序平台、路径和版本，当相邻 AutoLoop 插件清单版本不一致时返回错误。

**项目隔离**：插件按用户安装。默认在各工作树的 `.autoloop/config/autoloop.json` 保存配置，`.autoloop/state/` 保存绑定、队列、日志与锁。init 创建仅含 `*` 的本地忽略文件。显式 -c 也只读该配置目录的 JSON，workdir 必须在 .autoloop/state 下。发现旧布局由模型先迁移，驱动不回退。项目内的驱动副本与运行记录不入库，不跨工作树复用队列。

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

**会话与交接**：每格按生效角色创建独立的 `agentExecutor`，通过 `execute` 提交提示词和时限。Claude Code 用 `claude -p --output-format stream-json --verbose`，按 `result` 判级。Codex 按需探测并复核 MCP，再用 `codex exec --json --sandbox <模式> -`，要求收到 `turn.completed` 且退出码为零。两者均从 stdin 读取提示词，只解析 stdout，各自清理临时配置，超时均视为失败。驱动器统一管理提示词、时限、工具审计、验收与重试。会话判级流水记录 role/provider。agent 格可通过 handoff 引用在前的有验证命令且无待拆解标记的 run/agent 格。驱动器只在来源 done 后注入交接证据。成功验收的 agent 回复摘要保存为 summary，摘要和验证尾部各截取末尾 2048 个字符，验证命令独立保留。

**选型与上下文**。effectiveAgent 在发车时统一决定请求模型，按 retries 而非 attempts 判断是否验收重试。主模型随会话结果记入流水，避免判级后错误回填升级模型。status --models 只聚合带 provider 的历史判级事件。context_chars 分项裁剪可变历史，不改变规则和绑定前缀，不限制模型生成量。

**会话内分派**。subagent_models 是 lookup、coder、reviewer 到显式模型名的映射。角色覆盖时整表替换。仅为已配置的助手生成 loop_* 临时角色，Claude 用 --agents 文件，Codex 用 agents.<name>.config_file。检索和审查助手在 CC 使用 Read/Grep/Glob 以及显式授权的 MCP。Codex 子角色请求 read-only，强制只读请在父会话指定 sandbox。短报告与不递归派发为提示词约定。子助手不单独进入队列。角色和助手均沿用实例后端。

**MCP 范围**。mcp_allow 缺省沿用 CLI 或同后端底座，空数组表示排除全部配置服务。CC 使用 --strict-mcp-config。设置 subagent_mcp 后，每个 loop_* 助手的 tools 列表只附加获准服务器的 mcp__名称__*，没分配就不附加。父会话仍可用全集。主会话可用工具与 MCP 自身权限共同决定实际能力。

Codex 子角色继承父会话 MCP，要求独立名单时拆成队列角色。validate 和发车按同一项目目录和环境读取 codex mcp list --json，仅生成排除项，再复查已启用集合，名单不符时中止。服务定义和完整探测输出不进入日志。此检查只覆盖 CLI 枚举到的服务，不能代替系统权限或进程隔离。

**后端选择**。每个实例只使用一个 CLI。agent.provider 缺省 claude，角色可省略或声明相同值。冲突时由主对话协助选择后端，保留角色、模型分工和任务现场，禁止自行切换供应商。加载、热重载和实际派发前核对后端。可识别直接调用的 claude 和 codex 命令，无法推断任意外部包装脚本的内部行为。

Codex 通过 stdin 接收提示词。只解析 stdout JSONL，正常结束要求 turn.completed、进程退出码 0 且未超时，之后按原流程验收。item 事件供工具审计与末条回复提取。usage.cached_input_tokens 是输入中的缓存部分。Codex 角色拒绝 Claude 专属参数。init --provider codex 跳过 Claude 探测和子角色播种。参见 [README](../README.md#codex-cli-与多角色队列)。

**角色注册表**：config 新 `agents` 段，键是项目自定义的角色名，值是 `agent` 段同款字段的**稀疏覆盖**（缺席字段不覆盖）外加 `rules_file`（该角色专用纪律册）：

```json
"agents": {
  "worker":  {"model": "…便宜模型…"},
  "planner": {"model": "…更强模型…", "max_turns": 60},
  "coder":   {"model": "…", "disallowed_tools": []},
  "docs":    {"model": "…", "rules_file": ".autoloop/state/rules-docs.md"}
}
```

- **格子 → 角色**：格子 `agent` 字段（`queue add --agent <角色>`）优先；未写按 kind 取内置缺省——run/agent → `worker`，refill/retro/plan → `planner`。`worker`/`planner` 是内置角色名：不配=纯回落，配了=覆盖内置行为。
- **同后端生效参数** = `agent` 段为底座、`agents[角色]` 稀疏覆盖。模型优先级：格子 `model` > 验收重试 `retry_model` > 角色 `model` > `agent.model`。§18 的模型分层（worker/planner）就配在这里，是同一机制的内置角色用法——不再有独立的 `team` 段（已退役，写了报未知键）。
- 角色 rules_file 与公共、项目和全局约束叠加。相对路径以项目根为基准。
- **校验**：`Run` 启动对整条队列核角色存在（内置 worker/planner 恒有效），未知角色拒绝启动并报出格 id；`queue add --agent` 同一口径当场拒。
- 角色怎么划（coder/docs/infra/reviewer…）是项目自己的事——驱动器只管解析、覆盖与分发，不做角色语义。真实循环的分析结论：基础设施探查类格值得配低轮数+便宜模型（结论是读数不是产物），代码生成类格配强模型+全工具，文档收口类格配中档模型+专用纪律册。

**初始化与角色规则**

新建 Claude 项目默认写空 MCP 列表，不自动扫描和挂载插件，显式传入 --project-agents 才在已识别项目中生成角色模板。Codex 仍沿用其 CLI 的 MCP 策略。默认规则按 plan、worker、review、refill、retro 分段，只注入公共规则和当前职责，未分段的自定义规则保留全文。每次审阅只携带本次任务证据和反馈，不追加历史经验。标准模型 CLI、MCP 查询和版本探测复用原生进程管理，参数逐项传入。Shell 用于项目命令、兼容旧包装命令和 Windows 批处理垫片。

## 20. 目标模式

`init --verify` 写入 default_verify。首次 `run "目标"` 在取得工作目录锁后冻结目标和验收，后续直接 run 续跑。校验命令始终来自项目配置，validate 和 run 共用目标绑定校验。未配置 default_verify 的普通队列不接受额外目标参数。min_window 缺省为 0，未启用补格时成功排空正常结束，不写人工介入面板。显式指定的补格、复盘和拆解策略只作用于普通队列。

顶层 `goal` 可选。用户定义 `objective` 与最终命令 `verify`，可补充 `direction`、`checks`、`max_rounds`、`max_stalled`。首次启动只接受空队列，规范化后将定义存入 queue.json，重启校验一致性。目标模式禁用配置热加载、手工增删格、补格、复盘及普通拆解。执行环境和脚本内容仍需项目自行保护。

1. 先在项目根目录执行最终验收。退出 0 且可选业务清单全部通过才达标，1 未达标，其余或超时转人工检查。指定 min/max 时要求恰好一行 `SCORE=<有限数>`。基线不消耗模型尝试数。
2. 未达标且无待执行任务时，planner 根据目标、最近观测、至多十条任务摘要和可用角色与检查项输出单一 JSON，如 `{"reason":"回归暴露了缓存失效","tasks":[{"title":"修复失效逻辑","brief":"覆盖过期场景并修复","agent":"worker","check":"unit"}]}`。每批 1–6 格，整批校验后入队。拒绝未知字段、未注册角色、未声明检查。模型无权下发新的验收命令。
3. 独立阶段检查失败按普通重试处理。通过后持久化待复测标识，下一轮先做最终验收，再判断尝试预算。直接使用最终命令的任务进入 measuring，只测一次，未达标记 evaluated。验收异常修复后重启可继续复测。
4. 有指标时严格刷新历史最佳才算进展，否则将剩余 pending 标为 superseded 并重排。无指标时按命令文本对首次通过的阶段检查去重，批次耗尽再规划。默认连续 3 步无进展或 8 轮用尽后转人工，沿用总尝试预算及机器守护。
5. 达标后撤下未执行任务，记录 `goal.achieved`、生成 GOAL-REPORT.md 并通知 goal-done。重复启动已达标的目标不会再次派发任务。停机原因和证据见 NEEDS-ATTENTION.md、journal 与 status。

可选 `goal.milestones` 将业务能力名映射到独立验收命令，与 direction 互斥。基线和每次总验收都按名称排序全量复测，退出码约定同最终验收。保存本次通过项及历史最高通过数，只有超过历史最高值才重置停滞次数。批内仍按原计划推进，清单与最终验收全部通过才结束。

普通运行中启用独立审阅的目标可选 `goal.defer_if_clean`。仅在非修订开发格正常退出且写了 GIVEUP 时运行该项目检查。退出 0 才将本格记为 deferred，保留原因，计一次停滞，撤下本批剩余任务，将阻塞证据交给下一轮规划，并通知 cell-deferred。非零、超时、审阅或修订中放弃均按原停机规则处理。项目负责确认工作区及外部副作用安全，驱动器不清理改动。

### 20.1 专项验收与独立审阅

`goal.task_checks` 将任务类型映射到预设检查名。配置后必填 type，规划不能覆盖映射。可选 `goal.review` 要求已注册的独立审阅角色、快照命令、回归检查和类型映射。开发与审阅使用独立短会话，记录任务类型、来源格、快照、修订次数和最近意见。每次推进与下一格一起保存，重启沿用队列。

每个已注册类型可在 `goal.task_preflight` 和 `goal.task_prepare` 分别指定宿主命令。命令来自已确认的项目配置，沿用验收环境和超时，逐次记入流水。每次开发尝试前先做前置检查，失败停机且不扣尝试次数。开发会话成功且清单合格后执行交付准备，未分类的准备失败按产物异常暂停。准备完成的产物需纳入后续质量检查及专项快照。规划和审阅不执行这两步。

规划要求说明依赖、衍生产物、权限与测试入口，并附验收场景。Codex 目标规划、独立审阅和监督模式开发自检通过临时 JSON Schema 限定输出。Claude 继续使用原协议。宿主独立检查类型与角色、输出字段和验收命令。审阅一次列出已发现的阻塞项，建议单列。复审带上轮快照标识和反馈，优先核对修订差异，独立审阅和回归仍保留。流水用 revision 标注修订轮次，按角色统计重试或修订用量。

专项通过后立即插入审阅，不触发总分比较。审阅只接受含 verdict 和 reason 的单个 JSON 对象。revise 或回归业务失败回到原开发角色，approve 且回归通过才进入目标复测。审阅前后及检查前后校对快照，旧版本不能代替新版本。重复提交相同版本按验收失败处理。未配置 milestones 时，每个新获批快照仅额外贡献一次进展。修订上限缺省 3，达到上限后再退回记 review-limit。未分类的专项和回归退出码 1 表示业务失败，超时和其他非零退出码停机核对宿主环境。

宿主验收失败协议及配置示例见 README 的“减少无效重试”。仅明确允许重放的环境和产物故障可在本次尝试内重跑一次同一命令。复核快照后再重跑专项或回归。审阅前置检查在尝试预算外执行，证据不足时仅补派一次独立复审，计入模型预算。审阅前后快照变化暂停裁决。git-index 模式独立读取暂存树，证据命令只提供有限长度的只读上下文。

同一任务链中连续两次相同错误后切换开发线程，第三次停止。status --json 区分本配置与其他活动实例。流水的 failure_category 描述当前尝试，retry_cause 描述引发本轮工作的上次故障，两个维度分别统计。

目标可设置 `require_distinct_models: true`，要求原生独立审阅，按规划、开发、审阅三组检查生效模型名和重试模型名。组间名称不得重叠，缺省模型、继承占位符或附加参数中的显式模型覆盖均阻止启动。未开启时保留原配置，运行前展示风险提示。检查范围是驱动器请求参数，无法证明外部包装脚本或服务端实际选型。

验收脚本独立输出 `AUTOLOOP_REVIEW=revise` 或旧版“审阅退回，待修订”（可跟“，见 路径”）时，退出 0 也不能视作批准。旧目标的 reviewer 阶段检查触发后记 revise 和 evaluated，撤下本批待做项，计一次停滞，再规划。原生审阅的回归阶段触发时按退回修订。模型回复中的同名字符串不能代替脚本信号。新规划在停滞时要求说明原因和修正措施，不额外派复盘格。

Codex 角色可选 transport 与 transport_provider，仅在显式 https 或 websocket 模式向对应 CLI 传入提供方和 supports_websockets。auto 沿用本机 CLI。Claude 不接受 Codex 专属传输参数。

## 来源

- code.claude.com/docs/en/hooks、/headless、/cli-reference、/plugins/manifest-reference（hook 退出码与拦停上限、`onFailure`、压缩后重读、插件结构）。
- anthropic.com/engineering/effective-context-engineering-for-ai-agents；developers.openai.com/blog/run-long-horizon-tasks-with-codex；github.com/gsd-build/get-shit-done（完成判定外移的三家说法）。
- msys2.org/docs/filesystem-paths（路径改写）；go.dev/wiki/WindowsCrossCompiling（交叉编译）。
- code.claude.com/docs/en/plugins/ install、loading、host-marketplace、manifest-reference、marketplace-reference、components、dependencies（marketplace 更新为整仓重 clone、auto-update 默认关且时机、bin/ 语义与 PATH 顺序、computed version 与发版推荐、archive 源限制、LFS 反模式、claude.ai 拒收 bin/）（2026-12-28 实抓）。
- 三路调研的其余引用未逐条复核。
