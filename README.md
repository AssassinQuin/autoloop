# autoloop

**给出目标和验收命令，autoloop 自动拆任务、执行、复测，并根据结果调整下一步。** 每个项目目录同时只运行一个实例，整个实例选用 Claude Code 或 Codex。升级到 0.10 后，已有队列首次运行也需确认项目约定。

## 快速开始

在项目根目录指定一个能独立判断交付是否完成的命令。示例中的脚本由项目提供，退出 0 表示已达标，1 表示还需工作，其他退出码表示检查异常。

```sh
autoloop init --provider codex --verify 'bash scripts/check-login.sh'
autoloop review "完成登录模块并通过集成测试"
# 用户确认上面的方案后，将 REVIEW_ID 替换成输出的 review-id
autoloop confirm REVIEW_ID "完成登录模块并通过集成测试"
autoloop validate
autoloop run "完成登录模块并通过集成测试"
autoloop status
```

默认后端是 Claude Code。首次运行把目标保存到独立工作目录，之后用 `autoloop run` 续跑。若已达标，直接读取报告，无需再调用模型。一个工作目录绑定一个目标，换目标用新的配置名，如 `autoloop -c .autoloop/config/next.json init --verify '...'`。验收脚本需要覆盖目标功能，已有测试全绿时驱动会直接结束。

需要手工排队时只运行 `autoloop init`，然后依次使用 `queue add`、`review`、`confirm` 和 `run`。默认排空即停，显式设置 `min_window` 为 2 以上才自动补格。旧配置保留已写入的窗口值，设为 0 可关闭。

## 首次运行前确认项目约定

只有明确要求使用 AutoLoop 跑任务时，主对话才启动它。初始化展示草案，不启动任务。主对话结合当前请求、项目规则、测试入口和相关用户记忆，说明来源、推断和具体实例。可用 `init --preferences '用户要求：用 Go 标准库，发布由主对话负责'` 提供非敏感摘要，已有项目编辑本地 binding.md。驱动器不会读取聊天记录。

例如，调整 Go 命令的退出码时，先补失败测试，在注释中解释重试边界，同步 README 的命令示例。将额外规则文件列入 `standards_files`，环境检查列入 `preflight`，需要强制执行的命令可配置为 `"quality_checks": {"test":"go test ./...", "vet":"go vet ./..."}`。技术栈推断的示例不会自动执行。

确认前核对目标、范围、各角色模型、权限、MCP、检查命令、预算和交付流程。首次使用或约定改变时，主对话展示清单并等待用户明确同意，再代为执行 confirm。原样续跑直接沿用。旧版没有确认记录，需要先 review。确认编号只用于核对本地方案是否变化，不能鉴别确认人身份。已有目标更换时仍需独立工作目录。review 输出含项目绑定和命令，请勿填入凭据。

所有 run 在清除 STOP 和执行预检前校验确认记录。预检失败不消耗任务次数。托管模式的开发角色还必须提供目标、代码、注释、文档、测试、流程六项自检证据。驱动器检查格式与缺项，正确性依靠质量检查、任务验收与审阅。未配置质量检查时会明确提醒。

## 项目实例和旧配置

同一工作树可以保留多份配置、队列和目标，但同时只有一个运行名额。切换 `-c`、工作目录、后端或微信实例名都不会增加名额。独立 Git worktree 各自拥有运行名额和本地状态。新任务属于现有目标时，先复核队列、依赖和验收条件，避免重复排队。目标改变时单独保存配置和状态，待前一轮退出后再启动。

- **启动冲突**。用 `autoloop status` 核实运行中的 PID、配置、后端和工作目录。选错配置时 stop 会拒绝操作。确需停止时指定正在运行的配置，如 `autoloop -c .autoloop/config/perf.json stop`。等待进程退出，切勿手删锁。升级前先让旧驱动退出，旧程序不会识别新项目锁。
- **后端冲突**。全局 `agent.provider` 默认 claude。所有角色继承同一个后端，允许不同模型、重试策略、MCP 和独立审阅。混合配置仍可用 status、queue list 和 stop。启动时会列出冲突角色，由主对话协助选择后端。不要自动替换模型或清空队列。
- **迁移示例**。若原来由 Claude 规划、Codex 开发，选用 Codex 后，将底座设为 `{"provider":"codex","cmd":"codex exec","sandbox":"workspace-write"}`，保留已有时间和上下文限制。核对每个角色的命令、模型、助手和权限，去掉不适用的 Claude 专属参数。若选 Claude，需配置 permission_mode 并核对 Codex 专属参数。保留角色名、任务 ID、依赖、原始验收、预算与已完成记录，逐项检查队列中的模型覆盖。重新 review、确认并 validate 后再续跑。

## 任务进度与热加载（1.1.1 起）

在实际使用的 `.autoloop/config/autoloop.json` 或 `-c` 指定文件的顶层合并以下字段，保留原有配置。示例每 30 分钟报告一次。

```json
{
  "report_minutes": 30,
  "progress": {
    "current": true,
    "recent": 5,
    "upcoming": 5,
    "titles": true,
    "summary": true,
    "reasons": true
  }
}
```

