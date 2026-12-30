# autoloop Windows 验收执行手册

负责人在 Windows 机器上照单执行。对应 `docs/design.md` §13.2 六项 + §11 验收入口 + §17 附带核对。
**每一项都有固定小节：目的 / 前置 / 逐步命令 / 期望结果 / 不符时怎么记录。** 每步输出存档到证据目录，最后填「结果回填表」。

约定：

- 命令默认在 **Git Bash** 里执行（Git for Windows 自带）；PowerShell/CMD 差异在相应步骤注明。
- `%USERPROFILE%`（CMD/PowerShell 写法）= `~/`（Git Bash 写法），同一个目录。
- 证据目录：`~/autoloop-smoke/evidence/`，先建好。
- 「看到什么才算过」的判据都写成可核对的字面量；写「应该没问题」的验收不算验收。

## 0. 全局前置（一次做完）

| 前置 | 核对命令 | 过线 |
|---|---|---|
| Windows 10/11 x64 | `uname -s`（Git Bash） | 输出 `MINGW64_NT-*` 或 `MSYS_NT-*` |
| Git for Windows | `bash --version` | 有版本行 |
| Claude Code CLI 已装已登录 | `claude -p --version` | 打印版本号（如 `2.x.x (Claude Code)`），退出码 0 |
| 插件已安装 | `/plugin` 界面里 autoloop 为 enabled | — |
| 驱动器 exe 在手 | 从插件安装目录（或拷贝过来的 `dist/autoloop/bin/`）找到 `autoloop.exe` | `./autoloop.exe` 无参数运行打印 usage：`usage: autoloop [-c <config>] init|review|confirm|validate|preflight|queue|run|status|stop|wx|notify-test|version` |

```bash
mkdir -p ~/autoloop-smoke/evidence && cd ~/autoloop-smoke
# 把 autoloop.exe 拷到工作目录（路径按实际安装位置替换）
cp "$USERPROFILE/.claude/plugins/cache/"*"/autoloop/"*"/bin/autoloop.exe" ./autoloop.exe 2>/dev/null || \
  cp /c/path/to/dist/autoloop/bin/autoloop.exe ./autoloop.exe
```

执行顺序建议：第 1 项 → 第 2 项 → 准备长跑包并发车 → **等待窗口内**做第 3、5、6 项 → 窗口结束后做第 4 项 → 附带核对 → 回填。第 3、4、6 三项共用一次 2 小时等待，总耗时约 2.5 小时。

---

## 第 1 项：`autoloop validate` 全部通过（§11 验收入口）

### 目的

一次查完目标机全部硬前提（§11）：配置可读、绑定文件可读、shell 可实测跑通（`bash -c "echo ok"` 同一件事）、`claude` 三形态解析、`agent.cmd` 真探一次 `--version`（`claude -p` 带参形式兼容）、工作目录可创建可写。§12 限制第 4 条「Windows 上从驱动器启动 `claude -p` 的行为只能在那台机器上验证」由这一项 + 第 2 项覆盖。

### 前置

第 0 节全部过线；下面第 2 项的最小配置包已建好（本项复用同一份 `.autoloop/config/autoloop.json` / `binding-smoke.md` / `rules.md`）。

### 逐步命令

先建最小配置包（第 2 项继续用）：

```bash
cd ~/autoloop-smoke && mkdir -p .autoloop/config .autoloop/state

cat > .autoloop/config/autoloop.json <<'EOF'
{
  "workdir": ".autoloop/state",
  "binding": "binding-smoke.md",
  "rules_file": "rules.md",
  "shell": "C:\\Program Files\\Git\\bin\\bash.exe",
  "agent": {
    "cmd": "claude -p",
    "permission_mode": "auto",
    "disallowed_tools": ["AskUserQuestion"]
  }
}
EOF

cat > rules.md <<'EOF'
# 冒烟规则（最小版）
1. 只做当前格任务，完成即结束。
2. 不改 queue.json 的状态字段。
EOF

cat > binding-smoke.md <<'EOF'
# Windows 冒烟绑定文件
## 1.「全绿」定义
- 冒烟轮无构建，preflight 为空即可。
## 2. 管线命令
| 格 id | 干什么 | 闸门核什么 |
|---|---|---|
| smoke-1 | 写 .autoloop/state/smoke-1.txt | 文件含 smoke-1-done |
| smoke-2 | 写 .autoloop/state/smoke-2.txt | 文件含 smoke-2-done |
## 3. 排产路线
冒烟轮只跑队列里既有的两格，没有补格路线。
EOF
```

