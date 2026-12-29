# autoloop 自验收报告（macOS · 2026-12-28）

本轮 = 对本仓库（autoloop 驱动器插件）按 `docs/binding-autoloop.md` 跑一轮真实五格串行循环，兼作 design.md §13.3「用插件绑定跑完一轮真实流程」的 dogfood 验收。本轮只做验收，未改任何驱动器代码（`src/` 零改动）。

- 驱动器：`dist/autoloop/bin/autoloop`（darwin/arm64，pid 3449，17:33:03 发车，锁见 `workdir/RUN.lock`）
- 配置：`autoloop.json`（min_window=5，权限 auto，max_turns 200 / 墙钟 40min / 静默 10min）
- 状态：`workdir/`（queue.json、journal.jsonl、logs/、driver.log）
- 报告收口：初版 2026-12-28 17:46；复查轮（r2）补录收口 2026-12-28 18:01

**总裁定：五格全部 PASS，均第 1 次尝试通过；复查轮（r2）五个复查格亦全部一次过——全程零红、零基础设施故障、零放弃通道使用、零拦停（明细见「复查轮（r2）」节）。** 五格毕时点面板读数：尝试 5/1000、成本 $3.0857；全队列最新读数见复查节快照。

## 一、逐格结论

| 格 | kind | 结果 | 尝试 | 耗时 | 证据 |
|---|---|---|---|---|---|
| acc-0-login | run | **PASS** | 1 | 9s | `workdir/logs/20261228-173313-acc-0-login-a1.log` |
| acc-1-macos-tests | run | **PASS** | 1 | 24s | `workdir/logs/20261228-173337-acc-1-macos-tests-a1.log` |
| acc-2-no-python | run | **PASS** | 1 | 0s | `workdir/logs/20261228-173337-acc-2-no-python-a1.log` |
| acc-3-windows-runbook | agent | **PASS** | 1 | 657s | `workdir/logs/20261228-174435-acc-3-windows-runbook-a1.log` |
| acc-4-dogfood-report | agent | **PASS**（本报告） | 1 | 见 journal | `workdir/logs/`（本格日志） |

### acc-0-login — PASS（headless 登录态快检）

- 验证命令：`grep -q '^exit=0$' workdir/acc-0-login.out && grep -q 'OK' workdir/acc-0-login.out`
- 读数：`workdir/acc-0-login.out`（94B）含 `OK` 与 `exit=0`，`claude -p '只回答两个字母：OK'` 无交互 9s 跑通（17:33:04–17:33:13）
- 备注：文件首行有 claude CLI 的 `[claude-code:unrecognized_model]` 提示（模型名 `glm-5.3-flash[1m]`，stderr 混入），不影响闸门命中，见「缺陷与建议」第 1 条

### acc-1-macos-tests — PASS（go test + 七情形 e2e 点名）

- 验证命令：`exit=0` + 无 `^FAIL` 行 + 七个 `PASS: TestE2E*` 逐个点名（`workdir/queue.json` acc-1 verify 原文）
- 读数（`workdir/acc-1-macos-tests.out`，10.2KB）：`ok autoloop/src 24.196s`，`exit=0`；`^--- FAIL|^FAIL` 计数 **0**；E2E 通过 **10/10**，要求的七个全部在列：
  1. `TestE2EAThreeCellsComplete`（三格正常完成）
  2. `TestE2EBRedStops`（一格红到拦停）
  3. `TestE2ECInfraTwiceStops`（模型命令二连故障停机）
  4. `TestE2EDCrashAndResume`（运行中杀驱动器重启续跑）
  5. `TestE2ESaveFailureStops`（队列保存失败停机）
  6. `TestE2EReloadFailStops`（重读失败停机）
  7. `TestE2ECostLedger`（成本账本进账与面板露出）
- 额外通过 3 个：`TestE2ERefillSessionAddsCells`（补格）、`TestE2EAgentSessionCwdIsProjectRoot`（会话工作目录）、`TestE2EAgentVerifyFailsBlocked`（agent 格验证红）

### acc-2-no-python — PASS（§13.4 插件目录无 Python）

- 验证命令：`[ ! -s workdir/acc-2-no-python.out ]`
- 读数：`workdir/acc-2-no-python.out` **0 字节**（`find` 搜 `*.py`、排除 `workdir/` 与 `.git/`，无命中），0s

### acc-3-windows-runbook — PASS（§13.2 执行手册产出）