- `current` 显示当前执行或待验收的任务。`recent` 按最近一次执行结果倒序列出不同任务，含失败、退回与暂缓。旧任务没有执行序号时按队列逆序补齐。`upcoming` 按当前队列顺序列出等待执行或重试的任务，遇到阻塞即止。两项数量均为 0 到 20，0 隐藏对应列表。后续规划和审阅可能改变顺序。
- `titles` 控制摘要中的任务标题，`summary` 控制执行概述，`reasons` 控制任务结果说明和微信完成原因。以上展示项缺省值如示例。异常停机的原因和裁决提示始终保留。完整队列、日志、验收记录和自定义 notify 原始事件仍保留。
- `report_minutes` 为 0 或缺省时关闭定期报告。已配置通知的长任务或后台票据运行中约每 5 秒检查配置，任务边界和准入等待时也会刷新。只改报告间隔或展示项无需重启或重新确认。修改接收方或执行约定仍需审核。命令行 `autoloop status --json` 一次返回本配置的活动状态、当前任务、修订轮次、尝试数、裁决原因和 Token 合计。`other_instance` 表示同一工作树另有运行，避免把旧配置的停机当成当前驱动停机。`autoloop status` 直接读取现有配置，`status --ticket run-编号` 显示该次运行保存的快照。
- ClawBot 与 PushPlus 发送分段纯文本，首行显示项目与状态，运行编号放在末尾。目标任务优先显示标题，标题隐藏或无法安全展示时回退到受限编号。标题限 36 个字符后截断，请勿把凭据、命令或私人信息写入标题。执行概述和原因按驱动器状态生成，不附加原始命令、执行日志、模型回复和提示词。可设 `"titles": false` 隐藏标题。

## 微信 ClawBot 私聊（1.0.3 起）

同一系统用户可以让多个项目共享一个微信 Bot。AutoLoop 用 Go 直连微信 iLink，无需安装 OpenClaw 或开放公网端口。每个项目默认关闭，启用后会把实例名、运行编号、进度、任务标题、符合格式的任务编号和停机原因摘要发给绑定人。实例名和任务编号不要包含秘密。

