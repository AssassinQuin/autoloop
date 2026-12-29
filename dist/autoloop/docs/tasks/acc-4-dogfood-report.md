# acc-4-dogfood-report · 任务书

本轮自验收循环（队尾格）的知识收口：写验收报告 `docs/acceptance-macos-2026-12-28.md`。

## 输入（全在本仓库）

- `docs/design.md` §13（验收清单）与 §12（限制）
- `docs/binding-autoloop.md`（本轮口径）
- `workdir/journal.jsonl`（本轮流水）、`workdir/logs/`（各次尝试日志）
- 前面各格的证据文件：`workdir/acc-0-login.out`、`workdir/acc-1-macos-tests.out`、`workdir/acc-2-no-python.out`
- `docs/acceptance-windows-runbook.md`（acc-3 的产物，若已存在）

## 报告结构

1. **逐格结论**：五格（acc-0 ~ acc-4）每格一节——验证命令、读数、PASS/FAIL、耗时与证据路径。数字从 journal/证据文件里取，不凭印象写。
2. **对 §13 的覆盖表**：macOS 四项（1/3/4）各标「本轮覆盖/未覆盖」及证据；Windows 项（2）标「待负责人按 runbook 执行」。
3. **登录态结论**：acc-0 的快检结果；明确写出「长时间 headless 登录态稳定性仍未覆盖」——快检不等于长稳，不夸大。
4. **本轮循环自证**（§13.3）：驱动器行为观察——重试/停机/补格是否按设计走、面板与 journal 是否可读，发现的问题列「缺陷与建议」小节（只记录，不修代码）。
5. **下一步**：给负责人的三件以内的事。

## 硬性要求

- 中文；FAIL 就是 FAIL，不粉饰；引用读数带文件路径
- 只写报告与读文件，不改代码、不改队列状态
- 做不了写 `workdir/GIVEUP-acc-4-dogfood-report.md` 退出

做完即结束会话。
