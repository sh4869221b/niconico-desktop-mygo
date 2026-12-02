// Package preflightstop is a private short-preflight-only close transport.
package preflightstop

import "io"

const Command = "MYGO_PREFLIGHT_STOP_V1\n"

// Start owns no clocks or media state. The caller supplies only its inherited
// stdin pipe. EOF requests normal shutdown if the parent goes away. A malformed
// bounded command is ignored; the parent still enforces its fixed force grace.
func Start(purpose, control, mode string, pipe bool, r io.Reader, quit func()) bool {
	if purpose != "preflight" || control != "stdin-v1" || mode != "phases" || !pipe {
		return false
	}
	go func() {
		var b [len(Command)]byte
		n, err := io.ReadFull(r, b[:])
		if (err == nil && string(b[:]) == Command) || (n == 0 && err == io.EOF) {
			quit()
		}
	}()
	return true
}
