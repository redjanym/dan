// Package agent runs AI coding agents (Claude Code, Codex, or any command)
// one turn at a time in headless mode and reports what they do.
package agent

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// EventKind classifies live progress events.
type EventKind int

const (
	EventText     EventKind = iota // assistant prose
	EventTool                      // a tool call, command or file edit
	EventThinking                  // reasoning summaries
	EventError                     // a recoverable error reported by the agent
)

// Event is live progress from a running turn.
type Event struct {
	Kind EventKind
	Text string
}

// Turn is one request to the agent.
type Turn struct {
	Prompt string
	// SessionID resumes an existing agent conversation when set.
	SessionID string
	// Instructions are Dan's protocol instructions. Adapters pass them as a
	// system prompt when the agent supports it, or prepend them to the first
	// prompt otherwise.
	Instructions string
}

// Result is the outcome of a turn.
type Result struct {
	SessionID string
	Text      string // the agent's final message for this turn
	IsError   bool
	CostUSD   float64
}

// Agent runs turns.
type Agent interface {
	// Name is the short identifier ("claude", "codex", "custom").
	Name() string
	// Run executes one turn, streaming progress to emit (which may be nil).
	Run(ctx context.Context, t Turn, emit func(Event)) (Result, error)
	// CanResume reports whether turns can continue a previous session.
	CanResume() bool
}

// Options configure an adapter.
type Options struct {
	Binary         string   // path to the agent executable (default: looked up in PATH)
	Model          string   // model name passed to the agent
	Yolo           bool     // skip all permission prompts / sandboxing
	PermissionMode string   // Claude Code --permission-mode (default acceptEdits)
	Sandbox        string   // Codex --sandbox (default workspace-write)
	ExtraArgs      []string // passed through verbatim
	Dir            string   // working directory
	Command        string   // custom agent: shell command template
	Env            []string // extra environment for the agent process
}

type factory struct {
	binary string
	make   func(Options) Agent
}

var registry = map[string]factory{
	"claude": {"claude", func(o Options) Agent { return &Claude{opts: o} }},
	"codex":  {"codex", func(o Options) Agent { return &Codex{opts: o} }},
	"custom": {"", func(o Options) Agent { return &Custom{opts: o} }},
}

// Names lists the supported agents.
func Names() []string {
	var names []string
	for n := range registry {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// New returns the named agent, resolving its executable.
func New(name string, o Options) (Agent, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	f, ok := registry[name]
	if !ok {
		return nil, fmt.Errorf("unknown agent %q (supported: %s)", name, strings.Join(Names(), ", "))
	}
	if name == "custom" {
		if strings.TrimSpace(o.Command) == "" {
			return nil, fmt.Errorf("the custom agent needs --cmd, e.g. --cmd 'my-agent --prompt {prompt}'")
		}
		return f.make(o), nil
	}
	if o.Binary == "" {
		o.Binary = BinaryFor(name)
	}
	path, err := exec.LookPath(o.Binary)
	if err != nil {
		return nil, fmt.Errorf("%s not found (looked for %q); install it or pass --agent-bin", name, o.Binary)
	}
	// The agent runs in o.Dir, where a relative path would point somewhere
	// else than the executable that was just found.
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	o.Binary = path
	return f.make(o), nil
}

// BinaryFor returns the executable name for an agent, honoring
// DAN_<NAME>_BIN overrides (e.g. DAN_CLAUDE_BIN).
func BinaryFor(name string) string {
	if v := os.Getenv("DAN_" + strings.ToUpper(name) + "_BIN"); v != "" {
		return v
	}
	if f, ok := registry[name]; ok {
		return f.binary
	}
	return name
}

// Detect returns the first installed agent, preferring Claude Code.
func Detect() string {
	for _, n := range []string{"claude", "codex"} {
		if _, err := exec.LookPath(BinaryFor(n)); err == nil {
			return n
		}
	}
	return ""
}

// safePrompt keeps prompts that start with "-" from being parsed as flags.
func safePrompt(p string) string {
	if strings.HasPrefix(p, "-") {
		return " " + p
	}
	return p
}

// withInstructions prepends Dan's instructions for agents without a system
// prompt flag.
func withInstructions(t Turn, reminder string) string {
	if t.Instructions == "" {
		return t.Prompt
	}
	if t.SessionID == "" {
		return t.Instructions + "\n\n---\n\nTask from the human:\n\n" + t.Prompt
	}
	return reminder + "\n\n" + t.Prompt
}

func truncate(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
