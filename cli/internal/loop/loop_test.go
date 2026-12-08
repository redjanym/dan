package loop

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redjanym/dan/cli/internal/agent"
	"github.com/redjanym/dan/cli/internal/bridge"
	"github.com/redjanym/dan/cli/internal/proto"
	"github.com/redjanym/dan/cli/internal/ui"
)

// scriptedAgent answers each turn from a script and records the prompts.
type scriptedAgent struct {
	mu      sync.Mutex
	outputs []string
	errs    []error
	prompts []string
	ids     []string
	onTurn  func(n int) // called during a turn (to simulate input meanwhile)
}

func (a *scriptedAgent) Name() string    { return "fake" }
func (a *scriptedAgent) CanResume() bool { return true }
func (a *scriptedAgent) Run(ctx context.Context, t agent.Turn, emit func(agent.Event)) (agent.Result, error) {
	a.mu.Lock()
	n := len(a.prompts)
	a.prompts = append(a.prompts, t.Prompt)
	a.ids = append(a.ids, t.SessionID)
	a.mu.Unlock()
	if t.Instructions == "" {
		return agent.Result{}, errors.New("instructions missing")
	}
	if a.onTurn != nil {
		a.onTurn(n)
	}
	if n < len(a.errs) && a.errs[n] != nil {
		return agent.Result{}, a.errs[n]
	}
	if n >= len(a.outputs) {
		return agent.Result{SessionID: "sess", Text: `<dan-report kind="verdict">Nothing more to do.</dan-report>`}, nil
	}
	if emit != nil {
		emit(agent.Event{Kind: agent.EventTool, Text: "Bash: true"})
	}
	return agent.Result{SessionID: "sess", Text: a.outputs[n], CostUSD: float64(n+1) / 10}, nil
}

// fakeBridge records envelopes and lets tests answer questions.
type fakeBridge struct {
	mu        sync.Mutex
	sent      []proto.Envelope
	resolved  []string
	replies   chan bridge.Reply
	connected bool
	// answer is called for every message expecting a reply.
	answer func(e proto.Envelope)
}

func newFakeBridge() *fakeBridge {
	return &fakeBridge{replies: make(chan bridge.Reply, 8), connected: true}
}

func (b *fakeBridge) Send(e proto.Envelope) error {
	b.mu.Lock()
	b.sent = append(b.sent, e)
	answer := b.answer
	b.mu.Unlock()
	if e.Type == proto.TypeMessage && e.ExpectsReply && answer != nil {
		go answer(e)
	}
	return nil
}
func (b *fakeBridge) Resolve(id, by string) {
	b.mu.Lock()
	b.resolved = append(b.resolved, id+":"+by)
	b.mu.Unlock()
}
func (b *fakeBridge) ClearPending(string)          {}
func (b *fakeBridge) Replies() <-chan bridge.Reply { return b.replies }
func (b *fakeBridge) Connected() bool              { return b.connected }

func (b *fakeBridge) messages() []proto.Envelope {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []proto.Envelope
	for _, e := range b.sent {
		if e.Type == proto.TypeMessage {
			out = append(out, e)
		}
	}
	return out
}

