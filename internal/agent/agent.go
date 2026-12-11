package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ramsterr/Wombat/internal/llm"
	"github.com/ramsterr/Wombat/internal/session"
	"github.com/ramsterr/Wombat/internal/todo"
	"github.com/ramsterr/Wombat/internal/tokens"
	"github.com/ramsterr/Wombat/internal/tools"
	"github.com/ramsterr/Wombat/internal/trace"
)

type Hooks struct {
	OnText         func(string)
	OnReasoning    func(string)
	OnTool         func(name, detail string)
	OnToolResult   func(name, result string, dur time.Duration)
	OnUsage        func(u llm.Usage, historyTokens int)
	OnCompact      func(kind string, before, after int)
	OnCompactError func(kind string, err error)
	OnReset        func()
	OnRetry        func(attempt int, err error, delay time.Duration)
}

type Agent struct {
	Provider      llm.Provider
	Model         string
	Tools         []tools.Tool
	Env           *tools.Env
	Sess          *session.Session
	MaxSteps      int
	Compact       bool
	ContextWindow int
	NumCtx        int
	// MaxTokens is the output ceiling sent to the provider. Zero leaves the
	// provider default in place.
	MaxTokens   int
	SystemExtra func() string
	RunStart    func()
	RunEnd      func()
	Hooks       Hooks
	Trace       *trace.Logger

	ModeNote     string
	TmpNote      string
	ToolNote     string
	ResearchNote string
	ClarifyNote  string
	// TrimReasoning drops the reasoning of older turns from the request.
	// Some gateways require it to be passed back, so it is off by default.
	TrimReasoning bool
	// Solo selects the lean four-tool loop: a short system prompt, no plan
	// state, no visual hand-off, and no capability notes.
	Solo bool
	// Reasoning asks the provider to think less or more: off, low, medium,
	// high, or "" for the provider default.
	Reasoning string
	// CompactModel optionally routes compaction summaries to a cheaper
	// model; empty uses the session model.
	CompactModel string
	// CompactAt is a token threshold independent of the model window. Zero
	// uses the model-window trigger.
	CompactAt int
	// CompactAuto turns automatic compaction off when false. Nil is on.
	CompactAuto *bool
	// CompactPolicy is "fixed" (default) or "adaptive".
	CompactPolicy string
	// CompactSummaryTokens is the summary output ceiling.
	CompactSummaryTokens int
	// CompactBackground prepares a summary before the trigger when possible.
	CompactBackground bool
	// CompactNative asks a provider that implements llm.Compactor to compact.
	CompactNative bool
	// TokenBudget caps cumulative input+output tokens for the run. Zero is
	// unlimited.
	TokenBudget int
	// MaxAttempts caps repeated attempts at the same media artifact. Zero is
	// unlimited.
	MaxAttempts int
	// MaxToolCalls caps calls per tool name. Nil or zero is unlimited.
	MaxToolCalls map[string]int
	// MaxVerifyCalls caps verify/run_checks calls after the last real change.
	// Zero is unlimited.
	MaxVerifyCalls int
	// MaxInspectCalls caps read-only inspections of a produced artifact
	// before the next real change. Zero is unlimited.
	MaxInspectCalls int
	// MaxSteps remains the per-run model step cap. Zero is unlimited.

	mu    sync.Mutex
	usage UsageStats
	// tokenScale calibrates the heuristic token estimate against the
	// provider's reported input tokens. Zero means not yet calibrated.
	tokenScale float64
	// runStartTokens is the cumulative usage when the current run began, so
	// TokenBudget is per run rather than per session.
	runStartTokens int
	// lastMeasuredInput is the provider-reported input count of the previous
	// request. It is a lower bound for the next compaction check.
	lastMeasuredInput int
	// prevMeasuredInput is the request before that, used for growth rate.
	prevMeasuredInput int
	// compactCurrent is the adaptive threshold, kept stable by hysteresis.
	compactCurrent int
	// compactNoopAt is the history size at which a summary reclaimed too
	// little. While history stays near it, do not pay for another summary.
	compactNoopAt int
	// overflowCompacted prevents an overflow retry loop.
	overflowCompacted bool
	// prepMu guards the background summary prepared before the trigger.
	prepMu         sync.Mutex
	prepSummary    string
	prepState      string
	prepSplit      int
	prepInFlight   bool
	prepGeneration int

	// budgetMu guards the per-run tool and artifact counters.
	budgetMu           sync.Mutex
	toolCalls          map[string]int
	artifactAttempts   map[string]int
	artifactResults    map[string]string
	verifySinceChange  int
	verificationPassed bool
	inspectCalls       int
	artifactActive     string

	// steer queues user messages that arrive while a run is active.
	steerMu sync.Mutex
	steer   []string

	// hostMu guards the per-request state for providers that drive their own
	// tool loop (claude-code). hostSeen is the repeated-call guard and
	// hostCalls names the synthetic tool-call IDs recorded in the session.
	hostMu    sync.Mutex
	hostSeen  map[string]int
	hostCalls int

	// visualPending holds artifacts the user has not seen yet. The review runs
	// when the model has finished the run, not after the first page.
	visualPending []visualArtifact
	visualNudges  int

	// Plan returns the current task plan. The orchestrator sets this to the
	// ledger so the preview gate sees the same steps the model sees.
	Plan func() []todo.Item

	// emptyTurns counts consecutive responses with no text and no tool call.
	// A truncated reasoning turn looks like this; nudge the model instead of
	// silently ending the run.
	emptyTurns int
}

func (a *Agent) toolDefs() []llm.Tool {
	defs := make([]llm.Tool, 0, len(a.Tools))
	for _, t := range a.Tools {
		defs = append(defs, llm.Tool{
			Name:        t.Name(),
			Description: t.Description(),
			Schema:      t.Schema(),
		})
	}
	return defs
}

