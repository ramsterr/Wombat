package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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