func run(t *testing.T, o Options) (Summary, error, string) {
	t.Helper()
	var out bytes.Buffer
	o.UI = ui.New(&out)
	if o.SessionName == "" {
		o.SessionName = "demo"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sum, err := Run(ctx, o)
	return sum, err, out.String()
}

func voice(b *fakeBridge, answers ...string) {
	var mu sync.Mutex
	i := 0
	b.answer = func(e proto.Envelope) {
		mu.Lock()
		defer mu.Unlock()
		if i < len(answers) {
			b.replies <- bridge.Reply{InReplyTo: e.ID, Text: answers[i], Source: proto.SourceVoice}
			i++
		}
	}
}

func TestAutonomousUpdatesThenQuestionThenStop(t *testing.T) {
	a := &scriptedAgent{outputs: []string{
		`Step one. <dan-report kind="update">Scaffolded the app.</dan-report>`,
		`Step two. <dan-report kind="update">Added the database layer.</dan-report>`,
		`<dan-report kind="question">Should the API be public? I recommend private.</dan-report>`,
		`<dan-report kind="verdict">Done, the API is private.</dan-report>`,
	}}
	b := newFakeBridge()
	voice(b, "keep it private", "stop")
	sum, err, out := run(t, Options{Agent: a, Bridge: b, Prompt: "build an API", Autonomous: true, ReportRetry: true})
	if err != nil {
		t.Fatal(err)
	}
	wantPrompts := []string{"build an API", "Continue", "Continue", "keep it private"}
	if len(a.prompts) != len(wantPrompts) {
		t.Fatalf("prompts = %q", a.prompts)
	}
	for i, w := range wantPrompts {
		if !strings.HasPrefix(a.prompts[i], w) {
			t.Errorf("prompt %d = %q, want prefix %q", i, a.prompts[i], w)
		}
	}
	if a.ids[0] != "" || a.ids[1] != "sess" {
		t.Errorf("session ids = %q (first turn new, then resumed)", a.ids)
	}
	msgs := b.messages()
	kinds := []string{}
	for _, m := range msgs {
		kinds = append(kinds, m.Kind+map[bool]string{true: "?", false: ""}[m.ExpectsReply])
	}
	want := "update,update,question?,verdict?,verdict"
	if strings.Join(kinds, ",") != want {
		t.Fatalf("messages = %s, want %s", strings.Join(kinds, ","), want)
	}
	if msgs[2].Text != "Should the API be public? I recommend private." || msgs[0].Detail != "Step one." {
		t.Fatalf("bad message contents: %+v", msgs[:3])
	}
	if sum.SessionID != "sess" || sum.Turns != 4 || sum.CostUSD != 0.4 {
		t.Fatalf("summary = %+v", sum)
	}
	if !strings.Contains(out, "QUESTION") || !strings.Contains(out, "keep it private") {
		t.Fatalf("terminal output missing pieces:\n%s", out)
	}
}

func TestStepByStepWaitsAfterUpdates(t *testing.T) {
	a := &scriptedAgent{outputs: []string{`<dan-report kind="update">Did step one.</dan-report>`}}
	b := newFakeBridge()
	voice(b, "now step two", "stop")
	if _, err, _ := run(t, Options{Agent: a, Bridge: b, Prompt: "go", Autonomous: false}); err != nil {
		t.Fatal(err)
	}
	if len(a.prompts) != 2 || a.prompts[1] != "now step two" {
		t.Fatalf("prompts = %q", a.prompts)
	}
}

func TestMaxAutoTurnsTurnsUpdateIntoQuestion(t *testing.T) {
	up := `<dan-report kind="update">Still going.</dan-report>`
	a := &scriptedAgent{outputs: []string{up, up, up, up}}
	b := newFakeBridge()
	voice(b, "stop")
	if _, err, _ := run(t, Options{Agent: a, Bridge: b, Prompt: "go", Autonomous: true, MaxAutoTurns: 2}); err != nil {
		t.Fatal(err)
	}
	if len(a.prompts) != 3 {
		t.Fatalf("expected 3 turns, got %d", len(a.prompts))
	}
	msgs := b.messages()
	q := msgs[2]
	if q.Kind != "question" || !q.ExpectsReply || !strings.Contains(q.Text, "Should I keep going?") {
		t.Fatalf("third report should become a question: %+v", q)
	}
}

func TestTerminalAnswerResolvesQuestion(t *testing.T) {
	a := &scriptedAgent{outputs: []string{`<dan-report kind="question">Tabs or spaces?</dan-report>`}}
	b := newFakeBridge()
	input := make(chan string, 2)
	b.answer = func(e proto.Envelope) {
		if e.ID == "m-1" {
			input <- "spaces"
		} else {
			input <- "stop"
		}
	}
	if _, err, _ := run(t, Options{Agent: a, Bridge: b, Input: input, Prompt: "format", Autonomous: true}); err != nil {
		t.Fatal(err)
	}
	if a.prompts[1] != "spaces" {
		t.Fatalf("prompts = %q", a.prompts)
	}
	if len(b.resolved) == 0 || b.resolved[0] != "m-1:terminal" {
		t.Fatalf("the app must be told the question was answered elsewhere: %q", b.resolved)
	}
}

func TestMissingReportRetriesThenFallsBack(t *testing.T) {
	a := &scriptedAgent{outputs: []string{
		"I did things without a report. Want me to deploy?",
		"still no block",
	}}
	b := newFakeBridge()
	voice(b, "stop")
	if _, err, _ := run(t, Options{Agent: a, Bridge: b, Prompt: "go", Autonomous: true, ReportRetry: true}); err != nil {
		t.Fatal(err)
	}
	if len(a.prompts) < 2 || !strings.Contains(a.prompts[1], "did not end with a <dan-report> block") {
		t.Fatalf("expected a retry prompt, got %q", a.prompts)
	}
	m := b.messages()[0]
	if m.Kind != "question" || m.Text != "I did things without a report. Want me to deploy?" {
		t.Fatalf("heuristic fallback failed: %+v", m)
	}
}

func TestEmptyPromptIsAskedFor(t *testing.T) {
	a := &scriptedAgent{outputs: []string{`<dan-report kind="verdict">Fixed.</dan-report>`}}
	b := newFakeBridge()
	voice(b, "fix the flaky test", "stop")
	if _, err, _ := run(t, Options{Agent: a, Bridge: b, AgentLabel: "Claude", SessionName: "shop"}); err != nil {
		t.Fatal(err)
	}
	first := b.messages()[0]
	if first.Text != "What should Claude work on in shop?" || a.prompts[0] != "fix the flaky test" {
		t.Fatalf("first=%+v prompts=%q", first, a.prompts)
	}
}

func TestAgentErrorAsksAndRetries(t *testing.T) {
	a := &scriptedAgent{
		errs:    []error{errors.New("claude exited with status 1: overloaded")},
		outputs: []string{"", `<dan-report kind="verdict">Worked this time.</dan-report>`},
	}
	b := newFakeBridge()
	voice(b, "retry", "stop")
	if _, err, _ := run(t, Options{Agent: a, Bridge: b, Prompt: "do it", Autonomous: true}); err != nil {
		t.Fatal(err)
	}
	if len(a.prompts) != 2 || a.prompts[1] != "do it" {
		t.Fatalf("retry should re-send the same prompt: %q", a.prompts)
	}
	if m := b.messages()[0]; m.Kind != "error" || !strings.Contains(m.Text, "overloaded") {
		t.Fatalf("error message = %+v", m)
	}
}

func TestInputDuringTurnIsPassedOn(t *testing.T) {
	b := newFakeBridge()
	a := &scriptedAgent{outputs: []string{
		`<dan-report kind="update">Working.</dan-report>`,
		`<dan-report kind="verdict">Done.</dan-report>`,
	}}
	a.onTurn = func(n int) {
		if n == 0 {
			b.replies <- bridge.Reply{Text: "also add dark mode", Source: proto.SourceVoice}
			time.Sleep(50 * time.Millisecond)
		}
	}
	voice(b, "stop")
	_, err, out := run(t, Options{Agent: a, Bridge: b, Prompt: "build", Autonomous: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(a.prompts[1], "also add dark mode") || !strings.Contains(a.prompts[1], "Continue") {
		t.Fatalf("note not passed on: %q", a.prompts[1])
	}
	if !strings.Contains(out, "noted") {
		t.Fatalf("the human should see the note was received:\n%s", out)
	}
}

func TestCancelWhileWaiting(t *testing.T) {
	a := &scriptedAgent{outputs: []string{`<dan-report kind="question">Well?</dan-report>`}}
	b := newFakeBridge()
	ctx, cancel := context.WithCancel(context.Background())
	b.answer = func(proto.Envelope) { cancel() }
	var out bytes.Buffer
	_, err := Run(ctx, Options{Agent: a, Bridge: b, UI: ui.New(&out), Prompt: "x"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	last := b.sent[len(b.sent)-1]
	if last.Type != proto.TypeStatus || last.State != proto.StateIdle {
		t.Fatalf("session should end idle, last envelope %+v", last)
	}
}

func TestStopSaidDuringTurnEndsAfterIt(t *testing.T) {
	b := newFakeBridge()
	input := make(chan string, 1)
	a := &scriptedAgent{outputs: []string{`<dan-report kind="update">Working.</dan-report>`}}
	a.onTurn = func(n int) {
		input <- "stop"
		time.Sleep(50 * time.Millisecond)
	}
	if _, err, _ := run(t, Options{Agent: a, Bridge: b, Input: input, Prompt: "build", Autonomous: true}); err != nil {
		t.Fatal(err)
	}
	if len(a.prompts) != 1 {
		t.Fatalf("expected one turn, got %q", a.prompts)
	}
	msgs := b.messages()
	if last := msgs[len(msgs)-1]; last.Text != "Okay, ending the session." {
		t.Fatalf("last message %+v", last)
	}
}

// A "stop" said while a turn runs must end the session even if that turn
// fails, instead of lingering and ending the session one turn later.
func TestStopSaidDuringFailedTurnEndsSession(t *testing.T) {
	b := newFakeBridge()
	a := &scriptedAgent{errs: []error{errors.New("claude exited with status 1: overloaded")}}
	a.onTurn = func(n int) {
		b.replies <- bridge.Reply{Text: "stop", Source: proto.SourceVoice}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err, _ := run(t, Options{Agent: a, Bridge: b, Prompt: "build", Autonomous: true}); err != nil {
		t.Fatal(err)
	}
	if len(a.prompts) != 1 {
		t.Fatalf("expected one turn, got %q", a.prompts)
	}
	msgs := b.messages()
	if len(msgs) != 2 || msgs[0].Kind != "error" || msgs[0].ExpectsReply || msgs[1].Text != "Okay, ending the session." {
		t.Fatalf("messages = %+v", msgs)
	}
}

func TestNoteSaidDuringFailedTurnIsPassedOn(t *testing.T) {
	b := newFakeBridge()
	a := &scriptedAgent{
		errs:    []error{errors.New("boom")},
		outputs: []string{"", `<dan-report kind="verdict">Done.</dan-report>`},
	}
	a.onTurn = func(n int) {
		if n == 0 {
			b.replies <- bridge.Reply{Text: "use tabs", Source: proto.SourceVoice}
			time.Sleep(50 * time.Millisecond)
		}
	}
	voice(b, "retry", "stop")
	if _, err, _ := run(t, Options{Agent: a, Bridge: b, Prompt: "build", Autonomous: true}); err != nil {
		t.Fatal(err)
	}
	if len(a.prompts) != 2 || !strings.HasPrefix(a.prompts[1], "build") || !strings.Contains(a.prompts[1], "use tabs") {
		t.Fatalf("the retry should carry the note: %q", a.prompts)
	}
}
