# autoloop

自主循环执行插件：负责人离开期间，外部 Go 驱动器按队列逐格执行长跑任务，每格起一个全新的 headless Claude 短会话，做完即退。一格是否完成只由该格声明的验证命令判定，模型没有任何入口把一格标成完成。

循环不在一个越来越长的会话里转，所以规则每格全文重读、不随时间衰减；等几小时后台任务的期间零模型调用，任务结束由驱动器接手下一步。红了不跳格：重试到上限或遇到基础设施故障就整条循环停下，写 `NEEDS-ATTENTION.md` 等人。

装法：在 Claude Code 会话里 `/plugin marketplace add <本仓库目录或克隆路径>`，然后 `/plugin install autoloop`。Windows 机器不需要装 Go——用 `scripts/build.sh` 产出的 `dist/autoloop/` 目录整体拷过去安装。

每个项目写一份 `autoloop.json` 配置（workdir、绑定文件、shell、模型调用参数、机器守护、上限），状态与日志都在 `workdir` 下：`queue.json` 队列、`journal.jsonl` 流水、`logs/` 每次尝试一个日志、`RUN.lock` 锁、`STOP` 停止请求。

The driver is a single static Go binary built from `src/`; no Python and no third-party runtime dependencies are required on any target machine.

## 构建

克隆后先构建再安装：`bash scripts/build.sh` 产出 `dist/autoloop/`（三平台产物在 `dist-bin/`，宿主对应二进制在 `bin/`）。Windows 机器无需装 Go，整体拷贝 `dist/autoloop/` 后 `/plugin install`。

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
  "lessons_file": "work/lessons.md",
  "agent": {
    "cmd": "claude",
    "permission_mode": "auto",
    "max_turns": 200,
    "max_wall_minutes": 45,
    "quiet_minutes": 10
  },
  "admit": {"cmd": "bash scripts/admit.sh", "interval_sec": 60, "max_wait_sec": 600}
}
```

## 故障处理

- `NEEDS-ATTENTION.md`：停机原因与现场，先读它。修好后重新 `run`——新一次 run 自动清掉它和残留的 `STOP`。
- 格子 `blocked`：队首 blocked 会停机等人；处理完（改回 pending 或删格）再 `run`，不会跳过它去跑后面的格。
- `GIVEUP-<格id>.md`：短会话放弃通道的产物；复位重跑时驱动器自动清掉旧文件。
- 观测：`status` 看队列、锁与成本账本；`workdir/logs/` 有每格 live log 与每次尝试的归档；`journal.jsonl` 是逐次流水。