再跑 validate（PowerShell 写法：`.\autoloop.exe -c .autoloop/config/autoloop.json validate`）：

```bash
cd ~/autoloop-smoke && ./autoloop.exe -c .autoloop/config/autoloop.json validate 2>&1 | tee evidence/01-validate.txt
```

### 期望结果（看到这些才算过）

输出逐行形如（macOS 实样，Windows 上路径不同）：

```
config: ok (workdir=/...)
shell: ok (C:\Program Files\Git\bin\bash.exe)      ← 这一行背后就是真跑过一次 bash -c "echo ok"
claude resolution: exe form                         ← 三形态之一
agent cmd: ok (claude -p --version) 2.x.x (Claude Code)
workdir: ok (workdir)
binding: ok (binding-smoke.md)
rules: ok (rules.md)
validate: all checks passed
```

过线标准（逐条核对）：

1. 每一行都以 `ok` 收尾，最后一行是 `validate: all checks passed`；
2. `claude resolution:` 一行是三形态之一，对应 §11 的解析顺序——`exe form`（原生 `claude.exe` 直接启动）/ `cmd form`（npm 的 `claude.cmd` 垫片，经 `cmd.exe /c` 启动）/ `path form`（PATH 上的 `claude`）；解析时跳过 System32 与 WindowsApps 下的同名程序（真找到被遮蔽的同名件时不该报这三种）；
3. `agent cmd:` 一行打印出真实的 `claude -p --version` 版本号（不是空、不是错误）——这就是 §11「agent.cmd 真探一次 --version」；
4. 把 `evidence/01-validate.txt` 存档。

### 不符时怎么记录

- 任一行报错：整份 `01-validate.txt` 存档，在回填表 FAIL 行附上首个报错原文。
- `claude: not found (looked for claude.exe, claude.cmd, claude; skipped System32/WindowsApps)`：说明三形态都没解析到，记录 `where claude`（CMD）与 `which -a claude`（Git Bash）的输出。
- Windows 特有坑：路径含空格导致 `shell:` 报错时，试试 JSON 里写正斜杠 `"C:/Program Files/Git/bin/bash.exe"`，把两种写法的结果都记录。

---

## 第 2 项：两格冒烟循环跑完

### 目的

驱动器最短闭环实测：`queue add` 两格（run 类，验证命令用 `grep` 核文件）→ `review` → 用户确认后 `confirm` → `run` → 两格按序完成 → 队列排空正常收摊。

### 前置

第 1 项 validate 全过（配置包已就绪）。

### 逐步命令

```bash
cd ~/autoloop-smoke

./autoloop.exe -c .autoloop/config/autoloop.json queue add -kind run \
  -cmd 'echo smoke-1-done > .autoloop/state/smoke-1.txt' \
  -verify 'grep -q smoke-1-done .autoloop/state/smoke-1.txt' \
  -title '冒烟格 1：写文件' smoke-1

./autoloop.exe -c .autoloop/config/autoloop.json queue add -kind run \
  -cmd 'echo smoke-2-done > .autoloop/state/smoke-2.txt' \
  -verify 'grep -q smoke-2-done .autoloop/state/smoke-2.txt' \
  -title '冒烟格 2：写文件' smoke-2

./autoloop.exe -c .autoloop/config/autoloop.json queue list | tee evidence/02-queue-list-before.txt
./autoloop.exe -c .autoloop/config/autoloop.json review
# 核对本轮配置、规则与任务，用户确认后替换 REVIEW_ID
./autoloop.exe -c .autoloop/config/autoloop.json confirm REVIEW_ID
./autoloop.exe -c .autoloop/config/autoloop.json run 2>&1 | tee evidence/02-run.txt
./autoloop.exe -c .autoloop/config/autoloop.json queue list | tee evidence/02-queue-list-after.txt
cat .autoloop/state/smoke-1.txt .autoloop/state/smoke-2.txt | tee evidence/02-cell-files.txt
grep -c pass .autoloop/state/journal.jsonl | tee evidence/02-journal-pass-count.txt
```

### 期望结果（看到这些才算过）

