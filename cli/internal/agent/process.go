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
)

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