func (a *Agent) Run(ctx context.Context, input string) error {
	return a.RunWithAttachments(ctx, input, nil)
}

func (a *Agent) RunWithAttachments(ctx context.Context, input string, attachments []llm.Attachment) error {
	defer func() { _ = a.Sess.Flush() }()
	if a.RunStart != nil {
		a.RunStart()
	}
	if a.RunEnd != nil {
		defer a.RunEnd()
	}
	a.markStarted()
	a.runStartTokens = a.Usage().Total()
	a.visualPending = nil
	a.visualNudges = 0
	a.emptyTurns = 0
	a.lastMeasuredInput = 0
	a.prevMeasuredInput = 0
	a.compactCurrent = 0
	a.compactNoopAt = 0
	a.overflowCompacted = false
	a.prepMu.Lock()
	a.prepSummary, a.prepState, a.prepSplit, a.prepInFlight = "", "", 0, false
	a.prepGeneration++
	a.prepMu.Unlock()
	a.budgetMu.Lock()
	a.toolCalls = map[string]int{}
	a.artifactAttempts = map[string]int{}
	a.artifactResults = map[string]string{}
	a.verifySinceChange = 0
	a.verificationPassed = false
	a.inspectCalls = 0
	a.artifactActive = ""
	a.budgetMu.Unlock()
	traceStart := time.Now()
	traceUsage := a.Usage()
	a.Trace.Emit("run_start", map[string]any{"model": a.Model, "max_steps": a.MaxSteps})
	defer func() {
		u := a.Usage()
		a.Trace.Emit("run_end", map[string]any{
			"duration_ms": time.Since(traceStart).Milliseconds(),
			"in":          u.In - traceUsage.In,
			"cached":      u.Cached - traceUsage.Cached,
			"out":         u.Out - traceUsage.Out,
		})
	}()
	if len(a.Sess.Messages) == 0 {
		if err := a.Sess.Append(llm.Message{Role: "user", Content: startupContext(a.Env.Dir)}); err != nil {
			return err
		}
	}
	if input != "" || len(attachments) > 0 {
		if err := a.Sess.Append(llm.Message{Role: "user", Content: input, Attachments: attachments}); err != nil {
			return err
		}
	}
	// A session can outlive the files it references: an image the agent read
	// may be moved or deleted before the next turn. Drop those attachments
	// instead of failing every provider request while rebuilding them.
	if dropped, err := a.Sess.PruneUnavailableAttachments(); err != nil {
		return err
	} else if dropped > 0 {
		a.Trace.Emit("attachments_dropped", map[string]any{"count": dropped})
	}
	// No step limit: the agent works until it is done or the doom-loop
	// guard stops it.
	maxSteps := a.MaxSteps
	// Files a tool hands over (an image the agent downloaded) are attached to
	// the next user message so the model can actually look at them.
	var media []tools.Media
	if a.Env != nil {
		a.Env.SetMediaSink(&media)
		a.Env.SetSpillDir(a.spillDir())
	}
	// Repeating the same call with the same arguments means the model is
	// stuck; stop it before it burns the budget.
	calls := map[string]int{}
	turnRetries := 0
	baseSystem := buildSystem(a.Env.Dir)
	if a.Solo {
		baseSystem = buildSoloSystem(a.Env.Dir)
	}
	system := baseSystem
	modeNote := ""
	tmpNote := ""
	extra := ""
	if !a.Solo {
		modeNote = strings.TrimSpace(a.ModeNote)
		if modeNote != "" {
			system += "\n\n" + modeNote
		}
		tmpNote = strings.TrimSpace(a.TmpNote)
		if tmpNote != "" {
			system += "\n\n" + tmpNote
		}
		if a.SystemExtra != nil {
			extra = strings.TrimSpace(a.SystemExtra())
			if extra != "" {
				system += "\n\n" + extra
			}
		}
		if note := strings.TrimSpace(a.ToolNote); note != "" {
			system += "\n\n" + note
		}
		if note := strings.TrimSpace(a.ResearchNote); note != "" {
			system += "\n\n" + note
		}
		if note := strings.TrimSpace(a.ClarifyNote); note != "" {
			system += "\n\n" + note
		}
	}
	for step := 0; maxSteps <= 0 || step < maxSteps; step++ {
		if a.TokenBudget > 0 && a.runTokens() >= a.TokenBudget {
			return fmt.Errorf("token budget exhausted after %d tokens (limit %d)", a.runTokens(), a.TokenBudget)
		}
		if a.Compact {
			a.maybePrepareSummary(ctx)
			a.maybeCompact(ctx)
		}
		// A steering message queued while the last model call was streaming
		// joins here, between steps, after the tool batch has committed.
		a.drainSteer()
		a.Trace.Emit("model_start", map[string]any{"step": step + 1})
		// On the last step the model gets no tools, so it has to answer in
		// text instead of running out of steps mid-thought.
		defs := a.toolDefs()
		if maxSteps > 0 && step == maxSteps-1 {
			defs = nil
		}
		// The system prompt stays byte-stable for the whole run so
		// provider prompt caches keep their prefix. Volatile state, like
		// the todo list, rides in a trailing message instead (see request).
		stepSystem := system
		stats := a.promptStats(stepSystem, defs, baseSystem, modeNote, tmpNote, extra)
		a.Trace.Emit("prompt", stats.Fields(step+1))
		requestEstimate := stats.SystemTokens + stats.ToolSchemaTokens + stats.HistoryTokens
		res, err := a.Provider.Chat(ctx, a.request(stepSystem, defs), a.Hooks.OnText)
		if err != nil && llm.InvalidRequest(err) && a.Compact && !a.overflowCompacted && ctx.Err() == nil {
			// The estimate was too low for the provider. Compact before the
			// destructive repair path gets a chance to drop exchanges.
			a.overflowCompacted = true
			if cerr := a.CompactNowFocus(ctx, "The previous request overflowed the context window. Preserve the current task state so work can continue."); cerr == nil {
				res, err = a.Provider.Chat(ctx, a.request(stepSystem, defs), a.Hooks.OnText)
			}
		}
		if err != nil && llm.InvalidRequest(err) {
			// The provider rejected the request itself. The history is the
			// problem, so repair it and try again: otherwise every later
			// prompt in this session would fail the same way.
			for attempt := 0; attempt < 2 && err != nil && llm.InvalidRequest(err); attempt++ {
				var repaired bool
				var note string
				if attempt == 0 {
					repaired, note = a.repairHistory()
					if reasoningRejected(err) {
						// The provider requires reasoning replay. Stop trimming
						// older turns for this session and repair any turns
						// whose reasoning was never captured.
						a.TrimReasoning = false
						repaired = true
						note = joinNotes(note, "The provider requires reasoning replay, so I stopped trimming older reasoning. Please continue.")
						if r, n := a.repairMissingReasoning(); r {
							note = joinNotes(note, n)
						}
					}
					if !repaired {
						repaired, note = a.dropLastExchange()
					}
				} else {
					repaired, note = a.dropLastExchange()
				}
				if !repaired {
					break
				}
				_ = a.Sess.Append(llm.Message{Role: "user", Content: note})
				res, err = a.Provider.Chat(ctx, a.request(stepSystem, defs), a.Hooks.OnText)
			}
		}
		if err != nil {
			if llm.Retryable(err) && turnRetries < maxTurnRetries && ctx.Err() == nil {
				turnRetries++
				delay := turnRetryDelay(turnRetries, err)
				if a.Hooks.OnReset != nil {
					a.Hooks.OnReset()
				}
				if a.Hooks.OnRetry != nil {
					a.Hooks.OnRetry(turnRetries, err, delay)
				}
				a.Trace.Emit("turn_retry", map[string]any{
					"attempt": turnRetries, "delay_ms": delay.Milliseconds(), "error": err.Error(),
				})
				// No history note: the failed request appended nothing, so
				// the next attempt continues naturally from the committed
				// tool results without polluting the transcript.
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(delay):
				}
				continue
			}
			return err
		}
		turnRetries = 0
		if err := a.Sess.Append(llm.Message{
			Role:           "assistant",
			Content:        res.Content,
			Reasoning:      res.Reasoning,
			ReasoningItems: res.ReasoningItems,
			ToolCalls:      res.ToolCalls,
		}); err != nil {
			return err
		}
		a.recordUsage(res.Usage)
		if res.Usage.In > 0 {
			a.prevMeasuredInput = a.lastMeasuredInput
			a.lastMeasuredInput = res.Usage.In
		}
		a.calibrateTokens(res.Usage.In, requestEstimate)
		a.Trace.Emit("model_usage", map[string]any{
			"step":               step + 1,
			"in":                 res.Usage.In,
			"cached":             res.Usage.Cached,
			"out":                res.Usage.Out,
			"stop_reason":        res.StopReason,
			"history_tokens":     stats.HistoryTokens,
			"system_tokens":      stats.SystemTokens,
			"tool_schema_tokens": stats.ToolSchemaTokens,
		})
		if a.Hooks.OnUsage != nil {
			a.Hooks.OnUsage(res.Usage, a.historyTokens())
		}
		if len(res.ToolCalls) == 0 && strings.TrimSpace(res.Content) == "" {
			a.emptyTurns++
			if a.emptyTurns <= 2 {
				reason := "Your last turn produced no answer and no tool call."
				if strings.EqualFold(res.StopReason, "length") || strings.EqualFold(res.StopReason, "max_tokens") {
					reason = "Your last turn hit the output limit before making a tool call."
				}
				a.Trace.Emit("turn_empty", map[string]any{"attempt": a.emptyTurns, "stop_reason": res.StopReason})
				_ = a.Sess.Append(llm.Message{
					Role: "user",
					Content: reason + " Continue the task now with the next concrete tool call. " +
						"Do not restart the plan and keep your reasoning brief.",
				})
				continue
			}
			return fmt.Errorf("model returned three empty turns in a row; the task is incomplete")
		}
		a.emptyTurns = 0
		if len(res.ToolCalls) == 0 {
			if !a.Solo {
				stop, retry, err := a.finishVisualReview(ctx)
				if err != nil {
					return err
				}
				if stop {
					return nil
				}
				if retry {
					continue
				}
			}
			return nil
		}
		// Run the tool calls. Calls that cannot change anything run
		// concurrently; anything that mutates runs on its own, in order, so
		// the workspace stays consistent. Results are always committed in
		// the order the model asked for them.
		results, err := a.runToolCalls(ctx, res.ToolCalls, calls)
		if err != nil {
			return err
		}
		for i, tc := range res.ToolCalls {
			r := results[i]
			if err := a.Sess.Append(llm.Message{
				Role:       "tool",
				ToolCallID: tc.ID,
				Name:       tc.Name,
				Content:    r.content,
			}); err != nil {
				return err
			}
			// The media is attached after every tool result of this turn: a
			// user message in the middle of a tool_call/tool_result pair
			// breaks the API's pairing rules.
			a.Trace.Emit("tool_end", map[string]any{
				"name": tc.Name, "duration_ms": r.duration.Milliseconds(),
				"result_bytes": len(r.content),
			})
			if a.Hooks.OnToolResult != nil {
				a.Hooks.OnToolResult(tc.Name, r.content, r.duration)
			}
		}
		if len(media) > 0 {
			if err := a.appendMedia(media); err != nil {
				return err
			}
			media = media[:0]
		}
		if a.Env != nil {
			if pending := a.Env.TakePendingTools(); len(pending) > 0 {
				a.Tools = appendUniqueTools(a.Tools, pending)
				names := make([]string, 0, len(pending))
				for _, tool := range pending {
					names = append(names, tool.Name())
				}
				a.Trace.Emit("capability_loaded", map[string]any{"tools": names})
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// Record previews as they are produced, but do not interrupt the run.
		// The review happens when the model has finished the whole task.
		a.rememberVisualTurn(res.ToolCalls, results)
	}
	// The step limit is not a failure: the model got its last word in
	// without tools, so the turn ends normally.
	return nil
}

func appendUniqueTools(existing []tools.Tool, extra []tools.Tool) []tools.Tool {
	seen := make(map[string]bool, len(existing)+len(extra))
	for _, tool := range existing {
		if tool != nil {
			seen[tool.Name()] = true
		}
	}
	for _, tool := range extra {
		if tool == nil || seen[tool.Name()] {
			continue
		}
		existing = append(existing, tool)
		seen[tool.Name()] = true
	}
	return existing
}

func (a *Agent) HistoryTokens() int { return a.historyTokens() }

// toolResult is the outcome of one tool call.
// parallelToolLimit is how many read-only tool calls run at once.
const parallelToolLimit = 6

// maxRepeatedToolCall is how many times the same call may repeat in a turn
// before the agent is told to stop.
const maxRepeatedToolCall = 3

// maxTurnRetries is how many extra model turns are allowed after a
// retryable error. The provider wrapper has already retried with short
// backoff, so these attempts are spread wider and stay silent.
const maxTurnRetries = 3

// retryBaseDelay and retryMaxDelay bound the turn-level backoff.
const (
	retryBaseDelay = time.Second
	retryMaxDelay  = 30 * time.Second
)

// turnRetryDelay spaces out turn-level retries: exponential with jitter,
// and a server-provided Retry-After always wins.
func turnRetryDelay(attempt int, err error) time.Duration {
	var httpErr *llm.HTTPError
	if errors.As(err, &httpErr) && httpErr.RetryAfter > 0 {
		return min(httpErr.RetryAfter, retryMaxDelay)
	}
	delay := retryBaseDelay << (attempt - 1)
	delay = min(delay, retryMaxDelay)
	jitter := time.Duration(rand.Int64N(int64(delay/2) + 1))
	return delay/2 + jitter
}

type toolResult struct {
	content  string
	duration time.Duration
}

// runToolCalls runs the tool calls of one assistant turn. Read-only calls
// run concurrently - tool execution is a large part of an agent's wall-clock
// time - while calls that can change the workspace run alone, in order.
func (a *Agent) runToolCalls(ctx context.Context, toolCalls []llm.ToolCall, seen map[string]int) ([]toolResult, error) {
	results := make([]toolResult, len(toolCalls))
	exclusive := make([]bool, len(toolCalls))
	blocked := make([]bool, len(toolCalls))
	for i, tc := range toolCalls {
		exclusive[i] = a.exclusiveTool(tc)
		// Count repeats before dispatching, so the map is never touched
		// from the worker goroutines. Normalize the JSON so formatting or
		// key order changes do not hide an identical call.
		key := normalizedCallKey(tc.Name, tc.Arguments)
		seen[key]++
		if seen[key] > maxRepeatedToolCall {
			blocked[i] = true
		}
	}
	// Announce calls in the order the model asked for them. The calls
	// themselves may finish out of order, but the hook stream stays ordered.
	if a.Hooks.OnTool != nil {
		for i, tc := range toolCalls {
			if !blocked[i] {
				a.Hooks.OnTool(tc.Name, toolDetail(tc))
			}
		}
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, parallelToolLimit)
	for i, tc := range toolCalls {
		if exclusive[i] {
			continue
		}
		wg.Add(1)
		go func(i int, tc llm.ToolCall) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = a.callTool(ctx, tc, blocked[i])
		}(i, tc)
	}
	wg.Wait()
	for i, tc := range toolCalls {
		if !exclusive[i] {
			continue
		}
		results[i] = a.callTool(ctx, tc, blocked[i])
	}
	return results, nil
}

