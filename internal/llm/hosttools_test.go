package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type bearerTransport struct {
	token string
}

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func TestHostToolServerListsAndCallsTools(t *testing.T) {
	var gotName string
	var gotArgs json.RawMessage
	server, err := startHostToolServer(context.Background(), []Tool{
		{
			Name:        "bash",
			Description: "run a command",
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command": map[string]any{"type": "string"},
				},
			},
		},
	}, func(ctx context.Context, name string, args json.RawMessage) (string, error) {
		gotName = name
		gotArgs = append(json.RawMessage(nil), args...)
		return "ran it", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), &sdk.StreamableClientTransport{
		Endpoint:             server.url,
		HTTPClient:           &http.Client{Transport: bearerTransport{token: server.token}},
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != 1 || tools.Tools[0].Name != "bash" {
		t.Fatalf("tools = %+v", tools.Tools)
	}

	res, err := session.CallTool(context.Background(), &sdk.CallToolParams{
		Name:      "bash",
		Arguments: map[string]any{"command": "echo hi"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("tool call reported an error: %+v", res.Content)
	}
	if len(res.Content) == 0 {
		t.Fatal("empty tool result")
	}
	if text := res.Content[0].(*sdk.TextContent).Text; text != "ran it" {
		t.Fatalf("result = %q", text)
	}
	if gotName != "bash" {
		t.Fatalf("executor name = %q", gotName)
	}
	if !strings.Contains(string(gotArgs), `"echo hi"`) {
		t.Fatalf("executor args = %s", gotArgs)
	}
}

func TestHostToolServerRequiresToken(t *testing.T) {
	server, err := startHostToolServer(context.Background(), []Tool{{Name: "bash"}}, func(context.Context, string, json.RawMessage) (string, error) {
		return "ok", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	resp, err := http.Post(server.url, "application/json", strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
}

func TestHostToolServerReportsToolErrorsAsContent(t *testing.T) {
	server, err := startHostToolServer(context.Background(), []Tool{{Name: "bash"}}, func(context.Context, string, json.RawMessage) (string, error) {
		return "", context.DeadlineExceeded
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), &sdk.StreamableClientTransport{
		Endpoint:             server.url,
		HTTPClient:           &http.Client{Transport: bearerTransport{token: server.token}},
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	res, err := session.CallTool(context.Background(), &sdk.CallToolParams{Name: "bash", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("tool error should be reported in the result, not as a protocol error")
	}
	if len(res.Content) == 0 || !strings.Contains(res.Content[0].(*sdk.TextContent).Text, "deadline exceeded") {
		t.Fatalf("content = %+v", res.Content)
	}
}

func TestHostToolServerConfigJSON(t *testing.T) {
	server, err := startHostToolServer(context.Background(), nil, func(context.Context, string, json.RawMessage) (string, error) {
		return "", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	cfg := server.configJSON()
	for _, want := range []string{`"type":"http"`, `"Authorization":"Bearer `, `"url":"http://127.0.0.1:`} {
		if !strings.Contains(cfg, want) {
			t.Fatalf("config missing %q:\n%s", want, cfg)
		}
	}
}

func TestHostToolNames(t *testing.T) {
	names := hostToolNames([]Tool{{Name: "bash"}, {Name: "edit"}, {Name: "bash"}, {Name: ""}})
	want := "mcp__wombat__bash,mcp__wombat__edit"
	if got := strings.Join(names, ","); got != want {
		t.Fatalf("names = %q, want %q", got, want)
	}
}

func TestWriteHostToolConfigIsOwnerOnly(t *testing.T) {
	const content = `{"mcpServers":{"wombat":{"type":"http","url":"http://127.0.0.1:1/mcp/token","headers":{"Authorization":"Bearer token"}}}}`
	path, err := writeHostToolConfig(content)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("mode = %o, want 600", got)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != content {
		t.Fatalf("content = %s", data)
	}
}
