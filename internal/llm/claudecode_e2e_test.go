package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ramsterr/Wombat/internal/config"
)

// TestClaudeCodeEndToEndHostTool drives the real claude binary against a mock
// Anthropic API. It is the integration test for the bridge: the mock makes the
// model request mcp__wombat__bash, Claude Code calls the loopback MCP server,
// the executor runs, and the tool result goes back to the mock.
func TestClaudeCodeEndToEndHostTool(t *testing.T) {
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("claude binary not installed")
	}
	help, _ := exec.Command("claude", "--help").Output()
	if !strings.Contains(string(help), "--mcp-config") || !strings.Contains(string(help), "--tools") {
		t.Skip("claude binary is too old for the host-tools flags")
	}

	var calls atomic.Int64
	var mu sync.Mutex
	var bodies []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(r.URL.Path, "/v1/messages") {
			http.NotFound(w, r)
			return
		}
		n := calls.Add(1)
		mu.Lock()
		bodies = append(bodies, string(body))
		mu.Unlock()
		t.Logf("mock API request %d: %s", n, body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		write := func(event, data string) {
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
			if flusher != nil {
				flusher.Flush()
			}
		}
		write("message_start", `{"type":"message_start","message":{"id":"msg_mock","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":0}}}`)
		if n == 1 {
			write("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_1","name":"mcp__wombat__bash","input":{}}}`)
			write("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"command\":\"echo hi\"}"}}`)
			write("content_block_stop", `{"type":"content_block_stop","index":0}`)
			write("message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":10}}`)
		} else {
			write("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)
			write("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"done"}}`)
			write("content_block_stop", `{"type":"content_block_stop","index":0}`)
			write("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":3}}`)
		}
		write("message_stop", `{"type":"message_stop"}`)
	}))
	defer api.Close()

	// Make the CLI use the mock API instead of the real account.
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-mock")
	t.Setenv("ANTHROPIC_BASE_URL", api.URL)
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "")
	t.Setenv("CLAUDE_CODE_USE_BEDROCK", "")
	t.Setenv("CLAUDE_CODE_USE_VERTEX", "")
	t.Setenv("CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "1")
	t.Setenv("CLAUDE_CODE_DISABLE_AUTO_MEMORY", "1")
	t.Setenv("CLAUDE_CODE_DISABLE_CLAUDE_MDS", "1")
	t.Setenv("DISABLE_TELEMETRY", "1")

	p := newClaudeCode("claude-code", &config.Provider{Command: "claude"})
	var gotName, gotArgs string
	res, err := p.Chat(context.Background(), Request{
		Model:    "claude-sonnet-4-5",
		System:   "You are under test.",
		Cwd:      t.TempDir(),
		Messages: []Message{{Role: "user", Content: "run echo hi"}},
		Tools: []Tool{{
			Name:        "bash",
			Description: "run a shell command",
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command": map[string]any{"type": "string"},
				},
				"required": []string{"command"},
			},
		}},
		ToolExecutor: func(ctx context.Context, name string, args json.RawMessage) (string, error) {
			gotName, gotArgs = name, string(args)
			return "executed!", nil
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if gotName != "bash" {
		t.Fatalf("executor was not called; name = %q args = %q", gotName, gotArgs)
	}
	if !strings.Contains(gotArgs, "echo hi") {
		t.Fatalf("executor args = %q", gotArgs)
	}
	if strings.TrimSpace(res.Content) != "done" {
		t.Fatalf("content = %q", res.Content)
	}
	if calls.Load() < 2 {
		t.Fatalf("mock API calls = %d, want at least 2 (tool call + final)", calls.Load())
	}
	mu.Lock()
	first, second := bodies[0], bodies[1]
	mu.Unlock()
	if !strings.Contains(first, `"name":"mcp__wombat__bash"`) {
		t.Fatal("the first request should advertise the host tool as an MCP tool")
	}
	if strings.Contains(first, "persistent, file-based memory") {
		t.Fatal("auto memory should be disabled for a Wombat run")
	}
	if !strings.Contains(second, `"tool_result"`) || !strings.Contains(second, "executed!") {
		t.Fatal("the second request should carry the host tool result")
	}
}
