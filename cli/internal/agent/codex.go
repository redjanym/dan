package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/redjanym/dan/cli/internal/report"
)

// Codex drives the OpenAI Codex CLI non-interactively:
//
//	codex exec --json -o <file> --skip-git-repo-check --sandbox workspace-write <prompt>
//	codex exec --json -o <file> ... resume <thread_id> <prompt>
//
// Codex has no flag for extra system instructions, so Dan's instructions are
// prepended to the first prompt and a short reminder to every later one.
type Codex struct{ opts Options }

func (c *Codex) Name() string    { return "codex" }
func (c *Codex) CanResume() bool { return true }

func (c *Codex) args(t Turn, lastMessageFile string) []string {
	args := []string{"exec", "--json", "--output-last-message", lastMessageFile, "--skip-git-repo-check"}
	switch {
	case c.opts.Yolo:
		args = append(args, "--dangerously-bypass-approvals-and-sandbox")
	case c.opts.Sandbox != "":
		args = append(args, "--sandbox", c.opts.Sandbox)
	default:
		args = append(args, "--sandbox", "workspace-write")
	}
	if c.opts.Model != "" {
		args = append(args, "--model", c.opts.Model)
	}
	args = append(args, c.opts.ExtraArgs...)
	if t.SessionID != "" {
		args = append(args, "resume", t.SessionID)
	}
	return append(args, safePrompt(withInstructions(t, report.Reminder)))
}

// codexLine covers both the current event format (thread.started,
// item.completed, …) and the older {"msg": {...}} format.
type codexLine struct {
	Type     string          `json:"type"`
	ThreadID string          `json:"thread_id"`
	Item     *codexItem      `json:"item"`
	Error    json.RawMessage `json:"error"`
	Message  json.RawMessage `json:"message"`
	Msg      *struct {
		Type      string `json:"type"`
		Message   string `json:"message"`
		Text      string `json:"text"`
		SessionID string `json:"session_id"`
		Command   any    `json:"command"`
	} `json:"msg"`
}

type codexItem struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	Command  string `json:"command"`
	ExitCode *int   `json:"exit_code"`
	Message  string `json:"message"`
	Query    string `json:"query"`
	Server   string `json:"server"`
	Tool     string `json:"tool"`
	Changes  []struct {
		Path string `json:"path"`
		Kind string `json:"kind"`
	} `json:"changes"`
}

func (c *Codex) Run(ctx context.Context, t Turn, emit func(Event)) (Result, error) {
	if emit == nil {
		emit = func(Event) {}
	}
	dir, err := os.MkdirTemp("", "dan-codex-")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(dir)
	lastFile := filepath.Join(dir, "last-message.txt")

	res := Result{SessionID: t.SessionID}
	var lastMessage, lastError string

	stderr, err := process{name: c.opts.Binary, args: c.args(t, lastFile), dir: c.opts.Dir, env: c.opts.Env}.run(ctx, func(raw []byte) {
		var l codexLine
		if json.Unmarshal(raw, &l) != nil {
			return
		}
		if l.ThreadID != "" {
			res.SessionID = l.ThreadID
		}
		switch l.Type {
		case "item.started":
			if l.Item != nil && l.Item.Type == "command_execution" && l.Item.Command != "" {
				emit(Event{Kind: EventTool, Text: "$ " + truncate(l.Item.Command, 100)})
			}
		case "item.completed":
			if l.Item == nil {
				return
			}
			switch l.Item.Type {
			case "agent_message", "assistant_message":
				if strings.TrimSpace(l.Item.Text) != "" {
					lastMessage = l.Item.Text
					emit(Event{Kind: EventText, Text: l.Item.Text})
				}
			case "reasoning":
				if strings.TrimSpace(l.Item.Text) != "" {
					emit(Event{Kind: EventThinking, Text: l.Item.Text})
				}
			case "file_change":
				for _, ch := range l.Item.Changes {
					emit(Event{Kind: EventTool, Text: fmt.Sprintf("%s %s", fileChangeVerb(ch.Kind), ch.Path)})
				}
			case "web_search":
				emit(Event{Kind: EventTool, Text: "Web search: " + truncate(l.Item.Query, 80)})
			case "mcp_tool_call":
				emit(Event{Kind: EventTool, Text: "MCP: " + strings.Trim(l.Item.Server+"/"+l.Item.Tool, "/")})
			case "error":
				lastError = l.Item.Message
				emit(Event{Kind: EventError, Text: l.Item.Message})
			}
		case "turn.failed", "error":
			msg := flexMessage(l.Error)
			if msg == "" {
				msg = flexMessage(l.Message)
			}
			if msg != "" {
				lastError = msg
				emit(Event{Kind: EventError, Text: msg})
			}
		}
		// Legacy format.
		if l.Msg != nil {
			if l.Msg.SessionID != "" {
				res.SessionID = l.Msg.SessionID
			}
			switch l.Msg.Type {
			case "agent_message":
				if m := firstNonEmpty(l.Msg.Message, l.Msg.Text); m != "" {
					lastMessage = m
					emit(Event{Kind: EventText, Text: m})
				}
			case "error":
				lastError = l.Msg.Message
			}
		}
	})

	if b, rerr := os.ReadFile(lastFile); rerr == nil && strings.TrimSpace(string(b)) != "" {
		res.Text = string(b)
	} else {
		res.Text = lastMessage
	}
	if err != nil {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		if res.Text == "" {
			if lastError != "" {
				return res, fmt.Errorf("codex: %s", lastError)
			}
			return res, describeFailure(err, stderr)
		}
		res.IsError = true
	}
	if res.Text == "" && lastError != "" {
		res.IsError = true
		res.Text = "Codex failed: " + lastError
	}
	if res.Text == "" {
		return res, describeFailure(fmt.Errorf("codex produced no message"), stderr)
	}
	return res, nil
}

func fileChangeVerb(kind string) string {
	switch kind {
	case "add":
		return "Created"
	case "delete":
		return "Deleted"
	default:
		return "Edited"
	}
}

// flexMessage reads an error that may be a string or {"message": "..."}.
func flexMessage(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var o struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &o) == nil {
		return o.Message
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
