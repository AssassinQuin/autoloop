# autoloop 本仓库自验收 · autoloop 绑定文件

目标（2026-12-28）：对本仓库（autoloop 驱动器插件）跑一轮真实循环，兼作 design.md §13.3「用插件绑定跑完一轮真实流程」的 dogfood 验收。五格串行，顺序即下表顺序。**这轮只做验收，不改驱动器代码**；§15/16 已于同日实现（负责人指令），不排格；§17 与 §12 四条未拍板项不排格。

## 1. 「全绿」定义（= autoloop.json preflight）

- `cd src && go build ./...`——构建绿。

## 2. 管线命令（每格 × 闸门）

| 格 id | 干什么 | 闸门核什么 |
|---|---|---|
| acc-0-login | headless 登录态实测：`claude -p` 无交互跑通一次，输出与退出码落盘（§12 限制「登录态未验证」的快检） | `workdir/acc-0-login.out` 含 `exit=0` 且含 `OK` |
| acc-1-macos-tests | §13.1：`go test -v ./...` 全过，且七情形 e2e（三格完成/红到拦停/二连故障停机/崩溃重启续跑/保存失败停机/重读失败停机/Token 用量）逐个点名 | 输出文件 `exit=0`、无 `FAIL` 行、七个 `PASS: TestE2E*` 齐全 |
| acc-2-no-python | §13.4：插件目录内搜不到 Python | 清单文件为空（0 字节） |
| acc-3-windows-runbook | §13.2 是负责人在 Windows 上执行的验收——本格产出执行手册 `docs/acceptance-windows-runbook.md`，逐条覆盖 §13.2 六项与 §11 要点，负责人照单执行即可 | 手册存在且含六项验收各一节 |
| acc-4-dogfood-report | 本轮循环的知识收口：读 journal、logs、各格输出文件，写验收报告 `docs/acceptance-macos-2026-12-28.md`（逐格结论 + 限制说明） | 报告存在且五格各有结论小节 |

严格串行；`acc-4-dogfood-report` 固定队尾。

## 3. 路径与口径

- 驱动器二进制：`dist/autoloop/bin/autoloop`（本机 darwin/arm64 产物，`go run ./scripts/build` 产出）
- 状态与日志：`workdir/`（queue.json、journal.jsonl、logs/、RUN.lock、driver.log）——已在 .gitignore
- 各格证据文件：`workdir/acc-0-login.out`、`workdir/acc-1-macos-tests.out`、`workdir/acc-2-no-python.out`
- 入库产物：`docs/acceptance-windows-runbook.md`、`docs/acceptance-macos-2026-12-28.md`
- 显式口径：`min_window=5`；本轮五格之外**补格会话不得凭空编格**——允许的补格只有原格复查（`<原id>-r2` 后缀，验证命令与原格相同）；路线没有别的活。

## 4. 排产路线（补格的来源）

唯一来源：`docs/design.md` §13 验收清单 + §12 限制项「headless 登录态」。现役格见第 2 节表（五格，全在本机 macOS 跑）。§13.2 的 Windows 各项**没有 Windows 机器，禁止为它编执行格**——只允许 acc-3 产手册。不凭空编别的任务。

## 5. 后台启动方式（macOS）

```bash
cd <本仓库根>
nohup ./dist/autoloop/bin/autoloop -c autoloop.json run >> workdir/driver.log 2>&1 &
```

核对活着：`pgrep -f "autoloop.*autoloop.json run"` 有输出，且 `workdir/driver.log` 在增长。

## 6. 权限与工具

- 无人值守权限模式：`auto`（autoloop.json 已配）
- 禁止：AskUserQuestion（已配）；不改 queue.json 状态字段；不改 `src/` 驱动器代码（本轮是验收轮）
- 每格会话遵守 rules.md 三条铁律；做不了写 `workdir/GIVEUP-<格id>.md` 退出
- cost 报账：无
