package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("WOMBAT_HOME", t.TempDir())
	t.Setenv("WOMBAT_CONFIG", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provider != "openai" {
		t.Fatalf("defaults = %+v", cfg)
	}
	if !cfg.Orchestrator {
		t.Fatalf("orchestrator defaults = %+v", cfg)
	}
	if cfg.MaxParallelScouts != DefaultMaxParallelScouts {
		t.Fatalf("worker defaults = %+v", cfg)
	}
	if !cfg.Checkpoints || cfg.RequireVerification {
		t.Fatalf("safety defaults = %+v", cfg)
	}
	if cfg.Permissions["bash"] != "allow" || cfg.Permissions["write"] != "allow" {
		t.Fatalf("permissions should default to allow: %+v", cfg.Permissions)
	}
	if cfg.MaxParallelWriters != DefaultMaxParallelWriters {
		t.Fatalf("writer defaults = %+v", cfg)
	}
	if _, ok := cfg.Providers["ollama"]; !ok {
		t.Fatalf("ollama preset missing")
	}
	if cfg.Permission("bash") != "allow" || cfg.Permission("write") != "allow" {
		t.Fatalf("default permissions wrong: %+v", cfg.Permissions)
	}
	if cfg.Mouse {
		t.Fatal("mouse reporting must be off by default so text selection works")
	}
	if !cfg.ShowThinking {
		t.Fatal("thinking must be visible by default")
	}
	if cfg.Theme != "monokai" {
		t.Fatalf("default theme = %q, want monokai", cfg.Theme)
	}
	if cfg.ToolProfile != "minimal" {
		t.Fatalf("tool profile = %q, want minimal", cfg.ToolProfile)
	}
	if cfg.Version != 6 {
		t.Fatalf("config version = %d, want 6", cfg.Version)
	}
}

