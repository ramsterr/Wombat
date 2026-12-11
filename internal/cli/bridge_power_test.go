package cli

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/ramsterr/Wombat/internal/agent"
	"github.com/ramsterr/Wombat/internal/config"
	"github.com/ramsterr/Wombat/internal/session"
	"github.com/ramsterr/Wombat/internal/tools"
)

func bridgePowerTest(t *testing.T) (*bridge, *session.Session) {
	t.Helper()
	t.Setenv("WOMBAT_HOME", t.TempDir())
	cfg := config.Defaults()
	cfg.Provider = "ollama"
	cfg.Model = "llama3"
	cfg.ToolProfile = "minimal"
	cfg.Checkpoints = false
	cfg.Orchestrator = false
	cwd := t.TempDir()
	sess, err := session.Create(cwd, "ollama", "llama3", "power")
	if err != nil {
		t.Fatal(err)
	}
	sess.Meta.Power = bridgePowerMax
	if err := sess.Flush(); err != nil {
		t.Fatal(err)
	}
	b := &bridge{
		cfg:          cfg,
		cwd:          cwd,
		sess:         sess,
		mode:         "create",
		power:        bridgePowerMax,
		always:       map[string]bool{},
		showThinking: cfg.ShowThinking,
		permWait:     map[string]chan tools.Decision{},
		questionWait: map[string]chan string{},
		out:          json.NewEncoder(io.Discard),
		prompt:       newPrompter(false, false, cfg),
	}
	b.opts = runOpts{profile: cfg.ToolProfile, modeSet: true}
	return b, sess
}

func TestBridgePowerSwitchBuildsSoloAndBack(t *testing.T) {
	b, sess := bridgePowerTest(t)
	defer b.closeAgent()

	b.command("/power zen")
	if got := b.state()["power"]; got != bridgePowerZen {
		t.Fatalf("state power = %v", got)
	}
	if err := b.ensureAgent(); err != nil {
		t.Fatal(err)
	}
	if b.ag == nil || !b.ag.Solo || len(b.ag.Tools) != 4 {
		t.Fatalf("zen agent: solo=%v tools=%d", b.ag != nil && b.ag.Solo, len(b.ag.Tools))
	}
	if b.opts.profile != "solo" {
		t.Fatalf("zen profile = %q", b.opts.profile)
	}
	if sess.Meta.Power != bridgePowerZen {
		t.Fatalf("session power = %q", sess.Meta.Power)
	}

	b.command("/power max")
	if b.ag == nil || b.ag.Solo {
		t.Fatal("max did not rebuild the full profile")
	}
	if len(b.ag.Tools) <= 4 {
		t.Fatalf("max tools = %d, want the configured profile", len(b.ag.Tools))
	}
	if b.opts.profile != b.cfg.ToolProfile {
		t.Fatalf("max profile = %q, want %q", b.opts.profile, b.cfg.ToolProfile)
	}
	if sess.Meta.Power != bridgePowerMax {
		t.Fatalf("session power = %q", sess.Meta.Power)
	}
}

func TestBridgePowerRejectsUnknown(t *testing.T) {
	b, _ := bridgePowerTest(t)
	b.command("/power turbo")
	if got := b.state()["power"]; got != bridgePowerMax {
		t.Fatalf("unknown power changed state: %v", got)
	}
}

func TestBridgePowerRollsBackOnBuildFailure(t *testing.T) {
	b, sess := bridgePowerTest(t)
	b.cfg.Provider = "openai"
	b.cfg.Model = "gpt-5"
	b.ag = &agent.Agent{}
	b.command("/power zen")
	if got := b.state()["power"]; got != bridgePowerMax {
		t.Fatalf("state power = %v, want max after failed build", got)
	}
	if sess.Meta.Power != bridgePowerMax {
		t.Fatalf("session power = %q, want max", sess.Meta.Power)
	}
}

func TestBridgeOpenSessionRestoresPower(t *testing.T) {
	b, _ := bridgePowerTest(t)
	s, err := session.Create(b.cwd, "ollama", "llama3", "zen session")
	if err != nil {
		t.Fatal(err)
	}
	s.Meta.Power = bridgePowerZen
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	b.power = bridgePowerMax
	b.openSession(s.ID())
	if got := b.currentPower(); got != bridgePowerZen {
		t.Fatalf("opened power = %q, want zen", got)
	}
	if got := b.state()["power"]; got != bridgePowerZen {
		t.Fatalf("state power = %v", got)
	}
}

func TestBridgeNewSessionResetsPower(t *testing.T) {
	b, old := bridgePowerTest(t)
	b.power = bridgePowerZen
	old.Meta.Power = bridgePowerZen
	if err := old.Flush(); err != nil {
		t.Fatal(err)
	}
	b.newSession()
	if got := b.currentPower(); got != bridgePowerMax {
		t.Fatalf("new session power = %q, want max", got)
	}
	if b.sess == nil || b.sess.ID() == old.ID() {
		t.Fatal("new session was not created")
	}
	if b.sess.Meta.Power != bridgePowerMax {
		t.Fatalf("new session meta power = %q", b.sess.Meta.Power)
	}
}

func TestBridgePowerBlockedWhileRunning(t *testing.T) {
	b, sess := bridgePowerTest(t)
	ag := &agent.Agent{}
	b.ag = ag
	b.running = true
	b.setPower("zen")
	if b.currentPower() != bridgePowerMax {
		t.Fatalf("power = %q, want max", b.currentPower())
	}
	if b.ag != ag {
		t.Fatal("a running agent was closed by a power switch")
	}
	if sess.Meta.Power != bridgePowerMax {
		t.Fatalf("session power = %q", sess.Meta.Power)
	}
}

func TestBridgePowerRollsBackWhenFlushFails(t *testing.T) {
	b, sess := bridgePowerTest(t)
	dir := filepath.Dir(sess.Path())
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o755)
	b.setPower("zen")
	if b.currentPower() != bridgePowerMax {
		t.Fatalf("power = %q, want max after failed flush", b.currentPower())
	}
	if sess.Meta.Power != bridgePowerMax {
		t.Fatalf("session power = %q, want max", sess.Meta.Power)
	}
}

func TestBridgePowerRollsBackWhenSessionCreateFails(t *testing.T) {
	b, _ := bridgePowerTest(t)
	b.sess = nil
	badHome := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(badHome, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WOMBAT_HOME", badHome)
	b.setPower("zen")
	if got := b.currentPower(); got != bridgePowerMax {
		t.Fatalf("power = %q, want max after failed session create", got)
	}
	if b.sess != nil {
		t.Fatal("session should still be nil")
	}
}
