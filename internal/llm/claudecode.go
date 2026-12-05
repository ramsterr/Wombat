package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/ramsterr/Wombat/internal/config"
)

// claudeCode drives the local Claude Code CLI in headless mode. It is a
// turn-level bridge rather than an HTTP model client: Claude Code receives the
// rendered conversation, runs its own tools in req.Cwd, and returns its final
// text. Wombat's tool loop is therefore not involved in a claude-code turn.
type claudeCode struct {
	name           string
	bin            string
	permissionMode string
}

func newClaudeCode(name string, pc *config.Provider) *claudeCode {
	c := &claudeCode{name: name}
	if pc != nil {
		c.bin = strings.TrimSpace(pc.Command)
		c.permissionMode = strings.TrimSpace(pc.PermissionMode)
	}
	if c.bin == "" {
		c.bin = strings.TrimSpace(os.Getenv("WOMBAT_CLAUDE_BIN"))
	}
	if c.bin == "" {
		c.bin = "claude"
	}
	return c
}

func (c *claudeCode) Name() string { return c.name }

// claudeCodeModels are the aliases Claude Code documents for --model. Any
// full model name works too; setup can also take one typed by hand.
var claudeCodeModels = []string{"sonnet", "opus", "haiku", "fable"}

func (c *claudeCode) ListModels(ctx context.Context) ([]string, error) {
	if err := c.checkBinary(); err != nil {
		return nil, err
	}
	return append([]string(nil), claudeCodeModels...), nil
}

func (c *claudeCode) checkBinary() error {
	_, err := c.binaryPath()
	return err
}

