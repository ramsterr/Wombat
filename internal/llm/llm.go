package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ramsterr/Wombat/internal/config"
)

type ToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	Signature string `json:"signature,omitempty"`
}

type Message struct {
	Role           string            `json:"role"`
	Content        string            `json:"content,omitempty"`
	Reasoning      string            `json:"reasoning,omitempty"`
	ReasoningItems []json.RawMessage `json:"reasoning_items,omitempty"`
	Attachments    []Attachment      `json:"attachments,omitempty"`
	ToolCalls      []ToolCall        `json:"tool_calls,omitempty"`
	ToolCallID     string            `json:"tool_call_id,omitempty"`
	Name           string            `json:"name,omitempty"`
}

type Tool struct {
	Name        string
	Description string
	Schema      map[string]any
}

type Usage struct {
	In     int
	Cached int
	Out    int
}

func (u Usage) Total() int { return u.In + u.Out }

type Request struct {
	Model       string
	System      string
	Messages    []Message
	Tools       []Tool
	MaxTokens   int
	Temperature float64
	NumCtx      int
	// Reasoning asks the provider to think less or more: off, low, medium,
	// high, or "" for the provider default.
	Reasoning string
	SessionID string
	// Cwd is the directory a CLI-backed provider should work in. HTTP
	// providers ignore it.
	Cwd string
	// ToolExecutor runs one host tool for a provider that owns the model's
	// tool loop. A provider that executes tools itself (claude-code) uses it
	// to keep permissions, checkpoints, and MCP inside Wombat. HTTP providers
	// ignore it.
	ToolExecutor func(ctx context.Context, name string, args json.RawMessage) (string, error)
	OnReasoning  func(string)
	// OnReset clears any partial streamed output before a retry.
	OnReset func()
	// OnRetry reports a retry attempt and its backoff delay.
	OnRetry func(attempt int, err error, delay time.Duration)
}

type Result struct {
	Content        string
	Reasoning      string
	ReasoningItems []json.RawMessage
	ToolCalls      []ToolCall
	Usage          Usage
	StopReason     string
}

type Provider interface {
	Name() string
	Chat(ctx context.Context, req Request, onDelta func(string)) (*Result, error)
	ListModels(ctx context.Context) ([]string, error)
}

// Compactor is implemented by providers that can compact a conversation
// natively instead of returning a plain summary. The agent falls back to its
// local summarizer when a provider does not implement it.
type Compactor interface {
	Compact(ctx context.Context, req Request) (*Result, error)
}

var UserAgent = "wombat/dev"

func New(name string, pc *config.Provider, apiKey string) (Provider, error) {
	if pc == nil {
		return nil, fmt.Errorf("provider %q has no configuration", name)
	}
	if pc.Disabled {
		return nil, fmt.Errorf("provider %q is disabled; enable it with `wombat config set providers.%s.disabled false`", name, name)
	}
	var p Provider
	switch pc.Kind {
	case "openai":
		p = newOpenAI(name, pc.BaseURL, apiKey, pc.NumCtx)
	case "anthropic":
		p = newAnthropic(name, pc.BaseURL, apiKey)
	case "ollama":
		p = newOllama(name, pc.BaseURL, pc.NumCtx)
	case "google":
		p = newGoogle(name, pc.BaseURL, apiKey)
	case "opencode":
		p = newOpenCode(name, pc.BaseURL, apiKey)
	case "claude-code":
		p = newClaudeCode(name, pc)
	default:
		return nil, fmt.Errorf("provider %q: unknown kind %q", name, pc.Kind)
	}
	return WithRetry(p, DefaultRetryPolicy), nil
}
