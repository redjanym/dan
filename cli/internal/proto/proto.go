// Package proto defines the wire protocol spoken between the dan CLI and the
// Dan menu bar app.
//
// Transport: a Unix domain socket (default ~/.dan/dan.sock) carrying
// newline-delimited JSON objects ("envelopes"). The app listens; every CLI
// session is one client connection. See docs/PROTOCOL.md for the full spec.
package proto

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Version is the protocol version this build speaks.
const Version = 1

// MaxLineBytes bounds a single envelope on the wire.
const MaxLineBytes = 1 << 20

// Envelope types.
const (
	TypeHello    = "hello"    // CLI → app: first line on every connection
	TypeWelcome  = "welcome"  // app → CLI: answer to hello
	TypeMessage  = "message"  // CLI → app: something for the human
	TypeStatus   = "status"   // CLI → app: what the agent is doing
	TypeResolved = "resolved" // CLI → app: a message no longer needs a reply
	TypeReply    = "reply"    // app → CLI: the human's answer
	TypePing     = "ping"     // either way
	TypePong     = "pong"     // either way
	TypeBye      = "bye"      // CLI → app: session is ending
)

// Message kinds.
const (
	KindQuestion = "question" // the agent needs an answer to continue
	KindUpdate   = "update"   // progress; the agent can keep going
	KindVerdict  = "verdict"  // the task is done / a conclusion was reached
	KindError    = "error"    // something went wrong
)

// Session states (for status envelopes).
const (
	StateWorking = "working"
	StateWaiting = "waiting"
	StateIdle    = "idle"
)

// Reply sources.
const (
	SourceVoice    = "voice"
	SourceText     = "text"
	SourceTerminal = "terminal"
)

// Session describes one CLI session to the app.
type Session struct {
	ID    string `json:"id"`
	Agent string `json:"agent,omitempty"`
	Name  string `json:"name,omitempty"`
	Cwd   string `json:"cwd,omitempty"`
	PID   int    `json:"pid,omitempty"`
}

// Envelope is the single message shape used in both directions. Unused fields
// are omitted on the wire.
type Envelope struct {
	Type         string   `json:"type"`
	V            int      `json:"v,omitempty"`
	ID           string   `json:"id,omitempty"`
	Session      *Session `json:"session,omitempty"`
	Client       string   `json:"client,omitempty"`
	App          string   `json:"app,omitempty"`
	Kind         string   `json:"kind,omitempty"`
	Title        string   `json:"title,omitempty"`
	Text         string   `json:"text,omitempty"`
	Detail       string   `json:"detail,omitempty"`
	ExpectsReply bool     `json:"expects_reply,omitempty"`
	InReplyTo    string   `json:"in_reply_to,omitempty"`
	Source       string   `json:"source,omitempty"`
	State        string   `json:"state,omitempty"`
	Note         string   `json:"note,omitempty"`
	By           string   `json:"by,omitempty"`
}

// Encode renders the envelope as one line of JSON terminated by '\n'.
func Encode(e Envelope) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf) // Encoder appends '\n'
	enc.SetEscapeHTML(false)
	if err := enc.Encode(e); err != nil {
		return nil, err
	}
	if buf.Len() > MaxLineBytes {
		return nil, fmt.Errorf("envelope too large (%d bytes)", buf.Len())
	}
	return buf.Bytes(), nil
}

// Decode parses one line (with or without trailing newline).
func Decode(line []byte) (Envelope, error) {
	var e Envelope
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return e, errors.New("empty line")
	}
	if err := json.Unmarshal(line, &e); err != nil {
		return e, err
	}
	if e.Type == "" {
		return e, errors.New("envelope without type")
	}
	return e, nil
}

// DefaultSocketPath returns $DAN_SOCKET or ~/.dan/dan.sock.
func DefaultSocketPath() string {
	if p := os.Getenv("DAN_SOCKET"); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(os.TempDir(), "dan.sock")
	}
	return filepath.Join(home, ".dan", "dan.sock")
}
