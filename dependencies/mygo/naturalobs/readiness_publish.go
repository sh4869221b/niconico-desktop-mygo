package naturalobs

import (
	"encoding/json"
	"errors"
	"os"
	"syscall"
)

// A later successful publication retains the first failure. Stop also
// includes these fields in its capture, even if the final replacement fails.
func (g *readinessState) publishReadiness() {
	data, err := json.Marshal(g.Readiness)
	if err != nil {
		g.noteReadinessError("encode", err)
		return
	}
	tmp := g.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		g.noteReadinessError("write-temp", err)
		return
	}
	if err := replaceReadiness(tmp, g.path); err != nil {
		g.noteReadinessError("replace", err)
	}
}

func (g *readinessState) noteReadinessError(stage string, err error) {
	g.WriteError = true
	if g.WriteErrorStage != "" {
		return
	}
	g.WriteErrorStage = stage
	var code syscall.Errno
	if errors.As(err, &code) {
		g.WriteErrorCode = uint32(code)
	}
}
