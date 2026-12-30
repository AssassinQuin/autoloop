# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## 项目

只有用户明确点名要求用 AutoLoop 执行或续跑时才启动。首次或约定变化时按 skills/autoloop/SKILL.md 展示项目规范、用户偏好来源和实例，用户确认后才执行 confirm，原样续跑沿用。

autoloop：自主循环执行插件。负责人离开期间，外部 Go 驱动器按队列逐格执行长跑任务，每格启动独立 CLI 进程，Codex 在同次运行内可续接同一开发任务；**交付必须通过配置的质量检查和任务验收**，模型没有任何入口把格子标成完成。单一 Go 静态二进制，零第三方依赖。

设计的唯一权威是 `docs/design.md`（20 节，含已裁决事项 §12 与来源）；改行为先对文档，文档没有的先问负责人再动代码。

**目标模式（§20）** 由 `init --goal ... --verify ...` 建独立队列。`src/goal.go` 管理基线、整批规划校验、复测、停滞和达标报告。保留原始目标和验收命令，只调整执行路线。回归用 `go test ./src -run 'Goal|RetroInterval'`。

专项检查与审阅见 §20.1 和 `src/goal_review.go`。目标开发格按类型执行可选 task_preflight 和 task_prepare，分别在扣尝试预算前和质量检查前运行。专项通过先审阅，代码问题退回修订，缺证据只补派复审，回归通过才复测总目标。Codex 同任务重试和退回修订可续接开发线程，达到 resume_input_limit 后新开，续接用量按同线程增量入账，审阅必须另开。业务验收清单、安全搁置和模型分离见 §20。旧 reviewer 阶段脚本返回退回标记时必须重排，不能记 done。用 `status --json` 核对实际状态，`status --models` 区分失败会话和后续用量。验收失败分类见 `src/check.go`，快照与暂存分离。回归用 `go test ./src -run 'GoalReview|TaskPrepare|CodexTransport|CodexCumulativeUsage'`。

## 命令

```bash
go run ./scripts/build                # 五平台交叉编译 + 组装 dist/autoloop 插件目录
cd src && go test ./...              # 全部测试（含七情形 e2e）
cd src && go test -run TestE2EBRedStops -v   # 跑单个测试
./dist/autoloop/bin/autoloop -c .autoloop/config/autoloop.json validate   # 验收入口：配置/shell/各角色命令/workdir/绑定一次核完
./dist/autoloop/bin/autoloop -c .autoloop/config/autoloop.json preflight  # 绑定文件定义的「全绿」
./dist/autoloop/bin/autoloop -c .autoloop/config/autoloop.json status     # 面板（队列/锁/Token 用量）
claude plugin validate . && claude plugin validate ./dist/autoloop   # 插件清单校验（两处都要过）
```

入口见 `src/main.go`。`init --verify` 配合 `run "目标"`，目标持久化后用 `run` 续跑。未指定验收的普通队列默认不补格，显式 `min_window >= 2` 保留旧调度。新 Claude 配置默认禁用可配置 MCP，`--project-agents` 才生成项目角色。`assets.go` 内嵌规则和模板，按角色选段。`version` 核对插件版本并打印平台、路径。

## 架构（需要跨文件读才明白的部分）

**数据流**：`.autoloop/config/autoloop.json`（workdir/binding/agent 参数/上限）→ `runner.go` 主循环取格 → `agent.go` 按角色选择 `agentExecutor`，由 `claude.go` 或 `codex.go` 负责准备、启动、判定会话结果与清理，`process.go` 只提供进程工具（提示词 = 公共规则和角色分段 + 绑定文件 + 任务 brief + journal 尾部证据，拼装在 `prompt.go`）→ 退出后跑该格 `verify` 命令 → 判级写 `store.go` 的 queue.json/journal.jsonl。完成判定只认 verify 退出码，与模型回复内容无关。

**判级分两本账**（`runner.go`）：格子红（verify 不过）烧该格重试数，`max_retries` 尽则 blocked 拦停；基础设施故障（agent 起不来、结果 JSON 拿不到、queue 保存/重读失败）不烧重试，**连续两次即停机**。`subtype:error_max_turns` 按格子红不算基础设施故障。异常停机写 `workdir/NEEDS-ATTENTION.md`。

**queue.json 是唯一状态源**：`status/retries/history` 只有驱动器写；`queue` 子命令无状态入口。驱动器保存前全格重读合并，所以运行中 `queue add/rm` 是安全的。

**refill / retro / plan（`runner.go`）**：显式启用补格后活格不足 `min_window` 派 refill 格（不拦停，§12 裁决 1）；每完成 `retro_every` 格插 retro 复盘格（§15，缺省关）；带 `decompose` 标记的格轮到前插 plan 拆解格（§18，拆成带各自验证的子格或原格照跑）。三者都不计入活格数。模型分层配在 `agents` 注册表内置角色（§12 裁决 19，`team` 段已退役）：选型链 逐格 `model` > 验收重试 `retry_model` > 角色 `agents[角色].model` > `agent.model`（`agent.go` 发车时解析）。

