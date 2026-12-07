package cli

import (
	"testing"

	"github.com/ramsterr/Wombat/internal/config"
	"github.com/ramsterr/Wombat/internal/session"
)

func TestBuildAgentSoloProfile(t *testing.T) {
	t.Setenv("WOMBAT_HOME", t.TempDir())
	cfg := config.Defaults()
	cfg.Provider = "ollama"
	cfg.Model = "llama3"
	cfg.Checkpoints = false
	cfg.Orchestrator = false
	cfg.ToolProfile = "solo"
	dir := t.TempDir()
	sess, err := session.Create(dir, "ollama", "llama3", "solo")
	if err != nil {
		t.Fatal(err)
	}
	ag, err := buildAgent(cfg, runOpts{profile: "solo"}, sess, newPrompter(false, false, cfg))
	if err != nil {
		t.Fatal(err)
	}
	defer ag.Env.CloseMCP()
	if !ag.Solo {
		t.Fatal("solo profile did not set Agent.Solo")
	}
	if !ag.TrimReasoning {
		t.Fatal("solo profile should trim stale reasoning")
	}
	got := map[string]bool{}
	for _, tool := range ag.Tools {
		got[tool.Name()] = true
	}
	if len(got) != 4 {
		t.Fatalf("solo tools = %v, want exactly 4", got)
	}
	for _, want := range []string{"read", "bash", "edit", "write"} {
		if !got[want] {
			t.Errorf("solo profile missing %q", want)
		}
	}
	for _, unwanted := range []string{"todowrite", "apply_patch", "tool_search", "request_capability", "question"} {
		if got[unwanted] {
			t.Errorf("solo profile should not include %q", unwanted)
		}
	}
}

func TestBuildAgentNormalizesSoloProfile(t *testing.T) {
	t.Setenv("WOMBAT_HOME", t.TempDir())
	cfg := config.Defaults()
	cfg.Provider = "ollama"
	cfg.Model = "llama3"
	cfg.Checkpoints = false
	cfg.Orchestrator = false
	dir := t.TempDir()
	sess, err := session.Create(dir, "ollama", "llama3", "solo")
	if err != nil {
		t.Fatal(err)
	}
	ag, err := buildAgent(cfg, runOpts{profile: " SOLO "}, sess, newPrompter(false, false, cfg))
	if err != nil {
		t.Fatal(err)
	}
	defer ag.Env.CloseMCP()
	if !ag.Solo || !ag.TrimReasoning {
		t.Fatalf("mixed-case solo profile: Solo=%v TrimReasoning=%v", ag.Solo, ag.TrimReasoning)
	}
	if len(ag.Tools) != 4 {
		t.Fatalf("tools = %d, want 4", len(ag.Tools))
	}
}
