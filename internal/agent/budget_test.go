package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ramsterr/Wombat/internal/llm"
	"github.com/ramsterr/Wombat/internal/session"
)

type summaryProvider struct {
	calls   int
	prompts []string
	models  []string
}

func (p *summaryProvider) Name() string { return "summary" }

func (p *summaryProvider) ListModels(context.Context) ([]string, error) {
	return []string{"summary"}, nil
}

func (p *summaryProvider) Chat(_ context.Context, req llm.Request, _ func(string)) (*llm.Result, error) {
	p.calls++
	p.models = append(p.models, req.Model)
	if len(req.Messages) > 0 {
		p.prompts = append(p.prompts, req.Messages[0].Content)
	}
	return &llm.Result{Content: "## Goal\nkeep going", Usage: llm.Usage{In: 100, Out: 20}}, nil
}

func historyAgent(t *testing.T, window int) (*Agent, *summaryProvider) {
	t.Helper()
	sess, err := session.Create(t.TempDir(), "summary", "summary", "")
	if err != nil {
		t.Fatal(err)
	}
	prov := &summaryProvider{}
	a := &Agent{Provider: prov, Model: "summary", Sess: sess, ContextWindow: window, CompactSummaryTokens: 4096}
	for i := 0; i < 80; i++ {
		_ = sess.Append(llm.Message{Role: "user", Content: strings.Repeat("u", 3000)})
		_ = sess.Append(llm.Message{Role: "assistant", Content: strings.Repeat("a", 3000)})
	}
	return a, prov
}

func TestCompactAtTriggersBeforeModelWindow(t *testing.T) {
	a, prov := historyAgent(t, 200000)
	a.CompactAt = 1000
	before := len(a.Sess.Messages)
	a.maybeCompact(context.Background())
	if prov.calls != 1 {
		t.Fatalf("summarizer calls = %d, want 1", prov.calls)
	}
	if len(a.Sess.Messages) >= before {
		t.Fatalf("messages were not reduced: %d -> %d", before, len(a.Sess.Messages))
	}
	if !strings.Contains(a.Sess.Messages[0].Content, "[Conversation summary]") {
		t.Fatalf("first message = %q", a.Sess.Messages[0].Content)
	}
}

func TestCompactAtOneMillionWindow(t *testing.T) {
	a, prov := historyAgent(t, 1_000_000)
	for i := 0; i < 20; i++ {
		_ = a.Sess.Append(llm.Message{Role: "user", Content: strings.Repeat("u", 3000)})
		_ = a.Sess.Append(llm.Message{Role: "assistant", Content: strings.Repeat("a", 3000)})
	}
	a.CompactAt = 150_000
	before := len(a.Sess.Messages)
	a.maybeCompact(context.Background())
	if prov.calls != 1 {
		t.Fatalf("summarizer calls = %d, want 1 at a 1M window with a 150k ceiling", prov.calls)
	}
	if len(a.Sess.Messages) >= before {
		t.Fatalf("messages were not reduced: %d -> %d", before, len(a.Sess.Messages))
	}
}