// normalizedCallKey canonicalizes tool arguments so key order and whitespace
// do not defeat the repeated-call guard.
func normalizedCallKey(name, args string) string {
	var v any
	if err := json.Unmarshal([]byte(args), &v); err == nil {
		if b, err := json.Marshal(v); err == nil {
			return name + " " + string(b)
		}
	}
	return name + " " + strings.TrimSpace(args)
}

// exclusiveTool reports whether a call must run on its own. Anything that can
// change the filesystem or the repository is exclusive.
func (a *Agent) exclusiveTool(tc llm.ToolCall) bool {
	switch tc.Name {
	case "websearch", "webfetch":
		// Network reads have no shared state; run them alongside other reads.
		return false
	}
	if tc.Name == "bash" {
		// A bash call that only inspects is safe to run alongside others.
		return tools.MayMutate(toolArg(tc, "command"))
	}
	for _, t := range a.Tools {
		if t.Name() != tc.Name {
			continue
		}
		// Every read-only tool, including job_output,
		// can run alongside the others. The prompt paths still serialize
		// when a sensitive file needs approval.
		return t.Class() != "read"
	}
	return true
}

// callTool runs one tool call and captures its result.
func (a *Agent) callTool(ctx context.Context, tc llm.ToolCall, blocked bool) toolResult {
	if blocked {
		return toolResult{
			content: fmt.Sprintf("error: %s was called with the same arguments %d times in this turn. "+
				"Stop repeating it: change the arguments, use a different tool, or ask the user what to do.",
				tc.Name, maxRepeatedToolCall+1),
		}
	}
	if msg := a.budgetBlocked(tc); msg != "" {
		return toolResult{content: msg}
	}
	if msg := a.verificationBlocked(tc); msg != "" {
		return toolResult{content: msg}
	}
	if msg := a.inspectionBlocked(tc); msg != "" {
		return toolResult{content: msg}
	}
	a.Trace.Emit("tool_start", map[string]any{"name": tc.Name, "detail": tools.RedactSecrets(tools.Truncate(toolDetail(tc), 0, 0, 500))})
	start := time.Now()
	var content string
	var execErr error
	if ctx.Err() != nil {
		content = "error: " + interruptionMessage(ctx)
	} else {
		out, err := a.execTool(ctx, tc)
		execErr = err
		switch {
		case ctx.Err() != nil:
			content = "error: " + interruptionMessage(ctx)
		case err != nil:
			content = "error: " + err.Error()
		default:
			content = out
		}
	}
	// Credentials never enter the conversation, even if a command printed
	// them or the user approved a read of a secrets file.
	content = tools.RedactSecrets(content)
	if isMutatingTool(tc) && execErr == nil {
		a.resetVerification()
	}
	if isVerificationTool(tc.Name) {
		content = a.finishVerification(tc.Name, content, execErr)
	}
	content = a.artifactSettleNote(tc, content)
	return toolResult{content: tools.Truncate(content, 0, 0, 64*1024), duration: time.Since(start)}
}

