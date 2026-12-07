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

func TestConfigCompactionAndBudgetKeys(t *testing.T) {
	t.Setenv("WOMBAT_HOME", t.TempDir())
	t.Setenv("WOMBAT_CONFIG", "")

	for _, args := range [][]string{
		{"set", "compact_at", "150000"},
		{"set", "compact_model", "cheap-model"},
		{"set", "compact_auto", "false"},
		{"set", "compact_policy", "adaptive"},
		{"set", "compact_summary_tokens", "4096"},
		{"set", "compact_background", "true"},
		{"set", "compact_native", "true"},
		{"set", "max_steps", "20"},
		{"set", "token_budget", "500000"},
		{"set", "max_attempts", "2"},
		{"set", "max_verify_calls", "1"},
		{"set", "max_inspect_calls", "4"},
		{"set", "max_tool_calls.bash", "5"},
	} {
		if err := cmdConfig(args); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CompactAt != 150000 || cfg.CompactAuto == nil || *cfg.CompactAuto {
		t.Fatalf("compaction = %d auto=%v", cfg.CompactAt, cfg.CompactAuto)
	}
	if cfg.CompactModel != "cheap-model" {
		t.Fatalf("compact model = %q", cfg.CompactModel)
	}
	if cfg.CompactSummaryTokens != 4096 || !cfg.CompactBackground || !cfg.CompactNative {
		t.Fatalf("compaction config = %+v", cfg)
	}
	if cfg.CompactPolicy != "adaptive" {
		t.Fatalf("compact policy = %q", cfg.CompactPolicy)
	}
	if cfg.MaxSteps != 20 || cfg.TokenBudget != 500000 || cfg.MaxAttempts != 2 {
		t.Fatalf("budgets = %+v", cfg)
	}
	if cfg.MaxVerifyCalls != 1 {
		t.Fatalf("max verify calls = %d", cfg.MaxVerifyCalls)
	}
	if cfg.MaxInspectCalls != 4 {
		t.Fatalf("max inspect calls = %d", cfg.MaxInspectCalls)
	}
	if cfg.MaxToolCalls["bash"] != 5 {
		t.Fatalf("max_tool_calls = %+v", cfg.MaxToolCalls)
	}
}
