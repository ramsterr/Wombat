package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/ramsterr/Wombat/internal/llm"
	"github.com/ramsterr/Wombat/internal/tokens"
)

const (
	// protectToolTokens caps how many recent tool-output tokens stay
	// verbatim; older ones become masking candidates.
	protectToolTokens = 200000
	// minProtectToolTokens keeps a floor for small windows.
	minProtectToolTokens = 4000
	minReclaim           = 20000
	keepVerbatim         = 60000
	// minKeepVerbatim keeps a floor for small windows.
	minKeepVerbatim = 8000
	compactReserve  = 20000
	compactSafety   = 13000
)

// lastAssistantIndex is the newest assistant turn. Reasoning trimming keeps
// that turn's thinking in the request, so it still counts toward history.
func lastAssistantIndex(msgs []llm.Message) int {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "assistant" {
			return i
		}
	}
	return -1
}

// messageHistoryTokens is the one accounting used by both the context report
// and the compaction split. Counting only content here was the bug that let a
// reasoning-heavy tail survive a summary and report almost no reduction.
func (a *Agent) messageHistoryTokens(m llm.Message, index, lastAssistant int) int {
	total := tokens.Estimate(m.Content) + 6
	if !a.TrimReasoning || index == lastAssistant {
		total += tokens.Estimate(m.Reasoning)
	}
	for _, at := range m.Attachments {
		total += attachmentTokens(at)
	}
	for _, tc := range m.ToolCalls {
		total += tokens.Estimate(tc.Name) + tokens.Estimate(tc.Arguments) + 4
	}
	return total
}

func (a *Agent) historyTokens() int {
	total := 0
	last := lastAssistantIndex(a.Sess.Messages)
	for i, m := range a.Sess.Messages {
		total += a.messageHistoryTokens(m, i, last)
	}
	return int(float64(total)*a.tokenEstimateScale() + 0.5)
}

func summaryReclaimFloor(before int) int {
	floor := before / 20
	if floor < 1000 {
		floor = 1000
	}
	return floor
}

// protectToolTokensFor is the verbatim tool-output budget. It scales with
// the context window - a fifth of it - clamped to the legacy bounds, so
// masking becomes the primary compaction strategy on long runs instead of
// the LLM summarizer.
func (a *Agent) protectToolTokensFor() int {
	if a.ContextWindow <= 0 {
		return protectToolTokens
	}
	p := a.ContextWindow / 5
	if p < minProtectToolTokens {
		p = minProtectToolTokens
	}
	if p > protectToolTokens {
		p = protectToolTokens
	}
	return p
}

// keepVerbatimTokens is the recent-history budget the summarizer keeps
// word-for-word. It scales with the context window so small windows still
// summarize while large ones keep a useful recency window.
func (a *Agent) keepVerbatimTokens() int {
	if a.ContextWindow <= 0 {
		return keepVerbatim
	}
	v := a.ContextWindow / 3
	if v < minKeepVerbatim {
		v = minKeepVerbatim
	}
	if v > keepVerbatim {
		v = keepVerbatim
	}
	if a.CompactAt > 0 {
		cap := a.CompactAt / 2
		if cap < 2000 {
			cap = 2000
		}
		if v > cap {
			v = cap
		}
	}
	return v
}

func attachmentTokens(a llm.Attachment) int {
	switch a.Kind {
	case "image":
		return 1200
	case "video":
		return 4000
	case "audio":
		return 1000
	default:
		return 1500
	}
}