1. 两条 `queue add` 各打印 `added smoke-1 [run] 冒烟格 1：写文件`、`added smoke-2 [run] …`；
2. `run` 依次打印 `cell smoke-1 attempt 1: …`、`cell smoke-2 attempt 1: …`，命令最终退出码 0；
3. 收摊信号：`.autoloop/state/NEEDS-ATTENTION.md` 出现且含 `原因：queue-empty` 与「队列排空」——这是设计内停机（队列跑空等人），不是故障；
4. `02-queue-list-after.txt` 里 smoke-1、smoke-2 状态均为 `done`（状态只由驱动器写）；
5. `02-cell-files.txt` 内容为两行 `smoke-1-done`、`smoke-2-done`；`02-journal-pass-count.txt` 为 `2`（journal 只有两格的 pass 行，无 cell-red / infra）；
6. 全程没有任何 `claude` 进程被拉起（run 类格子不起模型会话）：任务管理器里搜 `claude` 应无本驱动器启动的进程。

### 不符时怎么记录

- 格子红（`cell-red`）：`02-run.txt` 全文存档，附 `.autoloop/state/logs/` 里对应格日志尾部 10 行。
- 驱动器起不来或报 config 错：记录报错原文与 `.autoloop/config/autoloop.json` 实际内容。
- 卡住不动超过 2 分钟：任务管理器看 `autoloop.exe` 是否活着、`.autoloop/state/logs/` 最新日志尾部，原样记录后按「机器先于任务」排查（磁盘/内存/杀软拦截）。

---

## 第 3 项：后台启动驱动器的会话结束后，驱动器仍在运行

### 目的

§12 限制第 2 条「后台启动的驱动器在启动它的会话结束后是否存活，取决于目标机，设计上不解决，靠 Windows 验收确认」——本项就是那次确认。

### 前置

准备长跑包（第 4 项复用，等待期 ≥2 小时，给本项足够的核对窗口）。admit 机器守护的含义：驱动器每轮发车前跑一次 `admit.cmd`，退出 0 才放行；不过则按 `interval_sec` 重试、`max_wait_sec` 内打等待行——本包用它实现「零模型调用的真实等待」。

```bash
cd ~/autoloop-smoke && mkdir -p .autoloop/config .autoloop/state

# 在 .autoloop/config/autoloop.json 顶层加 admit 块（与 .autoloop/state/binding/rules_file/shell/agent 平级）：
#   "admit": {
#     "cmd": "[ ! -f .autoloop/state/wait-start ] && exit 0; [ $(( $(date +%s) - $(stat -c %Y .autoloop/state/wait-start) )) -ge 7200 ]",
#     "interval_sec": 300,
#     "max_wait_sec": 9000
#   }
# 含义：wait-start 标记不存在 → 放行；存在后须满 7200 秒（2 小时）才放行下一格。
# 完整文件见附录 A；建议直接抄附录 A 覆盖 .autoloop/config/autoloop.json。

./autoloop.exe -c .autoloop/config/autoloop.json queue add -kind run \
  -cmd 'date +%s > .autoloop/state/wait-start' \
  -verify 'test -s .autoloop/state/wait-start' \
  -title '写入等待起点时间戳' wait-start

./autoloop.exe -c .autoloop/config/autoloop.json queue add -kind run \
  -cmd 'date +%s > .autoloop/state/after-wait' \
  -verify '[ $(( $(cat .autoloop/state/after-wait) - $(cat .autoloop/state/wait-start) )) -ge 7200 ]' \
  -title '等待 ≥2 小时后收尾并核时延' after-wait

# 后台发车（Git Bash）
./autoloop.exe -c .autoloop/config/autoloop.json review
# 核对本轮配置、规则与任务，用户确认后替换 REVIEW_ID
./autoloop.exe -c .autoloop/config/autoloop.json confirm REVIEW_ID
nohup ./autoloop.exe -c .autoloop/config/autoloop.json run >> .autoloop/state/driver.log 2>&1 &
```

**发车自证**（三条齐才算发出去）：

```bash
sleep 5
ps -W | grep -i autoloop | tee evidence/03-process-right-after.txt   # 进程存在
tail -3 .autoloop/state/driver.log | tee evidence/03-driverlog-right-after.txt
ls .autoloop/state/RUN.lock 2>&1 | tee evidence/03-runlock.txt               # RUN.lock 存在
```

### 逐步命令（本项核心：关掉启动它的会话）

