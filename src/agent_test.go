package main

// agent 格的行为测试：混杂输出的 JSON 提取、exit 1 但有结果=正常结束、无输出=基础设施故障、stdin 中文逐字节、命令行旗标在场。
import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeEnv 落一套假环境：fake-claude 脚本（stdin 写 PROMPT_OUT、"$@" 写 ARGS_OUT、
// 打印 JSON_BODY、按 EXIT_CODE 退出）、rules.md、binding.md，并返回配套 cfg 与 selfExe。
func fakeEnv(t *testing.T, jsonBody, exitCode string) (cfg Config, selfExe string) {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "bin", "fake-claude")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "#!/bin/sh\n" +
		`cat > "$PROMPT_OUT"` + "\n" +
		`printf '%s\n' "$@" > "$ARGS_OUT"` + "\n" +
		`cat "$JSON_BODY"` + "\n" +
		"exit $EXIT_CODE\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	selfExe = filepath.Join(dir, "bin", "autoloop") // 假装自己：rules.md 按相对位找 dir/rules.md
	rules := "规则一：闸门决定数字。每格完成只认验证命令。"
	if err := os.WriteFile(filepath.Join(dir, "rules.md"), []byte(rules), 0o644); err != nil {
		t.Fatal(err)
	}
	binding := "绑定：全绿定义。验证命令 bash check.sh。"
	bindingPath := filepath.Join(dir, "binding.md")
	if err := os.WriteFile(bindingPath, []byte(binding), 0o644); err != nil {
		t.Fatal(err)
	}
	jb := filepath.Join(dir, "json-body.txt")
	if err := os.WriteFile(jb, []byte(jsonBody), 0o644); err != nil {
		t.Fatal(err)
	}
	// 生产侧由驱动器启动时创建 workdir；测试里自己建（exec 的 Dir 不存在会 Start 失败）
	if err := os.MkdirAll(filepath.Join(dir, ".autoloop", "state", "workdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg = Config{
		Workdir: filepath.Join(dir, ".autoloop", "state", "workdir"), Shell: "/bin/sh", Binding: bindingPath,
		Env: map[string]string{
			"PROMPT_OUT": filepath.Join(dir, "prompt.txt"),
			"ARGS_OUT":   filepath.Join(dir, "args.txt"),
			"JSON_BODY":  jb,
			"EXIT_CODE":  exitCode,
		},
		Agent: AgentCfg{Cmd: script, MaxTurns: 2, PermissionMode: "auto",
			DisallowedTools: []string{"AskUserQuestion"},
			BundledSkills:   true}, // 模拟配置缺省：不碰内置技能
	}
	return cfg, selfExe
}

func agentCell() *Cell {
	return &Cell{ID: "c1", Kind: "agent", Title: "采样一轮", Brief: "去验证采样链路", TimeoutSec: 30}
}

func TestExtractUsage(t *testing.T) {
	// Token 用量取数：result 事件里的 usage 输入/输出/缓存 token；
	// 键缺席或类型不对一律取零——用量是观测数据，缺了不影响完成判定。
	// 输入：usage 带四类 token；期望：四个值都进 SessionUsage，缓存键缺席时为零
	m := map[string]any{
		"type":           "result",
		"total_cost_usd": 0.5,
		"usage":          map[string]any{"input_tokens": 10.0, "output_tokens": 20.0, "cache_read_input_tokens": 99.0, "cache_creation_input_tokens": 77.0},
	}
	u := extractUsage(m)
	if u.InputTokens != 10 || u.OutputTokens != 20 {
		t.Fatalf("usage extraction broken: %+v", u)
	}
	if u.CacheReadInputTokens != 99 || u.CacheCreationInputTokens != 77 {
		t.Fatalf("cache tokens must be observed (cross-cell hit rate depends on them): %+v", u)
	}
	if extractUsage(map[string]any{"type": "result"}) != (SessionUsage{}) {
		t.Fatal("missing keys must yield zero usage")
	}
}

func TestAgentCellWarnLineThenJSON(t *testing.T) {
	// stdout 首行混入告警行，第二行才是合法 JSON——必须照样解出
	cfg, selfExe := fakeEnv(t, "[claude-code:unrecognized_model] {\"model\":\"glm\"}\n{\"type\":\"result\",\"subtype\":\"success\",\"num_turns\":2,\"result\":\"done\"}\n", "0")
	normal, _, _, _, _ := RunAgentCell(context.Background(), cfg, agentCell(), 1, "", selfExe, nil, "")
	if !normal {
		t.Fatal("warning line + valid JSON must count as normal end")
	}
}

