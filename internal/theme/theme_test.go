package theme

import "testing"

func TestCatalog(t *testing.T) {
	got := Catalog()
	if len(got) != 15 {
		t.Fatalf("catalog has %d themes, want 15", len(got))
	}
	if got[0].Name != "wombat" {
		t.Fatalf("first theme is %q, want wombat", got[0].Name)
	}
	seen := map[string]bool{}
	for _, th := range got {
		if seen[th.Name] {
			t.Fatalf("duplicate theme %q", th.Name)
		}
		seen[th.Name] = true
		if th.Label == "" || th.Blurb == "" {
			t.Fatalf("theme %q is missing label or blurb", th.Name)
		}
		for _, key := range []string{"ink", "surface", "panel", "border", "text", "dim", "faint", "accent", "accent2", "green", "red", "warn", "link", "code", "sandbox", "outside"} {
			if th.Colors[key] == "" {
				t.Fatalf("theme %q is missing color %q", th.Name, key)
			}
		}
	}
	got[0].Colors["accent"] = "#000000"
	if Catalog()[0].Colors["accent"] == "#000000" {
		t.Fatal("Catalog shares its color map with callers")
	}
}
