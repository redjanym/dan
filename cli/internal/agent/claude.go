package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// Claude drives Claude Code in print mode with streaming JSON output:
//
//	claude -p --output-format stream-json --verbose \
//	       --append-system-prompt <dan instructions> [--resume <id>] <prompt>
type Claude struct{ opts Options }

func (c *Claude) Name() string    { return "claude" }
func (c *Claude) CanResume() bool { return true }

func (c *Claude) args(t Turn) []string {
	args := []string{"-p", "--output-format", "stream-json", "--verbose"}
	if t.Instructions != "" {
		args = append(args, "--append-system-prompt", t.Instructions)
	}
	if t.SessionID != "" {
		args = append(args, "--resume", t.SessionID)
	}
	if c.opts.Model != "" {
		args = append(args, "--model", c.opts.Model)
	}
	switch {
	case c.opts.Yolo:
		args = append(args, "--dangerously-skip-permissions")
	case c.opts.PermissionMode != "":
		args = append(args, "--permission-mode", c.opts.PermissionMode)
	default:
		args = append(args, "--permission-mode", "acceptEdits")
	}
	args = append(args, c.opts.ExtraArgs...)
	return append(args, safePrompt(t.Prompt))
}

// claudeLine is the subset of Claude Code's stream-json events dan uses.
type claudeLine struct {
	Type            string          `json:"type"`
	Subtype         string          `json:"subtype"`
	SessionID       string          `json:"session_id"`
	Message         json.RawMessage `json:"message"`
	ParentToolUseID *string         `json:"parent_tool_use_id"`
	Result          *string         `json:"result"`
	IsError         bool            `json:"is_error"`
	TotalCostUSD    float64         `json:"total_cost_usd"`
}

type claudeMessage struct {
	Content json.RawMessage `json:"content"`
}

type claudeBlock struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	Thinking string          `json:"thinking"`
	Name     string          `json:"name"`
	Input    json.RawMessage `json:"input"`
}

func (c *Claude) Run(ctx context.Context, t Turn, emit func(Event)) (Result, error) {
	if emit == nil {
		emit = func(Event) {}
	}
	var (
		res       Result
		gotResult bool
		lastText  []string
	)
	res.SessionID = t.SessionID

	stderr, err := process{name: c.opts.Binary, args: c.args(t), dir: c.opts.Dir, env: c.opts.Env}.run(ctx, func(raw []byte) {
		var l claudeLine
		if json.Unmarshal(raw, &l) != nil {
			return // not JSON (warnings etc.)
		}
		if l.SessionID != "" {
			res.SessionID = l.SessionID
		}
		switch l.Type {
		case "assistant":
			if l.ParentToolUseID != nil && *l.ParentToolUseID != "" {
				return // a subagent's inner conversation
			}
			var m claudeMessage
			if json.Unmarshal(l.Message, &m) != nil {
				return
			}
			var blocks []claudeBlock
			if json.Unmarshal(m.Content, &blocks) != nil {
				return
			}
			var texts []string
			for _, b := range blocks {
				switch b.Type {
				case "text":
					if strings.TrimSpace(b.Text) != "" {
						texts = append(texts, b.Text)
						emit(Event{Kind: EventText, Text: b.Text})
					}
				case "thinking":
					if strings.TrimSpace(b.Thinking) != "" {
						emit(Event{Kind: EventThinking, Text: b.Thinking})
					}
				case "tool_use":
					emit(Event{Kind: EventTool, Text: describeClaudeTool(b.Name, b.Input)})
				}
			}
			if len(texts) > 0 {
				lastText = texts
			}
		case "result":
			gotResult = true
			res.IsError = l.IsError
			res.CostUSD = l.TotalCostUSD
			if l.Result != nil {
				res.Text = *l.Result
			}
			if res.IsError && strings.TrimSpace(res.Text) == "" {
				res.Text = "Claude Code stopped: " + strings.ReplaceAll(l.Subtype, "_", " ")
			}
		case "system":
			if l.Subtype == "api_retry" {
				emit(Event{Kind: EventError, Text: "API error, retrying…"})
			}
		}
	})
	if !gotResult || strings.TrimSpace(res.Text) == "" {
		if len(lastText) > 0 && !res.IsError {
			res.Text = strings.Join(lastText, "\n\n")
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		if !gotResult {
			return res, describeFailure(err, stderr)
		}
		// Claude reports in-run failures as an error result and exits
		// non-zero; the result is still the best thing to show the human.
		res.IsError = true
	}
	if !gotResult && res.Text == "" {
		return res, describeFailure(fmt.Errorf("claude produced no result"), stderr)
	}
	return res, nil
}

// describeClaudeTool renders a tool call as a short line, e.g. "Bash: npm test".
func describeClaudeTool(name string, input json.RawMessage) string {
	var in map[string]any
	_ = json.Unmarshal(input, &in)
	for _, key := range []string{"command", "file_path", "notebook_path", "path", "pattern", "url", "query", "description", "prompt", "skill"} {
		if v, ok := in[key].(string); ok && strings.TrimSpace(v) != "" {
			return name + ": " + truncate(v, 100)
		}
	}
	if name == "TodoWrite" {
		return "Updating the to-do list"
	}
	return name
}
