package report

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestExtract(t *testing.T) {
	cases := []struct {
		name     string
		in       string
		kind     Kind
		text     string
		rest     string
		ok       bool
		fromAgnt bool
	}{
		{
			name: "question",
			in:   "I set up the project.\n\n<dan-report kind=\"question\">\nShould I use **SQLite** or `Postgres`?\n</dan-report>",
			kind: Question, text: "Should I use SQLite or Postgres?", rest: "I set up the project.", ok: true,
		},
		{
			name: "single quotes and synonyms",
			in:   "<dan-report kind='done'>All tests pass.</dan-report>",
			kind: Verdict, text: "All tests pass.", ok: true,
		},
		{
			name: "unquoted, upper case tag",
			in:   "<DAN-REPORT kind=update>Halfway there.</DAN-REPORT>",
			kind: Update, text: "Halfway there.", ok: true,
		},
		{
			name: "last block wins, all blocks removed",
			in:   "a <dan-report kind=\"update\">first</dan-report> b <dan-report kind=\"verdict\">second</dan-report>",
			kind: Verdict, text: "second", rest: "a  b", ok: true,
		},
		{
			name: "missing kind defaults to update",
			in:   "<dan-report>Working on it.</dan-report>",
			kind: Update, text: "Working on it.", ok: true,
		},
		{
			name: "unknown kind is guessed from punctuation",
			in:   "<dan-report kind=\"banana\">Can I delete the old API?</dan-report>",
			kind: Question, text: "Can I delete the old API?", ok: true,
		},
		{
			name: "empty block is not a report",
			in:   "text <dan-report kind=\"update\">   </dan-report>",
			ok:   false, rest: "text",
		},
		{
			name: "no block",
			in:   "Just text",
			ok:   false, rest: "Just text",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, rest, ok := Extract(c.in)
			if ok != c.ok {
				t.Fatalf("ok = %v, want %v", ok, c.ok)
			}
			if c.rest != "" && rest != c.rest {
				t.Errorf("rest = %q, want %q", rest, c.rest)
			}
			if !ok {
				return
			}
			if r.Kind != c.kind || r.Text != c.text || !r.FromAgent {
				t.Errorf("got %+v, want kind=%s text=%q", r, c.kind, c.text)
			}
		})
	}
}

func TestHeuristic(t *testing.T) {
	r := Heuristic("I refactored the parser.\n\n```go\nfunc x() {}\n```\n\nThe old API is still used by the CLI. Do you want me to remove it?")
	if r.Kind != Question || r.FromAgent {
		t.Fatalf("got %+v", r)
	}
	if !strings.HasSuffix(r.Text, "Do you want me to remove it?") || strings.Contains(r.Text, "func") {
		t.Fatalf("got %q", r.Text)
	}

	r = Heuristic("## Summary\n\n- Added tests\n- Fixed the race\n")
	if r.Kind != Verdict || r.Text != "Added tests. Fixed the race." {
		t.Fatalf("got %+v", r)
	}

	r = Heuristic("")
	if r.Kind != Verdict || r.Text == "" {
		t.Fatalf("empty output should still produce something to say: %+v", r)
	}
}

func TestSpeakable(t *testing.T) {
	in := "See [the docs](https://example.com/x) and https://foo.bar/baz.\n> quoted **bold** _it_ <b>tag</b>"
	got := Speakable(in)
	want := "See the docs and a link quoted bold it tag"
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestTruncationKeepsClosingQuestion(t *testing.T) {
	long := strings.Repeat("I changed a lot of things in the codebase today. ", 20) + "Should I open a pull request?"
	got := Speakable(long)
	if utf8.RuneCountInString(got) > MaxSpokenChars {
		t.Fatalf("too long: %d", utf8.RuneCountInString(got))
	}
	if !strings.HasSuffix(got, "Should I open a pull request?") {
		t.Fatalf("question lost: %q", got)
	}

	words := strings.Repeat("word ", 200)
	got = Speakable(words)
	if utf8.RuneCountInString(got) > MaxSpokenChars+1 || !strings.HasSuffix(got, "…") {
		t.Fatalf("bad truncation: %q", got)
	}
}

func TestIsStop(t *testing.T) {
	for _, s := range []string{"stop", "Stop.", " that's all! ", "Goodbye", "/exit"} {
		if !IsStop(s) {
			t.Errorf("IsStop(%q) = false", s)
		}
	}
	for _, s := range []string{"don't stop", "stop using SQLite", "yes", ""} {
		if IsStop(s) {
			t.Errorf("IsStop(%q) = true", s)
		}
	}
}

func TestInstructionsMentionBlock(t *testing.T) {
	for _, auto := range []bool{true, false} {
		s := Instructions(auto)
		if !strings.Contains(s, `<dan-report kind="KIND">`) || !strings.Contains(s, "verdict") {
			t.Fatal("instructions must describe the report block")
		}
	}
}
