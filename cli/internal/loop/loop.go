// Package loop is dan's conversation engine: it runs the agent turn by turn,
// turns each turn's output into a spoken report, sends it to the Dan app and
// feeds the human's answer (voice or keyboard) back to the agent.
package loop

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/redjanym/dan/cli/internal/agent"
	"github.com/redjanym/dan/cli/internal/bridge"
	"github.com/redjanym/dan/cli/internal/proto"
	"github.com/redjanym/dan/cli/internal/report"
	"github.com/redjanym/dan/cli/internal/ui"
)

// Bridge is the part of bridge.Client the loop needs.
type Bridge interface {
	Send(proto.Envelope) error
	Resolve(messageID, by string)
	ClearPending(messageID string)
	Replies() <-chan bridge.Reply
	Connected() bool
}

// Options configure a session.
type Options struct {
	Agent       agent.Agent
	AgentLabel  string // e.g. "Claude"; defaults to the agent's name
	SessionName string // e.g. the project directory
	Bridge      Bridge
	UI          *ui.UI
	// Input carries lines typed in the terminal. It may be nil, and is
	// closed when stdin ends.
	Input <-chan string

	Prompt    string // first instruction; asked for when empty
	SessionID string // resume an existing agent session

	// Autonomous keeps the agent going after "update" reports without
	// waiting for the human.
	Autonomous bool
	// MaxAutoTurns caps consecutive autonomous turns (0 = no cap).
	MaxAutoTurns int
	// ReportRetry asks the agent for its report block once if it forgot it.
	ReportRetry bool
}

// Summary describes how a session ended.
type Summary struct {
	SessionID string
	Turns     int
	CostUSD   float64
}

type humanInput struct {
	Text      string
	Source    string
	InReplyTo string
}

type session struct {
	Options
	msgSeq   int
	turns    int
	cost     float64
	lastNote time.Time
	pending  []humanInput // said while the agent was working
}

// Run drives the session until the human says stop or ctx is cancelled.
func Run(ctx context.Context, o Options) (Summary, error) {
	if o.AgentLabel == "" {
		o.AgentLabel = o.Agent.Name()
	}
	s := &session{Options: o}
	sum, err := s.run(ctx)
	s.status(proto.StateIdle, "")
	return sum, err
}

func (s *session) summary(id string) Summary {
	return Summary{SessionID: id, Turns: s.turns, CostUSD: s.cost}
}

