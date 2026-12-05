package llm

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ramsterr/Wombat/internal/config"
)

// fakeClaude writes an executable shell script that stands in for the Claude
// Code CLI. The body runs with the prompt on stdin and any extra environment
// variables the test sets.
func fakeClaude(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake Claude Code binary is a POSIX shell script")
	}
	path := filepath.Join(t.TempDir(), "claude")
	script := "#!/bin/sh\n" + body
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestClaudeCodeStreamsTextAndUsage(t *testing.T) {
	bin := fakeClaude(t, `cat >/dev/null
cat <<'EOF'
{"type":"system","subtype":"init","session_id":"s1"}
{"type":"stream_event","event":{"type":"message_start","message":{"usage":{"input_tokens":10,"cache_read_input_tokens":2,"cache_creation_input_tokens":3,"output_tokens":0}}}}
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hello"}}}
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":" world"}}}
{"type":"stream_event","event":{"type":"message_delta","usage":{"output_tokens":7},"delta":{"stop_reason":"end_turn"}}}
{"type":"result","is_error":false,"result":"Hello world","stop_reason":"end_turn","usage":{"input_tokens":10,"cache_read_input_tokens":2,"cache_creation_input_tokens":3,"output_tokens":7}}
EOF
`)
	p := newClaudeCode("claude-code", &config.Provider{Command: bin})
	var deltas []string
	res, err := p.Chat(context.Background(), Request{
		Model:    "sonnet",
		Messages: []Message{{Role: "user", Content: "say hi"}},
	}, func(s string) { deltas = append(deltas, s) })
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "Hello world" {
		t.Fatalf("content = %q", res.Content)
	}
	if strings.Join(deltas, "") != "Hello world" {
		t.Fatalf("deltas = %v", deltas)
	}
	if res.Usage.In != 15 || res.Usage.Cached != 2 || res.Usage.Out != 7 {
		t.Fatalf("usage = %+v", res.Usage)
	}
	if res.StopReason != "end_turn" {
		t.Fatalf("stop = %q", res.StopReason)
	}
}