func (a *Agent) maybeCompact(ctx context.Context) {
	if a.CompactAuto != nil && !*a.CompactAuto {
		return
	}
	trigger := a.compactionTrigger()
	historyBefore := a.historyTokens()
	before := historyBefore
	if a.lastMeasuredInput > before {
		before = a.lastMeasuredInput
	}
	if before <= trigger {
		return
	}
	// A previous summary that reclaimed almost nothing should not be paid
	// for again until the history actually grows.
	if a.compactNoopAt > 0 && historyBefore <= a.compactNoopAt+1000 {
		return
	}
	a.prepMu.Lock()
	prepared, state, split := a.prepSummary, a.prepState, a.prepSplit
	if prepared != "" {
		a.prepSummary, a.prepState, a.prepSplit = "", "", 0
		a.prepGeneration++
	}
	a.prepMu.Unlock()
	if prepared != "" && split > 0 && split <= len(a.Sess.Messages) {
		tailTokens := 0
		last := lastAssistantIndex(a.Sess.Messages)
		scale := a.tokenEstimateScale()
		for i := split; i < len(a.Sess.Messages); i++ {
			tailTokens += int(float64(a.messageHistoryTokens(a.Sess.Messages[i], i, last))*scale + 0.5)
		}
		if tailTokens > a.keepVerbatimTokens() {
			// The prepared summary covered a smaller history; using it now
			// would leave a tail large enough to trigger another summary.
			prepared = ""
		}
	}
	if prepared != "" && split > 0 && split <= len(a.Sess.Messages) {
		newMsgs := []llm.Message{{
			Role:    "user",
			Content: "[Conversation summary]\n" + prepared + "\n[End of summary — continue from here.]",
		}}
		if state != "" {
			newMsgs = append(newMsgs, llm.Message{Role: "user", Content: "[Durable state]\n" + state})
		}
		newMsgs = append(newMsgs, a.Sess.Messages[split:]...)
		if err := a.Sess.ReplaceMessages(newMsgs); err == nil {
			after := a.historyTokens()
			if historyBefore-after < summaryReclaimFloor(historyBefore) {
				a.compactNoopAt = after
				a.Trace.Emit("compact_noop", map[string]any{"kind": "summarize", "before": historyBefore, "after": after})
				return
			}
			a.compactNoopAt = 0
			a.lastMeasuredInput = 0
			a.Trace.Emit("compact", map[string]any{"kind": "summarize", "before": historyBefore, "after": after})
			if a.Hooks.OnCompact != nil {
				a.Hooks.OnCompact("summarize", before, after)
			}
			return
		}
	}
	reclaimed := a.pruneToolOutputs()
	if reclaimed > 0 {
		a.compactNoopAt = 0
		if a.Hooks.OnCompact != nil {
			a.Hooks.OnCompact("prune", before, a.historyTokens())
		}
	}
	if a.historyTokens() <= trigger {
		return
	}
	mid := a.historyTokens()
	if err := a.summarize(ctx, ""); err != nil {
		a.Trace.Emit("compact_error", map[string]any{"kind": "summarize", "error": err.Error()})
		if a.Hooks.OnCompactError != nil {
			a.Hooks.OnCompactError("summarize", err)
		}
		return
	}
	after := a.historyTokens()
	if mid-after < summaryReclaimFloor(mid) {
		a.compactNoopAt = after
		a.Trace.Emit("compact_noop", map[string]any{"kind": "summarize", "before": mid, "after": after})
		return
	}
	a.compactNoopAt = 0
	a.lastMeasuredInput = 0
	a.Trace.Emit("compact", map[string]any{"kind": "summarize", "before": mid, "after": after})
	if a.Hooks.OnCompact != nil {
		a.Hooks.OnCompact("summarize", mid, after)
	}
}

func (a *Agent) compactionTrigger() int {
	base := a.fixedCompactionTrigger()
	if a.CompactPolicy != "adaptive" {
		return base
	}
	return a.adaptiveCompactionTrigger(base)
}

func (a *Agent) fixedCompactionTrigger() int {
	trigger := a.ContextWindow - compactReserve - compactSafety
	if a.CompactAt > 0 && a.CompactAt < trigger {
		trigger = a.CompactAt
	}
	if trigger < 1000 {
		trigger = a.ContextWindow / 2
	}
	return trigger
}

