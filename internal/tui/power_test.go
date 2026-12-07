package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/ramsterr/Wombat/internal/agent"
	"github.com/ramsterr/Wombat/internal/commands"
	"github.com/ramsterr/Wombat/internal/config"
	"github.com/ramsterr/Wombat/internal/session"
)

func powerChat(t *testing.T) *chat {
	t.Helper()
	t.Setenv("WOMBAT_HOME", t.TempDir())
	c := testChat(t)
	c.cfg.Provider = "ollama"
	c.cfg.Model = "llama3"
	c.cfg.Checkpoints = false
	c.cfg.Orchestrator = false
	c.provName = "ollama"
	c.modelName = "llama3"
	sess, err := session.Create(c.opt.Cwd, "ollama", "llama3", "power")
	if err != nil {
		t.Fatal(err)
	}
	c.sess = sess
	c.power = powerMax
	return c
}

func TestPowerZenUsesFourTools(t *testing.T) {
	c := powerChat(t)
	c.power = powerZen
	if err := c.rebuild(false); err != nil {
		t.Fatal(err)
	}
	if c.ag == nil || !c.ag.Solo {
		t.Fatal("zen did not set Agent.Solo")
	}
	if !c.ag.TrimReasoning {
		t.Fatal("zen should trim stale reasoning")
	}
	if len(c.ag.Tools) != 4 {
		t.Fatalf("zen tools = %d, want 4", len(c.ag.Tools))
	}
	got := map[string]bool{}
	for _, tool := range c.ag.Tools {
		got[tool.Name()] = true
	}
	for _, want := range []string{"read", "bash", "edit", "write"} {
		if !got[want] {
			t.Errorf("zen missing %q", want)
		}
	}
	if c.sess.Meta.Power != powerZen {
		t.Fatalf("session power = %q", c.sess.Meta.Power)
	}
}

func TestPowerMaxRestoresFullTools(t *testing.T) {
	c := powerChat(t)
	c.power = powerMax
	if err := c.rebuild(false); err != nil {
		t.Fatal(err)
	}
	if c.ag == nil || c.ag.Solo {
		t.Fatal("max should not use the solo loop")
	}
	if c.ag.TrimReasoning {
		t.Fatal("max should use the config reasoning setting (off here)")
	}
	if len(c.ag.Tools) < 10 {
		t.Fatalf("max tools = %d, want the full registry", len(c.ag.Tools))
	}
	if c.sess.Meta.Power != powerMax {
		t.Fatalf("session power = %q", c.sess.Meta.Power)
	}
}

func TestPowerCommandSwitchesAndPersists(t *testing.T) {
	c := powerChat(t)
	if cmd := c.command("/power zen"); cmd != nil {
		t.Fatal("power switch should not return a command")
	}
	if c.powerLabel() != powerZen || c.ag == nil || !c.ag.Solo {
		t.Fatalf("zen switch did not apply: power=%q solo=%v", c.powerLabel(), c.ag != nil && c.ag.Solo)
	}
	if c.sess.Meta.Power != powerZen {
		t.Fatalf("session power = %q", c.sess.Meta.Power)
	}
	if cmd := c.command("/power max"); cmd != nil {
		t.Fatal("power switch should not return a command")
	}
	if c.powerLabel() != powerMax || c.ag == nil || c.ag.Solo {
		t.Fatalf("max switch did not apply: power=%q", c.powerLabel())
	}
	if c.sess.Meta.Power != powerMax {
		t.Fatalf("session power = %q", c.sess.Meta.Power)
	}
}

func TestPowerRejectsUnknown(t *testing.T) {
	c := powerChat(t)
	c.command("/power turbo")
	if c.powerLabel() != powerMax {
		t.Fatalf("unknown power changed the mode: %q", c.powerLabel())
	}
}

func TestPowerBadgeInFooter(t *testing.T) {
	c := powerChat(t)
	c.w = 120
	c.power = powerZen
	if got := c.footerMeta(); !strings.Contains(got, "ZEN") {
		t.Fatalf("footer = %q, want ZEN", got)
	}
	c.power = powerMax
	if got := c.footerMeta(); !strings.Contains(got, "MAX") {
		t.Fatalf("footer = %q, want MAX", got)
	}
}

