package cli

import "testing"

func TestDevVersion(t *testing.T) {
	cases := map[string]string{
		"0.2.7-0.20261101074110-a8eaf7d": "0.2.7-dev",
		"0.0.0-20261218201245-275666a":   "dev",
		"1.4.0":                          "1.4.0",
	}
	for in, want := range cases {
		if got := devVersion(in); got != want {
			t.Errorf("devVersion(%q) = %q, want %q", in, got, want)
		}
	}
}
