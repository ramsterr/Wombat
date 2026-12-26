package cli

import (
	"bufio"
	"fmt"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"

	"github.com/ramsterr/Wombat/internal/config"
	"github.com/ramsterr/Wombat/internal/tools"
)

// Version, Commit, and Date are stamped at build time with
// -ldflags "-X github.com/ramsterr/Wombat/internal/cli.Version=...".
// Local builds report "dev".
var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)

func init() {
	if Version != "dev" {
		return
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return
	}
	if v := strings.TrimSpace(info.Main.Version); v != "" && v != "(devel)" {
		Version = devVersion(strings.TrimPrefix(v, "v"))
	}
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			if Commit == "none" {
				Commit = setting.Value
			}
		case "vcs.time":
			if Date == "unknown" {
				Date = setting.Value
			}
		}
	}
}

// devVersion turns a Go pseudo-version into the short dev form. A build past
// the last tag shows as <tag>-dev. A shallow clone has no tags, so Go stamps
// it v0.0.0-<date>-<sha>; that is a source build, not an ancient 0.0.0.
func devVersion(v string) string {
	if i := strings.Index(v, "-0."); i > 0 {
		return v[:i] + "-dev"
	}
	if strings.HasPrefix(v, "0.0.0-") {
		return "dev"
	}
	return v
}

// VersionString is the human readable build description.
func VersionString() string {
	v := Version
	if Commit != "" && Commit != "none" {
		short := Commit
		if len(short) > 7 {
			short = short[:7]
		}
		v += " (" + short
		if Date != "" && Date != "unknown" {
			v += ", " + Date
		}
		v += ")"
	}
	return v
}

var colorEnabled = os.Getenv("NO_COLOR") == "" && isTTY(os.Stdout)

// isTTY reports whether the file is an interactive terminal. A character
// device is not enough: /dev/null is one too, and treating it as a terminal
// makes a non-interactive run wait for an answer that can never come.
func isTTY(f *os.File) bool {
	if f == nil {
		return false
	}
	return term.IsTerminal(int(f.Fd()))
}

func dim(s string) string     { return wrap(s, "2") }
func bold(s string) string    { return wrap(s, "1") }
func green(s string) string   { return wrap(s, "32") }
func red(s string) string     { return wrap(s, "31") }
func yellow(s string) string  { return wrap(s, "33") }
func magenta(s string) string { return wrap(s, "35") }
func blue(s string) string    { return wrap(s, "34") }
func cyan(s string) string    { return wrap(s, "36") }

