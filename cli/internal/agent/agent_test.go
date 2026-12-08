package agent

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeBinary writes an executable shell script that records its arguments
// (one per line, NUL-free) to args.txt and prints stdout.
func fakeBinary(t *testing.T, stdout string, exitCode int) (bin, argsFile string) {
	t.Helper()
	dir := t.TempDir()
	bin = filepath.Join(dir, "fake-agent")
	argsFile = filepath.Join(dir, "args.txt")
	out := filepath.Join(dir, "out.txt")
	if err := os.WriteFile(out, []byte(stdout), 0o644); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n" +
		"for a in \"$@\"; do printf '%s\\n----\\n' \"$a\" >> '" + argsFile + "'; done\n" +
		// codex: honour --output-last-message <file>
		"prev=''; for a in \"$@\"; do if [ \"$prev\" = '--output-last-message' ]; then printf 'from file' > \"$a\"; fi; prev=\"$a\"; done\n" +
		"cat '" + out + "'\n" +
		"echo 'some warning' >&2\n" +
		"exit " + strconv.Itoa(exitCode) + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, argsFile
}

func readArgs(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(strings.TrimSuffix(string(b), "\n----\n"), "\n----\n")
	return parts
}

func contains(args []string, seq ...string) bool {
	for i := 0; i+len(seq) <= len(args); i++ {
		match := true
		for j := range seq {
			if args[i+j] != seq[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

const claudeStream = `{"type":"system","subtype":"init","session_id":"sess-123","model":"x"}
not json at all
{"type":"assistant","message":{"content":[{"type":"text","text":"Looking at the repo."},{"type":"tool_use","name":"Bash","input":{"command":"npm test"}}]},"parent_tool_use_id":null,"session_id":"sess-123"}
{"type":"user","message":{"content":"plain string content"},"session_id":"sess-123"}
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"/x/y.go"}}]},"parent_tool_use_id":"toolu_sub","session_id":"sess-123"}
{"type":"assistant","message":{"content":[{"type":"text","text":"All green.\n<dan-report kind=\"verdict\">Tests pass.</dan-report>"}]},"parent_tool_use_id":null,"session_id":"sess-123"}
{"type":"result","subtype":"success","is_error":false,"result":"All green.\n<dan-report kind=\"verdict\">Tests pass.</dan-report>","session_id":"sess-123","total_cost_usd":0.42,"num_turns":3}
`

func TestClaudeRun(t *testing.T) {
	bin, argsFile := fakeBinary(t, claudeStream, 0)
	a := &Claude{opts: Options{Binary: bin, Model: "sonnet"}}
	var events []Event
	res, err := a.Run(context.Background(), Turn{Prompt: "-fix the tests", SessionID: "prev", Instructions: "INSTR"}, func(e Event) { events = append(events, e) })
	if err != nil {
		t.Fatal(err)
	}
	if res.SessionID != "sess-123" || res.CostUSD != 0.42 || res.IsError || !strings.Contains(res.Text, "Tests pass.") {
		t.Fatalf("bad result: %+v", res)
	}
	args := readArgs(t, argsFile)
	for _, seq := range [][]string{
		{"-p", "--output-format", "stream-json", "--verbose"},
		{"--append-system-prompt", "INSTR"},
		{"--resume", "prev"},
		{"--model", "sonnet"},
		{"--permission-mode", "acceptEdits"},
	} {
		if !contains(args, seq...) {
			t.Errorf("args %q missing %q", args, seq)
		}
	}
	if last := args[len(args)-1]; last != " -fix the tests" {
		t.Errorf("prompt arg = %q (a leading dash must be neutralised)", last)
	}
	var tools []string
	for _, e := range events {
		if e.Kind == EventTool {
			tools = append(tools, e.Text)
		}
	}
	if len(tools) != 1 || tools[0] != "Bash: npm test" {
		t.Fatalf("tool events = %q (subagent tools must be skipped)", tools)
	}
}

func TestClaudeYoloAndErrorResult(t *testing.T) {
	stream := `{"type":"result","subtype":"error_max_turns","is_error":true,"session_id":"s9"}` + "\n"
	bin, argsFile := fakeBinary(t, stream, 1)
	a := &Claude{opts: Options{Binary: bin, Yolo: true}}
	res, err := a.Run(context.Background(), Turn{Prompt: "go"}, nil)
	if err != nil {
		t.Fatalf("an error result should not be a Go error: %v", err)
	}
	if !res.IsError || res.SessionID != "s9" || !strings.Contains(res.Text, "error max turns") {
		t.Fatalf("bad result: %+v", res)
	}
	args := readArgs(t, argsFile)
	if !contains(args, "--dangerously-skip-permissions") || contains(args, "--permission-mode") || contains(args, "--resume") {
		t.Fatalf("bad args %q", args)
	}
}

func TestClaudeCrashReportsStderr(t *testing.T) {
	bin, _ := fakeBinary(t, "", 2)
	a := &Claude{opts: Options{Binary: bin}}
	_, err := a.Run(context.Background(), Turn{Prompt: "go"}, nil)
	if err == nil || !strings.Contains(err.Error(), "some warning") || !strings.Contains(err.Error(), "status 2") {
		t.Fatalf("expected a descriptive error, got %v", err)
	}
}

const codexStream = `{"type":"thread.started","thread_id":"th-42"}
{"type":"turn.started"}
{"type":"item.started","item":{"id":"item_1","type":"command_execution","command":"bash -lc ls","status":"in_progress"}}
{"type":"item.completed","item":{"id":"item_2","type":"file_change","changes":[{"path":"main.go","kind":"update"},{"path":"new.go","kind":"add"}],"status":"completed"}}
{"type":"item.completed","item":{"id":"item_3","type":"agent_message","text":"Done. <dan-report kind=\"verdict\">Shipped.</dan-report>"}}
{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":2}}
`

func TestCodexRun(t *testing.T) {
	bin, argsFile := fakeBinary(t, codexStream, 0)
	a := &Codex{opts: Options{Binary: bin}}
	var tools []string
	res, err := a.Run(context.Background(), Turn{Prompt: "build it", Instructions: "INSTR"}, func(e Event) {
		if e.Kind == EventTool {
			tools = append(tools, e.Text)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.SessionID != "th-42" {
		t.Fatalf("session = %q", res.SessionID)
	}
	if res.Text != "from file" {
		t.Fatalf("the --output-last-message file should win, got %q", res.Text)
	}
	want := []string{"$ bash -lc ls", "Edited main.go", "Created new.go"}
	if strings.Join(tools, "|") != strings.Join(want, "|") {
		t.Fatalf("tools = %q", tools)
	}
	args := readArgs(t, argsFile)
	if args[0] != "exec" || !contains(args, "--json") || !contains(args, "--sandbox", "workspace-write") || contains(args, "resume") {
		t.Fatalf("bad args %q", args)
	}
	if prompt := args[len(args)-1]; !strings.HasPrefix(prompt, "INSTR") || !strings.HasSuffix(prompt, "build it") {
		t.Fatalf("first prompt must carry instructions: %q", prompt)
	}
}

func TestCodexResumeArgs(t *testing.T) {
	bin, argsFile := fakeBinary(t, codexStream, 0)
	a := &Codex{opts: Options{Binary: bin, Yolo: true, Model: "gpt-x"}}
	if _, err := a.Run(context.Background(), Turn{Prompt: "yes", SessionID: "th-42", Instructions: "INSTR"}, nil); err != nil {
		t.Fatal(err)
	}
	args := readArgs(t, argsFile)
	n := len(args)
	if args[n-3] != "resume" || args[n-2] != "th-42" {
		t.Fatalf("resume must come last before the prompt: %q", args)
	}
	if !contains(args, "--dangerously-bypass-approvals-and-sandbox") || contains(args, "--sandbox") || !contains(args, "--model", "gpt-x") {
		t.Fatalf("bad args %q", args)
	}
	if p := args[n-1]; strings.Contains(p, "INSTR") || !strings.HasSuffix(p, "yes") {
		t.Fatalf("resumed prompt should carry a reminder, not the full instructions: %q", p)
	}
}

func TestCodexFailureMessage(t *testing.T) {
	stream := `{"type":"thread.started","thread_id":"th-1"}
{"type":"turn.failed","error":{"message":"rate limited"}}
`
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	os.WriteFile(filepath.Join(dir, "out"), []byte(stream), 0o644)
	os.WriteFile(bin, []byte("#!/bin/sh\ncat '"+filepath.Join(dir, "out")+"'\nexit 1\n"), 0o755)
	a := &Codex{opts: Options{Binary: bin}}
	_, err := a.Run(context.Background(), Turn{Prompt: "x"}, nil)
	if err == nil || !strings.Contains(err.Error(), "rate limited") {
		t.Fatalf("got %v", err)
	}
}

func TestCustomAgent(t *testing.T) {
	a := &Custom{opts: Options{Command: `printf 'you said: %s\n' {prompt}; echo "turn=$DAN_TURN_SESSION"`}}
	res, err := a.Run(context.Background(), Turn{Prompt: `it's "quoted" $HOME`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Text, `you said: it's "quoted" $HOME`) || !strings.Contains(res.Text, "turn=") {
		t.Fatalf("prompt must reach the command verbatim: %q", res.Text)
	}
	if a.CanResume() {
		t.Fatal("custom agents cannot resume")
	}
}

func TestCancelKillsProcessGroup(t *testing.T) {
	a := &Custom{opts: Options{Command: `sleep 30 & sleep 30; echo never`}}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := a.Run(ctx, Turn{Prompt: "x"}, nil)
	if err == nil {
		t.Fatal("expected cancellation error")
	}
	if time.Since(start) > 4*time.Second {
		t.Fatalf("cancel took too long: %v", time.Since(start))
	}
}

func TestNewValidates(t *testing.T) {
	if _, err := New("nope", Options{}); err == nil {
		t.Fatal("unknown agent should fail")
	}
	if _, err := New("custom", Options{}); err == nil {
		t.Fatal("custom without --cmd should fail")
	}
	if _, err := New("claude", Options{Binary: "/definitely/not/here"}); err == nil {
		t.Fatal("missing binary should fail")
	}
	t.Setenv("DAN_CODEX_BIN", "/opt/codex")
	if BinaryFor("codex") != "/opt/codex" {
		t.Fatal("DAN_CODEX_BIN override ignored")
	}
}

func TestNewResolvesNameAndBinary(t *testing.T) {
	bin, _ := fakeBinary(t, "", 0)
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(filepath.Dir(bin)); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(wd)
	a, err := New(" Claude ", Options{Binary: "./" + filepath.Base(bin), Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	// The agent runs in another directory, so the path must not stay relative.
	if got := a.(*Claude).opts.Binary; !filepath.IsAbs(got) {
		t.Fatalf("binary should be absolute, got %q", got)
	}
	if _, err := New("Custom", Options{Command: "true"}); err != nil {
		t.Fatalf("agent names are case-insensitive: %v", err)
	}
}

// heartbeat is a custom agent command that starts a background tool which
// ignores SIGTERM and appends to file for as long as it lives.
func heartbeat(file string) string {
	return `sh -c 'trap "" TERM; while :; do echo x >> "` + file + `"; sleep 0.05; done' & sleep 30`
}

func waitForFile(t *testing.T, file string) {
	t.Helper()
	for i := 0; i < 300; i++ {
		if b, _ := os.ReadFile(file); len(b) > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the fake agent never started")
}

// assertQuiet fails if something still appends to file.
func assertQuiet(t *testing.T, file string) {
	t.Helper()
	size := func() int64 {
		fi, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		return fi.Size()
	}
	time.Sleep(150 * time.Millisecond) // let a write in flight land
	before := size()
	time.Sleep(400 * time.Millisecond)
	if after := size(); after != before {
		t.Fatalf("a process of the agent is still running (%d → %d bytes)", before, after)
	}
}

// A cancelled turn must not leave anything behind, not even a tool that
// ignores SIGTERM.
func TestCancelKillsStubbornChildren(t *testing.T) {
	defer func(d time.Duration) { gracePeriod = d }(gracePeriod)
	gracePeriod = 300 * time.Millisecond

	file := filepath.Join(t.TempDir(), "beat")
	a := &Custom{opts: Options{Command: heartbeat(file)}}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		waitForFile(t, file)
		cancel()
	}()
	if _, err := a.Run(ctx, Turn{Prompt: "x"}, nil); err == nil {
		t.Fatal("expected cancellation error")
	}
	assertQuiet(t, file)
}

func TestKillAllStopsRunningAgents(t *testing.T) {
	file := filepath.Join(t.TempDir(), "beat")
	a := &Custom{opts: Options{Command: heartbeat(file)}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = a.Run(context.Background(), Turn{Prompt: "x"}, nil)
	}()
	waitForFile(t, file)
	KillAll()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("the agent kept running after KillAll")
	}
	assertQuiet(t, file)
}