func isVerificationTool(name string) bool {
	return name == "verify" || name == "run_checks"
}

func isMutatingTool(tc llm.ToolCall) bool {
	switch tc.Name {
	case "write", "edit", "apply_patch":
		return true
	case "bash":
		return tools.MayMutate(toolArg(tc, "command"))
	}
	return false
}

// verificationBlocked stops repeated checks against an unchanged workspace.
// A check after a real mutation is allowed again.
func (a *Agent) verificationBlocked(tc llm.ToolCall) string {
	if !isVerificationTool(tc.Name) {
		return ""
	}
	a.budgetMu.Lock()
	defer a.budgetMu.Unlock()
	if a.verificationPassed {
		return "error: verification already passed for the current workspace. Do not run another check; report the result or the remaining risk."
	}
	if a.MaxVerifyCalls > 0 && a.verifySinceChange >= a.MaxVerifyCalls {
		return fmt.Sprintf("error: verification budget exhausted (%d checks since the last change). Report the last result or the exact failure.", a.MaxVerifyCalls)
	}
	a.verifySinceChange++
	return ""
}

func (a *Agent) finishVerification(name, content string, execErr error) string {
	passed := false
	switch {
	case execErr == nil && name == "run_checks":
		var r struct {
			Passed bool `json:"passed"`
		}
		if json.Unmarshal([]byte(content), &r) == nil {
			passed = r.Passed
		} else {
			passed = !strings.Contains(content, `"passed": false`) && !strings.Contains(content, `"passed": "false"`)
		}
	case execErr == nil:
		passed = true
	case strings.Contains(execErr.Error(), "no checks detected"):
		passed = true
		content = "[no project checks detected; do not re-run verification]\n" + content
	}
	if passed {
		a.budgetMu.Lock()
		a.verificationPassed = true
		a.budgetMu.Unlock()
		content = "[verification passed — stop re-checking unless a named requirement failed]\n" + content
	}
	return content
}

