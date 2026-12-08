// Package report turns an agent's turn output into a short, speakable
// message: a question, a progress update or a verdict.
//
// Agents are instructed (see Instructions) to end every turn with
//
//	<dan-report kind="question">Should I use SQLite or Postgres?</dan-report>
//
// Extract finds that block. When an agent forgets it, Heuristic derives a
// reasonable report from the raw text.
package report

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Kind of report. Values match the wire protocol's message kinds.
type Kind string

const (
	Question Kind = "question"
	Update   Kind = "update"
	Verdict  Kind = "verdict"
	Error    Kind = "error"
)

// Report is what gets spoken to the human.
type Report struct {
	Kind Kind
	Text string
	// FromAgent is true when the agent wrote the report itself, false when
	// it was derived heuristically.
	FromAgent bool
}

// MaxSpokenChars caps the spoken text; longer reports are cut at a sentence
// boundary.
const MaxSpokenChars = 420

var blockRe = regexp.MustCompile(`(?is)<dan-report\b([^>]*)>(.*?)</dan-report\s*>`)
var kindAttrRe = regexp.MustCompile(`(?i)\bkind\s*=\s*["']?([a-z]+)["']?`)

// Extract returns the last <dan-report> block in output, and output with
// every block removed. ok is false when no usable block was found.
func Extract(output string) (r Report, rest string, ok bool) {
	matches := blockRe.FindAllStringSubmatchIndex(output, -1)
	if len(matches) == 0 {
		return Report{}, output, false
	}
	last := matches[len(matches)-1]
	attrs := output[last[2]:last[3]]
	body := output[last[4]:last[5]]
	rest = strings.TrimSpace(blockRe.ReplaceAllString(output, ""))

	kind := Update
	if m := kindAttrRe.FindStringSubmatch(attrs); m != nil {
		kind = normalizeKind(m[1])
	}
	text := Speakable(body)
	if text == "" {
		return Report{}, rest, false
	}
	if kind == "" {
		kind = guessKind(text)
	}
	return Report{Kind: kind, Text: text, FromAgent: true}, rest, true
}

func normalizeKind(s string) Kind {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "question", "ask", "decision", "input":
		return Question
	case "update", "progress", "status":
		return Update
	case "verdict", "done", "complete", "completed", "result", "final":
		return Verdict
	case "error", "failure", "failed", "blocked":
		return Error
	}
	return ""
}

// Heuristic derives a report from plain agent output: the last paragraph,
// cleaned up for speech. It never returns Update, so an autonomous loop
// stops and waits for the human instead of spinning on a guess.
func Heuristic(output string) Report {
	text := Speakable(lastParagraph(stripCodeBlocks(output)))
	if text == "" {
		return Report{Kind: Verdict, Text: "The agent finished its turn without a summary."}
	}
	return Report{Kind: guessKind(text), Text: text}
}

func guessKind(text string) Kind {
	if strings.HasSuffix(strings.TrimSpace(text), "?") {
		return Question
	}
	return Verdict
}

var codeFenceRe = regexp.MustCompile("(?s)```.*?```")

func stripCodeBlocks(s string) string {
	return codeFenceRe.ReplaceAllString(s, " ")
}

func lastParagraph(s string) string {
	paras := regexp.MustCompile(`\n\s*\n`).Split(strings.TrimSpace(s), -1)
	for i := len(paras) - 1; i >= 0; i-- {
		p := strings.TrimSpace(paras[i])
		if p == "" {
			continue
		}
		// A short trailing line such as "Let me know!" is better spoken
		// together with the paragraph before it.
		if prev := strings.TrimSpace(paras[max(i-1, 0)]); i > 0 && utf8.RuneCountInString(p) < 60 && !headingRe.MatchString(prev) {
			return prev + "\n" + p
		}
		return p
	}
	return ""
}

var (
	mdLinkRe     = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	urlRe        = regexp.MustCompile(`https?://\S+`)
	inlineCodeRe = regexp.MustCompile("`([^`]*)`")
	emphasisRe   = regexp.MustCompile(`(\*\*|__|\*|_|~~)([^*_~]+)(\*\*|__|\*|_|~~)`)
	headingRe    = regexp.MustCompile(`(?m)^\s{0,3}#{1,6}\s+`)
	bulletRe     = regexp.MustCompile(`(?m)^\s*(?:[-*+•]|\d+[.)])\s+`)
	quoteRe      = regexp.MustCompile(`(?m)^\s*>\s?`)
	htmlTagRe    = regexp.MustCompile(`</?[a-zA-Z][^>]*>`)
	spaceRe      = regexp.MustCompile(`\s+`)
)

// Speakable strips markdown, links, code fences and extra whitespace so the
// text reads naturally through text-to-speech, and caps its length.
func Speakable(s string) string {
	s = stripCodeBlocks(s)
	s = mdLinkRe.ReplaceAllString(s, "$1")
	s = urlRe.ReplaceAllString(s, "a link")
	s = inlineCodeRe.ReplaceAllString(s, "$1")
	s = headingRe.ReplaceAllString(s, "")
	s = quoteRe.ReplaceAllString(s, "")
	// Turn list items into sentences.
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if bulletRe.MatchString(l) {
			l = strings.TrimSpace(bulletRe.ReplaceAllString(l, ""))
			if l != "" && !endsSentence(l) {
				l += "."
			}
			lines[i] = l
		}
	}
	s = strings.Join(lines, "\n")
	for i := 0; i < 3; i++ { // nested emphasis
		s = emphasisRe.ReplaceAllString(s, "$2")
	}
	s = htmlTagRe.ReplaceAllString(s, "")
	s = strings.TrimSpace(spaceRe.ReplaceAllString(s, " "))
	return truncateSentences(s, MaxSpokenChars)
}

func endsSentence(s string) bool {
	r, _ := utf8.DecodeLastRuneInString(s)
	return r == '.' || r == '!' || r == '?' || r == ':' || r == ';'
}

// truncateSentences cuts s to at most max characters, preferring to end on a
// sentence boundary, and always keeps a final question intact when possible.
func truncateSentences(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	// The closing question is the most important part of a long message:
	// keep it whole and shorten what comes before it.
	if strings.HasSuffix(s, "?") {
		if i := strings.LastIndexAny(strings.TrimSuffix(s, "?"), ".!?"); i > 0 {
			q := strings.TrimSpace(s[i+1:])
			if n := utf8.RuneCountInString(q); n < max/2 {
				return truncateSentences(strings.TrimSpace(s[:i+1]), max-n-1) + " " + q
			}
		}
	}
	runes := []rune(s)
	cut := string(runes[:max])
	if i := strings.LastIndexAny(cut, ".!?"); i > max/3 {
		return strings.TrimSpace(cut[:i+1])
	}
	if i := strings.LastIndexFunc(cut, unicode.IsSpace); i > 0 {
		cut = cut[:i]
	}
	return strings.TrimSpace(cut) + "…"
}
