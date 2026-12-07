package agent

import (
	"context"
	"strings"
	"testing"
)

func TestSoloUsesLeanPromptAndDropsNotes(t *testing.T) {
	a, prov, _, _, _ := newTestAgent(t, true)
	a.Solo = true
	a.ModeNote = "MODE NOTE SHOULD NOT APPEAR"
	a.ToolNote = "TOOL NOTE SHOULD NOT APPEAR"
	a.ResearchNote = "RESEARCH NOTE SHOULD NOT APPEAR"
	if err := a.Run(context.Background(), "do it"); err != nil {
		t.Fatal(err)
	}
	if len(prov.reqs) != 2 {
		t.Fatalf("model calls = %d, want 2", len(prov.reqs))
	}
	system := prov.reqs[0].System
	if !strings.Contains(system, "solo mode") || !strings.Contains(system, "four tools") {
		t.Fatalf("solo prompt was not used:\n%s", system)
	}
	for _, unwanted := range []string{"MODE NOTE", "TOOL NOTE", "RESEARCH NOTE", "task plan", "Quality bar"} {
		if strings.Contains(system, unwanted) {
			t.Errorf("solo system prompt leaked %q", unwanted)
		}
	}
	for _, msg := range prov.reqs[0].Messages {
		if strings.Contains(msg.Content, "[Task state]") {
			t.Errorf("solo request included plan state: %+v", msg)
		}
	}
}
