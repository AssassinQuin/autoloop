# acc-3-windows-runbook · 任务书

产出一份 Windows 验收执行手册 `docs/acceptance-windows-runbook.md`，给负责人拿到 Windows 机器上照单执行。**你不执行任何 Windows 操作**——只写手册。

## 依据（先读原文）

- `docs/design.md` §13 第 2 条（Windows 验收六件事）、§11（Windows 上必须做到的）、§17（bin/ 启动脚本与插件更新）、§12 限制第 2、4 条
- `README.md` 安装节（Windows 无 Go，拷 `dist/autoloop/`）

## 手册必须覆盖（每项一节：目的 / 前置 / 逐步命令 / 期望结果 / 不符时怎么记录）

1. `autoloop validate` 在 Windows 上全部通过，`validate` 打印解析到的 claude 形态（原生 exe / cmd 垫片 / PATH）
2. 两格冒烟循环跑完（给出现成的最小 `autoloop.json` + 绑定 + 两条 `queue add` 命令，run 类、验证命令用 `grep` 核文件）
3. 后台启动驱动器的会话结束后，驱动器仍在运行
4. 一次不少于 2 小时的真实等待期间模型调用数为零，结束后下一格自动开始（用 admit 或长 verify 等待实现，给出具体做法）
5. `bin/autoloop` 启动脚本在 Git Bash 下解析到正确平台产物
6. 插件更新重 clone 时若驱动器正从旧 cache 目录运行，运行不损坏（Windows 文件锁行为实测）

§11 的验收入口清单（agent.cmd 真探 `--version`、`bash -c "echo ok"`、工作目录可写等）融进第 1 节。§17 相关：`dist-bin/` 三平台产物清单、tag 镜像检查，附在手册末尾「附带核对」。

## 硬性要求

- 命令可复制执行，路径用 `%USERPROFILE%` / Git Bash 两种写法各给一份或注明差异
- 中文写作；期望结果写「看到什么才算过」，不写「应该没问题」
- 手册结尾放「结果回填表」：六项各一行，负责人填 PASS/FAIL 与证据路径

做完即结束会话。