func wrap(s, code string) string {
	if !colorEnabled {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

type Prompter struct {
	mu     sync.Mutex
	always map[string]bool
	in     *bufio.Reader
	tty    bool
	auto   bool
	perms  map[string]string

	// permitFn and askFn let a frontend own the prompt. The bridge uses this
	// to ask the opentui client instead of reading the terminal.
	permitFn func(kind, detail, preview string) tools.Decision
	askFn    func(q tools.Question) (string, error)
}

func newPrompter(tty, auto bool, cfg *config.Config) *Prompter {
	return &Prompter{
		always: map[string]bool{},
		in:     bufio.NewReader(os.Stdin),
		tty:    tty,
		auto:   auto,
		perms:  cfg.Permissions,
	}
}

func (p *Prompter) Permit(kind, detail string) tools.Decision {
	if p.permitFn != nil {
		return p.permitFn(kind, detail, "")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.permit(kind, detail, "")
}

// PermitPreview shows the proposed change before asking. A path alone is
// not enough to judge a write.
func (p *Prompter) PermitPreview(kind, detail, preview string) tools.Decision {
	if p.permitFn != nil {
		return p.permitFn(kind, detail, preview)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.permit(kind, detail, preview)
}

func (p *Prompter) permit(kind, detail, preview string) tools.Decision {
	if v, ok := tools.PermissionValue(p.perms, kind); ok {
		switch v {
		case "allow":
			return tools.Decision{Allow: true}
		case "deny":
			look := lookFor(tools.PermKindFor(kind))
			fmt.Fprintln(os.Stderr, look.color(look.symbol)+" [permission] "+kind+" is denied by config: "+clipLine(detail, 120))
			return tools.Decision{}
		}
	}
	if p.auto || p.always[kind] {
		return tools.Decision{Allow: true}
	}
	if !p.tty {
		fmt.Fprintln(os.Stderr, dim("[permission] "+kind+" requires approval and was refused in this non-interactive run: "+clipLine(detail, 120)+
			" — rerun with --yolo, or set permissions."+kind+" to allow"))
		return tools.Decision{Feedback: nonInteractiveNote(kind)}
	}
	if preview != "" {
		fmt.Fprintln(os.Stderr, dim("proposed change:"))
		for _, line := range strings.Split(preview, "\n") {
			switch {
			case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"):
				fmt.Fprintln(os.Stderr, dim("  "+line))
			case strings.HasPrefix(line, "+"):
				fmt.Fprintln(os.Stderr, green("  "+line))
			case strings.HasPrefix(line, "-"):
				fmt.Fprintln(os.Stderr, red("  "+line))
			case strings.HasPrefix(line, "@@"):
				fmt.Fprintln(os.Stderr, cyan("  "+line))
			default:
				fmt.Fprintln(os.Stderr, dim("  "+line))
			}
		}
	}
	look := lookFor(tools.PermKindFor(kind))
	fmt.Fprintf(os.Stderr, "%s %s\n  %s\n  %s / %s / %s, or type instructions to deny with feedback: ",
		look.color(look.symbol), look.title+" "+kind, clipLine(detail, 200),
		bold("y")+"es", bold("a")+"lways "+kind, bold("n")+"o")
	line, err := p.in.ReadString('\n')
	if err != nil {
		return tools.Decision{}
	}
	answer := strings.TrimSpace(line)
	switch strings.ToLower(answer) {
	case "y", "yes":
		return tools.Decision{Allow: true}
	case "a", "always":
		p.always[kind] = true
		return tools.Decision{Allow: true}
	case "n", "no", "":
		return tools.Decision{Feedback: declinedNote()}
	default:
		return tools.Decision{Feedback: answer}
	}
}

// permLook is how a permission request is presented: a symbol, a colour, and
// a title. Requests that go beyond the sandbox look different from ordinary
// tool permission.
type permLook struct {
	symbol string
	color  func(string) string
	title  string
}

func lookFor(kind tools.PermKind) permLook {
	switch kind {
	case tools.PermNetwork, tools.PermSandboxWrite:
		return permLook{symbol: "▲", color: magenta, title: "sandbox"}
	case tools.PermDangerous:
		return permLook{symbol: "!", color: red, title: "dangerous command"}
	case tools.PermSensitive:
		return permLook{symbol: "▲", color: red, title: "credentials file"}
	case tools.PermOutside:
		return permLook{symbol: "?", color: blue, title: "outside the workspace"}
	case tools.PermMCP:
		return permLook{symbol: "◇", color: cyan, title: "MCP tool"}
	}
	return permLook{symbol: "?", color: yellow, title: "allow"}
}

// nonInteractiveNote explains a refusal that nobody could approve, so the
// model tells the user what it needs instead of quietly continuing.
func nonInteractiveNote(kind string) string {
	return "no one is available to approve this call in a non-interactive run, so it was refused. " +
		"Do not claim it was done. Tell the user this step needs approval: rerun with --yolo, " +
		"or set permissions." + kind + " to allow, then repeat the task."
}

// declinedNote is what the model sees when the user says no.
func declinedNote() string {
	return "the user declined this call. Do not claim it was done. Continue without it, " +
		"or tell the user what you need in order to proceed."
}

// AskUser asks the user a question and waits for the answer. In a
// non-interactive run there is nobody to answer, so it says so instead of
// reading whatever bytes happen to be on stdin.
func (p *Prompter) AskUser(q tools.Question) (string, error) {
	if p.askFn != nil {
		return p.askFn(q)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.tty {
		return "", fmt.Errorf("this run has no terminal to ask the user in — run it interactively, or rephrase the task")
	}
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, yellow("?")+" "+q.Question)
	for i, o := range q.Options {
		fmt.Fprintf(os.Stderr, "  %d) %s", i+1, o.Label)
		if o.Description != "" {
			fmt.Fprintf(os.Stderr, " - %s", o.Description)
		}
		fmt.Fprintln(os.Stderr)
	}
	fmt.Fprint(os.Stderr, "  (number, or type your own answer): ")
	line, err := p.in.ReadString('\n')
	if err != nil {
		return "", nil
	}
	answer := strings.TrimSpace(line)
	if answer == "" {
		return "", nil
	}
	if n, err := strconv.Atoi(answer); err == nil && n >= 1 && n <= len(q.Options) {
		return q.Options[n-1].Label, nil
	}
	return answer, nil
}

func clipLine(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

type spinner struct {
	stop chan struct{}
	done chan struct{}
	on   bool
}

func startSpinner(label string) *spinner {
	s := &spinner{stop: make(chan struct{}), done: make(chan struct{}), on: isTTY(os.Stderr) && colorEnabled}
	if !s.on {
		close(s.done)
		return s
	}
	go func() {
		defer close(s.done)
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		i := 0
		t := time.NewTicker(80 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-s.stop:
				fmt.Fprint(os.Stderr, "\r\033[2K")
				return
			case <-t.C:
				fmt.Fprintf(os.Stderr, "\r\033[2K%s %s", frames[i], dim(label))
				i = (i + 1) % len(frames)
			}
		}
	}()
	return s
}

func (s *spinner) Stop() {
	if s.on {
		close(s.stop)
	}
	<-s.done
}

func humanTokens(n int) string {
	if n >= 1000 {
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	return fmt.Sprintf("%d", n)
}