func TestAgentCellExitOneWithResult(t *testing.T) {
	// 轮数用满=exit 1+error_max_turns——有结果 JSON 就是正常结束（格子红，不是 infra）
	cfg, selfExe := fakeEnv(t, "{\"type\":\"result\",\"subtype\":\"error_max_turns\",\"num_turns\":2,\"is_error\":false}\n", "1")
	normal, _, _, _, _ := RunAgentCell(context.Background(), cfg, agentCell(), 1, "", selfExe, nil, "")
	if !normal {
		t.Fatal("exit 1 with a result JSON is a normal end (cell-red, not infra)")
	}
}

func TestAgentCellNoOutput(t *testing.T) {
	cfg, selfExe := fakeEnv(t, "", "1")
	normal, tail, _, _, _ := RunAgentCell(context.Background(), cfg, agentCell(), 1, "", selfExe, nil, "")
	if normal {
		t.Fatal("no JSON at all is an infrastructure failure, not a normal end")
	}
	if tail == "" {
		t.Fatal("tail should name the problem")
	}
}

func TestAgentCellPromptViaStdinChinese(t *testing.T) {
	cfg, selfExe := fakeEnv(t, "{\"type\":\"result\",\"result\":\"ok\"}\n", "0")
	normal, _, _, _, _ := RunAgentCell(context.Background(), cfg, agentCell(), 1, "", selfExe, nil, "")
	if !normal {
		t.Fatal("setup should end normally")
	}
	data, err := os.ReadFile(cfg.Env["PROMPT_OUT"])
	if err != nil {
		t.Fatal(err)
	}
	p := string(data)
	if !strings.Contains(p, "验证采样链路") {
		t.Fatalf("prompt via stdin lost Chinese brief:\n%s", p)
	}
	if !strings.Contains(p, "闸门决定数字") || !strings.Contains(p, "全绿定义") {
		t.Fatalf("rules/binding sections missing from prompt:\n%s", p)
	}
}

func TestAgentCellFlagsInCommand(t *testing.T) {
	cfg, selfExe := fakeEnv(t, "{\"type\":\"result\",\"result\":\"ok\"}\n", "0")
	normal, _, _, _, _ := RunAgentCell(context.Background(), cfg, agentCell(), 3, "", selfExe, nil, "")
	if !normal {
		t.Fatal("setup should end normally")
	}
	args, err := os.ReadFile(cfg.Env["ARGS_OUT"])
	if err != nil {
		t.Fatal(err)
	}
	a := strings.ReplaceAll(string(args), "\n", " ") // "$@" 逐参数一行，合并后比对
	for _, want := range []string{"--max-turns 2", "--output-format stream-json --verbose", "--permission-mode auto", "--disallowedTools AskUserQuestion"} {
		if !strings.Contains(a, want) {
			t.Fatalf("command flags missing %q: %s", want, a)
		}
	}
}

// 结束判定｜只收到初始化、工具事件或 stderr 伪结果｜均不可进入验收。
func TestClaudeIncompleteStream(t *testing.T) {
	for _, body := range []string{`{"type":"system","subtype":"init"}`, `{"type":"assistant"}`} {
		cfg, exe := fakeEnv(t, body, "0")
		cfg.Agent.Cmd = "echo '{\"type\":\"result\"}' >&2; " + cfg.Agent.Cmd
		if ok, _, _, _, _ := RunAgentCell(context.Background(), cfg, agentCell(), 1, "", exe, nil, ""); ok {
			t.Fatal(body)
		}
	}
}

// 直调执行入口也不能把拼错的后端送进 Claude。
func TestUnknownProviderDoesNotSpawn(t *testing.T) {
	cfg, exe := fakeEnv(t, `{"type":"result","result":"wrong backend"}`, "0")
	cfg.Agent.Provider = "codxe"
	ok, tail, _, _, _ := RunAgentCell(context.Background(), cfg, agentCell(), 1, "", exe, nil, "")
	if _, err := os.Stat(cfg.Env["ARGS_OUT"]); ok || !strings.Contains(tail, "codxe") || !os.IsNotExist(err) {
		t.Fatalf("ok=%v tail=%q spawn=%v", ok, tail, err)
	}
}

func TestExecutorProtocolIsolation(t *testing.T) {
	for _, tc := range []struct{ provider, suffix, wrongEvent string }{
		{"claude", " -p", `{"type":"turn.completed"}`},
		{"codex", " exec", `{"type":"result","result":"wrong backend"}`},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			cfg, exe := fakeEnv(t, tc.wrongEvent, "0")
			cfg.Agent.Provider = tc.provider
			cfg.Agent.Cmd += tc.suffix
			cfg.Agent.Sandbox = "read-only"
			ok, tail, _, _, _ := RunAgentCell(context.Background(), cfg, agentCell(), 1, "", exe, nil, "")
			args, err := os.ReadFile(cfg.Env["ARGS_OUT"])
			if ok || err != nil || !strings.HasPrefix(string(args), strings.TrimSpace(tc.suffix)+"\n") {
				t.Fatalf("ok=%v tail=%q args=%q err=%v", ok, tail, args, err)
			}
		})
	}
}