1. 用 `autoloop version` 核对驱动器。命令不在 PATH 时使用[安装表](#安装)里的完整路径。
2. 首次执行 `autoloop wx login`，打开终端提示的本地二维码图片，本人微信扫码确认。如需验证码，只在本机输入。再向微信 **ClawBot** 私聊发送终端显示的 `绑定 配对码`。不要分享二维码或用户目录下的 `.autoloop/wxbot/session.json`。
3. 单独开一个终端运行 `autoloop wx listen`，保持窗口打开。私聊发送「列表」验证连接。没有任务也会回复。只开一个监听，避免其他客户端同时收取此 Bot 的消息。Ctrl+C 结束监听，任务仍会运行。离线期间不能即时处理指令，重新监听可能收到两分钟内的消息。从 1.0.4 起，`autoloop wx status` 分别显示本机绑定和共享监听状态。
4. 在实际使用的 `.autoloop/config/autoloop.json` 或 `-c` 指定文件顶层合并 `"wxbot": "HaChat"`，保留其他字段。新项目可用 `autoloop init --wxbot HaChat`。各项目使用不同名称，限 1 到 48 个英文字母、数字、短横线或下划线。需要定期报告时再设 `"report_minutes": 60`。
5. 在项目目录运行 `autoloop notify-test` 预览。确认接收范围后用 `autoloop notify-test --send` 向所有已配置的 ClawBot 和 PushPlus 目标发送测试。核对手机实际送达。更改配置后重新 review、确认并 validate，下次运行生效。

| 私聊示例 | 作用 |
| --- | --- |
| 列表 | 列出本机当前用户启用了 wxbot 的运行实例 |
| 状态 0123456789abcdef | 查询进度，编号请从列表复制 |
| 停止 0123456789abcdef | 只请求停止这次运行，当前任务可能仍在执行，请等停机通知 |

**监听离线时**，已启用 wxbot 的项目在启动和任务边界通过标准错误输出 `AUTOLOOP_WX_LISTENER_WARNING`，提示主对话决定是否打开监听。任务继续，驱动不会自动开窗或设置开机启动。同一异常持续期间只提示一次。主对话可用 `autoloop wx status` 检查，或查看项目的 `status`、`validate` 输出。旧版监听没有心跳时，可先退出旧监听，再用新版启动。

只处理绑定人私聊的近期文本。续跑、改目标、追加预算交给主对话。通知不依赖监听进程，但需要有效会话。收不到时检查监听窗口，发送「列表」刷新会话。登录已失效时先退出监听，再用原账号重新登录并启动监听。

## 个人微信通知（PushPlus）

多个项目可以共享一个微信接收账号，也可以把一个项目分别发给不同账号和订阅群组。消息通过 [PushPlus 发送接口](https://www.pushplus.plus/doc/guide/api.html) 进入个人微信的公众号。接收者和 PushPlus 都能看到摘要。此功能默认关闭，无需在电脑上登录微信。

### 1. 先确认微信收得到

用接收通知的微信扫码登录 [PushPlus 官网](https://www.pushplus.plus/)，按页面提示关注 **pushplus 推送加** 公众号。在「发送消息 → 一对一消息 → 试一试」发送一条不含项目信息的测试。打开微信里的公众号会话核对。网页提示成功只表示已受理，详见[一对一消息说明](https://www.pushplus.plus/doc/function/one.html)。

进入 [PushPlus 个人中心](https://www.pushplus.plus/uc.html)，找到「新增消息token」，建议新建一个名为 AutoLoop 的消息 token。复制它的值。密钥只在本地保存，不要发到聊天、写进项目配置或粘贴到命令参数。

### 2. 在运行 AutoLoop 的电脑上保存密钥

使用启动驱动器的系统账号。下列命令打开本地文件，在编辑器中只粘贴一行 token，无引号、无前缀，以 UTF-8 无 BOM 纯文本保存。已有密钥时先核对，其他项目也可能在使用它。

**Windows PowerShell**

```powershell
$dir = Join-Path $HOME '.autoloop\pushplus'
New-Item -ItemType Directory -Path $dir -Force | Out-Null
notepad.exe (Join-Path $dir 'me.token')
```

若记事本提示创建文件，确认创建。另存时文件类型选「所有文件」，检查文件名是 `me.token`，不要多出 `.txt`。文件权限只给当前用户。

**macOS / Linux**

```sh
mkdir -p "$HOME/.autoloop/pushplus"
touch "$HOME/.autoloop/pushplus/me.token"
chmod 600 "$HOME/.autoloop/pushplus/me.token"
nano "$HOME/.autoloop/pushplus/me.token"
```

在 nano 中按 Ctrl+O、回车保存，Ctrl+X 退出。

### 3. 指定接收账号

在要接收通知的项目根目录操作。先运行 `autoloop version`，选择 1.0.1 或更新版本。找不到命令时，按[平台表](#安装)使用可执行文件的完整路径。Windows PowerShell 可用 `& 'C:\实际路径\autoloop.exe' version`。后续命令也使用相同路径。

已有项目把以下字段合并到正在使用的 `.autoloop/config/autoloop.json` 顶层。使用 `-c` 时改对应的 JSON。保留其余配置，同名字段只留一份。将 hachat-go 改成能辨认的项目名，me 对应上面的 me.token。新项目可直接用 `autoloop init --pushplus hachat-go` 生成相同设置。

```json
{
  "pushplus": {
    "instance": "hachat-go",
    "targets": ["me"]
  },
  "report_minutes": 60
}
```

### 4. 预览和验证

```sh
autoloop notify-test
# 核对实例和收件目标后，下面一条才会真实发送
autoloop notify-test --send
```

同时配置 ClawBot 时，--send 也会发给绑定人。两条命令都不会启动任务或调用原 notify 命令。自定义配置示例为 `autoloop -c .autoloop/config/perf.json notify-test --send`。在微信的公众号会话中看到「AutoLoop · hachat-go · 通知测试」才算验证成功。正式运行前重新 review、确认并 validate。运行中的任务不会自动采用新增的接收配置。

| 情况 | 排查方法 |
| --- | --- |
| 未识别 notify-test | 核对 version 打印的版本和实际程序路径，检查宿主插件缓存 |
| 未配置 wxbot 或 pushplus | 核对项目目录、实际使用的 -c 配置和 JSON 层级 |
| 密钥不可读或平台拒绝 | 核对启动账号、文件名、编码、token 是否过期和平台额度 |
| 已受理但微信未收到 | 先试官网一对一消息，再检查公众号关注状态和 PushPlus 最终发送记录 |
| 微信和桌面同时弹窗 | 微信与 notify 可以并用。确认原 notify 只用于桌面提醒后，按需把它设为 ""。宿主自己的系统通知另行设置 |

### 多项目与通知范围

- **多个实例共用一个微信**。分别设置 `hachat-go`、`solostone` 等不同的 instance，均用 `["me"]`。分布在多台机器上时需分别配置本地密钥。每次运行另有随机运行编号，便于对照本地驱动日志。
- **一个实例发往多个目标**。例如 `["me", "backup", "me:ops"]` 会分别使用 me.token、backup.token 和 me.token 对应的 [PushPlus 群组](https://www.pushplus.plus/doc/function/more.html) ops。群组成员都可见，只有明确授权后才添加。实例名、账号别名、群组编码限 1 到 48 个英文字母、数字、短横线或下划线。别名和任务编号中不要写秘密。
- **通知范围**。发送启动、定期进度、目标达标、固定队列完成和停止摘要。停机提醒只列当前任务、原因、必要的裁决选项及运行信息，省略历史和待办。达到修订上限时明确显示已修订次数，具体审阅证据保留在本地 `NEEDS-ATTENTION.md`。定期报告在任务执行中、任务边界或等待准入时检查，0 表示关闭。单项完成和重试不推送。定期报告按 progress 选项包含当前任务、最近结果、待办和尝试次数。完成步数统计开发、审阅和命令步骤，同一业务任务可能占多步。原始日志、任务正文和路径不发往 PushPlus。未通过启动确认、进程被强杀或机器离线时不能依赖微信通知。
- **结果**。`accepted` 表示平台受理，`partial` 表示部分失败，`failed` 表示失败。平台受理后仍可能投递失败，需在微信或平台记录核实。通知失败会写入驱动日志和 journal，主对话仍负责裁决。PushPlus 公众号回复不会触发任何命令。

## 将未解决的问题交回主对话

默认后台启动。主对话读一次启动结果后即可结束本轮或继续其他工作，启动检查中也无需等待。首次提交目标时把目标描述放在最后。把示例编号替换为启动输出中 AUTOLOOP_BACKGROUND 后的实际票据。使用自定义配置时两条命令都加相同的 -c 参数。

```sh
autoloop run --supervised --background
autoloop status --ticket run-123456
```

启动器最多用两秒检查启动情况，后台驱动仍执行审批和项目锁检查。运行中和正常退出都可能返回 0，请读状态文字。需要裁决时查询返回 3 和原始裁决信息，进程失联且没有退出记录时报告 monitor-lost。每次启动的日志和事件分别保存在项目的 `.autoloop/supervision/<配置文件名>/<票据>/` 下。

已有授权的异步检查机制可查询票据并回传异常。只有宿主能在本轮结束后把退出码和 stderr 送回同一对话时，才可用宿主后台任务直接运行 `autoloop run --supervised`，不再叠加 --background。仅在本轮有效的 notify 不具备跨轮回传能力。没有回传通道时明确告知限制并交出票据，下次处理该项目先核对结果。CLI、微信通知和日志无法自行唤醒聊天。

能重试或修订的错误先在循环内处理。重试耗尽、连续两次基础设施故障、GIVEUP、审阅修订超限、预算耗尽、目标停滞等情况需要主对话裁决。驱动器保留现场，在 stderr 输出一行 `AUTOLOOP_DECISION_REQUIRED` 加 JSON。监督模式退出码为 3，普通运行保留已有退出码。正常完成、用户 STOP 和 stop_if 命中不请求裁决。监督模式中 stop_if 退出 1 表示继续，其他非零或超时视为异常。

请求包含原因、问题和可用的任务编号、尝试次数、证据、日志及现场路径。已有 notify 仍接收 stopped 事件，裁决请求带 `decision_required: true`。返回给主对话的 notify_status 区分未配置、未尝试、失败、部分失败、平台受理和命令成功。命令成功只表示本地命令退出 0。启动失败可能没有可写现场，此时直接检查返回信息。

主对话核实证据后在授权内裁决。超出授权时问用户，不得自动重启、重置预算或跳过验收。

## 从一个可验证的目标开始

例如，项目已有脚本 `scripts/check-p95.sh`，能测延迟并跑回归测试。在项目根目录运行以下命令，首次运行前核对生成的项目绑定和验收脚本。

```sh
autoloop -c .autoloop/config/perf.json init --provider codex \
  --goal '将接口 P95 降到 200 ms 以内，保持回归测试通过' \
  --verify 'bash scripts/check-p95.sh' --direction min
autoloop -c .autoloop/config/perf.json review
# 用户确认后替换 REVIEW_ID
autoloop -c .autoloop/config/perf.json confirm REVIEW_ID
autoloop -c .autoloop/config/perf.json validate
autoloop -c .autoloop/config/perf.json run
autoloop -c .autoloop/config/perf.json status --models
```

脚本由项目提供。未声明失败协议时，**退出码决定是否达标**，0 表示达标，1 表示仍需改进，其他退出码或超时表示验收异常。指定 `--direction min` 或 `max` 时，每次验收都要单独输出一行如 `SCORE=245` 的有限数值。指标只用于比较进展。

- **先测基线**。已达标就生成报告，零模型调用。否则 planner 每轮提出 1–6 个有序任务，按已配置的角色和检查项派发。
- **按结果改计划**。例如 P95 从 310 ms 改到 310 ms，驱动器会撤下本轮未执行的任务，把实测结果交给 planner 换路线。降到 245 ms 后继续执行，降到 185 ms 且回归通过才结束。撤下任务会保留记录，代码改动不会自动回滚。
- **限制空转**。默认最多规划 8 轮，连续 3 步没有进展就停下。首次运行前可设置 `goal.max_rounds`、`goal.max_stalled`。达标看工作目录的 `GOAL-REPORT.md`，停滞或异常看 `NEEDS-ATTENTION.md`。仅凭 run 退出码无法判断达标。

没有连续指标时省略 `--direction`。可在 JSON 的 `goal` 对象内配置 `"checks": {"unit": "go test ./...", "final": "bash scripts/check-p95.sh"}`。阶段检查通过后仍会跑最终验收。无指标时，每条首次通过的独立阶段检查命令算一次进展，按批次重新规划。默认只有最终验收，每次未达标都计一次停滞。

每个目标使用独立工作目录，例如 `.autoloop/state/perf.json.goal`。首次运行后固定目标与验收命令，换目标请用新配置名和新工作目录。项目需自行保护验收脚本和数据。目标模式无需手工入队，规划和执行沿用下文的角色、模型与 MCP 配置。详见[设计 §20](docs/design.md#20-目标模式)。

### 以业务验收清单衡量进展

在新目标的 `goal` 里配置 `milestones`，省略 `direction`。例如把登录和发消息分别交给项目已有的验收脚本。

```json
{
  "milestones": {
    "登录": "bash scripts/accept-login.sh",
    "发消息": "bash scripts/accept-send.sh"
  }
}
```

基线和每次目标复测都运行全部清单项。退出 0 通过，1 待完成，其他退出码或超时会停机。只有通过数超过历史最高值才算进展。提交、获批快照和脚本输出的 SCORE 都不加分。清单全过且最终验收通过才达标。建议用小而独立的业务检查，公共回归只在回归步骤执行。

规划时按完整业务能力安排一批任务，每项包含实现、测试和自查。启用下方独立审阅后，由驱动器插入审阅与修订。项目绑定里若另有固定配对、逐轮复盘或评分要求，需在新目标中明确调整，驱动器不会覆盖项目约定。

### 按任务类型测试，退回后直接复审

以下是新目标的配置片段。把这些字段合入 `init --provider codex` 生成的配置，保留已有的工作目录、绑定和命令等字段。示例中的脚本由项目提供。

```json
{
  "agents": {
    "reviewer": {"provider": "codex", "sandbox": "read-only"}
  },
  "goal": {
    "objective": "完成交付清单并通过回归",
    "verify": "bash scripts/check-delivery.sh",
    "checks": {
      "service": "go test ./service/...",
      "docs": "bash scripts/check-docs.sh",
      "all": "bash scripts/regression.sh"
    },
    "task_checks": {"go": "service", "docs": "docs"},
    "review": {
      "agent": "reviewer",
      "snapshot": "git write-tree",
      "regression": "all",
      "max_revisions": 3
    }
  }
}
```

- 要强制多模型分工，在新目标中同时设置 `goal.review` 和 `"require_distinct_models": true`。为 planner、开发角色和独立审阅角色分别指定已获准的模型。开发角色之间可以共享模型，各组的主模型、重试模型不得重叠。驱动器校验请求的模型名，无法核实供应商在服务端的路由。旧配置默认只提示风险。
- 旧目标用 `reviewer` 角色搭配阶段检查时，验收脚本可单独输出一行 `AUTOLOOP_REVIEW=revise`。即使脚本退出 0，也记为退回，撤下本批待做项、累计一次停滞并重排。原生审阅的回归脚本返回该标记时直接修订。两种方式都不会把退回计为完成。
- `task_checks` 可单独使用。规划模型声明任务类型，驱动按映射选检查。未声明、未知类型或与映射冲突的检查会导致整批计划被拒。类型由模型申报，项目仍需用回归脚本覆盖跨语言改动。
- 可在新目标的 `goal` 中按 `task_checks` 的类型配置宿主命令，例如 `"task_preflight":{"go":"./scripts/check-inputs.sh"}` 和 `"task_prepare":{"go":"./scripts/sync-fixtures.sh"}`。两个脚本名仅作示例。命令由宿主执行，需按项目权限审查，默认均不执行。已持久化目标变更定义需要独立 workdir。
- 每次开发、重试或修订前先执行 `task_preflight`，适合只读检查依赖、生成范围和写入权限。失败时停机并保留待执行任务，不计模型尝试。开发成功且所需清单通过后，`task_prepare` 可幂等同步生成物及交付清单。准备脚本无分类失败会停机检查产物。随后才执行 `quality_checks`、专项和快照校验。若要拦截新增编译警告，可在质量检查中调用项目的差异检查脚本。审阅阶段不执行这两个命令。
- 启用 `review` 后，专项测试通过才派独立审阅。审阅一次列全阻塞项并区分建议。发现代码问题时，退回意见直接交给原开发角色，复审提供上轮和当前快照标识，仍需核验完整新版本。审阅通过才跑回归，随后检查总目标。中间阶段不消耗总目标停滞次数。未配置业务清单时，同一快照首次通过审阅和回归才记额外进展。
- 快照命令必须输出单个稳定标识。`git write-tree` 只覆盖暂存区，适用于开发角色已暂存改动且检查和审阅针对该版本的项目。未暂存改动、未跟踪文件和外部证据需要项目另行纳入快照。审阅角色请配置只读权限。
- 未声明失败协议时，专项与回归命令退出 0 表示通过，1 表示需修复，其他退出码和超时停机检查环境。默认最多修订 3 次，耗尽时停在当前任务。驱动不会自动合并或推送。
- 监督模式下 GIVEUP 必须交回主对话。普通运行默认也会停机，配置独立审阅后，可在 `goal` 中设置 `"defer_if_clean": "bash scripts/safe-to-defer.sh"`。项目脚本应检查暂存区、未暂存、未跟踪文件和外部副作用，仅在可以安全切换时返回 0。初次开发阶段正常退出并提交 GIVEUP 后，检查通过才记为 `deferred`，计一次停滞，撤下本批余项再规划。修订或审阅中放弃、检查失败或超时仍停机，不自动回滚。

### 减少无效重试

目标规划在 `scenarios` 中列出 1–8 条正常、边界或失败场景，驱动将其交给开发和独立审阅。Codex 对目标规划、原生审阅和监督模式开发自检使用 `--output-schema`。已通过 `extra_args` 指定自定义 schema 时沿用该设置。旧计划仍可省略场景。模型输出必须通过宿主校验。

需要暂存文件时，在授权的 `task_prepare` 中按文件清单暂存，再用 `"snapshot":"git-index"`。此模式要求项目 shell 支持 POSIX 语法，检查未暂存差异和未忽略的新文件，再执行 `git write-tree`，不会自动暂存。审阅前宿主提供暂存区差异摘要，最多 4096 字，受角色 `context_chars` 进一步限制。请先确认暂存内容可交给审阅角色。其他快照方案可指定 `goal.review.evidence` 只读命令输出差异和测试证据，命令失败、输出为空或快照变化均停止。自定义快照保持原有命令，请把其中的暂存操作单独移入准备步骤。

索引缺失时先回到实际文件。审阅者仍无法核对时返回 `{"verdict":"evidence_missing","reason":"缺少指定快照的测试差异"}`。驱动重新取证并只派一次复审，消耗一次模型尝试，不计开发修订。再次缺证据会停机。连续两次相同分类和相同反馈会清除开发线程，第三次相同的开发或审阅失败会停机。已有重试和修订上限仍有效。

验收脚本可在失败时输出一行以下格式，并以非零码退出。只对可安全重复的检查声明 `retryable`。

```text
AUTOLOOP_FAILURE={"category":"infra","retryable":true,"summary":"测试数据库尚未就绪"}
```

| 分类 | 宿主处理 |
|---|---|
| `code`、`test`、`lint` | 进入原有修订或重试流程 |
| `infra`、`artifact` | 显式允许时仅重跑一次原检查，仍失败则停止，不重跑开发 |
| `permission`、`protocol` | 停机裁决 |
| `evidence` | 审阅阶段补证复审，其他阶段停止 |

适用于任务预检、准备、质量检查、任务验收和目标总验收。预检失败始终阻止发车。总验收的业务失败仍按目标进度规划。退出码 0 与失败标记并存、未知分类或重复标记都不能通过。超时不自动重放。执行中的命令与快照不会由模型返回的数据指定。

## 任务队列模式

自主循环执行插件：负责人离开期间，外部 Go 驱动器按队列逐格执行长跑任务，每格启动独立的 Claude Code 或 Codex CLI 进程，做完即退。完成一格必须通过配置的质量检查和任务验证，模型没有任何入口把一格标成完成。

循环不在一个越来越长的会话里转，所以规则每格全文重读、不随时间衰减；等几小时后台任务的期间零模型调用，任务结束由驱动器接手下一步。红了不跳格：重试到上限或遇到基础设施故障就整条循环停下，写 `NEEDS-ATTENTION.md` 等人。

## 设计理念

- **闸门说了算**：一格是否完成只认验证命令退出码。模型可以提议（加格、删 pending 格、改路线文件），永远不能裁决（状态字段驱动器独占，验证命令一经写入不可改）。
- **会话隔离**。每格重读角色规则和项目绑定。Codex 同一开发任务可续接线程，规划和独立审阅始终新开。
- **两本账分清谁之过**：格子红（验证不过）烧该格重试数，尽则拦停；基础设施故障（会话起不来、状态存盘失败）不烧重试，连续两次停机。模型无能和机器坏了走不同的停机路径。
- **项目级隔离**：插件用户级安装，任务、状态、二进制副本、日志全部留在各项目目录内，互不影响，不入 git。
- **极简内核，策略注入**：单一 Go 静态二进制、零第三方依赖；工作流知识不进代码——提示词、纪律册、子 agent 种子全是随插件分发的数据，项目改文件即改行为。

## 任务队列模式的工作原理

主循环（驱动器，`run`）：

```mermaid
flowchart TB
    A[取下一格 pending] --> B{admit 放行?}
    B -- 否 --> W[轮询等待<br/>零模型调用] --> A
    B -- 是 --> C[格边界: STOP/热重载/热换检测]
    C --> D[启动 agent 进程<br/>角色规则+绑定+任务书]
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

## 安装

- 远程仓库：`/plugin marketplace add AssassinQuin/autoloop` → `/plugin install autoloop@autoloop-local`
- 本地克隆：`/plugin marketplace add <克隆路径>` → `/plugin install autoloop`
- 从仓库或插件目录取对应的可执行文件，可以单独复制使用。按下表选择后调用它的完整路径，或在自己的 PATH 目录中命名为 `autoloop`。运行 `autoloop version` 核对版本、平台和实际路径。

| 平台 | 仓库文件 |
| --- | --- |
| Apple Silicon | `dist/autoloop/bin/autoloop` |
| Intel Mac | `dist/autoloop/bin/autoloop-darwin-amd64` |
| Windows x64 | `dist/autoloop/bin/autoloop.exe` |
| Linux x64 | `dist/autoloop/bin/autoloop-linux-amd64` |
| Linux ARM64 | `dist/autoloop/bin/autoloop-linux-arm64` |

### 构建与发布

正式发布前，在仓库根目录运行一次 `go run ./scripts/version -bump`，然后提交源码和清单。版本从 `0.10.0` 迁移到 `1.0.0`。次版本和补丁位取 0 到 5，逢六进一，例如 `1.0.5 → 1.1.0`、`1.5.5 → 2.0.0`。主版本继续按十进制增长，例如 `5.5.5 → 6.0.0`。不带参数的 `go run ./scripts/version` 只读取版本。

普通构建、测试和校验都保持版本不变。若清单与上次发行包版本不一致，工具会拒绝再次递增。构建失败时修复问题并直接重跑构建。校验通过后提交发行包，在该提交上打 `v<版本号>` 标签并推送。

开发者在仓库根目录运行 `go run ./scripts/build` 生成发行包，再用 `go run ./scripts/build -check` 核对版本、源码、资源和五个平台的二进制。发布工具使用 Go 和 Git。更新后已运行的进程继续使用旧版，下次启动才切换。

## Codex CLI 与多角色队列

在已登录 Codex CLI 的目标 Git 项目根执行以下命令（将 `autoloop` 换成该二进制的绝对路径）。

```bash
autoloop init --provider codex
# 填写 .autoloop/state/binding.md，明确任务来源、验收标准和停止条件
autoloop validate
autoloop queue add --kind agent --agent worker --title "补测试" --brief "给配置解析补边界测试" --verify "go test ./..." tests-1
autoloop review
# 用户确认后替换 REVIEW_ID
autoloop confirm REVIEW_ID
autoloop run
```

已有项目直接编辑配置。下面三个角色都使用 Codex，审阅角色有单独的只读沙箱。

```json
{
  "agent": {"provider":"codex","max_wall_minutes":40},
  "agents": {
    "planner": {"sandbox":"read-only"},
    "worker": {"sandbox":"workspace-write"},
    "reviewer": {"provider":"codex","sandbox":"read-only"}
  }
}
```

同一次运行中，Codex 在验收失败重试和内置审阅退回修订时自动续接原开发线程。只有角色、执行配置和项目根目录一致且收到有效线程 ID 才续接。切换模型、使用 `--ephemeral`、重启驱动器或前次会话异常都会新开。流水中的 `resumed: true` 表示本次尝试调用了 resume。Claude Code 仍使用独立短会话。

Codex 角色可设置 `resume_input_limit`，例如 `2000000` 表示线程累计输入（含缓存读取）达到 200 万后，下次尝试新开线程。默认 0 不按输入量截断。第二次及以后的审阅修订、重复失败或环境与权限故障后新开开发会话。该值仅控制下一次是否续接，不限制单次用量，也不代表上下文窗口大小。

同一队列逐格串行。Claude Code 用 `claude -p` 读取 stdin，按 stream-json 的 `result` 判定会话结果。Codex 默认运行 `codex exec --json --sandbox workspace-write -`，不读取 Claude 的 MCP 白名单或子角色文件。只读审查不能写报告，验收命令仍由驱动器在宿主 shell 运行。只使用可信配置、任务和验证命令。

用 `max_wall_minutes`、`max_attempts` 和 `max_retries` 限制单次时长、总尝试次数和失败重试。旧配置的 `max_cost_usd` 会触发提示并被忽略，升级后不再按金额停机。`validate` 探测各命令版本，不验证账号额度或模型权限。

### Codex 会话传输

如果 Codex 已有名为 `custom` 的自定义提供方，且端点使用 HTTPS，可在 Codex 的 `agent` 或角色配置里设置 `"transport": "https", "transport_provider": "custom"`。驱动只为本次 CLI 调用指定该提供方并关闭 WebSocket，不修改全局配置。

省略或设置 `auto` 时沿用 CLI 设置。`websocket` 允许 WebSocket，连接失败时的降级由 Codex 控制。两种显式传输模式均要求现有自定义提供方 ID，内置 `openai` 不支持该覆盖。`https` 不改写端点地址或 TLS 配置。`validate` 展示请求的策略，实际连通性和延迟需在目标环境测量。

### 主模型、子助手与重试

能用命令完成的构建、格式化、测试用 `--kind run`，该格不调用模型。小任务由主会话直接做。需要独立检索或复核时再派助手，避免把同一份上下文发给多个模型。下面是可合入配置的示例，模型名须与各自账号支持的模型一致。

```json
{
  "agent": {
    "cmd": "claude -p",
    "permission_mode": "auto",
    "context_chars": 1024,
    "max_wall_minutes": 40
  },
  "agents": {
    "planner": {"model": "opus", "subagent_models": {"lookup": "haiku"}},
    "worker": {
      "model": "sonnet",
      "retry_model": "opus",
      "subagent_models": {"lookup": "haiku", "coder": "sonnet", "reviewer": "sonnet"}
    }
  }
}
```

- **主会话**。用 `--agent worker` 指派开发角色。未指定角色时，普通 agent 格走 worker，补格、拆解、复盘走 planner。只有验收失败后的重试才用 `retry_model`，基础设施错误不触发升级。逐格 `--model` 始终优先。
- **会话内助手**。`lookup` 负责检索，`coder` 负责限定范围的实现，`reviewer` 负责审查。只配需要的助手，每项必须给出模型。同后端角色可继承整张表，显式 `{}` 清空继承。助手与主会话使用同一 CLI。
- **上下文**。`context_chars` 分别限制踩坑本、失败记录、交接摘要和验证尾部的字符数，超限保留末尾。0 表示不额外裁剪。规则、绑定、任务和验收命令保持完整。建议先用 1024，诊断信息不足时调高。
- **观察**。`validate`、`run` 启动日志与 `status` 展示调度模式、模型、MCP 和助手配置。`status --models` 按已尝试的格统计规划、拆解、补格、复盘、交接与原生审阅修订，另按后端、角色、请求模型汇总退回、续接、MCP、助手、失败与 Token 用量。MCP 和助手统计的是流水中可见的使用会话数，工具内部调用可能不可见。历史 pass 中带退回标记的记录单列，原队列不改写。未标注后端的旧流水不参与统计。默认模型显示为 (default)。子助手的用量取决于 CLI 回报，无法独立归因。Codex 缓存读取已包含在输入中，请勿重复相加。同线程续接按相邻累计读数的增量入账。历史流水和队列累计值保持原样。非缓存输入按 Codex 输入减缓存读、Claude 原始输入统计。重试或修订包括同格第 2 次及以后尝试，以及有修订轮次标记的开发和复审，重叠只计一次。该用量包含必要工作。旧记录缺少修订轮次时只统计同格重试。`status --models` 另外按原因列出失败会话及后续处理用量，两组可能重叠，不能相加。宿主检查非零退出另列。

该功能按需配置。CC 通过 `--agents` 接收临时 JSON，Codex 通过 `-c agents.<name>.config_file` 接收临时 TOML。要求本地 CLI 支持相应功能，且会话允许派发子助手。配置不会安装或启用额外工具，也不保证每次都派发。已有项目级助手保持不变。

### 按助手分配 MCP

先确定这个角色需要哪些服务器，再按助手分配。示例只引用已配置的服务，名称按本机实际情况填写。以下示例用于 Claude Code。把角色合入 `agents`，先运行 `validate` 检查，再用 `status` 查看生效名单。

```json
{
  "agents": {
    "worker": {
      "provider": "claude",
      "permission_mode": "auto",
      "model": "sonnet",
      "mcp_allow": ["context7", "codebase-memory-mcp"],
      "subagent_models": {"lookup": "haiku", "coder": "sonnet", "reviewer": "sonnet"},
      "subagent_mcp": {
        "lookup": ["context7"],
        "coder": ["codebase-memory-mcp"],
        "reviewer": []
      }
    },
    "docs": {"allowed_tools": ["Read","Grep","Glob"], "mcp_allow": ["context7"]},
    "audit": {"allowed_tools": ["Read","Grep","Glob"], "mcp_allow": ["codebase-memory-mcp"]},
    "offline": { "mcp_allow": []}
  }
}
```

- **队列角色**。同后端缺省继承父级 `mcp_allow`，都未设置时沿用 CLI 默认配置。显式 `[]` 排除所有可配置 MCP。升级旧项目时请检查空数组，它现在表示禁用。名单整表替换。
- **CC 会话内助手**。主会话可见 `mcp_allow` 全集。设置 `subagent_mcp` 后，只有已配置模型的 `loop_*` 助手能按各自清单取得服务，没列出的助手无 MCP。助手清单只能选主名单里的服务器。检索与审查保留 Read、Grep、Glob，编码另有 Edit、Write、Bash。名单按服务器授权，含该服务器的全部工具，勿把有写能力的服务分给只读助手。
- **Codex**。原生助手继承主会话的 MCP。需要不同名单时用独立的 `--agent docs`、`--agent audit` 等队列格，用 `--handoff` 传递结果。Codex 配置 `subagent_mcp` 会被拒绝。限定名单时要求命令为 `codex exec` 或无空格的可执行路径加 ` exec`，不接受 `extra_args`。驱动器只收窄 `codex mcp list --json` 列出的已启用服务，复查不一致或所需服务未启用会阻止发车。
- **边界**。MCP 名单不限制 shell、内置工具、网络或验证命令。独立角色可减少主会话需要加载的服务，CC 会话内分配不会减少主会话的服务全集。驱动器不修改全局 MCP 配置。

### 跨角色交接

下面两格在同一后端依次交给 worker 和 planner。将验收命令换成项目实际使用的检查。

```bash
autoloop queue add --kind agent --agent worker --title "补配置测试" --brief "补充配置边界测试，结尾列出改动文件" --verify "go test ./..." impl
autoloop queue add --kind agent --agent planner --handoff impl --title "复核配置" --brief "复核测试覆盖并写出 review.md" --verify "test -s review.md" review
autoloop status
```

`--handoff` 只接收前面已入队、有验证命令且未待拆解的 run 或 agent 格。来源通过后，接手方会收到来源标题、验证命令、验证输出尾部和可用的回复摘要。请确认这些内容适合在角色间共享。未显式指定时不自动传递摘要。每格仍独立验收，队列会保护被引用的来源格。

`status` 显示当前角色、执行器和配置的模型。`journal.jsonl` 的会话判级记录保留实际使用的 `role` 和 `provider`。旧队列可续跑，下次保存时去掉历史金额字段。旧流水、CLI 原始日志保持原样。

## Claude Code 项目接入（默认 init）

在项目根执行 `autoloop init`，生成配置与项目绑定，默认 Claude 配置使用 `mcp_allow: []`。只为需要的角色列出服务名。选择 Codex 时沿用其本机 MCP 配置。显式传入 `--project-agents` 才会为已识别技术栈的 Claude 项目在 `.autoloop/agents/` 生成供项目装配的角色模板。已有文件保留。

新会话只读取公共规则和当前职责，审阅不注入历史经验。自定义规则没有角色分段时全文保留。标准 CLI 直接接收参数，`extra_args` 每个元素表示一个参数，无需添加 Shell 引号。项目验收命令仍通过所选 Shell 运行。Windows 原生程序优先，批处理垫片无法表示复杂参数时需改用原生程序。

## 配置（autoloop.json）

旧项目首次使用时由模型先迁移。确认无运行锁或活动驱动，按工作树搬迁配置、绑定和状态，原样保留 STOP、队列、日志与预算，更新所有路径和脚本。用 validate 和 status 核对后等待启动授权。禁止用 init 另建队列绕过旧状态。

默认读取 `.autoloop/config/autoloop.json`，显式 `-c` 也只接受 `.autoloop/config/*.json`。新项目初始化时写入 `.autoloop/.gitignore` 忽略整个目录。配置包含 workdir、绑定文件、shell、模型调用参数、机器守护、上限。状态与日志都在 `workdir` 下：`queue.json` 队列、`journal.jsonl` 流水、`logs/` 每次尝试一个日志、`RUN.lock` 锁、`STOP` 停止请求。位于 `.autoloop/config/` 的配置以项目根解析相对路径并执行命令；`autoloop validate` 一条命令核完配置、shell、agent 命令、workdir、绑定文件。

```json
{
  "workdir": ".autoloop/state",
  "binding": ".autoloop/state/binding.md",
  "shell": "/bin/bash",
  "min_window": 0,
  "max_attempts": 200,
  "max_retries": 3,
  "verify_timeout_sec": 300,
  "lessons_file": ".autoloop/state/lessons.md",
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
- **通知与定期报告**（`notify` / `report_minutes`）：驱动器在 cell-done / cell-red / stopped / retro / report / binary-swapped 事件点把一行 JSON（事件、格号、Token 用量、改动摘要、面板）从 stdin 交给配置的命令——自定义通知命令和内置 PushPlus 可同时配置。通知失败写入流水和驱动日志，裁决请求另经 stderr 返回。
- **verify 闸门墙钟**（`verify_timeout_sec`）：验证命令的硬上限（秒，缺省 300）；超时是格子红，红因记 `verify timeout (limit X)` 与退出码红区分。
- **agent 角色注册表与模型分层**（`agents`）：内置角色 `worker`（执行缺省）/ `planner`（补格/拆解/复盘缺省）各配一个 `model` 即完成分层——同一后端内，格子 `model` > 验收重试 `retry_model` > 角色 `model` > `agent.model`。让贵的模型动任务结构，便宜的模型干执行。另可按项目自定义任意角色，每个角色是 `agent` 段的稀疏覆盖（模型、轮数、工具、墙钟预算……）外加 `rules_file` 专用纪律册；格子用 `queue add --agent <角色>` 指定。例：`coder` 配强模型全工具、`docs` 配中档模型+文风纪律册、`infra` 配低轮数。未知角色发车前当场拒。
- **拆解格**：`queue add --decompose` 给大任务打标记——轮到执行前驱动器先派拆解会话，把大格拆成带各自验证命令的子格（`<原id>-pN`），「不值得拆」也是合法结论。每格至多拆一次。
- 格边界重新核对执行约定，变更后暂停等待用户确认。报告频率和 progress 展示项可热改。

## 故障处理

- `NEEDS-ATTENTION.md`：停机原因与现场，先读它。修好后重新 `run`——新一次 run 自动清掉它和残留的 `STOP`。
- 格子 `blocked`：队首 blocked 会停机等人；处理完（改回 pending 或删格）再 `run`，不会跳过它去跑后面的格。
- `GIVEUP-<格id>.md`：短会话放弃通道的产物；复位重跑时驱动器自动清掉旧文件。
- 观测：`status` 看队列、锁与 Token 用量；`workdir/logs/` 有每格 live log 与每次尝试的归档；`journal.jsonl` 是逐次流水。
