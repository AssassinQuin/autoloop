# autoloop

自主循环执行插件：负责人离开期间，外部 Go 驱动器按队列逐格执行长跑任务，每格起一个全新的 headless Claude 短会话，做完即退。一格是否完成只由该格声明的验证命令判定，模型没有任何入口把一格标成完成。

循环不在一个越来越长的会话里转，所以规则每格全文重读、不随时间衰减；等几小时后台任务的期间零模型调用，任务结束由驱动器接手下一步。红了不跳格：重试到上限或遇到基础设施故障就整条循环停下，写 `NEEDS-ATTENTION.md` 等人。

## 设计理念

- **闸门说了算**：一格是否完成只认验证命令退出码。模型可以提议（加格、删 pending 格、改路线文件），永远不能裁决（状态字段驱动器独占，验证命令一经写入不可改）。
- **短会话防漂移**：一格一个全新 headless 会话，规则+绑定全文每格重读——纪律不随时间衰减；等待后台任务的期间零模型调用。
- **两本账分清谁之过**：格子红（验证不过）烧该格重试数，尽则拦停；基础设施故障（会话起不来、状态存盘失败）不烧重试，连续两次停机。模型无能和机器坏了走不同的停机路径。
- **项目级隔离**：插件用户级安装，任务、状态、二进制副本、日志全部留在各项目目录内，互不影响，不入 git。
- **极简内核，策略注入**：单一 Go 静态二进制、零第三方依赖；工作流知识不进代码——提示词、纪律册、子 agent 种子全是随插件分发的数据，项目改文件即改行为。

## 工作原理

主循环（驱动器，`run`）：

```mermaid
flowchart TB
    A[取下一格 pending] --> B{admit 放行?}
    B -- 否 --> W[轮询等待<br/>零模型调用] --> A
    B -- 是 --> C[格边界: STOP/热重载/费用闸/热换检测]
    C --> D[起全新 claude 短会话<br/>rules+绑定+任务书+journal尾]
    D --> E[跑该格 verify 命令]
    E -- 退出码 0 --> F[done: 记账 + notify]
    E -- 非0/超时 --> G[red: 烧一次重试]
    G --> H{重试尽?}
    H -- 未尽 --> A
    H -- 尽 --> I[blocked: 队首即停机等人]
    F --> J{队列空?}
    J -- 否 --> A
    J -- 是 --> K[收摊]
    C -.会话起不来/无结果/存盘失败.-> L[基础设施故障<br/>连续两次停机]
```

格子生命周期：

```mermaid
stateDiagram-v2
    [*] --> pending: queue add
    pending --> running: 轮到且闸门放行
    running --> done: verify 退出码 0
    running --> red: verify 非0 / 超时
    red --> pending: 重试（未到 max_retries）
    red --> blocked: max_retries 尽
    blocked --> pending: 人工处理
    done --> [*]
```

> 基础设施故障（spawn 失败、无结果 JSON、队列存盘/重读失败）不计入格子生命周期——不烧重试，连续两次即停机。refill/retro/plan 三类内置格由驱动器自己判定，不进上图。

装法（任选其一）：远程仓库 `/plugin marketplace add AssassinQuin/autoloop` → `/plugin install autoloop@autoloop-local`；或本地克隆路径 `/plugin marketplace add <克隆路径>` → `/plugin install autoloop`。Windows 机器不需要装 Go——平台二进制以 git blob 随仓库分发（禁 LFS），装好即用。

每个项目写一份 `autoloop.json` 配置（workdir、绑定文件、shell、模型调用参数、机器守护、上限），状态与日志都在 `workdir` 下：`queue.json` 队列、`journal.jsonl` 流水、`logs/` 每次尝试一个日志、`RUN.lock` 锁、`STOP` 停止请求。

The driver is a single static Go binary built from `src/`; no Python and no third-party runtime dependencies are required on any target machine.

## 构建

克隆后先构建再安装：`bash scripts/build.sh` 产出 `dist/autoloop/`（插件目录只带宿主二进制；五平台原样产物在仓库根 `dist-bin/`，不入库）。Windows 机器无需装 Go——`bin/autoloop.exe` 随仓库分发，克隆后 `/plugin install` 即用。