- 验证命令：`docs/acceptance-windows-runbook.md` 非空且含六关键词 validate/冒烟/仍在运行/`2 小时`/启动脚本/文件锁
- 读数：手册存在，六项小节 **6/6**（本格亲自复核 `grep -c '^## 第'` = 6：第 1 项 validate §11 验收入口 L34、第 2 项两格冒烟 L121、第 3 项后台存活 L170、第 4 项 2 小时零调用 L246、第 5 项 bin/autoloop 解析 L296、第 6 项文件锁 L337）；本格收口前重跑该格闸门命令 **exit=0**
- 会话用量（journal 第 4 行）：$3.085721 / 输入 100,341 tok / 输出 33,821 tok / 34 轮 / 工具 Read、Bash、Write、Edit
- 附加产物：`workdir/acc-3-notes.md`（仓库现状 5 条 + 1 坑，本报告已吸收）

### acc-4-dogfood-report — PASS（本报告）

- 验证命令：报告非空且含 acc-0/1/2/3/4、登录态、覆盖、缺陷八关键词
- 本文件即产物，收口时重跑闸门 exit=0（见文末「闸门复核」）

## 二、对 design.md §13 的覆盖表

| §13 项 | 内容 | 覆盖 | 证据 |
|---|---|---|---|
| §13.1 macOS | go test 全过 + 七情形 e2e | **本轮覆盖** | acc-1：全包 ok、FAIL=0、点名 7/7 |
| §13.2 Windows | 六项实测 | **未覆盖**——无 Windows 机器，禁止编执行格 | 待负责人按 `docs/acceptance-windows-runbook.md` 逐项执行（约 2.5 小时，第 3/4/6 项共用一次 2 小时 admit 等待） |
| §13.3 本仓库 | 插件绑定跑一轮真实流程 | **本轮覆盖** | 本报告 + `workdir/` 全套状态文件 |
| §13.4 无 Python | 插件目录搜不到 Python | **本轮覆盖** | acc-2：0 字节清单 |
| §11 要点 | Windows 机制约束 | 手册内覆盖，待 Windows 执行 | runbook 第 1 项并入 §11 验收入口清单 |

## 三、登录态结论

acc-0 快检通过：`claude -p` 无交互 9s 返回 `OK`、`exit=0`，证明**当下**登录态可用。但快检不等于长稳：本轮最长的 agent 会话仅 657s（≈11 分钟），不足以代表数小时级 headless 长跑。**design.md §12 限制「代理端点下长时间 headless 的登录态是否稳定，未验证」原样成立**，最终以 Windows 验收第 4 项（不少于 2 小时真实等待期间模型调用数为零）为准。

## 四、本轮循环自证（§13.3）

**驱动器行为观察**（全部有据，出处随行）：

- **串行取格**：队首 pending 依次执行，17:33:03 → 17:46 五格零插队；`workdir/driver.log` 每格一行的尝试流水与 `workdir/journal.jsonl` 一一对应。
- **零异常路径**：journal 全程 12 行尝试流水（10 次格子尝试全 `kind:"pass"`；refill-1/2 两行按设计记 `refill-miss`——语义见复查节）；`workdir/` 下无 `STOP`、无 `NEEDS-ATTENTION.md`、无 `GIVEUP-*`（2026-12-28 18:00 复测）；max_retries 与基础设施故障计数全程未触发（「连续基础设施故障 0」）。
- **补格机制按 §7-4 走**：活格跌破 min_window=5 后，驱动器在队尾自动内置 `refill-1`（kind=refill，brief 指向 `queue add` 用法）——查实为驱动器内置行为，非任何会话手加。按绑定 §3/§4，它只允许补 `<原id>-r2` 复查或判「无可补」。实测动线（详见复查节）：五格毕后 refill-1 补入四格 r2 复查、跑完后再由 refill-2 补入本报告的复查格——「补格→复查→再补格」两轮走通。预期收尾：本格完成后 refill 判无可补（复查路线枯竭），队列排空时驱动器写 `NEEDS-ATTENTION.md`（queue-empty）退出——**这是设计内停机，负责人见到不当故障**（`workdir/acc-3-notes.md` 第 3 条）。
- **成本账本按 §7-10**：只记账不设闸。累计 `cost_usd=7.159286`（五笔 agent 会话：acc-3-r1 $3.085721、acc-4-r1 $1.178049、refill-1 $1.180443、acc-3-r2 $0.753436、refill-2 $0.961637，出处 `workdir/journal.jsonl`；run 格不计——设计如此；在跑会话收口时才落账）；面板首屏露出「成本账本」行 ✓。
- **面板可读**：`autoloop -c autoloop.json status` 输出结构清晰——头部（尝试 5/1000、活格、连续基础设施故障）+ 成本账本行 + 逐格状态与日志路径 + 锁 + 机器守护状态 ✓。
- **journal/logs 可读**：journal 每尝试一行（含日志路径；agent 行带 tools_used 与用量）✓；logs/ 每尝试一份，首行命令、尾行 `# exit=0 duration=Ns finished=...` ✓。
- **preflight**：`autoloop.json` 配置 `cd src && go build ./...`；driver.log 无其独立行（设计只要求尝试级流水）。其绿由 acc-1 全量 test 通过佐证（build 是 test 的先决）。