func TestClaudeCodeFallsBackToAssistantMessage(t *testing.T) {
	bin := fakeClaude(t, `cat >/dev/null
cat <<'EOF'
{"type":"assistant","message":{"content":[{"type":"text","text":"assistant only"}],"usage":{"input_tokens":4,"output_tokens":2}}}
{"type":"result","is_error":false,"result":"assistant only","usage":{"input_tokens":4,"output_tokens":2}}
EOF
`)
	p := newClaudeCode("claude-code", &config.Provider{Command: bin})
	res, err := p.Chat(context.Background(), Request{Messages: []Message{{Role: "user", Content: "hi"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "assistant only" {
		t.Fatalf("content = %q", res.Content)
	}
	if res.Usage.In != 4 || res.Usage.Out != 2 {
		t.Fatalf("usage = %+v", res.Usage)
	}
}

func TestClaudeCodePassesOptionsAndRendersTranscript(t *testing.T) {
	argsPath := filepath.Join(t.TempDir(), "args")
	promptPath := filepath.Join(t.TempDir(), "prompt")
	cwdPath := filepath.Join(t.TempDir(), "cwd")
	t.Setenv("FAKE_ARGS", argsPath)
	t.Setenv("FAKE_PROMPT", promptPath)
	t.Setenv("FAKE_CWD", cwdPath)
	bin := fakeClaude(t, `printf '%s\n' "$@" > "$FAKE_ARGS"
pwd > "$FAKE_CWD"
cat > "$FAKE_PROMPT"
cat <<'EOF'
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"done"}}}
{"type":"result","is_error":false,"result":"done"}
EOF
`)
	work := t.TempDir()
	p := newClaudeCode("claude-code", &config.Provider{Command: bin, PermissionMode: "acceptEdits"})
	_, err := p.Chat(context.Background(), Request{
		Model:  "opus",
		System: "SYSTEM RULES",
		Cwd:    work,
		Messages: []Message{
			{Role: "user", Content: "read it"},
			{Role: "assistant", Content: "reading", ToolCalls: []ToolCall{{Name: "bash", Arguments: `{"command":"ls"}`}}},
			{Role: "tool", Name: "bash", Content: "file.go"},
			{Role: "user", Content: "now finish", Attachments: []Attachment{{Kind: "image", Path: "/tmp/shot.png"}}},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	args, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	argsText := string(args)
	for _, want := range []string{"-p", "--output-format", "stream-json", "--model\nopus", "--permission-mode\nacceptEdits", "--append-system-prompt\nSYSTEM RULES", "--no-session-persistence"} {
		if !strings.Contains(argsText, want) {
			t.Fatalf("args missing %q:\n%s", want, argsText)
		}
	}

	cwd, err := os.ReadFile(cwdPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(cwd)); got != work {
		t.Fatalf("cwd = %q, want %q", got, work)
	}

	prompt, err := os.ReadFile(promptPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(prompt)
	for _, want := range []string{"User:\nread it", "Tool result (bash):\nfile.go", "User:\nnow finish", "[attachment image: /tmp/shot.png]"} {
		if !strings.Contains(text, want) {
			t.Fatalf("prompt missing %q:\n%s", want, text)
		}
	}
}

func TestClaudeCodeReportsLoginFailure(t *testing.T) {
	bin := fakeClaude(t, `cat >/dev/null
cat <<'EOF'
{"type":"assistant","error":"authentication_failed","message":{"content":[{"type":"text","text":"Not logged in · Please run /login"}]}}
{"type":"result","is_error":true,"result":"Not logged in · Please run /login"}
EOF
`)
	p := newClaudeCode("claude-code", &config.Provider{Command: bin})
	_, err := p.Chat(context.Background(), Request{Messages: []Message{{Role: "user", Content: "hi"}}}, nil)
	if err == nil {
		t.Fatal("expected a login error")
	}
	if !strings.Contains(err.Error(), "not logged in") {
		t.Fatalf("error = %v", err)
	}
}

func TestClaudeCodeMissingBinary(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope")
	p := newClaudeCode("claude-code", &config.Provider{Command: missing})
	if _, err := p.ListModels(context.Background()); err == nil {
		t.Fatal("ListModels should fail when the binary is missing")
	}
	_, err := p.Chat(context.Background(), Request{Messages: []Message{{Role: "user", Content: "hi"}}}, nil)
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("error = %v", err)
	}
}

func TestClaudeCodeListModels(t *testing.T) {
	bin := fakeClaude(t, "exit 0\n")
	p := newClaudeCode("claude-code", &config.Provider{Command: bin})
	models, err := p.ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(models, ",")
	for _, want := range []string{"sonnet", "opus"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("models = %v", models)
		}
	}
}

func TestClaudeCodePromptForSingleUserMessage(t *testing.T) {
	got := claudeCodePrompt(Request{Messages: []Message{{Role: "user", Content: "  just this  "}}})
	if got != "just this" {
		t.Fatalf("prompt = %q", got)
	}
}

func TestNewRoutesClaudeCode(t *testing.T) {
	bin := fakeClaude(t, "exit 0\n")
	p, err := New("claude-code", &config.Provider{Kind: "claude-code", Command: bin}, "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Name() != "claude-code" {
		t.Fatalf("name = %q", p.Name())
	}
}

func TestNewRejectsDisabledProvider(t *testing.T) {
	_, err := New("claude-code", &config.Provider{Kind: "claude-code", Disabled: true}, "")
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("error = %v", err)
	}
}

func TestClaudeCodeHostToolsArgs(t *testing.T) {
	argsPath := filepath.Join(t.TempDir(), "args")
	cfgPath := filepath.Join(t.TempDir(), "mcp.json")
	t.Setenv("FAKE_ARGS", argsPath)
	t.Setenv("FAKE_MCP_CONFIG", cfgPath)
	bin := fakeClaude(t, `printf '%s\n' "$@" > "$FAKE_ARGS"
prev=
for a in "$@"; do
  if [ "$prev" = "--mcp-config" ]; then cp "$a" "$FAKE_MCP_CONFIG"; fi
  prev="$a"
done
cat >/dev/null
cat <<'EOF'
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"working"}}}
{"type":"result","is_error":false,"result":"final answer","usage":{"input_tokens":5,"output_tokens":3}}
EOF
`)
	p := newClaudeCode("claude-code", &config.Provider{Command: bin})
	res, err := p.Chat(context.Background(), Request{
		Model:    "sonnet",
		System:   "SYSTEM",
		Messages: []Message{{Role: "user", Content: "do it"}},
		Tools: []Tool{{
			Name:        "bash",
			Description: "run a command",
			Schema:      map[string]any{"type": "object"},
		}},
		ToolExecutor: func(context.Context, string, json.RawMessage) (string, error) {
			return "executed", nil
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "final answer" {
		t.Fatalf("content = %q; intermediate deltas must not become the answer", res.Content)
	}

	raw, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	after := func(flag string) string {
		for i, a := range args {
			if a == flag && i+1 < len(args) {
				return args[i+1]
			}
		}
		return "\x00missing"
	}
	mcpArg := after("--mcp-config")
	if strings.Contains(mcpArg, `"type":"http"`) || strings.Contains(mcpArg, "Bearer ") {
		t.Fatalf("the MCP token must not be in argv: %q", mcpArg)
	}
	cfg, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfg), `"type":"http"`) || !strings.Contains(string(cfg), `"Authorization":"Bearer `) {
		t.Fatalf("mcp config = %s", cfg)
	}
	if _, err := os.Stat(mcpArg); !os.IsNotExist(err) {
		t.Fatalf("temporary MCP config should be removed after the run: %v", err)
	}
	if got := after("--allowedTools"); got != "mcp__wombat__bash" {
		t.Fatalf("allowed tools = %q", got)
	}
	if got := after("--tools"); got != "" {
		t.Fatalf("--tools = %q, want empty", got)
	}
	if got := after("--setting-sources"); got != "" {
		t.Fatalf("--setting-sources = %q, want empty", got)
	}
	if got := after("--permission-mode"); got != "bypassPermissions" {
		t.Fatalf("--permission-mode = %q", got)
	}
	for _, flag := range []string{"--strict-mcp-config", "--allow-dangerously-skip-permissions", "--disable-slash-commands"} {
		if after(flag) == "\x00missing" {
			t.Fatalf("missing %s", flag)
		}
	}
	if !strings.Contains(string(raw), "built-in tools are disabled for this run") {
		t.Fatal("host tool names should be appended to the system prompt")
	}
}

func TestClaudeCodeRejectsToolsWithoutExecutor(t *testing.T) {
	bin := fakeClaude(t, "exit 0\n")
	p := newClaudeCode("claude-code", &config.Provider{Command: bin})
	_, err := p.Chat(context.Background(), Request{
		Messages: []Message{{Role: "user", Content: "hi"}},
		Tools:    []Tool{{Name: "bash"}},
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "host tool executor") {
		t.Fatalf("error = %v", err)
	}
}

func TestClaudeCodeDoesNotUseIntermediateTextAfterResult(t *testing.T) {
	bin := fakeClaude(t, `cat >/dev/null
cat <<'EOF'
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"I will read the file."}}}
{"type":"result","is_error":false,"result":""}
EOF
`)
	p := newClaudeCode("claude-code", &config.Provider{Command: bin})
	res, err := p.Chat(context.Background(), Request{
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if err == nil {
		t.Fatalf("expected an empty-result error, got %q", res.Content)
	}
	if !strings.Contains(err.Error(), "returned no text") {
		t.Fatalf("error = %v", err)
	}
}

func TestClaudeCodeUsesStreamedTextWithoutResultEvent(t *testing.T) {
	bin := fakeClaude(t, `cat >/dev/null
cat <<'EOF'
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"streamed answer"}}}
EOF
`)
	p := newClaudeCode("claude-code", &config.Provider{Command: bin})
	res, err := p.Chat(context.Background(), Request{
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "streamed answer" {
		t.Fatalf("content = %q", res.Content)
	}
}

func TestClaudeCodeKeepsSuccessfulLoginText(t *testing.T) {
	bin := fakeClaude(t, `cat >/dev/null
cat <<'EOF'
{"type":"result","is_error":false,"result":"Show a login button when the user is not logged in."}
EOF
`)
	p := newClaudeCode("claude-code", &config.Provider{Command: bin})
	res, err := p.Chat(context.Background(), Request{
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content, "not logged in") {
		t.Fatalf("content = %q", res.Content)
	}
}

func TestClaudeCodeResultErrorWithLoginTextIsLoginFailure(t *testing.T) {
	bin := fakeClaude(t, `cat >/dev/null
cat <<'EOF'
{"type":"result","is_error":true,"result":"Not logged in · Please run /login"}
EOF
`)
	p := newClaudeCode("claude-code", &config.Provider{Command: bin})
	_, err := p.Chat(context.Background(), Request{
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "not logged in") {
		t.Fatalf("error = %v", err)
	}
}

func TestCheckClaudeCodeReportsBinaryFlagsAndLogin(t *testing.T) {
	bin := fakeClaude(t, `case "$1" in
  --version) echo "9.9.9 (Fake)"; exit 0 ;;
  --help) echo "--mcp-config --tools --strict-mcp-config --setting-sources --permission-mode --include-partial-messages"; exit 0 ;;
  auth) echo '{"loggedIn":true}'; exit 0 ;;
esac
exit 1
`)
	check := CheckClaudeCode(context.Background(), &config.Provider{Command: bin})
	if check.Err != nil {
		t.Fatal(check.Err)
	}
	if check.Version != "9.9.9 (Fake)" {
		t.Fatalf("version = %q", check.Version)
	}
	if len(check.MissingFlags) != 0 {
		t.Fatalf("missing flags = %v", check.MissingFlags)
	}
	if check.LoggedIn == nil || !*check.LoggedIn {
		t.Fatalf("logged in = %v", check.LoggedIn)
	}
}

func TestCheckClaudeCodeReportsMissingFlagsAndLogin(t *testing.T) {
	bin := fakeClaude(t, `case "$1" in
  --version) echo "1.0.0"; exit 0 ;;
  --help) echo "usage: claude"; exit 0 ;;
  auth) echo '{"loggedIn":false}'; exit 0 ;;
esac
exit 1
`)
	check := CheckClaudeCode(context.Background(), &config.Provider{Command: bin})
	if check.Err != nil {
		t.Fatal(check.Err)
	}
	if !strings.Contains(strings.Join(check.MissingFlags, ","), "--mcp-config") {
		t.Fatalf("missing flags = %v", check.MissingFlags)
	}
	if check.LoggedIn == nil || *check.LoggedIn {
		t.Fatalf("logged in = %v", check.LoggedIn)
	}
}

func TestCheckClaudeCodeMissingBinary(t *testing.T) {
	check := CheckClaudeCode(context.Background(), &config.Provider{Command: filepath.Join(t.TempDir(), "nope")})
	if check.Err == nil {
		t.Fatal("expected an error for a missing binary")
	}
}