1. 等 1 分钟，确认 `.autoloop/state/wait-start` 已生成、`driver.log` 里 wait-start 格已 pass：
   `grep -c pass .autoloop/state/journal.jsonl` 应为 `1`。
2. **把启动驱动器的那个 Git Bash 窗口整个关掉**（不是只结束命令）。
3. 等 1 分钟，开一个**新的** Git Bash 窗口：

```bash
cd ~/autoloop-smoke
ps -W | grep -i autoloop | tee evidence/03-process-after-close.txt
tail -5 .autoloop/state/driver.log | tee evidence/03-driverlog-after-close.txt
```

（PowerShell 核对等价写法：`Get-Process autoloop* | Select-Object Id,Path,StartTime`；CMD：`tasklist /FI "IMAGENAME eq autoloop.exe"`。Git Bash 的 `ps` 只看得到 msys 族进程时，用 `ps -W` 或 PowerShell。）

### 期望结果（看到这些才算过）

1. 关窗后的新窗口里，`ps -W`（或 `Get-Process`）仍能看到 `autoloop.exe`，且 Path 指向本包的 exe；
2. `driver.log` 在关窗后继续增长（对比前后两份 tail 文件，新增 `admit waiting (n/9000s)` 行——驱动器此刻正在 2 小时等待窗口里，正是活着的证据）；
3. `.autoloop/state/RUN.lock` 仍存在。

### 不符时怎么记录

- 进程随窗口消失 = 本项 FAIL。记录：`03-process-after-close.txt` 为空、关窗方式（Git Bash 窗口/Windows Terminal 标签）、然后**改用独立会话方式重测一次**并把结果一并记录：
  - PowerShell：`Start-Process -FilePath "$HOME\autoloop-smoke\autoloop.exe" -ArgumentList '-c','.autoloop/config/autoloop.json','run' -WorkingDirectory "$HOME\autoloop-smoke" -WindowStyle Hidden`
  - 或 Windows 任务计划程序建「注销后仍运行」的基本任务。
  - 哪种方式存活，回填表就记哪种——这本身是设计要拿走的结论（§12 限制 2）。
- 杀软拦截（exe 被隔离/报毒）：记录杀软名与提示原文；给 `autoloop.exe` 加白后重测。

---

## 第 4 项：一次不少于 2 小时的真实等待期间模型调用数为零，结束后下一格自动开始

### 目的

证明驱动器能干等 2 小时而不烧一次模型调用，窗口结束自动放行下一格（§13.2 第 4 件）。实现用 admit 机器守护（配置级，见第 3 节前置）；备选「长 verify」法见本节末尾。

### 前置

第 3 节的长跑包已发车，此刻正处于 admit 等待窗口（`driver.log` 有 `admit waiting` 行）。

### 逐步命令（等待期间，每 30 分钟一次）

```bash
cd ~/autoloop-smoke
echo "== $(date) ==" | tee -a evidence/04-poll.txt
grep -c pass .autoloop/state/journal.jsonl | tee -a evidence/04-poll.txt      # 应恒为 1
grep -c "admit waiting" .autoloop/state/driver.log | tee -a evidence/04-poll.txt  # 应持续增长
ps -W | grep -ic "claude" | tee -a evidence/04-poll.txt               # 模型调用数应为 0
```

窗口结束后（wait-start 写入 ≥2 小时后）：

```bash
cd ~/autoloop-smoke
tail -20 .autoloop/state/driver.log | tee evidence/04-driverlog-final.txt
./autoloop.exe -c .autoloop/config/autoloop.json queue list | tee evidence/04-queue-final.txt
grep -c pass .autoloop/state/journal.jsonl | tee evidence/04-pass-final.txt
cat .autoloop/state/after-wait | tee evidence/04-after-wait-epoch.txt
cat .autoloop/state/wait-start | tee evidence/04-wait-start-epoch.txt
```

### 期望结果（看到这些才算过）

1. 等待期间每次轮检：`journal.jsonl` 的 pass 计数恒为 `1`（无新格开跑），`claude` 进程计数为 `0`——**模型调用数为零的直接证据**；
2. `driver.log` 里 `admit waiting (n/9000s)` 行的时间戳跨度 ≥ 7200 秒（首行到末行）；
3. 窗口结束后，`driver.log` 出现 `cell after-wait attempt 1: …`（下一格自动开始，无人干预）；
4. `04-pass-final.txt` 为 `2`（wait-start 与 after-wait 各一格 pass）；
5. `04-queue-final.txt` 里两格均 `done`；`after-wait` 减 `wait-start` 的epoch 差 ≥ 7200；
6. 收摊：`.autoloop/state/NEEDS-ATTENTION.md` 再次出现「队列排空」，进程退出。