// adaptiveCompactionTrigger moves the fixed threshold inside a bounded band.
// Cached input is cheap, so a high cache hit rate raises the threshold;
// uncached/growing input and a half-used token budget lower it. The band and
// hysteresis keep the policy from oscillating or compacting destructively.
func (a *Agent) adaptiveCompactionTrigger(base int) int {
	if base <= 0 {
		return base
	}
	u := a.Usage()
	if u.In <= 0 {
		return base
	}
	candidate := base
	cacheRatio := float64(u.Cached) / float64(u.In)
	switch {
	case cacheRatio > 0.85:
		candidate += base * 15 / 100
	case cacheRatio < 0.5:
		candidate -= base * 15 / 100
	}
	if a.prevMeasuredInput > 0 && a.lastMeasuredInput > a.prevMeasuredInput {
		growth := a.lastMeasuredInput - a.prevMeasuredInput
		if growth > base/10 {
			candidate -= base * 10 / 100
		}
	}
	if a.TokenBudget > 0 {
		used := u.Total() - a.runStartTokens
		if used < 0 {
			used = 0
		}
		switch {
		case used*4 >= a.TokenBudget*3:
			candidate -= base * 40 / 100
		case used*2 >= a.TokenBudget:
			candidate -= base * 20 / 100
		}
	}
	min := base / 2
	if min < 16000 {
		min = 16000
	}
	if min > base {
		min = base
	}
	max := base + base/2
	if modelMax := a.ContextWindow - compactReserve - compactSafety; modelMax > 0 && max > modelMax {
		max = modelMax
	}
	if max < base {
		max = base
	}
	if candidate < min {
		candidate = min
	}
	if candidate > max {
		candidate = max
	}
	if a.compactCurrent > 0 && absInt(candidate-a.compactCurrent) < base/10 {
		return a.compactCurrent
	}
	if candidate != a.compactCurrent {
		a.Trace.Emit("compact_policy", map[string]any{
			"base": base, "current": candidate, "cache_ratio": cacheRatio,
			"measured": a.lastMeasuredInput, "previous": a.prevMeasuredInput,
			"token_budget": a.TokenBudget,
		})
		a.compactCurrent = candidate
	}
	return candidate
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// maybePrepareSummary starts a background summary before the compaction
// trigger so the expensive model call is already done when it fires.
func (a *Agent) maybePrepareSummary(ctx context.Context) {
	if !a.CompactBackground || a.CompactAt <= 0 {
		return
	}
	if a.CompactAuto != nil && !*a.CompactAuto {
		return
	}
	trigger := a.compactionTrigger()
	before := a.historyTokens()
	if a.lastMeasuredInput > before {
		before = a.lastMeasuredInput
	}
	if trigger <= 0 || before < trigger*4/5 {
		return
	}
	a.prepMu.Lock()
	if a.prepInFlight || a.prepSummary != "" {
		a.prepMu.Unlock()
		return
	}
	msgs := append([]llm.Message(nil), a.Sess.Messages...)
	split := a.summarySplit(msgs)
	if split == 0 {
		a.prepMu.Unlock()
		return
	}
	a.prepInFlight = true
	gen := a.prepGeneration
	a.prepMu.Unlock()
	go func() {
		summary, state, err := a.buildSummary(ctx, msgs[:split], "")
		a.prepMu.Lock()
		a.prepInFlight = false
		if err == nil && a.prepGeneration == gen {
			a.prepSummary, a.prepState, a.prepSplit = summary, state, split
		}
		a.prepMu.Unlock()
	}()
}

func (a *Agent) CompactNow(ctx context.Context) error {
	return a.CompactNowFocus(ctx, "")
}

// CompactNowFocus compacts immediately and passes user guidance to the
// summarizer. It backs `/compact <focus>`.
func (a *Agent) CompactNowFocus(ctx context.Context, focus string) error {
	before := a.historyTokens()
	a.pruneToolOutputs()
	if a.historyTokens() < before && a.Hooks.OnCompact != nil {
		a.Hooks.OnCompact("prune", before, a.historyTokens())
	}
	mid := a.historyTokens()
	if err := a.summarize(ctx, focus); err != nil {
		if mid < before {
			return nil
		}
		return err
	}
	a.lastMeasuredInput = 0
	a.compactNoopAt = 0
	after := a.historyTokens()
	a.Trace.Emit("compact", map[string]any{"kind": "summarize", "before": mid, "after": after, "manual": true})
	if a.Hooks.OnCompact != nil {
		a.Hooks.OnCompact("summarize", mid, after)
	}
	return nil
}

func (a *Agent) pruneToolOutputs() int {
	msgs := a.Sess.Messages
	protectFrom := 0
	userSeen := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "user" {
			userSeen++
			if userSeen >= 2 {
				protectFrom = i
				break
			}
		}
	}
	// The arguments of every call are kept so a masked output can say how
	// to get the full text back.
	argsByID := map[string]string{}
	for _, m := range msgs {
		for _, tc := range m.ToolCalls {
			argsByID[tc.ID] = tc.Arguments
		}
	}
	type candidate struct {
		idx   int
		tok   int
		rerun string
	}
	var cands []candidate
	toolTok := 0
	reclaim := 0
	protect := a.protectToolTokensFor()
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Role != "tool" {
			continue
		}
		t := tokens.Estimate(m.Content)
		if i >= protectFrom || toolTok < protect {
			toolTok += t
			continue
		}
		// Failure output is the feedback the model needs to adjust; masking
		// it would erase the reason the last attempt went wrong.
		if strings.HasPrefix(m.Content, "error:") {
			continue
		}
		if len(m.Content) > 200 {
			rerun := m.Name
			if args := strings.TrimSpace(argsByID[m.ToolCallID]); args != "" {
				rerun += " " + clip(args, 160)
			}
			cands = append(cands, candidate{idx: i, tok: t, rerun: rerun})
			reclaim += t - 48
		}
	}
	if reclaim < minReclaim {
		return 0
	}
	for _, c := range cands {
		msgs[c.idx].Content = fmt.Sprintf(
			"[elided tool output: ~%d tokens removed — re-run %s to see it again]", c.tok, c.rerun)
	}
	_ = a.Sess.Flush()
	return reclaim
}

