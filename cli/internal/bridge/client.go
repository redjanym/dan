// Package bridge connects a dan CLI session to the Dan menu bar app.
//
// The client keeps (re)connecting in the background, so the CLI works the
// same whether the app is started before or after it. While disconnected,
// progress updates are dropped (they are printed in the terminal anyway), but
// the message currently waiting for an answer is re-sent on every reconnect so
// the human always sees the open question.
package bridge

import (
	"bufio"
	"context"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/redjanym/dan/cli/internal/proto"
)

// Reply is an answer from the human, received from the app.
type Reply struct {
	ID        string
	InReplyTo string
	Text      string
	Source    string
}

// Client is a reconnecting connection to the Dan app.
type Client struct {
	path    string
	hello   proto.Envelope
	replies chan Reply

	mu        sync.Mutex
	conn      net.Conn
	pending   *proto.Envelope // message awaiting a reply; re-sent on reconnect
	status    *proto.Envelope // last status; re-sent on reconnect
	onChange  func(connected bool)
	appName   string
	everConn  bool
	connected chan struct{} // closed while connected; replaced on disconnect

	// Backoff between connection attempts. Exposed for tests.
	MinBackoff time.Duration
	MaxBackoff time.Duration
}

// New creates a client for the socket at path. hello must describe the
// session (its Type is forced to "hello").
func New(path string, session proto.Session, clientName string) *Client {
	return &Client{
		path: path,
		hello: proto.Envelope{
			Type:    proto.TypeHello,
			V:       proto.Version,
			Session: &session,
			Client:  clientName,
		},
		replies:    make(chan Reply, 16),
		connected:  make(chan struct{}),
		MinBackoff: 250 * time.Millisecond,
		MaxBackoff: 3 * time.Second,
	}
}

// OnConnectionChange registers a callback invoked (from a background
// goroutine) whenever the connection state changes.
func (c *Client) OnConnectionChange(fn func(connected bool)) {
	c.mu.Lock()
	c.onChange = fn
	c.mu.Unlock()
}

// Replies delivers the human's answers.
func (c *Client) Replies() <-chan Reply { return c.replies }

// Connected reports whether the app is currently connected.
func (c *Client) Connected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn != nil
}

// AppName returns the app identifier sent in the last welcome, if any.
func (c *Client) AppName() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.appName
}

// WaitConnected blocks until the client is connected or ctx is done.
func (c *Client) WaitConnected(ctx context.Context) bool {
	for {
		c.mu.Lock()
		if c.conn != nil {
			c.mu.Unlock()
			return true
		}
		ch := c.connected
		c.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return false
		}
	}
}

// Run maintains the connection until ctx is cancelled. It sends a "bye" on
// the way out if connected.
func (c *Client) Run(ctx context.Context) {
	backoff := c.MinBackoff
	for {
		conn, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "unix", c.path)
		if err == nil {
			backoff = c.MinBackoff
			c.serve(ctx, conn)
		}
		if ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > c.MaxBackoff {
			backoff = c.MaxBackoff
		}
	}
}

// serve runs one connection until it breaks or ctx ends.
func (c *Client) serve(ctx context.Context, conn net.Conn) {
	// Handshake: hello, then whatever must survive reconnects.
	if err := writeLine(conn, c.hello); err != nil {
		conn.Close()
		return
	}
	c.mu.Lock()
	resend := []*proto.Envelope{c.status, c.pending}
	c.conn = conn
	c.everConn = true
	close(c.connected)
	onChange := c.onChange
	c.mu.Unlock()
	for _, e := range resend {
		if e != nil {
			_ = c.write(*e)
		}
	}
	if onChange != nil {
		onChange(true)
	}

	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = writeLine(conn, proto.Envelope{Type: proto.TypeBye})
			conn.Close()
		case <-done:
		}
	}()

	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 64*1024), proto.MaxLineBytes)
	for sc.Scan() {
		env, err := proto.Decode(sc.Bytes())
		if err != nil {
			continue // be lenient with unknown/garbled lines
		}
		switch env.Type {
		case proto.TypeReply:
			r := Reply{ID: env.ID, InReplyTo: env.InReplyTo, Text: env.Text, Source: env.Source}
			select {
			case c.replies <- r:
			case <-ctx.Done():
			}
		case proto.TypeWelcome:
			c.mu.Lock()
			c.appName = env.App
			c.mu.Unlock()
		case proto.TypePing:
			_ = c.write(proto.Envelope{Type: proto.TypePong})
		}
	}
	close(done)
	conn.Close()

	c.mu.Lock()
	if c.conn == conn {
		c.conn = nil
		c.connected = make(chan struct{})
	}
	onChange = c.onChange
	c.mu.Unlock()
	if onChange != nil {
		onChange(false)
	}
}

// ErrNotConnected is returned by Send when the app is not connected. The
// envelope may still be delivered later (see Send).
var ErrNotConnected = errors.New("dan app not connected")

// Send delivers an envelope to the app. Messages that expect a reply are
// remembered and re-sent after a reconnect until Resolve is called; status
// envelopes are remembered too. Everything else is best effort.
func (c *Client) Send(e proto.Envelope) error {
	c.mu.Lock()
	switch {
	case e.Type == proto.TypeMessage && e.ExpectsReply:
		cp := e
		c.pending = &cp
	case e.Type == proto.TypeStatus:
		cp := e
		c.status = &cp
	}
	c.mu.Unlock()
	return c.write(e)
}

// Resolve marks the pending message as answered and tells the app.
func (c *Client) Resolve(messageID, by string) {
	c.mu.Lock()
	if c.pending != nil && c.pending.ID == messageID {
		c.pending = nil
	}
	c.mu.Unlock()
	_ = c.write(proto.Envelope{Type: proto.TypeResolved, ID: messageID, By: by})
}

// ClearPending forgets the pending message without notifying the app (used
// when the app itself delivered the answer).
func (c *Client) ClearPending(messageID string) {
	c.mu.Lock()
	if c.pending != nil && (messageID == "" || c.pending.ID == messageID) {
		c.pending = nil
	}
	c.mu.Unlock()
}

func (c *Client) write(e proto.Envelope) error {
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return ErrNotConnected
	}
	if err := writeLine(conn, e); err != nil {
		conn.Close() // the reader notices and triggers a reconnect
		return err
	}
	return nil
}

var writeMu sync.Mutex

func writeLine(conn net.Conn, e proto.Envelope) error {
	line, err := proto.Encode(e)
	if err != nil {
		return err
	}
	writeMu.Lock()
	defer writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err = conn.Write(line)
	return err
}
