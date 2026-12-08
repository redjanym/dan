package agent

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// gracePeriod is how long a cancelled agent gets to exit after SIGTERM before
// it is killed. A variable so tests can shorten it.
var gracePeriod = 5 * time.Second

// process runs a command, calling onLine for every stdout line, and returns
// the tail of stderr for error messages.
type process struct {
	name string
	args []string
	dir  string
	env  []string
}

func (p process) run(ctx context.Context, onLine func(line []byte)) (stderrTail string, err error) {
	cmd := exec.CommandContext(ctx, p.name, p.args...)
	cmd.Dir = p.dir
	cmd.Env = append(os.Environ(), p.env...)
	cmd.Stdin = nil // agents must never read the human's terminal
	setupProcess(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	tail := &tailBuffer{max: 8 << 10}
	cmd.Stderr = tail

	if err := cmd.Start(); err != nil {
		return "", err
	}
	running.add(cmd)
	defer running.remove(cmd)

	r := bufio.NewReaderSize(stdout, 256<<10)
	for {
		line, rerr := r.ReadBytes('\n')
		if len(line) > 0 {
			onLine(line)
		}
		if rerr != nil {
			if !errors.Is(rerr, io.EOF) {
				err = rerr
			}
			break
		}
	}
	werr := cmd.Wait()
	if ctx.Err() != nil {
		// The agent is gone, but a tool it started may have ignored SIGTERM.
		// A cancelled turn must not leave anything running.
		killTree(cmd)
		return tail.String(), ctx.Err()
	}
	if err == nil {
		err = werr
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			err = fmt.Errorf("%s exited with status %d", p.name, exitErr.ExitCode())
		}
	}
	return tail.String(), err
}

// running tracks the agent processes that are alive right now, so a forced
// quit can take them down with it.
var running = processSet{cmds: map[*exec.Cmd]struct{}{}}

type processSet struct {
	mu   sync.Mutex
	cmds map[*exec.Cmd]struct{}
}

func (s *processSet) add(cmd *exec.Cmd) {
	s.mu.Lock()
	s.cmds[cmd] = struct{}{}
	s.mu.Unlock()
}

func (s *processSet) remove(cmd *exec.Cmd) {
	s.mu.Lock()
	delete(s.cmds, cmd)
	s.mu.Unlock()
}

// KillAll immediately kills every running agent together with the processes
// it started. Agents run in their own process group, so they don't die with
// dan: call this before exiting without waiting for a turn to end.
func KillAll() {
	running.mu.Lock()
	defer running.mu.Unlock()
	for cmd := range running.cmds {
		killTree(cmd)
	}
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = t.buf[len(t.buf)-t.max:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}

// describeFailure builds a readable error from a failed process.
func describeFailure(err error, stderr string) error {
	stderr = strings.TrimSpace(stderr)
	if stderr == "" {
		return err
	}
	lines := strings.Split(stderr, "\n")
	if len(lines) > 6 {
		lines = lines[len(lines)-6:]
	}
	return fmt.Errorf("%w: %s", err, strings.Join(lines, "\n"))
}
