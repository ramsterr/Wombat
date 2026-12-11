package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/ramsterr/Wombat/internal/llm"
	"github.com/ramsterr/Wombat/internal/session"
)

func TestCompactShortHistoryDoesNotPanic(t *testing.T) {
	sess, err := session.Create(t.TempDir(), "mock", "mock", "")
	if err != nil {
		t.Fatal(err)
	}
	_ = sess.Append(llm.Message{Role: "user", Content: "hello"})
	_ = sess.Append(llm.Message{Role: "assistant", Content: "hi"})
	prov := &fakeProvider{}
	a := &Agent{Provider: prov, Model: "mock", Sess: sess}
	if err := a.CompactNow(context.Background()); err != nil {
		t.Fatalf("compact should be a no-op on a short history: %v", err)
	}
	if prov.step != 0 {
		t.Fatalf("short history should not call the summarizer, got %d calls", prov.step)
	}
}

func TestHistoryTokensCountsRetainedReasoning(t *testing.T) {
	sess, err := session.Create(t.TempDir(), "mock", "mock", "")
	if err != nil {
		t.Fatal(err)
	}
	_ = sess.Append(llm.Message{Role: "user", Content: "one"})
	_ = sess.Append(llm.Message{Role: "assistant", Content: "first", Reasoning: "a long first thought"})
	_ = sess.Append(llm.Message{Role: "user", Content: "two"})
	_ = sess.Append(llm.Message{Role: "assistant", Content: "second", Reasoning: "another thought"})
	a := &Agent{Sess: sess, TrimReasoning: false}
	withReasoning := a.historyTokens()
	a.TrimReasoning = true
	trimmed := a.historyTokens()
	if withReasoning <= trimmed {
		t.Fatalf("retained reasoning should count towards the context: full=%d trimmed=%d", withReasoning, trimmed)
	}
}

func TestSummarySplitCountsReasoning(t *testing.T) {
	msgs := make([]llm.Message, 0, 40)
	for i := 0; i < 40; i++ {
		msgs = append(msgs, llm.Message{Role: "assistant", Content: "ok", Reasoning: strings.Repeat("x", 8000)})
	}
	a := &Agent{ContextWindow: 200_000, TrimReasoning: false}
	split := a.summarySplit(msgs)
	if split <= 0 || split >= len(msgs) {
		t.Fatalf("split = %d, want a real split for a reasoning-heavy history", split)
	}
}

func TestSummarySplitCountsToolArguments(t *testing.T) {
	msgs := make([]llm.Message, 0, 80)
	for i := 0; i < 80; i++ {
		msgs = append(msgs, llm.Message{Role: "assistant", Content: "ok", ToolCalls: []llm.ToolCall{{
			ID: "c", Name: "write", Arguments: strings.Repeat("x", 4000),
		}}})
	}
	a := &Agent{ContextWindow: 200_000}
	if split := a.summarySplit(msgs); split <= 0 {
		t.Fatalf("split = %d, want tool arguments to count toward the tail budget", split)
	}
}

func TestSummarySplitCountsAttachments(t *testing.T) {
	msgs := make([]llm.Message, 0, 60)
	for i := 0; i < 60; i++ {
		msgs = append(msgs, llm.Message{Role: "user", Attachments: []llm.Attachment{{Kind: "image", Name: "x.png"}}})
	}
	a := &Agent{ContextWindow: 200_000}
	if split := a.summarySplit(msgs); split <= 0 {
		t.Fatalf("split = %d, want attachments to count toward the tail budget", split)
	}
}

func TestSummarySplitHonorsTrimReasoning(t *testing.T) {
	msgs := make([]llm.Message, 0, 40)
	for i := 0; i < 40; i++ {
		msgs = append(msgs, llm.Message{Role: "assistant", Content: "ok", Reasoning: strings.Repeat("x", 8000)})
	}
	a := &Agent{ContextWindow: 200_000, TrimReasoning: true}
	if split := a.summarySplit(msgs); split != 0 {
		t.Fatalf("split = %d, want 0 because trimmed reasoning is not sent", split)
	}
}

type hugeSummaryProvider struct {
	calls int
}

func (p *hugeSummaryProvider) Name() string { return "huge-summary" }
func (p *hugeSummaryProvider) ListModels(context.Context) ([]string, error) {
	return []string{"huge-summary"}, nil
}
func (p *hugeSummaryProvider) Chat(context.Context, llm.Request, func(string)) (*llm.Result, error) {
	p.calls++
	return &llm.Result{Content: strings.Repeat("summary ", 20000)}, nil
}

func TestMaybeCompactStopsPayingForIneffectiveSummaries(t *testing.T) {
	t.Setenv("WOMBAT_HOME", t.TempDir())
	sess, err := session.Create(t.TempDir(), "huge-summary", "huge-summary", "")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if err := sess.Append(llm.Message{Role: "user", Content: strings.Repeat("y", 4000)}); err != nil {
			t.Fatal(err)
		}
	}
	prov := &hugeSummaryProvider{}
	a := &Agent{
		Provider: prov, Model: "huge-summary", Sess: sess,
		ContextWindow: 200_000, CompactAt: 10_000, CompactSummaryTokens: 100_000,
	}
	a.maybeCompact(context.Background())
	if prov.calls != 1 {
		t.Fatalf("summarizer calls = %d, want 1", prov.calls)
	}
	if a.compactNoopAt == 0 {
		t.Fatal("ineffective summary did not set the no-op guard")
	}
	a.maybeCompact(context.Background())
	if prov.calls != 1 {
		t.Fatalf("summarizer calls = %d, want the no-op guard to skip the second pass", prov.calls)
	}
}

type shortSummaryProvider struct{ calls int }

func (p *shortSummaryProvider) Name() string { return "short-summary" }
func (p *shortSummaryProvider) ListModels(context.Context) ([]string, error) {
	return []string{"short-summary"}, nil
}
func (p *shortSummaryProvider) Chat(context.Context, llm.Request, func(string)) (*llm.Result, error) {
	p.calls++
	return &llm.Result{Content: "short summary"}, nil
}

func TestMaybeCompactReclaimsReasoningHeavyHistory(t *testing.T) {
	t.Setenv("WOMBAT_HOME", t.TempDir())
	sess, err := session.Create(t.TempDir(), "short-summary", "short-summary", "")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 40; i++ {
		if err := sess.Append(llm.Message{Role: "assistant", Content: "ok", Reasoning: strings.Repeat("x", 8000)}); err != nil {
			t.Fatal(err)
		}
	}
	prov := &shortSummaryProvider{}
	a := &Agent{
		Provider: prov, Model: "short-summary", Sess: sess,
		ContextWindow: 200_000, CompactAt: 30_000, CompactSummaryTokens: 4096,
	}
	before := a.historyTokens()
	a.maybeCompact(context.Background())
	after := a.historyTokens()
	if prov.calls != 1 {
		t.Fatalf("summarizer calls = %d, want 1", prov.calls)
	}
	if after >= before/2 {
		t.Fatalf("compaction reclaimed too little: %d -> %d", before, after)
	}
}

func TestRunKeepsCompactionNoopGuard(t *testing.T) {
	a, _, _, _, _ := newTestAgent(t, true)
	a.compactNoopAt = 12345
	if err := a.Run(context.Background(), "do it"); err != nil {
		t.Fatal(err)
	}
	if a.compactNoopAt != 12345 {
		t.Fatalf("compactNoopAt = %d, want the guard to survive a new run", a.compactNoopAt)
	}
}