### 不符时怎么记录

- 等待期间出现第 2 个 pass 行或 `claude` 进程：记录 `04-poll.txt` 对应时间行与当时 `driver.log` 尾部——这是绕过等待的证据，FAIL。
- `driver.log` 出现 `machine-guard` / `admit did not pass` 拦停：多为 `max_wait_sec` 窗口不够或系统时钟跳变，记录拦截行原文与当时时间。
- after-wait 格 red 且差值 < 7200：说明 admit 放行早了，记录 `driver.log` 里 admit 段原始日志。

**备选「长 verify」法**（不用 admit）：把等待做成一格——`queue add -kind run -cmd 'sleep 7300' -timeout 10800 -verify '[ -f .autoloop/state/wait-start ]' <id>`。注意 run 格缺省超时 3600 秒会把 7300 秒的命令杀掉，`-timeout 10800` 必须显式给。等待期间判定同为：无新 journal 行、无 claude 进程、格子 verify 通过后下一格自动开始。

---

## 第 5 项：`bin/autoloop` 启动脚本在 Git Bash 下解析到正确平台产物

### 目的

§17 定的 `bin/autoloop` POSIX 启动脚本（按 `uname` 选平台产物再 exec）在 Git Bash 下必须选到 Windows 产物。

### 前置（如实声明）

**截至本手册写作日（2026-12-28），启动脚本随 §17 发版落地，尚未实现**——当前仓库 `dist/autoloop/bin/` 只有平台二进制（`autoloop` 宿主产物 + `autoloop.exe`）。先判别手上副本有没有脚本：

```bash
cd "<安装目录>/bin"    # 插件 cache 目录或 dist 拷贝的 bin/
head -1 autoloop | tee evidence/05-launcher-head.txt
```

- `head -1` 是 `#!` 开头的 shell 行 → 脚本已落地，继续下面的步骤；
- 输出是乱码二进制（Mach-O/PE）→ **脚本未落地，本项记「前置未满足，待 §17 落地后补测」**。这不是 Windows 缺陷，回填表记 N/A 并注明日期。

### 逐步命令（脚本落地后执行）

```bash
cd "<安装目录>"        # bin/ 的上级
uname -s | tee evidence/05-uname.txt          # Git Bash 下应为 MINGW64_NT-* / MSYS_NT-*
bash bin/autoloop -c .autoloop/config/autoloop.json validate 2>&1 | tee evidence/05-launcher-validate.txt
```

（`.autoloop/config/autoloop.json` 用第 1 项的最小配置包；若安装目录不宜放配置，用 `-c ~/autoloop-smoke/.autoloop/config/autoloop.json` 绝对路径。）

### 期望结果（看到这些才算过）

1. `bash bin/autoloop …` 跑出了与第 1 项相同的 validate 输出，末行 `validate: all checks passed`——脚本在 Git Bash 下正确选到了 `windows-amd64` 产物（只有 Windows 的 exe 能在这台机器上执行成功，跑起来本身就是选对了的证据）；
2. 若脚本打印所选产物路径（如 `exec …/bin/autoloop.exe …`），核对路径含 `windows-amd64` 或 `autoloop.exe`；
3. macOS/Linux 产物被误选时的典型报错是 `cannot execute binary file: Exec format error`——出现即 FAIL。

### 不符时怎么记录

- `Exec format error`：记录 `05-uname.txt` 与脚本完整输出——启动脚本的 uname 分支没覆盖 Git Bash 的 `MINGW*`/`MSYS*` 取值，回填表 FAIL 并附 uname 原文。
- 权限拒绝：记录 `ls -l bin/autoloop`（脚本应可执行）。

---

## 第 6 项：插件更新重 clone 时若驱动器正从旧 cache 目录运行，运行不损坏（Windows 文件锁行为实测）

### 目的

§17 的更新机制是**整仓重新 clone 替换** cache 副本，设计预期「运行中的驱动器继续跑旧二进制，下次发车生效，不做运行中自更」。Windows 会锁运行中的 exe——本项实测这台机器上到底怎样（§13.2 第 6 件）。

### 前置

