package ui

import (
	"bytes"
	"strings"
	"testing"

	"github.com/redjanym/dan/cli/internal/agent"
	"github.com/redjanym/dan/cli/internal/report"
)

func TestCleanKeepsTextAndDropsControlCharacters(t *testing.T) {
	cases := map[string]string{
		"plain text, ünïcödé and 🎙":         "plain text, ünïcödé and 🎙",
		"line one\n\tline two":              "line one\n\tline two",
		"\x1b[2J\x1b[31mred":                "[2J[31mred",
		"\x1b]0;new title\x07":              "]0;new title",
		"safe\rspoofed":                     "safespoofed",
		"back\x08\x08space\x7f":             "backspace",
		"8-bit CSI \u009b31m and \u0090 ok": "8-bit CSI 31m and  ok",
	}
	for in, want := range cases {
		if got := clean(in); got != want {
			t.Errorf("clean(%q) = %q, want %q", in, got, want)
		}
	}
}

// Nothing the agent or the app sends may reach the terminal as an escape
// sequence, whichever way it is printed.
func TestOutputFromOutsideCannotControlTheTerminal(t *testing.T) {
	const evil = "\x1b]52;c;ZXZpbA==\x07\x1b[1A\x1b[2Kgone\r"
	var out bytes.Buffer
	u := New(&out)
	u.Verbose = true

	u.Banner(evil, evil, true)
	u.Info("session %s", evil)
	u.Warn("%s", evil)
	u.Error("%s", evil)
	for _, kind := range []agent.EventKind{agent.EventText, agent.EventTool, agent.EventThinking, agent.EventError} {
		u.Event(agent.Event{Kind: kind, Text: evil})
	}
	u.Report(report.Report{Kind: report.Question, Text: evil})
	u.Human(evil, "voice")
	u.Noted(evil, evil)
	u.TurnStart(evil, 1)

	if strings.ContainsAny(out.String(), "\x1b\x07\r") {
		t.Fatalf("control characters reached the terminal: %q", out.String())
	}
	if !strings.Contains(out.String(), "gone") {
		t.Fatalf("the visible text should survive: %q", out.String())
	}
}