// summarySplit returns the first message that should stay verbatim. Zero means
// there is nothing older to summarize.
func (a *Agent) summarySplit(msgs []llm.Message) int {
	split := len(msgs)
	acc := 0
	crossed := false
	keep := a.keepVerbatimTokens()
	last := lastAssistantIndex(msgs)
	scale := a.tokenEstimateScale()
	for i := len(msgs) - 1; i >= 0; i-- {
		acc += int(float64(a.messageHistoryTokens(msgs[i], i, last))*scale + 0.5)
		if acc >= keep {
			split = i + 1
			crossed = true
			break
		}
	}
	// If the whole history fits in the verbatim budget there is nothing
	// older to summarize.
	if len(msgs) == 0 || !crossed {
		return 0
	}
	if split >= len(msgs) {
		// The newest message alone exceeds the verbatim budget. Keep it as
		// the tail and summarize everything before it instead of giving up.
		split = len(msgs) - 1
	}
	for split > 0 && msgs[split].Role == "tool" {
		split--
	}
	if split <= 0 || split >= len(msgs) {
		return 0
	}
	// The tail may start at a user message or at an assistant turn. A single
	// long user turn with many tool/assistant steps has no later user
	// boundary, so requiring one would disable summarization entirely.
	if msgs[split].Role != "user" && msgs[split].Role != "assistant" {
		return 0
	}
	return split
}

func (a *Agent) buildSummary(ctx context.Context, msgs []llm.Message, focus string) (string, string, error) {
	transcript := renderTranscriptForSummary(msgs, a.ContextWindow)
	prompt := "Summarize this coding session so a fresh context can continue seamlessly. " +
		"Be dense and factual. Use exactly these headings, skipping empty ones:\n" +
		"## Goal\n## User instructions and preferences\n## Codebase discoveries (paths, symbols)\n" +
		"## Decisions and why\n## Work completed (files touched)\n" +
		"## Failures (quote the exact failing command and error)\n## Remaining todos\n" +
		"Output only the summary."
	if strings.TrimSpace(focus) != "" {
		prompt += "\n\nAdditional focus for the summary:\n" + strings.TrimSpace(focus)
	}
	prompt += "\n\n--- transcript ---\n" + transcript
	model := a.Model
	if a.CompactModel != "" {
		model = a.CompactModel
	}
	req := llm.Request{
		Model:     model,
		MaxTokens: a.compactSummaryTokens(),
		Messages:  []llm.Message{{Role: "user", Content: prompt}},
		SessionID: a.Sess.ID(),
	}
	var res *llm.Result
	var err error
	if a.CompactNative {
		if comp, ok := a.Provider.(llm.Compactor); ok {
			res, err = comp.Compact(ctx, req)
		} else {
			res, err = a.Provider.Chat(ctx, req, nil)
		}
	} else {
		res, err = a.Provider.Chat(ctx, req, nil)
	}
	if err != nil {
		return "", "", err
	}
	summary := strings.TrimSpace(res.Content)
	if summary == "" {
		return "", "", fmt.Errorf("empty summary")
	}
	return summary, durableState(msgs), nil
}