func (s *session) run(ctx context.Context) (Summary, error) {
	sessionID := s.SessionID
	prompt := strings.TrimSpace(s.Prompt)
	if prompt == "" {
		in, err := s.ask(ctx, report.Report{Kind: report.Question, Text: fmt.Sprintf("What should %s work on in %s?", s.AgentLabel, s.SessionName)}, "")
		if err != nil {
			return s.summary(sessionID), err
		}
		if report.IsStop(in.Text) {
			return s.summary(sessionID), nil
		}
		prompt = in.Text
	}

	autoTurns := 0
	for {
		res, err := s.turn(ctx, prompt, sessionID)
		if err != nil {
			if ctx.Err() != nil {
				return s.summary(sessionID), ctx.Err()
			}
			failure := fmt.Sprintf("%s failed: %s.", s.AgentLabel, shortError(err))
			notes := s.takePending()
			if saidStop(notes) {
				// The human already asked to stop while the agent worked.
				return s.end(sessionID, &report.Report{Kind: report.Error, Text: failure}, err.Error())
			}
			// Let the human decide what to do about a failure.
			in, aerr := s.ask(ctx, report.Report{
				Kind: report.Error,
				Text: failure + " Say retry to try again, or tell me what to do instead.",
			}, err.Error())
			if aerr != nil {
				return s.summary(sessionID), aerr
			}
			if report.IsStop(in.Text) {
				return s.end(sessionID, nil, "")
			}
			// What the human said during the failed turn still counts.
			switch {
			case !isRetry(in.Text) && len(notes) > 0:
				prompt = notesPrompt(notes) + "\n\nThe human's answer: " + in.Text
			case !isRetry(in.Text):
				prompt = in.Text
			case len(notes) > 0:
				prompt += "\n\n" + notesPrompt(notes)
			}
			continue
		}
		if res.SessionID != "" {
			sessionID = res.SessionID
		}

		rep, rest := s.report(ctx, res, sessionID)
		notes := s.takePending()
		if saidStop(notes) {
			return s.end(sessionID, &rep, rest)
		}

		if rep.Kind == report.Update && s.Autonomous {
			if s.MaxAutoTurns == 0 || autoTurns < s.MaxAutoTurns {
				autoTurns++
				s.UI.Report(rep)
				s.notify(rep, rest, false)
				prompt = report.ContinuePrompt
				if len(notes) > 0 {
					prompt = notesPrompt(notes) + "\n\n" + report.ContinuePrompt
				}
				continue
			}
			rep.Kind = report.Question
			rep.Text = strings.TrimSpace(rep.Text + fmt.Sprintf(" I have continued on my own %d times. Should I keep going?", autoTurns))
		}

		in, err := s.ask(ctx, rep, rest)
		if err != nil {
			return s.summary(sessionID), err
		}
		autoTurns = 0
		if report.IsStop(in.Text) {
			return s.end(sessionID, nil, "")
		}
		prompt = in.Text
		if len(notes) > 0 {
			prompt = notesPrompt(notes) + "\n\nThe human's answer: " + in.Text
		}
	}
}

// end closes the session at the human's request, after passing on a last
// report they haven't heard yet, if there is one.
func (s *session) end(sessionID string, last *report.Report, detail string) (Summary, error) {
	if last != nil {
		s.UI.Report(*last)
		s.notify(*last, detail, false)
	}
	s.notify(report.Report{Kind: report.Verdict, Text: "Okay, ending the session."}, "", false)
	return s.summary(sessionID), nil
}

// saidStop reports whether any of the notes asks to end the session.
func saidStop(notes []humanInput) bool {
	for _, n := range notes {
		if report.IsStop(n.Text) {
			return true
		}
	}
	return false
}

// turn runs the agent once, collecting anything the human says meanwhile.
func (s *session) turn(ctx context.Context, prompt, sessionID string) (agent.Result, error) {
	s.turns++
	s.UI.TurnStart(s.AgentLabel, s.turns)
	s.status(proto.StateWorking, "")

	turnCtx, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.collect(turnCtx)
	}()

	res, err := s.Agent.Run(ctx, agent.Turn{
		Prompt:       prompt,
		SessionID:    sessionID,
		Instructions: report.Instructions(s.Autonomous),
	}, func(e agent.Event) {
		s.UI.Event(e)
		if e.Kind == agent.EventTool && time.Since(s.lastNote) > 700*time.Millisecond {
			s.lastNote = time.Now()
			s.status(proto.StateWorking, e.Text)
		}
	})
	stop()
	wg.Wait()
	if err == nil && res.CostUSD > 0 {
		s.cost = res.CostUSD // agents report the session total
		s.UI.Cost(s.cost)
	}
	return res, err
}

// collect gathers human input that arrives while the agent works.
func (s *session) collect(ctx context.Context) {
	replies := s.Bridge.Replies()
	input := s.Input
	for {
		select {
		case <-ctx.Done():
			return
		case r := <-replies:
			if strings.TrimSpace(r.Text) == "" {
				continue
			}
			s.UI.Noted(r.Text, r.Source)
			s.pending = append(s.pending, humanInput{Text: r.Text, Source: r.Source, InReplyTo: r.InReplyTo})
		case line, ok := <-input:
			if !ok {
				input = nil
				continue
			}
			if strings.TrimSpace(line) == "" {
				continue
			}
			s.UI.Noted(line, proto.SourceTerminal)
			s.pending = append(s.pending, humanInput{Text: line, Source: proto.SourceTerminal})
		}
	}
}