func (a *Agent) resetVerification() {
	a.budgetMu.Lock()
	a.verificationPassed = false
	a.verifySinceChange = 0
	a.budgetMu.Unlock()
}

func isInspectionCall(tc llm.ToolCall) bool {
	if tc.Name == "read" {
		return true
	}
	if tc.Name == "bash" {
		return !tools.MayMutate(toolArg(tc, "command"))
	}
	return false
}

// inspectionBlocked stops repeated read-only checks of a produced artifact.
// A real mutation resets the budget, so fixing a failed check is allowed.
func (a *Agent) inspectionBlocked(tc llm.ToolCall) string {
	a.budgetMu.Lock()
	defer a.budgetMu.Unlock()
	if isMutatingTool(tc) {
		a.inspectCalls = 0
		if target := artifactTarget(tc); target != "" {
			a.artifactActive = target
		}
		return ""
	}
	if a.artifactActive == "" || a.MaxInspectCalls <= 0 || !isInspectionCall(tc) {
		return ""
	}
	a.inspectCalls++
	if a.inspectCalls > a.MaxInspectCalls {
		return fmt.Sprintf("error: %s has been inspected %d times without a change. Stop checking: report the result or the exact remaining mismatch.", a.artifactActive, a.MaxInspectCalls)
	}
	return ""
}

// budgetBlocked enforces the per-tool call budget and the per-artifact attempt
// budget. It runs before the tool, so a blocked regeneration costs nothing.
func (a *Agent) budgetBlocked(tc llm.ToolCall) string {
	a.budgetMu.Lock()
	defer a.budgetMu.Unlock()
	if a.toolCalls == nil {
		a.toolCalls = map[string]int{}
	}
	a.toolCalls[tc.Name]++
	if limit := a.MaxToolCalls[tc.Name]; limit > 0 && a.toolCalls[tc.Name] > limit {
		return fmt.Sprintf("error: %s call budget exhausted for this run (%d calls). Stop and report the best result.", tc.Name, limit)
	}
	if target := artifactTarget(tc); target != "" && a.MaxAttempts > 0 {
		if a.artifactAttempts == nil {
			a.artifactAttempts = map[string]int{}
		}
		a.artifactAttempts[target]++
		if a.artifactAttempts[target] > a.MaxAttempts {
			return fmt.Sprintf("error: %s has already been attempted %d times for %s. Stop regenerating: keep the best result and report any remaining mismatch.", tc.Name, a.MaxAttempts, target)
		}
	}
	return ""
}