func (a *Agent) summarize(ctx context.Context, focus string) error {
	msgs := a.Sess.Messages
	split := a.summarySplit(msgs)
	if split == 0 {
		return nil
	}
	summary, state, err := a.buildSummary(ctx, msgs[:split], focus)
	if err != nil {
		return err
	}
	summaryMsg := llm.Message{
		Role:    "user",
		Content: "[Conversation summary]\n" + summary + "\n[End of summary — continue from here.]",
	}
	newMsgs := []llm.Message{summaryMsg}
	if state != "" {
		newMsgs = append(newMsgs, llm.Message{Role: "user", Content: "[Durable state]\n" + state})
	}
	newMsgs = append(newMsgs, msgs[split:]...)
	a.prepMu.Lock()
	a.prepSummary, a.prepState, a.prepSplit = "", "", 0
	a.prepGeneration++
	a.prepMu.Unlock()
	return a.Sess.ReplaceMessages(newMsgs)
}

// compactSummaryTokens is the summary output ceiling. The default is large
// enough to keep a detailed handoff for a long session.
func (a *Agent) compactSummaryTokens() int {
	if a.CompactSummaryTokens > 0 {
		return a.CompactSummaryTokens
	}
	return 8192
}

// renderTranscriptForSummary is the lossy transcript the summarizer sees. Its
// clips are much larger than the old summary path, and the total is bounded
// by the model window so the summary request itself cannot overflow.
func renderTranscriptForSummary(msgs []llm.Message, window int) string {
	var b strings.Builder
	for _, m := range msgs {
		switch m.Role {
		case "user":
			b.WriteString("user: " + clip(m.Content, 4000))
			for _, at := range m.Attachments {
				b.WriteString(" [attached " + at.Kind + ": " + at.Name + "]")
			}
			b.WriteString("\n")
		case "assistant":
			if m.Content != "" {
				b.WriteString("assistant: " + clip(m.Content, 4000) + "\n")
			}
			for _, tc := range m.ToolCalls {
				b.WriteString("assistant called " + tc.Name + " with " + clip(tc.Arguments, 2000) + "\n")
			}
		case "tool":
			b.WriteString("result(" + m.Name + "): " + clip(m.Content, 4000) + "\n")
		}
	}
	text := b.String()
	limit := window * 2
	if limit < 64*1024 {
		limit = 64 * 1024
	}
	if limit > 2_000_000 {
		limit = 2_000_000
	}
	if len(text) > limit {
		text = "…[earlier transcript omitted]…\n" + text[len(text)-limit:]
	}
	return text
}

// durableState keeps the file trail across compaction. The next request's
// [Task state] note already carries todos.
func durableState(msgs []llm.Message) string {
	seen := map[string]bool{}
	var files []string
	for _, m := range msgs {
		for _, tc := range m.ToolCalls {
			if path := toolCallPath(tc); path != "" && !seen[path] {
				seen[path] = true
				files = append(files, path)
			}
		}
	}
	if len(files) == 0 {
		return ""
	}
	if len(files) > 16 {
		files = files[len(files)-16:]
	}
	return "Files touched or read before compaction:\n- " + strings.Join(files, "\n- ")
}

func toolCallPath(tc llm.ToolCall) string {
	var m map[string]any
	if err := json.Unmarshal([]byte(tc.Arguments), &m); err != nil {
		return ""
	}
	for _, key := range []string{"path", "file_path", "file"} {
		if v, ok := m[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func renderTranscript(msgs []llm.Message) string {
	var b strings.Builder
	for _, m := range msgs {
		switch m.Role {
		case "user":
			b.WriteString("user: " + clip(m.Content, 1200))
			for _, at := range m.Attachments {
				b.WriteString(" [attached " + at.Kind + ": " + at.Name + "]")
			}
			b.WriteString("\n")
		case "assistant":
			if m.Content != "" {
				b.WriteString("assistant: " + clip(m.Content, 1200) + "\n")
			}
			for _, tc := range m.ToolCalls {
				b.WriteString("assistant called " + tc.Name + " with " + clip(tc.Arguments, 300) + "\n")
			}
		case "tool":
			b.WriteString("result(" + m.Name + "): " + clip(m.Content, 400) + "\n")
		}
	}
	return b.String()
}

func clip(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}
