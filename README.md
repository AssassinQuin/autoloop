# autoloop

自主循环执行插件：负责人离开期间，外部 Go 驱动器按队列逐格执行长跑任务，每格起一个全新的 headless Claude 短会话，做完即退。一格是否完成只由该格声明的验证命令判定，模型没有任何入口把一格标成完成。

循环不在一个越来越长的会话里转，所以规则每格全文重读、不随时间衰减；等几小时后台任务的期间零模型调用，任务结束由驱动器接手下一步。红了不跳格：重试到上限或遇到基础设施故障就整条循环停下，写 `NEEDS-ATTENTION.md` 等人。

装法：在 Claude Code 会话里 `/plugin marketplace add <本仓库目录或克隆路径>`，然后 `/plugin install autoloop`。Windows 机器不需要装 Go——用 `scripts/build.sh` 产出的 `dist/autoloop/` 目录整体拷过去安装。

每个项目写一份 `autoloop.json` 配置（workdir、绑定文件、shell、模型调用参数、机器守护、上限），状态与日志都在 `workdir` 下：`queue.json` 队列、`journal.jsonl` 流水、`logs/` 每次尝试一个日志、`RUN.lock` 锁、`STOP` 停止请求。

The driver is a single static Go binary built from `src/`; no Python and no third-party runtime dependencies are required on any target machine.
