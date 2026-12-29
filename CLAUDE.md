# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## 项目

autoloop：自主循环执行插件。负责人离开期间，外部 Go 驱动器按队列逐格执行长跑任务，每格起一个全新 Claude Code 或 Codex CLI 短会话；**一格是否完成只由该格声明的验证命令判定**，模型没有任何入口把格子标成完成。单一 Go 静态二进制，零第三方依赖。

设计的唯一权威是 `docs/design.md`（20 节，含已裁决事项 §12 与来源）；改行为先对文档，文档没有的先问负责人再动代码。

**目标模式（§20）** 由 `init --goal ... --verify ...` 建独立队列。`src/goal.go` 管理基线、整批规划校验、复测、停滞和达标报告。保留原始目标和验收命令，只调整执行路线。回归用 `go test ./src -run 'Goal|RetroInterval'`。

专项检查与审阅见 §20.1 和 `src/goal_review.go`。专项通过先审阅，退回直达修订，回归通过才复测总目标。传输选项仅覆盖当前 Codex 会话。回归用 `go test ./src -run 'GoalReview|CodexTransport'`。

## 命令

```bash
bash scripts/build.sh                # 五平台交叉编译 + 组装 dist/autoloop 插件目录
cd src && go test ./...              # 全部测试（含七情形 e2e）
cd src && go test -run TestE2EBRedStops -v   # 跑单个测试
./dist/autoloop/bin/autoloop -c autoloop.json validate   # 验收入口：配置/shell/各角色命令/workdir/绑定一次核完
./dist/autoloop/bin/autoloop -c autoloop.json preflight  # 绑定文件定义的「全绿」
./dist/autoloop/bin/autoloop -c autoloop.json status     # 面板（队列/锁/Token 用量）
claude plugin validate . && claude plugin validate ./dist/autoloop   # 插件清单校验（两处都要过）
```

子命令八个：`init | validate | preflight | queue(list/add/rm) | run | status | stop | version`；`-c` 指配置，缺省 `./autoloop.json`。`version` 打印二进制注入的版本与 commit（`version`/启动日志/每格提示词三处自报身份，排障以运行二进制自报为准）；运行中二进制文件被换，格边界播报一次不自重启（§12 裁决 24）。`init` 给新项目铺骨架：探测本机 claude/shell/MCP/插件（探测到的 MCP 直接进 agent.mcp_allow），生成 private/autoloop 配置与绑定/代码角色纪律册骨架（单元测试是第一交付物）+ `.claude/agents` 子 agent 种子（`autoloop-` 前缀；目录即注册表，增删改文件即注册，MCP/skill 能力归项目改文件装配）；已有配置一律不碰，详细 agent 角色配置归各项目。

## 架构（需要跨文件读才明白的部分）

**数据流**：`autoloop.json`（workdir/binding/agent 参数/上限）→ `runner.go` 主循环取格 → agent 格经 `shell.go` 以 stdin 喂提示词按 provider 调 `claude -p` 或 `codex exec --json`（agentSession 实现在 claude.go 和 codex.go）（提示词 = rules.md + 绑定文件全文 + 任务 brief + journal 尾部证据，拼装在 `prompt.go`）→ 退出后跑该格 `verify` 命令 → 判级写 `store.go` 的 queue.json/journal.jsonl。完成判定只认 verify 退出码，与模型回复内容无关。

**判级分两本账**（`runner.go`）：格子红（verify 不过）烧该格重试数，`max_retries` 尽则 blocked 拦停；基础设施故障（agent 起不来、结果 JSON 拿不到、queue 保存/重读失败）不烧重试，**连续两次即停机**。`subtype:error_max_turns` 按格子红不算基础设施故障。停机一律写 `workdir/NEEDS-ATTENTION.md`。

**queue.json 是唯一状态源**：`status/retries/history` 只有驱动器写；`queue` 子命令无状态入口。驱动器保存前全格重读合并，所以运行中 `queue add/rm` 是安全的。

**refill / retro / plan（`runcell.go`）**：活格不足 `min_window` 派 refill 格（不拦停，§12 裁决 1）；每完成 `retro_every` 格插 retro 复盘格（§15，缺省关）；带 `decompose` 标记的格轮到前插 plan 拆解格（§18，拆成带各自验证的子格或原格照跑）。三者都不计入活格数。模型分层配在 `agents` 注册表内置角色（§12 裁决 19，`team` 段已退役）：选型链 逐格 `model` > 验收重试 `retry_model` > 角色 `agents[角色].model` > `agent.model`（`agent.go` 发车时解析）。

