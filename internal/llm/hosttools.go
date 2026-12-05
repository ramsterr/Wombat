package llm

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const hostToolServerName = "wombat"

// hostToolServer exposes Wombat's tools to the Claude Code CLI over a loopback
// streamable-HTTP MCP endpoint. Claude Code's own tools are disabled, so every
// file, shell, and MCP action still runs through the Wombat tool that owns the
// permission check, checkpoint, and output redaction.
type hostToolServer struct {
	url    string
	token  string
	http   *http.Server
	ln     net.Listener
	cancel context.CancelFunc
}

// startHostToolServer starts the MCP endpoint and returns once it is bound.
// The caller must Close it after the CLI exits.
func startHostToolServer(ctx context.Context, tools []Tool, exec func(context.Context, string, json.RawMessage) (string, error)) (*hostToolServer, error) {
	if exec == nil {
		return nil, fmt.Errorf("host tool server: no tool executor")
	}
	token, err := randomToken()
	if err != nil {
		return nil, err
	}

	srv := sdk.NewServer(&sdk.Implementation{Name: hostToolServerName, Version: UserAgent}, nil)
	seen := map[string]bool{}
	var execMu sync.Mutex
	for _, t := range tools {
		if t.Name == "" || seen[t.Name] {
			continue
		}
		seen[t.Name] = true
		schema := t.Schema
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		name := t.Name
		srv.AddTool(&sdk.Tool{
			Name:        name,
			Description: t.Description,
			InputSchema: schema,
		}, func(ctx context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			args := json.RawMessage(`{}`)
			if req != nil && req.Params != nil && len(req.Params.Arguments) > 0 {
				args = req.Params.Arguments
			}
			// Wombat's tools are not all safe to run concurrently through a
			// shared Env. Claude Code may issue parallel MCP calls, so one
			// tool at a time keeps the workspace consistent.
			execMu.Lock()
			out, err := exec(ctx, name, args)
			execMu.Unlock()
			if err != nil {
				return &sdk.CallToolResult{
					IsError: true,
					Content: []sdk.Content{&sdk.TextContent{Text: "error: " + err.Error()}},
				}, nil
			}
			return &sdk.CallToolResult{
				Content: []sdk.Content{&sdk.TextContent{Text: out}},
			}, nil
		})
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("host tool server: %w", err)
	}
	handler := sdk.NewStreamableHTTPHandler(
		func(*http.Request) *sdk.Server { return srv },
		&sdk.StreamableHTTPOptions{JSONResponse: true},
	)
	mux := http.NewServeMux()
	mux.Handle("/mcp/"+token, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))

	runCtx, cancel := context.WithCancel(ctx)
	httpSrv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	s := &hostToolServer{
		url:    "http://" + ln.Addr().String() + "/mcp/" + token,
		token:  token,
		http:   httpSrv,
		ln:     ln,
		cancel: cancel,
	}
	go func() { _ = httpSrv.Serve(ln) }()
	go func() {
		<-runCtx.Done()
		s.Close()
	}()
	return s, nil
}

// configJSON builds the MCP config. The caller writes it to a 0600 temp file
// for --mcp-config so the bearer token never appears in the process list;
// --strict-mcp-config on the CLI keeps every other MCP server out of the run.
func (s *hostToolServer) configJSON() string {
	cfg := map[string]any{
		"mcpServers": map[string]any{
			hostToolServerName: map[string]any{
				"type": "http",
				"url":  s.url,
				"headers": map[string]string{
					"Authorization": "Bearer " + s.token,
				},
			},
		},
	}
	raw, _ := json.Marshal(cfg)
	return string(raw)
}

func (s *hostToolServer) Close() {
	if s == nil {
		return
	}
	if s.cancel != nil {
		s.cancel()
	}
	if s.http != nil {
		_ = s.http.Close()
	}
	if s.ln != nil {
		_ = s.ln.Close()
	}
}

func randomToken() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("host tool server: %w", err)
	}
	return hex.EncodeToString(buf[:]), nil
}

// hostToolNames is the allowlist the CLI is given. Claude Code names MCP tools
// mcp__<server>__<tool>.
func hostToolNames(tools []Tool) []string {
	out := make([]string, 0, len(tools))
	seen := map[string]bool{}
	for _, t := range tools {
		if t.Name == "" {
			continue
		}
		name := "mcp__" + hostToolServerName + "__" + t.Name
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}