### 缺陷与建议（只记录，本轮不修任何代码）

1. **[环境噪声]** acc-0 证据文件首行混入 claude CLI 的 `[claude-code:unrecognized_model]` 提示（`{"model":"glm-5.3-flash[1m]"}`）——CLI 不识别带 `[1m]` 后缀的模型名。本次无害（闸门锚定 `OK`/`exit=0` 确定行），但证明证据文件会混入端侧噪声；建议后续证据型闸门一律锚定确定性输出行，不锚「文件里没有别的东西」。
2. **[坑，已记录未注入]** acc-3 会话用 cat 直接读 `dist/autoloop/bin/autoloop` 二进制，约 2 万字符垃圾进上下文。坑已落 `workdir/acc-3-notes.md`，但 `autoloop.json` 未配 `lessons_file`（§9：空=不注入），坑不会进后续格的提示词。建议负责人拍板：配 `lessons_file` 或把「bin/ 产物只 ls/file 判型、不整读」写进 `rules.md`。
3. **[限制如实声明]** §17 的 `bin/autoloop` POSIX 启动脚本未实现（约定 Windows 验收通过后实现，当前 `bin/` 只有宿主二进制与 autoloop.exe）；runbook 第 5 项已写明「未落地记 N/A，不算 Windows 缺陷」。
4. **[观察]** `scripts/build.sh` 实产 5 平台产物（windows-amd64/darwin-arm64/darwin-amd64/linux-amd64/linux-arm64），§17 名义 3 产物是其子集——超集口径，无害。
5. **[观察]** 驱动器插入 refill 格这一动作在 driver.log 与 journal 均无流水行，只在 queue.json 可见。设计未要求记，但复盘时补格动线只能靠 queue.json 对账；若在意可将来在 §7-10 增补（改设计属负责人职权）。
6. **[限制]** run 格缺省超时 3600s；超过 1 小时的验证必须显式提时限（runbook 第 4 项按 `-timeout 10800` 写，正确）。
7. **[观察，复查轮新增]** refill-miss 的 journal tail 文案「无可补格」为硬编码（`src/runner.go:449`），在「补了格但活格仍不过线」场景下与事实不符——refill-1 补 4 格、refill-2 补 1 格，journal 却都记「无可补格」；机制判定本身正确（`src/runner.go:446-451`），仅文案误导复盘。建议 tail 带计数（如「补 N 格后活格 M<5」）。只记录，本轮不改码。
8. **[缺陷，复查轮新增]** 绑定 §5「核对活着」的 `pgrep -f "autoloop.*autoloop.json run"` 在 macOS 实测不可靠：本仓库驱动器（pid 3449，argv0 为相对路径 `./dist/...`）活着却两次复测均不被返回；同刻机器上另一项目的 autoloop 实例（pid 4396，复用本仓库 dist 二进制、cmdline 同形）反被命中——既漏报又误报。建议改锚 `workdir/RUN.lock`：`kill -0 "$(jq -r .pid workdir/RUN.lock)"`（已实测有效，exit 0）。

## 五、复查轮（r2）

初版报告 17:46 收口后，refill 机制又补入并跑完五个复查格：acc-0/1/2/3-r2 于 17:49:53–17:51:04 一次全过，acc-4-dogfood-report-r2 即本节所在格（17:53:45 发车）。耗时与退出码出处：`workdir/driver.log` + 各日志尾行 `# exit=… duration=…`。

| 格 | 方式 | 耗时 | 重验读数 | 结论 |
|---|---|---|---|---|
| acc-0-r2 | 真重跑 `claude -p '只回答两个字母：OK'` | 4s | `workdir/acc-0-login.out`（94B）仍为 `OK`+`exit=0`，首行 CLI 噪声与初跑相同（缺陷 1 持续成立） | **PASS**（`workdir/logs/20261228-174957-acc-0-r2-a1.log`） |
| acc-1-r2 | `go test -v ./...` 复跑 | 0s | **命中 go test 结果缓存**（`ok autoloop/src (cached)`），输出为缓存回放：`=== RUN` 121 行、FAIL 计数 0、TestE2E* 10/10（点名七个全在列） | **PASS**（`workdir/logs/20261228-174958-acc-1-r2-a1.log`） |
| acc-2-r2 | `find` 清单复扫 | 0s | `workdir/acc-2-no-python.out` 仍 0 字节 | **PASS**（`workdir/logs/20261228-174958-acc-2-r2-a1.log`） |
| acc-3-r2 | agent 会话复核手册 | 66s | 六项小节与节内结构齐全、结果回填表六行齐、路径双写法在位、手册零改动；承重断言对源核对 5/5（`src/admit.go:37`、`docs/design.md:263`、`src/runcell.go:13`、`src/runner.go:389`、`src/config.go:31`） | **PASS**（`workdir/logs/20261228-175104-acc-3-r2-a1.log`，$0.753436） |
| acc-4-dogfood-report-r2 | agent 会话复查本报告 | 17:53:45 发车 | 本节即产物：逐条核对初版读数与 journal/证据文件当前值，漂移处已就地更新（头部快照时点、§四 journal 流水与成本账本、refill 动线） | 见文末「闸门复核」 |

