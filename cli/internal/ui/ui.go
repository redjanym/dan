// Package ui renders the dan session in the terminal.
//
// Almost everything it prints comes from somewhere else: the agent's prose,
// the commands it runs, file contents it quotes, replies from the app. Every
// method therefore passes that text through clean, so none of it can smuggle
// terminal escape sequences onto the screen.
package ui

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/redjanym/dan/cli/internal/agent"
	"github.com/redjanym/dan/cli/internal/report"
)

// UI writes human-friendly session output.
type UI struct {
	mu      sync.Mutex
	out     io.Writer
	color   bool
	Verbose bool
}

// New returns a UI. Color is enabled when out is a terminal and NO_COLOR is
// not set.
func New(out io.Writer) *UI {
	return &UI{out: out, color: isTerminal(out) && os.Getenv("NO_COLOR") == ""}
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

const (
	reset   = "\x1b[0m"
	bold    = "\x1b[1m"
	dim     = "\x1b[2m"
	red     = "\x1b[31m"
	green   = "\x1b[32m"
	yellow  = "\x1b[33m"
	blue    = "\x1b[34m"
	magenta = "\x1b[35m"
	cyan    = "\x1b[36m"
)

// clean removes control characters (escape sequences, carriage returns,
// backspaces, …) from text that dan did not write itself. Without this, agent
// output could recolor or rewrite earlier lines, retitle the window or, on
// some terminals, do worse. Newlines and tabs are kept.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n', r == '\t':
			return r
		case r < 0x20, r >= 0x7f && r < 0xa0:
			return -1
		}
		return r
	}, s)
}

func (u *UI) paint(code, s string) string {
	if !u.color {
		return s
	}
	return code + s + reset
}

func (u *UI) println(s string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	fmt.Fprintln(u.out, s)
}

// Banner introduces the session.
func (u *UI) Banner(agentName, sessionName string, autonomous bool) {
	mode := "autonomous"
	if !autonomous {
		mode = "step by step"
	}
	u.println(u.paint(bold+magenta, "◉ dan") + u.paint(dim, clean(fmt.Sprintf("  %s · %s · %s", agentName, sessionName, mode))))
}

// Info prints a dim informational line.
func (u *UI) Info(format string, args ...any) {
	u.println(u.paint(dim, clean(fmt.Sprintf(format, args...))))
}

// Warn prints a warning.
func (u *UI) Warn(format string, args ...any) {
	u.println(u.paint(yellow, "! "+clean(fmt.Sprintf(format, args...))))
}

// Error prints an error.
func (u *UI) Error(format string, args ...any) {
	u.println(u.paint(red, "✗ "+clean(fmt.Sprintf(format, args...))))
}

// Bridge reports the app connection state.
func (u *UI) Bridge(connected bool) {
	if connected {
		u.println(u.paint(green, "● Connected to Dan.app") + u.paint(dim, " — messages will be spoken; answer by voice or type here"))
	} else {
		u.println(u.paint(dim, "○ Dan.app not connected — answer in this terminal (dan keeps trying to reach the app)"))
	}
}

// Event renders live agent progress.
func (u *UI) Event(e agent.Event) {
	text := clean(e.Text)
	switch e.Kind {
	case agent.EventText:
		_, rest, _ := report.Extract(text)
		rest = strings.TrimSpace(rest)
		if rest != "" {
			u.println(indent(rest, "  "))
		}
	case agent.EventTool:
		u.println(u.paint(cyan, "  ↳ ") + u.paint(dim, text))
	case agent.EventThinking:
		if u.Verbose {
			u.println(u.paint(dim, indent(text, "  ┆ ")))
		}
	case agent.EventError:
		u.println(u.paint(yellow, "  ! "+text))
	}
}

// Report renders the spoken report.
func (u *UI) Report(r report.Report) {
	label, code := "UPDATE", blue
	switch r.Kind {
	case report.Question:
		label, code = "QUESTION", magenta
	case report.Verdict:
		label, code = "VERDICT", green
	case report.Error:
		label, code = "ERROR", red
	}
	u.println("")
	u.println(u.paint(bold+code, "🔊 "+label) + "  " + u.paint(bold, clean(r.Text)))
}

// WaitingForHuman prints the reply prompt.
func (u *UI) WaitingForHuman(appConnected bool) {
	where := "type your answer"
	if appConnected {
		where = "answer in Dan.app or type here"
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	fmt.Fprint(u.out, u.paint(dim, "  ("+where+")")+"\n"+u.paint(bold+magenta, "you › "))
}

// Human echoes an answer that did not come from the keyboard.
func (u *UI) Human(text, source string) {
	icon := "🎙"
	if source != "voice" {
		icon = "⌨"
	}
	u.println(u.paint(bold+magenta, clean(fmt.Sprintf("%s %s", icon, text))))
}

// Noted acknowledges input received while the agent works.
func (u *UI) Noted(text, source string) {
	u.println(u.paint(dim, clean(fmt.Sprintf("  ✎ noted (%s), passing it on after this step: %s", source, text))))
}

// TurnStart marks the beginning of an agent turn.
func (u *UI) TurnStart(agentName string, n int) {
	u.println("")
	u.println(u.paint(dim, clean(fmt.Sprintf("── %s · turn %d ──", agentName, n))))
}

// Cost prints the session's cost as reported by the agent, when known.
func (u *UI) Cost(total float64) {
	if total <= 0 {
		return
	}
	u.println(u.paint(dim, fmt.Sprintf("  $%.4f so far", total)))
}

func indent(s, prefix string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return strings.Join(lines, "\n")
}