func TestSummarizeSingleUserWithToolSteps(t *testing.T) {
	sess, err := session.Create(t.TempDir(), "summary", "summary", "")
	if err != nil {
		t.Fatal(err)
	}
	prov := &summaryProvider{}
	a := &Agent{Provider: prov, Model: "summary", Sess: sess, ContextWindow: 200000, CompactSummaryTokens: 4096}
	_ = sess.Append(llm.Message{Role: "user", Content: "do the whole task"})
	for i := 0; i < 40; i++ {
		_ = sess.Append(llm.Message{
			Role: "assistant", Content: strings.Repeat("a", 3000),
			ToolCalls: []llm.ToolCall{{ID: fmt.Sprintf("c%d", i), Name: "grow", Arguments: `{}`}},
		})
		_ = sess.Append(llm.Message{Role: "tool", Name: "grow", ToolCallID: fmt.Sprintf("c%d", i), Content: strings.Repeat("t", 3000)})
	}
	before := len(sess.Messages)
	if err := a.summarize(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if prov.calls != 1 {
		t.Fatalf("summarizer calls = %d, want 1 with a single user turn", prov.calls)
	}
	if len(sess.Messages) >= before {
		t.Fatalf("messages were not reduced: %d -> %d", before, len(sess.Messages))
	}
	if !strings.Contains(sess.Messages[0].Content, "[Conversation summary]") {
		t.Fatalf("first message = %q", sess.Messages[0].Content)
	}
}

func TestAdaptiveCompactionPolicy(t *testing.T) {
	highCache := &Agent{ContextWindow: 1_000_000, CompactAt: 150_000, CompactPolicy: "adaptive"}
	highCache.recordUsage(llm.Usage{In: 100000, Cached: 90000, Out: 1000})
	highCache.lastMeasuredInput, highCache.prevMeasuredInput = 100000, 90000
	if got := highCache.compactionTrigger(); got <= 150_000 {
		t.Fatalf("high cache should compact later than the base: %d", got)
	}

	lowCache := &Agent{ContextWindow: 1_000_000, CompactAt: 150_000, CompactPolicy: "adaptive"}
	lowCache.recordUsage(llm.Usage{In: 100000, Cached: 10000, Out: 1000})
	lowCache.lastMeasuredInput, lowCache.prevMeasuredInput = 100000, 90000
	if got := lowCache.compactionTrigger(); got >= 150_000 {
		t.Fatalf("uncached input should compact earlier than the base: %d", got)
	}

	budgeted := &Agent{ContextWindow: 1_000_000, CompactAt: 150_000, CompactPolicy: "adaptive", TokenBudget: 200000}
	budgeted.recordUsage(llm.Usage{In: 150000, Cached: 10000, Out: 1000})
	budgeted.lastMeasuredInput, budgeted.prevMeasuredInput = 100000, 90000
	if got := budgeted.compactionTrigger(); got >= lowCache.compactionTrigger() {
		t.Fatalf("a half-used token budget should compact earlier: %d", got)
	}

	fixed := &Agent{ContextWindow: 1_000_000, CompactAt: 150_000, CompactPolicy: "fixed"}
	if got := fixed.compactionTrigger(); got != 150_000 {
		t.Fatalf("fixed policy = %d", got)
	}
}

func TestCompactAutoOff(t *testing.T) {
	a, prov := historyAgent(t, 200000)
	a.CompactAt = 1000
	off := false
	a.CompactAuto = &off
	before := len(a.Sess.Messages)
	a.maybeCompact(context.Background())
	if prov.calls != 0 {
		t.Fatalf("summarizer calls = %d, want 0", prov.calls)
	}
	if len(a.Sess.Messages) != before {
		t.Fatalf("messages changed with auto-compaction off")
	}
}

func TestCompactSummaryUsesFocusAndLargerClips(t *testing.T) {
	a, prov := historyAgent(t, 200000)
	long := strings.Repeat("x", 2000)
	// Put the tool output in the older half so the summary transcript sees it.
	a.Sess.Messages = append([]llm.Message{{Role: "tool", Name: "bash", Content: long}}, a.Sess.Messages...)
	if err := a.summarize(context.Background(), "focus on the audio pace"); err != nil {
		t.Fatal(err)
	}
	if prov.calls != 1 {
		t.Fatalf("summarizer calls = %d", prov.calls)
	}
	prompt := prov.prompts[0]
	if !strings.Contains(prompt, "focus on the audio pace") {
		t.Fatalf("prompt missing focus:\n%s", prompt)
	}
	if !strings.Contains(prompt, strings.Repeat("x", 1500)) {
		t.Fatal("prompt lost the older tool output to the old 400-char clip")
	}
}

func TestCompactSummaryTokensDefault(t *testing.T) {
	a := &Agent{}
	if got := a.compactSummaryTokens(); got != 8192 {
		t.Fatalf("summary tokens = %d, want 8192", got)
	}
	a.CompactSummaryTokens = 4096
	if got := a.compactSummaryTokens(); got != 4096 {
		t.Fatalf("summary tokens = %d", got)
	}
}

func TestCompactModelDefaultsToCurrentModel(t *testing.T) {
	a, prov := historyAgent(t, 200000)
	a.Model = "current-model"
	msgs := []llm.Message{{Role: "user", Content: "hello"}}
	if _, _, err := a.buildSummary(context.Background(), msgs, ""); err != nil {
		t.Fatal(err)
	}
	if len(prov.models) != 1 || prov.models[0] != "current-model" {
		t.Fatalf("summary model = %v, want the current model", prov.models)
	}
	a.CompactModel = "cheaper-model"
	if _, _, err := a.buildSummary(context.Background(), msgs, ""); err != nil {
		t.Fatal(err)
	}
	if got := prov.models[len(prov.models)-1]; got != "cheaper-model" {
		t.Fatalf("summary model = %q", got)
	}
}

func TestCompactBackgroundUsesPreparedSummary(t *testing.T) {
	a, prov := historyAgent(t, 200000)
	a.CompactAt = 10000
	a.CompactBackground = true
	a.maybePrepareSummary(context.Background())
	deadline := time.Now().Add(5 * time.Second)
	for {
		a.prepMu.Lock()
		ready := a.prepSummary != ""
		a.prepMu.Unlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("background summary did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
	a.maybeCompact(context.Background())
	if prov.calls != 1 {
		t.Fatalf("provider calls = %d, want one background summary", prov.calls)
	}
	if !strings.Contains(a.Sess.Messages[0].Content, "[Conversation summary]") {
		t.Fatalf("first message = %q", a.Sess.Messages[0].Content)
	}
}

type nativeSummaryProvider struct {
	summaryProvider
	compactCalls int
}

func (p *nativeSummaryProvider) Compact(context.Context, llm.Request) (*llm.Result, error) {
	p.compactCalls++
	return &llm.Result{Content: "native summary"}, nil
}

func TestCompactNativeUsesCompactor(t *testing.T) {
	a, _ := historyAgent(t, 200000)
	native := &nativeSummaryProvider{}
	a.Provider = native
	a.CompactNative = true
	if err := a.summarize(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if native.compactCalls != 1 || native.calls != 0 {
		t.Fatalf("compact calls = %d, chat calls = %d", native.compactCalls, native.calls)
	}
	if !strings.Contains(a.Sess.Messages[0].Content, "native summary") {
		t.Fatalf("first message = %q", a.Sess.Messages[0].Content)
	}
}

type budgetProvider struct {
	calls int
}

func (p *budgetProvider) Name() string { return "budget" }

func (p *budgetProvider) ListModels(context.Context) ([]string, error) {
	return []string{"budget"}, nil
}

func (p *budgetProvider) Chat(_ context.Context, _ llm.Request, _ func(string)) (*llm.Result, error) {
	p.calls++
	if p.calls == 1 {
		return &llm.Result{
			Usage: llm.Usage{In: 50, Out: 5},
			ToolCalls: []llm.ToolCall{
				{ID: "1", Name: "bash", Arguments: `{"command":"echo a"}`},
			},
		}, nil
	}
	return &llm.Result{Content: "done"}, nil
}

func TestTokenBudgetStopsRun(t *testing.T) {
	a, _, _, _, _ := newTestAgent(t, true)
	a.Provider = &budgetProvider{}
	a.TokenBudget = 10
	err := a.Run(context.Background(), "go")
	if err == nil || !strings.Contains(err.Error(), "token budget exhausted") {
		t.Fatalf("error = %v", err)
	}
}

func TestTokenBudgetResetsPerRun(t *testing.T) {
	a, _, _, _, _ := newTestAgent(t, true)
	a.Provider = &budgetProvider{}
	a.TokenBudget = 10
	if err := a.Run(context.Background(), "first"); err == nil || !strings.Contains(err.Error(), "token budget exhausted") {
		t.Fatalf("first run error = %v", err)
	}

	a.Provider = &budgetProvider{}
	a.TokenBudget = 60
	if err := a.Run(context.Background(), "second"); err != nil {
		t.Fatalf("second run should get a fresh budget: %v", err)
	}
}

type manyToolsProvider struct {
	calls int
	cmds  []string
}

func (p *manyToolsProvider) Name() string { return "many" }

func (p *manyToolsProvider) ListModels(context.Context) ([]string, error) {
	return []string{"many"}, nil
}

func (p *manyToolsProvider) Chat(_ context.Context, _ llm.Request, _ func(string)) (*llm.Result, error) {
	p.calls++
	if p.calls == 1 {
		var calls []llm.ToolCall
		for i, cmd := range p.cmds {
			calls = append(calls, llm.ToolCall{
				ID:        fmt.Sprintf("call-%d", i),
				Name:      "bash",
				Arguments: fmt.Sprintf(`{"command":%q}`, cmd),
			})
		}
		return &llm.Result{ToolCalls: calls}, nil
	}
	return &llm.Result{Content: "done"}, nil
}

func TestMaxToolCallsBlocks(t *testing.T) {
	a, _, _, _, _ := newTestAgent(t, true)
	prov := &manyToolsProvider{cmds: []string{"echo one", "echo two", "echo three"}}
	a.Provider = prov
	a.MaxToolCalls = map[string]int{"bash": 2}
	if err := a.Run(context.Background(), "go"); err != nil {
		t.Fatal(err)
	}
	var blocked bool
	for _, m := range a.Sess.Messages {
		if m.Role == "tool" && strings.Contains(m.Content, "call budget exhausted") {
			blocked = true
		}
	}
	if !blocked {
		t.Fatal("third bash call should be blocked by the tool budget")
	}
}

func TestArtifactAttemptBudget(t *testing.T) {
	a, _, workdir, _, _ := newTestAgent(t, true)
	prov := &manyToolsProvider{cmds: []string{
		`echo 1 >> out.mp3`,
		`echo 2 >> out.mp3`,
		`echo 3 >> out.mp3`,
		`echo 4 >> out.mp3`,
	}}
	a.Provider = prov
	a.MaxAttempts = 2
	if err := a.Run(context.Background(), "go"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(workdir, "out.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(string(data), "\n"); lines != 2 {
		t.Fatalf("artifact was generated %d times, want 2:\n%s", lines, data)
	}
	var blocked bool
	for _, m := range a.Sess.Messages {
		if m.Role == "tool" && strings.Contains(m.Content, "attempted 2 times") {
			blocked = true
		}
	}
	if !blocked {
		t.Fatal("third attempt should be blocked")
	}
}

func TestArtifactTarget(t *testing.T) {
	cases := []struct {
		name string
		tc   llm.ToolCall
		want string
	}{
		{"bash media", llm.ToolCall{Name: "bash", Arguments: `{"command":"ffmpeg -i a.png out.mp3"}`}, "out.mp3"},
		{"bash read", llm.ToolCall{Name: "bash", Arguments: `{"command":"cat out.mp3"}`}, ""},
		{"write media", llm.ToolCall{Name: "write", Arguments: `{"path":"clip.mp4"}`}, "clip.mp4"},
		{"write code", llm.ToolCall{Name: "write", Arguments: `{"path":"main.go"}`}, ""},
		{"output key", llm.ToolCall{Name: "generate", Arguments: `{"output":"voice.wav"}`}, "voice.wav"},
		{"pdflatex", llm.ToolCall{Name: "bash", Arguments: `{"command":"pdflatex report.tex"}`}, "report.pdf"},
		{"typst", llm.ToolCall{Name: "bash", Arguments: `{"command":"typst compile report.typ"}`}, "report.pdf"},
		{"weasyprint", llm.ToolCall{Name: "bash", Arguments: `{"command":"weasyprint in.html out.pdf"}`}, "out.pdf"},
	}
	for _, c := range cases {
		if got := artifactTarget(c.tc); got != c.want {
			t.Errorf("%s: target = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestBudgetStateResetsPerRun(t *testing.T) {
	a, _, _, _, _ := newTestAgent(t, true)
	a.Provider = &manyToolsProvider{cmds: []string{"echo one", "echo two"}}
	a.MaxToolCalls = map[string]int{"bash": 2}
	if err := a.Run(context.Background(), "go"); err != nil {
		t.Fatal(err)
	}
	if err := a.Run(context.Background(), "again"); err != nil {
		t.Fatal(err)
	}
}

func TestSummarySplitClampsOversizedNewestMessage(t *testing.T) {
	sess, err := session.Create(t.TempDir(), "summary", "summary", "")
	if err != nil {
		t.Fatal(err)
	}
	prov := &summaryProvider{}
	a := &Agent{Provider: prov, Model: "summary", Sess: sess, ContextWindow: 200000, CompactAt: 10000, CompactSummaryTokens: 4096}
	for i := 0; i < 20; i++ {
		_ = sess.Append(llm.Message{Role: "user", Content: strings.Repeat("u", 3000)})
		_ = sess.Append(llm.Message{Role: "assistant", Content: strings.Repeat("a", 3000)})
	}
	huge := strings.Repeat("z", 64000)
	_ = sess.Append(llm.Message{Role: "user", Content: huge})
	if err := a.summarize(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if prov.calls != 1 {
		t.Fatalf("summarizer calls = %d", prov.calls)
	}
	if !strings.Contains(sess.Messages[0].Content, "[Conversation summary]") {
		t.Fatalf("first message = %q", sess.Messages[0].Content)
	}
	if sess.Messages[len(sess.Messages)-1].Content != huge {
		t.Fatal("the oversized newest message should stay verbatim as the tail")
	}
}
