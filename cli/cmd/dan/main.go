// Command dan runs an AI coding agent in a loop and bridges it to the Dan
// menu bar app, so you can hear what the agent has to say and answer by voice.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/redjanym/dan/cli/internal/agent"
	"github.com/redjanym/dan/cli/internal/bridge"
	"github.com/redjanym/dan/cli/internal/loop"
	"github.com/redjanym/dan/cli/internal/proto"
	"github.com/redjanym/dan/cli/internal/report"
	"github.com/redjanym/dan/cli/internal/ui"
)

// Set at build time: -ldflags "-X main.version=1.2.3".
var version = "dev"

const usage = `dan — talk to your AI coding agent by voice.

Runs Claude Code or Codex in a loop. Whenever the agent has something to say,
dan turns it into a short question, update or verdict, and the Dan menu bar app
reads it aloud. Answer by voice in the app (or type in the terminal) and the
conversation continues.

Usage:
  dan [flags] [task...] [-- extra agent args]   start a session (default command)
  dan ask [flags] <question...>                 ask the human, print the answer
  dan say [flags] <message...>                  speak a message through Dan.app
  dan doctor                                    check agents and the app connection
  dan version                                   print the version

Session flags:
  -a, --agent NAME         claude, codex or custom (default: first one installed)
  -m, --model NAME         model passed to the agent
  -f, --file PATH          read the task from a file
  -C, --dir PATH           run the agent in this directory (default: current)
  -n, --name NAME          session name shown in the app (default: directory name)
      --resume ID          continue an existing agent session
      --step               wait for you after every turn (default: keep going
                           on progress updates until a question or verdict)
      --max-auto N         autonomous turns in a row before checking in (default 20, 0 = no limit)
      --yolo               let the agent run anything without asking (Claude Code:
                           --dangerously-skip-permissions, Codex: --dangerously-bypass-approvals-and-sandbox)
      --permission-mode M  Claude Code permission mode (default acceptEdits)
      --sandbox MODE       Codex sandbox (default workspace-write)
      --cmd TEMPLATE       command for --agent custom, e.g. 'my-agent --prompt {prompt}'
      --agent-bin PATH     path to the agent executable
      --no-report-retry    don't ask the agent again when it forgets its spoken summary
      --socket PATH        Dan.app socket (default $DAN_SOCKET or ~/.dan/dan.sock)
  -v, --verbose            show the agent's reasoning too

While a session runs, type in the terminal at any time: when the agent is
waiting, it is your answer; while it works, it is passed on after the step.
Say or type "stop" to end the session. Ctrl+C stops immediately.

Examples:
  dan "add rate limiting to the API and write tests"
  dan -a codex --step "migrate the build to Vite"
  dan -f TASK.md --yolo
  answer=$(dan ask "Deploy to production now?")
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "run":
			return cmdRun(args[1:], stdin, stdout, stderr)
		case "ask":
			return cmdAsk(args[1:], stdin, stdout, stderr)
		case "say", "notify":
			return cmdSay(args[1:], stdout, stderr)
		case "doctor":
			return cmdDoctor(stdout)
		case "version", "--version", "-version":
			fmt.Fprintln(stdout, "dan "+version)
			return 0
		case "help", "-h", "--help", "-help":
			fmt.Fprint(stdout, usage)
			return 0
		}
	}
	return cmdRun(args, stdin, stdout, stderr)
}

// parseArgs parses flags that may appear anywhere among positional
// arguments. Everything after a literal "--" is returned as passthrough.
func parseArgs(fs *flag.FlagSet, args []string) (positional, passthrough []string, err error) {
	for i, a := range args {
		if a == "--" {
			passthrough = append([]string{}, args[i+1:]...)
			args = args[:i]
			break
		}
	}
	for {
		if err := fs.Parse(args); err != nil {
			return nil, nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return positional, passthrough, nil
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
}

// stringFlag registers one string flag under every given name.
func stringFlag(fs *flag.FlagSet, target *string, names ...string) {
	for _, name := range names {
		fs.StringVar(target, name, *target, "")
	}
}

// stopSignals end a session: Ctrl+C, kill, and the terminal going away. The
// agent runs in its own process group and gets none of them directly, so dan
// has to handle each one or the agent would keep working with nobody there.
var stopSignals = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}

type runFlags struct {
	agent, model, file, dir, name, resume        string
	permissionMode, sandbox, cmd, agentBin, sock string
	step, yolo, noRetry, verbose                 bool
	maxAuto                                      int
}

func cmdRun(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	var f runFlags
	fs := flag.NewFlagSet("dan", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	stringFlag(fs, &f.agent, "a", "agent")
	stringFlag(fs, &f.model, "m", "model")
	stringFlag(fs, &f.file, "f", "file")
	stringFlag(fs, &f.dir, "C", "dir")
	stringFlag(fs, &f.name, "n", "name")
	stringFlag(fs, &f.resume, "resume")
	stringFlag(fs, &f.permissionMode, "permission-mode")
	stringFlag(fs, &f.sandbox, "sandbox")
	stringFlag(fs, &f.cmd, "cmd")
	stringFlag(fs, &f.agentBin, "agent-bin")
	stringFlag(fs, &f.sock, "socket")
	fs.BoolVar(&f.verbose, "v", false, "")
	fs.BoolVar(&f.verbose, "verbose", false, "")
	fs.BoolVar(&f.step, "step", false, "")
	fs.BoolVar(&f.yolo, "yolo", false, "")
	fs.BoolVar(&f.noRetry, "no-report-retry", false, "")
	fs.IntVar(&f.maxAuto, "max-auto", 20, "")

	positional, passthrough, err := parseArgs(fs, args)
	if err != nil {
		fmt.Fprintf(stderr, "dan: %v\n\nRun 'dan help' for usage.\n", err)
		return 2
	}
	out := ui.New(stdout)
	out.Verbose = f.verbose

	prompt := strings.TrimSpace(strings.Join(positional, " "))
	if f.file != "" {
		b, err := os.ReadFile(f.file)
		if err != nil {
			out.Error("%v", err)
			return 1
		}
		prompt = strings.TrimSpace(strings.TrimSpace(string(b)) + "\n\n" + prompt)
	}

	dir := f.dir
	if dir == "" {
		dir, _ = os.Getwd()
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		out.Error("not a directory: %s", dir)
		return 1
	}

	name := f.agent
	if name == "" {
		if f.cmd != "" {
			name = "custom"
		} else if name = agent.Detect(); name == "" {
			out.Error("no supported agent found. Install Claude Code (claude) or Codex (codex), or use --agent custom --cmd '...'")
			return 1
		}
	}
	ag, err := agent.New(name, agent.Options{
		Binary:         f.agentBin,
		Model:          f.model,
		Yolo:           f.yolo,
		PermissionMode: f.permissionMode,
		Sandbox:        f.sandbox,
		ExtraArgs:      passthrough,
		Dir:            dir,
		Command:        f.cmd,
	})
	if err != nil {
		out.Error("%v", err)
		return 1
	}

	sessionName := f.name
	if sessionName == "" {
		sessionName = filepath.Base(dir)
	}
	sock := f.sock
	if sock == "" {
		sock = proto.DefaultSocketPath()
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	interrupts := make(chan os.Signal, 2)
	signal.Notify(interrupts, stopSignals...)
	go func() {
		<-interrupts
		fmt.Fprintln(stderr, "\nStopping… (press Ctrl+C again to force quit)")
		cancel()
		<-interrupts
		agent.KillAll() // or the agent would outlive dan
		os.Exit(130)
	}()

	client := bridge.New(sock, proto.Session{
		ID:    newID("s-"),
		Agent: ag.Name(),
		Name:  sessionName,
		Cwd:   dir,
		PID:   os.Getpid(),
	}, "dan-cli/"+version)
	var announced atomic.Bool
	client.OnConnectionChange(func(connected bool) {
		if ctx.Err() != nil {
			return // shutting down
		}
		if connected || announced.Load() {
			out.Bridge(connected)
		}
		announced.Store(true)
	})
	bridgeDone := make(chan struct{})
	go func() {
		client.Run(ctx)
		close(bridgeDone)
	}()

	label := agentLabel(ag.Name())
	out.Banner(label, sessionName, !f.step)
	wait := 1500 * time.Millisecond
	if _, err := os.Stat(sock); err != nil {
		wait = 0 // the app is not running; start right away
	}
	waitCtx, waitCancel := context.WithTimeout(ctx, wait)
	if !client.WaitConnected(waitCtx) {
		if err := client.Err(); errors.Is(err, bridge.ErrUntrustedSocket) {
			out.Warn("not using the Dan.app socket: %v", err)
		}
		out.Bridge(false)
		announced.Store(true)
	}
	waitCancel()

	sum, err := loop.Run(ctx, loop.Options{
		Agent:        ag,
		AgentLabel:   label,
		SessionName:  sessionName,
		Bridge:       client,
		UI:           out,
		Input:        readLines(stdin),
		Prompt:       prompt,
		SessionID:    f.resume,
		Autonomous:   !f.step,
		MaxAutoTurns: f.maxAuto,
		ReportRetry:  !f.noRetry,
	})
	cancel()
	select {
	case <-bridgeDone:
	case <-time.After(time.Second):
	}

	if sum.SessionID != "" && ag.CanResume() {
		out.Info("\nSession %s · %d turn(s). Continue it with: dan -a %s --resume %s", sum.SessionID, sum.Turns, ag.Name(), sum.SessionID)
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		out.Error("%v", err)
		return 1
	}
	if errors.Is(err, context.Canceled) {
		return 130
	}
	return 0
}

func agentLabel(name string) string {
	switch name {
	case "claude":
		return "Claude"
	case "codex":
		return "Codex"
	}
	return "The agent"
}

// readLines streams terminal input line by line.
func readLines(r io.Reader) <-chan string {
	ch := make(chan string, 16)
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			ch <- sc.Text()
		}
	}()
	return ch
}

func newID(prefix string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// connect starts a client and waits briefly for the app.
func connect(ctx context.Context, sock, name string, wait time.Duration) (*bridge.Client, <-chan struct{}, bool) {
	if sock == "" {
		sock = proto.DefaultSocketPath()
	}
	if name == "" {
		if wd, err := os.Getwd(); err == nil {
			name = filepath.Base(wd)
		}
	}
	if _, err := os.Stat(sock); err != nil {
		wait = 0 // the app is not running; don't make the human wait for it
	}
	cwd, _ := os.Getwd()
	c := bridge.New(sock, proto.Session{ID: newID("s-"), Agent: "dan", Name: name, Cwd: cwd, PID: os.Getppid()}, "dan-cli/"+version)
	done := make(chan struct{})
	go func() {
		c.Run(ctx)
		close(done)
	}()
	wctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	return c, done, c.WaitConnected(wctx)
}

// appProblem says why the app can't be reached.
func appProblem(c *bridge.Client) string {
	if err := c.Err(); errors.Is(err, bridge.ErrUntrustedSocket) {
		return "not using the Dan.app socket: " + err.Error()
	}
	return "Dan.app is not running"
}

func validKind(kind string) bool {
	switch kind {
	case proto.KindQuestion, proto.KindUpdate, proto.KindVerdict, proto.KindError:
		return true
	}
	return false
}

func cmdAsk(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("dan ask", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var name, sock, kind string
	var timeout time.Duration
	var noFallback bool
	fs.StringVar(&name, "name", "", "")
	fs.StringVar(&name, "n", "", "")
	fs.StringVar(&sock, "socket", "", "")
	fs.StringVar(&kind, "kind", proto.KindQuestion, "")
	fs.DurationVar(&timeout, "timeout", 0, "")
	fs.BoolVar(&noFallback, "no-terminal", false, "")
	positional, _, err := parseArgs(fs, args)
	question := strings.TrimSpace(strings.Join(positional, " "))
	if err != nil || question == "" || !validKind(kind) {
		fmt.Fprintln(stderr, "usage: dan ask [--name NAME] [--timeout 10m] [--no-terminal] [--kind question|update|verdict|error] <question...>\n\nSpeaks the question through Dan.app and prints the answer to stdout.")
		return 2
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	signalCancel(cancel)

	client, done, ok := connect(ctx, sock, name, 3*time.Second)
	defer func() { cancel(); <-done }()

	var lines <-chan string
	if noFallback {
		if !ok {
			fmt.Fprintln(stderr, "dan: "+appProblem(client))
			return 3
		}
	} else {
		lines = readLines(stdin)
		fmt.Fprintf(stderr, "? %s\n", question)
		if !ok {
			fmt.Fprintf(stderr, "  (%s — type your answer)\n", appProblem(client))
		}
	}
	id := newID("m-")
	_ = client.Send(proto.Envelope{Type: proto.TypeMessage, ID: id, Kind: kind, Text: report.Speakable(question), Detail: question, ExpectsReply: true})
	_ = client.Send(proto.Envelope{Type: proto.TypeStatus, State: proto.StateWaiting})
	for {
		select {
		case <-ctx.Done():
			fmt.Fprintln(stderr, "dan: no answer")
			return 4
		case r := <-client.Replies():
			if strings.TrimSpace(r.Text) == "" {
				continue
			}
			client.ClearPending(id)
			fmt.Fprintln(stdout, r.Text)
			return 0
		case l, open := <-lines:
			if !open {
				lines = nil
				if !client.Connected() && !ok {
					fmt.Fprintln(stderr, "dan: "+appProblem(client)+" and stdin is closed")
					return 3
				}
				continue
			}
			if strings.TrimSpace(l) == "" {
				continue
			}
			client.Resolve(id, proto.SourceTerminal)
			fmt.Fprintln(stdout, strings.TrimSpace(l))
			return 0
		}
	}
}

func cmdSay(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("dan say", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var name, sock, kind string
	fs.StringVar(&name, "name", "", "")
	fs.StringVar(&name, "n", "", "")
	fs.StringVar(&sock, "socket", "", "")
	fs.StringVar(&kind, "kind", proto.KindUpdate, "")
	positional, _, err := parseArgs(fs, args)
	text := strings.TrimSpace(strings.Join(positional, " "))
	if err != nil || text == "" || !validKind(kind) {
		fmt.Fprintln(stderr, "usage: dan say [--name NAME] [--kind update|verdict|question|error] <message...>")
		return 2
	}
	ctx, cancel := context.WithCancel(context.Background())
	client, done, ok := connect(ctx, sock, name, 3*time.Second)
	defer func() { cancel(); <-done }()
	if !ok {
		fmt.Fprintln(stderr, "dan: "+appProblem(client))
		return 3
	}
	if err := client.Send(proto.Envelope{Type: proto.TypeMessage, ID: newID("m-"), Kind: kind, Text: report.Speakable(text), Detail: text}); err != nil {
		fmt.Fprintf(stderr, "dan: %v\n", err)
		return 1
	}
	return 0
}

func signalCancel(cancel context.CancelFunc) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, stopSignals...)
	go func() {
		<-ch
		cancel()
	}()
}

func cmdDoctor(stdout io.Writer) int {
	ok := true
	fmt.Fprintf(stdout, "dan %s\n\n", version)

	fmt.Fprintln(stdout, "Agents:")
	found := 0
	for _, n := range []string{"claude", "codex"} {
		bin := agent.BinaryFor(n)
		path, err := exec.LookPath(bin)
		if err != nil {
			fmt.Fprintf(stdout, "  ○ %-7s not found\n", n)
			continue
		}
		found++
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		v, _ := exec.CommandContext(ctx, path, "--version").Output()
		cancel()
		fmt.Fprintf(stdout, "  ● %-7s %s  %s\n", n, strings.TrimSpace(firstLine(string(v))), path)
	}
	if found == 0 {
		ok = false
		fmt.Fprintln(stdout, "  Install Claude Code or Codex to use dan.")
	}

	sock := proto.DefaultSocketPath()
	fmt.Fprintf(stdout, "\nDan.app (%s):\n", sock)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	client, done, connected := connect(ctx, sock, "doctor", 1500*time.Millisecond)
	if connected {
		// Give the welcome a moment to arrive.
		deadline := time.Now().Add(500 * time.Millisecond)
		for client.AppName() == "" && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		app := client.AppName()
		if app == "" {
			app = "connected"
		}
		fmt.Fprintf(stdout, "  ● running (%s)\n", app)
	} else if err := client.Err(); errors.Is(err, bridge.ErrUntrustedSocket) {
		ok = false
		fmt.Fprintf(stdout, "  ○ refused — %v\n    dan only connects to a socket owned by you.\n", err)
	} else {
		ok = false
		fmt.Fprintln(stdout, "  ○ not reachable — start Dan.app (download: https://github.com/redjanym/dan/releases/latest)")
	}
	cancel()
	<-done
	if ok {
		return 0
	}
	return 1
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
