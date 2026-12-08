package agent

import (
	"context"
	"strings"

	"github.com/redjanym/dan/cli/internal/report"
)

// Custom runs any command as the agent through /bin/sh. The command template
// may reference {prompt}; it is substituted safely (as "$DAN_PROMPT"). The
// process also receives DAN_PROMPT, DAN_TURN_SESSION (empty on the first turn,
// then the session's id) and DAN_INSTRUCTIONS in its environment. Everything
// the command prints to stdout is the turn's output.
type Custom struct{ opts Options }

func (c *Custom) Name() string    { return "custom" }
func (c *Custom) CanResume() bool { return false }

func (c *Custom) Run(ctx context.Context, t Turn, emit func(Event)) (Result, error) {
	if emit == nil {
		emit = func(Event) {}
	}
	prompt := withInstructions(t, report.Reminder)
	script := strings.ReplaceAll(c.opts.Command, "{prompt}", `"$DAN_PROMPT"`)
	env := append([]string{
		"DAN_PROMPT=" + prompt,
		"DAN_TURN_SESSION=" + t.SessionID,
		"DAN_INSTRUCTIONS=" + t.Instructions,
	}, c.opts.Env...)

	var out strings.Builder
	stderr, err := process{name: "/bin/sh", args: []string{"-c", script}, dir: c.opts.Dir, env: env}.run(ctx, func(line []byte) {
		out.Write(line)
		if s := strings.TrimRight(string(line), "\r\n"); strings.TrimSpace(s) != "" {
			emit(Event{Kind: EventText, Text: s})
		}
	})
	res := Result{SessionID: "custom", Text: strings.TrimSpace(out.String())}
	if err != nil {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		if res.Text == "" {
			return res, describeFailure(err, stderr)
		}
		res.IsError = true
	}
	return res, nil
}