func TestPowerDefaultIsMax(t *testing.T) {
	t.Setenv("WOMBAT_HOME", t.TempDir())
	cfg := config.Defaults()
	c, err := newChat(Options{Version: "test", Cwd: t.TempDir(), Cfg: cfg})
	if err != nil {
		t.Fatal(err)
	}
	if c.powerLabel() != powerMax {
		t.Fatalf("default power = %q, want max", c.powerLabel())
	}
}

func TestPowerRestoredWhenOpeningSession(t *testing.T) {
	c := powerChat(t)
	c.power = powerZen
	if err := c.rebuild(false); err != nil {
		t.Fatal(err)
	}
	id := c.sess.ID()
	c.power = powerMax
	if err := c.openSession(id); err != nil {
		t.Fatal(err)
	}
	if c.powerLabel() != powerZen {
		t.Fatalf("opened power = %q, want zen", c.powerLabel())
	}
	if c.ag == nil || !c.ag.Solo {
		t.Fatal("opened zen session did not rebuild the solo agent")
	}
}

func TestPowerBlockedWhileStreaming(t *testing.T) {
	c := powerChat(t)
	c.streaming = true
	c.command("/power zen")
	if c.powerLabel() != powerMax {
		t.Fatalf("streaming switch changed power to %q", c.powerLabel())
	}
}

func TestPowerIsFirstPaletteEntry(t *testing.T) {
	c := newPaletteChat()
	c.ta.SetValue("/")
	c.updatePalette()
	if len(c.cmdList) == 0 || c.cmdList[0].insert != "/power" {
		t.Fatalf("first entry = %+v", c.cmdList)
	}
	if !c.cmdList[0].hasOptions {
		t.Fatal("/power should advertise its options")
	}
	found, ok := commands.Find("/power")
	if !ok {
		t.Fatal("/power is not registered")
	}
	labels := map[string]string{}
	for _, opt := range found.Options {
		labels[opt.Value] = opt.Summary
	}
	for _, want := range []string{"max", "zen"} {
		if labels[want] == "" {
			t.Errorf("/power is missing the %q description", want)
		}
	}
}

func TestPowerPersistsWhenProviderKeyIsMissing(t *testing.T) {
	t.Setenv("WOMBAT_HOME", t.TempDir())
	t.Setenv("OPENAI_API_KEY", "")
	c := testChat(t)
	c.cfg.Provider = "openai"
	c.cfg.Model = "gpt-5"
	c.cfg.Checkpoints = false
	c.cfg.Orchestrator = false
	c.provName = "openai"
	c.modelName = "gpt-5"
	sess, err := session.Create(c.opt.Cwd, "openai", "gpt-5", "missing-key")
	if err != nil {
		t.Fatal(err)
	}
	c.sess = sess
	c.power = powerZen
	if err := c.rebuild(false); err != nil {
		t.Fatal(err)
	}
	if c.missingKey == "" {
		t.Fatal("test needs the missing-key early return")
	}
	if c.sess.Meta.Power != powerZen {
		t.Fatalf("session power = %q, want zen", c.sess.Meta.Power)
	}
}

func TestApplyPowerRestoresAgentOnFailure(t *testing.T) {
	c := &chat{power: powerZen}
	original := &agent.Agent{}
	c.ag = original
	err := c.applyPower(powerMax, func(bool) error {
		if c.powerLabel() == powerMax {
			return errors.New("boom")
		}
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "kept zen") {
		t.Fatalf("error = %v", err)
	}
	if c.powerLabel() != powerZen {
		t.Fatalf("power = %q, want zen", c.powerLabel())
	}
	if c.ag != original {
		t.Fatal("previous agent was not restored")
	}
}

func TestApplyPowerDropsAgentWhenRestoreFails(t *testing.T) {
	c := &chat{power: powerZen}
	c.ag = &agent.Agent{}
	err := c.applyPower(powerMax, func(bool) error { return errors.New("boom") })
	if err == nil || !strings.Contains(err.Error(), "also failed") {
		t.Fatalf("error = %v", err)
	}
	if c.powerLabel() != powerZen {
		t.Fatalf("power = %q, want zen", c.powerLabel())
	}
	if c.ag != nil {
		t.Fatal("a failed restore must not leave the wrong agent running")
	}
}
