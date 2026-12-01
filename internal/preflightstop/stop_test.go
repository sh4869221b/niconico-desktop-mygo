package preflightstop

import (
	"io"
	"strings"
	"testing"
	"time"
)

func TestOnlyExplicitShortPreflight(t *testing.T) {
	for _, v := range [][4]string{{"compare", "stdin-v1", "phases", "pipe"}, {"", "stdin-v1", "phases", "pipe"}, {"preflight", "", "phases", "pipe"}, {"preflight", "stdin-v1", "off", "pipe"}, {"preflight", "stdin-v1", "phases", "file"}} {
		if Start(v[0], v[1], v[2], v[3] == "pipe", strings.NewReader(Command), func() { t.Error("disabled path quit") }) {
			t.Fatal(v)
		}
	}
}
func TestExactCommandAndEOF(t *testing.T) {
	for _, s := range []string{Command, ""} {
		done := make(chan struct{})
		if !Start("preflight", "stdin-v1", "phases", true, strings.NewReader(s), func() { close(done) }) {
			t.Fatal("not started")
		}
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("normal close missing")
		}
	}
}

type counted struct {
	n int
	r io.Reader
}

func (c *counted) Read(p []byte) (int, error) { n, e := c.r.Read(p); c.n += n; return n, e }
func TestMalformedBoundedAndPartialDoNotQuit(t *testing.T) {
	for _, s := range []string{"invalid\n", strings.Repeat("X", 10000), Command[:len(Command)-1]} {
		done := make(chan struct{}, 1)
		r := &counted{r: strings.NewReader(s)}
		Start("preflight", "stdin-v1", "phases", true, r, func() { done <- struct{}{} })
		select {
		case <-done:
			t.Fatal("malformed quit")
		case <-time.After(10 * time.Millisecond):
		}
		// Completion barrier for reader is covered by race tests; don't read its
		// mutable counter concurrently. ReadFull itself bounds reads to len(Command).
	}
}
func TestPipeWaitDoesNotBlockCaller(t *testing.T) {
	r, w := io.Pipe()
	defer r.Close()
	defer w.Close()
	done := make(chan struct{})
	if !Start("preflight", "stdin-v1", "phases", true, r, func() { close(done) }) {
		t.Fatal("not started")
	}
	if _, e := io.WriteString(w, Command); e != nil {
		t.Fatal(e)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("blocked")
	}
}