func TestAPIKeyDoesNotCrossProviders(t *testing.T) {
	t.Setenv("OPENCODE_API_KEY", "")
	t.Setenv("OPENCODE_GO_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "sk-openai")
	cfg := Defaults()
	pc := cfg.Providers["opencode-go"]
	if got := cfg.APIKey("opencode-go", pc); got != "" {
		t.Fatalf("opencode-go must not inherit OPENAI_API_KEY: %q", got)
	}
	if got := cfg.APIKey("openai", cfg.Providers["openai"]); got != "sk-openai" {
		t.Fatalf("openai key = %q", got)
	}
}

func TestOldConfigTurnsOffMouse(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WOMBAT_HOME", home)
	t.Setenv("WOMBAT_CONFIG", "")
	raw := `{"version":2,"provider":"openai","model":"gpt-5","mouse":true}`
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mouse {
		t.Error("an old config with mouse:true should be migrated to selection-friendly mouse:false")
	}
	if !cfg.ShowThinking {
		t.Error("an old config should migrate to visible thinking")
	}
	if cfg.Theme != "monokai" {
		t.Errorf("migrated theme = %q, want monokai", cfg.Theme)
	}
	if cfg.Version != 6 {
		t.Errorf("migrated version = %d, want 6", cfg.Version)
	}
	if cfg.ToolProfile != "minimal" {
		t.Errorf("migrated tool profile = %q, want minimal", cfg.ToolProfile)
	}
}

func TestSaveLoadRoundtrip(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WOMBAT_HOME", home)
	t.Setenv("WOMBAT_CONFIG", "")
	cfg, _ := Load()
	cfg.Provider = "ollama"
	cfg.Model = "llama3"
	cfg.Providers["ollama"].NumCtx = 16384
	cfg.Permissions["bash"] = "deny"
	cfg.Orchestrator = false
	cfg.MaxParallelScouts = 2
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}

	fi, err := os.Stat(filepath.Join(home, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("config perms = %v, want 0600", fi.Mode().Perm())
	}

	reloaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Provider != "ollama" || reloaded.Model != "llama3" {
		t.Fatalf("reloaded = %+v", reloaded)
	}
	if reloaded.Providers["ollama"].NumCtx != 16384 {
		t.Errorf("num_ctx not persisted")
	}
	if reloaded.Permission("bash") != "deny" {
		t.Errorf("permission not persisted")
	}
	if reloaded.Orchestrator || reloaded.MaxParallelScouts != 2 {
		t.Errorf("orchestrator config not persisted: %+v", reloaded)
	}
	if reloaded.MaxParallelScouts != 2 {
		t.Errorf("worker config not persisted: %+v", reloaded)
	}
}

func TestAPIKeyResolution(t *testing.T) {
	t.Setenv("WOMBAT_HOME", t.TempDir())
	t.Setenv("WOMBAT_CONFIG", "")
	cfg, _ := Load()

	p := cfg.Providers["openai"]
	p.APIKey = "sk-config"
	if got := cfg.APIKey("openai", p); got != "sk-config" {
		t.Errorf("config key should win, got %q", got)
	}
	p.APIKey = ""
	t.Setenv("OPENAI_API_KEY", "sk-env")
	if got := cfg.APIKey("openai", p); got != "sk-env" {
		t.Errorf("env key should be used, got %q", got)
	}
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OPENROUTER_API_KEY", "sk-or")
	if got := cfg.APIKey("openrouter", cfg.Providers["openrouter"]); got != "sk-or" {
		t.Errorf("preset env key should be used, got %q", got)
	}
}

func TestGeminiPresetAndAPIKey(t *testing.T) {
	t.Setenv("WOMBAT_HOME", t.TempDir())
	t.Setenv("WOMBAT_CONFIG", "")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GOOGLE_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "sk-openai")
	cfg := Defaults()

	pc, ok := cfg.Providers["gemini"]
	if !ok {
		t.Fatal("gemini preset missing")
	}
	if pc.Kind != "google" || pc.BaseURL != "https://generativelanguage.googleapis.com" {
		t.Fatalf("gemini preset = %+v", pc)
	}
	if got := cfg.APIKey("gemini", pc); got != "" {
		t.Fatalf("gemini must not inherit another provider's key: %q", got)
	}

	t.Setenv("GOOGLE_API_KEY", "google-key")
	if got := cfg.APIKey("gemini", pc); got != "google-key" {
		t.Fatalf("GOOGLE_API_KEY fallback = %q", got)
	}

	t.Setenv("GEMINI_API_KEY", "gemini-key")
	if got := cfg.APIKey("gemini", pc); got != "gemini-key" {
		t.Fatalf("GEMINI_API_KEY should win: %q", got)
	}

	pc.APIKey = "config-key"
	if got := cfg.APIKey("gemini", pc); got != "config-key" {
		t.Fatalf("config key should win: %q", got)
	}
}