**agent 角色注册表（§19）**：`agents` 段角色名 → `agent` 段稀疏覆盖 + 可选 `rules_file` 角色专用纪律册。格子 `agent` 字段（`--agent`）指定角色，未写按 kind 缺省（run/agent→worker，refill/retro/plan→planner）；生效参数 = agent 底座 + 同后端角色覆盖（`effectiveAgent`/`resolveRulesPath`，`agent.go`）。未知角色在入队、启动和发车时检查。显式 `--handoff <前格ID>` 只在来源验收通过后传递证据，详见 §19。

**主对话裁决**。默认 `run --supervised --background`，读取一次启动结果即交接。只有宿主能跨轮回传结果才用宿主后台任务直接执行 `run --supervised`。没有回调时说明限制，交出票据，下次接手先查 status --ticket，不阻塞主对话。退出 3 或收到 `AUTOLOOP_DECISION_REQUIRED` 时由发起对话核实和裁决，不自动续跑。普通 run 保持历史退出码。见设计 §16。

**通知（§16）**。自定义命令接收完整 JSON。ClawBot 和 PushPlus 只发送结构化摘要。ClawBot 私聊限绑定人查列表、查状态、按运行编号请求停止。AUTOLOOP_WX_LISTENER_WARNING 由主对话核实并决定是否打开监听，项目继续运行。变更接收方须重新确认，测试用模拟 HTTP，未获授权不执行 notify-test --send。通知异常写 notify-fail，保留主对话裁决。

格边界核对已确认的配置和规范，变更后暂停等待新确认。report_minutes 和 progress 展示项可热改，见 README。手机端仅允许限长标题、合规编号和驱动器生成的进度摘要，不得转发原始命令、日志、模型输出或提示词。

**锁与停机**。每个项目目录同一时间仅运行一个实例，独立 worktree 各自运行。项目级 instance.guard 使用系统锁，保留文件，不手删。`RUN.lock` 记 pid；崩溃残留锁按 pid 存活探测收编或拒绝（`pid_unix.go`/`pid_windows.go`）。`STOP` 文件 = 格边界优雅停机。

**平台分叉**：`*_unix.go`/`*_windows.go` 成对——claude 解析（Windows 三形态：原生 exe / cmd 垫片经 cmd.exe / PATH）、pid 探测、路径处理。Windows 行为只能在那台机器上验收（§13.2，负责人执行）。

## 硬约束（违反即返工）

- `src/` 零第三方依赖（go.mod 无 require）；无 Python；目标 5 平台 `CGO_ENABLED=0`（windows/amd64、darwin、linux 各 amd64/arm64）。
- 文件读写一律 UTF-8、LF；提示词永远走 stdin 不走 argv；注释中文、报错英文。
- 注释纪律：WHY 不复述 WHAT、禁补丁式叙事与日期戳（变更历史进 commit message）、测试注释三要素（测什么｜输入｜期望）。commit message 中文一句话，不放署名脚注。
- `.autoloop/`、`dist-bin/`、根 `bin/` 不入库；`dist/autoloop` 组装产物与五个平台二进制入库随发（§17 裁决）。
- **重建二进制用 `go run ./scripts/build`，不要 `go build -o` 直覆 `dist/autoloop/bin/autoloop`**：构建脚本用同目录临时文件和原子替换 换 inode，因为驱动器可能正从这个路径跑着，原地覆写会被 macOS 签名校验 SIGKILL。
- `init --provider codex` 只生成项目配置与知识文件。所有角色必须与 agent.provider 一致，冲突交给主对话选择，不重置队列和模型分工。会话内 `subagent_models` 按后端独立配置，`status --models` 统计主会话请求模型。Codex 仅允许 read-only/workspace-write，详见设计 §19。
- MCP 分配见设计 §19。显式 `mcp_allow: []` 禁用全部配置服务。CC 会话内助手用 `subagent_mcp` 细分，Codex 要用独立队列角色限制名单。不要把 MCP 原始探测输出写入日志。
- Claude 权限模式白名单 `auto/acceptEdits/dontAsk/bypassPermissions`，缺省 `auto`；`permission_mode` 缺失拒绝启动。

## 分发（§17）

单通道 = 本插件仓库：版本只写 `.claude-plugin/plugin.json` 的 `version`，Go 发布工具注入二进制，仅正式发版时执行一次 `go run ./scripts/version -bump`（次版本和补丁位逢六进一），提交源码与清单 → `go run ./scripts/build` → `go run ./scripts/build -check` → commit → tag `v<version>` → push；`bin/` 平台产物入库走 git blob（禁 LFS）。目标机 `/plugin marketplace add` 后更新。

## 测试口径

七情形 e2e（`e2e_test.go`）是行为基准：三格完成 / 红到拦停落 NEEDS-ATTENTION / 模型命令二连崩停机 / 杀驱动器重启续跑 / 队列保存失败停机 / 会话后重读失败停机 / Token 用量。改 runner/store 相关代码，先看这七个再动手；时间相关测试用 TZ 无关断言（`timestamp_test.go`）。
