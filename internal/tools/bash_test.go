package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestBashCancelStopsPromptly(t *testing.T) {
	env := &Env{Dir: t.TempDir()}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := (&Bash{}).Run(ctx, json.RawMessage(`{"command":"sleep 30 | cat"}`), env)
		done <- err
	}()
	time.Sleep(150 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("bash did not stop after cancel")
	}
}

func TestBashDefaultTimeout(t *testing.T) {
	old := defaultBashTimeout
	defaultBashTimeout = 50 * time.Millisecond
	defer func() { defaultBashTimeout = old }()
	env := &Env{Dir: t.TempDir()}
	out, err := (&Bash{}).Run(context.Background(), json.RawMessage(`{"command":"sleep 1"}`), env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "timed out") {
		t.Fatalf("output = %q, want a timeout", out)
	}
}

func TestBashDeniedWithFeedback(t *testing.T) {
	env := &Env{Dir: t.TempDir(), Permit: func(string, string) Decision {
		return Decision{Feedback: "use printf instead"}
	}}
	_, err := (&Bash{}).Run(context.Background(), json.RawMessage(`{"command":"echo hi"}`), env)
	if err == nil || !strings.Contains(err.Error(), "use printf instead") {
		t.Fatalf("got %v, want feedback in error", err)
	}
}

func TestBashSearchOutsideWorkspace(t *testing.T) {
	env := &Env{Dir: t.TempDir()}
	outside := t.TempDir()
	command, _ := json.Marshal(map[string]string{"command": "ls " + outside})
	if _, err := (&Bash{}).Run(context.Background(), command, env); err != nil {
		t.Fatalf("searching outside the workspace should run: %v", err)
	}
}