func (c *claudeCode) binaryPath() (string, error) {
	bin := c.bin
	if strings.ContainsAny(bin, `/\`) {
		if info, err := os.Stat(bin); err != nil || info.IsDir() {
			return "", fmt.Errorf("%s: Claude Code binary %q not found; install Claude Code or set providers.%s.command", c.name, bin, c.name)
		}
		return bin, nil
	}
	path, err := exec.LookPath(bin)
	if err != nil {
		return "", fmt.Errorf("%s: Claude Code binary %q not found in PATH; install Claude Code or set providers.%s.command", c.name, bin, c.name)
	}
	return path, nil
}

// ClaudeCodeCheck is the diagnostic view of the optional CLI dependency.
type ClaudeCodeCheck struct {
	Command      string
	Version      string
	MissingFlags []string
	LoggedIn     *bool
	Err          error
}

// CheckClaudeCode inspects the binary, its version, the flags the bridge
// needs, and the CLI login. It does not call the model, so it spends no
// subscription usage.
func CheckClaudeCode(ctx context.Context, pc *config.Provider) ClaudeCodeCheck {
	c := newClaudeCode("claude-code", pc)
	out := ClaudeCodeCheck{Command: c.bin}
	path, err := c.binaryPath()
	if err != nil {
		out.Err = err
		return out
	}
	out.Command = path

	checkCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if raw, err := exec.CommandContext(checkCtx, path, "--version").Output(); err == nil {
		out.Version = strings.TrimSpace(string(raw))
	} else {
		out.Err = fmt.Errorf("claude-code: reading version: %w", err)
		return out
	}
	raw, err := exec.CommandContext(checkCtx, path, "--help").Output()
	if err != nil {
		out.Err = fmt.Errorf("claude-code: reading flags: %w", err)
		return out
	}
	help := string(raw)
	for _, flag := range []string{"--mcp-config", "--tools", "--strict-mcp-config", "--setting-sources", "--permission-mode", "--include-partial-messages"} {
		if !strings.Contains(help, flag) {
			out.MissingFlags = append(out.MissingFlags, flag)
		}
	}
	if raw, _ := exec.CommandContext(checkCtx, path, "auth", "status").CombinedOutput(); len(raw) > 0 {
		var status struct {
			LoggedIn bool `json:"loggedIn"`
		}
		if json.Unmarshal(raw, &status) == nil {
			out.LoggedIn = &status.LoggedIn
		}
	}
	return out
}

const hostToolsSystemNote = "The tools available to you are Wombat's tools, exposed over MCP with the prefix mcp__wombat__ (for example mcp__wombat__bash and mcp__wombat__edit). Use them for all file, shell, and MCP work; Claude Code's built-in tools are disabled for this run."

func (c *claudeCode) Chat(ctx context.Context, req Request, onDelta func(string)) (*Result, error) {
	if len(req.Tools) > 0 {
		if req.ToolExecutor == nil {
			return nil, fmt.Errorf("%s: tools were advertised without a host tool executor, so Wombat cannot keep permissions in effect", c.name)
		}
		return c.chatWithHostTools(ctx, req, onDelta)
	}
	return c.runCLI(ctx, req, c.argsForText(req), false, onDelta)
}

func (c *claudeCode) baseArgs(req Request) []string {
	args := []string{
		"-p",
		"--output-format", "stream-json",
		"--verbose",
		"--include-partial-messages",
		"--no-session-persistence",
	}
	if model := strings.TrimSpace(req.Model); model != "" {
		args = append(args, "--model", model)
	}
	return args
}

func (c *claudeCode) appendSystem(args []string, req Request, extra string) []string {
	system := strings.TrimSpace(req.System)
	if extra != "" {
		if system != "" {
			system += "\n\n"
		}
		system += extra
	}
	if system != "" {
		args = append(args, "--append-system-prompt", system)
	}
	return args
}

func (c *claudeCode) argsForText(req Request) []string {
	args := c.baseArgs(req)
	// This path is for requests without tools (for example compaction) and
	// for the final step of a run. Disable Claude Code's own tools and MCP
	// servers so it cannot act outside Wombat's permission layer.
	args = append(args,
		"--tools", "",
		"--strict-mcp-config",
		"--setting-sources", "",
		"--disable-slash-commands",
	)
	if c.permissionMode != "" {
		args = append(args, "--permission-mode", c.permissionMode)
	}
	return c.appendSystem(args, req, "")
}

// chatWithHostTools runs Claude Code with its built-in tools disabled and
// Wombat's tools exposed over MCP. The model still plans and chooses calls, but
// Wombat executes them, so permissions, checkpoints, hooks, and Wombat's own
// MCP servers stay in effect.
func (c *claudeCode) chatWithHostTools(ctx context.Context, req Request, onDelta func(string)) (*Result, error) {
	server, err := startHostToolServer(ctx, req.Tools, req.ToolExecutor)
	if err != nil {
		return nil, err
	}
	defer server.Close()

	mode := c.permissionMode
	if mode == "" {
		// Wombat's own permission gate runs inside the MCP tool call. The
		// CLI only sees the loopback wombat server (strict config), so
		// bypassing its layer does not expose another tool.
		mode = "bypassPermissions"
	}
	cfgPath, err := writeHostToolConfig(server.configJSON())
	if err != nil {
		return nil, err
	}
	defer os.Remove(cfgPath)

	args := c.baseArgs(req)
	allowed := strings.Join(hostToolNames(req.Tools), ",")
	args = append(args,
		"--mcp-config", cfgPath,
		"--strict-mcp-config",
		"--tools", "",
		"--permission-mode", mode,
		"--allow-dangerously-skip-permissions",
		"--setting-sources", "",
		"--disable-slash-commands",
	)
	if allowed != "" {
		args = append(args, "--allowedTools", allowed)
	}
	args = c.appendSystem(args, req, hostToolsSystemNote)
	return c.runCLI(ctx, req, args, true, onDelta)
}

// writeHostToolConfig puts the loopback token in a 0600 file instead of the
// CLI's argv, where another local user could read it from the process list.
func writeHostToolConfig(content string) (string, error) {
	f, err := os.CreateTemp("", "wombat-mcp-*.json")
	if err != nil {
		return "", fmt.Errorf("claude-code: writing MCP config: %w", err)
	}
	path := f.Name()
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		os.Remove(path)
		return "", fmt.Errorf("claude-code: writing MCP config: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(path)
		return "", fmt.Errorf("claude-code: writing MCP config: %w", err)
	}
	return path, nil
}

func (c *claudeCode) runCLI(ctx context.Context, req Request, args []string, hostTools bool, onDelta func(string)) (*Result, error) {
	cmd := exec.CommandContext(ctx, c.bin, args...)
	cmd.Stdin = strings.NewReader(claudeCodePrompt(req))
	if dir := strings.TrimSpace(req.Cwd); dir != "" {
		cmd.Dir = dir
	}
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = envWithDefaults(os.Environ(),
		"CLAUDE_CODE_DISABLE_AUTO_MEMORY", "1",
		"CLAUDE_CODE_DISABLE_CLAUDE_MDS", "1",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "1",
	)
	if hostTools {
		cmd.Env = envWithDefaults(cmd.Env,
			"MCP_TIMEOUT", "30000",
			"MCP_TOOL_TIMEOUT", "1800000",
		)
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if errors.Is(runErr, exec.ErrNotFound) || errors.Is(runErr, os.ErrNotExist) {
		return nil, fmt.Errorf("%s: Claude Code binary %q not found; install Claude Code or set providers.%s.command", c.name, c.bin, c.name)
	}

	res, parseErr := parseClaudeCode(c.name, stdout.Bytes(), onDelta)
	if parseErr != nil {
		if runErr != nil {
			return nil, fmt.Errorf("%w%s", parseErr, stderrSuffix(stderr.String()))
		}
		return nil, parseErr
	}
	if runErr != nil {
		return nil, fmt.Errorf("%s: Claude Code exited: %v%s", c.name, runErr, stderrSuffix(stderr.String()))
	}
	if res == nil || strings.TrimSpace(res.Content) == "" {
		return nil, fmt.Errorf("%s: Claude Code returned no text%s", c.name, stderrSuffix(stderr.String()))
	}
	return res, nil
}

// envWithDefaults adds key=value pairs that the caller has not already set.
func envWithDefaults(env []string, pairs ...string) []string {
	for i := 0; i+1 < len(pairs); i += 2 {
		if os.Getenv(pairs[i]) != "" {
			continue
		}
		env = append(env, pairs[i]+"="+pairs[i+1])
	}
	return env
}

func stderrSuffix(stderr string) string {
	stderr = strings.TrimSpace(stderr)
	if stderr == "" {
		return ""
	}
	if len(stderr) > 600 {
		stderr = stderr[:600] + "…"
	}
	return " (stderr: " + stderr + ")"
}

type ccUsage struct {
	InputTokens              int `json:"input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	OutputTokens             int `json:"output_tokens"`
}

type ccContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type ccMessage struct {
	Content    []ccContent `json:"content"`
	Usage      ccUsage     `json:"usage"`
	StopReason string      `json:"stop_reason"`
}

type ccEvent struct {
	Type    string     `json:"type"`
	Subtype string     `json:"subtype"`
	Message *ccMessage `json:"message"`
	Event   *struct {
		Type    string     `json:"type"`
		Message *ccMessage `json:"message"`
		Usage   ccUsage    `json:"usage"`
		Delta   struct {
			Type       string `json:"type"`
			Text       string `json:"text"`
			Thinking   string `json:"thinking"`
			StopReason string `json:"stop_reason"`
		} `json:"delta"`
	} `json:"event"`
	IsError           bool              `json:"is_error"`
	Result            string            `json:"result"`
	Usage             ccUsage           `json:"usage"`
	StopReason        string            `json:"stop_reason"`
	Error             string            `json:"error"`
	PermissionDenials []json.RawMessage `json:"permission_denials"`
}

// parseClaudeCode reads the stream-json lines Claude Code writes in print
// mode. Streaming deltas win over whole assistant messages so text is not
// duplicated when --include-partial-messages is on.
func parseClaudeCode(name string, data []byte, onDelta func(string)) (*Result, error) {
	var (
		streamed, assistantText, reasoning, resultText string
		usage                                          ccUsage
		stop                                           string
		sawResult                                      bool
		resultError                                    bool
		authError                                      string
		denials                                        int
	)

	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || line[0] != '{' {
			continue
		}
		var e ccEvent
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			continue
		}
		switch e.Type {
		case "stream_event":
			if e.Event == nil {
				continue
			}
			switch e.Event.Type {
			case "message_start":
				if e.Event.Message != nil {
					usage = e.Event.Message.Usage
				}
			case "content_block_delta":
				switch e.Event.Delta.Type {
				case "text_delta":
					if e.Event.Delta.Text != "" {
						streamed += e.Event.Delta.Text
						if onDelta != nil {
							onDelta(e.Event.Delta.Text)
						}
					}
				case "thinking_delta":
					reasoning += e.Event.Delta.Thinking
				}
			case "message_delta":
				if e.Event.Usage.OutputTokens > 0 {
					usage.OutputTokens = e.Event.Usage.OutputTokens
				}
				if e.Event.Delta.StopReason != "" {
					stop = e.Event.Delta.StopReason
				}
			}
		case "assistant":
			if e.Error != "" {
				authError = e.Error
			}
			if e.Message == nil {
				continue
			}
			for _, block := range e.Message.Content {
				if block.Type == "text" {
					assistantText += block.Text
				}
			}
			if e.Message.Usage.InputTokens > 0 || e.Message.Usage.OutputTokens > 0 {
				usage = e.Message.Usage
			}
			if e.Message.StopReason != "" {
				stop = e.Message.StopReason
			}
		case "result":
			sawResult = true
			resultError = e.IsError || strings.HasPrefix(e.Subtype, "error")
			resultText = e.Result
			if resultText == "" && resultError {
				resultText = e.Subtype
			}
			if usageKnown(e.Usage) {
				usage = e.Usage
			}
			if e.StopReason != "" {
				stop = e.StopReason
			}
			denials = len(e.PermissionDenials)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("%s: reading Claude Code output: %w", name, err)
	}

	// The result event carries the final answer. Streamed deltas may include
	// intermediate assistant text from a host-tools run, so only fall back to
	// them when the CLI did not report a result.
	content := resultText
	if content == "" && !sawResult {
		content = streamed
	}
	if content == "" && !sawResult {
		content = assistantText
	}

	if authError == "authentication_failed" || (resultError && looksLikeLoginError(resultText)) {
		return nil, fmt.Errorf("%s: Claude Code is not logged in; run `claude` and use /login, then retry", name)
	}
	if resultError {
		msg := strings.TrimSpace(resultText)
		if msg == "" {
			msg = "the CLI reported an error"
		}
		return nil, fmt.Errorf("%s: %s", name, msg)
	}
	if !sawResult && content == "" {
		return nil, fmt.Errorf("%s: Claude Code produced no result", name)
	}
	if denials > 0 && strings.TrimSpace(content) == "" {
		return nil, fmt.Errorf("%s: Claude Code denied all %d tool call(s); set providers.%s.permission_mode (for example acceptEdits)", name, denials, name)
	}

	return &Result{
		Content:    content,
		Reasoning:  reasoning,
		StopReason: stop,
		Usage: Usage{
			In:     usage.InputTokens + usage.CacheReadInputTokens + usage.CacheCreationInputTokens,
			Cached: usage.CacheReadInputTokens,
			Out:    usage.OutputTokens,
		},
	}, nil
}