**agent 角色注册表（§19）**：`agents` 段角色名 → `agent` 段稀疏覆盖 + 可选 `rules_file` 角色专用纪律册。格子 `agent` 字段（`--agent`）指定角色，未写按 kind 缺省（run/agent→worker，refill/retro/plan→planner）；生效参数 = agent 底座 + 同后端角色覆盖（`effectiveAgent`/`resolveRulesPath`，`agent.go`）。未知角色在入队、启动和发车时检查。显式 `--handoff <前格ID>` 只在来源验收通过后传递证据，详见 §19。

**通知（`notify.go`，§16）**：配置 `notify` 命令 + `report_minutes`，事件点（cell-done/cell-red/stopped/retro/report）把一行 JSON 从 stdin 交给命令；通知失败不停循环，记 journal `notify-fail`。项目用它接系统通知、webhook 或每事件点的 git 自动同步（脚本放各项目 workdir，不入库）。

**配置热重载**：主循环每格边界重读 autoloop.json 合安全键（verify 上限/复盘节奏/agents/mcp_allow/subagent_mcp），运行中改配置下一格生效，不再需要停→改→发车；启动期绑定键不热载，解析失败保留旧值。

**锁与停机**：`RUN.lock` 记 pid；崩溃残留锁按 pid 存活探测收编或拒绝（`pid_unix.go`/`pid_windows.go`）。`STOP` 文件 = 格边界优雅停机。

**平台分叉**：`*_unix.go`/`*_windows.go` 成对——claude 解析（Windows 三形态：原生 exe / cmd 垫片经 cmd.exe / PATH）、pid 探测、路径处理。Windows 行为只能在那台机器上验收（§13.2，负责人执行）。

## 硬约束（违反即返工）

- `src/` 零第三方依赖（go.mod 无 require）；无 Python；目标 5 平台 `CGO_ENABLED=0`（windows/amd64、darwin、linux 各 amd64/arm64）。
- 文件读写一律 UTF-8、LF；提示词永远走 stdin 不走 argv；注释中文、报错英文。
- 注释纪律：WHY 不复述 WHAT、禁补丁式叙事与日期戳（变更历史进 commit message）、测试注释三要素（测什么｜输入｜期望）。commit message 中文一句话，不放署名脚注。
- `workdir/`、`autoloop.json`（根）、`dist-bin/`、根 `bin/` 不入库；`dist/autoloop` 组装产物与宿主双二进制入库随发（§17 裁决）。
- **重建二进制用 `scripts/build.sh`，不要 `go build -o` 直覆 `dist/autoloop/bin/autoloop`**：构建脚本用临时文件 + `mv` 换 inode，因为驱动器可能正从这个路径跑着，原地覆写会被 macOS 签名校验 SIGKILL。
- `init --provider codex` 只生成项目配置与知识文件。跨后端角色只继承时间限制和 `context_chars`。会话内 `subagent_models` 按后端独立配置，`status --models` 统计主会话请求模型。Codex 仅允许 read-only/workspace-write，详见设计 §19。
- MCP 分配见设计 §19。显式 `mcp_allow: []` 禁用全部配置服务。CC 会话内助手用 `subagent_mcp` 细分，Codex 要用独立队列角色限制名单。不要把 MCP 原始探测输出写入日志。
- Claude 权限模式白名单 `auto/acceptEdits/dontAsk/bypassPermissions`，缺省 `auto`；`permission_mode` 缺失拒绝启动。

## 分发（§17）

单通道 = 本插件仓库：版本只写 `.claude-plugin/plugin.json` 的 `version`，build.sh 注入二进制，发版 = bump → build → commit → tag `v<version>` → push；`bin/` 平台产物入库走 git blob（禁 LFS）。目标机 `/plugin marketplace add` 后更新。

## 测试口径

七情形 e2e（`e2e_test.go`）是行为基准：三格完成 / 红到拦停落 NEEDS-ATTENTION / 模型命令二连崩停机 / 杀驱动器重启续跑 / 队列保存失败停机 / 会话后重读失败停机 / Token 用量。改 runner/store 相关代码，先看这七个再动手；时间相关测试用 TZ 无关断言（`timestamp_test.go`）。