1. 插件以 marketplace 渠道安装、且**驱动器 exe 直接从插件 cache 目录运行**（这就是「正从旧 cache 目录运行」的条件，不要拷贝出来跑）；
2. 准备一个慢格子队列作负载（驱动器有活干，才能观察「运行不损坏」）：

```bash
mkdir -p ~/autoloop-lock-test/workdir && cd ~/autoloop-lock-test
cp ~/autoloop-smoke/.autoloop/config/autoloop.json ~/autoloop-smoke/rules.md ~/autoloop-smoke/binding-smoke.md .
# 找到运行中的 exe 在 cache 里的真实路径：
ps -W | grep -i autoloop          # 或 PowerShell: Get-Process autoloop* | Select-Object Path
CACHE_BIN="<上一步得到的 cache 里 bin 目录的 Windows 路径，正斜杠即可>"

"$CACHE_BIN/autoloop.exe" -c "$HOME/autoloop-lock-test/.autoloop/config/autoloop.json" queue add -kind run \
  -cmd 'sleep 600' -timeout 900 \
  -verify 'test -f .autoloop/state/never-fails' -title '慢格 1' lock-1
"$CACHE_BIN/autoloop.exe" -c "$HOME/autoloop-lock-test/.autoloop/config/autoloop.json" queue add -kind run \
  -cmd 'sleep 600' -timeout 900 \
  -verify 'test -f .autoloop/state/never-fails' -title '慢格 2' lock-2
touch .autoloop/state/never-fails
"$CACHE_BIN/autoloop.exe" -c "$HOME/autoloop-lock-test/.autoloop/config/autoloop.json" review
# 核对本轮配置、规则与任务，用户确认后替换 REVIEW_ID
"$CACHE_BIN/autoloop.exe" -c "$HOME/autoloop-lock-test/.autoloop/config/autoloop.json" confirm REVIEW_ID
nohup "$CACHE_BIN/autoloop.exe" -c "$HOME/autoloop-lock-test/.autoloop/config/autoloop.json" run >> .autoloop/state/driver.log 2>&1 &
```

（状态放 `~/autoloop-lock-test/` 外部目录：即使 cache 被整仓换掉，证据也不丢；运行的 exe 本体在旧 cache 里——被测条件成立。）

### 逐步命令

1. 发车 1 分钟后确认 lock-1 在跑：`grep "cell lock-1 attempt 1" .autoloop/state/driver.log`。
2. 触发更新（另开窗口）：

```bash
echo "== update start $(date) ==" | tee -a evidence/06-update.txt
claude plugin update autoloop@<marketplace 名> 2>&1 | tee -a evidence/06-update.txt
# marketplace 名以 /plugin 界面为准（本仓库自带本地清单名为 autoloop-local；§17 落地后为 <owner>/autoloop）
echo "== update end $(date) ==" | tee -a evidence/06-update.txt
```

3. 更新后立刻与每 10 分钟观察驱动器（共观察至 lock-1、lock-2 两格走完）：

```bash
cd ~/autoloop-lock-test
ps -W | grep -i autoloop | tee -a evidence/06-process.txt
tail -5 .autoloop/state/driver.log | tee -a evidence/06-driverlog.txt
grep -c pass .autoloop/state/journal.jsonl | tee -a evidence/06-pass-count.txt
ls "<旧 cache bin 目录>" 2>&1 | tee -a evidence/06-oldcache.txt   # 旧副本是否还在
```

### 期望结果（看到这些才算过）

**过线只有一条：运行中的驱动器不损坏**——

1. 更新前后 `autoloop.exe` 进程一直在（PID 不变，说明没被杀重启）；
2. `driver.log` 持续推进：lock-1 完成后接着 `cell lock-2 attempt 1`，journal pass 计数最终为 `2`，最后「队列排空」收摊；
3. 更新命令本身成功或报错**都算合法结果**，但要原样记录：成功 = 预期路径（运行中实例跑旧副本，盘上换成新副本）；报锁错误（如 `Access is denied` / `The process cannot access the file`）= Windows 文件锁实测的真实读数，同样 PASS——把报错原文全文贴进 `06-update.txt`，这是 §17 要回收的结论，不是驱动器缺陷。

### 不符时怎么记录

