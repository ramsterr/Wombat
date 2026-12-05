package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ramsterr/Wombat/internal/llm"
)

type hostToolProvider struct {
	out   string
	calls int
}

func (p *hostToolProvider) Name() string { return "host-tools" }

func (p *hostToolProvider) ListModels(context.Context) ([]string, error) {
	return []string{"host-tools"}, nil
}

func (p *hostToolProvider) Chat(ctx context.Context, req llm.Request, _ func(string)) (*llm.Result, error) {
	if req.ToolExecutor == nil {
		return nil, fmt.Errorf("request has no tool executor")
	}
	p.calls++
	p.out, _ = req.ToolExecutor(ctx, "write", json.RawMessage(`{"path":"host.txt","content":"from claude"}`))
	return &llm.Result{Content: "done"}, nil
}

func TestHostToolExecutorRunsWithPermissions(t *testing.T) {
	a, _, workdir, _, _ := newTestAgent(t, true)
	prov := &hostToolProvider{}
	a.Provider = prov
	if err := a.Run(context.Background(), "write the file"); err != nil {
		t.Fatal(err)
	}
	if prov.calls != 1 {
		t.Fatalf("provider calls = %d", prov.calls)
	}
	data, err := os.ReadFile(filepath.Join(workdir, "host.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "from claude" {
		t.Fatalf("file = %q", data)
	}
}

func TestHostToolExecutorHonorsDenial(t *testing.T) {
	a, _, workdir, _, _ := newTestAgent(t, false)
	prov := &hostToolProvider{}
	a.Provider = prov
	if err := a.Run(context.Background(), "write the file"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(workdir, "host.txt")); err == nil {
		t.Fatal("a denied host tool must not write")
	}
	if prov.out == "" {
		t.Fatal("the provider should receive the denial text")
	}
}

func TestHostToolExecutorRecordsSession(t *testing.T) {
	a, _, _, _, _ := newTestAgent(t, true)
	a.Provider = &hostToolProvider{}
	if err := a.Run(context.Background(), "write the file"); err != nil {
		t.Fatal(err)
	}

	msgs := a.Sess.Messages
	start := 0
	for start < len(msgs) && strings.HasPrefix(msgs[start].Content, "Today: ") {
		start++
	}
	msgs = msgs[start:]
	if len(msgs) != 4 {
		t.Fatalf("messages = %d, want user, tool call, tool result, final: %+v", len(msgs), msgs)
	}
	if msgs[0].Role != "user" {
		t.Fatalf("first message = %q", msgs[0].Role)
	}
	if msgs[1].Role != "assistant" || len(msgs[1].ToolCalls) != 1 || msgs[1].ToolCalls[0].Name != "write" {
		t.Fatalf("tool call message = %+v", msgs[1])
	}
	if msgs[2].Role != "tool" || msgs[2].ToolCallID != msgs[1].ToolCalls[0].ID || msgs[2].Content == "" {
		t.Fatalf("tool result message = %+v", msgs[2])
	}
	if msgs[3].Role != "assistant" || msgs[3].Content != "done" {
		t.Fatalf("final message = %+v", msgs[3])
	}
}

type repeatingHostToolProvider struct {
	results []string
}

func (p *repeatingHostToolProvider) Name() string { return "repeat-host-tools" }

func (p *repeatingHostToolProvider) ListModels(context.Context) ([]string, error) {
	return []string{"repeat-host-tools"}, nil
}

func (p *repeatingHostToolProvider) Chat(ctx context.Context, req llm.Request, _ func(string)) (*llm.Result, error) {
	for i := 0; i < 4; i++ {
		out, err := req.ToolExecutor(ctx, "bash", json.RawMessage(`{"command":"echo x >> count.txt"}`))
		if err != nil {
			return nil, err
		}
		p.results = append(p.results, out)
	}
	return &llm.Result{Content: "done"}, nil
}

func TestHostToolExecutorRepeatedCallGuard(t *testing.T) {
	a, _, workdir, _, _ := newTestAgent(t, true)
	prov := &repeatingHostToolProvider{}
	a.Provider = prov
	if err := a.Run(context.Background(), "run it"); err != nil {
		t.Fatal(err)
	}
	if len(prov.results) != 4 {
		t.Fatalf("results = %d", len(prov.results))
	}
	data, err := os.ReadFile(filepath.Join(workdir, "count.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if lines := len(strings.Split(strings.TrimSpace(string(data)), "\n")); lines != 3 {
		t.Fatalf("command ran %d times, want 3:\n%s", lines, data)
	}
	if !strings.Contains(prov.results[3], "same arguments") {
		t.Fatalf("fourth result should be blocked, got %q", prov.results[3])
	}
}