**关于 acc-1-r2 缓存命中，如实说明**：该格复查发生的是 go test 结果缓存回放（0s），不是测试真跑一遍。go 的测试缓存键含源码与测试文件内容等构建输入，命中即证明自 17:33 全绿以来这些输入零变化，故「代码仍处全绿状态」的复查结论成立；但「17:49 时点测试真实执行」并未发生。对复查目的（确认没变坏）是有效证据，含金量低于真跑，特此注明。

**refill 实测动线**（`workdir/queue.json` 格序 + `workdir/journal.jsonl`）：

1. 17:47:36 五格毕、活格跌破 min_window=5，驱动器内置 `refill-1`：会话 136s / $1.180443（`workdir/logs/20261228-174953-refill-1-a1.log`），按绑定 §3/§4 补入 acc-0/1/2/3-r2 四格。
2. 四格复查 17:49:53–17:51:04 全部一次过。
3. 驱动器再内置 `refill-2`：会话 160s / $0.961637（`workdir/logs/20261228-175345-refill-2-a1.log`），补入 acc-4-dogfood-report-r2，随后本格发车。

**refill-miss 记账语义（源码坐实）**：两次 refill 会话都实际补了格，journal 却均记 `refill-miss:无可补格`。判据在 `src/runner.go:446-451`——refill 的真判定是「补完后活格数 ≥ min_window(5)」：refill-1 补完活格 4、refill-2 补完活格 1，均不过线，故按设计记 refill-miss（不算红不算 pass）。机制正确，但 tail 文案「无可补格」与实际「补了格、只是凑不满窗口」不符，复盘时易误读为两次空转（缺陷与建议 7）。

**活性检查实测缺陷（缺陷与建议 8）**：绑定 §5 的 `pgrep -f "autoloop.*autoloop.json run"` 于 18:00 两次复测均漏报本仓库驱动器（pid 3449 活着），且误命中同刻另一项目的 autoloop 实例（pid 4396，复用本仓库 dist 二进制、状态落其私有目录、cmdline 同形）——既漏又误；可靠替代 `kill -0 "$(jq -r .pid workdir/RUN.lock)"` 实测 exit 0。顺带记录一条插件复用的正面证据：另一仓库正以本仓库 dist 产物跑自己的循环。

**复查收口时全队列快照**（2026-12-28 18:00，出处 `workdir/queue.json` 顶层与 `workdir/journal.jsonl`）：attempts=12（10 次格子尝试 + 2 次 refill 会话）、cost_usd=7.159286、input_tokens=411,979、output_tokens=74,922；本格自身用量在本格收口时才落账，不在上述数字内。`workdir/` 无 `GIVEUP-*`、无 `NEEDS-ATTENTION.md`、无 `STOP`。预期收尾：本格 done 后 refill 判无可补（复查路线已枯竭），队列排空，驱动器按设计写 `NEEDS-ATTENTION.md`（queue-empty）停机。

## 六、下一步（给负责人）

1. **Windows 验收**：在 Windows 机器按 `docs/acceptance-windows-runbook.md` 执行六项（全程约 2.5 小时），结果回填手册末尾表格。期间若驱动器以 `NEEDS-ATTENTION.md`（queue-empty）退出，属设计内停机。
2. **通过后的排期**：按 §12 裁决 4/7/8/9 推进——旧机制退役（删除前另列清单等确认）与 §15 复盘格 / §16 通知报告 / §17 版本分发实现；§12「外部评审遗留、未拍板」四条（退避重试、费用闸、验证防绕、blocked 子命令）择时拍板。
3. **踩坑注入**：拍板 `lessons_file` 配置与否，把 acc-3 的二进制读取坑注入每格会话（或先手动并入 `rules.md`）。

## 闸门复核

本格验证命令（acc-4 verify）收口重跑：**exit=0**（报告非空；acc-0/acc-1/acc-2/acc-3/acc-4、登录态、覆盖、缺陷八关键词全命中）。

复查格（acc-4-dogfood-report-r2）收口对补录后的报告重跑同一命令：**exit=0**。本节读数出处：`workdir/queue.json`、`workdir/journal.jsonl`、`workdir/acc-*.out`、`workdir/logs/20261228-17*-r2-a1.log`、`src/runner.go`。