func (s *session) takePending() []humanInput {
	p := s.pending
	s.pending = nil
	return p
}

func notesPrompt(notes []humanInput) string {
	var b strings.Builder
	b.WriteString("While you were working, the human said:")
	for _, n := range notes {
		b.WriteString("\n- ")
		b.WriteString(n.Text)
	}
	return b.String()
}

// report extracts the spoken report from a turn, asking the agent once more
// if it forgot the block, and falling back to a heuristic.
func (s *session) report(ctx context.Context, res agent.Result, sessionID string) (report.Report, string) {
	if res.IsError {
		text := report.Speakable(res.Text)
		if text == "" {
			text = s.AgentLabel + " reported an error."
		}
		return report.Report{Kind: report.Error, Text: text + " What should I do?"}, res.Text
	}
	if rep, rest, ok := report.Extract(res.Text); ok {
		return rep, rest
	}
	if s.ReportRetry && s.Agent.CanResume() && sessionID != "" && ctx.Err() == nil {
		s.UI.Info("  (asking %s for a short summary)", s.AgentLabel)
		retry, err := s.Agent.Run(ctx, agent.Turn{
			Prompt:       report.RetryPrompt,
			SessionID:    sessionID,
			Instructions: report.Instructions(s.Autonomous),
		}, nil)
		if err == nil {
			if rep, _, ok := report.Extract(retry.Text); ok {
				return rep, res.Text
			}
		}
	}
	return report.Heuristic(res.Text), res.Text
}

// notify sends a report to the app.
func (s *session) notify(rep report.Report, detail string, expectsReply bool) string {
	s.msgSeq++
	id := fmt.Sprintf("m-%d", s.msgSeq)
	_ = s.Bridge.Send(proto.Envelope{
		Type:         proto.TypeMessage,
		ID:           id,
		Kind:         string(rep.Kind),
		Text:         rep.Text,
		Detail:       clip(strings.TrimSpace(detail), 8000),
		ExpectsReply: expectsReply,
	})
	return id
}

// ask speaks a report and waits for the human's answer from either the app
// or the terminal.
func (s *session) ask(ctx context.Context, rep report.Report, detail string) (humanInput, error) {
	s.UI.Report(rep)
	id := s.notify(rep, detail, true)
	s.status(proto.StateWaiting, "")
	s.UI.WaitingForHuman(s.Bridge.Connected())

	replies := s.Bridge.Replies()
	for {
		select {
		case <-ctx.Done():
			return humanInput{}, ctx.Err()
		case r := <-replies:
			if strings.TrimSpace(r.Text) == "" {
				continue
			}
			s.Bridge.ClearPending(id)
			s.UI.Human(r.Text, r.Source)
			return humanInput{Text: r.Text, Source: r.Source, InReplyTo: r.InReplyTo}, nil
		case line, ok := <-s.Input:
			if !ok {
				s.Input = nil // stdin closed; only the app can answer now
				continue
			}
			if strings.TrimSpace(line) == "" {
				continue
			}
			s.Bridge.Resolve(id, proto.SourceTerminal)
			return humanInput{Text: strings.TrimSpace(line), Source: proto.SourceTerminal}, nil
		}
	}
}

func (s *session) status(state, note string) {
	_ = s.Bridge.Send(proto.Envelope{Type: proto.TypeStatus, State: state, Note: note})
}

func isRetry(text string) bool {
	t := strings.Trim(strings.ToLower(strings.TrimSpace(text)), ".!? ")
	return t == "retry" || t == "try again" || t == "again"
}

func shortError(err error) string {
	msg := err.Error()
	if i := strings.IndexByte(msg, '\n'); i > 0 {
		msg = msg[:i]
	}
	return clip(msg, 160)
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