func TestOldConfigGetsSimplePermissions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WOMBAT_HOME", home)
	t.Setenv("WOMBAT_CONFIG", "")
	path := Path()
	old := `{"version":1,"provider":"openai","model":"m","permissions":{"bash":"ask","write":"ask","edit":"ask"}}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Permissions["bash"] != "allow" || cfg.Permissions["write"] != "allow" {
		t.Errorf("an old config should get the simple permissions: %+v", cfg.Permissions)
	}
	if cfg.Model != "m" {
		t.Errorf("the migration must not touch the model: %q", cfg.Model)
	}
}

func TestFullWorkersDefaultOn(t *testing.T) {
	if !Defaults().FullWorkers() {
		t.Fatal("full worker access should default on")
	}
	off := false
	cfg := Defaults()
	cfg.WorkerFullAccess = &off
	if cfg.FullWorkers() {
		t.Fatal("worker_full_access=false should disable full access")
	}
}
func TestClaudeCodePresetIsKeyless(t *testing.T) {
	preset, ok := PresetByName("claude-code")
	if !ok {
		t.Fatal("claude-code preset missing")
	}
	if preset.Kind != "claude-code" || !preset.NoKey {
		t.Fatalf("preset = %+v", preset)
	}
	cfg := Defaults()
	pc := cfg.Providers["claude-code"]
	if pc == nil || pc.Kind != "claude-code" {
		t.Fatalf("provider = %+v", pc)
	}
	if key := cfg.APIKey("claude-code", pc); key != "" {
		t.Fatalf("api key = %q", key)
	}
	if !NoKey("claude-code", pc) {
		t.Fatal("claude-code should need no API key")
	}
	if NoKey("openai", cfg.Providers["openai"]) {
		t.Fatal("openai needs an API key")
	}
}

func TestDisabledActiveProviderIsRejected(t *testing.T) {
	cfg := Defaults()
	cfg.Provider = "claude-code"
	cfg.Providers["claude-code"].Disabled = true
	_, _, err := cfg.Active()
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("error = %v", err)
	}
	cfg.Providers["claude-code"].Disabled = false
	if _, _, err := cfg.Active(); err != nil {
		t.Fatalf("enabled provider should load: %v", err)
	}
}

func TestCompactionAndBudgetDefaults(t *testing.T) {
	cfg := Defaults()
	if cfg.CompactAuto == nil || !*cfg.CompactAuto {
		t.Fatal("auto-compaction should default on")
	}
	if cfg.CompactSummaryTokens != 8192 {
		t.Fatalf("summary tokens = %d", cfg.CompactSummaryTokens)
	}
	if cfg.CompactAt != DefaultCompactAt {
		t.Fatalf("compact_at = %d", cfg.CompactAt)
	}
	if cfg.CompactPolicy != "fixed" {
		t.Fatalf("compact policy = %q", cfg.CompactPolicy)
	}
	if cfg.MaxAttempts != 3 {
		t.Fatalf("max attempts = %d", cfg.MaxAttempts)
	}
	if cfg.MaxVerifyCalls != 2 {
		t.Fatalf("max verify calls = %d", cfg.MaxVerifyCalls)
	}
	if cfg.MaxInspectCalls != 8 {
		t.Fatalf("max inspect calls = %d", cfg.MaxInspectCalls)
	}
}

func TestCompactionAndBudgetKeysLoad(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WOMBAT_HOME", home)
	t.Setenv("WOMBAT_CONFIG", "")
	raw := `{
		"version":5,"provider":"openai","model":"gpt-5",
		"compact_at":150000,"compact_auto":false,"compact_policy":"adaptive","compact_summary_tokens":4096,"compact_model":"cheap-model",
		"max_steps":20,"token_budget":500000,"max_attempts":2,
		"max_tool_calls":{"bash":5}
	}`
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CompactAt != 150000 || cfg.CompactAuto == nil || *cfg.CompactAuto {
		t.Fatalf("compaction = %d auto=%v", cfg.CompactAt, cfg.CompactAuto)
	}
	if cfg.CompactPolicy != "adaptive" {
		t.Fatalf("compact policy = %q", cfg.CompactPolicy)
	}
	if cfg.CompactModel != "cheap-model" {
		t.Fatalf("compact model = %q", cfg.CompactModel)
	}
	if cfg.CompactSummaryTokens != 4096 || cfg.MaxSteps != 20 || cfg.TokenBudget != 500000 || cfg.MaxAttempts != 2 {
		t.Fatalf("budgets = %+v", cfg)
	}
	if cfg.MaxToolCalls["bash"] != 5 {
		t.Fatalf("max_tool_calls = %+v", cfg.MaxToolCalls)
	}
}

func TestZeroGuardValuesRoundTrip(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WOMBAT_HOME", home)
	t.Setenv("WOMBAT_CONFIG", "")
	cfg := Defaults()
	cfg.CompactAt = 0
	cfg.MaxAttempts = 0
	cfg.MaxVerifyCalls = 0
	cfg.MaxInspectCalls = 0
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.CompactAt != 0 || loaded.MaxAttempts != 0 || loaded.MaxVerifyCalls != 0 || loaded.MaxInspectCalls != 0 {
		t.Fatalf("zero guards did not round-trip: %+v", loaded)
	}
}