- 更新后驱动器进程消失 / 当前格失败 / journal 出现 infra 行：FAIL，存档 `06-driverlog.txt` 全文 + journal 尾部 + `06-update.txt`。
- 更新成功但旧 cache 目录立即被删导致运行中实例异常：记录删除时间点与异常现象（§17 说旧副本 14 天后才清理，若实测立即清理，偏差本身要记录）。

---

## 附带核对（§17 版本与分发）

不拦验收，逐条记录即可：

| 核对 | 命令 | 现状口径 |
|---|---|---|
| dist-bin 平台产物 | `ls dist-bin/`（仓库根） | 至少含 `windows-amd64/autoloop.exe`、`darwin-arm64/autoloop`、`linux-amd64/autoloop`（§17 名义三产物）；`scripts/build.sh` 现另产 `darwin-amd64`、`linux-arm64`，超集不算异常；不入库，以本地构建为准 |
| bin/ 布局 | `ls dist/autoloop/bin/` | §17 落地后应为启动脚本 `autoloop` + 三平台产物；落地方前为宿主二进制 + `autoloop.exe`（当前状态，如实记录） |
| 禁 LFS | `git ls-files -s bin/ dist-bin/ \| head` | 模式应为 `100644`/`100755` 普通 blob；出现 `20000` 系（LFS 指针）即异常 |
| 版本单一来源 | `cat .claude-plugin/plugin.json \| grep version` | `version` 只在 plugin.json（以实值为准）；marketplace.json 不写 version |
| tag 镜像 | `git tag -l "v*"` | §17 落地后应存在 `v<plugin.json version>`；落地前无 tag 属预期，记「未落地」 |

---

## 结果回填表

| # | 验收项 | PASS / FAIL / N/A | 证据路径 | 备注（FAIL 原文 / 环境差异） |
|---|---|---|---|---|
| 1 | `validate` 全过（§11 验收入口，三形态打印） | | `evidence/01-validate.txt` | claude resolution = ______ form |
| 2 | 两格冒烟循环跑完 | | `evidence/02-*.txt` | |
| 3 | 启动会话结束后驱动器仍在运行 | | `evidence/03-*.txt` | 存活方式：nohup / Start-Process / 计划任务 = ______ |
| 4 | ≥2 小时等待零模型调用，结束后下一格自动开始 | | `evidence/04-*.txt` | 等待实长 = ______ 秒 |
| 5 | `bin/autoloop` 启动脚本 Git Bash 解析正确产物 | | `evidence/05-*.txt` | §17 落地前记 N/A |
| 6 | 更新重 clone 时运行中驱动器不损坏（文件锁实测） | | `evidence/06-*.txt` | 更新命令结果：成功 / 报锁错误（原文见 06-update.txt） |

附：附带核对结果（dist-bin / bin/ 布局 / LFS / 版本 / tag）记在备注栏或另附页。
全部填完后把本表连同 `evidence/` 目录交给 autoloop 仓库，作为 §13.2 的验收记录；Windows 验收通过即解锁 §12 裁决 4（旧机制退役）与 §15/16/17 实现。

## 附录 A：长跑包完整 `.autoloop/config/autoloop.json`（第 3、4 项用）

相对路径（workdir、binding、admit 里的 `.autoloop/state/wait-start`）一律以配置目录为基准，即都在 `~/autoloop-smoke/` 下解析：

```json
{
  "workdir": ".autoloop/state",
  "binding": "binding-smoke.md",
  "rules_file": "rules.md",
  "shell": "C:\\Program Files\\Git\\bin\\bash.exe",
  "admit": {
    "cmd": "[ ! -f .autoloop/state/wait-start ] && exit 0; [ $(( $(date +%s) - $(stat -c %Y .autoloop/state/wait-start) )) -ge 7200 ]",
    "interval_sec": 300,
    "max_wait_sec": 9000
  },
  "agent": {
    "cmd": "claude -p",
    "permission_mode": "auto",
    "disallowed_tools": ["AskUserQuestion"]
  }
}
```

字段说明：`admit.cmd` 在 `.autoloop/state/wait-start` 标记不存在时放行（首格得以发车），标记存在后须满 7200 秒才放行下一格；`interval_sec: 300`＝每 5 分钟试一次（每轮留一行 `admit waiting` 证据）；`max_wait_sec: 9000`＝最长等 2.5 小时，超窗即 `machine-guard` 拦停（比 7200 秒留了余量）。shell 路径含空格时 JSON 里也可写正斜杠 `"C:/Program Files/Git/bin/bash.exe"`。
