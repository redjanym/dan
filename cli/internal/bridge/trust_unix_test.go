//go:build unix

package bridge

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

func TestRefusesSocketOfAnotherUser(t *testing.T) {
	path := socketPath(t)
	newFakeApp(t, path)
	me := uint32(os.Geteuid())
	if err := checkSocketOwner(path, me); err != nil {
		t.Fatalf("own socket refused: %v", err)
	}
	if err := checkSocketOwner(path, me+1); !errors.Is(err, ErrUntrustedSocket) {
		t.Fatalf("a socket owned by someone else must be refused, got %v", err)
	}
}

func TestRefusesPathThatIsNotASocket(t *testing.T) {
	path := socketPath(t)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c := newClient(path)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)

	deadline := time.Now().Add(3 * time.Second)
	for c.Err() == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if err := c.Err(); !errors.Is(err, ErrUntrustedSocket) {
		t.Fatalf("want ErrUntrustedSocket, got %v", err)
	}
	if c.Connected() {
		t.Fatal("must not connect")
	}
}