// artifactSettleNote tells the model that this is its last allowed attempt at
// an artifact, so it can settle instead of starting another regeneration.
func (a *Agent) artifactSettleNote(tc llm.ToolCall, content string) string {
	target := artifactTarget(tc)
	if target == "" || a.MaxAttempts <= 0 {
		return content
	}
	a.budgetMu.Lock()
	n := a.artifactAttempts[target]
	a.budgetMu.Unlock()
	if n == a.MaxAttempts {
		return content + fmt.Sprintf("\n\n[attempt %d of %d for %s — if this is close enough, stop and report the best result]", n, a.MaxAttempts, target)
	}
	return content
}

// toolArg returns one argument of a tool call.
func toolArg(tc llm.ToolCall, key string) string {
	var m map[string]any
	_ = json.Unmarshal([]byte(tc.Arguments), &m)
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

var artifactPathPattern = regexp.MustCompile(`(?i)[\w./~-]+\.(?:mp3|wav|m4a|aac|ogg|flac|mp4|webm|mov|m4v|png|jpe?g|gif|webp|svg|pdf)\b`)

// artifactTarget identifies a media artifact a call is about to produce. It
// intentionally ignores source files and read-only calls so ordinary edits do
// not count against the attempt budget.
func artifactTarget(tc llm.ToolCall) string {
	switch tc.Name {
	case "bash":
		command := toolArg(tc, "command")
		if command == "" || !tools.MayMutate(command) {
			return ""
		}
		matches := artifactPathPattern.FindAllString(command, -1)
		if len(matches) > 0 {
			// The last media path is normally the output; ffmpeg-style
			// commands put the input first.
			return matches[len(matches)-1]
		}
		if out := documentArtifact(command); out != "" {
			return out
		}
	case "write", "edit":
		for _, key := range []string{"path", "file_path"} {
			if path := toolArg(tc, key); artifactPathPattern.MatchString(path) {
				return path
			}
		}
	case "apply_patch":
		return artifactPathPattern.FindString(tc.Arguments)
	}
	for _, key := range []string{"output", "output_path", "target"} {
		if path := toolArg(tc, key); artifactPathPattern.MatchString(path) {
			return path
		}
	}
	return ""
}

var (
	texPathPattern = regexp.MustCompile(`(?i)[\w./~-]+\.tex\b`)
	typPathPattern = regexp.MustCompile(`(?i)[\w./~-]+\.typ\b`)
)

// documentArtifact infers the PDF a LaTeX/Typst command will write when the
// command itself does not name the output file.
func documentArtifact(command string) string {
	lower := strings.ToLower(command)
	for _, name := range []string{"pdflatex", "xelatex", "lualatex", "latexmk", "tectonic"} {
		if strings.Contains(lower, name) {
			if matches := texPathPattern.FindAllString(command, -1); len(matches) > 0 {
				src := matches[len(matches)-1]
				return strings.TrimSuffix(src, filepath.Ext(src)) + ".pdf"
			}
		}
	}
	if strings.Contains(lower, "typst") && strings.Contains(lower, "compile") {
		if matches := typPathPattern.FindAllString(command, -1); len(matches) > 0 {
			src := matches[len(matches)-1]
			return strings.TrimSuffix(src, filepath.Ext(src)) + ".pdf"
		}
	}
	return ""
}

// spillDir is where large tool results are written for the model to read.
func (a *Agent) spillDir() string {
	if a.Env == nil || a.Env.Dir == "" {
		return ""
	}
	return filepath.Join(a.Env.Dir, ".wombat", "spill")
}

// request builds the provider request for this turn.
// request builds the provider request for this turn. The volatile state
// note (todo list) rides as a trailing user message so the system prompt
// stays byte-stable and the provider's prompt cache keeps its prefix.
func (a *Agent) request(system string, tools []llm.Tool) llm.Request {
	a.hostMu.Lock()
	a.hostSeen = map[string]int{}
	a.hostCalls = 0
	a.hostMu.Unlock()

	execHost := func(ctx context.Context, name string, args json.RawMessage) (string, error) {
		for _, t := range tools {
			if t.Name == name {
				return a.executeHostTool(ctx, name, args)
			}
		}
		return "", fmt.Errorf("unknown tool %q", name)
	}
	req := llm.Request{
		Model:        a.Model,
		System:       system,
		Messages:     a.requestMessagesWithState(),
		Tools:        tools,
		NumCtx:       a.NumCtx,
		MaxTokens:    a.MaxTokens,
		Reasoning:    a.Reasoning,
		SessionID:    a.Sess.ID(),
		ToolExecutor: execHost,
		OnReasoning:  a.Hooks.OnReasoning,
		OnReset:      a.Hooks.OnReset,
		OnRetry:      a.Hooks.OnRetry,
	}
	if a.Env != nil {
		req.Cwd = a.Env.Dir
	}
	return req
}

// requestMessagesWithState appends the per-step state note after the
// history. Anthropic merges consecutive user turns and OpenAI accepts a
// user message after tool results, so every provider takes this shape.
func (a *Agent) requestMessagesWithState() []llm.Message {
	msgs := a.requestMessages()
	if a.Solo || a.Env == nil {
		return msgs
	}
	if note := strings.TrimSpace(a.Env.TodoNote()); note != "" {
		msgs = append(msgs, llm.Message{Role: "user", Content: "[Task state]\n" + note})
	}
	return msgs
}

// Steer queues a user message for the running loop. The message is
// appended between steps, after the current tool batch has committed, so
// tool_call/tool_result pairing is never broken. A message that arrives
// after the run ends is ignored.
func (a *Agent) Steer(msg string) {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return
	}
	a.steerMu.Lock()
	a.steer = append(a.steer, msg)
	a.steerMu.Unlock()
}

// drainSteer appends queued steering messages to the session, once per
// step, before the model request is built.
func (a *Agent) drainSteer() {
	a.steerMu.Lock()
	msgs := a.steer
	a.steer = nil
	a.steerMu.Unlock()
	for _, m := range msgs {
		if err := a.Sess.Append(llm.Message{Role: "user", Content: m}); err != nil {
			continue
		}
		a.Trace.Emit("steer", map[string]any{"chars": len(m)})
	}
}

