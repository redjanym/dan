package proto

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The fixtures in /protocol/fixtures are shared with the Swift app's tests so
// both sides agree on the wire format.
func TestSharedFixturesRoundTrip(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "..", "protocol", "fixtures", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no fixtures found")
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			env, err := Decode(raw)
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			line, err := Encode(env)
			if err != nil {
				t.Fatalf("encode: %v", err)
			}
			if !strings.HasSuffix(string(line), "\n") || strings.Count(string(line), "\n") != 1 {
				t.Fatalf("encoded envelope must be exactly one line: %q", line)
			}
			// Semantic equality: re-encoding must not lose or invent fields.
			var want, got map[string]any
			if err := json.Unmarshal(raw, &want); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(line, &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(want, got) {
				t.Fatalf("round trip mismatch\nwant %v\n got %v", want, got)
			}
		})
	}
}

func TestDecodeRejectsGarbage(t *testing.T) {
	for _, in := range []string{"", "   ", "{}", `{"text":"hi"}`, "not json"} {
		if _, err := Decode([]byte(in)); err == nil {
			t.Errorf("Decode(%q) should fail", in)
		}
	}
}

func TestEncodeKeepsUnicodeAndHTML(t *testing.T) {
	line, err := Encode(Envelope{Type: TypeMessage, Text: "Use <b>SQLite</b> & ship — ✅"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(line), "<b>SQLite</b> & ship — ✅") {
		t.Fatalf("unexpected escaping: %s", line)
	}
}

func TestDefaultSocketPathEnvOverride(t *testing.T) {
	t.Setenv("DAN_SOCKET", "/tmp/custom.sock")
	if got := DefaultSocketPath(); got != "/tmp/custom.sock" {
		t.Fatalf("got %q", got)
	}
	t.Setenv("DAN_SOCKET", "")
	if got := DefaultSocketPath(); !strings.HasSuffix(got, filepath.Join(".dan", "dan.sock")) {
		t.Fatalf("got %q", got)
	}
}
