package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/ramsterr/Wombat/internal/llm"
	"github.com/ramsterr/Wombat/internal/tools"
)

type fakeVerifyTool struct {
	name    string
	calls   int
	fail    bool
	content string
}

func (t *fakeVerifyTool) Name() string        { return t.name }
func (t *fakeVerifyTool) Class() string       { return "verify" }
func (t *fakeVerifyTool) Description() string { return "fake verification" }
func (t *fakeVerifyTool) Schema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (t *fakeVerifyTool) Run(context.Context, json.RawMessage, *tools.Env) (string, error) {
	t.calls++
	if t.fail {
		return "", fmt.Errorf("1 check failed")
	}
	if t.content != "" {
		return t.content, nil
	}
	return "all checks passed", nil
}

type verifyLoopProvider struct {
	tool  string
	steps int
	calls int
}

func (p *verifyLoopProvider) Name() string { return "verify-loop" }
func (p *verifyLoopProvider) ListModels(context.Context) ([]string, error) {
	return []string{"verify-loop"}, nil
}
func (p *verifyLoopProvider) Chat(_ context.Context, _ llm.Request, _ func(string)) (*llm.Result, error) {
	p.calls++
	if p.calls > p.steps {
		return &llm.Result{Content: "done"}, nil
	}
	return &llm.Result{ToolCalls: []llm.ToolCall{{
		ID: fmt.Sprintf("v%d", p.calls), Name: p.tool, Arguments: `{}`,
	}}}, nil
}

type verifyThenWriteProvider struct {
	verify string
	calls  int
}

func (p *verifyThenWriteProvider) Name() string { return "verify-write" }
func (p *verifyThenWriteProvider) ListModels(context.Context) ([]string, error) {
	return []string{"verify-write"}, nil
}
func (p *verifyThenWriteProvider) Chat(_ context.Context, _ llm.Request, _ func(string)) (*llm.Result, error) {
	p.calls++
	switch p.calls {
	case 1, 3:
		return &llm.Result{ToolCalls: []llm.ToolCall{{ID: fmt.Sprintf("v%d", p.calls), Name: p.verify, Arguments: `{}`}}}, nil
	case 2:
		return &llm.Result{ToolCalls: []llm.ToolCall{{
			ID: "w1", Name: "write", Arguments: `{"path":"changed.txt","content":"changed"}`,
		}}}, nil
	default:
		return &llm.Result{Content: "done"}, nil
	}
}

func verificationResult(t *testing.T, a *Agent, needle string) bool {
	t.Helper()
	for _, m := range a.Sess.Messages {
		if m.Role == "tool" && strings.Contains(m.Content, needle) {
			return true
		}
	}
	return false
}

func TestVerificationPassBlocksRepeat(t *testing.T) {
	a, _, _, _, _ := newTestAgent(t, true)
	verify := &fakeVerifyTool{name: "verify"}
	a.Tools = append([]tools.Tool{verify}, a.Tools...)
	a.Provider = &verifyLoopProvider{tool: "verify", steps: 5}
	a.MaxVerifyCalls = 2
	if err := a.Run(context.Background(), "verify it"); err != nil {
		t.Fatal(err)
	}
	if verify.calls != 1 {
		t.Fatalf("verify ran %d times after a pass, want 1", verify.calls)
	}
	if !verificationResult(t, a, "already passed") {
		t.Fatal("the blocked verification message should be in the session")
	}
}

func TestVerificationBudgetAfterFailures(t *testing.T) {
	a, _, _, _, _ := newTestAgent(t, true)
	verify := &fakeVerifyTool{name: "verify", fail: true}
	a.Tools = append([]tools.Tool{verify}, a.Tools...)
	a.Provider = &verifyLoopProvider{tool: "verify", steps: 5}
	a.MaxVerifyCalls = 2
	if err := a.Run(context.Background(), "verify it"); err != nil {
		t.Fatal(err)
	}
	if verify.calls != 2 {
		t.Fatalf("verify ran %d times, want 2", verify.calls)
	}
	if !verificationResult(t, a, "budget exhausted") {
		t.Fatal("the exhausted verification message should be in the session")
	}
}

func TestVerificationResetsAfterChange(t *testing.T) {
	a, _, _, _, _ := newTestAgent(t, true)
	verify := &fakeVerifyTool{name: "verify"}
	a.Tools = append([]tools.Tool{verify}, a.Tools...)
	a.Provider = &verifyThenWriteProvider{verify: "verify"}
	a.MaxVerifyCalls = 2
	if err := a.Run(context.Background(), "verify, change, verify"); err != nil {
		t.Fatal(err)
	}
	if verify.calls != 2 {
		t.Fatalf("verify ran %d times, want one before and one after the write", verify.calls)
	}
}

func TestRunChecksPassBlocksRepeat(t *testing.T) {
	a, _, _, _, _ := newTestAgent(t, true)
	checks := &fakeVerifyTool{name: "run_checks", content: `{"passed":true}`}
	a.Tools = append(a.Tools, checks)
	a.Provider = &verifyLoopProvider{tool: "run_checks", steps: 5}
	a.MaxVerifyCalls = 2
	if err := a.Run(context.Background(), "check it"); err != nil {
		t.Fatal(err)
	}
	if checks.calls != 1 {
		t.Fatalf("run_checks ran %d times after a pass, want 1", checks.calls)
	}
	if !verificationResult(t, a, "already passed") {
		t.Fatal("the blocked verification message should be in the session")
	}
}

type fakeReadTool struct {
	calls int
}

func (t *fakeReadTool) Name() string        { return "read" }
func (t *fakeReadTool) Class() string       { return "read" }
func (t *fakeReadTool) Description() string { return "fake read" }
func (t *fakeReadTool) Schema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (t *fakeReadTool) Run(context.Context, json.RawMessage, *tools.Env) (string, error) {
	t.calls++
	return "ok", nil
}

type inspectLoopProvider struct {
	steps int
	calls int
}

func (p *inspectLoopProvider) Name() string { return "inspect-loop" }
func (p *inspectLoopProvider) ListModels(context.Context) ([]string, error) {
	return []string{"inspect-loop"}, nil
}
func (p *inspectLoopProvider) Chat(_ context.Context, _ llm.Request, _ func(string)) (*llm.Result, error) {
	p.calls++
	if p.calls > p.steps {
		return &llm.Result{Content: "done"}, nil
	}
	if p.calls == 1 {
		return &llm.Result{ToolCalls: []llm.ToolCall{{
			ID: "w1", Name: "write", Arguments: `{"path":"out.mp4","content":"x"}`,
		}}}, nil
	}
	return &llm.Result{ToolCalls: []llm.ToolCall{{
		ID: fmt.Sprintf("r%d", p.calls), Name: "read", Arguments: fmt.Sprintf(`{"path":"out.mp4","offset":%d}`, p.calls),
	}}}, nil
}

func TestInspectionBudgetStopsRepeatedReads(t *testing.T) {
	a, _, _, _, _ := newTestAgent(t, true)
	read := &fakeReadTool{}
	a.Tools = append([]tools.Tool{read}, a.Tools...)
	a.Provider = &inspectLoopProvider{steps: 12}
	a.MaxSteps = 20
	a.MaxInspectCalls = 3
	if err := a.Run(context.Background(), "inspect it"); err != nil {
		t.Fatal(err)
	}
	if read.calls != 3 {
		t.Fatalf("read ran %d times, want 3", read.calls)
	}
	if !verificationResult(t, a, "inspected 3 times") {
		t.Fatal("the blocked inspection message should be in the session")
	}
}