// reasoningRejected reports whether the provider rejected the request
// because an assistant turn is missing reasoning_content. This is specific to
// thinking-mode APIs; not every provider needs it.
func reasoningRejected(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return (strings.Contains(msg, "reasoning_content") || strings.Contains(msg, "reasoning content")) &&
		(strings.Contains(msg, "must be passed back") || strings.Contains(msg, "thinking mode"))
}

// repairMissingReasoning removes assistant turns that have no reasoning text.
// Some thinking-mode gateways require the original reasoning to be replayed
// and cannot accept a turn without it. Removing the turn (and any tool results
// belonging to it) is the only safe repair when the text was never captured.
func (a *Agent) repairMissingReasoning() (bool, string) {
	msgs := a.Sess.Messages
	removedCalls := map[string]bool{}
	kept := make([]llm.Message, 0, len(msgs))
	removed := 0
	for _, m := range msgs {
		if m.Role == "assistant" && strings.TrimSpace(m.Reasoning) == "" && len(m.ReasoningItems) == 0 {
			removed++
			for _, tc := range m.ToolCalls {
				removedCalls[tc.ID] = true
			}
			continue
		}
		if m.Role == "tool" && removedCalls[m.ToolCallID] {
			continue
		}
		kept = append(kept, m)
	}
	if removed == 0 {
		return false, ""
	}
	a.Sess.Messages = kept
	_ = a.Sess.Flush()
	return true, fmt.Sprintf("The provider requires reasoning_content to be replayed, so I removed %d assistant turn(s) whose reasoning was not captured. Please continue.", removed)
}

func joinNotes(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	default:
		return a + " " + b
	}
}

// repairHistory fixes a history the provider refused, so the session is usable
// again instead of failing the same way on every later prompt.
//
// It removes what a provider commonly rejects: images sent to a text-only
// model, an assistant turn whose tool calls were never answered, and tool
// results with no matching call.
func (a *Agent) repairHistory() (bool, string) {
	msgs := a.Sess.Messages
	changed := false
	notes := make([]string, 0, 3)

	// 1. images a text-only model cannot take
	vision := a.supportsImages()
	for i := range msgs {
		if len(msgs[i].Attachments) == 0 {
			continue
		}
		changed = true
		if vision {
			continue
		}
		names := make([]string, 0, len(msgs[i].Attachments))
		for _, at := range msgs[i].Attachments {
			names = append(names, at.Name)
		}
		notes = append(notes, "removed "+strings.Join(names, ", ")+" from the conversation because this model cannot see images")
		msgs[i].Attachments = nil
		msgs[i].Content = strings.TrimSpace(msgs[i].Content + " (the image was removed: this model cannot see images)")
	}

	// 2. tool calls without results, and results without calls
	answered := map[string]bool{}
	for _, m := range msgs {
		for _, tc := range m.ToolCalls {
			answered[tc.ID] = false
		}
	}
	for _, m := range msgs {
		if m.Role != "tool" {
			continue
		}
		if _, ok := answered[m.ToolCallID]; !ok {
			continue
		}
		answered[m.ToolCallID] = true
	}
	kept := make([]llm.Message, 0, len(msgs))
	for _, m := range msgs {
		if m.Role == "tool" {
			if state, ok := answered[m.ToolCallID]; !ok || !state {
				changed = true
				notes = append(notes, "dropped a tool result that did not match any call")
				continue
			}
		}
		if m.Role == "assistant" && len(m.ToolCalls) > 0 {
			missing := false
			for _, tc := range m.ToolCalls {
				if !answered[tc.ID] {
					missing = true
				}
			}
			if missing {
				changed = true
				notes = append(notes, "dropped an unfinished tool call")
				continue
			}
		}
		kept = append(kept, m)
	}
	if changed {
		a.Sess.Messages = kept
		_ = a.Sess.Flush()
	}
	if len(notes) == 0 {
		return false, ""
	}
	return true, "The previous request was rejected and I repaired the conversation (" +
		strings.Join(notes, "; ") + "). Please continue."
}

// dropLastExchange removes the newest assistant turn and the results that
// belong to it. It is the last resort when the provider still refuses the
// history: the session stays usable, and the next prompt starts from
// something the provider accepts.
func (a *Agent) dropLastExchange() (bool, string) {
	msgs := a.Sess.Messages
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != "assistant" {
			continue
		}
		end := i + 1
		for end < len(msgs) && msgs[end].Role == "tool" {
			end++
		}
		if end < len(msgs) && msgs[end].Role == "user" && len(msgs[end].Attachments) > 0 {
			end++
		}
		a.Sess.Messages = append(append([]llm.Message{}, msgs[:i]...), msgs[end:]...)
		_ = a.Sess.Flush()
		return true, "The last exchange was rejected by the provider, so I dropped it. Please continue from where we left off."
	}
	return false, ""
}

// requestMessages returns the history to send. The reasoning of older turns
// is only dropped when the user asked for it: some gateways reject a
// request whose thinking turns are missing their reasoning.
func (a *Agent) requestMessages() []llm.Message {
	if !a.TrimReasoning {
		return a.Sess.Messages
	}
	return llm.TrimStaleReasoning(a.Sess.Messages)
}

// supportsImages reports whether the active provider/model can see images.
// The provider's published metadata wins over the built-in model families.
func (a *Agent) supportsImages() bool {
	name := ""
	if a.Provider != nil {
		name = a.Provider.Name()
	}
	return tokens.SupportsImagesFor(name, a.Model)
}

