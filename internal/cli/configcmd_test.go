package cli

import (
	"strings"
	"testing"

	"github.com/ramsterr/Wombat/internal/config"
)

func TestConfigProviderDisabledSwitch(t *testing.T) {
	t.Setenv("WOMBAT_HOME", t.TempDir())
	t.Setenv("WOMBAT_CONFIG", "")

	if err := cmdConfig([]string{"set", "providers.claude-code.disabled", "true"}); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if pc := cfg.Providers["claude-code"]; pc == nil || !pc.Disabled {
		t.Fatalf("claude-code should be disabled: %+v", pc)
	}
	if err := cmdConfig([]string{"set", "provider", "claude-code"}); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("selecting a disabled provider should fail, got %v", err)
	}

	if err := cmdConfig([]string{"set", "providers.claude-code.disabled", "false"}); err != nil {
		t.Fatal(err)
	}
	if err := cmdConfig([]string{"set", "provider", "claude-code"}); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Providers["claude-code"].Disabled {
		t.Fatal("claude-code should be enabled again")
	}
	if cfg.Provider != "claude-code" {
		t.Fatalf("provider = %q", cfg.Provider)
	}
}