func usageKnown(u ccUsage) bool {
	return u.InputTokens != 0 || u.CacheReadInputTokens != 0 ||
		u.CacheCreationInputTokens != 0 || u.OutputTokens != 0
}

func looksLikeLoginError(text string) bool {
	lower := strings.ToLower(text)
	return strings.Contains(lower, "not logged in") || strings.Contains(lower, "please run /login")
}

// claudeCodePrompt renders the conversation as one prompt. The CLI owns its
// own session, so Wombat stays stateless between turns and sends the history
// it already keeps.
func claudeCodePrompt(req Request) string {
	msgs := req.Messages
	if len(msgs) == 0 {
		return ""
	}
	if len(msgs) == 1 && msgs[0].Role == "user" && len(msgs[0].Attachments) == 0 {
		return strings.TrimSpace(msgs[0].Content)
	}

	var b strings.Builder
	b.WriteString("Conversation so far. Continue from the last user message and reply with the final result.\n\n")
	for _, m := range msgs {
		switch m.Role {
		case "user":
			if text := strings.TrimSpace(m.Content); text != "" {
				b.WriteString("User:\n" + text + "\n\n")
			}
			for _, a := range m.Attachments {
				ref := a.Path
				if ref == "" {
					ref = a.Name
				}
				fmt.Fprintf(&b, "[attachment %s: %s]\n", a.Kind, ref)
			}
			if len(m.Attachments) > 0 {
				b.WriteString("\n")
			}
		case "assistant":
			if text := strings.TrimSpace(m.Content); text != "" {
				b.WriteString("Assistant:\n" + text + "\n\n")
			}
			for _, tc := range m.ToolCalls {
				fmt.Fprintf(&b, "[tool call %s: %s]\n", tc.Name, tc.Arguments)
			}
			if len(m.ToolCalls) > 0 {
				b.WriteString("\n")
			}
		case "tool":
			name := m.Name
			if name == "" {
				name = "tool"
			}
			fmt.Fprintf(&b, "Tool result (%s):\n%s\n\n", name, m.Content)
		}
	}
	return strings.TrimSpace(b.String())
}