// appendMedia attaches files a tool produced to a user message, so the model
// receives them as images the way a pasted image arrives.
//
// A model that cannot see images must not be sent one: the provider rejects
// the whole request. For those, the file is described in words instead.
func (a *Agent) appendMedia(media []tools.Media) error {
	if !a.supportsImages() {
		parts := make([]string, 0, len(media))
		for _, m := range media {
			note := ""
			if m.Note != "" {
				note = " (" + m.Note + ")"
			}
			location := ""
			if m.Path != "" {
				location = " at " + m.Path
			}
			parts = append(parts, fmt.Sprintf("%s is an image (%s, %d bytes)%s%s", m.Name, m.MIME, mediaSize(m), location, note))
		}
		content := "I read " + strings.Join(parts, ", and ") + ". This model cannot see images, so I cannot " +
			"look at them. Use the file directly (a tool that reads its metadata, or a command) if you need facts about it."
		return a.Sess.Append(llm.Message{Role: "user", Content: content})
	}
	names := make([]string, 0, len(media))
	missing := make([]string, 0, len(media))
	attachments := make([]llm.Attachment, 0, len(media))
	for _, m := range media {
		att := llm.Attachment{
			Kind: "image", MIME: m.MIME, Name: m.Name, Path: m.Path,
			Size: mediaSize(m), Data: m.Data,
		}
		if len(att.Data) == 0 && att.Path != "" {
			// Keep a copy in the session store. The original is often a
			// temporary screenshot or generated file that the agent deletes
			// as cleanup; history must not depend on it still existing.
			stored, err := a.Sess.StoreAttachment(att.Path)
			if err != nil {
				missing = append(missing, att.Name)
				continue
			}
			if att.MIME != "" {
				stored.MIME = att.MIME
			}
			if att.Name != "" {
				stored.Name = att.Name
			}
			if stored.Size == 0 {
				stored.Size = att.Size
			}
			att = stored
		}
		names = append(names, att.Name)
		attachments = append(attachments, att)
	}
	content := "I could not attach the image I read."
	if len(names) > 0 {
		content = "I read " + strings.Join(names, ", ") + ". Look at the attached image and continue."
	}
	if len(missing) > 0 {
		content += " " + strings.Join(missing, ", ") + " could not be attached because the file was already gone."
	}
	return a.Sess.Append(llm.Message{Role: "user", Content: content, Attachments: attachments})
}

// mediaSize is the byte length of a tool image, whether it is in memory or on
// disk.
func mediaSize(m tools.Media) int64 {
	if m.Size > 0 {
		return m.Size
	}
	if len(m.Data) > 0 {
		return int64(len(m.Data))
	}
	return fileSize(m.Path)
}

// fileSize is the size of a file, or zero when it cannot be read.
func fileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}

func (a *Agent) execTool(ctx context.Context, tc llm.ToolCall) (string, error) {
	for _, tool := range a.Tools {
		if tool.Name() == tc.Name {
			return tool.Run(ctx, json.RawMessage(tc.Arguments), a.Env)
		}
	}
	names := make([]string, 0, len(a.Tools))
	for _, tool := range a.Tools {
		names = append(names, tool.Name())
	}
	return "", fmt.Errorf("unknown tool %q; available tools: %s", tc.Name, strings.Join(names, ", "))
}

// executeHostTool runs one tool for a provider that drives its own tool loop,
// such as the Claude Code bridge. The provider only sees text results; the
// tool still goes through Wombat's permission gate, hooks, and trace, and its
// output is redacted and truncated the same way as a normal call.
func (a *Agent) executeHostTool(ctx context.Context, name string, args json.RawMessage) (string, error) {
	a.hostMu.Lock()
	a.hostCalls++
	callID := fmt.Sprintf("host_%d", a.hostCalls)
	if a.hostSeen == nil {
		a.hostSeen = map[string]int{}
	}
	key := normalizedCallKey(name, string(args))
	a.hostSeen[key]++
	blocked := a.hostSeen[key] > maxRepeatedToolCall
	a.hostMu.Unlock()

	tc := llm.ToolCall{ID: callID, Name: name, Arguments: string(args)}
	if a.Hooks.OnTool != nil {
		a.Hooks.OnTool(name, toolDetail(tc))
	}
	r := a.callTool(ctx, tc, blocked)
	a.recordHostTool(tc, r.content)
	a.Trace.Emit("tool_end", map[string]any{
		"name": name, "duration_ms": r.duration.Milliseconds(),
		"result_bytes": len(r.content),
	})
	if a.Hooks.OnToolResult != nil {
		a.Hooks.OnToolResult(name, r.content, r.duration)
	}
	return r.content, nil
}

// recordHostTool keeps the session's tool_call/tool_result pairing valid for
// the next turn. The provider already has the result it needs; this copy is
// only for Wombat's history and the rendered transcript.
func (a *Agent) recordHostTool(tc llm.ToolCall, content string) {
	if a.Sess == nil {
		return
	}
	_ = a.Sess.Append(llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{tc}})
	_ = a.Sess.Append(llm.Message{Role: "tool", ToolCallID: tc.ID, Name: tc.Name, Content: content})
}

func toolDetail(tc llm.ToolCall) string {
	var m map[string]any
	_ = json.Unmarshal([]byte(tc.Arguments), &m)
	pick := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := m[k].(string); ok && v != "" {
				return v
			}
		}
		return ""
	}
	switch tc.Name {
	case "bash":
		return pick("command")
	case "write", "edit", "read", "apply_patch", "lsp", "verify":
		if v := pick("path"); v != "" {
			return v
		}
		return pick("action", "kind", "name")
	case "browser":
		return pick("action", "url", "selector")
	case "glob", "grep":
		return pick("pattern")
	case "job_output", "job_kill":
		return pick("id")
	default:
		return ""
	}
}

// interruptionMessage distinguishes a real user interrupt from a worker
// timeout or a budget-driven cancellation.
func interruptionMessage(ctx context.Context) string {
	cause := context.Cause(ctx)
	if cause == nil || errors.Is(cause, context.Canceled) {
		return "interrupted by user"
	}
	return cause.Error()
}
