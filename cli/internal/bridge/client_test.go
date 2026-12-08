package bridge

import (
	"bufio"
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/redjanym/dan/cli/internal/proto"
)

// fakeApp is a minimal stand-in for the Dan menu bar app.
type fakeApp struct {
	t     *testing.T
	ln    net.Listener
	conns chan *appConn
}

type appConn struct {
	conn net.Conn
	in   chan proto.Envelope
}

func newFakeApp(t *testing.T, path string) *fakeApp {
	t.Helper()
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	a := &fakeApp{t: t, ln: ln, conns: make(chan *appConn, 4)}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			ac := &appConn{conn: c, in: make(chan proto.Envelope, 32)}
			go func() {
				sc := bufio.NewScanner(c)
				for sc.Scan() {
					if e, err := proto.Decode(sc.Bytes()); err == nil {
						ac.in <- e
					}
				}
				close(ac.in)
			}()
			a.conns <- ac
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return a
}

func (a *fakeApp) accept() *appConn {
	select {
	case c := <-a.conns:
		return c
	case <-time.After(3 * time.Second):
		a.t.Fatal("timed out waiting for the CLI to connect")
		return nil
	}
}

func (c *appConn) next(t *testing.T) proto.Envelope {
	t.Helper()
	select {
	case e, ok := <-c.in:
		if !ok {
			t.Fatal("connection closed")
		}
		return e
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for an envelope")
	}
	return proto.Envelope{}
}

func (c *appConn) send(t *testing.T, e proto.Envelope) {
	t.Helper()
	line, err := proto.Encode(e)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.conn.Write(line); err != nil {
		t.Fatal(err)
	}
}

func socketPath(t *testing.T) string {
	dir, err := os.MkdirTemp("", "dan")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "s.sock")
}

func newClient(path string) *Client {
	c := New(path, proto.Session{ID: "s-1", Agent: "claude", Name: "demo"}, "dan-cli/test")
	c.MinBackoff = 20 * time.Millisecond
	c.MaxBackoff = 50 * time.Millisecond
	return c
}

func TestHandshakeMessageAndReply(t *testing.T) {
	path := socketPath(t)
	app := newFakeApp(t, path)
	client := newClient(path)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go client.Run(ctx)

	conn := app.accept()
	hello := conn.next(t)
	if hello.Type != proto.TypeHello || hello.Session == nil || hello.Session.ID != "s-1" || hello.V != proto.Version {
		t.Fatalf("bad hello: %+v", hello)
	}
	conn.send(t, proto.Envelope{Type: proto.TypeWelcome, V: 1, App: "Dan/test"})

	waitCtx, waitCancel := context.WithTimeout(ctx, 2*time.Second)
	defer waitCancel()
	if !client.WaitConnected(waitCtx) {
		t.Fatal("client never reported connected")
	}

	if err := client.Send(proto.Envelope{Type: proto.TypeMessage, ID: "m-1", Kind: proto.KindQuestion, Text: "SQLite or Postgres?", ExpectsReply: true}); err != nil {
		t.Fatal(err)
	}
	msg := conn.next(t)
	if msg.Type != proto.TypeMessage || msg.ID != "m-1" || !msg.ExpectsReply {
		t.Fatalf("bad message: %+v", msg)
	}

	conn.send(t, proto.Envelope{Type: proto.TypeReply, ID: "r-1", InReplyTo: "m-1", Text: "SQLite", Source: proto.SourceVoice})
	select {
	case r := <-client.Replies():
		if r.Text != "SQLite" || r.InReplyTo != "m-1" || r.Source != proto.SourceVoice {
			t.Fatalf("bad reply: %+v", r)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no reply delivered")
	}
	if client.AppName() != "Dan/test" {
		t.Fatalf("app name = %q", client.AppName())
	}

	// Ping is answered with pong.
	conn.send(t, proto.Envelope{Type: proto.TypePing})
	if e := conn.next(t); e.Type != proto.TypePong {
		t.Fatalf("expected pong, got %+v", e)
	}

	// Cancelling the context says goodbye.
	cancel()
	if e := conn.next(t); e.Type != proto.TypeBye {
		t.Fatalf("expected bye, got %+v", e)
	}
}

func TestPendingQuestionIsResentAfterReconnect(t *testing.T) {
	path := socketPath(t)
	client := newClient(path)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go client.Run(ctx)

	// Ask while the app is not running yet.
	err := client.Send(proto.Envelope{Type: proto.TypeMessage, ID: "m-9", Kind: proto.KindQuestion, Text: "Ship it?", ExpectsReply: true})
	if err != ErrNotConnected {
		t.Fatalf("expected ErrNotConnected, got %v", err)
	}
	_ = client.Send(proto.Envelope{Type: proto.TypeStatus, State: proto.StateWaiting})
	_ = client.Send(proto.Envelope{Type: proto.TypeMessage, ID: "m-0", Kind: proto.KindUpdate, Text: "dropped"})

	// The app starts later: it must get hello, the status and the open question.
	app := newFakeApp(t, path)
	conn := app.accept()
	if e := conn.next(t); e.Type != proto.TypeHello {
		t.Fatalf("expected hello, got %+v", e)
	}
	if e := conn.next(t); e.Type != proto.TypeStatus || e.State != proto.StateWaiting {
		t.Fatalf("expected status, got %+v", e)
	}
	if e := conn.next(t); e.ID != "m-9" {
		t.Fatalf("expected the pending question, got %+v", e)
	}

	// The app restarts: the question is still open, so it comes again.
	conn.conn.Close()
	conn = app.accept()
	conn.next(t) // hello
	conn.next(t) // status
	if e := conn.next(t); e.ID != "m-9" {
		t.Fatalf("expected the pending question again, got %+v", e)
	}

	// Once resolved it is not re-sent.
	client.Resolve("m-9", proto.SourceTerminal)
	if e := conn.next(t); e.Type != proto.TypeResolved || e.ID != "m-9" || e.By != proto.SourceTerminal {
		t.Fatalf("expected resolved, got %+v", e)
	}
	conn.conn.Close()
	conn = app.accept()
	conn.next(t) // hello
	conn.next(t) // status
	select {
	case e := <-conn.in:
		t.Fatalf("nothing else expected, got %+v", e)
	case <-time.After(150 * time.Millisecond):
	}
}

func TestConnectionCallbacks(t *testing.T) {
	path := socketPath(t)
	app := newFakeApp(t, path)
	client := newClient(path)
	states := make(chan bool, 4)
	client.OnConnectionChange(func(c bool) { states <- c })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go client.Run(ctx)

	conn := app.accept()
	if s := <-states; !s {
		t.Fatal("expected connected")
	}
	conn.conn.Close()
	select {
	case s := <-states:
		if s {
			t.Fatal("expected disconnected")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no disconnect callback")
	}
	if client.Connected() {
		// It may already have reconnected; that is fine as long as a new
		// connection was accepted.
		app.accept()
	}
}
