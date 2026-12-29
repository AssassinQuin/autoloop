package main

// 提示词组装的行为测试：三段顺序、前缀稳定、lastFail 缺席不提上次失败。
import (
	"strings"
	"testing"
)

var (
	testRules   = "RULES-CONTENT"
	testBinding = "BINDING-CONTENT"
)

func TestBuildPromptThreeSections(t *testing.T) {
	cell := &Cell{ID: "c9", Kind: "agent", Title: "采样", Brief: "去采样", Verify: "bash check.sh"}
	p := BuildPrompt(testRules, testBinding, "", cell, 2, "上次 verify exit=7", "/abs/autoloop", "/w/GIVEUP-c9.md", "")
	parts := strings.SplitN(p, "\n\n", 3)
	if len(parts) != 3 {
		t.Fatalf("want 3 sections joined by blank line, got %d", len(parts))
	}
	if parts[0] != testRules || parts[1] != testBinding {
		t.Fatalf("first two sections must be rules then binding verbatim: %q / %q", parts[0], parts[1])
	}
	task := parts[2]
	for _, want := range []string{"c9", "采样", "去采样", "bash check.sh", "2", "上次 verify exit=7", "/abs/autoloop", "/w/GIVEUP-c9.md"} {
		if !strings.Contains(task, want) {
			t.Fatalf("task section missing %q:\n%s", want, task)
		}
	}
}

func TestPromptPrefixStable(t *testing.T) {
	a := PromptPrefix(testRules, testBinding)
	b := PromptPrefix(testRules, testBinding)
	if a != b {
		t.Fatal("prefix must be byte-identical across calls")
	}
	if a != testRules+"\n\n"+testBinding {
		t.Fatalf("prefix should be rules+blank+binding, got %q", a)
	}
}

func TestBuildPromptRetryNote(t *testing.T) {
	// 重试格要带幂等提醒：上一轮可能留下半截产物，先核对现状再动手
	cell := &Cell{ID: "c1", Kind: "agent", Title: "t", Brief: "b", Verify: "v"}
	retry := BuildPrompt(testRules, testBinding, "", cell, 2, "", "/abs/autoloop", "/w/GIVEUP-c1.md", "")
	if !strings.Contains(retry, "半截") || !strings.Contains(retry, "核对现状") {
		t.Fatalf("retry prompt must carry the idempotency note:\n%s", retry)
	}
	first := BuildPrompt(testRules, testBinding, "", cell, 1, "", "/abs/autoloop", "/w/GIVEUP-c1.md", "")
	if strings.Contains(first, "半截") {
		t.Fatalf("first attempt must not carry the retry note:\n%s", first)
	}
}

func TestBuildPromptNoLastFail(t *testing.T) {
	cell := &Cell{ID: "c1", Kind: "agent", Title: "t", Brief: "b"}
	p := BuildPrompt(testRules, testBinding, "", cell, 1, "", "/abs/autoloop", "/w/GIVEUP-c1.md", "")
	if strings.Contains(p, "上次失败") {
		t.Fatalf("no lastFail: prompt must not mention 上次失败:\n%s", p)
	}
}