新项目接入：在项目根跑 `autoloop init`——探测本机的 claude/shell/MCP/插件，生成 `private/autoloop/` 下的配置与绑定骨架（探测到的 MCP 直接进 `agent.mcp_allow`，机器有什么挂什么），`rules-coder.md` 代码角色纪律册骨架（单元测试是第一交付物），并按项目栈在 `.claude/agents/` 播种 `autoloop-coder`/`autoloop-reviewer` 最小子 agent——该目录即注册表：增删改 .md 文件就是注册/注销/换能力，生成的文件不设 tools 白名单（机器上的 MCP 工具与 skill 默认全可用），细则归项目改文件。已有配置与文件一律不碰；详细 agent 角色配置由各项目自己填。

## 配置示例（autoloop.json）

相对路径以配置文件所在目录为基准；`autoloop validate` 一条命令核完配置、shell、agent 命令、workdir、绑定文件。

```json
{
  "workdir": "work",
  "binding": "docs/binding.md",
  "shell": "/bin/bash",
  "min_window": 5,
  "max_attempts": 200,
  "max_retries": 3,
  "verify_timeout_sec": 300,
  "max_cost_usd": 50,
  "lessons_file": "work/lessons.md",
  "agent": {
    "cmd": "claude",
    "permission_mode": "auto",
    "max_turns": 200,
    "max_wall_minutes": 45,
    "quiet_minutes": 10
  },
  "admit": {"cmd": "bash scripts/admit.sh", "interval_sec": 60, "max_wait_sec": 600},
  "retro_every": 10,
  "max_retros": 20,
  "notify": "osascript -e 'display notification \"autoloop\"'",
  "report_minutes": 30,
  "agents": {
    "planner": {"model": "<更强的模型：补格/拆解/复盘>"},
    "worker":  {"model": "<更便宜的模型：执行缺省>"}
  }
}
```

可选能力（都不配即关）：

- **复盘格**（`retro_every` / `max_retros`）：每完成 N 格自动插一格复盘会话，只获准三件事——改写绑定（路线）文件、`queue add` 加 pending 格、`queue rm` 删 pending 格。复盘永远不能把任何格标成 done，改不了任何已写入格的验证命令。
- **通知与定期报告**（`notify` / `report_minutes`）：驱动器在 cell-done / cell-red / stopped / retro / report / binary-swapped 事件点把一行 JSON（事件、格号、费用、改动摘要、面板）从 stdin 交给配置的命令——渠道（osascript、toast、webhook）是项目自己的事。通知失败不停循环，只记 journal。
- **verify 闸门墙钟**（`verify_timeout_sec`）：验证命令的硬上限（秒，缺省 300）；超时是格子红，红因记 `verify timeout (limit X)` 与退出码红区分。
- **agent 角色注册表与模型分层**（`agents`）：内置角色 `worker`（执行缺省）/ `planner`（补格/拆解/复盘缺省）各配一个 `model` 即完成分层——格子 `model` > 角色 `model` > `agent.model`。让贵的模型动任务结构，便宜的模型干执行。另可按项目自定义任意角色，每个角色是 `agent` 段的稀疏覆盖（模型、轮数、工具、墙钟预算……）外加 `rules_file` 专用纪律册；格子用 `queue add --agent <角色>` 指定。例：`coder` 配强模型全工具、`docs` 配中档模型+文风纪律册、`infra` 配低轮数。未知角色发车前当场拒。
- **拆解格**：`queue add --decompose` 给大任务打标记——轮到执行前驱动器先派拆解会话，把大格拆成带各自验证命令的子格（`<原id>-pN`），「不值得拆」也是合法结论。每格至多拆一次。
- **运行中热改**：autoloop.json 的运行参数键（费用闸/verify 上限/复盘节奏/通知/agents/mcp_allow）格边界热重载，免停改配；`autoloop version`、run 启动日志、每格提示词三处自报二进制的版本与 commit——排障以运行二进制自报为准。运行中二进制文件被换（重新构建/更新插件），格边界播报一次，停机后下次 run 生效。

## 故障处理

- `NEEDS-ATTENTION.md`：停机原因与现场，先读它。修好后重新 `run`——新一次 run 自动清掉它和残留的 `STOP`。
- 格子 `blocked`：队首 blocked 会停机等人；处理完（改回 pending 或删格）再 `run`，不会跳过它去跑后面的格。
- `GIVEUP-<格id>.md`：短会话放弃通道的产物；复位重跑时驱动器自动清掉旧文件。
- 观测：`status` 看队列、锁与成本账本；`workdir/logs/` 有每格 live log 与每次尝试的归档；`journal.jsonl` 是逐次流水。
