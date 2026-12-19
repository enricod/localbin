package progress

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestNilReporterIsNoOp(t *testing.T) {
	var r *Reporter
	r.Set("x %d", 1)
	r.Stop()
	var out bytes.Buffer
	if w := r.Writer(&out); w != &out {
		t.Error("Writer di un Reporter nil deve restituire w")
	}
}

func TestDrawsAndClears(t *testing.T) {
	var term syncBuf
	r := New(&term, time.Millisecond)
	r.Set("Calcolo hash: %d/%d", 3, 10)
	time.Sleep(30 * time.Millisecond)

	// Un messaggio normale cancella la riga di stato prima di essere scritto.
	w := r.Writer(&term)
	w.Write([]byte("MESSAGGIO\n"))
	r.Stop()
	r.Stop() // due volte non deve bloccarsi

	got := term.String()
	if !strings.Contains(got, "Calcolo hash: 3/10  [0:00]") {
		t.Errorf("riga di stato mancante: %q", got)
	}
	if !strings.Contains(got, clearLine+"MESSAGGIO\n") {
		t.Errorf("il messaggio non è preceduto dalla cancellazione: %q", got)
	}
	if !strings.HasSuffix(got, "MESSAGGIO\n") && !strings.HasSuffix(got, clearLine) {
		t.Errorf("dopo Stop resta la riga di stato: %q", got)
	}
}

func TestSetTruncates(t *testing.T) {
	var term syncBuf
	r := New(&term, time.Hour)
	r.Set("%s", strings.Repeat("è", 200))
	r.mu.Lock()
	n := len([]rune(r.text))
	r.mu.Unlock()
	r.Stop()
	if n != maxText {
		t.Errorf("lunghezza = %d, want %d", n, maxText)
	}
}

func TestElapsed(t *testing.T) {
	for d, want := range map[time.Duration]string{
		5 * time.Second: "0:05", 83 * time.Second: "1:23", 3725 * time.Second: "1:02:05",
	} {
		if got := elapsed(d); got != want {
			t.Errorf("elapsed(%v) = %s, want %s", d, got, want)
		}
	}
}
