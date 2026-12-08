package main

import (
	"bufio"
	"bytes"
	"flag"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/redjanym/dan/cli/internal/proto"
)

// TestEndToEnd runs the real command against a fake Claude Code binary and a
// fake Dan.app listening on a Unix socket, answering the agent's question by
// "voice" and then ending the session.
func TestEndToEnd(t *testing.T) {
	dir, err := os.MkdirTemp("", "dane2e")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "d.sock")

	// Fake claude: the first turn asks a question, the next one is done.
	state := filepath.Join(dir, "turns")
	fake := filepath.Join(dir, "claude")
	script := `#!/bin/sh
n=$(cat '` + state + `' 2>/dev/null || echo 0)
n=$((n+1)); echo $n > '` + state + `'
last=""; for a in "$@"; do last="$a"; done
echo "$last" >> '` + filepath.Join(dir, "prompts") + `'
echo '{"type":"system","subtype":"init","session_id":"sess-e2e"}'
if [ "$n" = 1 ]; then
  cat <<'JSON'
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"ls"}}]},"parent_tool_use_id":null}
{"type":"result","subtype":"success","is_error":false,"result":"Found two DBs.\n<dan-report kind=\"question\">SQLite or Postgres?</dan-report>","session_id":"sess-e2e","total_cost_usd":0.01}
JSON
else
  cat <<'JSON'
{"type":"result","subtype":"success","is_error":false,"result":"<dan-report kind=\"verdict\">Configured SQLite.</dan-report>","session_id":"sess-e2e","total_cost_usd":0.02}
JSON
fi
`
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan []proto.Envelope, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var seen []proto.Envelope
		send := func(e proto.Envelope) {
			b, _ := proto.Encode(e)
			conn.Write(b)
		}
		sc := bufio.NewScanner(conn)
		for sc.Scan() {
			e, err := proto.Decode(sc.Bytes())
			if err != nil {
				continue
			}
			seen = append(seen, e)
			switch {
			case e.Type == proto.TypeHello:
				send(proto.Envelope{Type: proto.TypeWelcome, V: 1, App: "Dan/test"})
			case e.Type == proto.TypeMessage && e.Kind == proto.KindQuestion:
				send(proto.Envelope{Type: proto.TypeReply, InReplyTo: e.ID, Text: "SQLite please", Source: proto.SourceVoice})
			case e.Type == proto.TypeMessage && e.ExpectsReply:
				send(proto.Envelope{Type: proto.TypeReply, InReplyTo: e.ID, Text: "stop", Source: proto.SourceVoice})
			case e.Type == proto.TypeBye:
				got <- seen
				return
			}
		}
		got <- seen
	}()

	stdinR, stdinW := io.Pipe()
	defer stdinW.Close()
	var stdout, stderr bytes.Buffer
	code := run([]string{"--agent", "claude", "--agent-bin", fake, "--socket", sock, "-n", "shop", "-C", dir, "set", "up", "a", "database"}, stdinR, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
	}

	var envs []proto.Envelope
	select {
	case envs = <-got:
	case <-time.After(3 * time.Second):
		t.Fatal("fake app never saw bye")
	}
	hello := envs[0]
	if hello.Type != proto.TypeHello || hello.Session.Name != "shop" || hello.Session.Agent != "claude" {
		t.Fatalf("bad hello %+v", hello)
	}
	var msgs []string
	for _, e := range envs {
		if e.Type == proto.TypeMessage {
			msgs = append(msgs, e.Kind+":"+e.Text)
		}
	}
	want := []string{"question:SQLite or Postgres?", "verdict:Configured SQLite.", "verdict:Okay, ending the session."}
	if strings.Join(msgs, "|") != strings.Join(want, "|") {
		t.Fatalf("messages = %q", msgs)
	}

	prompts, _ := os.ReadFile(filepath.Join(dir, "prompts"))
	if !strings.Contains(string(prompts), "set up a database\nSQLite please\n") {
		t.Fatalf("prompts = %q", prompts)
	}
	out := stdout.String()
	for _, s := range []string{"Connected to Dan.app", "Bash: ls", "QUESTION", "SQLite please", "--resume sess-e2e"} {
		if !strings.Contains(out, s) {
			t.Errorf("stdout missing %q:\n%s", s, out)
		}
	}
}

func TestParseArgsInterspersed(t *testing.T) {
	var f runFlags
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&f.agent, "a", "", "")
	fs.BoolVar(&f.step, "step", false, "")
	pos, pass, err := parseArgs(fs, []string{"fix", "-a", "codex", "the", "--step", "bug", "--", "--foo", "bar"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(pos, " ") != "fix the bug" || f.agent != "codex" || !f.step || strings.Join(pass, " ") != "--foo bar" {
		t.Fatalf("pos=%q pass=%q flags=%+v", pos, pass, f)
	}
}

func TestAskFallsBackToTerminal(t *testing.T) {
	dir, _ := os.MkdirTemp("", "danask")
	defer os.RemoveAll(dir)
	var stdout, stderr bytes.Buffer
	code := run([]string{"ask", "--socket", filepath.Join(dir, "none.sock"), "Deploy now?"}, strings.NewReader("yes, go\n"), &stdout, &stderr)
	if code != 0 || stdout.String() != "yes, go\n" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "Deploy now?") {
		t.Fatalf("question should be shown on stderr: %q", stderr.String())
	}
}

func TestAskWithoutAppOrStdinFails(t *testing.T) {
	dir, _ := os.MkdirTemp("", "danask")
	defer os.RemoveAll(dir)
	var stdout, stderr bytes.Buffer
	code := run([]string{"ask", "--socket", filepath.Join(dir, "none.sock"), "Deploy?"}, strings.NewReader(""), &stdout, &stderr)
	if code != 3 {
		t.Fatalf("code=%d stderr=%q", code, stderr.String())
	}
}

func TestSayWithoutApp(t *testing.T) {
	dir, _ := os.MkdirTemp("", "dansay")
	defer os.RemoveAll(dir)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"say", "--socket", filepath.Join(dir, "none.sock"), "hello"}, nil, &stdout, &stderr); code != 3 {
		t.Fatalf("code=%d", code)
	}
}

func TestVersionAndHelp(t *testing.T) {
	var out bytes.Buffer
	if run([]string{"version"}, nil, &out, io.Discard) != 0 || !strings.HasPrefix(out.String(), "dan ") {
		t.Fatalf("version: %q", out.String())
	}
	out.Reset()
	if run([]string{"help"}, nil, &out, io.Discard) != 0 || !strings.Contains(out.String(), "dan ask") {
		t.Fatal("help")
	}
}
