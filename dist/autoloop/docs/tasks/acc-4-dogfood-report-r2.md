# acc-4-dogfood-report-r2 · 任务书（复查）

复查验收报告 `docs/acceptance-macos-2026-12-28.md`——acc-0/1/2/3-r2 四格复查是在原报告写完后才跑的，报告大概率未覆盖复查轮；本格把报告对齐到当前事实。

## 输入（全在本仓库）

- 现有报告：`docs/acceptance-macos-2026-12-28.md`
- `workdir/queue.json`、`workdir/journal.jsonl`、`workdir/logs/`（含 r2 各次尝试日志）
- 复查证据文件：`workdir/acc-0-login.out`、`workdir/acc-1-macos-tests.out`、`workdir/acc-2-no-python.out`（r2 重写后为最新读数）
- `docs/design.md` §13、`docs/binding-autoloop.md`（口径）

## 做什么

1. 逐条核对报告里的读数与 journal/证据文件当前值；数字变了就地更新，引用带文件路径。
2. 报告补一节「复查轮（r2）」：四格复查各自的重验读数与结论；缺失则明确写「未覆盖」。
3. 原报告的逐格结论、§13 覆盖表、登录态限制说明、缺陷与建议、下一步——结构保留，只修事实性偏差，不重写。
4. 报告若已与事实一致，也在「复查轮（r2）」一节写明核对结论（核对到哪个文件哪个数），不许空转。

## 硬性要求

- 中文；FAIL 就是 FAIL，不粉饰；只改这份报告与读文件，不改代码、不改队列状态
- 做不了写 `workdir/GIVEUP-acc-4-dogfood-report-r2.md` 退出

做完即结束会话。
